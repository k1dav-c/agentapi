package tasks

import (
	"cmp"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

const (
	// scopePersonal is the scope of the tasks of the user's own instances,
	// the only one so far.
	scopePersonal = "personal"
	// enabledKey is the meta row that says the hub keeps no cards ("0").
	enabledKey = "tasks_enabled"
	// agentsKey is the meta row that says agents may look the cards up ("1").
	agentsKey = "tasks_agents"
	// The bounds of a card's texts, in bytes.
	maxPrompt = 4 << 10
	maxName   = 1 << 10
	maxErrors = 20
	maxNote   = 2000
	// maxFuture is how far ahead of the hub's clock a task may start.
	maxFuture = 24 * time.Hour
	// excerptRunes is how much of a reply the list shows.
	excerptRunes = 400
	// maxWords bounds the words of a search.
	maxWords = 10
)

// The actions of a card's events.
const (
	actionSent     = "sent"
	actionStarted  = "started"
	actionReviewed = "reviewed"
	actionDeleted  = "deleted"
	// actorOwner is the hub's user; an instance's events name its ID.
	actorOwner = "owner"
)

// Verdicts are what a review says of a task.
var Verdicts = []string{"accepted", "redo", "abandoned"}

var (
	errNotFound = errors.New("no such task")
	errDeleted  = errors.New("the task was deleted")
)

// Tasks are the hub's task cards.
type Tasks struct {
	// db keeps them; nil keeps none.
	db *hubdb.DB

	mu      sync.Mutex
	enabled bool
	// agents: agents on the joined machines may look the cards up.
	agents bool
	notify func()
}

// New returns the task cards db keeps (nil keeps none).
func New(db *hubdb.DB) (*Tasks, error) {
	t := &Tasks{db: db}
	if db == nil {
		return t, nil
	}
	value, err := hubdb.GetMeta(db.SQL(), enabledKey)
	if err != nil {
		return nil, fmt.Errorf("the hub's database %s: read the task cards' switch: %w", db.Path(), err)
	}
	t.enabled = value != "0"
	if value, err = hubdb.GetMeta(db.SQL(), agentsKey); err != nil {
		return nil, fmt.Errorf("the hub's database %s: read whether agents may look tasks up: %w", db.Path(), err)
	}
	t.agents = value == "1"
	return t, nil
}

// Notify has the cards call f after they changed: f must not block. Set it
// before they are used.
func (t *Tasks) Notify(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.notify = f
}

func (t *Tasks) changed() {
	t.mu.Lock()
	f := t.notify
	t.mu.Unlock()
	if f != nil {
		f()
	}
}

// Enabled reports whether the hub keeps new cards.
func (t *Tasks) Enabled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.enabled
}

// SetEnabled turns the cards on or off. Off, the hub keeps no new ones; the
// ones it has stay.
func (t *Tasks) SetEnabled(enabled bool) error {
	if t.db == nil {
		return errors.New("the hub keeps nothing: it has no database")
	}
	value := "1"
	if !enabled {
		value = "0"
	}
	if err := t.db.Update(func(tx *sql.Tx) error { return hubdb.PutMeta(tx, enabledKey, value) }); err != nil {
		return err
	}
	t.mu.Lock()
	t.enabled = enabled
	t.mu.Unlock()
	t.changed()
	return nil
}

// AgentsMayAsk reports whether agents on the joined machines may look the
// cards up (agentapi mcp); not unless the user said so.
func (t *Tasks) AgentsMayAsk() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.agents
}

// SetAgents lets the agents on the joined machines look the cards up, or
// not.
func (t *Tasks) SetAgents(may bool) error {
	if t.db == nil {
		return errors.New("the hub keeps nothing: it has no database")
	}
	value := "0"
	if may {
		value = "1"
	}
	if err := t.db.Update(func(tx *sql.Tx) error { return hubdb.PutMeta(tx, agentsKey, value) }); err != nil {
		return err
	}
	t.mu.Lock()
	t.agents = may
	t.mu.Unlock()
	t.changed()
	return nil
}

// CardID is the ID of the card of the task the message messageID of the
// instance started at startedAt.
func CardID(instance string, startedAt time.Time, messageID int) string {
	sum := sha256.Sum256([]byte(instance + "\n" + strconv.FormatInt(startedAt.UnixNano(), 10) + "\n" + strconv.Itoa(messageID)))
	return hex.EncodeToString(sum[:16])
}

