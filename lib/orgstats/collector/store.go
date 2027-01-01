package collector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	// The SQLite driver.
	_ "modernc.org/sqlite"

	"github.com/coder/agentapi/lib/orgstats"
)

// migrations bring the database to the newest schema, one each: never
// changed once released.
var migrations = []string{
	// The people, each with the SHA-256 of their key, and the days they
	// reported, as JSON (orgstats.Day). Times are Unix seconds, 0 for none.
	`CREATE TABLE people (
	id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, key_hash TEXT NOT NULL UNIQUE,
	created_at INTEGER NOT NULL, reported_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE days (
	person TEXT NOT NULL REFERENCES people (id) ON DELETE CASCADE, day TEXT NOT NULL, data TEXT NOT NULL,
	PRIMARY KEY (person, day)
) WITHOUT ROWID;
CREATE INDEX days_day ON days (day);`,
}

var (
	errNoPerson  = errors.New("no such person")
	errNameTaken = errors.New("there is a person of that name")
)

// person is someone who may report.
type person struct {
	id, name              string
	createdAt, reportedAt int64
}

// store is the collector's database.
type store struct{ db *sql.DB }

func openStore(path string) (*store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the database's directory: %w", err)
	}
	// SQLite makes its -wal file with the mode of the database's.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	if err := errors.Join(f.Chmod(0o600), f.Close()); err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// secure_delete overwrites what a person erases.
	uri := (&url.URL{Scheme: "file", Path: abs}).String() +
		"?_pragma=busy_timeout(1000)&_pragma=locking_mode(EXCLUSIVE)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=foreign_keys(ON)&_pragma=secure_delete(ON)"
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open the database %s: %w", path, err)
	}
	return &store{db: db}, nil
}

func migrate(db *sql.DB) error {
	// The exclusive lock, taken now: a second collector fails here.
	if _, err := db.Exec("BEGIN IMMEDIATE; COMMIT"); err != nil {
		return err
	}
	var schema int
	if err := db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return err
	}
	if schema > len(migrations) {
		return fmt.Errorf("schema %d is of a newer release; this one knows %d", schema, len(migrations))
	}
	for ; schema < len(migrations); schema++ {
		if err := transact(db, func(tx *sql.Tx) error {
			if _, err := tx.Exec(migrations[schema]); err != nil {
				return err
			}
			_, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schema+1))
			return err
		}); err != nil {
			return fmt.Errorf("migrate to schema %d: %w", schema+1, err)
		}
	}
	return nil
}

func transact(db *sql.DB, change func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	if err := change(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *store) close() error { return s.db.Close() }

// newKey is a key and its hash, which is all the collector keeps of it.
func newKey() (key, hash string) {
	key = orgstats.KeyPrefix + rand.Text()
	return key, hashKey(key)
}

func hashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (s *store) addPerson(name string, now time.Time) (person, string, error) {
	key, hash := newKey()
	p := person{id: strings.ToLower(rand.Text()[:12]), name: name, createdAt: now.Unix()}
	_, err := s.db.Exec("INSERT INTO people (id, name, key_hash, created_at) VALUES (?, ?, ?, ?)", p.id, p.name, hash, p.createdAt)
	return p, key, nameTaken(err)
}

func nameTaken(err error) error {
	if err != nil && strings.Contains(err.Error(), "people.name") {
		return errNameTaken
	}
	return err
}

// rekey gives the person another key, and refuses the one before.
func (s *store) rekey(id string) (person, string, error) {
	key, hash := newKey()
	if err := s.changeOne("UPDATE people SET key_hash = ? WHERE id = ?", hash, id); err != nil {
		return person{}, "", err
	}
	p, err := s.personWhere("id = ?", id)
	return p, key, err
}

func (s *store) rename(id, name string) error {
	return nameTaken(s.changeOne("UPDATE people SET name = ? WHERE id = ?", name, id))
}

// removePerson forgets the person and everything they reported.
func (s *store) removePerson(id string) error {
	return s.changeOne("DELETE FROM people WHERE id = ?", id)
}

func (s *store) changeOne(query string, args ...any) error {
	result, err := s.db.Exec(query, args...)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, errNoPerson)
	}
	return nil
}

func (s *store) personWhere(where string, arg any) (person, error) {
	var p person
	err := s.db.QueryRow("SELECT id, name, created_at, reported_at FROM people WHERE "+where, arg).Scan(&p.id, &p.name, &p.createdAt, &p.reportedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, errNoPerson
	}
	return p, err
}

func (s *store) personOfKey(key string) (person, error) {
	return s.personWhere("key_hash = ?", hashKey(key))
}

func (s *store) people() ([]person, error) {
	rows, err := s.db.Query("SELECT id, name, created_at, reported_at FROM people ORDER BY name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []person
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.id, &p.name, &p.createdAt, &p.reportedAt); err != nil {
			return nil, err
		}
		all = append(all, p)
	}
	return all, rows.Err()
}

// take keeps the days of the person id, each in place of the one before.
func (s *store) take(id string, days []orgstats.Day, now time.Time) error {
	return transact(s.db, func(tx *sql.Tx) error {
		for _, day := range days {
			data, err := json.Marshal(day)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO days (person, day, data) VALUES (?, ?, ?) ON CONFLICT (person, day) DO UPDATE SET data = excluded.data", id, day.Day, string(data)); err != nil {
				return err
			}
		}
		_, err := tx.Exec("UPDATE people SET reported_at = ? WHERE id = ?", now.Unix(), id)
		return err
	})
}

// erase forgets what the person reported, but not the person.
func (s *store) erase(id string) error {
	return transact(s.db, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM days WHERE person = ?", id); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE people SET reported_at = 0 WHERE id = ?", id)
		return err
	})
}

// prune forgets the days before day.
func (s *store) prune(day string) error {
	_, err := s.db.Exec("DELETE FROM days WHERE day < ?", day)
	return err
}

// eachDay calls visit with every day reported from from to to, by person.
func (s *store) eachDay(from, to string, visit func(id string, day orgstats.Day)) error {
	rows, err := s.db.Query("SELECT person, data FROM days WHERE day >= ? AND day <= ? ORDER BY day", from, to)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, data string
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		var day orgstats.Day
		if err := json.Unmarshal([]byte(data), &day); err != nil {
			return fmt.Errorf("read a day: %w", err)
		}
		visit(id, day)
	}
	return rows.Err()
}
