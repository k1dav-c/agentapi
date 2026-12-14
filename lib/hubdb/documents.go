package hubdb

import (
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/jsonstate"
)

// Querier is what reads: the database, or a transaction.
type Querier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// Execer is what writes: a transaction.
type Execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// GetDocument returns the document name and its version; data is nil when
// there is none.
func GetDocument(q Querier, name string) (data []byte, version int, err error) {
	err = q.QueryRow("SELECT data, version FROM documents WHERE name = ?", name).Scan(&data, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	return data, version, err
}

// PutDocument keeps data as the document name of version; nil data
// deletes it.
func PutDocument(tx Execer, name string, version int, data []byte) error {
	if data == nil {
		_, err := tx.Exec("DELETE FROM documents WHERE name = ?", name)
		return err
	}
	_, err := tx.Exec("INSERT INTO documents (name, version, data) VALUES (?, ?, ?) ON CONFLICT (name) DO UPDATE SET version = excluded.version, data = excluded.data", name, version, data)
	return err
}

// LoadDocument reads the document name into v under policy (its version
// and what a damaged one does, as its file had) and reports whether there
// was one; nil db keeps none.
func LoadDocument(db *DB, name string, v any, policy jsonstate.Options) (bool, error) {
	if db == nil {
		return false, nil
	}
	data, _, err := GetDocument(db.SQL(), name)
	if err != nil || data == nil {
		return false, err
	}
	if err := jsonstate.Decode(name+" in "+db.Path(), data, v, policy); err != nil {
		var version *jsonstate.VersionError
		if policy.OnDamaged == jsonstate.Fail || (errors.As(err, &version) && version.Newer() && policy.NewerFails) {
			return false, err
		}
		return false, nil
	}
	return true, nil
}

// SaveDocument keeps data as the document name at once; nil db keeps
// none.
func SaveDocument(db *DB, name string, version int, data []byte) error {
	if db == nil {
		return nil
	}
	return db.Update(func(tx *sql.Tx) error { return PutDocument(tx, name, version, data) })
}

// ImportDocument imports a file the database keeps whole, as the document
// name of version, under its policy, read into a new value of its type
// (newValue) as the hub reads it: one that fails stops the hub; one
// dropped or moved aside is left out.
func ImportDocument(name string, version int, policy jsonstate.Options, newValue func() any, logger *slog.Logger) func(*sql.Tx, string) (bool, error) {
	return func(tx *sql.Tx, path string) (bool, error) {
		res, err := jsonstate.Load(path, newValue(), policy)
		if err != nil {
			return false, err
		}
		if !res.Loaded {
			if res.Damaged != nil {
				logger.Warn("A file of the hub doesn't parse; not imported", "file", path, "moved_to", res.MovedTo, "error", res.Damaged)
			}
			return false, nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		return true, PutDocument(tx, name, version, data)
	}
}

// GetMeta returns the meta value key, "" when there is none.
func GetMeta(q Querier, key string) (string, error) {
	var value string
	err := q.QueryRow("SELECT value FROM meta WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// PutMeta sets the meta value key.
func PutMeta(tx Execer, key, value string) error {
	_, err := tx.Exec("INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, value)
	return err
}

// DocumentWriter writes a document from its snapshot in the background, as
// a Part: Mark, Flush and Close, the interface of jsonstate.Writer.
type DocumentWriter struct {
	marker   *Marker
	name     string
	version  int
	snapshot func() ([]byte, error)

	mu     sync.Mutex
	closed bool
}

// Document registers the document name, of version, which snapshot has
// as it is now; it is written within delay of a Mark.
func (d *DB) Document(name string, version int, snapshot func() ([]byte, error), delay time.Duration) *DocumentWriter {
	w := &DocumentWriter{name: name, version: version, snapshot: snapshot}
	w.marker = d.Register(name, w, delay)
	return w
}

// Persist is the Part's.
func (w *DocumentWriter) Persist(tx *sql.Tx) (func(bool), error) {
	data, err := w.snapshot()
	if err != nil {
		return nil, err
	}
	return nil, PutDocument(tx, w.name, w.version, data)
}

// Mark says the document changed.
func (w *DocumentWriter) Mark() {
	w.mu.Lock()
	closed := w.closed
	w.mu.Unlock()
	if !closed {
		w.marker.Mark()
	}
}

// Flush writes it, and what else changed, now.
func (w *DocumentWriter) Flush() error { return w.marker.Flush() }

// Close writes what changed, and the document no longer is: the database
// closes later.
func (w *DocumentWriter) Close() error {
	err := w.marker.Flush()
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	return err
}
