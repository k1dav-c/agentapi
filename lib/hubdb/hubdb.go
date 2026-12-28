package hubdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sqlite "modernc.org/sqlite" // SQLite driver without cgo.
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/coder/agentapi/lib/writeretry"
)

// FileName is the database's file in the hub's directory.
const FileName = "hub.db"

// retryDelay is how long the database waits to write again after a failed
// write.
const retryDelay = time.Second

// retryBackoff waits retryDelay after every failed flush.
var retryBackoff = writeretry.Backoff{Base: retryDelay, Max: retryDelay}

// ErrInUse says that another hub has the database open.
var ErrInUse = errors.New("in use by another hub")

// Part is a part of the hub's state the database writes in the
// background.
type Part interface {
	// Persist writes, within tx, what changed since the part's last flush
	// that committed, and returns done, which the database calls with
	// whether tx committed: a part that didn't commit writes it again
	// next time. done may be nil.
	Persist(tx *sql.Tx) (done func(committed bool), err error)
}

// DB is the hub's open database.
type DB struct {
	sql    *sql.DB
	path   string
	logger *slog.Logger

	// writeMu serializes the transactions.
	writeMu sync.Mutex

	mu     sync.Mutex
	parts  []*part
	wake   chan struct{}
	closed bool
	// retries is the run of failed flushes, logged once.
	retries *writeretry.State
	stop    context.CancelFunc
	done    chan struct{}
}

// part is a registered Part and when it has to be written by.
type part struct {
	what  string
	part  Part
	delay time.Duration
	// due is when its changes have to be written by; zero when none wait.
	due time.Time
}

// Marker tells the database a part changed.
type Marker struct {
	db *DB
	p  *part
}

// Open opens or creates the database at path, and its directory: both
// accessible to their owner only, since the database keeps tokens and
// keys. A database is open in one hub at a time. It takes no snapshot
// before a migration; [OpenWith] does.
func Open(path string, logger *slog.Logger) (*DB, error) {
	return OpenWith(path, Options{Logger: logger})
}

// Options are how [OpenWith] opens the database.
type Options struct {
	Logger *slog.Logger
	// BackupDir, when set, is where a snapshot of the database goes before
	// a migration changes its schema: <name>-<UTC time>-before-v<N>.db, N
	// the schema migrated to. A snapshot that fails stops the migration,
	// and Open with it. Empty migrates without a copy (backups off).
	BackupDir string
}

// OpenWith is [Open] with options.
func OpenWith(path string, opts Options) (*DB, error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the hub's directory: %w", err)
	}
	// SQLite makes its -wal file with the mode of the database's.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the hub's database: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("open the hub's database: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("open the hub's database: %w", err)
	}
	db, err := sql.Open("sqlite", dataSourceName(path))
	if err != nil {
		return nil, fmt.Errorf("open the hub's database: %w", err)
	}
	// One connection: SQLite has one writer, and the lock and the pragmas
	// are the connection's.
	db.SetMaxOpenConns(1)
	// The exclusive lock, taken now: a second hub on the same directory
	// fails here rather than mix its changes with this one's.
	if _, err := db.Exec("BEGIN IMMEDIATE; COMMIT"); err != nil {
		_ = db.Close()
		if isBusy(err) {
			return nil, fmt.Errorf("the hub's database %s is %w", path, ErrInUse)
		}
		return nil, fmt.Errorf("open the hub's database: %w", err)
	}
	if err := snapshotBeforeMigration(db, path, opts.BackupDir, time.Now(), logger); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("the hub's database %s: %w", path, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &DB{
		sql: db, path: path, logger: logger, wake: make(chan struct{}, 1), stop: cancel, done: make(chan struct{}),
		retries: writeretry.New(retryBackoff, 1, nil),
	}
	go d.run(ctx)
	return d, nil
}

// dataSourceName is the SQLite URI of the database at path. The exclusive
// locking mode comes before WAL, which then keeps its index in memory
// rather than in a -shm file; synchronous FULL syncs each commit, so a
// change the hub answered stays after a power loss too; secure_delete
// overwrites what a change frees, also a row's old place, so that what
// [DB.Erase] deletes is nowhere in the file.
func dataSourceName(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	// ?, # and % have a meaning in a URI.
	uri := "file:" + strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(path)
	return uri + "?_pragma=busy_timeout(1000)&_pragma=locking_mode(EXCLUSIVE)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=foreign_keys(ON)&_pragma=secure_delete(ON)"
}

func isBusy(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_BUSY
}

