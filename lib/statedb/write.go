package statedb

import (
	"context"
	"database/sql"
	"encoding/json"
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

// A batch of changes that fails to commit is tried writeAttempts times in
// all, waiting retryDelay before the first retry and twice as long before
// each next one, before its changes are given up.
const (
	writeAttempts = 4
	retryDelay    = 50 * time.Millisecond
)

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
	switch i, ok := d.index[key]; {
	case key == "":
		d.index = make(map[string]int)
		d.pending = append(d.pending, op{run: run})
	case ok:
		d.pending[i].run = run
	default:
		d.index[key] = len(d.pending)
		d.pending = append(d.pending, op{key: key, run: run})
	}
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// OnWriteError sets a function that is called when changes are given up
// because they can't be written, once until writes succeed again. It is
// called on the writing goroutine with no lock held.
func (d *DB) OnWriteError(fn func(error)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.onWriteError = fn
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
	for {
		select {
		case <-ctx.Done():
			d.write()
			return
		case <-ticker.C:
			d.write()
		case <-d.wake:
			// Gather more changes before writing, unless there are many.
			d.mu.Lock()
			n := len(d.pending)
			d.mu.Unlock()
			if n >= maxPending {
				d.write()
			}
		}
	}
}

// write applies the pending writes in one transaction. A batch that fails
// is tried again before newer writes are taken, and given up after
// writeAttempts.
func (d *DB) write() {
	d.writeMu.Lock()
	d.mu.Lock()
	ops := d.pending
	d.pending = nil
	d.index = make(map[string]int)
	d.mu.Unlock()
	if len(ops) == 0 {
		d.writeMu.Unlock()
		return
	}
	err := d.apply(ops)
	for attempt, delay := 1, retryDelay; err != nil && attempt < writeAttempts; attempt, delay = attempt+1, delay*2 {
		d.logger.Warn("Failed to write the state database; trying again", "attempt", attempt, "error", err)
		time.Sleep(delay)
		err = d.apply(ops)
	}
	var report func(error)
	d.mu.Lock()
	if err != nil {
		d.lost = err
		if !d.failing {
			report = d.onWriteError
		}
	}
	d.failing = err != nil
	d.mu.Unlock()
	d.writeMu.Unlock()
	if err != nil {
		d.logger.Error("Failed to write the state database; changes are lost", "changes", len(ops), "error", err)
		if report != nil {
			report(err)
		}
	}
}

// apply runs ops in one transaction, which it commits when they all
// succeed.
func (d *DB) apply(ops []op) error {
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

// Flush writes the changes enqueued so far.
func (d *DB) Flush() {
	d.write()
}
