package tasks

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// WireTypes are the task cards' bodies, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[TasksBody](),
	reflect.TypeFor[TasksOverview](),
	reflect.TypeFor[TaskDetail](),
	reflect.TypeFor[TaskReviewBody](),
	reflect.TypeFor[TaskHandOut](),
	reflect.TypeFor[TasksSwitch](),
	reflect.TypeFor[TasksState](),
	reflect.TypeFor[SimilarBody](),
	reflect.TypeFor[instanceapi.TasksBatch](),
}

const (
	defaultLimit = 50
	maxLimit     = 100
	maxOffset    = 1_000_000
	// maxQuery is the longest search, in characters.
	maxQuery = 200
)

// TaskSummary is a task card as the list has it.
type TaskSummary struct {
	ID           string                `json:"id" doc:"The card's ID, from the instance, the task's start and its message: a task sent again is the same card."`
	Scope        string                `json:"scope" enum:"personal" doc:"Whose task it is: personal, the hub's user's."`
	Instance     string                `json:"instance,omitempty" doc:"The ID of the instance that worked on it; it may be gone."`
	InstanceName string                `json:"instance_name,omitempty"`
	Machine      string                `json:"machine,omitempty"`
	Agent        instanceapi.AgentType `json:"agent,omitempty"`
	Directory    string                `json:"directory,omitempty" doc:"The agent's working directory."`
	SessionID    string                `json:"session_id,omitempty" doc:"The agent's session the task is in."`
	SessionName  string                `json:"session_name,omitempty"`
	MessageID    int                   `json:"message_id" doc:"The message that started the task, in the instance's conversation; the first is 0."`
	Status       string                `json:"status,omitempty" enum:"queued,running,completed,failed,limited" doc:"As the instance said it last; queued, one the user handed out that its agent hasn't started; missing for a deleted card."`
	// Gone: the hub knows of no instance still at work on it.
	Gone      bool                  `json:"gone,omitempty" doc:"The task was running when its instance stopped, was forgotten or runs anew: its end is unknown. Of a queued one: the agent doesn't have it (any more), neither in its queue nor started."`
	StartedAt time.Time             `json:"started_at"`
	EndedAt   *time.Time            `json:"ended_at,omitempty"`
	Prompt    string                `json:"prompt" doc:"The start of the user's message."`
	Excerpt   string                `json:"excerpt,omitempty" doc:"The start of the reply, or the part of it that has the search's word."`
	Errors    []string              `json:"errors,omitempty" doc:"The errors the agent reported."`
	Cost      *instanceapi.TaskCost `json:"cost,omitempty"`
	Review    *TaskReview           `json:"review,omitempty" doc:"What the user thought of it."`
	DeletedAt *time.Time            `json:"deleted_at,omitempty" doc:"When the user deleted the card: nothing else of it is left."`
	HandedAt  *time.Time            `json:"handed_at,omitempty" doc:"When the user handed it out from the hub's page; missing for one asked in the agent's own chat."`
	RedoOf    string                `json:"redo_of,omitempty" doc:"The ID of the card this one does again."`
	Rounds    []TaskRound           `json:"rounds,omitempty" doc:"The card and those that do it again, the first round first; missing for one done once."`
	Earlier   *TaskEarlier          `json:"earlier,omitempty" doc:"The instance's cards under this one, its newest; only with stacked=true, and missing when there are none."`
	// serverID is the run of the instance that last told of it.
	serverID string
	// thread is the first card of its rounds, empty for the first itself.
	thread string
}

// TaskEarlier counts the cards of an instance that its newest one covers:
// all but those queued or running, and those a later round did again.
type TaskEarlier struct {
	Count    int `json:"count"`
	Failed   int `json:"failed,omitempty" doc:"Those that failed or stopped at a usage limit, and have no review."`
	ToReview int `json:"to_review,omitempty" doc:"Those the user handed out that completed, neither accepted nor abandoned yet."`
}

// TaskRound is one of the cards of a task done again.
type TaskRound struct {
	ID        string      `json:"id"`
	Status    string      `json:"status" enum:"queued,running,completed,failed,limited"`
	Gone      bool        `json:"gone,omitempty" doc:"As the card's."`
	StartedAt time.Time   `json:"started_at"`
	Prompt    string      `json:"prompt" doc:"The start of what was asked in this round."`
	Review    *TaskReview `json:"review,omitempty"`
	USD       float64     `json:"usd,omitempty" doc:"What the round cost, at list prices."`

	instance, serverID string
}