// Path is the database's file.
func (d *DB) Path() string { return d.path }

// SQL is the database, for reads: the parts read what they keep when the
// hub starts.
func (d *DB) SQL() *sql.DB { return d.sql }

// Register adds a part the database writes in the background, within
// delay of a change it is told of.
func (d *DB) Register(what string, p Part, delay time.Duration) *Marker {
	d.mu.Lock()
	defer d.mu.Unlock()
	registered := &part{what: what, part: p, delay: delay}
	d.parts = append(d.parts, registered)
	return &Marker{db: d, p: registered}
}

// Mark says the part changed: it is written within its delay, with the
// other parts that changed.
func (m *Marker) Mark() {
	if m == nil {
		return
	}
	m.db.mu.Lock()
	due := time.Now().Add(m.p.delay)
	if m.p.due.IsZero() || due.Before(m.p.due) {
		m.p.due = due
	}
	m.db.mu.Unlock()
	select {
	case m.db.wake <- struct{}{}:
	default:
	}
}

// Flush writes what the parts that changed have now.
func (m *Marker) Flush() error {
	if m == nil {
		return nil
	}
	return m.db.Flush()
}

// run writes the parts that changed when the first of them is due, until
// ctx ends.
func (d *DB) run(ctx context.Context) {
	defer close(d.done)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		d.mu.Lock()
		var due time.Time
		for _, p := range d.parts {
			if !p.due.IsZero() && (due.IsZero() || p.due.Before(due)) {
				due = p.due
			}
		}
		d.mu.Unlock()
		wait := time.Hour
		if !due.IsZero() {
			wait = max(time.Until(due), 0)
		}
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
			if !timer.Stop() {
				<-timer.C
			}
			continue
		case <-timer.C:
		}
		if !due.IsZero() && !time.Now().Before(due) {
			_ = d.flush(false)
		}
	}
}

// Flush writes what the parts that changed have now, in one transaction.
func (d *DB) Flush() error {
	return d.flush(true)
}

// flush writes the parts that changed. One that fails is written again
// after retryDelay; logged once per outage unless the caller asked
// (explicit), which gets the error.
func (d *DB) flush(explicit bool) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	d.mu.Lock()
	var marked []*part
	for _, p := range d.parts {
		if !p.due.IsZero() {
			marked = append(marked, p)
			p.due = time.Time{}
		}
	}
	d.mu.Unlock()
	if len(marked) == 0 {
		return nil
	}
	var dones []func(bool)
	err := d.transact(func(tx *sql.Tx) error {
		for _, p := range marked {
			done, err := p.part.Persist(tx)
			if done != nil {
				dones = append(dones, done)
			}
			if err != nil {
				return fmt.Errorf("write %s: %w", p.what, err)
			}
		}
		return nil
	})
	for _, done := range dones {
		done(err == nil)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		_, report := d.retries.Failed()
		retry := d.retries.Next()
		for _, p := range marked {
			if p.due.IsZero() || retry.Before(p.due) {
				p.due = retry
			}
		}
		if report && !explicit {
			d.logger.Error("Failed to write the hub's database; trying again", "file", d.path, "error", err)
		}
		select {
		case d.wake <- struct{}{}:
		default:
		}
		return err
	}
	if d.retries.Succeeded().Recovered() {
		d.logger.Info("The hub's database is written again", "file", d.path)
	}
	return nil
}

// Update runs change in a transaction and commits it, at once: for a
// change that is answered only once it is kept.
func (d *DB) Update(change func(tx *sql.Tx) error) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	return d.transact(change)
}

// Erase is [DB.Update] for a change that deletes what must not stay in the
// file: SQLite overwrites what it frees (secure_delete), and the write-ahead
// log, which still has it, is emptied. Snapshots taken before keep it.
func (d *DB) Erase(change func(tx *sql.Tx) error) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if err := d.transact(change); err != nil {
		return err
	}
	_, err := d.sql.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

// transact runs change in a transaction. Caller holds d.writeMu.
func (d *DB) transact(change func(tx *sql.Tx) error) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	if err := change(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Close writes what the parts that changed have, stops writing and closes
// the database.
func (d *DB) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	d.mu.Unlock()
	d.stop()
	<-d.done
	err := d.flush(true)
	return errors.Join(err, d.sql.Close())
}

// Kill closes the database without writing what the parts changed since
// the last write: what a hub that is killed leaves, for tests.
func (d *DB) Kill() error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.stop()
	<-d.done
	return d.sql.Close()
}
