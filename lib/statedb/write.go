package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/transcript"
)

// flushInterval is how long changes may wait before they are written.
const flushInterval = 200 * time.Millisecond

// maxPending is how many pending changes are written without waiting for
// the next flush.
const maxPending = 256

// A batch of changes that fails to commit is kept, with the changes queued
// since, and tried again: retryDelay after the first failure, twice as long
// after each next one, up to maxRetryDelay. Writes are reported failing
// (OnWriteError) once reportAfter attempts in a row failed, so a failure
// the next attempt gets past isn't shown to the user.
const (
	retryDelay    = 50 * time.Millisecond
	maxRetryDelay = 30 * time.Second
	reportAfter   = 4
)

// maxKept bounds the changes kept while writes fail. Changes to the same
// row replace each other, so this counts rows (messages, rich messages,
// timeline events, requests, tasks) changed since writes began failing:
// far more than hours of work make, while a file that stays broken can't
// make the server hold an ever-growing copy of what it can't write. Past
// it the kept changes are dropped: logged, reported, and the file is left
// marked as not closed cleanly.
const maxKept = 20000

// On Close, a final write that fails is tried closeAttempts times in all,
// closeRetryDelay apart, and Close waits at most closeTimeout for it: an
// AgentAPI that stops doesn't hang on a file it can't write.
const (
	closeAttempts   = 3
	closeRetryDelay = 100 * time.Millisecond
)

// closeTimeout is a variable for tests.
var closeTimeout = 10 * time.Second

// ErrChangesDropped is reported (OnWriteError) and returned by Close when
// changes that couldn't be written were given up, so the file misses them.
var ErrChangesDropped = errors.New("changes to the state database were dropped")

// op is a pending write. Ops with the same key replace each other while
// pending, so only the latest state of a row is written.
type op struct {
	key string
	run func(*sql.Tx) error
}

// enqueue adds a write; see enqueueLocked.
func (d *DB) enqueue(key string, run func(*sql.Tx) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.enqueueLocked(key, run)
}

// enqueueLocked adds a write. A pending write with the same key is
// replaced: keyed writes store the latest state of what their key names. A
// write without a key changes rows other keys name (a truncation, a reset),
// so it is a barrier: writes queued after it are never moved before it.
// Caller holds d.mu.
func (d *DB) enqueueLocked(key string, run func(*sql.Tx) error) {
	if d.closed {
		return
	}
	d.addLocked(op{key: key, run: run})
	if d.failures > 0 {
		// Writes are failing: the next attempt waits for its backoff.
		return
	}
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// addLocked adds o to the pending writes, merged as enqueueLocked says.
// Caller holds d.mu.
func (d *DB) addLocked(o op) {
	switch i, ok := d.index[o.key]; {
	case o.key == "":
		d.index = make(map[string]int)
		d.pending = append(d.pending, o)
	case ok:
		d.pending[i].run = o.run
	default:
		d.index[o.key] = len(d.pending)
		d.pending = append(d.pending, o)
	}
}

// OnWriteError sets a function that is called when writes fail: once
// reportAfter attempts in a row failed, then not again until writes
// succeed, and whenever kept changes are dropped (the error then wraps
// ErrChangesDropped). Failed changes are kept and tried again until then.
// It is called on the writing goroutine with no lock held.
func (d *DB) OnWriteError(fn func(error)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.onWriteError = fn
}

// OnWriteRecovered sets a function that is called when writes succeed
// again after OnWriteError's function was called. It is called on the
// writing goroutine with no lock held.
func (d *DB) OnWriteRecovered(fn func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.onWriteRecovered = fn
}

// SetMeta stores a meta value.
func (d *DB) SetMeta(key, value string) {
	d.enqueue(metaKeyPrefix+key, metaWrite(key, value))
}

// metaWrite returns the write that stores a meta value.
func metaWrite(key, value string) func(*sql.Tx) error {
	return func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", key, value)
		return err
	}
}

