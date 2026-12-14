// Package statedb keeps a native session's conversation in a SQLite file so
// it survives AgentAPI restarts: messages, rich messages, timeline events,
// requests, the queue, and what is needed to resume the agent's session.
//
// Writes are asynchronous: callers enqueue changes, which a background
// goroutine applies in batched transactions. Close flushes what is pending.
package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/quartz"
	sqlite "modernc.org/sqlite" // SQLite driver without cgo.
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/transcript"
	"github.com/coder/agentapi/lib/writeretry"
)

// Meta keys.
const (
	MetaAgentType   = "agent_type"
	MetaTransport   = "transport"
	MetaCWD         = "cwd"
	MetaEpoch       = "epoch"
	metaSeq         = "seq"
	MetaSessionRef  = "session_ref"
	MetaSessionName = "session_name"
	// MetaState holds the part of the conversation's state that survives a
	// restart (agentstate.StoredState: the settings chosen, a limit stop, a
	// retry wait) as one JSON object with a version; see storedState. A
	// reset keeps it.
	MetaState = "conversation_state"
	// MetaWebhook holds the webhook settings changed through the API, as
	// JSON. A reset keeps them.
	MetaWebhook = "webhook"
	// AgentAPI 2's PTY transport also kept initial_prompt, the initial
	// prompt the conversation got, which nothing reads anymore.
	// MetaSeenAt is when a client last showed the conversation to the
	// user (RFC 3339), which tells a task that ended since as unread. A
	// reset keeps it.
	MetaSeenAt      = "seen_at"
	metaNextQueueID = "next_queue_id"
	// metaClean is set while the file is closed cleanly; see Snapshot.Clean.
	metaClean = "clean"
	// metaMinWriterSchema is the oldest schema that may write the file
	// (see migration.minWriter), and metaMinWriterVersion the release that
	// brought it; without them, any may. A migration that raises it
	// records them. metaWriterVersion is the AgentAPI that last closed the
	// file. AgentAPI 1.9.0 and earlier don't read them, and refuse any
	// schema newer than theirs.
	metaMinWriterSchema  = "min_writer_schema"
	metaMinWriterVersion = "min_writer_version"
	metaWriterVersion    = "writer_version"
)

// Keys of pending writes; see op.
const (
	metaKeyPrefix = "meta:"
	queueKey      = "queue"
)

// Task is a stored task, as the server encoded it, with the seq of its last
// change.
type Task struct {
	Data json.RawMessage
	Seq  uint64
}

// Message is a stored conversation message with the seq of its last change.
type Message struct {
	Message conv.Message
	Seq     uint64
}

// RichMessage is a stored rich message with the seq of its last change.
type RichMessage struct {
	Message transcript.RichMessage
	Seq     uint64
}

// Request is a stored request with the seq of its last change.
type Request struct {
	State agentstate.RequestState
	Seq   uint64
}

// QueuedMessage is a stored queued user message.
type QueuedMessage struct {
	ID      int       `json:"id"`
	Content string    `json:"content"`
	Time    time.Time `json:"time"`
}

// Snapshot is everything stored.
type Snapshot struct {
	Meta         map[string]string
	Messages     []Message
	RichMessages []RichMessage
	Events       []transcript.SessionEvent
	Requests     []Request
	Queue        []QueuedMessage
	// Tasks are stored as the server encoded them, in the order of their
	// IDs.
	Tasks []Task
	// RichBase is the stored position of RichMessages[0]. Window says what
	// LoadRecent left in the database.
	RichBase int
	Window   Window
	// Clean is set when the AgentAPI that wrote the file closed it. After a
	// crash it is not, and the last changes before the crash may be
	// missing.
	Clean bool
}

// Empty reports whether nothing was stored yet.
func (s Snapshot) Empty() bool { return len(s.Meta) == 0 }

