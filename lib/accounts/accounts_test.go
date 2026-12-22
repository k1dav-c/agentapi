package accounts_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/accounts"
)

// scratch gives the test its own home, with no agent variables, and
// returns it with the accounts' root.
func scratch(t *testing.T) (home, root string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CODEX_SQLITE_HOME", "")
	return home, filepath.Join(home, ".agentapi", "accounts")
}

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func outcomes(links []accounts.Link) map[string]accounts.Outcome {
	out := map[string]accounts.Outcome{}
	for _, l := range links {
		out[l.Name] = l.Outcome
	}
	return out
}

func TestAddClaudeLinksWhatAccountsShare(t *testing.T) {
	home, root := scratch(t)
	claude := filepath.Join(home, ".claude")
	write(t, filepath.Join(claude, "settings.json"), `{"model":"opus"}`)
	write(t, filepath.Join(claude, "skills", "s", "SKILL.md"), "skill")
	write(t, filepath.Join(claude, ".credentials.json"), `{"secret":"x"}`)
	write(t, filepath.Join(home, ".claude.json"), `{"oauthAccount":{"emailAddress":"a@b"},"primaryApiKey":"sk","mcpServers":{"m":{"command":"x"}},"projects":{"/w":{"hasTrustDialogAccepted":true,"history":["p"]}}}`)

	store := accounts.Store{Root: root, Agent: accounts.Claude}
	dir, links, err := store.Add("work")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(root, "claude", "work"), dir)
	got := outcomes(links)
	assert.Equal(t, accounts.Linked, got["projects"])
	assert.Equal(t, accounts.Linked, got["history.jsonl"])
	assert.Equal(t, accounts.Linked, got["settings.json"])
	assert.Equal(t, accounts.Linked, got["skills"])
	assert.Equal(t, accounts.Absent, got["CLAUDE.md"], "not in the default directory")

	// The history is created in the default directory, the link's target.
	to, err := os.Readlink(filepath.Join(dir, "projects"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(claude, "projects"), to)
	assert.DirExists(t, filepath.Join(claude, "projects"))
	assert.FileExists(t, filepath.Join(claude, "history.jsonl"))
	// A session the account writes is in the default directory.
	write(t, filepath.Join(dir, "projects", "-w", "s1.jsonl"), "{}")
	assert.FileExists(t, filepath.Join(claude, "projects", "-w", "s1.jsonl"))

	// Credentials stay the account's: none yet.
	assert.NoFileExists(t, filepath.Join(dir, ".credentials.json"))
	// .claude.json starts with the MCP servers and trust, not the account.
	data, err := os.ReadFile(filepath.Join(dir, ".claude.json"))
	require.NoError(t, err)
	var seeded map[string]any
	require.NoError(t, json.Unmarshal(data, &seeded))
	assert.Contains(t, seeded, "mcpServers")
	assert.NotContains(t, seeded, "oauthAccount")
	assert.NotContains(t, seeded, "primaryApiKey")
	assert.Equal(t, map[string]any{"/w": map[string]any{"hasTrustDialogAccepted": true}}, seeded["projects"])

	list, err := store.List()
	require.NoError(t, err)
	assert.Equal(t, []accounts.Account{
		{Name: "default", Dir: claude, SignedIn: true},
		{Name: "work", Dir: dir, SignedIn: false},
	}, list)

	// Signed in: the account's credentials file.
	write(t, filepath.Join(dir, ".credentials.json"), "{}")
	list, err = store.List()
	require.NoError(t, err)
	assert.True(t, list[1].SignedIn)
}