// SetSessionRef stores what resumes the agent's session.
func (d *DB) SetSessionRef(ref string) { d.SetMeta(MetaSessionRef, ref) }

// SetSessionName stores the name the agent gave the session.
func (d *DB) SetSessionName(name string) { d.SetMeta(MetaSessionName, name) }

// SetSeenAt stores when a client last showed the conversation.
func (d *DB) SetSeenAt(at time.Time) {
	d.SetMeta(MetaSeenAt, at.UTC().Format(time.RFC3339Nano))
}

// SetSeq stores the latest change sequence of epoch.
func (d *DB) SetSeq(epoch string, seq uint64) {
	d.SetMeta(MetaEpoch, epoch)
	d.SetMeta(metaSeq, strconv.FormatUint(seq, 10))
}

// PutMessage stores a conversation message. It is encoded when it is
// written, on the writing goroutine: the emitter calls PutMessage with its
// lock held, on every update of a message that streams in, and of a
// message updated again before it was written only the latest is encoded.
func (d *DB) PutMessage(m conv.Message, seq uint64) {
	d.enqueue("message:"+strconv.Itoa(m.Id), func(tx *sql.Tx) error {
		data, ok := d.encode("message", m)
		if !ok {
			return nil
		}
		_, err := tx.Exec("INSERT INTO messages(id, seq, data) VALUES(?, ?, ?) ON CONFLICT(id) DO UPDATE SET seq = excluded.seq, data = excluded.data", m.Id, seq, data)
		return err
	})
}

// encode encodes v, a what, as JSON, or logs why it can't; a row that
// can't be encoded is left out rather than failing the others.
func (d *DB) encode(what string, v any) ([]byte, bool) {
	data, err := json.Marshal(v)
	if err != nil {
		d.logger.Error("Failed to encode a "+what+" for the state database", "error", err)
		return nil, false
	}
	return data, true
}

// TruncateMessages removes the messages with an ID of at least fromID.
func (d *DB) TruncateMessages(fromID int) {
	d.enqueue("", func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM messages WHERE id >= ?", fromID); err != nil {
			return err
		}
		// A task goes with the message that started it.
		_, err := tx.Exec("DELETE FROM tasks WHERE id >= ?", fromID)
		return err
	})
}

// DeleteTask removes the task the user's message id started.
func (d *DB) DeleteTask(id int) {
	d.enqueue("task:"+strconv.Itoa(id), func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM tasks WHERE id = ?", id)
		return err
	})
}

// PutTask stores the task the user's message id started, as data (JSON).
func (d *DB) PutTask(id int, data []byte, seq uint64) {
	d.enqueue("task:"+strconv.Itoa(id), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO tasks(id, seq, data) VALUES(?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET seq = excluded.seq, data = excluded.data`, id, seq, data)
		return err
	})
}

// PutRichMessage stores the rich message at position pos. Like a message,
// it is encoded when it is written, and of a message updated again before
// it was written only the latest is encoded: a rich message that streams
// in is sent whole on every change. m is not copied either (copying the
// whole message on every change made a stream take quadratic time), so
// the caller must not change m, the blocks of its content or what they
// point to once PutRichMessage returned. The emitter never does: it
// replaces a stored rich message, and merging into one makes new content.
func (d *DB) PutRichMessage(pos int, m transcript.RichMessage, seq uint64) {
	d.enqueue("rich:"+strconv.Itoa(pos), func(tx *sql.Tx) error {
		data, ok := d.encode("rich message", m)
		if !ok {
			return nil
		}
		_, err := tx.Exec("INSERT INTO rich_messages(pos, seq, data) VALUES(?, ?, ?) ON CONFLICT(pos) DO UPDATE SET seq = excluded.seq, data = excluded.data", pos, seq, data)
		return err
	})
}

// AppendSessionEvents stores timeline events.
func (d *DB) AppendSessionEvents(events []transcript.SessionEvent) {
	for _, e := range events {
		data, err := json.Marshal(e)
		if err != nil {
			d.logger.Error("Failed to encode timeline event for the state database", "error", err)
			continue
		}
		id := e.EventID
		d.enqueue("event:"+strconv.Itoa(id), func(tx *sql.Tx) error {
			_, err := tx.Exec("INSERT INTO session_events(id, data) VALUES(?, ?) ON CONFLICT(id) DO UPDATE SET data = excluded.data", id, data)
			return err
		})
	}
}

// PutRequest stores a request. pos orders requests by when they were
// first stored.
func (d *DB) PutRequest(state agentstate.RequestState, seq uint64) {
	data, err := json.Marshal(state)
	if err != nil {
		d.logger.Error("Failed to encode request for the state database", "error", err)
		return
	}
	id := state.ID
	d.enqueue("request:"+id, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO requests(id, pos, seq, data)
			VALUES(?, (SELECT COALESCE(MAX(pos), 0) + 1 FROM requests), ?, ?)
			ON CONFLICT(id) DO UPDATE SET seq = excluded.seq, data = excluded.data`, id, seq, data)
		return err
	})
}