// Seq returns the stored seq.
func (s Snapshot) Seq() uint64 {
	n, _ := strconv.ParseUint(s.Meta[metaSeq], 10, 64)
	return n
}

// NextQueueID returns the stored next queue ID.
func (s Snapshot) NextQueueID() int {
	n, _ := strconv.Atoi(s.Meta[metaNextQueueID])
	return n
}

// DB is an open state database.
type DB struct {
	db     *sql.DB
	logger *slog.Logger
	clock  quartz.Clock

	mu      sync.Mutex
	pending []op
	// preserveStoredState keeps a stored-state envelope this version couldn't
	// decode from being replaced by the default state restored from it.
	preserveStoredState bool
	// index maps the key of a pending op to its position, for ops queued
	// since the last keyless op.
	index  map[string]int
	wake   chan struct{}
	closed bool
	// lost is the error that made changes be given up. The file then
	// misses changes, so Close doesn't mark it clean. retries counts the
	// write attempts in a row that failed, when the next one is due, and
	// whether onWriteError was called for them.
	lost             error
	retries          *writeretry.State
	onWriteError     func(error)
	onWriteRecovered func()
	// begin starts a write's transaction; see WithBegin.
	begin func(*sql.DB) (*sql.Tx, error)
	done  chan struct{}
	stop  context.CancelFunc
	// writeMu serializes writes, so batches commit in the order they were
	// taken from pending.
	writeMu sync.Mutex

	// maxKeptBytes bounds the kept changes: the constant, or less in tests.
	maxKeptBytes int
}

// Option changes how Open opens a database.
type Option func(*options)

type options struct {
	clock        quartz.Clock
	begin        func(*sql.DB) (*sql.Tx, error)
	maxKeptBytes int
}

// WithClock sets the clock the writes are timed by: their batching, the
// retries of failed ones and how long Close waits. nil is the real clock.
func WithClock(clock quartz.Clock) Option {
	return func(o *options) { o.clock = clock }
}

// WithBegin sets how a write starts its transaction on the database: a
// write fails with the error begin returns. Tests use it to show what a
// file that can't be written does. nil is (*sql.DB).Begin.
func WithBegin(begin func(*sql.DB) (*sql.Tx, error)) Option {
	return func(o *options) { o.begin = begin }
}

// Open opens or creates the database at path, and its directory. Both are
// created accessible to their owner only: they hold the conversation. A
// file can be open in one AgentAPI at a time.
func Open(path string, logger *slog.Logger, opts ...Option) (*DB, error) {
	if logger == nil {
		logger = slog.Default()
	}
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if o.clock == nil {
		o.clock = quartz.NewReal()
	}
	if o.begin == nil {
		o.begin = (*sql.DB).Begin
	}
	if o.maxKeptBytes == 0 {
		o.maxKeptBytes = maxKeptBytes
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create state database directory: %w", err)
	}
	// SQLite creates the -wal file with the mode of the database file.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open state database: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("open state database: %w", err)
	}
	sqlDB, err := sql.Open("sqlite", dataSourceName(path))
	if err != nil {
		return nil, fmt.Errorf("open state database: %w", err)
	}
	// One connection: SQLite has one writer, and the pragmas and the lock
	// belong to the connection.
	sqlDB.SetMaxOpenConns(1)
	// In exclusive locking mode the lock of the first write is held until
	// the database is closed. Take it now, so a second AgentAPI fails here
	// instead of mixing its changes with this one's.
	if _, err := sqlDB.Exec("BEGIN IMMEDIATE; COMMIT"); err != nil {
		_ = sqlDB.Close()
		if isBusy(err) {
			return nil, fmt.Errorf("state database %s is %w", path, ErrInUse)
		}
		return nil, fmt.Errorf("open state database: %w", err)
	}
	if err := migrate(sqlDB); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("state database %s: %w", path, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &DB{
		db:      sqlDB,
		logger:  logger,
		clock:   o.clock,
		begin:   o.begin,
		index:   make(map[string]int),
		retries: writeretry.New(retryBackoff, reportAfter, o.clock),
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
		stop:    cancel,

		maxKeptBytes: o.maxKeptBytes,
	}
	go d.writeLoop(ctx)
	return d, nil
}

