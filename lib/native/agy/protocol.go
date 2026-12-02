package agy

import (
	"encoding/json"
	"fmt"
)

// protocolVersion is the Agent Client Protocol version the adapter speaks.
const protocolVersion = 1

// The JSON-RPC 2.0 envelope of every line, either way. A line with a
// method is a request (with an id) or a notification; one without is the
// response to the request with its id.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// rpcError is a JSON-RPC error.
type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("error %d", e.Code)
	}
	return e.Message
}

// JSON-RPC error codes.
const (
	codeMethodNotFound = -32601
	// codeAuthRequired is ACP's "authentication required"; Antigravity CLI
	// also uses it for a missing API key and for most of its failures.
	codeAuthRequired = -32000
)

// rpcReply is the outcome of a request: its result or its error.
type rpcReply struct {
	result json.RawMessage
	err    *rpcError
}

// outRequest is a request the adapter sends.
type outRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

// outNotification is a notification the adapter sends.
type outNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

// outResponse answers a request of the agent.
type outResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type initializeParams struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities clientCapabilities `json:"clientCapabilities"`
	ClientInfo         implementation     `json:"clientInfo"`
}

// clientCapabilities offers neither file system nor terminal access:
// Antigravity CLI reads and writes files and runs commands itself.
type clientCapabilities struct {
	FS       fsCapabilities `json:"fs"`
	Terminal bool           `json:"terminal"`
}

type fsCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

type implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

type initializeResult struct {
	ProtocolVersion   int               `json:"protocolVersion"`
	AgentInfo         *implementation   `json:"agentInfo"`
	AgentCapabilities agentCapabilities `json:"agentCapabilities"`
}

type agentCapabilities struct {
	LoadSession        bool `json:"loadSession"`
	PromptCapabilities struct {
		Image bool `json:"image"`
	} `json:"promptCapabilities"`
	SessionCapabilities struct {
		// Resume is set when the agent has session/resume.
		Resume *struct{} `json:"resume"`
	} `json:"sessionCapabilities"`
}

type newSessionParams struct {
	CWD        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers"`
}

type loadSessionParams struct {
	SessionID  string `json:"sessionId"`
	CWD        string `json:"cwd"`
	MCPServers []any  `json:"mcpServers"`
}

// sessionResult is the result of session/new and session/load; only
// session/new has the session ID.
type sessionResult struct {
	SessionID     string         `json:"sessionId"`
	Modes         *modeState     `json:"modes"`
	Models        *modelsState   `json:"models"`
	ConfigOptions []configOption `json:"configOptions"`
}

// configOption is a session option of ACP's: agy offers the model and the
// thinking level ("thought_level") this way.
type configOption struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Category     string          `json:"category"`
	Type         string          `json:"type"`
	CurrentValue json.RawMessage `json:"currentValue"`
	// Options are a list of configValue, or of groups of them.
	Options json.RawMessage `json:"options"`
}

// configValue is a value a select option takes.
type configValue struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// configGroup is a group of an option's values.
type configGroup struct {
	Group   string        `json:"group"`
	Options []configValue `json:"options"`
}

// current is the option's value, if it is a string.
func (o configOption) current() string {
	var v string
	_ = json.Unmarshal(o.CurrentValue, &v)
	return v
}

// values are the values of a select option, its groups flattened.
func (o configOption) values() []configValue {
	var entries []struct {
		configValue
		configGroup
	}
	if json.Unmarshal(o.Options, &entries) != nil {
		return nil
	}
	var out []configValue
	for _, e := range entries {
		if e.Value != "" {
			out = append(out, e.configValue)
		}
		out = append(out, e.configGroup.Options...)
	}
	return out
}

type setConfigOptionParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

type setConfigOptionResult struct {
	ConfigOptions []configOption `json:"configOptions"`
}

type modeState struct {
	AvailableModes []sessionMode `json:"availableModes"`
	CurrentModeID  string        `json:"currentModeId"`
}

type sessionMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type modelsState struct {
	AvailableModels []modelInfo `json:"availableModels"`
	CurrentModelID  string      `json:"currentModelId"`
}

type modelInfo struct {
	ModelID     string `json:"modelId"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type promptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []contentBlock `json:"prompt"`
}

// contentBlock is a block of a prompt or of a message chunk.
type contentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	URI      string `json:"uri,omitempty"`
}

type promptResult struct {
	StopReason string       `json:"stopReason"`
	Usage      *promptUsage `json:"usage"`
}

type promptUsage struct {
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	CachedReadTokens int `json:"cachedReadTokens"`
	ThoughtTokens    int `json:"thoughtTokens"`
}

type sessionIDParams struct {
	SessionID string `json:"sessionId"`
}

type setModeParams struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

type setModelParams struct {
	SessionID string `json:"sessionId"`
	ModelID   string `json:"modelId"`
}

// sessionNotification is the params of session/update.
type sessionNotification struct {
	SessionID string          `json:"sessionId"`
	Update    json.RawMessage `json:"update"`
}

// sessionUpdate is the update of a session/update notification. Content
// is a contentBlock in a chunk, a list of toolCallContent in a tool call.
type sessionUpdate struct {
	SessionUpdate string          `json:"sessionUpdate"`
	Content       json.RawMessage `json:"content"`
	Meta          *updateMeta     `json:"_meta"`

	ToolCallID string `json:"toolCallId"`
	// Title is a tool call's, or the session's in session_info_update.
	Title     *string         `json:"title"`
	Kind      *string         `json:"kind"`
	Status    *string         `json:"status"`
	Locations []toolLocation  `json:"locations"`
	RawInput  json.RawMessage `json:"rawInput"`

	// usage_update
	Used *int `json:"used"`
	Size *int `json:"size"`

	// current_mode_update
	CurrentModeID string `json:"currentModeId"`

	// config_option_update
	ConfigOptions []configOption `json:"configOptions"`
}

// updateMeta is the _meta of a message chunk (Gemini CLI's): reset says the
// model's answer starts over after a stream that broke off.
type updateMeta struct {
	Retry bool `json:"retry"`
	Reset bool `json:"reset"`
}

type toolLocation struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}

// toolCallContent is a block of a tool call's content.
type toolCallContent struct {
	Type    string        `json:"type"`
	Content *contentBlock `json:"content"`
	Path    string        `json:"path"`
	OldText *string       `json:"oldText"`
	NewText string        `json:"newText"`
}

// permissionParams is the params of session/request_permission.
type permissionParams struct {
	SessionID string             `json:"sessionId"`
	ToolCall  sessionUpdate      `json:"toolCall"`
	Options   []permissionOption `json:"options"`
}

type permissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// permissionResult answers session/request_permission.
type permissionResult struct {
	Outcome permissionOutcome `json:"outcome"`
}

type permissionOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}