// DecodeBatch reads an instance's tasks.batch and checks it.
func DecodeBatch(data []byte, now time.Time) ([]instanceapi.TaskCard, error) {
	var batch instanceapi.TasksBatch
	if err := json.Unmarshal(data, &batch); err != nil {
		return nil, err
	}
	if len(batch.Tasks) > instanceapi.MaxTaskCards {
		return nil, fmt.Errorf("%d tasks, over %d", len(batch.Tasks), instanceapi.MaxTaskCards)
	}
	for i := range batch.Tasks {
		c := &batch.Tasks[i]
		switch {
		case !slices.Contains(instanceapi.TaskStatusValues, c.Status):
			return nil, fmt.Errorf("task %d: unknown status %q", c.ID, c.Status)
		case c.StartedAt.Year() < 2000 || c.StartedAt.After(now.Add(maxFuture)):
			return nil, fmt.Errorf("task %d: started at %s", c.ID, c.StartedAt)
		case c.Final() && c.EndedAt == nil:
			return nil, fmt.Errorf("task %d: %s without an end", c.ID, c.Status)
		}
		c.Prompt, _ = cut(c.Prompt, maxPrompt)
		var over bool
		c.Reply, over = cut(c.Reply, instanceapi.MaxTaskReply)
		c.ReplyCut = c.ReplyCut || over
		c.SessionID, _ = cut(c.SessionID, maxName)
		c.SessionName, _ = cut(c.SessionName, maxName)
		c.Errors = c.Errors[:min(len(c.Errors), maxErrors)]
		for j := range c.Errors {
			c.Errors[j], _ = cut(c.Errors[j], maxPrompt)
		}
	}
	return batch.Tasks, nil
}

// cut is at most n bytes of text, on a character's edge.
func cut(text string, n int) (string, bool) {
	if len(text) <= n {
		return text, false
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n], true
}

// Take keeps the cards of a batch, checked already (DecodeBatch), of
// instance on machine, whose key signed it, and reports whether the hub
// keeps cards: off, it kept none. It returns once they are written.
func (t *Tasks) Take(instance instanceapi.WebhookInstance, machine string, cards []instanceapi.TaskCard) (bool, error) {
	if !t.Enabled() {
		return false, nil
	}
	if len(cards) == 0 {
		return true, nil
	}
	changed := false
	err := t.db.Update(func(tx *sql.Tx) error {
		changed = false
		for _, c := range cards {
			took, err := takeCard(tx, instance, cmp.Or(machine, instance.Hostname), c)
			if err != nil {
				return err
			}
			changed = changed || took
		}
		return nil
	})
	if err != nil {
		return true, fmt.Errorf("keep the tasks: %w", err)
	}
	if changed {
		t.changed()
	}
	return true, nil
}

// takeCard keeps one card, unless the user deleted it or it ended and this
// is word of its start.
func takeCard(tx *sql.Tx, instance instanceapi.WebhookInstance, machine string, c instanceapi.TaskCard) (bool, error) {
	id := CardID(instance.ID, c.StartedAt, c.ID)
	var status string
	var deleted int64
	err := tx.QueryRow("SELECT status, deleted_at FROM task_cards WHERE id = ?", id).Scan(&status, &deleted)
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	wasFinal := known && status != string(instanceapi.TaskStatusRunning)
	if deleted != 0 || (wasFinal && !c.Final()) {
		return false, nil
	}
	errs, cost := "", ""
	if len(c.Errors) > 0 {
		data, err := json.Marshal(c.Errors)
		if err != nil {
			return false, err
		}
		errs = string(data)
	}
	if c.Cost != nil {
		data, err := json.Marshal(c.Cost)
		if err != nil {
			return false, err
		}
		cost = string(data)
	}
	if _, err := tx.Exec(`INSERT INTO task_cards (id, scope, instance, instance_name, machine, agent, directory, session_id, session_name,
	message_id, status, started_at, ended_at, prompt, reply, reply_cut, errors, cost, server_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET server_id = excluded.server_id, instance_name = excluded.instance_name, directory = excluded.directory,
	session_id = excluded.session_id, session_name = excluded.session_name, status = excluded.status, ended_at = excluded.ended_at,
	prompt = excluded.prompt, reply = excluded.reply, reply_cut = excluded.reply_cut, errors = excluded.errors,
	cost = CASE excluded.cost WHEN '' THEN cost ELSE excluded.cost END`,
		id, scopePersonal, instance.ID, instance.Name, machine, string(instance.AgentType), instance.CWD, c.SessionID, c.SessionName,
		c.ID, string(c.Status), c.StartedAt.UnixMilli(), millis(c.EndedAt), c.Prompt, c.Reply, c.ReplyCut, errs, cost, instance.ServerID); err != nil {
		return false, err
	}
	if !known {
		if err := claim(tx, id, instance.ID, c); err != nil {
			return false, err
		}
		if err := addEvent(tx, id, c.StartedAt, actionStarted, instance.ID); err != nil {
			return false, err
		}
	}
	if c.Final() && !wasFinal {
		if err := addEvent(tx, id, *c.EndedAt, string(c.Status), instance.ID); err != nil {
			return false, err
		}
	}
	return true, nil
}

