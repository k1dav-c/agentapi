package hubdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	sqlite "modernc.org/sqlite"
)

// ErrNewerSnapshot is a snapshot of a newer hub's database, which this hub
// can't open.
var ErrNewerSnapshot = errors.New("the snapshot is of a newer hub")

// readOnlyURI opens the file at path read-only, as a file nothing changes
// (immutable): no lock, no -wal or -shm next to it.
func readOnlyURI(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	uri := "file:" + strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(path)
	return uri + "?mode=ro&immutable=1"
}

// CheckSnapshot opens the snapshot at path read-only and returns its schema
// version: an error if it isn't a whole hub database, or is of a newer hub
// than this one ([ErrNewerSnapshot]).
func CheckSnapshot(path string) (int, error) {
	if _, err := os.Stat(path); err != nil {
		return 0, err
	}
	db, err := sql.Open("sqlite", readOnlyURI(path))
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	var check string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil {
		return 0, fmt.Errorf("%s isn't a database the hub can read: %w", path, err)
	}
	if check != "ok" {
		return 0, fmt.Errorf("%s is damaged: %s", path, check)
	}
	var schema int
	if err := db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return 0, err
	}
	var tables int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name IN ('meta', 'documents', 'instances')").Scan(&tables); err != nil {
		return 0, err
	}
	if schema < 1 || tables != 3 {
		return 0, fmt.Errorf("%s isn't the hub's database", path)
	}
	if schema > Schema() {
		return 0, fmt.Errorf("%w (schema %d; this hub knows %d): restore it with that hub", ErrNewerSnapshot, schema, Schema())
	}
	return schema, nil
}

// Restore puts the snapshot at snapshot in place of the database at path,
// which must not be open in a hub ([ErrInUse]). It checks the snapshot
// first ([CheckSnapshot]). The database it replaces is kept beside it, as
// <path>.before-restore-<UTC time>, whose name aside is; empty when there
// was none.
//
// The database stays locked from the check that no hub has it to the end:
// the snapshot is copied into it page by page (SQLite's backup API) in
// one transaction, so a hub that starts meanwhile waits or finds it in use.
func Restore(path, snapshot string, now time.Time) (aside string, err error) {
	if _, err := CheckSnapshot(snapshot); err != nil {
		return "", err
	}
	if same, err := sameFile(path, snapshot); err != nil || same {
		if same {
			return "", errors.New("the snapshot is the database itself")
		}
		return "", err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return "", copyPrivate(snapshot, path)
	} else if err != nil {
		return "", err
	}
	db, err := sql.Open("sqlite", dataSourceName(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN IMMEDIATE; COMMIT"); err != nil {
		if isBusy(err) {
			return "", fmt.Errorf("the hub's database %s is %w: stop the hub first", path, ErrInUse)
		}
		return "", fmt.Errorf("open the hub's database: %w", err)
	}
	aside = path + ".before-restore-" + now.UTC().Format(backupTimeFormat)
	if err := createPrivate(aside); err != nil {
		return "", err
	}
	if _, err := db.Exec("VACUUM INTO ?", aside); err != nil {
		_ = os.Remove(aside)
		return "", fmt.Errorf("keep the database before the restore: %w", err)
	}
	if err := syncFile(aside); err != nil {
		return "", err
	}
	conn, err := db.Conn(context.Background())
	if err != nil {
		return aside, err
	}
	defer func() { _ = conn.Close() }()
	err = conn.Raw(func(driverConn any) error {
		restorer, ok := driverConn.(interface {
			NewRestore(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("the SQLite driver can't restore")
		}
		backup, err := restorer.NewRestore(readOnlyURI(snapshot))
		if err != nil {
			return err
		}
		_, stepErr := backup.Step(-1)
		return errors.Join(stepErr, backup.Finish())
	})
	if err != nil {
		return aside, fmt.Errorf("restore %s: %w (the database is unchanged)", snapshot, err)
	}
	return aside, syncDir(filepath.Dir(path))
}

// sameFile says whether a and b are one file.
func sameFile(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(ai, bi), nil
}

// copyPrivate copies src to dst, a new file its owner only can read, in a
// directory only its owner can enter when copyPrivate creates it.
func copyPrivate(src, dst string) (err error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp")
	if err := createPrivate(tmp); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(tmp, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}
