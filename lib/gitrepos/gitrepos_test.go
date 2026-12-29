package gitrepos

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/instanceapi"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
}

// clone writes what git keeps of a clone in dir, last used at used.
func clone(t *testing.T, dir, origin, branch string, used time.Time) {
	t.Helper()
	write(t, filepath.Join(dir, ".git", "config"), "[core]\n\tbare = false\n[remote \"upstream\"]\n\turl = https://github.com/other/one\n[remote \"origin\"]\n\turl = "+origin+"\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n")
	head := filepath.Join(dir, ".git", "HEAD")
	write(t, head, "ref: refs/heads/"+branch+"\n")
	require.NoError(t, os.Chtimes(head, used, used))
}

func paths(repos []instanceapi.GitRepo) []string {
	var out []string
	for _, repo := range repos {
		out = append(out, repo.Path)
	}
	return out
}

func TestScan(t *testing.T) {
	home := t.TempDir()
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	in := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	clone(t, in("api"), "https://me:ghp_secret@github.com/acme/api.git", "fix/cart", at)
	clone(t, in("work", "client", "web"), "git@gitlab.example.com:team/sub/web.git", "main", at.Add(time.Hour))
	clone(t, in("a", "b", "c", "deep"), "git@github.com:acme/deep.git", "main", at)
	clone(t, in("node_modules", "dep"), "git@github.com:acme/dep.git", "main", at)
	clone(t, in(".cache", "tool"), "git@github.com:acme/tool.git", "main", at)
	clone(t, in("api", "nested"), "git@github.com:acme/nested.git", "main", at)
	clone(t, in("local"), "/srv/git/local.git", "main", at)
	// Two worktrees of a bare clone: one repository, where it was last used.
	write(t, in("wt", ".bare", "config"), "[remote \"origin\"]\n\turl = ssh://git@github.com:22/acme/wt\n")
	for i, name := range []string{"main", "feature"} {
		gitDir := in("wt", ".bare", "worktrees", name)
		write(t, filepath.Join(gitDir, "commondir"), "../..\n")
		write(t, filepath.Join(gitDir, "HEAD"), "ref: refs/heads/"+name+"\n")
		used := at.Add(time.Duration(i+2) * time.Hour)
		require.NoError(t, os.Chtimes(filepath.Join(gitDir, "HEAD"), used, used))
		write(t, in("wt", name, ".git"), "gitdir: "+gitDir+"\n")
	}

	repos := Scan(t.Context(), home)
	assert.Equal(t, []instanceapi.GitRepo{
		{Name: "acme/wt", Host: "github.com", Path: in("wt", "feature"), Branch: "feature", UsedAt: at.Add(3 * time.Hour)},
		{Name: "team/sub/web", Host: "gitlab.example.com", Path: in("work", "client", "web"), Branch: "main", UsedAt: at.Add(time.Hour)},
		{Name: "acme/api", Host: "github.com", Path: in("api"), Branch: "fix/cart", UsedAt: at},
	}, repos)
	sent, err := json.Marshal(repos)
	require.NoError(t, err)
	assert.NotContains(t, string(sent), "secret")

	// An agent in a directory of a repository has that one.
	require.NoError(t, os.MkdirAll(in("api", "cmd", "server"), 0o755))
	assert.Equal(t, []string{in("api")}, paths(Scan(t.Context(), in("api", "cmd", "server"))))
}

func TestParseRemote(t *testing.T) {
	for remote, want := range map[string][2]string{
		"git@github.com:acme/api.git":                   {"github.com", "acme/api"},
		"https://GitHub.com/acme/api/":                  {"github.com", "acme/api"},
		"https://user:token@git.example.com:8443/a/b/c": {"git.example.com", "a/b/c"},
		"ssh://git@github.com/acme/api.git?x=token":     {"github.com", "acme/api"},
		"/srv/git/api.git":                              {},
		"file:///srv/git/api.git":                       {},
		`C:\git\api`:                                    {},
		"../api":                                        {},
		"git@github.com:api":                            {},
		"":                                              {},
	} {
		host, name, ok := ParseRemote(remote)
		assert.Equal(t, want, [2]string{host, name}, remote)
		assert.Equal(t, want[0] != "", ok, remote)
	}
}
