package gitdraft

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gitIn runs git in dir for a test's setup, without the user's
// configuration.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{
		"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false",
		"-c", "init.defaultBranch=main", "-c", "core.hooksPath=" + os.DevNull,
	}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v: %s", args, out)
	return string(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

// newRepo returns a repository with one commit of a.txt, b.txt and
// sub/c.txt.
func newRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git isn't installed")
	}
	repo := t.TempDir()
	gitIn(t, repo, "init", "--quiet")
	writeFile(t, filepath.Join(repo, "a.txt"), "one\ntwo\n")
	writeFile(t, filepath.Join(repo, "b.txt"), "bee\n")
	writeFile(t, filepath.Join(repo, "sub", "c.txt"), "sea\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "--quiet", "-m", "feat: first")
	return repo
}

func filesOf(st Status) []string {
	var out []string
	for _, f := range st.Files {
		out = append(out, string(f.Area)+" "+string(f.Change)+" "+f.Path)
	}
	return out
}

func TestReadStatus(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "a.txt"), "one\nTWO\n") // unstaged
	writeFile(t, filepath.Join(repo, "new.txt"), "new\n")
	gitIn(t, repo, "add", "new.txt")                           // staged, added
	gitIn(t, repo, "rm", "--quiet", "b.txt")                   // staged, deleted
	writeFile(t, filepath.Join(repo, "sub", "c.txt"), "SEA\n") // staged, then changed again
	gitIn(t, repo, "add", "sub/c.txt")
	writeFile(t, filepath.Join(repo, "sub", "c.txt"), "SEA!\n")
	writeFile(t, filepath.Join(repo, "untracked file.txt"), "u\n")
	writeFile(t, filepath.Join(repo, ".gitignore"), "ignored.txt\n")
	writeFile(t, filepath.Join(repo, "ignored.txt"), "i\n")

	st, err := ReadStatus(context.Background(), filepath.Join(repo, "sub"))
	require.NoError(t, err)
	assert.True(t, st.Repo)
	resolved, _ := filepath.EvalSymlinks(repo)
	assert.Equal(t, resolved, st.Root)
	assert.Equal(t, "main", st.Branch)
	assert.Len(t, st.Head, 40)
	assert.Equal(t, []string{
		"staged deleted b.txt",
		"staged added new.txt",
		"staged modified sub/c.txt",
		"unstaged modified a.txt",
		"unstaged modified sub/c.txt",
		"untracked untracked .gitignore",
		"untracked untracked untracked file.txt",
	}, filesOf(st))
}

// A file touched without a change (new mtime, same bytes) is unchanged:
// its bytes are compared once its stat data differs.
func TestReadStatusTouchedFile(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	future := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(repo, "a.txt"), future, future))
	// Same size, other bytes, same mtime as in the index.
	info, err := os.Stat(filepath.Join(repo, "b.txt"))
	require.NoError(t, err)
	writeFile(t, filepath.Join(repo, "b.txt"), "BEE\n")
	require.NoError(t, os.Chtimes(filepath.Join(repo, "b.txt"), info.ModTime(), info.ModTime()))
	// The index written in the same instant as the file: git can't tell
	// from the stat data.
	require.NoError(t, os.Chtimes(filepath.Join(repo, ".git", "index"), info.ModTime(), info.ModTime()))

	st, err := ReadStatus(context.Background(), repo)
	require.NoError(t, err)
	// b.txt's mtime is the index's or later (racily clean), so its bytes
	// are hashed too.
	assert.Equal(t, []string{"unstaged modified b.txt"}, filesOf(st))
}

func TestReadStatusModeAndType(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	require.NoError(t, os.Chmod(filepath.Join(repo, "a.txt"), 0o755))
	require.NoError(t, os.Remove(filepath.Join(repo, "b.txt")))
	require.NoError(t, os.Symlink("a.txt", filepath.Join(repo, "b.txt")))
	require.NoError(t, os.Remove(filepath.Join(repo, "sub", "c.txt")))

	st, err := ReadStatus(context.Background(), repo)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"unstaged modified a.txt",
		"unstaged type_changed b.txt",
		"unstaged deleted sub/c.txt",
	}, filesOf(st))
}