// TaskHandOut is POST /api/tasks: a task the page is about to send an agent.
type TaskHandOut struct {
	Instance string `json:"instance" doc:"The ID of the instance it goes to."`
	Prompt   string `json:"prompt" doc:"The message, as it is sent."`
	RedoOf   string `json:"redo_of,omitempty" doc:"The ID of the card it does again."`
}

// TaskReview is a card's review.
type TaskReview struct {
	Verdict string    `json:"verdict" enum:"accepted,redo,abandoned"`
	Note    string    `json:"note,omitempty"`
	At      time.Time `json:"at"`
}

// TaskEvent is something that happened to a card.
type TaskEvent struct {
	At     time.Time `json:"at"`
	Action string    `json:"action" enum:"sent,started,completed,failed,limited,reviewed,deleted"`
	Actor  string    `json:"actor" doc:"The instance's ID, or owner, the hub's user."`
}

// TaskDetail is a card whole: GET /api/tasks/{id}, and the answer to its
// review and to its deletion.
type TaskDetail struct {
	TaskSummary
	Reply    string      `json:"reply,omitempty" doc:"The agent's last message of the task, up to 64 KiB."`
	ReplyCut bool        `json:"reply_cut,omitempty" doc:"The reply was longer."`
	Events   []TaskEvent `json:"events" nullable:"false" doc:"What happened to the card, the earliest first."`
}

// TasksBody is GET /api/tasks.
type TasksBody struct {
	Enabled bool          `json:"enabled" doc:"The hub keeps new cards."`
	Agents  bool          `json:"agents,omitempty" doc:"Agents on the joined machines may look the cards up (agentapi mcp)."`
	Tasks   []TaskSummary `json:"tasks" nullable:"false" doc:"The latest started first."`
	HasMore bool          `json:"has_more" doc:"There are more after these (offset)."`
}

// TaskReviewBody is POST /api/tasks/{id}/review.
type TaskReviewBody struct {
	Verdict string `json:"verdict" enum:"accepted,redo,abandoned," doc:"Empty takes the review back."`
	Note    string `json:"note,omitempty" maxLength:"2000"`
}

// TasksSwitch is PUT /api/tasks/settings.
type TasksSwitch struct {
	Enabled *bool `json:"enabled,omitempty" doc:"Keep task cards (the default), or not: off, the hub keeps no new ones and its instances stop sending them; the ones it has stay. Missing leaves it as it is."`
	Agents  *bool `json:"agents,omitempty" doc:"Let the agents on every joined machine look up the cards and the agents through agentapi mcp; off by default. Missing leaves it as it is."`
}

// TasksState says whether the hub keeps task cards: the answer to the
// switch, and the stream's tasks event (at first, and after a change).
type TasksState struct {
	Enabled bool      `json:"enabled" doc:"The hub keeps new cards."`
	Agents  bool      `json:"agents,omitempty" doc:"Agents on the joined machines may look the cards up."`
	Time    time.Time `json:"time" doc:"When the hub sent it."`
}

// State is whether the hub keeps cards, now.
func (t *Tasks) State(now time.Time) TasksState {
	return TasksState{Enabled: t.Enabled(), Agents: t.AgentsMayAsk(), Time: now}
}

// Instances is what the cards need to know of the hub's instances.
type Instances struct {
	// Find returns the instance id as its events have it, and its machine;
	// false for one that sends the hub no tasks.
	Find func(id string) (instance instanceapi.WebhookInstance, machine string, ok bool)
	// Gone reports whether an instance's run (its server ID) is over.
	Gone func(id, serverID string) bool
	// Idle reports whether an instance has nothing queued and works on
	// nothing, or is gone: a task it was sent and never told of is lost.
	Idle func(id string) bool
}

func (i Instances) gone(status, id, serverID string, started, now time.Time) bool {
	switch status {
	case string(instanceapi.TaskStatusRunning):
		return i.Gone(id, serverID)
	case StatusQueued:
		return now.Sub(started) > sentGrace && i.Idle(id)
	}
	return false
}

