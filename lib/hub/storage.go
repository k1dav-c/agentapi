package hub

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hubdb"
)

// The hub keeps everything in one SQLite database next to its --state path
// (lib/hubdb), named after it (DatabasePath): hub.db for the default
// instances.json, <name>.db for <name>.json, so two hubs with their own
// --state share a directory. Hubs before 5.17 kept JSON files there,
// which 5.17 to 5.24 imported on their first start; this hub refuses to
// start on them rather than start empty (checkLegacyFiles).

// The documents of the database: what a JSON file kept whole, as that file
// had it.
const (
	docSettings  = "settings"
	docPush      = "push"
	docDispatch  = "dispatch"
	docGitHubApp = "github_app"
	// settingsVersion is the version of the settings document.
	settingsVersion = 1
	// dispatchVersion and appVersion are those of the dispatch's documents
	// (dispatch.json's, and github-app.json's, which had none).
	dispatchVersion = 1
	appVersion      = 1
)

// defaultStateName is the --state file's name by default, whose database
// is hub.db.
const defaultStateName = "instances"

// DatabasePath is the hub's database for statePath, its --state path:
// hub.db next to instances.json (the default), <name>.db next to
// <name>.json (or <name>), so a second hub with its own --state in the
// directory has a database of its own.
func DatabasePath(statePath string) string {
	name := strings.TrimSuffix(filepath.Base(statePath), ".json")
	if name == defaultStateName {
		return filepath.Join(filepath.Dir(statePath), hubdb.FileName)
	}
	return filepath.Join(filepath.Dir(statePath), name+".db")
}

// Storage is the hub's database, open.
type Storage struct {
	db     *hubdb.DB
	logger *slog.Logger
	// backups snapshots the database (Hub.Run runs it); nil without
	// StorageOptions.Backup.
	backups *hubdb.Backups
}

// StorageOptions are how OpenStorage opens the hub's database.
type StorageOptions struct {
	Logger *slog.Logger
	// Dispatch also checks for the dispatch's files of a hub before the
	// database: dispatch.json, and the GitHub App at GitHubAppPath
	// (github-app.json next to the state path when empty).
	Dispatch      bool
	GitHubAppPath string
	// Backup, when set, is how the hub snapshots its database while it
	// runs (hubdb.BackupConfig): its Dir is <the database's directory>/backups
	// when empty. With it, a migration of the database's schema takes a
	// snapshot first, and doesn't run if that fails. Nil takes no
	// snapshots.
	Backup *hubdb.BackupConfig
}

// OpenStorage opens the hub's database next to statePath, the hub's
// --state path. A hub without a database yet refuses to start on the files
// a hub before 5.17 kept there (checkLegacyFiles).
func OpenStorage(statePath string, opts StorageOptions) (*Storage, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	path := DatabasePath(statePath)
	if err := checkLegacyFiles(statePath, path, opts); err != nil {
		return nil, err
	}
	// With backups, a migration of the schema takes a copy first, in the
	// backups' directory.
	var backup hubdb.BackupConfig
	if opts.Backup != nil {
		backup = *opts.Backup
		if backup.Dir == "" {
			backup.Dir = filepath.Join(filepath.Dir(path), hubdb.BackupDirName)
		}
		if backup.Logger == nil {
			backup.Logger = opts.Logger
		}
	}
	db, err := hubdb.OpenWith(path, hubdb.Options{Logger: opts.Logger, BackupDir: backup.Dir})
	if err != nil {
		return nil, err
	}
	storage := &Storage{db: db, logger: opts.Logger}
	if opts.Backup != nil {
		storage.backups = db.Backups(backup)
	}
	return storage, nil
}

// legacyUpgrade is what a refusal of the files of an older hub says to do.
const legacyUpgrade = "start Tendyard 5.24 on it once, which imports it into the hub's database, then this one; or move it aside to start empty"

// checkLegacyFiles refuses to start a new database, path, next to what an
// older hub kept: the JSON files of a hub before 5.17, which 5.17 to 5.24
// imported once, and the hub.db of a 5.17 hub with this --state, which 5.18
// to 5.24 renamed after it. A database that exists is the hub's; the files
// next to it are left alone.
func checkLegacyFiles(statePath, path string, opts StorageOptions) error {
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	dir := filepath.Dir(statePath)
	files := []string{
		statePath,
		strings.TrimSuffix(statePath, ".json") + ".deliveries.json",
		filepath.Join(dir, "activity.json"),
		filepath.Join(dir, "push.json"),
		filepath.Join(dir, "providers.json"),
		filepath.Join(dir, "openrouter.json"),
	}
	if opts.Dispatch {
		files = append(files, filepath.Join(dir, "dispatch.json"), cmp.Or(opts.GitHubAppPath, filepath.Join(dir, "github-app.json")))
	}
	for _, file := range files {
		if _, err := os.Stat(file); err == nil {
			return fmt.Errorf("%s was written by Tendyard 5.16 or older, before the hub's database: %s", file, legacyUpgrade)
		}
	}
	legacy := filepath.Join(dir, hubdb.FileName)
	if _, err := os.Stat(statePath + ".pre-sqlite"); err == nil && path != legacy {
		if _, err := os.Stat(legacy); err == nil {
			return fmt.Errorf("%s may be this hub's database, written by Tendyard 5.17 before it was named after --state (%s): %s", legacy, path, legacyUpgrade)
		}
	}
	return nil
}

// Path is the database's file.
func (s *Storage) Path() string { return s.db.Path() }

// Close writes what the database is behind on and closes it: after the
// hub and the dispatch closed.
func (s *Storage) Close() error {
	return s.db.Close()
}

// DispatchStore is the dispatch's store in the database
// (dispatch.Config.Store).
func (s *Storage) DispatchStore() dispatch.Store {
	return dispatchStore{db: s.db}
}

// dispatchStore keeps the dispatch's machines and jobs and its GitHub App
// as documents.
type dispatchStore struct{ db *hubdb.DB }

func (d dispatchStore) LoadState() ([]byte, error) {
	data, _, err := hubdb.GetDocument(d.db.SQL(), docDispatch)
	return data, err
}

func (d dispatchStore) StateWriter(snapshot func() ([]byte, error), delay time.Duration) dispatch.StateWriter {
	return d.db.Document(docDispatch, dispatchVersion, snapshot, delay)
}

func (d dispatchStore) LoadApp() ([]byte, error) {
	data, _, err := hubdb.GetDocument(d.db.SQL(), docGitHubApp)
	return data, err
}

func (d dispatchStore) SaveApp(data []byte) error {
	return hubdb.SaveDocument(d.db, docGitHubApp, appVersion, data)
}