// DeleteRequest removes a request.
func (d *DB) DeleteRequest(id string) {
	d.enqueue("request:"+id, func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM requests WHERE id = ?", id)
		return err
	})
}

// PutQueue replaces the stored queue.
func (d *DB) PutQueue(queue []QueuedMessage, nextID int) {
	encoded := make([][]byte, 0, len(queue))
	for _, q := range queue {
		data, err := json.Marshal(q)
		if err != nil {
			d.logger.Error("Failed to encode queued message for the state database", "error", err)
			return
		}
		encoded = append(encoded, data)
	}
	d.enqueue(queueKey, func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM queue"); err != nil {
			return err
		}
		for i, data := range encoded {
			if _, err := tx.Exec("INSERT INTO queue(pos, data) VALUES(?, ?)", i, data); err != nil {
				return err
			}
		}
		return nil
	})
	d.SetMeta(metaNextQueueID, strconv.Itoa(nextID))
}

// Reset removes the conversation (messages, rich messages, timeline,
// requests) and the session ref, keeping the agent identity. Pending
// writes of the old conversation are dropped.
func (d *DB) Reset(epoch string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	kept := d.pending[:0]
	d.index = make(map[string]int)
	for _, o := range d.pending {
		// Keep meta and queue writes; the conversation rows are deleted.
		if o.key == queueKey || strings.HasPrefix(o.key, metaKeyPrefix) {
			d.index[o.key] = len(kept)
			kept = append(kept, o)
		}
	}
	d.pending = kept
	d.enqueueLocked("", func(tx *sql.Tx) error {
		for _, table := range []string{"messages", "rich_messages", "session_events", "requests", "tasks"} {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return err
			}
		}
		_, err := tx.Exec("DELETE FROM meta WHERE key IN (?, ?)", MetaSessionRef, MetaSessionName)
		return err
	})
	d.enqueueLocked(metaKeyPrefix+MetaEpoch, metaWrite(MetaEpoch, epoch))
}

func (d *DB) writeLoop(ctx context.Context) {
	defer close(d.done)
	ticker := time.NewTicker(flushInterval)
	defer ticker.Stop()
	retry := time.NewTimer(time.Hour)
	retry.Stop()
	defer retry.Stop()
	for {
		select {
		case <-ctx.Done():
			d.finalWrite()
			return
		case <-ticker.C:
		case <-retry.C:
		case <-d.wake:
			// Gather more changes before writing, unless there are many.
			d.mu.Lock()
			n := len(d.pending)
			d.mu.Unlock()
			if n < maxPending {
				continue
			}
		}
		// While writes fail, the next attempt waits for its backoff.
		if wait := d.untilRetry(); wait > 0 {
			retry.Reset(wait)
			continue
		}
		_ = d.write()
		if wait := d.untilRetry(); wait > 0 {
			retry.Reset(wait)
		}
	}
}

// untilRetry returns how long the next attempt waits after failed ones.
func (d *DB) untilRetry() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	return max(0, time.Until(d.nextTry))
}

