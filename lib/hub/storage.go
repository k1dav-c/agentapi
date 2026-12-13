package hub

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/jsonstate"
)

// The hub keeps everything in one SQLite database, hub.db next to its
// --state path (lib/hubdb). A hub before it kept JSON files there; the
// first start of this one imports each of them in one transaction, then
// renames it to <name>.pre-sqlite, which a hub before it reads again once
// renamed back (docs/hub.md, "Storage").

// The documents of the database: what a JSON file kept whole, as that file
// had it.
const (
	docSettings   = "settings"
	docPush       = "push"
	docProviders  = "providers"
	docOpenRouter = "openrouter"
	docDispatch   = "dispatch"
	docGitHubApp  = "github_app"
	// settingsVersion is the version of the settings document.
	settingsVersion = 1
	// dispatchVersion and appVersion are those of the dispatch's documents
	// (dispatch.json's, and github-app.json's, which had none).
	dispatchVersion = 1
	appVersion      = 1
)

// metaImported is the meta key of when the database imported the files
// of a hub before it (RFC 3339): set, they are never read again.
const metaImported = "imported_json_at"

// preSQLiteSuffix is what a JSON file the database imported is renamed
// with, as a backup for a downgrade.
const preSQLiteSuffix = ".pre-sqlite"

// Storage is the hub's database, open.
type Storage struct {
	db     *hubdb.DB
	logger *slog.Logger
}

// StorageOptions are how OpenStorage imports the files of a hub before
// this one.
type StorageOptions struct {
	Logger *slog.Logger
	// Dispatch imports the dispatch's dispatch.json, and the GitHub App
	// from GitHubAppPath (github-app.json next to the state path when
	// empty): agentapi hub serve, whose dispatch keeps them in the
	// database (Storage.DispatchStore).
	Dispatch      bool
	GitHubAppPath string
	// Now is the time of the import and of the names of files moved aside;
	// time.Now by default.
	Now func() time.Time
}