// dataSourceName returns the SQLite URI of the database at path.
// busy_timeout lets an AgentAPI that is still closing the file finish
// first. locking_mode(EXCLUSIVE) must come before journal_mode(WAL): the
// WAL index is then kept in memory rather than in a -shm file other
// processes could open.
func dataSourceName(path string) string {
	return fileURI(path) + "?_pragma=busy_timeout(1000)&_pragma=locking_mode(EXCLUSIVE)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
}

// fileURI returns the SQLite URI of the file at path, without parameters.
func fileURI(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	// ?, # and % have a meaning in a URI.
	return "file:" + strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23").Replace(path)
}

// isBusy reports whether err says that another connection holds the lock.
func isBusy(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_BUSY
}

// Load reads everything stored. Call it before any writes. From then on
// the file doesn't count as closed cleanly until Close.
func (d *DB) Load() (Snapshot, error) {
	return d.load(0)
}

// load is LoadRecent.
func (d *DB) load(hot int) (Snapshot, error) {
	snap := Snapshot{Meta: map[string]string{}}
	if err := d.loadMeta(&snap); err != nil {
		return snap, err
	}
	d.observeStoredState(snap)
	if err := scanRows(d, "messages", "SELECT seq, data FROM messages ORDER BY id", func(m conv.Message, seq uint64) {
		snap.Messages = append(snap.Messages, Message{Message: m, Seq: seq})
	}); err != nil {
		return snap, fmt.Errorf("read messages: %w", err)
	}
	if err := d.scanJSON("tasks", "SELECT seq, data FROM tasks ORDER BY id", func(seq uint64, data []byte) error {
		snap.Tasks = append(snap.Tasks, Task{Data: append(json.RawMessage(nil), data...), Seq: seq})
		return nil
	}); err != nil {
		return snap, fmt.Errorf("read tasks: %w", err)
	}
	w, err := d.windowOf(snap.Tasks, hot)
	if err != nil {
		return snap, fmt.Errorf("find the latest tasks: %w", err)
	}
	snap.Window = w
	// The rich messages are stored by their place in the conversation: the
	// first one read is at RichBase, the next at RichBase+1 and so on.
	var base sql.NullInt64
	if err := d.db.QueryRow("SELECT MIN(pos) FROM rich_messages WHERE pos >= ?", w.RichPos).Scan(&base); err != nil {
		return snap, fmt.Errorf("read rich messages: %w", err)
	}
	snap.RichBase = w.RichPos
	if base.Valid {
		snap.RichBase = int(base.Int64)
	}
	if err := scanRows(d, "rich_messages", "SELECT seq, data FROM rich_messages WHERE pos >= ? ORDER BY pos", func(m transcript.RichMessage, seq uint64) {
		snap.RichMessages = append(snap.RichMessages, RichMessage{Message: m, Seq: seq})
	}, w.RichPos); err != nil {
		return snap, fmt.Errorf("read rich messages: %w", err)
	}
	if err := scanRows(d, "session_events", "SELECT 0, data FROM session_events WHERE id >= ? ORDER BY id", func(e transcript.SessionEvent, _ uint64) {
		snap.Events = append(snap.Events, e)
	}, w.EventID); err != nil {
		return snap, fmt.Errorf("read timeline: %w", err)
	}
	if err := scanRows(d, "requests", "SELECT seq, data FROM requests ORDER BY pos", func(r agentstate.RequestState, seq uint64) {
		snap.Requests = append(snap.Requests, Request{State: r, Seq: seq})
	}); err != nil {
		return snap, fmt.Errorf("read requests: %w", err)
	}
	if err := scanRows(d, "queue", "SELECT 0, data FROM queue ORDER BY pos", func(q QueuedMessage, _ uint64) {
		snap.Queue = append(snap.Queue, q)
	}); err != nil {
		return snap, fmt.Errorf("read queue: %w", err)
	}
	if _, err := d.db.Exec("DELETE FROM meta WHERE key = ?", metaClean); err != nil {
		return snap, fmt.Errorf("mark the state database as open: %w", err)
	}
	return snap, nil
}

