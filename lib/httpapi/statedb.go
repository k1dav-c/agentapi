package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	conv "github.com/coder/agentapi/lib/conversation"
	"github.com/coder/agentapi/lib/convstate"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/statedb"
)

// restoredState is what the state database gave back on start.
type restoredState struct {
	snapshot statedb.Snapshot
	// messages continue the restored conversation, whose session the
	// agent resumes.
	messages []conv.Message
	// resumeRef resumes the native agent's session.
	resumeRef string
	// state is the conversation's state that survived: the settings
	// chosen, a limit stop or a retry wait.
	state agentstate.StoredState
}

// restoreState connects the state database to emitter, which stores its
// changes there: it restores the stored conversation, or records the
// identity of a new one, and reports writes that fail as agent errors. It
// does nothing without a state database.
func restoreState(config ServerConfig, db *statedb.DB, emitter *convstate.EventEmitter, logger *slog.Logger) (restoredState, error) {
	if db == nil {
		return restoredState{}, nil
	}
	snap, err := db.LoadRecent(config.hotTasks())
	if err != nil {
		return restoredState{}, fmt.Errorf("load state database: %w", err)
	}
	if err := checkRestoredIdentity(snap, config); err != nil {
		return restoredState{}, err
	}
	db.OnWriteError(func(err error) {
		if errors.Is(err, statedb.ErrChangesDropped) {
			emitter.EmitError(fmt.Sprintf("Failed to save the conversation in the state database; changes were dropped and won't survive a restart: %v", err), conv.ErrorLevelError)
			return
		}
		// The changes are kept and tried again: nothing is lost unless
		// AgentAPI stops before a write succeeds.
		emitter.EmitError(fmt.Sprintf("Failed to save the conversation in the state database; trying again, and the latest changes won't survive a restart until it works: %v", err), conv.ErrorLevelWarning)
	})
	db.OnWriteRecovered(func() {
		emitter.EmitError("Saving the conversation in the state database works again.", conv.ErrorLevelWarning)
	})
	if snap.Empty() {
		db.SetMeta(statedb.MetaAgentType, string(config.AgentType))
		db.SetMeta(statedb.MetaTransport, string(instanceapi.TransportNative))
		db.SetMeta(statedb.MetaCWD, config.CWD)
		db.SetSeq(emitter.Epoch(), 0)
		return restoredState{snapshot: snap}, nil
	}
	state := emitterStateFromSnapshot(snap, logger)
	if config.Native.RetriesOff() && state.Stored.RetryWait != nil {
		// Retries were turned off since: the queue doesn't wait.
		state.Stored.RetryWait = nil
		db.SetStoredState(state.Stored)
	}
	if !snap.Clean {
		// The changes AgentAPI made just before it crashed may be missing,
		// and the next ones would reuse their seqs: clients that saw them
		// must not resume their cache, so the conversation gets a new epoch.
		state.Epoch = convstate.NewEpoch()
		db.SetSeq(state.Epoch, state.Seq)
		logger.Warn("The state database was not closed cleanly; clients reload the conversation")
	}
	emitter.Restore(state)
	// The agent that asked is gone; its requests can't be answered.
	now := config.Clock.Now()
	for _, r := range emitter.Requests() {
		if r.Status == agentstate.RequestStatusPending {
			r.Status = agentstate.RequestStatusExpired
			r.Capability = agentstate.ResponseNotResumable
			r.ClosedAt = &now
			emitter.EmitRequest(r)
		}
	}
	logger.Info("Restored conversation from the state database", "messages", len(state.Messages), "resume", state.SessionRef != "")
	return restoredState{snapshot: snap, messages: state.Messages, resumeRef: state.SessionRef, state: state.Stored}, nil
}

// transportPTY is the transport AgentAPI 2 kept in the state database of a
// PTY agent.
const transportPTY = "pty"

// checkRestoredIdentity refuses a state database written for another agent
// or directory: resuming its session would continue the wrong work. One
// AgentAPI 2 wrote for a PTY agent is refused too: its conversation has no
// session to resume.
func checkRestoredIdentity(snap statedb.Snapshot, config ServerConfig) error {
	if snap.Empty() {
		return nil
	}
	transport := snap.Meta[statedb.MetaTransport]
	if transport == transportPTY {
		return fmt.Errorf("the state database holds a conversation of AgentAPI 2's PTY transport, which this AgentAPI can't continue; use another --state-db or remove it")
	}
	if transport != string(instanceapi.TransportNative) {
		return fmt.Errorf("the state database belongs to another session (%s is %q, not %q); use another --state-db or remove it", statedb.MetaTransport, transport, instanceapi.TransportNative)
	}
	for key, want := range map[string]string{
		statedb.MetaAgentType: string(config.AgentType),
		statedb.MetaCWD:       config.CWD,
	} {
		if got := snap.Meta[key]; got != want {
			return fmt.Errorf("the state database belongs to another session (%s is %q, not %q); use another --state-db or remove it", key, got, want)
		}
	}
	return nil
}