func TestAddIsIdempotentAndKeepsTheAccountsOwn(t *testing.T) {
	home, root := scratch(t)
	codex := filepath.Join(home, ".codex")
	store := accounts.Store{Root: root, Agent: accounts.Codex}
	dir, links, err := store.Add("b")
	require.NoError(t, err)
	assert.Equal(t, accounts.Absent, outcomes(links)["config.toml"])
	assert.Equal(t, accounts.Linked, outcomes(links)["sessions"])

	// The agent replaced a shared file with its own, and made a directory
	// before the default had it.
	write(t, filepath.Join(dir, "AGENTS.md"), "mine")
	require.NoError(t, os.Mkdir(filepath.Join(dir, "skills"), 0o700))
	write(t, filepath.Join(codex, "config.toml"), `model = "x"`)
	write(t, filepath.Join(codex, "AGENTS.md"), "theirs")
	write(t, filepath.Join(codex, "skills", "a", "SKILL.md"), "a")

	_, links, err = store.Add("b")
	require.NoError(t, err)
	got := outcomes(links)
	assert.Equal(t, accounts.Unchanged, got["sessions"])
	assert.Equal(t, accounts.Linked, got["config.toml"], "linked once the default has it")
	assert.Equal(t, accounts.Kept, got["AGENTS.md"])
	assert.Equal(t, accounts.Linked, got["skills"], "an empty directory gives way")
	content, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	require.NoError(t, err)
	assert.Equal(t, "mine", string(content))
}

func TestEnvAndLogin(t *testing.T) {
	home, root := scratch(t)
	claude := accounts.Store{Root: root, Agent: accounts.Claude}
	env, _, err := claude.Env("default")
	require.NoError(t, err)
	assert.Nil(t, env, "the agent's own environment")
	_, _, err = claude.Env("nope")
	require.ErrorIs(t, err, accounts.ErrNotFound)

	_, _, err = claude.Add("work")
	require.NoError(t, err)
	env, _, err = claude.Env("work")
	require.NoError(t, err)
	assert.Equal(t, []string{"CLAUDE_CONFIG_DIR=" + claude.Dir("work")}, env)
	assert.Equal(t, "CLAUDE_CONFIG_DIR="+claude.Dir("work")+" claude auth login", claude.LoginCommand("work"))
	assert.Equal(t, "claude auth login", claude.LoginCommand("default"))

	codex := accounts.Store{Root: root, Agent: accounts.Codex}
	_, _, err = codex.Add("b")
	require.NoError(t, err)
	env, _, err = codex.Env("b")
	require.NoError(t, err)
	assert.Equal(t, []string{"CODEX_HOME=" + codex.Dir("b"), "CODEX_SQLITE_HOME=" + filepath.Join(home, ".codex")}, env)
	assert.Equal(t, `'/a b/it'\''s'`, accounts.ShellQuote("/a b/it's"))
}

