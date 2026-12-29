package tasks

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

var (
	start    = time.Date(2026, 12, 28, 9, 0, 0, 123456789, time.UTC)
	instance = instanceapi.WebhookInstance{ID: "dev-a:3284", Name: "shop", Hostname: "dev-a", CWD: "/work/shop", AgentType: instanceapi.AgentTypeClaude}
)

func openDB(t *testing.T, path string) *hubdb.DB {
	t.Helper()
	db, err := hubdb.Open(path, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newTasks(t *testing.T) (*Tasks, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.db")
	tasks, err := New(openDB(t, path))
	require.NoError(t, err)
	return tasks, path
}

func card(id int, prompt, reply string) instanceapi.TaskCard {
	started := start.Add(time.Duration(id) * time.Minute)
	c := instanceapi.TaskCard{ID: id, StartedAt: started, Status: instanceapi.TaskStatusRunning, Prompt: prompt}
	if reply != "" {
		ended := started.Add(30 * time.Second)
		c.Status, c.EndedAt, c.Reply = instanceapi.TaskStatusCompleted, &ended, reply
	}
	return c
}

func take(t *testing.T, tasks *Tasks, cards ...instanceapi.TaskCard) {
	t.Helper()
	enabled, err := tasks.Take(instance, "dev-a", cards)
	require.NoError(t, err)
	require.True(t, enabled)
}

func list(t *testing.T, tasks *Tasks, q string) []string {
	t.Helper()
	found, _, err := tasks.List(Query{Words: ParseWords(q), Limit: 50})
	require.NoError(t, err)
	prompts := []string{}
	for _, s := range found {
		prompts = append(prompts, s.Prompt)
	}
	return prompts
}

// A task's start and its end, sent twice and out of order, are one card
// with one record of each, and it is there after the hub restarts.
func TestOneCardPerTask(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db := openDB(t, path)
	tasks, err := New(db)
	require.NoError(t, err)
	running, done := card(1, "fix the login", ""), card(1, "fix the login", "Fixed it.")
	done.Cost = &instanceapi.TaskCost{USD: 0.25, Calls: 3}
	take(t, tasks, running)
	take(t, tasks, running)
	take(t, tasks, done)
	take(t, tasks, done)
	take(t, tasks, running)
	// The cost stays when a later word of the task has none.
	done.Cost = nil
	take(t, tasks, done)

	require.NoError(t, db.Close())
	tasks, err = New(openDB(t, path))
	require.NoError(t, err)
	found, more, err := tasks.List(Query{Limit: 50})
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.False(t, more)
	assert.Equal(t, "completed", found[0].Status)
	assert.Equal(t, "Fixed it.", found[0].Excerpt)
	assert.Equal(t, "/work/shop", found[0].Directory)
	assert.Equal(t, "dev-a", found[0].Machine)
	require.NotNil(t, found[0].Cost)
	assert.InDelta(t, 0.25, found[0].Cost.USD, 1e-9)

	detail, err := tasks.Get(CardID("dev-a:3284", running.StartedAt, 1))
	require.NoError(t, err)
	require.Len(t, detail.Events, 2)
	assert.Equal(t, "started", detail.Events[0].Action)
	assert.Equal(t, "completed", detail.Events[1].Action)
	assert.Equal(t, "dev-a:3284", detail.Events[1].Actor)
}

func TestSearch(t *testing.T) {
	tasks, _ := newTasks(t)
	take(t, tasks,
		card(1, "修好登入頁面", "已修正 session 過期的問題"),
		card(2, "add a 100% discount", "Added the discount_code column"),
		card(3, "write docs", strings.Repeat("x", 3000)+" LOGIN flow documented"),
	)
	assert.Equal(t, []string{"write docs", "add a 100% discount", "修好登入頁面"}, list(t, tasks, ""), "the latest first")
	assert.Equal(t, []string{"修好登入頁面"}, list(t, tasks, "登入"), "two characters")
	assert.Equal(t, []string{"修好登入頁面"}, list(t, tasks, "過期 登入"), "every word, wherever it is")
	assert.Empty(t, list(t, tasks, "登入 discount"))
	assert.Equal(t, []string{"write docs"}, list(t, tasks, "login"), "in any case")
	assert.Equal(t, []string{"add a 100% discount"}, list(t, tasks, "0%"), "a wildcard is a character")
	assert.Equal(t, []string{"add a 100% discount"}, list(t, tasks, "t_c"))
	assert.Len(t, list(t, tasks, "shop"), 3, "the instance and its directory")

	found, _, err := tasks.List(Query{Words: []string{"login"}, Limit: 50})
	require.NoError(t, err)
	assert.Contains(t, found[0].Excerpt, "LOGIN flow", "the reply around the word")
	assert.Less(t, len(found[0].Excerpt), 500)

	found, more, err := tasks.List(Query{Limit: 2})
	require.NoError(t, err)
	assert.True(t, more)
	assert.Len(t, found, 2)
	found, more, err = tasks.List(Query{Limit: 2, Offset: 2})
	require.NoError(t, err)
	assert.False(t, more)
	assert.Len(t, found, 1)
	found, _, err = tasks.List(Query{Status: "failed", Limit: 2})
	require.NoError(t, err)
	assert.Empty(t, found)
}

func call(t *testing.T, h http.Handler, method, path, body string, out any) int {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if out != nil {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), out), rec.Body.String())
	}
	return rec.Code
}

