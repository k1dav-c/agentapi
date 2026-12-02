package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// issueMeta is what the dispatch reads of an issue.
type issueMeta struct {
	title, url, defaultBranch string
	labels                    []string
}

func (s *Service) readIssue(ctx context.Context, as github.As, ok bool, key hostapi.Key) (issueMeta, error) {
	meta := issueMeta{url: fmt.Sprintf("%s/%s/issues/%d", strings.TrimSuffix(s.gh.Web, "/"), key.Repo(), key.Issue)}
	if !ok {
		return meta, nil
	}
	issue, err := as.Issue(ctx, key.Repo(), key.Issue)
	if err != nil {
		return meta, jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err)
	}
	if issue.PullRequest != nil {
		return meta, jsonapi.Errorf(http.StatusUnprocessableEntity, "not_an_issue", "%s is a pull request", key)
	}
	repo, err := as.Repo(ctx, key.Repo())
	if err != nil {
		return meta, jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err)
	}
	meta.title, meta.url, meta.defaultBranch = issue.Title, cmp.Or(issue.HTMLURL, meta.url), repo.DefaultBranch
	for _, l := range issue.Labels {
		meta.labels = append(meta.labels, l.Name)
	}
	return meta, nil
}

// postCost writes the job's spend on its pull request (else its issue),
// in the comment it wrote before if there is one.
func (s *Service) postCost(ctx context.Context, as github.As, key hostapi.Key, job Job) {
	if len(job.Runs) == 0 {
		return
	}
	body := costComment(&job, s.config.Location)
	number := key.Issue
	if n, ok := prNumber(job.PRURL); ok {
		number = n
	}
	if job.CostCommentID != 0 {
		if err := as.EditComment(ctx, key.Repo(), job.CostCommentID, body); err == nil {
			return
		}
	}
	id, err := as.Comment(ctx, key.Repo(), number, body)
	if err != nil {
		s.logger.Warn("Couldn't comment a job's spend", "job", key.String(), "error", err)
		return
	}
	s.update(key.String(), func(j *Job) { j.CostCommentID = id })
}

func prNumber(prURL string) (int, bool) {
	_, after, ok := strings.Cut(prURL, "/pull/")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.SplitN(after, "/", 2)[0])
	return n, err == nil && n > 0
}

func (s *Service) comment(ctx context.Context, as github.As, key hostapi.Key, number int, body string) {
	if _, err := as.Comment(ctx, key.Repo(), number, body); err != nil {
		s.logger.Warn("Couldn't comment on GitHub", "job", key.String(), "error", err)
	}
}

// dropOtherAgentLabels removes the agent:* labels but the one of agent,
// so the issue says who works on it.
func (s *Service) dropOtherAgentLabels(ctx context.Context, as github.As, key hostapi.Key, labels []string, agent string) {
	for _, l := range labels {
		if strings.HasPrefix(l, "agent:") && l != "agent:"+agent {
			if err := as.RemoveLabel(ctx, key.Repo(), key.Issue, l); err != nil {
				s.logger.Warn("Couldn't remove a label", "job", key.String(), "label", l, "error", err)
			}
		}
	}
}

// hubLink names where the job opens on app's hub.
func hubLink(app *github.App, instanceID string) string {
	if app == nil || app.HubURL == "" {
		return ""
	}
	return fmt.Sprintf("在 [hub](%s/) 開啟 `%s` 可以直接對話。", strings.TrimSuffix(app.HubURL, "/"), instanceID)
}
