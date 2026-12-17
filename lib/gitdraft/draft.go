package gitdraft

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// DraftTimeout bounds a draft: reading the changes and the agent's run.
const DraftTimeout = 90 * time.Second

// The refusals of Drafter.Draft, before the agent runs.
var (
	// ErrBusy: another draft is being written.
	ErrBusy = errors.New("a draft is already being written")
	// ErrNotRepo: the directory isn't in a git repository.
	ErrNotRepo = errors.New("the working directory isn't in a git repository")
	// ErrNoChanges: there is nothing to draft from.
	ErrNoChanges = errors.New("there are no changes to draft from")
	// ErrNoBase: a pull request has no base branch to compare with.
	ErrNoBase = errors.New("no base branch found to compare with (origin/HEAD, origin/main, origin/master, main or master)")
)

// Request is what to draft.
type Request struct {
	Kind Kind
	// StagedOnly drafts a commit message for the staged changes only.
	StagedOnly bool
}

// Draft is what the agent wrote.
type Draft struct {
	Kind Kind
	// Text is a commit message.
	Text string
	// Title and Body are a pull request's.
	Title, Body string
	// Base is the branch the pull request goes to.
	Base string
	// Files is how many changed files the draft was made from, and
	// Truncated whether the agent saw only part of their patch.
	Files     int
	Truncated bool
}

// Drafter drafts commit messages and pull request descriptions from the
// changes in Dir with Agent, one at a time.
type Drafter struct {
	Dir   string
	Agent Agent
	// Timeout bounds a draft; zero is DraftTimeout.
	Timeout time.Duration

	running atomic.Bool
}

// Running reports whether a draft is being written.
func (d *Drafter) Running() bool { return d.running.Load() }

// Draft writes the draft req asks for; ErrBusy while another one is
// written.
func (d *Drafter) Draft(ctx context.Context, req Request) (Draft, error) {
	if !d.running.CompareAndSwap(false, true) {
		return Draft{}, ErrBusy
	}
	defer d.running.Store(false)
	timeout := d.Timeout
	if timeout == 0 {
		timeout = DraftTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	c, paths, err := BuildContext(ctx, d.Dir, req)
	if err != nil {
		return Draft{}, err
	}
	prompt := CommitPrompt(c)
	if req.Kind == KindPR {
		prompt = PRPrompt(c)
	}
	answer, err := d.Agent.Run(ctx, Job{Dir: d.Dir, Kind: req.Kind, Prompt: prompt, Files: paths})
	if err != nil {
		return Draft{}, err
	}
	draft := Draft{
		Kind:      req.Kind,
		Base:      c.Base,
		Files:     len(paths),
		Truncated: len(c.Omitted) > 0 || len(c.Patch) > DiffBudget,
	}
	if req.Kind == KindPR {
		draft.Title, draft.Body = ParsePR(answer)
	} else {
		draft.Text = CleanCommitMessage(answer)
	}
	return draft, nil
}

// BuildContext reads what a prompt for req needs from the repository dir
// is in, and the changed files' paths. A commit message is drafted from
// HEAD to the index (staged only) or to the working tree; a pull request's
// description from where HEAD left the base branch to the working tree, so
// it includes what isn't committed yet.
func BuildContext(ctx context.Context, dir string, req Request) (Context, []string, error) {
	r, st, err := open(ctx, dir)
	if err != nil {
		return Context{}, nil, err
	}
	if !st.Repo {
		return Context{}, nil, ErrNotRepo
	}
	c := Context{Kind: req.Kind, StagedOnly: req.StagedOnly && req.Kind == KindCommit, Branch: st.Branch, Base: st.Base}
	files, err := r.changes(ctx, st.Head)
	if err != nil {
		return Context{}, nil, err
	}
	from := st.Head
	if req.Kind == KindPR {
		if st.MergeBase == "" {
			return Context{}, nil, ErrNoBase
		}
		from = st.MergeBase
		committed, err := r.committed(ctx, st.MergeBase, st.Head)
		if err != nil {
			return Context{}, nil, err
		}
		files = append(committed, files...)
		if c.Commits, err = r.log(ctx, st.MergeBase+"..HEAD", 100, "%h %s"); err != nil {
			return Context{}, nil, err
		}
		c.Template = readTemplate(r.root)
	}
	if st.Head != "" {
		if c.RecentSubjects, err = r.log(ctx, "HEAD", 10, "%s"); err != nil {
			return Context{}, nil, err
		}
	}
	// One line per path: its staged change for a staged-only commit, its
	// first change listed otherwise (a pull request's committed change
	// comes first; a path a later change brings back counts as modified).
	seen := map[string]bool{}
	var paths []string
	for _, f := range files {
		if c.StagedOnly && f.Area != AreaStaged || seen[f.Path] {
			continue
		}
		seen[f.Path] = true
		paths = append(paths, f.Path)
		c.Files = append(c.Files, f.Change.letter()+"\t"+f.Path)
	}
	if len(paths) == 0 {
		return Context{}, nil, ErrNoChanges
	}
	sorted := slices.Clone(paths)
	slices.Sort(sorted)
	c.Patch, c.Omitted, err = r.patch(ctx, from, c.StagedOnly, sorted)
	if err != nil {
		return Context{}, nil, err
	}
	return c, paths, nil
}

// committed lists the files that differ between the commits from and to.
func (r repo) committed(ctx context.Context, from, to string) ([]File, error) {
	old, err := r.readTree(ctx, from)
	if err != nil {
		return nil, err
	}
	cur, err := r.readTree(ctx, to)
	if err != nil {
		return nil, err
	}
	var files []File
	for path, e := range cur {
		if c, ok := compareEntries(old[path], e); ok {
			files = append(files, File{Path: path, Area: AreaStaged, Change: c})
		}
	}
	for path := range old {
		if _, ok := cur[path]; !ok {
			files = append(files, File{Path: path, Area: AreaStaged, Change: ChangeDeleted})
		}
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

// log returns up to n lines of git log's format for the commits of rev,
// newest first: no merges, no signatures, no patches.
func (r repo) log(ctx context.Context, rev string, n int, format string) ([]string, error) {
	out, err := r.git(ctx, 1<<20, "log", "--no-show-signature", "--no-merges", "--no-color",
		fmt.Sprintf("-n%d", n), "--format="+format, rev, "--")
	if err != nil {
		return nil, err
	}
	var lines []string
	for line := range strings.SplitSeq(strings.TrimSpace(out), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

// templatePaths are where GitHub looks for a pull request template.
var templatePaths = []string{
	".github/pull_request_template.md", ".github/PULL_REQUEST_TEMPLATE.md",
	"pull_request_template.md", "PULL_REQUEST_TEMPLATE.md",
	"docs/pull_request_template.md", "docs/PULL_REQUEST_TEMPLATE.md",
}

// readTemplate returns the repository's pull request template, read inside
// it, or "".
func readTemplate(dir string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	for _, p := range templatePaths {
		f, err := root.Open(p)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, 16<<10))
		_ = f.Close()
		if err == nil && strings.TrimSpace(string(data)) != "" {
			return string(data)
		}
	}
	return ""
}