func addEvent(tx *sql.Tx, id string, at time.Time, action, actor string) error {
	_, err := tx.Exec("INSERT INTO task_events (card, seq, at, action, actor) SELECT ?, COALESCE(MAX(seq), 0) + 1, ?, ?, ? FROM task_events WHERE card = ?",
		id, at.UnixMilli(), action, actor, id)
	return err
}

func millis(at *time.Time) int64 {
	if at == nil {
		return 0
	}
	return at.UnixMilli()
}

func fromMillis(ms int64) *time.Time {
	if ms == 0 {
		return nil
	}
	at := time.UnixMilli(ms).UTC()
	return &at
}

// cardColumns are a card's columns, as scanCard reads them.
const cardColumns = `id, scope, instance, instance_name, machine, agent, directory, session_id, session_name, message_id, status,
	started_at, ended_at, prompt, reply, reply_cut, errors, cost, review, review_note, reviewed_at, deleted_at, server_id,
	handed_at, redo_of, thread`

func scanCard(scan func(...any) error) (TaskDetail, error) {
	var c TaskDetail
	var agent, status, errs, cost, verdict, note string
	var started, ended, reviewed, deleted, handed int64
	if err := scan(&c.ID, &c.Scope, &c.Instance, &c.InstanceName, &c.Machine, &agent, &c.Directory, &c.SessionID, &c.SessionName, &c.MessageID, &status,
		&started, &ended, &c.Prompt, &c.Reply, &c.ReplyCut, &errs, &cost, &verdict, &note, &reviewed, &deleted, &c.serverID,
		&handed, &c.RedoOf, &c.thread); err != nil {
		return c, err
	}
	c.Agent, c.Status = instanceapi.AgentType(agent), status
	c.StartedAt, c.EndedAt, c.DeletedAt = time.UnixMilli(started).UTC(), fromMillis(ended), fromMillis(deleted)
	c.HandedAt = fromMillis(handed)
	if errs != "" {
		if err := json.Unmarshal([]byte(errs), &c.Errors); err != nil {
			return c, err
		}
	}
	if cost != "" {
		if err := json.Unmarshal([]byte(cost), &c.Cost); err != nil {
			return c, err
		}
	}
	if verdict != "" {
		c.Review = &TaskReview{Verdict: verdict, Note: note, At: time.UnixMilli(reviewed).UTC()}
	}
	return c, nil
}

// Query is what GET /api/tasks looks for.
type Query struct {
	// Words must each be somewhere in the card.
	Words []string
	// Status, Instance: those alone, when set.
	Status, Instance string
	Limit, Offset    int
	// Kept leaves out the deleted ones, and those no agent started yet.
	Kept bool
	// Open: those the user handed out and neither accepted nor abandoned
	// yet, alone; a card done again gives way to the one that does it.
	Open bool
	// Latest leaves out the cards a later round did again.
	Latest bool
	// Stacked: each instance's newest card, which says what is under it
	// (TaskSummary.Earlier), with the instance's others only while they are
	// queued or running. It goes with Limit and Offset alone.
	Stacked bool
}

// ParseWords are the words of a search.
func ParseWords(q string) []string {
	words := strings.Fields(q)
	return words[:min(len(words), maxWords)]
}

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

const (
	// latestCards leaves out the cards a later round did again. SQLite takes
	// the index on redo_of, which has no empty ones, only when told so.
	latestCards = " AND NOT EXISTS (SELECT 1 FROM task_cards later WHERE later.redo_of != '' AND later.redo_of = task_cards.id)"
	// openCards are those Query.Open asks for.
	openCards = " AND handed_at != 0 AND deleted_at = 0 AND review NOT IN ('accepted', 'abandoned')" + latestCards
)

