package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/coder/quartz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

// reposHub is a hub that gets the reports and answers each with the next
// status; 0 is no answer.
type reposHub struct {
	hub     bool
	answers []int
	reports chan instanceapi.GitReposReport
}

func (h *reposHub) SendsToHub() bool { return h.hub }

func (h *reposHub) Deliver(_ context.Context, eventType string, data any) (int, []byte, error) {
	if eventType != instanceapi.EventGitRepos {
		return 0, nil, errors.New("not the repositories")
	}
	status := http.StatusOK
	if len(h.answers) > 0 {
		status, h.answers = h.answers[0], h.answers[1:]
	}
	h.reports <- data.(instanceapi.GitReposReport)
	if status == 0 {
		return 0, nil, errors.New("no answer")
	}
	return status, nil, nil
}

func startGitRepoReporter(t *testing.T, hub *reposHub, dir string, off bool) *quartz.Mock {
	t.Helper()
	clock := quartz.NewMock(t)
	trap := clock.Trap().NewTimer("git repos")
	defer trap.Close()
	(&gitRepoReporter{sender: hub, dir: dir, off: off, clock: clock, logger: slog.New(slog.DiscardHandler)}).start(t.Context())
	trap.MustWait(t.Context()).Release()
	return clock
}

// nextReport moves the clock to the reporter's next look, once it set it.
func nextReport(t *testing.T, clock *quartz.Mock, reset *quartz.Trap) {
	t.Helper()
	reset.MustWait(t.Context()).Release()
	_, w := clock.AdvanceNext()
	w.MustWait(t.Context())
}

func TestGitReposAreReported(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "api", ".git"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "api", ".git", "config"), []byte("[remote \"origin\"]\n\turl = git@github.com:acme/api.git\n"), 0o600))
	hub := &reposHub{hub: true, answers: []int{http.StatusNotFound}, reports: make(chan instanceapi.GitReposReport, 9)}
	clock := startGitRepoReporter(t, hub, dir, false)
	reset := clock.Trap().TimerReset("git repos")
	defer reset.Close()

	start := clock.Now()
	clock.Advance(gitReposFirst).MustWait(t.Context())
	report := <-hub.reports
	require.Len(t, report.Repos, 1)
	assert.Equal(t, "acme/api", report.Repos[0].Name)
	// The hub didn't know the instance yet: again soon, then now and then.
	nextReport(t, clock, reset)
	<-hub.reports
	assert.Equal(t, gitReposFirst+gitReposRetry, clock.Since(start))
	nextReport(t, clock, reset)
	<-hub.reports
	assert.Equal(t, gitReposFirst+gitReposRetry+gitReposEvery, clock.Since(start))
}

func TestGitReposOffAreForgotten(t *testing.T) {
	hub := &reposHub{hub: true, reports: make(chan instanceapi.GitReposReport, 9)}
	clock := startGitRepoReporter(t, hub, t.TempDir(), true)
	clock.Advance(gitReposFirst).MustWait(t.Context())
	assert.Equal(t, instanceapi.GitReposReport{Repos: []instanceapi.GitRepo{}}, <-hub.reports)
	assert.Empty(t, hub.reports)
}

func TestGitReposStayWithoutAHub(t *testing.T) {
	hub := &reposHub{reports: make(chan instanceapi.GitReposReport, 9)}
	clock := startGitRepoReporter(t, hub, t.TempDir(), false)
	reset := clock.Trap().TimerReset("git repos")
	defer reset.Close()
	clock.Advance(gitReposFirst).MustWait(t.Context())
	nextReport(t, clock, reset)
	assert.Empty(t, hub.reports)
}
