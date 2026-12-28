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
	"github.com/coder/agentapi/lib/writeretry"
)

// flushInterval is how long changes may wait before they are written.
const flushInterval = 200 * time.Millisecond

// maxPending is how many pending changes are written without waiting for
// the next flush.
const maxPending = 256

// A batch of changes that fails to commit is kept, with the changes queued
// since, and tried again: 50 ms after the first failure, twice as long
// after each next one, up to 30 s (retryBackoff). Writes are reported failing
// (OnWriteError) once reportAfter attempts in a row failed, so a failure
// the next attempt gets past isn't shown to the user.
var retryBackoff = writeretry.Backoff{Base: 50 * time.Millisecond, Max: 30 * time.Second}

const reportAfter = 4

// maxKeptBytes bounds the memory the changes kept while writes fail take:
// each counts its encoded rows plus keptOverhead. Changes to the same row
// replace each other, so this is what the rows changed since writes began
// failing take (messages, rich messages with their tool output, timeline
// events, requests, tasks): far more than hours of work make, while a
// file that stays broken can't make the server hold an ever-growing copy
// of what it can't write. Past it the kept changes are dropped: logged,
// reported, and the file is left marked as not closed cleanly.
const maxKeptBytes = 64 << 20

// keptOverhead is what a kept change counts besides its rows: its key,
// its closure and its place in the queue.
const keptOverhead = 256

// On Close, a final write that fails is tried closeAttempts times in all,
// closeRetryDelay apart, and Close waits at most closeTimeout for it: an
// AgentAPI that stops doesn't hang on a file it can't write.
const (
	closeAttempts   = 3
	closeRetryDelay = 100 * time.Millisecond
	closeTimeout    = 10 * time.Second
)

// ErrChangesDropped is reported (OnWriteError) and returned by Close when
// changes that couldn't be written were given up, so the file misses them.
var ErrChangesDropped = errors.New("changes to the state database were dropped")

// op is a pending write. Ops with the same key replace each other while
// pending, so only the latest state of a row is written.
type op struct {
	key string
	// encode, when set, encodes the op's row the first time the op is
	// tried (see prepare); false leaves the row out. data is the row then,
	// kept for the next attempts, and size what the op's rows take.
	encode func() ([]byte, bool)
	data   []byte
	size   int
	// run writes the op, given data; nil writes nothing.
	run func(tx *sql.Tx, data []byte) error
}

// prepare encodes o's row if it wasn't yet, once.
func (o *op) prepare() {
	if o.encode == nil {
		return
	}
	data, ok := o.encode()
	o.encode = nil
	if !ok {
		o.run = nil
		return
	}
	o.data, o.size = data, len(data)
}

// enqueue adds a write; see enqueueLocked.
func (d *DB) enqueue(key string, run func(tx *sql.Tx, data []byte) error) {
	d.enqueueOp(op{key: key, run: run})
}

// enqueueData adds a write of data, encoded already.
func (d *DB) enqueueData(key string, data []byte, run func(tx *sql.Tx, data []byte) error) {
	d.enqueueOp(op{key: key, data: data, size: len(data), run: run})
}

// enqueueEncoded adds a write of a row encode returns, on the writing
// goroutine, the first time it is tried.
func (d *DB) enqueueEncoded(key string, encode func() ([]byte, bool), run func(tx *sql.Tx, data []byte) error) {
	d.enqueueOp(op{key: key, encode: encode, run: run})
}

// enqueueOp adds o; see enqueueLocked.
func (d *DB) enqueueOp(o op) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.addPendingLocked(o)
}

// enqueueLocked adds a write. A pending write with the same key is
// replaced: keyed writes store the latest state of what their key names. A
// write without a key changes rows other keys name (a truncation, a reset),
// so it is a barrier: writes queued after it are never moved before it.
// Caller holds d.mu.
func (d *DB) enqueueLocked(key string, run func(tx *sql.Tx, data []byte) error) {
	d.addPendingLocked(op{key: key, run: run})
}

