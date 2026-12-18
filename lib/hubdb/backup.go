package hubdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/writeretry"
)

// BackupDirName is the backups' directory next to the database by default.
const BackupDirName = "backups"

// The backups' defaults: a snapshot a day (and one when the hub starts),
// the newest of each of the last 7 days and of each of the last 4 weeks.
const (
	DefaultBackupInterval = 24 * time.Hour
	DefaultBackupDays     = 7
	DefaultBackupWeeks    = 4
)

// backupTimeFormat is the UTC time in a snapshot's name.
const backupTimeFormat = "20060102T150405Z"

// backupRetry waits after a failed snapshot: a minute, doubling, at most
// an hour (and never longer than the interval).
var backupRetry = writeretry.Backoff{Base: time.Minute, Max: time.Hour}

// Snapshot writes a consistent copy of the database to path (VACUUM INTO),
// accessible to its owner only, as is its directory when Snapshot creates
// it. The copy is written beside path and renamed into place, so path is
// either a whole snapshot or missing.
func (d *DB) Snapshot(path string) error {
	// The database's one connection: the snapshot waits for a write in
	// progress and is one transaction's view of it.
	return snapshotTo(d.sql, path)
}

// snapshotTo writes a copy of db to path, as Snapshot says.
func snapshotTo(db *sql.DB, path string) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the backups' directory: %w", err)
	}
	tmp := filepath.Join(dir, "."+filepath.Base(path)+".tmp")
	// VACUUM INTO writes into an empty file and keeps its mode.
	if err := createPrivate(tmp); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := db.Exec("VACUUM INTO ?", tmp); err != nil {
		return fmt.Errorf("snapshot the hub's database: %w", err)
	}
	if err := syncFile(tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDir(dir)
}

// snapshotBeforeMigration copies the database at path, open as db, into
// dir before a migration changes its schema: when dir is set and the
// database has a schema older than this hub's (zero is a new one, with
// nothing to keep). The copy is named <name>-<UTC time>-before-v<N>.db, N
// the schema it is migrated to, which the schedule's pruning never
// removes. An error stops the migration: one without a copy is what this
// guards against.
func snapshotBeforeMigration(db *sql.DB, path, dir string, now time.Time, logger *slog.Logger) (err error) {
	if dir == "" {
		return nil
	}
	var schema int
	if err := db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if schema == 0 || schema >= Schema() {
		return nil
	}
	name := strings.TrimSuffix(filepath.Base(path), ".db")
	file := filepath.Join(dir, fmt.Sprintf("%s-%s-before-v%d.db", name, now.UTC().Format(backupTimeFormat), Schema()))
	defer func() {
		if err != nil {
			err = fmt.Errorf("the hub's database %s needs a migration from schema %d to %d, and its copy before it failed, so it isn't migrated: %w "+
				"(fix the backups' directory, or start with --backup-interval 0 to migrate without a copy)", path, schema, Schema(), err)
		}
	}()
	if err := snapshotTo(db, file); err != nil {
		return err
	}
	logger.Info("Copied the hub's database before migrating it", "file", file, "from", schema, "to", Schema())
	return nil
}

// createPrivate creates path empty, accessible to its owner only; one
// left by an earlier attempt is replaced.
func createPrivate(path string) error {
	_ = os.Remove(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	// The umask doesn't add bits, but a mode set on create can be less.
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// syncDir keeps a rename in dir after a power loss; where a directory
// can't be synced (Windows) it does nothing.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return nil //nolint:nilerr // best effort, as on Windows
	}
	_ = f.Sync()
	return f.Close()
}

// BackupConfig is how [DB.Backups] snapshots the database.
type BackupConfig struct {
	// Dir is where the snapshots go: <Name>-<UTC time>.db.
	Dir string
	// Name names the snapshots; empty is the database's file name without
	// .db (hub for hub.db).
	Name string
	// Interval is the time between snapshots; zero is
	// DefaultBackupInterval.
	Interval time.Duration
	// Days and Weeks are how many snapshots stay: the newest of each of the
	// last Days UTC days, and of each of the last Weeks ISO weeks, that
	// have one. Zero is the default; negative keeps none of that kind.
	Days, Weeks int
	Clock       quartz.Clock
	Logger      *slog.Logger
}

// BackupStatus is how the backups go.
type BackupStatus struct {
	// Last is when the last snapshot that succeeded was taken, and File
	// its file; zero before the first.
	Last time.Time
	File string
	// FailingSince is when the snapshots started failing, and Error the
	// last failure's; zero while they succeed.
	FailingSince time.Time
	Error        string
}

// Backups snapshots the database on a schedule and removes the snapshots
// it no longer keeps.
type Backups struct {
	db      *DB
	config  BackupConfig
	retries *writeretry.State

	mu     sync.Mutex
	status BackupStatus
	subs   map[chan struct{}]struct{}
}