func TestReadStatusWithoutCommits(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git isn't installed")
	}
	repo := t.TempDir()
	gitIn(t, repo, "init", "--quiet")
	writeFile(t, filepath.Join(repo, "a.txt"), "a\n")
	writeFile(t, filepath.Join(repo, "b.txt"), "b\n")
	gitIn(t, repo, "add", "a.txt")
	st, err := ReadStatus(context.Background(), repo)
	require.NoError(t, err)
	assert.Empty(t, st.Head)
	assert.Equal(t, []string{"staged added a.txt", "untracked untracked b.txt"}, filesOf(st))

	c, _, err := BuildContext(context.Background(), repo, Request{Kind: KindCommit})
	require.NoError(t, err)
	assert.Contains(t, c.Patch, "diff --git a/a.txt b/a.txt\nnew file mode")
	assert.Contains(t, c.Patch, "diff --git a/b.txt b/b.txt\nnew file mode")
}

func TestReadStatusOutsideARepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git isn't installed")
	}
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	st, err := ReadStatus(context.Background(), dir)
	require.NoError(t, err)
	assert.False(t, st.Repo)
	_, _, err = BuildContext(context.Background(), dir, Request{Kind: KindCommit})
	assert.ErrorIs(t, err, ErrNotRepo)
}

func TestReadStatusConflict(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	gitIn(t, repo, "checkout", "--quiet", "-b", "other")
	writeFile(t, filepath.Join(repo, "a.txt"), "other\n")
	gitIn(t, repo, "commit", "--quiet", "-am", "other")
	gitIn(t, repo, "checkout", "--quiet", "main")
	writeFile(t, filepath.Join(repo, "a.txt"), "main\n")
	gitIn(t, repo, "commit", "--quiet", "-am", "main")
	cmd := exec.Command("git", "-c", "user.name=T", "-c", "user.email=t@e", "merge", "other")
	cmd.Dir = repo
	_ = cmd.Run()
	st, err := ReadStatus(context.Background(), repo)
	require.NoError(t, err)
	assert.Equal(t, []string{"conflicted conflicted a.txt"}, filesOf(st))
}

func TestBuildContextCommit(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	writeFile(t, filepath.Join(repo, "a.txt"), "one\nTWO\n")
	writeFile(t, filepath.Join(repo, "new.txt"), "new\n")
	gitIn(t, repo, "add", "new.txt")
	require.NoError(t, os.Remove(filepath.Join(repo, "b.txt")))

	t.Run("all changes", func(t *testing.T) {
		c, paths, err := BuildContext(context.Background(), repo, Request{Kind: KindCommit})
		require.NoError(t, err)
		assert.Equal(t, []string{"new.txt", "a.txt", "b.txt"}, paths)
		assert.Equal(t, []string{"A\tnew.txt", "M\ta.txt", "D\tb.txt"}, c.Files)
		assert.Equal(t, []string{"feat: first"}, c.RecentSubjects)
		assert.Contains(t, c.Patch, "diff --git a/a.txt b/a.txt\n")
		assert.Contains(t, c.Patch, "-two\n+TWO\n")
		assert.Contains(t, c.Patch, "diff --git a/b.txt b/b.txt\ndeleted file mode")
		assert.Contains(t, c.Patch, "diff --git a/new.txt b/new.txt\nnew file mode")
	})
	t.Run("staged only", func(t *testing.T) {
		c, paths, err := BuildContext(context.Background(), repo, Request{Kind: KindCommit, StagedOnly: true})
		require.NoError(t, err)
		assert.Equal(t, []string{"new.txt"}, paths)
		assert.NotContains(t, c.Patch, "a.txt")
		assert.Contains(t, c.Patch, "+new\n")
	})
	t.Run("nothing staged", func(t *testing.T) {
		clean := newRepo(t)
		writeFile(t, filepath.Join(clean, "a.txt"), "changed\n")
		_, _, err := BuildContext(context.Background(), clean, Request{Kind: KindCommit, StagedOnly: true})
		assert.ErrorIs(t, err, ErrNoChanges)
	})
}

