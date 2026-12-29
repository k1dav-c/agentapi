package tasks

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

func handOut(t *testing.T, tasks *Tasks, prompt, redoOf string, at time.Time) string {
	t.Helper()
	id, err := tasks.HandOut(instance, "dev-a", prompt, redoOf, at)
	require.NoError(t, err)
	return id
}

func open(t *testing.T, tasks *Tasks) []TaskSummary {
	t.Helper()
	found, _, err := tasks.List(Query{Open: true, Limit: 50})
	require.NoError(t, err)
	return found
}

// A task handed out has a card at once, and is the same one once its agent
// starts it, found by either ID.
func TestHandedOutTaskBecomesItsCard(t *testing.T) {
	tasks, _ := newTasks(t)
	sent := start.Add(30 * time.Second)
	id := handOut(t, tasks, "fix the login\n", "", sent)
	found := open(t, tasks)
	require.Len(t, found, 1)
	assert.Equal(t, StatusQueued, found[0].Status)
	assert.Equal(t, "shop", found[0].InstanceName)

	// Another task of the agent, and one with the text from long before.
	old := card(3, "fix the login", "Fixed.")
	old.StartedAt = start.Add(-time.Hour)
	take(t, tasks, card(1, "something else", ""), old)
	assert.Equal(t, StatusQueued, open(t, tasks)[0].Status)

	running := card(2, "fix the login", "")
	take(t, tasks, running)
	take(t, tasks, card(2, "fix the login", "Fixed."))
	found = open(t, tasks)
	require.Len(t, found, 1)
	assert.Equal(t, CardID(instance.ID, running.StartedAt, 2), found[0].ID)
	assert.Equal(t, "completed", found[0].Status)
	assert.Equal(t, sent.UnixMilli(), found[0].HandedAt.UnixMilli())
	detail, err := tasks.Get(id)
	require.NoError(t, err)
	assert.Equal(t, found[0].ID, detail.ID)
	actions := []string{}
	for _, e := range detail.Events {
		actions = append(actions, e.Action)
	}
	assert.Equal(t, []string{"sent", "started", "completed"}, actions)

	require.NoError(t, tasks.Review(detail.ID, "accepted", "", start))
	assert.Empty(t, open(t, tasks))
	assert.Len(t, list(t, tasks, ""), 3)
}

// The same text sent twice is two tasks, the first sent the first started; a
// long one is known by its start.
func TestHandedOutTextIsMatched(t *testing.T) {
	tasks, _ := newTasks(t)
	first := handOut(t, tasks, "go on", "", start)
	second := handOut(t, tasks, "go on", "", start.Add(time.Second))
	long := strings.Repeat("修好登入 ", 1000)
	third := handOut(t, tasks, long, "", start)
	take(t, tasks, card(1, "go on", ""))
	take(t, tasks, card(2, "go on", ""))
	take(t, tasks, card(3, long[:len("修好登入 ")*50]+"…", ""))
	for i, id := range []string{first, second, third} {
		detail, err := tasks.Get(id)
		require.NoError(t, err)
		assert.Equal(t, i+1, detail.MessageID)
	}
	assert.False(t, sameText("fix the login", "fix"))
	assert.False(t, sameText("anything", "…"))
}