// OpenStorage opens the hub's database next to statePath, the hub's
// --state path (instances.json of a hub before it), and imports that hub's
// files the first time.
func OpenStorage(statePath string, opts StorageOptions) (*Storage, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	path := filepath.Join(filepath.Dir(statePath), hubdb.FileName)
	db, err := hubdb.Open(path, opts.Logger)
	if err != nil {
		return nil, err
	}
	s := &Storage{db: db, logger: opts.Logger}
	if err := s.importLegacy(statePath, opts); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close writes what the database is behind on and closes it: after the
// hub and the dispatch closed.
func (s *Storage) Close() error {
	return s.db.Close()
}

// legacyFile is a file of a hub before the database, and how it goes in.
type legacyFile struct {
	path string
	// put reads data, the file's content, and writes it within tx; ok is
	// false for one its policy leaves out (damaged and dropped or moved
	// aside), which it logged.
	put func(tx *sql.Tx, path string) (ok bool, err error)
}

// importLegacy imports the files of a hub before the database, once, in one
// transaction: a file that stops the hub (a newer version, a damaged one
// whose policy is to fail) imports none, and the hub doesn't start, as
// before. Once it committed, each file is renamed to <name>.pre-sqlite.
func (s *Storage) importLegacy(statePath string, opts StorageOptions) error {
	imported, err := hubdb.GetMeta(s.db.SQL(), metaImported)
	if err != nil {
		return err
	}
	dir := filepath.Dir(statePath)
	appPath := opts.GitHubAppPath
	if appPath == "" {
		appPath = filepath.Join(dir, "github-app.json")
	}
	files := []legacyFile{
		{statePath, func(tx *sql.Tx, path string) (bool, error) { return importInstances(tx, path, s.logger) }},
		{deliveriesPath(statePath), func(tx *sql.Tx, path string) (bool, error) {
			return importDeliveries(tx, path, s.logger, opts.Now())
		}},
		{activityPath(statePath), func(tx *sql.Tx, path string) (bool, error) {
			return importActivity(tx, path, s.logger, opts.Now())
		}},
		{filepath.Join(dir, "push.json"), importDocument(docPush, pushVersion, pushPolicy, func() any { return &pushFile{} }, s.logger)},
		{filepath.Join(dir, "providers.json"), importDocument(docProviders, providersVersion, providersPolicy, func() any { return &providersFile{} }, s.logger)},
		{filepath.Join(dir, "openrouter.json"), importDocument(docOpenRouter, priceCacheFormat, openRouterPolicy, func() any { return &priceCache{} }, s.logger)},
	}
	if opts.Dispatch {
		files = append(files,
			legacyFile{filepath.Join(dir, "dispatch.json"), importDispatch},
			legacyFile{appPath, importApp},
		)
	}
	var present []legacyFile
	for _, f := range files {
		if _, err := os.Stat(f.path); err == nil {
			present = append(present, f)
		}
	}
	if imported != "" {
		for _, f := range present {
			s.logger.Warn("The hub keeps its state in its database and doesn't read this file, which a hub before its database kept; "+
				"move the database aside to import the files again",
				"file", f.path, "database", s.db.Path(), "imported_at", imported)
		}
		return nil
	}
	var moved []string
	err = s.db.Update(func(tx *sql.Tx) error {
		moved = nil
		for _, f := range present {
			ok, err := f.put(tx, f.path)
			if err != nil {
				return err
			}
			if ok {
				moved = append(moved, f.path)
			}
		}
		return hubdb.PutMeta(tx, metaImported, opts.Now().UTC().Format(time.RFC3339))
	})
	if err != nil {
		return fmt.Errorf("import the hub's files into %s: %w", s.db.Path(), err)
	}
	for _, path := range moved {
		if err := os.Rename(path, path+preSQLiteSuffix); err != nil {
			s.logger.Warn("Imported a file of the hub into its database, but failed to rename it; it isn't read again", "file", path, "error", err)
			continue
		}
		s.logger.Info("Imported a file of the hub into its database; the file is kept for a downgrade", "file", path, "kept_as", path+preSQLiteSuffix, "database", s.db.Path())
	}
	return nil
}

// importDocument imports a file the database keeps whole, as the document
// name of version, under its policy, read into a new value of its type
// (newValue) as the hub reads it: one that fails stops the hub; one
// dropped or moved aside is left out.
func importDocument(name string, version int, policy jsonstate.Options, newValue func() any, logger *slog.Logger) func(*sql.Tx, string) (bool, error) {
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

// importDispatch imports dispatch.json, which a hub that doesn't read it
// wouldn't start with either.
func importDispatch(tx *sql.Tx, path string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if err := dispatch.CheckState(path, data); err != nil {
		return false, err
	}
	return true, hubdb.PutDocument(tx, docDispatch, dispatchVersion, data)
}

// importApp imports github-app.json, which a hub that doesn't read it
// wouldn't start with either.
func importApp(tx *sql.Tx, path string) (bool, error) {
	app, err := dispatch.LoadApp(path)
	if err != nil || app == nil {
		return false, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return true, hubdb.PutDocument(tx, docGitHubApp, appVersion, data)
}

// loadDocument reads the document name into v under policy (its version
// and what a damaged one does, as its file had) and reports whether there
// was one; nil db keeps none.
func loadDocument(db *hubdb.DB, name string, v any, policy jsonstate.Options) (bool, error) {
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

// saveDocument keeps data as the document name at once; nil db keeps
// none.
func saveDocument(db *hubdb.DB, name string, version int, data []byte) error {
	if db == nil {
		return nil
	}
	return db.Update(func(tx *sql.Tx) error { return hubdb.PutDocument(tx, name, version, data) })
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
	return saveDocument(d.db, docGitHubApp, appVersion, data)
}
