// Package hostapi is the contract between the issue dispatch's launcher
// (lib/host, agentapi host serve) and the hub that calls it (lib/dispatch):
// a job's key, the launcher's API bodies, its jobs as it tells of them,
// and its signed host.* events and token requests. It holds types and
// small pure functions only, so the hub depends on it rather than on the
// launcher. The hub's schema names its types Launcher* (lib/hub's
// schemaNamer).
package hostapi

import "time"

// StartRequest is POST /jobs.
type StartRequest struct {
	Repo  string `json:"repo"`
	Issue int    `json:"issue"`
	// Agent is claude, codex, pi, agy or native-demo; empty is the machine's
	// default.
	Agent string `json:"agent,omitempty"`
	// DefaultBranch is the branch a new job's branch starts from, by
	// default the remote's HEAD.
	DefaultBranch string `json:"default_branch,omitempty"`
	// Prompt is the agent's first message.
	Prompt  string   `json:"prompt,omitempty"`
	GitUser *GitUser `json:"git_user,omitempty"`
	// Credentials is CredentialsHub for the job's git and gh to get the
	// hub's token.
	Credentials string `json:"credentials,omitempty"`
}

// StartTimeout bounds a launcher's start: its git (ten minutes), then its
// AgentAPI (one minute). A hub waits that long for POST /jobs.
const StartTimeout = 11 * time.Minute

// MessageRequest is POST /jobs/{key}/message.
type MessageRequest struct {
	Content string `json:"content"`
	// DispatchMode is queue (the default), steer or interrupt.
	DispatchMode string `json:"dispatch_mode,omitempty"`
}

// HostInfo is GET /host.
type HostInfo struct {
	Hostname        string   `json:"hostname"`
	URL             string   `json:"url"`
	AgentAPIVersion string   `json:"agentapi_version"`
	Repos           []string `json:"repos"`
	Agents          []string `json:"agents"`
	DefaultAgent    string   `json:"default_agent"`
	MaxJobs         int      `json:"max_jobs"`
	Clone           bool     `json:"clone"`
	// CredentialsAvailable is whether the token file has a token;
	// HubCredentials whether the launcher can get the hub's.
	CredentialsAvailable bool      `json:"credentials_available"`
	HubCredentials       bool      `json:"hub_credentials"`
	Jobs                 []JobInfo `json:"jobs"`
}

// StartResponse is POST /jobs's answer.
type StartResponse struct {
	Job     JobInfo `json:"job"`
	Created bool    `json:"created"`
}

// JobsResponse is GET /jobs.
type JobsResponse struct {
	Jobs []JobInfo `json:"jobs"`
}

// Token is a GitHub token a job's git and gh use.
type Token struct {
	Value     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
}
