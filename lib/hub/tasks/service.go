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
	reflect.TypeFor[TaskDetail](),
	reflect.TypeFor[TaskReviewBody](),
	reflect.TypeFor[TasksSwitch](),
	reflect.TypeFor[TasksState](),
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
	Status       string                `json:"status,omitempty" enum:"running,completed,failed,limited" doc:"As the instance said it last; missing for a deleted card."`
	// Gone: the hub knows of no instance still at work on it.
	Gone      bool                  `json:"gone,omitempty" doc:"The task was running when its instance stopped, was forgotten or runs anew: its end is unknown."`
	StartedAt time.Time             `json:"started_at"`
	EndedAt   *time.Time            `json:"ended_at,omitempty"`
	Prompt    string                `json:"prompt" doc:"The start of the user's message."`
	Excerpt   string                `json:"excerpt,omitempty" doc:"The start of the reply, or the part of it that has the search's word."`
	Errors    []string              `json:"errors,omitempty" doc:"The errors the agent reported."`
	Cost      *instanceapi.TaskCost `json:"cost,omitempty"`
	Review    *TaskReview           `json:"review,omitempty" doc:"What the user thought of it."`
	DeletedAt *time.Time            `json:"deleted_at,omitempty" doc:"When the user deleted the card: nothing else of it is left."`
	// serverID is the run of the instance that last told of it.
	serverID string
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
	Action string    `json:"action" enum:"started,completed,failed,limited,reviewed,deleted"`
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
	Enabled bool `json:"enabled" doc:"Keep task cards (the default), or not: off, the hub keeps no new ones and its instances stop sending them; the ones it has stay."`
}

// TasksState says whether the hub keeps task cards: the answer to the
// switch, and the stream's tasks event (at first, and after a change).
type TasksState struct {
	Enabled bool      `json:"enabled" doc:"The hub keeps new cards."`
	Time    time.Time `json:"time" doc:"When the hub sent it."`
}

// State is whether the hub keeps cards, now.
func (t *Tasks) State(now time.Time) TasksState {
	return TasksState{Enabled: t.Enabled(), Time: now}
}

// Mount adds the cards' routes; gone says whether the hub knows that
// an instance's run (its server ID) is over.
func (t *Tasks) Mount(r chi.Router, now func() time.Time, gone func(instance, serverID string) bool) {
	mark := func(s *TaskSummary) {
		s.Gone = s.Status == string(instanceapi.TaskStatusRunning) && gone(s.Instance, s.serverID)
	}
	// detail answers with the card id as it is now.
	detail := func(w http.ResponseWriter, id string) {
		card, err := t.Get(id)
		if err != nil {
			writeError(w, err)
			return
		}
		mark(&card.TaskSummary)
		jsonapi.Write(w, http.StatusOK, card)
	}
	r.Get("/api/tasks", func(w http.ResponseWriter, r *http.Request) {
		q, err := parseQuery(r)
		if err != nil {
			jsonapi.WriteStatus(w, http.StatusBadRequest, err.Error())
			return
		}
		body := TasksBody{Enabled: t.Enabled()}
		if body.Tasks, body.HasMore, err = t.List(q); err != nil {
			writeError(w, err)
			return
		}
		for i := range body.Tasks {
			mark(&body.Tasks[i])
		}
		jsonapi.Write(w, http.StatusOK, body)
	})
	r.Put("/api/tasks/settings", func(w http.ResponseWriter, r *http.Request) {
		var change TasksSwitch
		if !jsonapi.Read(w, r, &change) {
			return
		}
		if err := t.SetEnabled(change.Enabled); err != nil {
			writeError(w, err)
			return
		}
		jsonapi.Write(w, http.StatusOK, t.State(now()))
	})
	r.Get("/api/tasks/{id}", func(w http.ResponseWriter, r *http.Request) { detail(w, chi.URLParam(r, "id")) })
	r.Delete("/api/tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		if err := t.Delete(id, now()); err != nil {
			writeError(w, err)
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
			writeError(w, err)
			return
		}
		detail(w, id)
	})
}

func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNotFound):
		jsonapi.WriteStatus(w, http.StatusNotFound, err.Error())
	case errors.Is(err, errDeleted):
		jsonapi.WriteStatus(w, http.StatusGone, err.Error())
	default:
		jsonapi.WriteStatus(w, http.StatusInternalServerError, err.Error())
	}
}

// parseQuery reads what GET /api/tasks looks for.
func parseQuery(r *http.Request) (Query, error) {
	values := r.URL.Query()
	q := Query{Status: values.Get("status"), Instance: values.Get("instance"), Limit: defaultLimit}
	if utf8.RuneCountInString(values.Get("q")) > maxQuery {
		return q, fmt.Errorf("q is over %d characters", maxQuery)
	}
	q.Words = ParseWords(values.Get("q"))
	if q.Status != "" && !slices.Contains(instanceapi.TaskStatusValues, instanceapi.TaskStatus(q.Status)) {
		return q, errors.New("status must be running, completed, failed or limited")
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