// List returns the cards of q, the latest started first, and whether there
// are more after them.
func (t *Tasks) List(q Query) ([]TaskSummary, bool, error) {
	list := []TaskSummary{}
	if t.db == nil {
		return list, false, nil
	}
	where, args := "scope = ?", []any{scopePersonal}
	if q.Stacked {
		where = "(scope = ? AND deleted_at != 0 OR id IN (SELECT id FROM (" + stacks + ") WHERE place = 1 OR active))"
		args = append(args, scopePersonal)
	}
	if q.Status != "" {
		where, args = where+" AND status = ?", append(args, q.Status)
	}
	if q.Kept {
		where, args = where+" AND deleted_at = 0 AND status != ?", append(args, StatusQueued)
	}
	if q.Open {
		where += openCards
	} else if q.Latest {
		where += latestCards
	}
	if q.Instance != "" {
		where, args = where+" AND instance = ?", append(args, q.Instance)
	}
	fields := []string{"prompt", "reply", "instance_name", "instance", "session_name", "agent", "directory", "machine", "review_note"}
	for _, word := range q.Words {
		pattern := "%" + likeEscape.Replace(word) + "%"
		var any []string
		for _, field := range fields {
			any, args = append(any, field+` LIKE ? ESCAPE '\'`), append(args, pattern)
		}
		where += " AND (" + strings.Join(any, " OR ") + ")"
	}
	args = append(args, q.Limit+1, q.Offset)
	var replies []string
	err := hubdb.Each(t.db.SQL(), "SELECT "+cardColumns+" FROM task_cards WHERE "+where+" ORDER BY started_at DESC, id LIMIT ? OFFSET ?", func(scan func(...any) error) error {
		c, err := scanCard(scan)
		if err != nil {
			return err
		}
		list, replies = append(list, c.TaskSummary), append(replies, c.Reply)
		return nil
	}, args...)
	if err != nil {
		return nil, false, fmt.Errorf("read the tasks: %w", err)
	}
	more := len(list) > q.Limit
	list = list[:min(len(list), q.Limit)]
	// Not while the rows are read: that holds the database's connection.
	for i := range list {
		list[i].Excerpt = excerpt(replies[i], q.Words)
	}
	if err := t.addRounds(list); err != nil {
		return nil, false, err
	}
	if q.Stacked {
		if err := t.addEarlier(list); err != nil {
			return nil, false, err
		}
	}
	return list, more, nil
}

var (
	markdownLine = regexp.MustCompile("(?m)^[ \t]*(```.*|~~~.*|#{1,6}[ \t]+|>[ \t]?|[-*+][ \t]+|(-{3,}|\\*{3,})[ \t]*$)")
	markdownLink = regexp.MustCompile(`!?\[([^\]\n]*)\]\([^)\s]*\)`)
	markdownMark = regexp.MustCompile("(\\*\\*|`)([^\n]+?)(\\*\\*|`)")
	markdownEm   = regexp.MustCompile(`(^|[\s(])\*([^\s*][^*\n]*)\*`)
)

// plain is Markdown without its commonest marks, for a line or two of it.
func plain(md string) string {
	md = markdownLine.ReplaceAllString(md, "")
	md = markdownLink.ReplaceAllString(md, "$1")
	md = markdownMark.ReplaceAllString(md, "$2")
	md = markdownEm.ReplaceAllString(md, "$1$2")
	return strings.Join(strings.Fields(md), " ")
}

// excerpt is the start of reply, without its Markdown, or when a word of the
// search is only further on, the reply around it.
func excerpt(reply string, words []string) string {
	// A part of the reply is enough to take the Markdown from.
	part, before, after := around([]rune(reply), words, 10*excerptRunes)
	short, from, to := around([]rune(plain(string(part))), words, excerptRunes)
	text := string(short)
	if before || from {
		text = "…" + text
	}
	if after || to {
		text += "…"
	}
	return text
}

// around is size characters of text, from its start, or a little before the
// first of words when it is only further on; and whether there is text
// before and after them.
func around(text []rune, words []string, size int) (part []rune, before, after bool) {
	if len(text) <= size {
		return text, false, false
	}
	lower := make([]rune, len(text))
	for i, r := range text {
		lower[i] = unicode.ToLower(r)
	}
	from := 0
	for _, word := range words {
		find := []rune(strings.ToLower(word))
		at := indexRunes(lower, find)
		if at < 0 {
			continue
		}
		if at+len(find) > size {
			from = min(at-excerptRunes/4, len(text)-size)
		}
		break
	}
	return text[from : from+size], from > 0, from+size < len(text)
}

