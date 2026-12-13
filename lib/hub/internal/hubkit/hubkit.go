// Package hubkit has what the hub's packages (lib/hub and its subpackages)
// share: the documents of the hub's database, read and written as the JSON
// files of a hub before it had them, the rows read from it, and the hub's
// error answer.
package hubkit

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/jsonstate"
)

// WriteError answers jsonapi.ErrorBody, with the status's code.
func WriteError(w http.ResponseWriter, status int, message string) {
	jsonapi.WriteError(w, &jsonapi.Error{Status: status, Code: jsonapi.StatusCode(status), Message: message})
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
		return true, hubdb.PutDocument(tx, name, version, data)
	}
}

// LoadDocument reads the document name into v under policy (its version
// and what a damaged one does, as its file had) and reports whether there
// was one; nil db keeps none.
func LoadDocument(db *hubdb.DB, name string, v any, policy jsonstate.Options) (bool, error) {
	if db == nil {
		return false, nil
	}
	data, _, err := hubdb.GetDocument(db.SQL(), name)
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
func SaveDocument(db *hubdb.DB, name string, version int, data []byte) error {
	if db == nil {
		return nil
	}
	return db.Update(func(tx *sql.Tx) error { return hubdb.PutDocument(tx, name, version, data) })
}

// Each calls row with the scan of each row query returns.
func Each(db *sql.DB, query string, row func(scan func(...any) error) error) error {
	rows, err := db.Query(query)
	if err != nil {
		return err
	}
	for rows.Next() {
		if err := row(rows.Scan); err != nil {
			_ = rows.Close()
			return err
		}
	}
	return CloseRows(rows)
}

// CloseRows closes rows, with the error that ended them if any.
func CloseRows(rows *sql.Rows) error {
	err := rows.Err()
	if closeErr := rows.Close(); err == nil {
		err = closeErr
	}
	return err
}
