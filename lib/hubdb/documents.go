package hubdb

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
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

// LoadDocument reads the document name, of version, into v and reports
// whether there was one; nil db keeps none. One that doesn't parse, or is
// of another version, is an error; with drop set it counts as none
// instead, for a cache the hub fills again.
func LoadDocument(db *DB, name string, version int, v any, drop bool) (bool, error) {
	if db == nil {
		return false, nil
	}
	data, kept, err := GetDocument(db.SQL(), name)
	if err != nil || data == nil {
		return false, err
	}
	switch {
	case kept != version:
		err = fmt.Errorf("read %s in %s: version %d, this hub reads %d", name, db.Path(), kept, version)
	default:
		if err = json.Unmarshal(data, v); err != nil {
			err = fmt.Errorf("read %s in %s: %w", name, db.Path(), err)
		}
	}
	if err != nil {
		if drop {
			return false, nil
		}
		return false, err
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
// a Part: Mark, Flush and Close.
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
