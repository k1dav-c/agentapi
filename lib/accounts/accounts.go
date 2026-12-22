package accounts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/coder/agentapi/lib/agenthome"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/atomicfile"
)

// Default is the name of the agent's own directory as an account.
const Default = "default"

// Agent is an agent with accounts.
type Agent string

const (
	Claude Agent = "claude"
	Codex  Agent = "codex"
)

// Agents are the agents with accounts.
var Agents = []Agent{Claude, Codex}

// ParseAgent returns the agent named name, or an error for one without
// accounts.
func ParseAgent(name string) (Agent, error) {
	if a := Agent(name); slices.Contains(Agents, a) {
		return a, nil
	}
	return "", fmt.Errorf("%q has no accounts: accounts are for claude and codex", name)
}

var (
	// ErrNotFound is returned for an account that has no directory.
	ErrNotFound = errors.New("no such account")
	// ErrExists is returned by Create for an account that is there
	// already: default, or one with a directory.
	ErrExists = errors.New("the account exists")
	// ErrInvalidName is returned for a name no added account can have.
	ErrInvalidName = errors.New("invalid account name")
)

// namePattern is what an account's name may be: it names a directory.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// CheckName returns an error for a name an added account can't have.
func CheckName(name string) error {
	switch {
	case name == Default:
		return fmt.Errorf("%w: %q is the agent's own directory, which is always an account", ErrInvalidName, Default)
	case !namePattern.MatchString(name):
		return fmt.Errorf("%w %q: use letters, digits, '.', '_' and '-', starting with a letter or digit, at most 64", ErrInvalidName, name)
	}
	return nil
}

// Root is where the accounts of the config file at configPath are: the
// accounts directory beside it (~/.agentapi/accounts).
func Root(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "accounts")
}

// entry is a part of the agent's directory the accounts share.
type entry struct {
	name string
	dir  bool
	// history: the agent writes it as it works. The default directory
	// gets it if it doesn't have it yet, so the link has a target and the
	// account's writes land there from the first.
	history bool
}

// shared are what each agent's accounts share with its default directory.
// Credentials (Claude Code's .credentials.json and .claude.json, Codex's
// auth.json) and runtime state (caches, logs, locks, the running
// sessions' registry) stay the account's.
var shared = map[Agent][]entry{
	Claude: {
		// Sessions and their history: projects holds the session logs.
		{name: "projects", dir: true, history: true},
		{name: "file-history", dir: true, history: true},
		{name: "todos", dir: true, history: true},
		{name: "plans", dir: true, history: true},
		{name: "tasks", dir: true, history: true},
		{name: "shell-snapshots", dir: true, history: true},
		{name: "session-env", dir: true, history: true},
		{name: "paste-cache", dir: true, history: true},
		{name: "history.jsonl", history: true},
		// What the user set up.
		{name: "settings.json"},
		{name: "CLAUDE.md"},
		{name: "keybindings.json"},
		{name: "skills", dir: true},
		{name: "agents", dir: true},
		{name: "commands", dir: true},
		{name: "output-styles", dir: true},
		{name: "hooks", dir: true},
		{name: "plugins", dir: true},
	},
	Codex: {
		// Threads: sessions holds the rollouts, session_index.jsonl
		// their names.
		{name: "sessions", dir: true, history: true},
		{name: "archived_sessions", dir: true, history: true},
		{name: "history.jsonl", history: true},
		{name: "session_index.jsonl", history: true},
		// What the user set up.
		{name: "config.toml"},
		{name: "AGENTS.md"},
		{name: "AGENTS.override.md"},
		{name: "hooks.json"},
		{name: "skills", dir: true},
		{name: "prompts", dir: true},
		{name: "rules", dir: true},
		{name: "memories", dir: true},
		{name: "plugins", dir: true},
	},
}

// Store is one agent's accounts under Root.
type Store struct {
	// Root holds the accounts of every agent (see Root).
	Root  string
	Agent Agent
}

