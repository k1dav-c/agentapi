package instanceapi

import "time"

// MaxGitRepos is how many repositories a report has at most.
const MaxGitRepos = 200

// GitRepo is a clone of a git repository on an instance's machine, by its
// origin.
type GitRepo struct {
	Name   string    `json:"name" doc:"The origin's owner and name (acme/api), without its URL's credentials."`
	Host   string    `json:"host,omitempty" doc:"The origin's host, such as github.com."`
	Path   string    `json:"path" doc:"Where it is on the machine; of several worktrees, the one last used."`
	Branch string    `json:"branch,omitempty" doc:"The branch checked out; missing for a detached HEAD."`
	UsedAt time.Time `json:"used_at,omitzero" doc:"When git last changed the checkout: a commit, a checkout, a staged file."`
}

// GitReposReport is the data of [EventGitRepos]: the repositories the
// instance can reach, the last used first; none when it doesn't say.
type GitReposReport struct {
	Repos []GitRepo `json:"repos" nullable:"false"`
}