func TestDefaultFollowsTheVariable(t *testing.T) {
	home, root := scratch(t)
	custom := filepath.Join(home, "claude-config")
	t.Setenv("CLAUDE_CONFIG_DIR", custom)
	write(t, filepath.Join(custom, ".claude.json"), `{"oauthAccount":{}}`)
	store := accounts.Store{Root: root, Agent: accounts.Claude}
	list, err := store.List()
	require.NoError(t, err)
	assert.Equal(t, []accounts.Account{{Name: "default", Dir: custom, SignedIn: true}}, list, "keychain sign-in: .claude.json names the account")
	dir, _, err := store.Add("w")
	require.NoError(t, err)
	to, err := os.Readlink(filepath.Join(dir, "projects"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(custom, "projects"), to)
}

func TestRemoveKeepsTheSharedData(t *testing.T) {
	home, root := scratch(t)
	store := accounts.Store{Root: root, Agent: accounts.Claude}
	dir, _, err := store.Add("work")
	require.NoError(t, err)
	session := filepath.Join(home, ".claude", "projects", "-w", "s.jsonl")
	write(t, session, "{}")
	write(t, filepath.Join(dir, ".credentials.json"), "{}")

	require.NoError(t, store.Remove("work"))
	assert.NoDirExists(t, dir)
	assert.FileExists(t, session)
	require.ErrorIs(t, store.Remove("work"), accounts.ErrNotFound)
	require.Error(t, store.Remove("default"))
	require.Error(t, store.Remove("../x"))
}

func TestCheckName(t *testing.T) {
	for _, bad := range []string{"", "default", ".", "..", "a/b", "-x", "a b"} {
		assert.Error(t, accounts.CheckName(bad), bad)
	}
	for _, good := range []string{"work", "Work-2", "a.b_c"} {
		assert.NoError(t, accounts.CheckName(good), good)
	}
}

func TestNext(t *testing.T) {
	list := []accounts.Account{
		{Name: "default", SignedIn: true},
		{Name: "a", SignedIn: true},
		{Name: "b", SignedIn: false},
		{Name: "c", SignedIn: true},
	}
	none := func(accounts.Account) bool { return false }
	next, ok := accounts.Next(list, "default", none)
	require.True(t, ok)
	assert.Equal(t, "a", next)

	next, ok = accounts.Next(list, "a", none)
	require.True(t, ok)
	assert.Equal(t, "c", next, "b isn't signed in")

	next, ok = accounts.Next(list, "c", none)
	require.True(t, ok)
	assert.Equal(t, "default", next, "after the last comes the first")

	limited := func(a accounts.Account) bool { return a.Name == "default" || a.Name == "a" }
	next, ok = accounts.Next(list, "c", limited)
	assert.False(t, ok, "%q", next)

	next, ok = accounts.Next(list, "gone", none)
	require.True(t, ok)
	assert.Equal(t, "default", next)
}

func TestCreateMakesOnlyANewAccount(t *testing.T) {
	home, root := scratch(t)
	claude := filepath.Join(home, ".claude")
	write(t, filepath.Join(claude, "settings.json"), `{}`)
	write(t, filepath.Join(claude, "commands", "c.md"), "c")
	store := accounts.Store{Root: root, Agent: accounts.Claude}

	created, err := store.Create("work")
	require.NoError(t, err)
	dir := filepath.Join(root, "claude", "work")
	assert.Equal(t, accounts.Account{Name: "work", Dir: dir}, created.Account)
	assert.Equal(t, "CLAUDE_CONFIG_DIR="+dir+" claude auth login", created.LoginCommand)
	shared, kept, failed := accounts.Shared(created.Links)
	assert.Contains(t, shared, "projects")
	assert.Contains(t, shared, "settings.json")
	assert.Contains(t, shared, "commands")
	assert.NotContains(t, shared, "CLAUDE.md", "not in the default directory")
	assert.Empty(t, kept)
	assert.Empty(t, failed)
	info, err := os.Stat(dir)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())

	list, err := store.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, "work", list[1].Name)
	assert.False(t, list[1].SignedIn)

	// Again, or default: it exists.
	_, err = store.Create("work")
	require.ErrorIs(t, err, accounts.ErrExists)
	_, err = store.Create(accounts.Default)
	require.ErrorIs(t, err, accounts.ErrExists)
	// Add still completes an existing one.
	_, _, err = store.Add("work")
	require.NoError(t, err)
}

func TestCreateRefusesNamesOutsideTheAgentsDirectory(t *testing.T) {
	home, root := scratch(t)
	store := accounts.Store{Root: root, Agent: accounts.Codex}
	for _, name := range []string{
		"", ".", "..", "../x", "../../.ssh", "a/b", "/etc", `a\b`, ".hidden", "-flag", "a b", "a\x00b",
		"ünicode", "name\n", "../codex/work", "~", strings.Repeat("a", 65),
	} {
		_, err := store.Create(name)
		require.ErrorIs(t, err, accounts.ErrInvalidName, "%q", name)
	}
	// Nothing was made, anywhere.
	_, err := os.Stat(root)
	assert.ErrorIs(t, err, os.ErrNotExist)
	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestCreateRefusesALinkInPlaceOfTheAccount(t *testing.T) {
	home, root := scratch(t)
	elsewhere := filepath.Join(home, "elsewhere")
	require.NoError(t, os.MkdirAll(elsewhere, 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "claude"), 0o700))
	require.NoError(t, os.Symlink(elsewhere, filepath.Join(root, "claude", "work")))
	store := accounts.Store{Root: root, Agent: accounts.Claude}
	_, err := store.Create("work")
	require.ErrorIs(t, err, accounts.ErrExists)
	entries, err := os.ReadDir(elsewhere)
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing written through the link")
}

func TestSharedSortsTheLinks(t *testing.T) {
	failure := assert.AnError
	shared, kept, failed := accounts.Shared([]accounts.Link{
		{Name: "a", Outcome: accounts.Linked},
		{Name: "b", Outcome: accounts.Unchanged},
		{Name: "c", Outcome: accounts.Kept},
		{Name: "d", Outcome: accounts.Absent},
		{Name: "e", Err: failure},
	})
	assert.Equal(t, []string{"a", "b"}, shared)
	assert.Equal(t, []string{"c"}, kept)
	assert.Equal(t, []accounts.Link{{Name: "e", Err: failure}}, failed)
}
