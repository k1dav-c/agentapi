// Package instanceapi is the contract between an AgentAPI and the clients
// that watch many: who an AgentAPI is (WebhookInstance, in its webhook
// events, its summary and its registry entry), its summary (GET /summary,
// summary_update), the envelope and signature of its webhook events, and
// what a hub shows of each one (StateOf). It holds types and small pure
// functions only, so a client depends on it rather than on the server:
// it imports lib/agentstate and lib/util, never lib/native or lib/httpapi.
// The OpenAPI schema names a type by its Go name, whichever package holds
// it.
package instanceapi

import (
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/util"
)

// AgentType is the agent an AgentAPI runs. A new one needs an entry in
// agents, a native adapter (lib/native, agentSpecs in cmd/server) and a
// display name in chat/src/lib/agents.ts. An AgentAPI 2 may report others
// (aider, goose, ...), which ran on the PTY transport.
type AgentType string

const (
	AgentTypeClaude AgentType = "claude"
	AgentTypeCodex  AgentType = "codex"
	AgentTypePi     AgentType = "pi"
	AgentTypeAgy    AgentType = "agy"
	// AgentTypeCustom is native-demo's (lib/native/demo).
	AgentTypeCustom AgentType = "custom"
)

// Agent is an agent AgentAPI runs.
type Agent struct {
	// Name is what --type, the launcher and the dispatch call it, and its
	// command's usual name.
	Name string
	Type AgentType
	// DisplayName is how messages and comments name it.
	DisplayName string
}

// Demo reports whether the agent is native-demo, the simulated agent for
// developing clients, rather than a real one.
func (a Agent) Demo() bool {
	return a.Type == AgentTypeCustom
}

// agents are the agents AgentAPI runs, in the order help lists them.
var agents = []Agent{
	{Name: "claude", Type: AgentTypeClaude, DisplayName: "Claude Code"},
	{Name: "codex", Type: AgentTypeCodex, DisplayName: "Codex"},
	{Name: "pi", Type: AgentTypePi, DisplayName: "Pi"},
	{Name: "agy", Type: AgentTypeAgy, DisplayName: "Antigravity CLI"},
	{Name: "native-demo", Type: AgentTypeCustom, DisplayName: "native-demo"},
}

// Agents returns the agents AgentAPI runs, native-demo last.
func Agents() []Agent {
	return slices.Clone(agents)
}

// AgentNamed returns the agent called name.
func AgentNamed(name string) (Agent, bool) {
	i := slices.IndexFunc(agents, func(a Agent) bool { return a.Name == name })
	if i < 0 {
		return Agent{}, false
	}
	return agents[i], true
}

// Transport is how AgentAPI talks to its agent: natively since AgentAPI 3.
// An AgentAPI 2 may report "pty", which a client shows as it came.
type Transport string

const TransportNative Transport = "native"

var TransportValues = []Transport{
	TransportNative,
}

func (tr Transport) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "Transport", TransportValues)
}

// WebhookInstance identifies an AgentAPI, so that one receiver can tell
// many apart: in every webhook event, in its summary, and (as a registry
// entry) in the registry of its machine.
type WebhookInstance struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	ServerID string `json:"server_id"`
	Hostname string `json:"hostname,omitempty"`
	Port     int    `json:"port,omitempty"`
	PID      int    `json:"pid,omitempty"`
	CWD      string `json:"cwd,omitempty"`
	// AgentType and Transport say which agent it runs, and how.
	AgentType AgentType `json:"agent_type"`
	Transport Transport `json:"transport"`
	Version   string    `json:"agentapi_version,omitempty"`
	// URL is where it can be reached (--public-url); a client that finds
	// it elsewhere keeps where it reaches it here.
	URL          string `json:"url,omitempty"`
	WorkspaceURL string `json:"workspace_url,omitempty"`
}

// ExpandPublicURL fills in a public URL's placeholders; see
// ExpandPlaceholders. It leaves {ip} (ExpandIP).
func ExpandPublicURL(publicURL string, port int) string {
	return ExpandPlaceholders(publicURL, port)
}

// ExpandPlaceholders fills in the placeholders of a setting such as
// --public-url or --state-db: {port} is the port AgentAPI listens on and
// {hostname} the machine's name. One setting then serves every AgentAPI of
// a machine (the config file of agentapi hub join).
func ExpandPlaceholders(s string, port int) string {
	if !strings.Contains(s, "{") {
		return s
	}
	hostname, _ := os.Hostname()
	return strings.NewReplacer("{port}", strconv.Itoa(port), "{hostname}", hostname).Replace(s)
}

// IPPlaceholder in a public URL is the machine's IPv4 address on the route
// to the webhook's receiver. Unlike {port} and {hostname} it changes while
// AgentAPI runs (DHCP), so AgentAPI fills it in anew for each event and
// summary.
const IPPlaceholder = "{ip}"

// HasIP reports whether s holds {ip}.
func HasIP(s string) bool {
	return strings.Contains(s, IPPlaceholder)
}

// ExpandIP fills in {ip} with ip.
func ExpandIP(s, ip string) string {
	return strings.ReplaceAll(s, IPPlaceholder, ip)
}