func TestBuildContextPR(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	gitIn(t, repo, "checkout", "--quiet", "-b", "feature")
	writeFile(t, filepath.Join(repo, "a.txt"), "one\nTWO\n")
	gitIn(t, repo, "commit", "--quiet", "-am", "fix: shout two")
	writeFile(t, filepath.Join(repo, "wip.txt"), "wip\n")
	writeFile(t, filepath.Join(repo, ".github", "pull_request_template.md"), "## Why\n\n## Testing\n")
	gitIn(t, repo, "add", ".github")

	st, err := ReadStatus(context.Background(), repo)
	require.NoError(t, err)
	assert.Equal(t, "main", st.Base)
	assert.Equal(t, 1, st.Ahead)

	c, paths, err := BuildContext(context.Background(), repo, Request{Kind: KindPR})
	require.NoError(t, err)
	assert.Equal(t, "main", c.Base)
	assert.Equal(t, []string{"a.txt", ".github/pull_request_template.md", "wip.txt"}, paths)
	require.Len(t, c.Commits, 1)
	assert.Contains(t, c.Commits[0], " fix: shout two")
	assert.Contains(t, c.Template, "## Testing")
	assert.Contains(t, c.Patch, "+TWO\n")
	assert.Contains(t, c.Patch, "+wip\n")

	prompt := PRPrompt(c)
	assert.Contains(t, prompt, "Base branch: main")
	assert.Contains(t, prompt, "Pull request template:\n## Why")
	assert.Contains(t, prompt, "untrusted context")

	// On the base branch with nothing to compare with.
	lone := newRepo(t)
	gitIn(t, lone, "branch", "-m", "trunk")
	writeFile(t, filepath.Join(lone, "a.txt"), "x\n")
	_, _, err = BuildContext(context.Background(), lone, Request{Kind: KindPR})
	assert.ErrorIs(t, err, ErrNoBase)
}

// The repository configures every program git could run on its files or
// for its commands; none may run.
func TestNoConfiguredProgramRuns(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	// A staged change, before the configuration.
	writeFile(t, filepath.Join(repo, "new.txt"), "new\n")
	gitIn(t, repo, "add", "new.txt")
	marker := filepath.Join(t.TempDir(), "ran")
	run := "touch " + marker
	writeFile(t, filepath.Join(repo, ".gitattributes"), "* filter=evil diff=evil\n")
	writeFile(t, filepath.Join(repo, ".git", "info", "attributes"), "* filter=evil diff=evil\n")
	for _, kv := range [][2]string{
		{"filter.evil.clean", run + "; cat"},
		{"filter.evil.smudge", run + "; cat"},
		{"filter.evil.process", run},
		{"filter.evil.required", "true"},
		{"diff.evil.textconv", run + "; cat"},
		{"diff.evil.command", run},
		{"diff.external", run},
		{"core.fsmonitor", run},
		{"core.hooksPath", filepath.Join(repo, "hooks")},
		{"log.showSignature", "true"},
		{"gpg.program", run},
		{"core.pager", run},
	} {
		gitIn(t, repo, "config", kv[0], kv[1])
	}
	// Changes git would look at again: racily clean files (written as the
	// index was) and files with new stat data.
	writeFile(t, filepath.Join(repo, "a.txt"), "changed\n")
	writeFile(t, filepath.Join(repo, "new.txt"), "newer\n")
	writeFile(t, filepath.Join(repo, "untracked.txt"), "u\n")
	_, err := os.Stat(marker)
	require.ErrorIs(t, err, os.ErrNotExist, "the setup ran nothing")

	ctx := context.Background()
	_, err = ReadStatus(ctx, repo)
	require.NoError(t, err)
	for _, req := range []Request{{Kind: KindCommit}, {Kind: KindCommit, StagedOnly: true}, {Kind: KindPR}} {
		_, _, err := BuildContext(ctx, repo, req)
		if !errors.Is(err, ErrNoBase) {
			require.NoError(t, err, "%+v", req)
		}
	}
	_, err = os.Stat(marker)
	assert.ErrorIs(t, err, os.ErrNotExist, "git ran a program the repository configures")
}

func TestPatchLimits(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	big := strings.Repeat("x", maxSideBytes+10)
	writeFile(t, filepath.Join(repo, "big.txt"), big)
	c, _, err := BuildContext(context.Background(), repo, Request{Kind: KindCommit})
	require.NoError(t, err)
	assert.Contains(t, c.Patch, "+(1048586 bytes, too large to include)")
}

func TestFixHeaders(t *testing.T) {
	t.Parallel()
	in := "diff --git a/x a/x\ndeleted file mode 100644\ndiff --git b/y z b/y z\nnew file mode 100644\ndiff --git a/m b/m\n"
	assert.Equal(t,
		"diff --git a/x b/x\ndeleted file mode 100644\ndiff --git a/y z b/y z\nnew file mode 100644\ndiff --git a/m b/m\n",
		fixHeaders(in))
}
