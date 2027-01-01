package tasks

import (
	"net/http"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

func takeOf(t *testing.T, tasks *Tasks, id string, cards ...instanceapi.TaskCard) {
	t.Helper()
	other := instance
	other.ID = id
	_, err := tasks.Take(other, "dev-b", cards)
	require.NoError(t, err)
}

func serve(tasks *Tasks, now time.Time, gone func(id, serverID string) bool) http.Handler {
	r := chi.NewRouter()
	tasks.Mount(r, func() time.Time { return now }, Instances{Gone: gone, Idle: func(string) bool { return false }})
	return r
}

// An instance's newest card covers its earlier ones, but for those queued
// or running; the filters still find every card.
func TestStacks(t *testing.T) {
	tasks, _ := newTasks(t)
	failed := card(2, "two", "no")
	failed.Status = instanceapi.TaskStatusFailed
	take(t, tasks, card(1, "one", "ok"), failed, card(3, "three", "ok"), card(5, "five", ""))
	takeOf(t, tasks, "dev-b:3284", card(4, "alone", "ok"))
	handed := handOut(t, tasks, "six", "", start.Add(6*time.Minute))

	h := serve(tasks, start.Add(time.Hour), func(string, string) bool { return false })
	stacked := func() TasksBody {
		var body TasksBody
		require.Equal(t, http.StatusOK, call(t, h, "GET", "/api/tasks?stacked=true", "", &body))
		return body
	}
	body := stacked()
	require.Len(t, body.Tasks, 3)
	assert.Equal(t, handed, body.Tasks[0].ID)
	assert.Equal(t, &TaskEarlier{Count: 3, Failed: 1}, body.Tasks[0].Earlier)
	assert.Equal(t, "five", body.Tasks[1].Prompt, "a running one stays in sight")
	assert.Nil(t, body.Tasks[1].Earlier)
	assert.Equal(t, "alone", body.Tasks[2].Prompt)
	assert.Nil(t, body.Tasks[2].Earlier)

	// Done, it waits for a review once another covers it; a reviewed failure
	// doesn't count.
	take(t, tasks, card(5, "five", "ok"), card(7, "six", "ok"), card(8, "eight", "ok"))
	require.NoError(t, tasks.Review(CardID(instance.ID, failed.StartedAt, 2), "abandoned", "", start))
	body = stacked()
	require.Len(t, body.Tasks, 2)
	assert.Equal(t, "eight", body.Tasks[0].Prompt)
	assert.Equal(t, &TaskEarlier{Count: 5, ToReview: 1}, body.Tasks[0].Earlier)

	// A deleted one leaves only its time, under nobody.
	require.NoError(t, tasks.Delete(body.Tasks[0].ID, start))
	body = stacked()
	require.Len(t, body.Tasks, 3)
	assert.NotNil(t, body.Tasks[0].DeletedAt)
	assert.Equal(t, 4, body.Tasks[1].Earlier.Count)

	var page TasksBody
	require.Equal(t, http.StatusOK, call(t, h, "GET", "/api/tasks?stacked=true&limit=1&offset=1", "", &page))
	assert.True(t, page.HasMore)
	require.Len(t, page.Tasks, 1)
	assert.Equal(t, 4, page.Tasks[0].Earlier.Count)

	for _, query := range []string{"q=one", "status=failed", "handed=open", "instance=dev-a:3284"} {
		assert.Equal(t, http.StatusBadRequest, call(t, h, "GET", "/api/tasks?stacked=true&"+query, "", nil), query)
	}
	assert.Equal(t, http.StatusBadRequest, call(t, h, "GET", "/api/tasks?stacked=yes", "", nil))
}

// A task done again is under nobody twice: only its last round counts.
func TestStackedRounds(t *testing.T) {
	tasks, _ := newTasks(t)
	take(t, tasks, card(1, "one", "ok"), card(2, "two", "ok"))
	handOut(t, tasks, "again", CardID(instance.ID, card(2, "", "").StartedAt, 2), start.Add(3*time.Minute))
	take(t, tasks, card(4, "again", "ok"))
	found, _, err := tasks.List(Query{Stacked: true, Limit: 50})
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Len(t, found[0].Rounds, 2)
	assert.Equal(t, 1, found[0].Earlier.Count)
}

func TestOverview(t *testing.T) {
	tasks, _ := newTasks(t)
	done, failed := card(1, "one", "ok"), card(2, "two", "no")
	done.Cost = &instanceapi.TaskCost{USD: 0.25}
	failed.Status = instanceapi.TaskStatusFailed
	// 16:30 UTC on the 28th is the 29th in Taipei.
	late := card(450, "late", "ok")
	take(t, tasks, done, failed, late, card(451, "on it", ""))
	takeOf(t, tasks, "dev-b:3284", card(452, "cut off", ""))

	h := serve(tasks, start.Add(8*time.Hour), func(id, _ string) bool { return id == "dev-b:3284" })
	var o TasksOverview
	require.Equal(t, http.StatusOK, call(t, h, "GET", "/api/tasks/overview?tz=Asia/Taipei", "", &o))
	assert.Equal(t, 1, o.Running)
	assert.Equal(t, 0, o.ToReview)
	require.Len(t, o.Days, 7)
	assert.Equal(t, "2026-12-23", o.Days[0].Date)
	assert.Equal(t, TasksDay{Date: "2026-12-28", Completed: 1, Failed: 1, Seconds: 60, USD: 0.25}, o.Days[5])
	assert.Equal(t, TasksDay{Date: "2026-12-29", Completed: 1, Seconds: 30}, o.Days[6])
	assert.Equal(t, http.StatusBadRequest, call(t, h, "GET", "/api/tasks/overview?tz=Nowhere", "", nil))

	handOut(t, tasks, "next", "", start)
	require.Equal(t, http.StatusOK, call(t, h, "GET", "/api/tasks/overview", "", &o))
	assert.Equal(t, 1, o.ToReview)
	assert.Equal(t, 3, o.Days[6].Completed+o.Days[6].Failed, "UTC by default")
}