// finalWrite writes what is pending as the database closes, trying a
// failing write closeAttempts times. What still isn't written then is
// given up, which Close reports.
func (d *DB) finalWrite() {
	err := d.write()
	for attempt := 1; err != nil && attempt < closeAttempts; attempt++ {
		time.Sleep(closeRetryDelay)
		err = d.write()
	}
	if err == nil {
		return
	}
	d.mu.Lock()
	n := len(d.pending)
	d.pending = nil
	d.index = make(map[string]int)
	d.lost = fmt.Errorf("%w: %d not written: %w", ErrChangesDropped, n, err)
	d.mu.Unlock()
}

// write applies the pending writes in one transaction. A batch that fails
// is put back before the writes queued since, merged with them, and tried
// again by the next write; see retryDelay.
func (d *DB) write() error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	d.mu.Lock()
	ops := d.pending
	d.pending = nil
	d.index = make(map[string]int)
	d.mu.Unlock()
	if len(ops) == 0 {
		return nil
	}
	err := d.apply(ops)
	if err == nil {
		d.succeeded()
		return nil
	}
	d.failed(ops, err)
	return fmt.Errorf("write the state database: %w", err)
}

// succeeded notes a write that went through, after failed ones maybe.
func (d *DB) succeeded() {
	d.mu.Lock()
	failures, reported, recovered := d.failures, d.reported, d.onWriteRecovered
	d.failures = 0
	d.reported = false
	d.nextTry = time.Time{}
	d.mu.Unlock()
	if failures == 0 {
		return
	}
	d.logger.Info("Writing the state database works again", "failed_attempts", failures)
	if reported && recovered != nil {
		recovered()
	}
}

// failed notes that ops failed with err: it puts them back before the
// writes queued since, and schedules the next attempt. Past maxKept the
// changes are dropped instead.
func (d *DB) failed(ops []op, err error) {
	d.mu.Lock()
	newer := d.pending
	d.pending = nil
	d.index = make(map[string]int)
	for _, o := range ops {
		d.addLocked(o)
	}
	for _, o := range newer {
		d.addLocked(o)
	}
	d.failures++
	delay := min(retryDelay<<min(d.failures-1, 20), maxRetryDelay)
	d.nextTry = time.Now().Add(delay)
	kept := len(d.pending)
	dropped := kept > maxKept
	var report func(error)
	reportErr := err
	if dropped {
		d.pending = nil
		d.index = make(map[string]int)
		reportErr = fmt.Errorf("%w: %d kept while writes failed: %w", ErrChangesDropped, kept, err)
		d.lost = reportErr
		d.reported = true
		report = d.onWriteError
	} else if d.failures >= reportAfter && !d.reported {
		d.reported = true
		report = d.onWriteError
	}
	failures := d.failures
	d.mu.Unlock()
	if dropped {
		d.logger.Error("Failed to write the state database; dropped the changes kept since writes began failing", "changes", kept, "error", err)
	} else {
		d.logger.Warn("Failed to write the state database; keeping the changes and trying again", "attempt", failures, "changes", kept, "retry_in", delay, "error", err)
	}
	if report != nil {
		report(reportErr)
	}
}

// apply runs ops in one transaction, which it commits when they all
// succeed. A test's applyHook can fail it.
func (d *DB) apply(ops []op) error {
	d.mu.Lock()
	hook := d.applyHook
	d.mu.Unlock()
	if hook != nil {
		if err := hook(); err != nil {
			return err
		}
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	for _, o := range ops {
		if err := o.run(tx); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// FailWritesForTest makes every write fail with what fn returns, while it
// returns an error; nil restores normal writes. Tests outside this package
// use it to show how a server reports a file it can't write.
func (d *DB) FailWritesForTest(fn func() error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.applyHook = fn
}

// Flush writes the changes enqueued so far, now, even while failed writes
// wait for their next attempt. A failure is returned; the changes are kept
// and tried again as any failed write.
func (d *DB) Flush() error {
	return d.write()
}