func emitterStateFromSnapshot(snap statedb.Snapshot, logger *slog.Logger) convstate.EmitterState {
	state := convstate.EmitterState{
		Epoch:         snap.Meta[statedb.MetaEpoch],
		Seq:           snap.Seq(),
		SessionEvents: snap.Events,
		SessionName:   snap.Meta[statedb.MetaSessionName],
		SessionRef:    snap.Meta[statedb.MetaSessionRef],
		RichBase:      snap.RichBase,
		Cold:          snap.Window.Cold,
		HotTask:       snap.Window.Task,
		HotTime:       snap.Window.Start,
		ColdSeq:       snap.Window.ColdSeq,
	}
	stored, err := snap.StoredState()
	if err != nil {
		// What can't be read is left out: the agent starts with its own
		// settings, and nothing holds the queue.
		logger.Warn("Ignoring part of the stored conversation state", "error", err)
	}
	state.Stored = stored
	if seen, err := time.Parse(time.RFC3339Nano, snap.Meta[statedb.MetaSeenAt]); err == nil {
		state.SeenAt = seen
	}
	for _, m := range snap.Messages {
		state.Messages = append(state.Messages, m.Message)
		state.MessageSeqs = append(state.MessageSeqs, m.Seq)
		state.Seq = max(state.Seq, m.Seq)
	}
	for _, m := range snap.RichMessages {
		state.RichMessages = append(state.RichMessages, m.Message)
		state.RichSeqs = append(state.RichSeqs, m.Seq)
		state.Seq = max(state.Seq, m.Seq)
	}
	for _, r := range snap.Requests {
		state.Requests = append(state.Requests, r.State)
		state.RequestSeqs = append(state.RequestSeqs, r.Seq)
		state.Seq = max(state.Seq, r.Seq)
	}
	for _, t := range snap.Tasks {
		var task instanceapi.Task
		if err := json.Unmarshal(t.Data, &task); err != nil {
			// The task is derived again from its message.
			continue
		}
		state.Tasks = append(state.Tasks, task)
		state.TaskSeqs = append(state.TaskSeqs, t.Seq)
		state.Seq = max(state.Seq, t.Seq)
	}
	return state
}

// restoreQueue puts the stored queue back. Called before the server runs.
func (s *Server) restoreQueue(snap statedb.Snapshot) {
	queued := make([]convstate.QueuedMessage, len(snap.Queue))
	lastID := snap.NextQueueID()
	for i, q := range snap.Queue {
		queued[i] = convstate.QueuedMessage{ID: q.ID, Content: q.Content, Time: q.Time}
		lastID = max(lastID, q.ID)
	}
	// Stored already: the restore isn't written back.
	s.queueStore.restored(queued, lastID)
	s.queue.Restore(queued, snap.NextQueueID())
}

// queueStore keeps the message queue in the state database (db, nil
// without one).
type queueStore struct {
	db *statedb.DB
	// mu guards what store last stored in db: the queue, its last ID and
	// the version of the queue they are.
	mu      sync.Mutex
	saved   []convstate.QueuedMessage
	savedID int
	version uint64
}

// restored records that db holds queued, with lastID, already.
func (q *queueStore) restored(queued []convstate.QueuedMessage, lastID int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.saved, q.savedID = slices.Clone(queued), lastID
}

// store stores the queue, as of its version-th change, unless it is
// stored already or a later change was. The queue's onChange calls it
// after every change: the state database's write of the queue replaces
// the one still pending, so changes in quick succession are written once.
func (q *queueStore) store(queued []convstate.QueuedMessage, lastID int, version uint64) {
	if q.db == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if version < q.version {
		return
	}
	q.version = version
	if lastID == q.savedID && slices.Equal(queued, q.saved) {
		return
	}
	stored := make([]statedb.QueuedMessage, len(queued))
	for i, m := range queued {
		stored[i] = statedb.QueuedMessage{ID: m.ID, Content: m.Content, Time: m.Time}
	}
	q.db.PutQueue(stored, lastID)
	q.saved = queued
	q.savedID = lastID
}

// persistQueue stores the queue if it changed since it was last stored:
// the store does after every change, and Stop and SaveState check once
// more.
func (s *Server) persistQueue() {
	s.queueStore.store(s.queue.state())
}