// Account is an account of the agent.
type Account struct {
	Name string `json:"name"`
	// Dir is its CLAUDE_CONFIG_DIR or CODEX_HOME.
	Dir string `json:"dir"`
	// SignedIn: its credentials are there (a file, or for Claude Code on
	// macOS the account noted in .claude.json, its credentials being in
	// the keychain). Whether they still work, only the agent knows.
	SignedIn bool `json:"signed_in"`
	// Identity is who it is signed in as, nil when it isn't or its files
	// don't say (an API key).
	Identity *agentstate.AccountIdentity `json:"identity,omitempty"`
}

// autoName is what Create names an account it is given no name for.
var autoName = regexp.MustCompile(`^account-[0-9]+$`)

// Title is what to call the account name of list: its name, or for one
// Create named itself, who it is signed in as; with the name after it when
// another account has the same label.
func Title(list []Account, name string) string {
	i := slices.IndexFunc(list, func(a Account) bool { return a.Name == name })
	if i < 0 || !autoName.MatchString(name) || list[i].Identity == nil || list[i].Identity.Label == "" {
		return name
	}
	label := list[i].Identity.Label
	for j, a := range list {
		if j != i && a.Identity != nil && a.Identity.Label == label {
			return label + " (" + name + ")"
		}
	}
	return label
}

// ID is the ID of the account's Identity, "" without one. Accounts with
// the same one are the same login and share its usage limits.
func (a Account) ID() string {
	if a.Identity == nil {
		return ""
	}
	return a.Identity.ID
}

// DefaultDir is the agent's own directory: $CLAUDE_CONFIG_DIR or
// ~/.claude, $CODEX_HOME or ~/.codex.
func (s Store) DefaultDir() (string, error) {
	switch s.Agent {
	case Claude:
		return agenthome.ClaudeConfigDir()
	case Codex:
		return agenthome.CodexHome()
	}
	return "", fmt.Errorf("%q has no accounts", s.Agent)
}

// HomeVariable is the variable that points the agent at an account's
// directory.
func (s Store) HomeVariable() string {
	if s.Agent == Codex {
		return "CODEX_HOME"
	}
	return "CLAUDE_CONFIG_DIR"
}

// Dir is the directory of the account name (not default).
func (s Store) Dir(name string) string {
	return filepath.Join(s.Root, string(s.Agent), name)
}

// List returns the accounts: default first, then the others by name. A
// directory with a name no account can have is left out.
func (s Store) List() ([]Account, error) {
	home, err := s.DefaultDir()
	if err != nil {
		return nil, err
	}
	accounts := []Account{s.account(Default, home)}
	entries, err := os.ReadDir(filepath.Join(s.Root, string(s.Agent)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// ReadDir sorts by name.
	for _, e := range entries {
		if !e.IsDir() || CheckName(e.Name()) != nil {
			continue
		}
		accounts = append(accounts, s.account(e.Name(), s.Dir(e.Name())))
	}
	return accounts, nil
}

// account is the account name in dir as its files have it.
func (s Store) account(name, dir string) Account {
	a := Account{Name: name, Dir: dir, SignedIn: s.signedIn(dir, name == Default)}
	if a.SignedIn {
		if a.Identity = s.identity(dir, name == Default); a.Identity != nil {
			a.Identity.Name = name
		}
	}
	return a
}

// signedIn reports whether the credentials of the account in dir are
// there. It looks for the files only.
func (s Store) signedIn(dir string, isDefault bool) bool {
	switch s.Agent {
	case Claude:
		if exists(filepath.Join(dir, ".credentials.json")) {
			return true
		}
		// On macOS the credentials are in the keychain, and .claude.json
		// names the account.
		return hasKey(s.claudeJSON(dir, isDefault), "oauthAccount")
	case Codex:
		return exists(filepath.Join(dir, "auth.json"))
	}
	return false
}

// claudeJSON is Claude Code's global state file for the config directory
// dir: in it when it was given (CLAUDE_CONFIG_DIR), else ~/.claude.json.
func (s Store) claudeJSON(dir string, isDefault bool) string {
	if isDefault && os.Getenv("CLAUDE_CONFIG_DIR") == "" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".claude.json")
		}
	}
	return filepath.Join(dir, ".claude.json")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// hasKey reports whether the JSON object in path has key.
