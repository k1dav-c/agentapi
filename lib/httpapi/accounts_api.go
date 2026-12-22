package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/native"
)

// Accounts are the subscription accounts the agent runs on (Claude Code,
// Codex: lib/accounts): those the conversation lists and switches between
// (native.Accounts), and the creation of another (POST /accounts).
type Accounts interface {
	native.Accounts
	// Create makes the account name, as `agentapi account add` does, only
	// a new one; "" has it pick the name (accounts.Store.Create).
	Create(name string) (accounts.Created, error)
}

// CreateAccountRequest names the account to create.
type CreateAccountRequest struct {
	Body struct {
		// Checked by the handler, not the schema: a name that can't be one
		// is a 400 with the rule, as for `agentapi account add`.
		Name string `json:"name,omitempty" doc:"The account's name, its directory under ~/.agentapi/accounts/<agent>/: letters, digits, '.', '_' and '-', starting with a letter or digit, at most 64 characters. Not default, the agent's own directory. Without one AgentAPI picks account-<n>, and calls the account by its login once it is signed in; one it made this way that was never signed in is returned instead of another."`
	}
}

// AccountLinkFailure is a shared entry that couldn't be linked into the
// new account.
type AccountLinkFailure struct {
	Name  string `json:"name" doc:"The entry of the agent's own directory, e.g. settings.json."`
	Error string `json:"error" doc:"Why it couldn't be linked."`
}

// CreateAccountResponse is the account POST /accounts made.
type CreateAccountResponse struct {
	Body struct {
		Account native.AccountOption `json:"account" doc:"The new account, as GET /settings lists it: not signed in."`
		Dir     string               `json:"dir" doc:"The account's directory, its CLAUDE_CONFIG_DIR or CODEX_HOME."`
		Shared  []string             `json:"shared" nullable:"false" doc:"What the account shares with the agent's own directory (links to it): the session logs and history, and the settings, instructions, skills and commands the agent's own directory has."`
		Kept    []string             `json:"kept" nullable:"false" doc:"What the account has of its own in place of a shared entry; empty for a new account."`
		Failed  []AccountLinkFailure `json:"failed,omitempty" nullable:"false" doc:"Shared entries that couldn't be linked; missing when all were."`
		// The user runs it: AgentAPI never does.
		LoginCommand string `json:"login_command" doc:"The command that signs the account in, with its CLAUDE_CONFIG_DIR or CODEX_HOME, to run in a terminal on this machine. AgentAPI never runs it."`
	}
}

// accountAPI creates the agent's accounts; list is nil for an agent
// without accounts.
type accountAPI struct {
	list Accounts
}

func (s *Server) registerAccountRoutes(accounts Accounts) {
	a := &accountAPI{list: accounts}
	huma.Post(s.api, "/accounts", a.create, func(o *huma.Operation) {
		o.Summary = "Create an account"
		o.Description = "Creates a subscription account for the agent (Claude Code, Codex), as `agentapi account add " +
			"<agent> <name>` does: the directory ~/.agentapi/accounts/<agent>/<name> with links to what the accounts " +
			"share with the agent's own directory (the session logs, history, settings and skills; a new Claude Code " +
			"account also gets the MCP servers and project trust of its .claude.json). It doesn't sign the account " +
			"in or switch the agent to it: it returns the command that signs it in, which the user runs, and " +
			"`PUT /settings {\"account\"}` switches to it, after which the agent waits for its login. GET /settings " +
			"lists it from then on. 400 for a name an account can't have or an agent without accounts (Pi, agy); " +
			"409 for an account that exists, default included."
		o.DefaultStatus = http.StatusCreated
		o.Errors = []int{400, 409}
	})
}

func (a *accountAPI) create(_ context.Context, input *CreateAccountRequest) (*CreateAccountResponse, error) {
	if a.list == nil {
		return nil, huma.Error400BadRequest("the agent has no accounts: accounts are for Claude Code and Codex")
	}
	created, err := a.list.Create(input.Body.Name)
	switch {
	case errors.Is(err, accounts.ErrInvalidName):
		return nil, huma.Error400BadRequest(err.Error())
	case errors.Is(err, accounts.ErrExists):
		return nil, huma.Error409Conflict(fmt.Sprintf("the account %q exists", input.Body.Name))
	case err != nil:
		return nil, fmt.Errorf("failed to create the account: %w", err)
	}
	resp := &CreateAccountResponse{}
	resp.Body.Account = native.AccountOption{Name: created.Account.Name, Title: created.Account.Name, SignedIn: created.Account.SignedIn}
	resp.Body.Dir = created.Account.Dir
	shared, kept, failed := accounts.Shared(created.Links)
	resp.Body.Shared = nonNil(shared)
	resp.Body.Kept = nonNil(kept)
	for _, l := range failed {
		resp.Body.Failed = append(resp.Body.Failed, AccountLinkFailure{Name: l.Name, Error: l.Err.Error()})
	}
	resp.Body.LoginCommand = created.LoginCommand
	return resp, nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
