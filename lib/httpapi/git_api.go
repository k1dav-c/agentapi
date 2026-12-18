package httpapi

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/gitdraft"
	"github.com/coder/agentapi/lib/util"
)

// GitChangeArea is where a change is: staged, unstaged, untracked or
// conflicted.
type GitChangeArea string

var GitChangeAreaValues = []GitChangeArea{
	GitChangeArea(gitdraft.AreaStaged), GitChangeArea(gitdraft.AreaUnstaged),
	GitChangeArea(gitdraft.AreaUntracked), GitChangeArea(gitdraft.AreaConflicted),
}

func (a GitChangeArea) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "GitChangeArea", GitChangeAreaValues)
}

// GitChangeKind is how a file changed.
type GitChangeKind string

var GitChangeKindValues = []GitChangeKind{
	GitChangeKind(gitdraft.ChangeModified), GitChangeKind(gitdraft.ChangeAdded), GitChangeKind(gitdraft.ChangeDeleted),
	GitChangeKind(gitdraft.ChangeTypeChanged), GitChangeKind(gitdraft.ChangeUntracked), GitChangeKind(gitdraft.ChangeConflicted),
}

func (k GitChangeKind) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "GitChangeKind", GitChangeKindValues)
}

// GitDraftKind is what POST /git/draft drafts.
type GitDraftKind string

var GitDraftKindValues = []GitDraftKind{GitDraftKind(gitdraft.KindCommit), GitDraftKind(gitdraft.KindPR)}

func (k GitDraftKind) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "GitDraftKind", GitDraftKindValues)
}

// GitChangedFile is a file with uncommitted changes.
type GitChangedFile struct {
	Path   string        `json:"path" doc:"The file's path relative to the repository's top directory (root), with slashes."`
	Area   GitChangeArea `json:"area" doc:"staged (in the index), unstaged (only in the working tree), untracked (git doesn't track it and it isn't ignored) or conflicted (an unresolved merge). A file with staged and unstaged changes is listed twice."`
	Change GitChangeKind `json:"change" doc:"modified, added, deleted, type_changed (a file became a symlink or the other way round), untracked or conflicted."`
}

type GitChangesResponse struct {
	Body struct {
		Repo      bool             `json:"repo" doc:"Whether the agent's working directory is in a git repository; the other fields are empty when it isn't."`
		Root      string           `json:"root,omitempty" doc:"The repository's top directory, an absolute path."`
		Branch    string           `json:"branch,omitempty" doc:"The branch checked out; empty when HEAD is detached."`
		Head      string           `json:"head,omitempty" doc:"HEAD's commit; empty before the first commit."`
		Upstream  string           `json:"upstream,omitempty" doc:"The branch's upstream (origin/main), if it has one."`
		Base      string           `json:"base,omitempty" doc:"The branch a pull request would likely go to: the remote's default branch (origin/HEAD), else the first of origin/main, origin/master, main and master that exists and isn't the branch checked out. Empty when none is found."`
		Ahead     int              `json:"ahead" doc:"The commits on HEAD since it left base."`
		Files     []GitChangedFile `json:"files" doc:"The changed files: conflicted, staged, unstaged, then untracked; at most 1,000."`
		Truncated bool             `json:"truncated" doc:"There are more than 1,000 changed files."`
		CanDraft  bool             `json:"can_draft" doc:"Whether POST /git/draft can draft here: the agent is Claude Code or Codex (or native-demo, which answers a canned draft)."`
		Drafting  bool             `json:"drafting" doc:"A draft is being written now."`
	}
}

type GitDraftRequest struct {
	Body struct {
		Kind       GitDraftKind `json:"kind" doc:"commit: a commit message; pr: a pull request's title and description."`
		StagedOnly bool         `json:"staged_only,omitempty" doc:"For a commit message: only the staged changes. By default every uncommitted change counts (staged, unstaged and untracked)."`
	}
}

type GitDraftResponse struct {
	Body struct {
		Kind      GitDraftKind `json:"kind" doc:"What was drafted."`
		Text      string       `json:"text,omitempty" doc:"The commit message: a subject line, then an optional body after a blank line."`
		Title     string       `json:"title,omitempty" doc:"The pull request's title."`
		PRBody    string       `json:"body,omitempty" doc:"The pull request's description, Markdown."`
		Base      string       `json:"base,omitempty" doc:"The branch the pull request goes to."`
		Files     int          `json:"files" doc:"How many changed files the draft was made from."`
		Truncated bool         `json:"truncated" doc:"The agent saw only part of the changes: the patch was cut to its budget (200,000 bytes shared across the files) or files were left out."`
	}
}