func hasKey(path, key string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil {
		return false
	}
	raw, ok := object[key]
	return ok && string(raw) != "null"
}

// Outcome is what Link did with a shared entry.
type Outcome string

const (
	// Linked: the account links to the default directory's entry now.
	Linked Outcome = "linked"
	// Unchanged: it did already.
	Unchanged Outcome = "unchanged"
	// Kept: the account has its own, which stays.
	Kept Outcome = "kept"
	// Absent: the default directory doesn't have it.
	Absent Outcome = "absent"
)

// Link is what Link did with one shared entry.
type Link struct {
	Name    string
	Outcome Outcome
	// Err is why it could do nothing.
	Err error
}

// Add creates the account name's directory, or completes an existing
// one, linking what the accounts share (Link). It returns the account's
// directory.
func (s Store) Add(name string) (string, []Link, error) {
	if err := CheckName(name); err != nil {
		return "", nil, err
	}
	dir := s.Dir(name)
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return "", nil, fmt.Errorf("%s is not a directory", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	links, err := s.complete(name, dir)
	if err != nil {
		return "", nil, err
	}
	return dir, links, nil
}

// Created is an account Create made.
type Created struct {
	// Account is not signed in: its credentials are its own.
	Account Account
	// Links are what Link did with each shared entry.
	Links []Link
	// LoginCommand signs it in (LoginCommand), which the user runs.
	LoginCommand string
}

// Create creates the account name as Add does, but only a new one: it
// returns ErrExists for default or an account with a directory, and
// ErrInvalidName for a name an account can't have. The name is the
// directory's last element and nothing else (CheckName), so the account
// is always in the agent's directory under Root. It never signs the
// account in.
//
// Without a name it is account-<n>, the first free one from 2: Title calls
// it by its login. One made this way before and never signed in is returned
// instead of another.
func (s Store) Create(name string) (Created, error) {
	if name == "" {
		return s.createUnnamed()
	}
	if name == Default {
		return Created{}, fmt.Errorf("%w: %q is the agent's own directory", ErrExists, Default)
	}
	if err := CheckName(name); err != nil {
		return Created{}, err
	}
	dir := s.Dir(name)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return Created{}, err
	}
	// Mkdir, not MkdirAll: it fails for anything already there, a link
	// included, so two creates of one name can't both succeed.
	if err := os.Mkdir(dir, 0o700); errors.Is(err, fs.ErrExist) {
		return Created{}, fmt.Errorf("%w: %s %s", ErrExists, s.Agent, name)
	} else if err != nil {
		return Created{}, err
	}
	links, err := s.complete(name, dir)
	if err != nil {
		// Only what this call made: links and the seeded .claude.json.
		_ = os.RemoveAll(dir)
		return Created{}, err
	}
	return Created{
		Account:      Account{Name: name, Dir: dir, SignedIn: s.signedIn(dir, false)},
		Links:        links,
		LoginCommand: s.LoginCommand(name),
	}, nil
}

// createUnnamed is Create without a name.
func (s Store) createUnnamed() (Created, error) {
	list, err := s.List()
	if err != nil {
		return Created{}, err
	}
	for _, a := range list {
		if autoName.MatchString(a.Name) && !a.SignedIn {
			links, err := s.complete(a.Name, a.Dir)
			return Created{Account: a, Links: links, LoginCommand: s.LoginCommand(a.Name)}, err
		}
	}
	for n := 2; ; n++ {
		created, err := s.Create(fmt.Sprintf("account-%d", n))
		if !errors.Is(err, ErrExists) {
			return created, err
		}
	}
}

