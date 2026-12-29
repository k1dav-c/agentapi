package tasks

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// StatusQueued is the status of a card the user handed out and whose agent
// hasn't started it: only the hub knows of it.
const StatusQueued = "queued"

const (
	// startSkew is how much earlier than the hub's clock an instance's may
	// say that it started a task handed out.
	startSkew = 5 * time.Minute
	// sentGrace is how long after it was sent a task may be neither in the
	// agent's queue nor started before its card says so (MarkGone).
	sentGrace = time.Minute
)

var (
	errOff    = errors.New("the hub keeps no tasks: turn them on in Hub settings → Tasks")
	errQueued = errors.New("the agent hasn't started the task")
)

// HandOut keeps a card for a task the user is about to send an instance,
// queued until the instance tells of a task with its text (claim), and
// returns its ID. redoOf is the card the task does again, or empty.
func (t *Tasks) HandOut(instance instanceapi.WebhookInstance, machine, prompt, redoOf string, now time.Time) (string, error) {
	if t.db == nil || !t.Enabled() {
		return "", errOff
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	id := hex.EncodeToString(random)
	prompt, _ = cut(prompt, maxPrompt)
	err := t.db.Update(func(tx *sql.Tx) error {
		thread := ""
		if redoOf != "" {
			var deleted int64
			var status string
			err := tx.QueryRow("SELECT deleted_at, status, thread FROM task_cards WHERE scope = ? AND id = ?", scopePersonal, redoOf).Scan(&deleted, &status, &thread)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				return errNotFound
			case err != nil:
				return err
			case deleted != 0:
				return errDeleted
			case status == StatusQueued:
				return errQueued
			case thread == "":
				thread = redoOf
			}
		}
		if _, err := tx.Exec(`INSERT INTO task_cards (id, scope, instance, instance_name, machine, agent, directory, session_id, session_name,
	message_id, status, started_at, ended_at, prompt, reply, reply_cut, errors, cost, handed_at, redo_of, thread)
VALUES (?, ?, ?, ?, ?, ?, ?, '', '', 0, ?, ?, 0, ?, '', 0, '', '', ?, ?, ?)`,
			id, scopePersonal, instance.ID, instance.Name, machine, string(instance.AgentType), instance.CWD,
			StatusQueued, now.UnixMilli(), prompt, now.UnixMilli(), redoOf, thread); err != nil {
			return err
		}
		return addEvent(tx, id, now, actionSent, actorOwner)
	})
	if err != nil {
		return "", err
	}
	t.changed()
	return id, nil
}

// claim makes the new card id, of a task c of instance, the one of the task
// the user handed out: the earliest queued one with its text. The queued
// card goes; its ID still finds this one.
func claim(tx *sql.Tx, id, instance string, c instanceapi.TaskCard) error {
	type queued struct {
		id, prompt, redoOf, thread string
		handed                     int64
	}
	var waiting []queued
	rows, err := tx.Query("SELECT id, prompt, redo_of, thread, handed_at FROM task_cards WHERE instance = ? AND status = 'queued' ORDER BY handed_at, id", instance)
	if err != nil {
		return err
	}
	for rows.Next() {
		var q queued
		if err := rows.Scan(&q.id, &q.prompt, &q.redoOf, &q.thread, &q.handed); err != nil {
			_ = rows.Close()
			return err
		}
		waiting = append(waiting, q)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	at := slices.IndexFunc(waiting, func(q queued) bool {
		return sameText(q.prompt, c.Prompt) && c.StartedAt.After(time.UnixMilli(q.handed).Add(-startSkew))
	})
	if at < 0 {
		return nil
	}
	q := waiting[at]
	if err := dropCard(tx, q.id); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE task_cards SET handed_at = ?, handoff = ?, redo_of = ?, thread = ? WHERE id = ?", q.handed, q.id, q.redoOf, q.thread, id); err != nil {
		return err
	}
	return addEvent(tx, id, time.UnixMilli(q.handed), actionSent, actorOwner)
}

// sameText reports whether a task's prompt, of which the instance sends the
// start and an ellipsis when it is long, is the text sent.
func sameText(sent, prompt string) bool {
	sent, prompt = strings.TrimSpace(sent), strings.TrimSpace(prompt)
	if sent == prompt {
		return true
	}
	start, short := strings.CutSuffix(prompt, "…")
	return short && start != "" && strings.HasPrefix(sent, start)
}

func dropCard(tx *sql.Tx, id string) error {
	if _, err := tx.Exec("DELETE FROM task_events WHERE card = ?", id); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM task_cards WHERE id = ?", id)
	return err
}

// addRounds gives each card of list that was done again, or does another
// again, the rounds of it.
func (t *Tasks) addRounds(list []TaskSummary) error {
	if len(list) == 0 {
		return nil
	}
	first := func(id, thread string) string {
		if thread != "" {
			return thread
		}
		return id
	}
	var args []any
	for _, c := range list {
		if c.DeletedAt == nil {
			args = append(args, first(c.ID, c.thread))
		}
	}
	if len(args) == 0 {
		return nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rounds := map[string][]TaskRound{}
	err := hubdb.Each(t.db.SQL(), "SELECT "+cardColumns+" FROM task_cards WHERE deleted_at = 0 AND (id IN ("+marks+") OR thread IN ("+marks+")) ORDER BY started_at, id", func(scan func(...any) error) error {
		c, err := scanCard(scan)
		if err != nil {
			return err
		}
		round := TaskRound{ID: c.ID, Status: c.Status, Prompt: excerpt(c.Prompt, nil), StartedAt: c.StartedAt, Review: c.Review, instance: c.Instance, serverID: c.serverID}
		if c.Cost != nil {
			round.USD = c.Cost.USD
		}
		key := first(c.ID, c.thread)
		rounds[key] = append(rounds[key], round)
		return nil
	}, append(slices.Clone(args), args...)...)
	if err != nil {
		return fmt.Errorf("read the tasks' rounds: %w", err)
	}
	for i, c := range list {
		if of := rounds[first(c.ID, c.thread)]; c.DeletedAt == nil && len(of) > 1 {
			// Each card its own: MarkGone writes to them.
			list[i].Rounds = slices.Clone(of)
		}
	}
	return nil
}