// A redo is the next round of its card: one job in the list, with what every
// round cost, until its last round is accepted.
func TestRounds(t *testing.T) {
	tasks, _ := newTasks(t)
	one := card(1, "fix the login", "Fixed.")
	one.Cost = &instanceapi.TaskCost{USD: 0.25}
	take(t, tasks, one)
	first := CardID(instance.ID, one.StartedAt, 1)
	require.NoError(t, tasks.Review(first, "redo", "the test too", start))
	queued := handOut(t, tasks, "the test too", first, start.Add(2*time.Minute))
	_, err := tasks.HandOut(instance, "dev-a", "again", queued, start)
	require.ErrorIs(t, err, errQueued)

	two := card(2, "the test too", "Done.")
	two.Cost = &instanceapi.TaskCost{USD: 0.5}
	take(t, tasks, two)
	second := CardID(instance.ID, two.StartedAt, 2)
	require.NoError(t, tasks.Review(second, "redo", "and docs", start))
	handOut(t, tasks, "and docs", second, start.Add(3*time.Minute))

	latest, _, err := tasks.List(Query{Latest: true, Limit: 50})
	require.NoError(t, err)
	require.Len(t, latest, 1)
	require.Len(t, latest[0].Rounds, 3)
	assert.Equal(t, second, latest[0].RedoOf)
	assert.Equal(t, []string{"fix the login", "the test too", "and docs"}, []string{latest[0].Rounds[0].Prompt, latest[0].Rounds[1].Prompt, latest[0].Rounds[2].Prompt})
	assert.InDelta(t, 0.25, latest[0].Rounds[0].USD, 1e-9)
	assert.Equal(t, "redo", latest[0].Rounds[1].Review.Verdict)
	assert.Len(t, open(t, tasks), 1)
	detail, err := tasks.Get(first)
	require.NoError(t, err)
	assert.Len(t, detail.Rounds, 3)

	// The last one gone, the one before it stands for the job again.
	require.NoError(t, tasks.Delete(latest[0].ID, start))
	found := open(t, tasks)
	require.Len(t, found, 1)
	assert.Equal(t, second, found[0].ID)
	// So does a round whose first card was deleted.
	require.NoError(t, tasks.Delete(first, start))
	detail, err = tasks.Get(second)
	require.NoError(t, err)
	assert.Empty(t, detail.Rounds)
}

// Agents asking and the similar tasks know nothing of one no agent started.
func TestQueuedIsTheUsersAlone(t *testing.T) {
	tasks, _ := newTasks(t)
	id := handOut(t, tasks, "repair the payment webhook", "", start)
	kept, _, err := tasks.List(Query{Kept: true, Limit: 50})
	require.NoError(t, err)
	assert.Empty(t, kept)
	similar, err := tasks.Similar("repair the payment webhook")
	require.NoError(t, err)
	assert.Empty(t, similar)
	require.ErrorIs(t, tasks.Review(id, "accepted", "", start), errQueued)
	require.NoError(t, tasks.SetEnabled(false))
	_, err = tasks.HandOut(instance, "dev-a", "x", "", start)
	require.ErrorIs(t, err, errOff)
}

func TestHandOutAPI(t *testing.T) {
	tasks, _ := newTasks(t)
	now, idle := start, false
	router := chi.NewRouter()
	tasks.Mount(router, func() time.Time { return now }, Instances{
		Find: func(id string) (instanceapi.WebhookInstance, string, bool) {
			return instance, "dev-a", id == instance.ID
		},
		Gone: func(string, string) bool { return false },
		Idle: func(string) bool { return idle },
	})
	call := func(method, path, body string, out any) int {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if out != nil {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), out), w.Body.String())
		}
		return w.Code
	}
	var made TaskDetail
	require.Equal(t, http.StatusCreated, call(http.MethodPost, "/api/tasks", `{"instance":"dev-a:3284","prompt":"go"}`, &made))
	assert.Equal(t, StatusQueued, made.Status)
	assert.Equal(t, http.StatusNotFound, call(http.MethodPost, "/api/tasks", `{"instance":"other","prompt":"go"}`, nil))
	assert.Equal(t, http.StatusBadRequest, call(http.MethodPost, "/api/tasks", `{"instance":"dev-a:3284","prompt":" "}`, nil))
	assert.Equal(t, http.StatusNotFound, call(http.MethodPost, "/api/tasks", `{"instance":"dev-a:3284","prompt":"go","redo_of":"x"}`, nil))
	assert.Equal(t, http.StatusBadRequest, call(http.MethodGet, "/api/tasks?handed=x", "", nil))
	assert.Equal(t, http.StatusConflict, call(http.MethodPost, "/api/tasks/"+made.ID+"/review", `{"verdict":"accepted"}`, nil))

	// Lost once the agent is idle without it, but not right after it went.
	gone := func() bool {
		var body TasksBody
		require.Equal(t, http.StatusOK, call(http.MethodGet, "/api/tasks?handed=open&latest=true", "", &body))
		require.Len(t, body.Tasks, 1)
		return body.Tasks[0].Gone
	}
	idle = true
	assert.False(t, gone())
	now = start.Add(2 * time.Minute)
	assert.True(t, gone())
	idle = false
	assert.False(t, gone())

	assert.Equal(t, http.StatusNoContent, call(http.MethodDelete, "/api/tasks/"+made.ID, "", nil))
	assert.Equal(t, http.StatusNotFound, call(http.MethodGet, "/api/tasks/"+made.ID, "", nil))
}
