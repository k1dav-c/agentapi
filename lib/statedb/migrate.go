package statedb

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/hubdb"
)

// migration takes the schema from one version to the next.
type migration struct {
	// since is the AgentAPI release that brought it.
	since string
	// minWriter is the oldest schema an AgentAPI must know to write the
	// database once the migration ran. One that only adds (a table, a
	// column with a default) keeps the minWriter of the one before: an
	// older AgentAPI goes on writing the file and leaves alone what it
	// doesn't know, which its resets and truncations therefore don't
	// clear (the server checks restored tasks against the messages). One
	// that changes what an older AgentAPI writes raises it to its own
	// version.
	minWriter int
	sql       string
}

// migrations take the schema from version i to i+1, so migrations[0]
// creates it; PRAGMA user_version holds the version. A change to the
// schema is a new migration at the end: one that ran never changes.
var migrations = []migration{
	{since: "0.24.0", minWriter: 1, sql: `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS messages (id INTEGER PRIMARY KEY, seq INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS rich_messages (pos INTEGER PRIMARY KEY, seq INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS session_events (id INTEGER PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS requests (id TEXT PRIMARY KEY, pos INTEGER NOT NULL, seq INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS queue (pos INTEGER PRIMARY KEY, data TEXT NOT NULL);`},
	// The tasks: a user's message, by its ID, and the agent's turn on it.
	{since: "1.0.0", minWriter: 1, sql: `CREATE TABLE IF NOT EXISTS tasks (id INTEGER PRIMARY KEY, seq INTEGER NOT NULL, data TEXT NOT NULL);`},
	// The task cards the hub hasn't taken yet (instanceapi.TaskCard), by the
	// key the server gives them. They outlive the conversation.
	{since: "6.6.0", minWriter: 1, sql: `CREATE TABLE IF NOT EXISTS task_outbox (key TEXT PRIMARY KEY, data TEXT NOT NULL);`},
}

// migrate runs the migrations the database hasn't had. A database a newer
// AgentAPI migrated further is left as it is, if this one may write it.
func migrate(db *sql.DB) error {
	var schema int
	if err := db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return fmt.Errorf("read state database version: %w", err)
	}
	if schema > len(migrations) {
		return checkWriter(db, schema, len(migrations), version.Version)
	}
	for ; schema < len(migrations); schema++ {
		if err := migrateTo(db, schema+1); err != nil {
			return fmt.Errorf("migrate the state database to schema %d: %w", schema+1, err)
		}
	}
	return nil
}

// checkWriter returns an error unless an AgentAPI, release program, that
// knows schemas up to knows may write the database whose schema, newer than
// that, is schema.
func checkWriter(db *sql.DB, schema, knows int, program string) error {
	meta := map[string]string{}
	rows, err := db.Query("SELECT key, value FROM meta WHERE key IN (?, ?, ?)", metaMinWriterSchema, metaMinWriterVersion, metaWriterVersion)
	if err != nil {
		return fmt.Errorf("read state database version: %w", err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			_ = rows.Close()
			return err
		}
		meta[k] = v
	}
	if err := hubdb.CloseRows(rows); err != nil {
		return err
	}
	minWriter := 1
	if v, ok := meta[metaMinWriterSchema]; ok {
		if minWriter, err = strconv.Atoi(v); err != nil {
			minWriter = schema
		}
	}
	if minWriter <= knows {
		return nil
	}
	needs := "a newer AgentAPI"
	if v := meta[metaMinWriterVersion]; v != "" {
		needs = "AgentAPI " + v + " or later"
	}
	by := ""
	if v := meta[metaWriterVersion]; v != "" {
		by = ", last written by AgentAPI " + v
	}
	return fmt.Errorf("needs %s (schema %d%s; AgentAPI %s knows schema %d): update AgentAPI (agentapi update), or use another state database",
		needs, schema, by, program, knows)
}

// ErrInUse says that another AgentAPI has the database open.
var ErrInUse = errors.New("in use by another AgentAPI")

// Schema returns the newest schema this AgentAPI knows: it migrates an
// older database to it.
func Schema() int { return len(migrations) }

// Check reports why this AgentAPI couldn't open the database at path,
// without changing it or making a file: it reads it as it is, and doesn't
// migrate it. A missing file is fine, since Open creates it. A file with a
// write-ahead log is open in another AgentAPI, or one that didn't close it:
// what it holds is only known once opened, so the error wraps ErrInUse.
func Check(path string) error {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("state database: %w", err)
	}
	// An AgentAPI that has the file open keeps a -wal file next to it,
	// which closing it removes.
	if _, err := os.Stat(path + "-wal"); err == nil {
		return fmt.Errorf("state database %s has a write-ahead log: it is %w, or wasn't closed", path, ErrInUse)
	}
	// immutable: without locks, a -wal or a -shm file.
	sqlDB, err := sql.Open("sqlite", fileURI(path)+"?mode=ro&immutable=1")
	if err != nil {
		return fmt.Errorf("state database %s: %w", path, err)
	}
	defer func() { _ = sqlDB.Close() }()
	var schema int
	if err := sqlDB.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return fmt.Errorf("state database %s: %w", path, err)
	}
	if schema <= len(migrations) {
		return nil
	}
	if err := checkWriter(sqlDB, schema, len(migrations), version.Version); err != nil {
		return fmt.Errorf("state database %s: %w", path, err)
	}
	return nil
}

// CheckWriter returns an error unless an AgentAPI, release program, that
// knows schemas up to knows may write the open database (see Schema): one
// that would start with it, as a restart in place into another program
// does.
func (d *DB) CheckWriter(knows int, program string) error {
	var schema int
	if err := d.db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return fmt.Errorf("read state database version: %w", err)
	}
	if schema <= knows {
		return nil
	}
	return checkWriter(d.db, schema, knows, program)
}

// migrateTo runs the migration to version, and records the version and the
// oldest schema that may write the database, in one transaction.
func migrateTo(db *sql.DB, version int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(migrations[version-1].sql); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		_ = tx.Rollback()
		return err
	}
	if minWriter := minWriterOf(version); minWriter > 1 {
		for _, kv := range [][2]string{
			{metaMinWriterSchema, strconv.Itoa(minWriter)},
			{metaMinWriterVersion, migrations[minWriter-1].since},
		} {
			if err := metaWrite(kv[0], kv[1])(tx, nil); err != nil {
				_ = tx.Rollback()
				return err
			}
		}
	}
	return tx.Commit()
}

// minWriterOf returns the oldest schema that may write a database of schema
// version.
func minWriterOf(version int) int {
	minWriter := 1
	for _, m := range migrations[:version] {
		minWriter = max(minWriter, m.minWriter)
	}
	return minWriter
}
