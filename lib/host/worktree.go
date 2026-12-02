package host

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// repoDir finds key's repository, cloning it when the launcher may. A
// clone goes to a directory of its own first, so one cut short leaves
// nothing behind.
func (l *Launcher) repoDir(ctx context.Context, key hostapi.Key, mode string) (string, error) {
	l.mu.Lock()
	dir, ok := l.repos[key.Repo()]
	l.mu.Unlock()
	if ok {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
	}
	l.rescan(ctx)
	l.mu.Lock()
	dir, ok = l.repos[key.Repo()]
	l.mu.Unlock()
	if ok {
		return dir, nil
	}
	if !l.config.CloneMissing() {
		return "", jsonapi.Errorf(http.StatusUnprocessableEntity, "repo_missing", "this machine has no clone of %s", key.Repo())
	}
	dir = filepath.Join(l.config.Workdir, key.Owner, key.Name)
	if _, err := os.Stat(dir); err == nil {
		return "", jsonapi.Errorf(http.StatusConflict, "repo_conflict", "%s exists but isn't a clone of %s", dir, key.Repo())
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), "."+key.Name+".clone-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	remote := "git@github.com:" + key.Repo() + ".git"
	if mode != "" {
		remote = "https://github.com/" + key.Repo() + ".git"
	}
	l.logger.Info("Cloning a repository", "repo", key.Repo(), "dir", dir)
	if _, err := git(ctx, tmp, l.gitEnv(key, nil, mode), "clone", "--quiet", remote, "."); err != nil {
		return "", jsonapi.Errorf(http.StatusBadGateway, "clone_failed", "%v", err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		return "", err
	}
	l.mu.Lock()
	l.repos[key.Repo()] = dir
	l.mu.Unlock()
	return dir, nil
}

// defaultBranch is the branch origin's HEAD names, else main.
func defaultBranch(ctx context.Context, repoDir string) string {
	ref, err := git(ctx, repoDir, nil, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
	if err == nil {
		if branch, ok := strings.CutPrefix(ref, "origin/"); ok && branch != "" {
			return branch
		}
	}
	return "main"
}

// ensureWorktree puts a worktree of branch at path: the one there, a local
// or remote branch of that name, or a new branch from origin's base.
func ensureWorktree(ctx context.Context, repoDir, path, branch, base string, env []string) error {
	if _, err := os.Stat(path); err == nil {
		head, err := git(ctx, path, nil, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil || head != branch {
			return jsonapi.Errorf(http.StatusConflict, "worktree_conflict", "%s exists and isn't a worktree on %s", path, branch)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	_, _ = git(ctx, repoDir, nil, "worktree", "prune")
	has := func(ref string) bool {
		_, err := git(ctx, repoDir, nil, "rev-parse", "--verify", "--quiet", ref)
		return err == nil
	}
	var args []string
	switch {
	case has("refs/heads/" + branch):
		args = []string{"worktree", "add", "--quiet", path, branch}
	case has("refs/remotes/origin/" + branch):
		args = []string{"worktree", "add", "--quiet", "-b", branch, path, "origin/" + branch}
	case has("refs/remotes/origin/" + base):
		args = []string{"worktree", "add", "--quiet", "--no-track", "-b", branch, path, "origin/" + base}
	default:
		return jsonapi.Errorf(http.StatusUnprocessableEntity, "no_base_branch", "origin has no branch %s to start %s from", base, branch)
	}
	if _, err := git(ctx, repoDir, env, args...); err != nil {
		return jsonapi.Errorf(http.StatusConflict, "worktree_failed", "%v", err)
	}
	return nil
}

// removeWorktree removes a job's worktree and its local branch from repo.
func (l *Launcher) removeWorktree(ctx context.Context, key hostapi.Key, repo, worktree, branch string) []error {
	defer l.locks.lock("repo:" + key.Repo())()
	var errs []error
	if _, err := os.Stat(worktree); err == nil {
		if _, err := git(ctx, repo, nil, "worktree", "remove", "--force", worktree); err != nil {
			errs = append(errs, err)
		}
	}
	_, _ = git(ctx, repo, nil, "worktree", "prune")
	if _, err := git(ctx, repo, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		if _, err := git(ctx, repo, nil, "branch", "--quiet", "-D", branch); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}