// gitAPI reads the changes in the agent's working directory and drafts a
// commit message or pull request description from them with the agent's
// CLI run headless (lib/gitdraft); drafter is nil when the agent can't.
type gitAPI struct {
	cwd     string
	drafter *gitdraft.Drafter
}

func (s *Server) registerGitRoutes(cwd string, agent gitdraft.Agent) {
	g := &gitAPI{cwd: cwd}
	if agent != nil {
		g.drafter = &gitdraft.Drafter{Dir: cwd, Agent: agent}
	}
	huma.Get(s.api, "/git/changes", g.getChanges, func(o *huma.Operation) {
		o.Summary = "List the uncommitted changes"
		o.Description = "Returns the git repository the agent's working directory is in, its branch, upstream and " +
			"likely base branch, and the files with uncommitted changes (staged, unstaged, untracked, conflicted). " +
			"Git only reads the repository's objects, refs and index: Tendyard compares the working tree itself, " +
			"so no program the repository configures runs (filters, textconv, external diff, fsmonitor, hooks). " +
			"A file a filter changes (Git LFS, line endings) can show as modified. Outside a repository `repo` is false."
	})
	huma.Post(s.api, "/git/draft", g.postDraft, func(o *huma.Operation) {
		o.Summary = "Draft a commit message or pull request description"
		o.Description = "Runs the agent's CLI once, headless, in the working directory with the changes as its " +
			"prompt, and returns its draft: `kind` commit gives `text`, a commit message for every uncommitted " +
			"change (or the staged ones, `staged_only`); `kind` pr gives `title` and `body` for the changes " +
			"since HEAD left the base branch, including those not committed yet, following the repository's pull " +
			"request template if it has one. Claude Code runs as `claude -p --no-session-persistence --model sonnet` " +
			"without tools, MCP servers or hooks; Codex as `codex exec --ephemeral --sandbox read-only`; both with " +
			"the agent's environment, without Tendyard's secrets, on the CLI's own login. Neither touches the " +
			"agent's session, and Tendyard never commits or pushes. The patch is cut to 200,000 bytes shared " +
			"across the files. 400 outside a repository, without changes, or for a pull request without a base " +
			"branch; 409 while another draft is written; 501 when the agent can't draft (Pi, Antigravity CLI); " +
			"502 when the CLI fails (its output says why, e.g. it isn't logged in); 504 after 90 seconds."
		o.Errors = []int{400, 409, 501, 502, 504}
	})
}

func (g *gitAPI) getChanges(ctx context.Context, _ *struct{}) (*GitChangesResponse, error) {
	st, err := gitdraft.ReadStatus(ctx, g.cwd)
	if err != nil {
		return nil, err
	}
	resp := &GitChangesResponse{}
	b := &resp.Body
	b.Repo, b.Root, b.Branch, b.Head, b.Upstream = st.Repo, st.Root, st.Branch, st.Head, st.Upstream
	b.Base, b.Ahead, b.Truncated = st.Base, st.Ahead, st.Truncated
	b.Files = make([]GitChangedFile, 0, len(st.Files))
	for _, f := range st.Files {
		b.Files = append(b.Files, GitChangedFile{Path: f.Path, Area: GitChangeArea(f.Area), Change: GitChangeKind(f.Change)})
	}
	b.CanDraft = g.drafter != nil
	b.Drafting = g.drafter != nil && g.drafter.Running()
	return resp, nil
}

func (g *gitAPI) postDraft(ctx context.Context, input *GitDraftRequest) (*GitDraftResponse, error) {
	if g.drafter == nil {
		return nil, huma.Error501NotImplemented("this agent can't draft commit messages or pull request descriptions; Claude Code and Codex can")
	}
	draft, err := g.drafter.Draft(ctx, gitdraft.Request{Kind: gitdraft.Kind(input.Body.Kind), StagedOnly: input.Body.StagedOnly})
	var agentErr *gitdraft.AgentError
	switch {
	case err == nil:
	case errors.Is(err, gitdraft.ErrBusy):
		return nil, huma.Error409Conflict(err.Error())
	case errors.Is(err, gitdraft.ErrNotRepo), errors.Is(err, gitdraft.ErrNoChanges), errors.Is(err, gitdraft.ErrNoBase):
		return nil, huma.Error400BadRequest(err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return nil, huma.Error504GatewayTimeout("the agent didn't finish the draft in 90 seconds")
	case errors.As(err, &agentErr):
		return nil, huma.Error502BadGateway(err.Error())
	default:
		return nil, err
	}
	resp := &GitDraftResponse{}
	b := &resp.Body
	b.Kind, b.Text, b.Title, b.PRBody, b.Base = GitDraftKind(draft.Kind), draft.Text, draft.Title, draft.Body, draft.Base
	b.Files, b.Truncated = draft.Files, draft.Truncated
	return resp, nil
}
