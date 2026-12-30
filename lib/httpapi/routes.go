package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"

	"github.com/coder/agentapi/lib/gitdraft"
	"github.com/coder/agentapi/lib/httpmw"
)

func (s *Server) NormalizeSchema(schema any) any {
	switch val := schema.(type) {
	case *any:
		s.NormalizeSchema(*val)
	case []any:
		for i := range val {
			s.NormalizeSchema(&val[i])
		}
		sort.SliceStable(val, func(i, j int) bool {
			return fmt.Sprintf("%v", val[i]) < fmt.Sprintf("%v", val[j])
		})
	case map[string]any:
		for k := range val {
			valUnderKey := val[k]
			s.NormalizeSchema(&valUnderKey)
			val[k] = valUnderKey
		}
	}
	return schema
}

func (s *Server) GetOpenAPI() string {
	jsonBytes, err := s.api.OpenAPI().Downgrade()
	if err != nil {
		return ""
	}
	// unmarshal the json and pretty print it
	var jsonObj any
	if err := json.Unmarshal(jsonBytes, &jsonObj); err != nil {
		return ""
	}

	// Normalize
	normalized := s.NormalizeSchema(jsonObj)

	prettyJSON, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return ""
	}
	return string(prettyJSON)
}

// guard wraps an endpoint's handler so that check, when it fails, answers
// instead: endpoints of the agents whose session logs AgentAPI reads
// (requireSessionHistory) say so in the route table.
func guard[I, O any](check func() error, handler func(context.Context, *I) (*O, error)) func(context.Context, *I) (*O, error) {
	return func(ctx context.Context, input *I) (*O, error) {
		if err := check(); err != nil {
			return nil, err
		}
		return handler(ctx, input)
	}
}

// routeOptions is what only the routes of the feature modules need of the
// configuration; the server doesn't keep it.
type routeOptions struct {
	cwd string
	// gitDraft drafts commit messages and pull request descriptions (POST
	// /git/draft); nil when the agent can't.
	gitDraft     gitdraft.Agent
	chatBasePath string
	// allowedOrigins may frame the chat (--allowed-origins).
	allowedOrigins []string
	accounts       Accounts   // the agent's accounts (POST /accounts); nil without them
	auth           *tokenAuth // nil when no API token is configured
}

// registerRoutes sets up all API endpoints
func (s *Server) registerRoutes(opts routeOptions) {
	s.registerAuthRoutes(opts.auth)
	s.registerNativeRoutes()
	s.registerAccountRoutes(opts.accounts)
	s.registerLimitRoutes()
	s.registerRetryRoutes()
	s.registerSessionRoutes()
	s.registerSubagentRoutes()
	s.registerFileRoutes(opts.cwd)
	s.registerFilePreviewRoutes(opts.cwd)
	s.registerGitRoutes(opts.cwd, opts.gitDraft)
	s.registerTerminalRoutes()
	s.registerHandoffRoutes()
	s.registerConversationRoutes()
	s.registerTaskRoutes()
	s.registerSummaryRoutes()
	s.registerDriftRoutes()
	s.registerUpdateRoutes()
	s.registerAgentUpdateRoutes()
	s.registerWebhookRoutes()
	s.registerHubKeyRoutes()
	s.registerQueueRoutes()
	s.registerUploadRoutes()
	s.registerEventRoutes()
	s.registerInsightsRoutes()

	s.router.Handle("/", s.redirectToChat(opts.chatBasePath))

	// Serve static files for the chat interface under /chat
	s.registerStaticFileRoutes(opts.chatBasePath, opts.allowedOrigins)
}

// registerStaticFileRoutes sets up routes for serving static files
func (s *Server) registerStaticFileRoutes(chatBasePath string, allowedOrigins []string) {
	chatHandler := httpmw.FileServerWithIndexFallback(chatBasePath, allowedOrigins)

	// Mount the file server at /chat
	s.router.Handle("/chat", http.StripPrefix("/chat", chatHandler))
	s.router.Handle("/chat/*", http.StripPrefix("/chat", chatHandler))
}

// redirectToChat sends / to the chat under chatBasePath.
func (s *Server) redirectToChat(chatBasePath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rdir, err := url.JoinPath(chatBasePath, "embed")
		if err != nil {
			s.logger.Error("Failed to construct redirect URL", "error", err)
			http.Error(w, "Failed to redirect", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, rdir, http.StatusTemporaryRedirect)
	}
}