// complete links what the accounts share into the account name's
// directory dir (Link) and gives a Claude Code account its .claude.json.
func (s Store) complete(name, dir string) ([]Link, error) {
	links, err := s.Link(name)
	if err != nil {
		return nil, err
	}
	if s.Agent == Claude {
		if err := s.seedClaudeJSON(dir); err != nil {
			links = append(links, Link{Name: ".claude.json", Err: err})
		}
	}
	return links, nil
}

// Shared sorts what Link did: the entries the account shares with the
// default directory, those it keeps of its own, and those that failed.
// Those the default directory doesn't have are in none.
func Shared(links []Link) (shared, kept []string, failed []Link) {
	for _, l := range links {
		switch {
		case l.Err != nil:
			failed = append(failed, l)
		case l.Outcome == Linked || l.Outcome == Unchanged:
			shared = append(shared, l.Name)
		case l.Outcome == Kept:
			kept = append(kept, l.Name)
		case l.Outcome == Absent:
		}
	}
	return shared, kept, failed
}

// Link links what the accounts share into the account name's directory,
// where it has nothing of its own: an entry missing there, or an empty
// directory. What the default directory doesn't have yet is linked once
// it does (the server links before each start of the agent), except the
// history, which it gets now. It returns ErrNotFound when the account has
// no directory.
func (s Store) Link(name string) ([]Link, error) {
	dir, err := s.accountDir(name)
	if err != nil {
		return nil, err
	}
	home, err := s.DefaultDir()
	if err != nil {
		return nil, err
	}
	if same, err := sameDir(home, dir); err != nil || same {
		return nil, fmt.Errorf("the account's directory %s is the agent's own directory", dir)
	}
	var links []Link
	for _, e := range shared[s.Agent] {
		outcome, err := link(filepath.Join(home, e.name), filepath.Join(dir, e.name), e)
		links = append(links, Link{Name: e.name, Outcome: outcome, Err: err})
	}
	return links, nil
}

// accountDir is the directory of the account name, which must be there.
func (s Store) accountDir(name string) (string, error) {
	if err := CheckName(name); err != nil {
		return "", err
	}
	dir := s.Dir(name)
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("%w: %s %s (add it with agentapi account add %s %s)", ErrNotFound, s.Agent, name, s.Agent, name)
	case err != nil:
		return "", err
	case !info.IsDir():
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return dir, nil
}

// sameDir reports whether a and b are the same directory.
func sameDir(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(ai, bi), nil
}

// link makes target a link to source, the default directory's e.
func link(source, target string, e entry) (Outcome, error) {
	info, err := os.Lstat(target)
	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		if to, _ := os.Readlink(target); to == source {
			return Unchanged, nil
		}
		// The user's own link.
		return Kept, nil
	case err == nil && info.IsDir() && e.dir:
		if empty, _ := emptyDir(target); !empty {
			return Kept, nil
		}
		// The agent made it before the default directory had it.
		if err := os.Remove(target); err != nil {
			return "", err
		}
	case err == nil:
		return Kept, nil
	case !errors.Is(err, fs.ErrNotExist):
		return "", err
	}
	if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
		if !e.history {
			return Absent, nil
		}
		if err := create(source, e.dir); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if err := os.Symlink(source, target); err != nil {
		return "", err
	}
	return Linked, nil
}