// MarkGone says that a running card's agent is gone, or that a queued one's
// doesn't have the task, and so of its rounds.
func (s *TaskSummary) MarkGone(in Instances, now time.Time) {
	s.Gone = in.gone(s.Status, s.Instance, s.serverID, s.StartedAt, now)
	for i := range s.Rounds {
		round := &s.Rounds[i]
		round.Gone = in.gone(round.Status, round.instance, round.serverID, round.StartedAt, now)
	}
}

// CutReply keeps the first n bytes of the reply.
func (d *TaskDetail) CutReply(n int) {
	short, was := cut(d.Reply, n)
	d.Reply, d.ReplyCut = short, d.ReplyCut || was
}

// Mount adds the cards' routes.
func (t *Tasks) Mount(r chi.Router, now func() time.Time, instances Instances) {
	// answer sends the card id as it is now.
	answer := func(w http.ResponseWriter, status int, id string) {
		card, err := t.Get(id)
		if err != nil {
			WriteError(w, err)
			return
		}
		card.MarkGone(instances, now())
		jsonapi.Write(w, status, card)
	}
	detail := func(w http.ResponseWriter, id string) { answer(w, http.StatusOK, id) }
	r.Post("/api/tasks", func(w http.ResponseWriter, r *http.Request) {
		var task TaskHandOut
		if !jsonapi.Read(w, r, &task) {
			return
		}
		if strings.TrimSpace(task.Prompt) == "" {
			jsonapi.WriteStatus(w, http.StatusBadRequest, "prompt is empty")
			return
		}
		instance, machine, ok := instances.Find(task.Instance)
		if !ok {
			jsonapi.WriteStatus(w, http.StatusNotFound, "the hub gets no tasks of this instance")
			return
		}
		id, err := t.HandOut(instance, machine, task.Prompt, task.RedoOf, now())
		if err != nil {
			WriteError(w, err)
			return
		}
		answer(w, http.StatusCreated, id)
	})
	r.Get("/api/tasks/overview", func(w http.ResponseWriter, r *http.Request) {
		loc, err := timeZone(r.URL.Query().Get("tz"))
		if err != nil {
			jsonapi.WriteStatus(w, http.StatusBadRequest, err.Error())
			return
		}
		overview, err := t.Overview(loc, now(), instances)
		if err != nil {
			WriteError(w, err)
			return
		}
		jsonapi.Write(w, http.StatusOK, overview)
	})
	r.Get("/api/tasks", func(w http.ResponseWriter, r *http.Request) {
		q, err := parseQuery(r)
		if err != nil {
			jsonapi.WriteStatus(w, http.StatusBadRequest, err.Error())
			return
		}
		body := TasksBody{Enabled: t.Enabled(), Agents: t.AgentsMayAsk()}
		if body.Tasks, body.HasMore, err = t.List(q); err != nil {
			WriteError(w, err)
			return
		}
		for i := range body.Tasks {
			body.Tasks[i].MarkGone(instances, now())
		}
		jsonapi.Write(w, http.StatusOK, body)
	})
	r.Get("/api/tasks/similar", func(w http.ResponseWriter, r *http.Request) {
		similar, err := t.Similar(r.URL.Query().Get("text"))
		if err != nil {
			WriteError(w, err)
			return
		}
		jsonapi.Write(w, http.StatusOK, SimilarBody{Tasks: similar})
	})
	r.Put("/api/tasks/settings", func(w http.ResponseWriter, r *http.Request) {
		var change TasksSwitch
		if !jsonapi.Read(w, r, &change) {
			return
		}
		if change.Enabled == nil && change.Agents == nil {
			jsonapi.WriteStatus(w, http.StatusBadRequest, "send enabled, agents or both")
			return
		}
		if change.Enabled != nil {
			if err := t.SetEnabled(*change.Enabled); err != nil {
				WriteError(w, err)
				return
			}
		}
		if change.Agents != nil {
			if err := t.SetAgents(*change.Agents); err != nil {
				WriteError(w, err)
				return
			}
		}
		jsonapi.Write(w, http.StatusOK, t.State(now()))
	})
	r.Get("/api/tasks/{id}", func(w http.ResponseWriter, r *http.Request) { detail(w, chi.URLParam(r, "id")) })
	r.Delete("/api/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if err := t.Delete(id, now()); err != nil {
			WriteError(w, err)
			return
		}
		if _, err := t.Get(id); errors.Is(err, errNotFound) {
			// It was only queued: nothing of it is left.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		detail(w, id)
	})
	r.Post("/api/tasks/{id}/review", func(w http.ResponseWriter, r *http.Request) {
		var review TaskReviewBody
		if !jsonapi.Read(w, r, &review) {
			return
		}
		review.Note = strings.TrimSpace(review.Note)
		switch {
		case review.Verdict != "" && !slices.Contains(Verdicts, review.Verdict):
			jsonapi.WriteStatus(w, http.StatusBadRequest, "verdict must be accepted, redo, abandoned or empty")
			return
		case utf8.RuneCountInString(review.Note) > maxNote:
			jsonapi.WriteStatus(w, http.StatusBadRequest, fmt.Sprintf("the note is over %d characters", maxNote))
			return
		}
		id := chi.URLParam(r, "id")
		if err := t.Review(id, review.Verdict, review.Note, now()); err != nil {
			WriteError(w, err)
			return
		}
		detail(w, id)
	})
}