// addPendingLocked adds o, a new write, unless the database is closed,
// and wakes the writer unless writes are failing. Caller holds d.mu.
func (d *DB) addPendingLocked(o op) {
	if d.closed {
		return
	}
	d.addLocked(o)
	if d.retries.Failing() {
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
		d.pending[i] = o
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
func metaWrite(key, value string) func(*sql.Tx, []byte) error {
	return func(tx *sql.Tx, _ []byte) error {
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
// first tried, on the writing goroutine: the emitter calls PutMessage with
// its lock held, on every update of a message that streams in, and of a
// message updated again before it was written only the latest is encoded.
// A write that fails is tried again with what was encoded.
func (d *DB) PutMessage(m conv.Message, seq uint64) {
	// Once encoded, a kept write holds the row, not m.
	id := m.Id
	encode := func() ([]byte, bool) { return d.encode("message", m) }
	d.enqueueEncoded("message:"+strconv.Itoa(id), encode, func(tx *sql.Tx, data []byte) error {
		_, err := tx.Exec("INSERT INTO messages(id, seq, data) VALUES(?, ?, ?) ON CONFLICT(id) DO UPDATE SET seq = excluded.seq, data = excluded.data", id, seq, data)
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
	d.enqueue("", func(tx *sql.Tx, _ []byte) error {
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
	d.enqueue("task:"+strconv.Itoa(id), func(tx *sql.Tx, _ []byte) error {
		_, err := tx.Exec("DELETE FROM tasks WHERE id = ?", id)
		return err
	})
}

// PutTask stores the task the user's message id started, as data (JSON).
func (d *DB) PutTask(id int, data []byte, seq uint64) {
	d.enqueueData("task:"+strconv.Itoa(id), data, func(tx *sql.Tx, data []byte) error {
		_, err := tx.Exec(`INSERT INTO tasks(id, seq, data) VALUES(?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET seq = excluded.seq, data = excluded.data`, id, seq, data)
		return err
	})
}

// PutRichMessage stores the rich message at position pos. Like a message,
// it is encoded when it is first tried, and of a message updated again
// before it was written only the latest is encoded: a rich message that
// streams in is sent whole on every change. m is not copied either
// (copying the whole message on every change made a stream take quadratic
// time), so the caller must not change m, the blocks of its content or
// what they point to until it is encoded. The emitter never does: it
// replaces a stored rich message, and merging into one makes new content.
func (d *DB) PutRichMessage(pos int, m transcript.RichMessage, seq uint64) {
	encode := func() ([]byte, bool) { return d.encode("rich message", m) }
	d.enqueueEncoded("rich:"+strconv.Itoa(pos), encode, func(tx *sql.Tx, data []byte) error {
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
		d.enqueueData("event:"+strconv.Itoa(id), data, func(tx *sql.Tx, data []byte) error {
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
	d.enqueueData("request:"+id, data, func(tx *sql.Tx, data []byte) error {
		_, err := tx.Exec(`INSERT INTO requests(id, pos, seq, data)
			VALUES(?, (SELECT COALESCE(MAX(pos), 0) + 1 FROM requests), ?, ?)
			ON CONFLICT(id) DO UPDATE SET seq = excluded.seq, data = excluded.data`, id, seq, data)
		return err
	})
}

// DeleteRequest removes a request.
func (d *DB) DeleteRequest(id string) {
	d.enqueue("request:"+id, func(tx *sql.Tx, _ []byte) error {
		_, err := tx.Exec("DELETE FROM requests WHERE id = ?", id)
		return err
	})
}

// PutQueue replaces the stored queue.
func (d *DB) PutQueue(queue []QueuedMessage, nextID int) {
	encoded := make([][]byte, 0, len(queue))
	size := 0
	for _, q := range queue {
		data, err := json.Marshal(q)
		if err != nil {
			d.logger.Error("Failed to encode queued message for the state database", "error", err)
			return
		}
		encoded = append(encoded, data)
		size += len(data)
	}
	d.enqueueOp(op{key: queueKey, size: size, run: func(tx *sql.Tx, _ []byte) error {
		if _, err := tx.Exec("DELETE FROM queue"); err != nil {
			return err
		}
		for i, data := range encoded {
			if _, err := tx.Exec("INSERT INTO queue(pos, data) VALUES(?, ?)", i, data); err != nil {
				return err
			}
		}
		return nil
	}})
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
		// Keep meta, queue and outbox writes; the conversation rows are
		// deleted.
		if o.key == queueKey || strings.HasPrefix(o.key, metaKeyPrefix) || strings.HasPrefix(o.key, outboxKeyPrefix) {
			d.index[o.key] = len(kept)
			kept = append(kept, o)
		}
	}
	d.pending = kept
	d.enqueueLocked("", func(tx *sql.Tx, _ []byte) error {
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
	ticker := d.clock.NewTicker(flushInterval, "statedb", "flush")
	defer ticker.Stop()
	retry := d.clock.NewTimer(time.Hour, "statedb", "retry")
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
			retry.Reset(wait, "statedb", "retry")
			continue
		}
		_ = d.write()
		if wait := d.untilRetry(); wait > 0 {
			retry.Reset(wait, "statedb", "retry")
		}
	}
}

// untilRetry returns how long the next attempt waits after failed ones.
func (d *DB) untilRetry() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.retries.Wait()
}

// finalWrite writes what is pending as the database closes, trying a
// failing write closeAttempts times. What still isn't written then is
// given up, which Close reports.
func (d *DB) finalWrite() {
	err := d.write()
	for attempt := 1; err != nil && attempt < closeAttempts; attempt++ {
		pause := d.clock.NewTimer(closeRetryDelay, "statedb", "close-retry")
		<-pause.C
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
// again by the next write; see retryBackoff.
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
	r, recovered := d.retries.Succeeded(), d.onWriteRecovered
	d.mu.Unlock()
	if !r.Recovered() {
		return
	}
	d.logger.Info("Writing the state database works again", "failed_attempts", r.Failures)
	if r.Reported && recovered != nil {
		recovered()
	}
}

// failed notes that ops failed with err: it puts them back before the
// writes queued since, and schedules the next attempt. Past maxKeptBytes
// the changes are dropped instead.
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
	delay, reportNow := d.retries.Failed()
	kept, keptBytes := len(d.pending), 0
	for _, o := range d.pending {
		keptBytes += o.size + keptOverhead
	}
	dropped := keptBytes > d.maxKeptBytes
	reportErr := err
	if dropped {
		d.pending = nil
		d.index = make(map[string]int)
		reportErr = fmt.Errorf("%w: %d (%d bytes) kept while writes failed: %w", ErrChangesDropped, kept, keptBytes, err)
		d.lost = reportErr
		d.retries.MarkReported()
		reportNow = true
	}
	var report func(error)
	if reportNow {
		report = d.onWriteError
	}
	failures := d.retries.Failures()
	d.mu.Unlock()
	if dropped {
		d.logger.Error("Failed to write the state database; dropped the changes kept since writes began failing", "changes", kept, "bytes", keptBytes, "error", err)
	} else {
		d.logger.Warn("Failed to write the state database; keeping the changes and trying again", "attempt", failures, "changes", kept, "bytes", keptBytes, "retry_in", delay, "error", err)
	}
	if report != nil {
		report(reportErr)
	}
}

// apply runs ops in one transaction, which it commits when they all
// succeed. It encodes the rows of those not encoded yet first, in place:
// ops that fail are kept with their rows encoded, and counted by them.
func (d *DB) apply(ops []op) error {
	for i := range ops {
		ops[i].prepare()
	}
	tx, err := d.begin(d.db)
	if err != nil {
		return err
	}
	for _, o := range ops {
		if o.run == nil {
			continue
		}
		if err := o.run(tx, o.data); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// Flush writes the changes enqueued so far, now, even while failed writes
// wait for their next attempt. A failure is returned; the changes are kept
// and tried again as any failed write.
func (d *DB) Flush() error {
	return d.write()
}
