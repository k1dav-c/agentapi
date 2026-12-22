package agentstate

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// AgentUsage is how much of its limits the agent used, as far as it
// reports: how full the model's context window is, and the account's rate
// limits.
type AgentUsage struct {
	Context    *ContextUsage `json:"context,omitempty" doc:"How full the model's context window is, after the last turn."`
	RateLimits []RateLimit   `json:"rate_limits,omitempty" nullable:"false" doc:"The account's usage limits (Claude Code's 5-hour and weekly limits, Codex's primary and secondary windows)."`
	// PromptCache is set by agents that say how long the model provider
	// keeps their prompt cache (Claude Code).
	PromptCache *PromptCache `json:"prompt_cache,omitempty" doc:"How long the model provider keeps the conversation's prompt cache, after the last turn. Claude Code only."`
	// Account is set by agents that say which subscription account they
	// run on (Claude Code, Codex): whose rate limits these are.
	Account *AccountIdentity `json:"account,omitempty" doc:"The subscription account the agent runs on, whose usage limits rate_limits are: Claude Code and Codex signed in with a subscription. Missing with an API key or a model provider, for other agents, and from earlier releases."`
}

// AccountIdentity is the subscription account an agent runs on, as its CLI
// reports it.
type AccountIdentity struct {
	// ID is AccountID of the CLI's own IDs for the account, so the same
	// account on two machines has the same ID.
	ID    string `json:"id" doc:"Identifies the account, the same on every machine: a SHA-256 (in hex, 32 digits) of the agent and the IDs its CLI has for the account (Claude Code's account and organization, Codex's ChatGPT account and user), else of the email address."`
	Agent string `json:"agent" doc:"The agent whose account it is: claude, codex."`
	// Name is the account of lib/accounts the agent runs on; the
	// conversation sets it.
	Name         string `json:"name,omitempty" doc:"The Tendyard account the agent runs on, as GET /settings has it: default, or the name of one agentapi account add made. Missing for an agent without accounts."`
	Label        string `json:"label" doc:"What to call the account: its email address, else its organization."`
	Email        string `json:"email,omitempty" doc:"The account's email address, as the CLI reports it."`
	Organization string `json:"organization,omitempty" doc:"The account's organization or workspace, when the CLI names one."`
	Plan         string `json:"plan,omitempty" doc:"The account's plan as the CLI names it, such as max or pro (Claude Code), plus or team (Codex)."`
}

// AccountID identifies the account of agent that its CLI knows by ids: a
// SHA-256 of them, so the IDs themselves don't leave the machine.
func AccountID(agent string, ids ...string) string {
	sum := sha256.Sum256([]byte(agent + "\x00" + strings.Join(ids, "\x00")))
	return hex.EncodeToString(sum[:16])
}

// NewAccountIdentity is the identity of the account of agent with the
// email, organization and plan its CLI reports, and id from AccountID.
func NewAccountIdentity(agent, id, email, organization, plan string) *AccountIdentity {
	label := email
	if label == "" {
		label = organization
	}
	return &AccountIdentity{ID: id, Agent: agent, Label: label, Email: email, Organization: organization, Plan: plan}
}

// PromptCache is the model provider's cache of the conversation's prompt.
// Once it expired, the next message has the provider read the whole
// context again, at the full price and against the usage limits.
type PromptCache struct {
	TTLSeconds int       `json:"ttl_seconds" doc:"How long the cache is kept after its last use: 300 (5 minutes) or 3600 (an hour)."`
	ExpiresAt  time.Time `json:"expires_at" doc:"When the cache expires unless the agent uses it again."`
}

// ContextUsage is how full the model's context window is.
type ContextUsage struct {
	Used int `json:"used" doc:"Tokens in the context window."`
	Size int `json:"size" doc:"Tokens the context window holds."`
}

// RateLimit is one of the account's usage limits.
type RateLimit struct {
	ID    string `json:"id" doc:"Which limit, as the agent names it: five_hour, seven_day, seven_day_<model>, ... (Claude Code); primary, secondary (Codex); <model group>_five_hour, <model group>_seven_day (Antigravity CLI)."`
	Label string `json:"label" doc:"Name to show, e.g. 5-hour limit."`
	// UsedPercent is nil when the agent doesn't say how much is used.
	UsedPercent *float64   `json:"used_percent,omitempty" doc:"How much of the limit is used, from 0 to 100."`
	ResetsAt    *time.Time `json:"resets_at,omitempty" doc:"When the limit resets."`
	// WindowSeconds is 0 when the agent doesn't say how long the window is.
	WindowSeconds int `json:"window_seconds,omitempty" doc:"How long the limit's window is: 18000 (5 hours), 604800 (a week), ... It started this long before resets_at. Missing when the agent doesn't say, and from earlier releases."`
	// Status is Claude Code's: RateLimitAllowed, RateLimitAllowedWarning
	// or RateLimitRejected.
	Status string `json:"status,omitempty" doc:"allowed, allowed_warning (close to the limit) or rejected (reached). Claude Code and Antigravity CLI only."`
}

// RateLimit.Status values.
const (
	RateLimitAllowed = "allowed"
	// RateLimitAllowedWarning: close to the limit.
	RateLimitAllowedWarning = "allowed_warning"
	// RateLimitRejected: the limit is reached.
	RateLimitRejected = "rejected"
)