// WriteError answers with why a card wasn't read or changed.
func WriteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNotFound):
		jsonapi.WriteStatus(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errOff), errors.Is(err, errQueued):
		jsonapi.WriteStatus(w, http.StatusConflict, err.Error())
	case errors.Is(err, errDeleted):
		jsonapi.WriteStatus(w, http.StatusGone, err.Error())
	default:
		jsonapi.WriteStatus(w, http.StatusInternalServerError, err.Error())
	}
}

// NewQuery is a search of the cards; it says what is wrong with one.
func NewQuery(words, status string, limit, offset int) (Query, error) {
	q := Query{Words: ParseWords(words), Status: status, Limit: limit, Offset: offset}
	switch {
	case utf8.RuneCountInString(words) > maxQuery:
		return q, fmt.Errorf("the search is over %d characters", maxQuery)
	case status != "" && !slices.Contains(instanceapi.TaskStatusValues, instanceapi.TaskStatus(status)):
		return q, errors.New("status must be running, completed, failed or limited")
	case limit < 1 || limit > maxLimit:
		return q, fmt.Errorf("limit must be a number from 1 to %d", maxLimit)
	case offset < 0 || offset > maxOffset:
		return q, fmt.Errorf("offset must be a number from 0 to %d", maxOffset)
	}
	return q, nil
}

// parseQuery reads what GET /api/tasks looks for.
func parseQuery(r *http.Request) (Query, error) {
	values := r.URL.Query()
	q, err := NewQuery(values.Get("q"), values.Get("status"), defaultLimit, 0)
	if err != nil {
		return q, err
	}
	q.Instance = values.Get("instance")
	switch handed := values.Get("handed"); handed {
	case "":
	case "open":
		q.Open = true
	default:
		return q, errors.New("handed must be open")
	}
	switch latest := values.Get("latest"); latest {
	case "", "false":
	case "true":
		q.Latest = true
	default:
		return q, errors.New("latest must be true or false")
	}
	switch stacked := values.Get("stacked"); stacked {
	case "", "false":
	case "true":
		if len(q.Words) > 0 || q.Status != "" || q.Instance != "" || q.Open {
			return q, errors.New("stacked is for all the tasks: it goes with no q, status, instance or handed")
		}
		q.Stacked = true
	default:
		return q, errors.New("stacked must be true or false")
	}
	if scope := values.Get("scope"); scope != "" && scope != scopePersonal {
		return q, errors.New("scope must be personal")
	}
	for _, number := range []struct {
		name     string
		value    *int
		from, to int
	}{{"limit", &q.Limit, 1, maxLimit}, {"offset", &q.Offset, 0, maxOffset}} {
		text := values.Get(number.name)
		if text == "" {
			continue
		}
		n, err := strconv.Atoi(text)
		if err != nil || n < number.from || n > number.to {
			return q, fmt.Errorf("%s must be a number from %d to %d", number.name, number.from, number.to)
		}
		*number.value = n
	}
	return q, nil
}
