package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/coder/quartz"

	"github.com/coder/agentapi/lib/gitrepos"
	"github.com/coder/agentapi/lib/instanceapi"
)

const (
	// gitReposFirst is the wait before the first report: the hub hears of
	// the instance first.
	gitReposFirst = 10 * time.Second
	// gitReposEvery is how often the repositories are looked for and sent.
	gitReposEvery = 10 * time.Minute
	// gitReposRetry is the wait after the hub didn't take a report.
	gitReposRetry = time.Minute
	// gitReposTimeout bounds one look and its delivery.
	gitReposTimeout = 30 * time.Second
)

// gitRepoReporter tells the hub which git repositories are around the
// working directory (lib/gitrepos). Without a hub it doesn't look.
type gitRepoReporter struct {
	sender insightsSender
	dir    string
	// off: the user doesn't want them told (--report-git-repos=false). The
	// hub gets one report without any, and forgets those of before.
	off    bool
	clock  quartz.Clock
	logger *slog.Logger
}

func (g *gitRepoReporter) start(ctx context.Context) {
	go func() {
		timer := g.clock.NewTimer(gitReposFirst, "git repos")
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			next := gitReposEvery
			if g.sender.SendsToHub() {
				taken := g.report(ctx)
				switch {
				case taken && g.off:
					return
				case !taken:
					next = gitReposRetry
				}
			}
			timer.Reset(next, "git repos")
		}
	}()
}

// report sends one report, and says whether there is nothing to try again
// soon: the hub took it, or is one that keeps none.
func (g *gitRepoReporter) report(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, gitReposTimeout)
	defer cancel()
	report := instanceapi.GitReposReport{Repos: []instanceapi.GitRepo{}}
	if !g.off {
		report.Repos = gitrepos.Scan(ctx, g.dir)
	}
	status, body, err := g.sender.Deliver(ctx, instanceapi.EventGitRepos, report)
	if err != nil || status != http.StatusOK && status != http.StatusNoContent {
		g.logger.Debug("Couldn't tell the hub the git repositories; trying again", "status", status, "answer", string(body), "error", err)
		return false
	}
	return true
}
