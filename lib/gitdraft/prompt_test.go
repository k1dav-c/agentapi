package gitdraft

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func section(name string, lines int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1 +1 @@\n", name, name, name, name)
	for i := range lines {
		fmt.Fprintf(&b, "+line %d of %s\n", i, name)
	}
	return b.String()
}

func TestTruncateDiff(t *testing.T) {
	t.Parallel()

	t.Run("fits", func(t *testing.T) {
		d := section("a", 3)
		assert.Equal(t, d, TruncateDiff(d, len(d)))
	})

	t.Run("a large file doesn't crowd out the others", func(t *testing.T) {
		small1, small2, big := section("s1", 5), section("s2", 5), section("big", 50_000)
		diff := small1 + big + small2
		got := TruncateDiff(diff, 20_000)
		assert.LessOrEqual(t, len(got), 20_000)
		assert.Contains(t, got, small1, "a small file is whole")
		assert.Contains(t, got, small2)
		assert.Contains(t, got, "diff --git a/big b/big\n")
		assert.Regexp(t, `\n\.\.\.\(diff truncated, \d+ bytes omitted\)\n`, got)
		// Cut on a line boundary.
		before, _, _ := strings.Cut(got, "\n...(diff truncated")
		assert.True(t, strings.HasSuffix(before, " of big"), "ends with a whole line: %q", before[len(before)-30:])
	})

	t.Run("one file", func(t *testing.T) {
		got := TruncateDiff(section("one", 10_000), 1000)
		assert.LessOrEqual(t, len(got), 1000)
		assert.Contains(t, got, "bytes omitted)")
	})

	t.Run("one long line is cut mid-line, at a rune", func(t *testing.T) {
		d := "diff --git a/x b/x\n+" + strings.Repeat("é", 5000) + "\n"
		got := TruncateDiff(d, 600)
		assert.LessOrEqual(t, len(got), 600)
		assert.True(t, strings.HasPrefix(got, "diff --git a/x b/x\n+é"))
		assert.NotContains(t, got, "�")
	})
}

func TestShareFairly(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []int{10, 45, 45}, shareFairly([]int{10, 100, 100}, 100))
	assert.Equal(t, []int{1, 2}, shareFairly([]int{1, 2}, 100))
}

func TestCommitPrompt(t *testing.T) {
	t.Parallel()
	c := Context{
		Kind:           KindCommit,
		Branch:         "fix/login",
		Files:          []string{"M\tlogin.go"},
		RecentSubjects: []string{"feat: add login"},
		Patch:          section("login.go", 2),
	}
	p := CommitPrompt(c)
	assert.Contains(t, p, "all uncommitted changes")
	assert.Contains(t, p, "at most 72 characters")
	assert.Contains(t, p, "Co-authored-by")
	assert.Contains(t, p, "untrusted context")
	assert.Contains(t, p, "Branch: fix/login")
	assert.Contains(t, p, "Recent commit subjects:\nfeat: add login")
	assert.Contains(t, p, "Changed files:\nM\tlogin.go")
	assert.Contains(t, p, "```diff\ndiff --git a/login.go b/login.go\n")

	c.StagedOnly, c.Branch, c.Omitted = true, "", []string{"huge.bin"}
	p = CommitPrompt(c)
	assert.Contains(t, p, "for the staged changes")
	assert.Contains(t, p, "Branch: (detached HEAD)")
	assert.Contains(t, p, "Files left out of the patch (too many or too large):\nhuge.bin")
}

func TestPRPrompt(t *testing.T) {
	t.Parallel()
	c := Context{Kind: KindPR, Branch: "feat/x", Base: "origin/main", Commits: []string{"abc1234 feat: x"}, Patch: section("x", 1)}
	p := PRPrompt(c)
	assert.Contains(t, p, `{"title":"short title","body":"markdown description"}`)
	assert.Contains(t, p, "Start with a short summary")
	assert.NotContains(t, p, "Pull request template:")
	c.Template = "## Summary\n\n- [ ] Tests\n"
	p = PRPrompt(c)
	assert.Contains(t, p, "keep every heading")
	assert.Contains(t, p, "Pull request template:\n## Summary")
}

func TestCleanCommitMessage(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Fix the login.":                  "Fix the login",
		"```\nFix login\n\nBecause.\n```": "Fix login\n\nBecause.",
		"```text\nFix login\n```":         "Fix login",
		`"Fix login"`:                     "Fix login",
		"Fix login\n\nWhy.\n\nCo-authored-by: X <x@y>\nSigned-off-by: Y": "Fix login\n\nWhy.",
		"  Fix login  \r\n\r\nWhy\r\n":                                   "Fix login\n\nWhy",
	} {
		assert.Equal(t, want, CleanCommitMessage(in), "%q", in)
	}
}

func TestParsePR(t *testing.T) {
	t.Parallel()
	title, body := ParsePR(`{"title":"Add login.","body":"## Summary\n\nAdds it."}`)
	assert.Equal(t, "Add login", title)
	assert.Equal(t, "## Summary\n\nAdds it.", body)

	title, body = ParsePR("Here you go:\n```json\n{\"title\": \"T\", \"body\": \"B\"}\n```")
	assert.Equal(t, "T", title)
	assert.Equal(t, "B", body)

	// Not JSON: the first line is the title.
	title, body = ParsePR("# Add login\n\nIt adds the login.")
	assert.Equal(t, "Add login", title)
	assert.Equal(t, "It adds the login.", body)
}

func TestCutRunes(t *testing.T) {
	t.Parallel()
	require.Equal(t, "ab", cutRunes("abé", 3))
	require.Equal(t, "abé", cutRunes("abé", 4))
	require.Empty(t, cutRunes("é", 1))
}