// Backups is the schedule of the database's snapshots config says, which
// [Backups.Run] runs.
func (d *DB) Backups(config BackupConfig) *Backups {
	if config.Name == "" {
		config.Name = strings.TrimSuffix(filepath.Base(d.path), ".db")
	}
	if config.Interval <= 0 {
		config.Interval = DefaultBackupInterval
	}
	if config.Days == 0 {
		config.Days = DefaultBackupDays
	}
	if config.Weeks == 0 {
		config.Weeks = DefaultBackupWeeks
	}
	if config.Clock == nil {
		config.Clock = quartz.NewReal()
	}
	if config.Logger == nil {
		config.Logger = d.logger
	}
	return &Backups{
		db: d, config: config, retries: writeretry.New(backupRetry, 1, config.Clock),
		subs: map[chan struct{}]struct{}{},
	}
}

// Run takes a snapshot now and then every interval until ctx ends. A
// snapshot that fails is logged and taken again after a minute, doubling
// up to an hour.
func (b *Backups) Run(ctx context.Context) {
	for {
		wait := b.config.Interval
		if err := b.Take(); err != nil {
			delay, _ := b.retries.Failed()
			wait = min(delay, wait)
			b.config.Logger.Error("Failed to back up the hub's database; trying again", "dir", b.config.Dir, "in", wait, "error", err)
		} else if b.retries.Succeeded().Recovered() {
			b.config.Logger.Info("The hub's database is backed up again", "dir", b.config.Dir)
		}
		timer := b.config.Clock.NewTimer(wait, "hubdb", "backup")
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// Take takes a snapshot now and removes the ones no longer kept.
func (b *Backups) Take() error {
	now := b.config.Clock.Now().UTC()
	file := filepath.Join(b.config.Dir, b.config.Name+"-"+now.Format(backupTimeFormat)+".db")
	err := b.db.Snapshot(file)
	if err == nil {
		err = b.prune()
	}
	b.mu.Lock()
	if err != nil {
		if b.status.FailingSince.IsZero() {
			b.status.FailingSince = now
		}
		b.status.Error = err.Error()
	} else {
		b.status = BackupStatus{Last: now, File: file}
	}
	b.notifyLocked()
	b.mu.Unlock()
	return err
}

// Status is how the backups go.
func (b *Backups) Status() BackupStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}

// Subscribe returns a channel that is told after each snapshot, taken or
// failed, and the function that stops it.
func (b *Backups) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

// notifyLocked tells the subscribers. b.mu is held.
func (b *Backups) notifyLocked() {
	for ch := range b.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// prune removes the snapshots the schedule no longer keeps, and what an
// interrupted snapshot left.
func (b *Backups) prune() error {
	entries, err := os.ReadDir(b.config.Dir)
	if err != nil {
		return err
	}
	snapshots := map[time.Time]string{}
	var errs []error
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "."+b.config.Name+"-") && strings.HasSuffix(name, ".db.tmp") {
			errs = append(errs, os.Remove(filepath.Join(b.config.Dir, name)))
			continue
		}
		if at, ok := snapshotTime(b.config.Name, name); ok && entry.Type().IsRegular() {
			snapshots[at] = name
		}
	}
	times := make([]time.Time, 0, len(snapshots))
	for at := range snapshots {
		times = append(times, at)
	}
	keep := retained(times, b.config.Days, b.config.Weeks)
	for at, name := range snapshots {
		if !keep[at] {
			errs = append(errs, os.Remove(filepath.Join(b.config.Dir, name)))
		}
	}
	return errors.Join(errs...)
}

// snapshotTime is the time in the name of a snapshot of the database
// named name; ok is false for any other file.
func snapshotTime(name, file string) (time.Time, bool) {
	stamp, ok := strings.CutPrefix(file, name+"-")
	if !ok {
		return time.Time{}, false
	}
	stamp, ok = strings.CutSuffix(stamp, ".db")
	if !ok {
		return time.Time{}, false
	}
	at, err := time.Parse(backupTimeFormat, stamp)
	return at, err == nil
}

// retained is the snapshots, by their times, that stay: the newest of each
// of the last days UTC days, and of each of the last weeks ISO weeks, that
// have one.
func retained(times []time.Time, days, weeks int) map[time.Time]bool {
	sorted := slices.Clone(times)
	slices.SortFunc(sorted, func(a, b time.Time) int { return b.Compare(a) })
	keep := map[time.Time]bool{}
	seenDays := map[string]bool{}
	seenWeeks := map[[2]int]bool{}
	for _, at := range sorted {
		at = at.UTC()
		day := at.Format(time.DateOnly)
		if !seenDays[day] && len(seenDays) < days {
			keep[at] = true
		}
		seenDays[day] = true
		year, week := at.ISOWeek()
		if !seenWeeks[[2]int{year, week}] && len(seenWeeks) < weeks {
			keep[at] = true
		}
		seenWeeks[[2]int{year, week}] = true
	}
	return keep
}