func TestReviewAndDelete(t *testing.T) {
	tasks, path := newTasks(t)
	changes := 0
	tasks.Notify(func() { changes++ })
	r := chi.NewRouter()
	tasks.Mount(r, func() time.Time { return start.Add(time.Hour) }, Instances{Gone: func(string, string) bool { return true }})
	secret := card(1, "use the key hunter2-hunter2", "Used hunter2-hunter2.")
	take(t, tasks, secret, card(2, "still at it", ""))
	id := CardID(instance.ID, secret.StartedAt, 1)

	var detail TaskDetail
	require.Equal(t, http.StatusOK, call(t, r, http.MethodPost, "/api/tasks/"+id+"/review", `{"verdict":"redo","note":" 要再查一次 "}`, &detail))
	require.NotNil(t, detail.Review)
	assert.Equal(t, "redo", detail.Review.Verdict)
	assert.Equal(t, []string{secret.Prompt}, list(t, tasks, "再查"), "the note is searched too")
	require.Equal(t, http.StatusOK, call(t, r, http.MethodPost, "/api/tasks/"+id+"/review", `{"verdict":""}`, &detail))
	assert.Equal(t, http.StatusBadRequest, call(t, r, http.MethodPost, "/api/tasks/"+id+"/review", `{"verdict":"great"}`, nil))
	assert.Equal(t, http.StatusNotFound, call(t, r, http.MethodPost, "/api/tasks/nope/review", `{"verdict":"redo"}`, nil))

	var body TasksBody
	require.Equal(t, http.StatusOK, call(t, r, http.MethodGet, "/api/tasks", "", &body))
	require.Len(t, body.Tasks, 2)
	assert.True(t, body.Tasks[0].Gone, "running on an instance that is gone")
	assert.False(t, body.Tasks[1].Gone)
	assert.Nil(t, body.Tasks[1].Review)

	var deleted TaskDetail
	require.Equal(t, http.StatusOK, call(t, r, http.MethodDelete, "/api/tasks/"+id, "", &deleted))
	require.NotNil(t, deleted.DeletedAt)
	assert.Empty(t, deleted.Prompt+deleted.Reply+deleted.Instance+deleted.Directory+deleted.Machine)
	require.Len(t, deleted.Events, 1)
	assert.Equal(t, "deleted", deleted.Events[0].Action)
	assert.Equal(t, http.StatusGone, call(t, r, http.MethodDelete, "/api/tasks/"+id, "", nil))
	assert.Equal(t, http.StatusGone, call(t, r, http.MethodPost, "/api/tasks/"+id+"/review", `{"verdict":"redo"}`, nil))
	assert.Positive(t, changes)

	// Gone from the files, and it doesn't come back.
	take(t, tasks, secret)
	assert.Empty(t, list(t, tasks, "hunter2"))
	files, err := filepath.Glob(path + "*")
	require.NoError(t, err)
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "hunter2", file)
	}

	for _, query := range []string{"status=done", "limit=0", "limit=101", "offset=-1", "limit=x", "scope=team", "q=" + strings.Repeat("a", 201)} {
		assert.Equal(t, http.StatusBadRequest, call(t, r, http.MethodGet, "/api/tasks?"+query, "", nil), query)
	}
}

func TestSwitch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db := openDB(t, path)
	tasks, err := New(db)
	require.NoError(t, err)
	assert.True(t, tasks.Enabled(), "on unless turned off")
	take(t, tasks, card(1, "before", ""))
	require.NoError(t, tasks.SetEnabled(false))
	require.NoError(t, db.Close())
	tasks, err = New(openDB(t, path))
	require.NoError(t, err)
	enabled, err := tasks.Take(instance, "dev-a", []instanceapi.TaskCard{card(2, "after", "")})
	require.NoError(t, err)
	assert.False(t, enabled)
	assert.Equal(t, []string{"before"}, list(t, tasks, ""), "what it had stays")

	// Without a database the hub keeps none.
	none, err := New(nil)
	require.NoError(t, err)
	assert.False(t, none.Enabled())
	enabled, err = none.Take(instance, "dev-a", []instanceapi.TaskCard{card(1, "a", "")})
	require.NoError(t, err)
	assert.False(t, enabled)
	assert.Empty(t, list(t, none, ""))
	require.Error(t, none.SetEnabled(true))
}

func TestDecodeBatch(t *testing.T) {
	long := card(1, strings.Repeat("登", 3000), strings.Repeat("入", 30_000))
	data, err := json.Marshal(instanceapi.TasksBatch{Tasks: []instanceapi.TaskCard{long}})
	require.NoError(t, err)
	cards, err := DecodeBatch(data, start)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(cards[0].Prompt), maxPrompt)
	assert.LessOrEqual(t, len(cards[0].Reply), instanceapi.MaxTaskReply)
	assert.True(t, cards[0].ReplyCut)
	assert.NotContains(t, cards[0].Reply, "\uFFFD")

	noEnd := card(1, "a", "b")
	noEnd.EndedAt = nil
	odd := card(1, "a", "")
	odd.Status = "sleeping"
	future := card(1, "a", "")
	future.StartedAt = start.Add(48 * time.Hour)
	for _, bad := range [][]instanceapi.TaskCard{{noEnd}, {odd}, {future}, make([]instanceapi.TaskCard, instanceapi.MaxTaskCards+1)} {
		data, err := json.Marshal(instanceapi.TasksBatch{Tasks: bad})
		require.NoError(t, err)
		_, err = DecodeBatch(data, start)
		require.Error(t, err)
	}
}

// The list has a line or two of the reply, not its Markdown.
func TestExcerptIsPlain(t *testing.T) {
	assert.Equal(t, "Done Fixed the login in src/auth.ts, see the docs. A test covers it 2 * 3 * 4 go test ./...",
		excerpt("## Done\n\nFixed the **login** in `src/auth.ts`, see [the docs](https://example.com/a).\n\n- A *test* covers it\n\n---\n2 * 3 * 4\n```sh\ngo test ./...\n```\n", nil))
	assert.Equal(t, "snake_case __init__ stays", excerpt("snake_case __init__ stays", nil))
}