func indexRunes(text, word []rune) int {
	for i := 0; i+len(word) <= len(text); i++ {
		if slices.Equal(text[i:i+len(word)], word) {
			return i
		}
	}
	return -1
}

// Get returns the card id with its events; errNotFound when there is none.
// The ID a card had while it was queued finds it once it started, too.
func (t *Tasks) Get(id string) (TaskDetail, error) {
	if t.db == nil {
		return TaskDetail{}, errNotFound
	}
	c, err := scanCard(t.db.SQL().QueryRow("SELECT "+cardColumns+" FROM task_cards WHERE scope = ? AND (id = ? OR (handoff = ? AND handoff != ''))", scopePersonal, id, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return c, errNotFound
	}
	if err != nil {
		return c, fmt.Errorf("read the task: %w", err)
	}
	c.Events = []TaskEvent{}
	err = hubdb.Each(t.db.SQL(), "SELECT at, action, actor FROM task_events WHERE card = ? ORDER BY seq", func(scan func(...any) error) error {
		var e TaskEvent
		var at int64
		if err := scan(&at, &e.Action, &e.Actor); err != nil {
			return err
		}
		e.At = time.UnixMilli(at).UTC()
		c.Events = append(c.Events, e)
		return nil
	}, c.ID)
	if err != nil {
		return c, fmt.Errorf("read the task's events: %w", err)
	}
	one := []TaskSummary{c.TaskSummary}
	if err := t.addRounds(one); err != nil {
		return c, err
	}
	c.TaskSummary = one[0]
	return c, nil
}

// Review keeps what the user thought of the card id: a verdict (one of
// Verdicts, or empty to take it back) and a note.
func (t *Tasks) Review(id, verdict, note string, now time.Time) error {
	if verdict == "" {
		note = ""
	}
	err := t.change(id, t.dbUpdate, func(tx *sql.Tx, queued bool) error {
		if queued {
			return errQueued
		}
		at := now.UnixMilli()
		if verdict == "" {
			at = 0
		}
		if _, err := tx.Exec("UPDATE task_cards SET review = ?, review_note = ?, reviewed_at = ? WHERE id = ?", verdict, note, at, id); err != nil {
			return err
		}
		return addEvent(tx, id, now, actionReviewed, actorOwner)
	})
	if err != nil {
		return err
	}
	t.changed()
	return nil
}

// Delete empties the card id: only its ID and when it was deleted stay, so
// the instance that sends it again doesn't bring it back. One that is still
// queued goes whole: no instance knows of it.
func (t *Tasks) Delete(id string, now time.Time) error {
	err := t.change(id, t.dbErase, func(tx *sql.Tx, queued bool) error {
		if queued {
			return dropCard(tx, id)
		}
		if _, err := tx.Exec(`UPDATE task_cards SET instance = '', instance_name = '', machine = '', agent = '', directory = '', session_id = '', session_name = '',
	message_id = 0, status = '', ended_at = 0, prompt = '', reply = '', reply_cut = 0, errors = '', cost = '',
	review = '', review_note = '', reviewed_at = 0, handed_at = 0, handoff = '', redo_of = '', thread = '', deleted_at = ? WHERE id = ?`, now.UnixMilli(), id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM task_events WHERE card = ?", id); err != nil {
			return err
		}
		return addEvent(tx, id, now, actionDeleted, actorOwner)
	})
	if err != nil {
		return err
	}
	t.changed()
	return nil
}

func (t *Tasks) dbUpdate(change func(*sql.Tx) error) error { return t.db.Update(change) }
func (t *Tasks) dbErase(change func(*sql.Tx) error) error  { return t.db.Erase(change) }

// change runs with on the card id, which must be there and not deleted, in
// a transaction of write; with learns whether the card is queued.
func (t *Tasks) change(id string, write func(func(*sql.Tx) error) error, with func(tx *sql.Tx, queued bool) error) error {
	if t.db == nil {
		return errNotFound
	}
	return write(func(tx *sql.Tx) error {
		var deleted int64
		var status string
		err := tx.QueryRow("SELECT deleted_at, status FROM task_cards WHERE scope = ? AND id = ?", scopePersonal, id).Scan(&deleted, &status)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return errNotFound
		case err != nil:
			return err
		case deleted != 0:
			return errDeleted
		}
		return with(tx, status == StatusQueued)
	})
}