// loadMeta reads the meta table into snap: whether the file was closed
// cleanly, and the conversation's values.
func (d *DB) loadMeta(snap *Snapshot) error {
	rows, err := d.db.Query("SELECT key, value FROM meta")
	if err != nil {
		return fmt.Errorf("read meta: %w", err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			_ = rows.Close()
			return err
		}
		snap.Meta[k] = v
	}
	if err := closeRows(rows); err != nil {
		return err
	}
	_, snap.Clean = snap.Meta[metaClean]
	// What the schema's versions take isn't the conversation's.
	for _, key := range []string{metaClean, metaMinWriterSchema, metaMinWriterVersion, metaWriterVersion} {
		delete(snap.Meta, key)
	}
	return nil
}

// scanRows is scanJSON for rows whose data is a T in JSON, which it passes
// to add with the row's seq.
func scanRows[T any](d *DB, table, query string, add func(v T, seq uint64), args ...any) error {
	return d.scanJSON(table, query, func(seq uint64, data []byte) error {
		var v T
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		add(v, seq)
		return nil
	}, args...)
}

// scanJSON calls decode with every row query returns from table. A row
// decode fails on is skipped with a warning: the rest of the conversation
// is worth more than one broken row, and a server that doesn't start
// shows none of it.
func (d *DB) scanJSON(table, query string, decode func(seq uint64, data []byte) error, args ...any) error {
	rows, err := d.db.Query(query, args...)
	if err != nil {
		return err
	}
	skipped := 0
	var skipErr error
	for rows.Next() {
		var seq uint64
		var data []byte
		if err := rows.Scan(&seq, &data); err != nil {
			_ = rows.Close()
			return err
		}
		if err := decode(seq, data); err != nil {
			skipped++
			skipErr = err
		}
	}
	if skipped > 0 {
		d.logger.Warn("Skipped rows of the state database that can't be read", "table", table, "rows", skipped, "error", skipErr)
	}
	return closeRows(rows)
}

func closeRows(rows *sql.Rows) error {
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	return rows.Close()
}

// Close writes what is pending and closes the database. Unless changes
// were lost, the file is marked as closed cleanly (see Snapshot.Clean).
// Changes that couldn't be written are reported in the error (wrapping
// ErrChangesDropped). A write that keeps failing is tried a few times;
// Close gives up waiting for it after closeTimeout, leaving the file open
// until the process exits.
func (d *DB) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	// Later writes are ignored; the write loop writes the pending ones.
	d.closed = true
	d.mu.Unlock()
	d.stop()
	timeout := d.clock.NewTimer(closeTimeout, "statedb", "close")
	defer timeout.Stop()
	select {
	case <-d.done:
	case <-timeout.C:
		// The write hangs. Closing the connection would wait for it too.
		return fmt.Errorf("%w: the final write did not finish in %s", ErrChangesDropped, closeTimeout)
	}
	d.mu.Lock()
	lost := d.lost
	d.mu.Unlock()
	var errs []error
	if lost != nil {
		errs = append(errs, lost)
	} else if err := d.apply([]op{{run: metaWrite(metaClean, "1")}, {run: metaWrite(metaWriterVersion, version.Version)}}); err != nil {
		errs = append(errs, fmt.Errorf("mark the state database as closed: %w", err))
	}
	if err := d.db.Close(); err != nil {
		errs = append(errs, fmt.Errorf("close state database: %w", err))
	}
	return errors.Join(errs...)
}