// create makes the history entry path in the default directory, which
// it creates too: what the agent would make there.
func create(path string, dir bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if dir {
		return os.Mkdir(path, 0o700)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

func emptyDir(path string) (bool, error) {
	entries, err := os.ReadDir(path)
	return len(entries) == 0, err
}

// claudeShared are the keys of Claude Code's .claude.json an account
// starts with: the user's MCP servers and choices, not who is signed in.
var claudeShared = []string{"mcpServers", "theme", "autoUpdates", "installMethod", "bypassPermissionsModeAccepted"}

// claudeProjectShared are the keys of each project in .claude.json an
// account starts with: the project's MCP servers, allowed tools and trust.
var claudeProjectShared = []string{"mcpServers", "allowedTools", "enabledMcpjsonServers", "disabledMcpjsonServers", "hasTrustDialogAccepted", "hasClaudeMdExternalIncludesApproved"}

// seedClaudeJSON gives a new account's .claude.json the user's MCP
// servers and choices from the default one, once: Claude Code keeps the
// account in the same file, so it can't be shared. Later changes to the
// default's don't reach the account.
func (s Store) seedClaudeJSON(dir string) error {
	target := filepath.Join(dir, ".claude.json")
	if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	home, err := s.DefaultDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(s.claudeJSON(home, true))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var source map[string]json.RawMessage
	if err := json.Unmarshal(data, &source); err != nil {
		return fmt.Errorf("read the default .claude.json: %w", err)
	}
	seed := map[string]any{}
	for _, key := range claudeShared {
		if v, ok := source[key]; ok {
			seed[key] = v
		}
	}
	var projects map[string]map[string]json.RawMessage
	if raw, ok := source["projects"]; ok && json.Unmarshal(raw, &projects) == nil {
		kept := map[string]map[string]json.RawMessage{}
		for path, project := range projects {
			p := map[string]json.RawMessage{}
			for _, key := range claudeProjectShared {
				if v, ok := project[key]; ok {
					p[key] = v
				}
			}
			if len(p) > 0 {
				kept[path] = p
			}
		}
		if len(kept) > 0 {
			seed["projects"] = kept
		}
	}
	if len(seed) == 0 {
		return nil
	}
	out, err := json.MarshalIndent(seed, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(target, ".claude.json.*", append(out, '\n'))
}

// Remove removes the account name's directory: its credentials and its
// own state, and the links in it, never what they link to.
func (s Store) Remove(name string) error {
	dir, err := s.accountDir(name)
	if err != nil {
		return err
	}
	// RemoveAll removes a link, not what it points to.
	return os.RemoveAll(dir)
}

// Env returns the variables that start the agent on the account name, its
// directory linked first (Link), with what Link did: nil for default, the
// agent's own environment. Codex's accounts share the default's databases
// (CODEX_SQLITE_HOME), which index the threads, so that one resumes
// another's.
func (s Store) Env(name string) ([]string, []Link, error) {
	if name == Default || name == "" {
		return nil, nil, nil
	}
	links, err := s.Link(name)
	if err != nil {
		return nil, nil, err
	}
	env := []string{s.HomeVariable() + "=" + s.Dir(name)}
	if s.Agent == Codex {
		sqlite := os.Getenv("CODEX_SQLITE_HOME")
		if sqlite == "" {
			if sqlite, err = s.DefaultDir(); err != nil {
				return nil, nil, err
			}
		}
		env = append(env, "CODEX_SQLITE_HOME="+sqlite)
	}
	return env, links, nil
}

// LoginCommand is the command that signs the account name in, which the
// user runs: AgentAPI never runs it.
func (s Store) LoginCommand(name string) string {
	command := "claude auth login"
	if s.Agent == Codex {
		command = "codex login --device-auth"
	}
	if name == Default || name == "" {
		return command
	}
	return s.HomeVariable() + "=" + ShellQuote(s.Dir(name)) + " " + command
}

// ShellQuote quotes s for a POSIX shell, unless it needs none.
func ShellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-+=:,@%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Next is the account after current, in order, that is signed in and
// not limited: the next one the agent can switch to when current reached
// a usage limit. accounts are in List's order; after the last comes the
// first. It returns false when there is none.
func Next(accounts []Account, current string, limited func(Account) bool) (string, bool) {
	start := slices.IndexFunc(accounts, func(a Account) bool { return a.Name == current })
	for i := 1; i <= len(accounts); i++ {
		a := accounts[(start+i+len(accounts))%len(accounts)]
		if a.Name == current || !a.SignedIn || (limited != nil && limited(a)) {
			continue
		}
		return a.Name, true
	}
	return "", false
}
