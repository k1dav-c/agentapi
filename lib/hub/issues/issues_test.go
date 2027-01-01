package issues

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/jsonapi"
)

// memStore is a Store in memory.
type memStore struct{ data []byte }

func (m *memStore) LoadApp() ([]byte, error)  { return m.data, nil }
func (m *memStore) SaveApp(data []byte) error { m.data = data; return nil }

func (m *memStore) saved() (github.App, error) {
	var app github.App
	return app, json.Unmarshal(m.data, &app)
}

// fakeGitHub is GitHub's API for an app installed on acme/widget.
type fakeGitHub struct {
	noIssues bool // The repository has a pull request alone.
	t        *testing.T
	srv      *httptest.Server
	key      *rsa.PrivateKey
	mu       sync.Mutex
	bodies   []map[string]any
	tokens   int
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	g := &fakeGitHub{t: t, key: key}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) pem() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(g.key)}))
}

// checkJWT verifies the app's JWT: signed with its key, for app 42.
func (g *fakeGitHub) checkJWT(r *http.Request) bool {
	jwt, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	parts := strings.Split(jwt, ".")
	if !ok || len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&g.key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	return strings.Contains(string(claims), `"iss":"42"`)
}

func (g *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("Authorization") == "token ghs_widget"
	path := r.URL.Path
	switch {
	case r.Method == "POST" && path == "/app-manifests/the-code/conversions":
		jsonapi.Write(w, 201, map[string]any{"id": 42, "slug": "agentapi-hub-x", "client_id": "Iv1", "client_secret": "cs", "pem": g.pem(), "webhook_secret": "ws", "owner": map[string]string{"login": "acme", "type": "Organization"}})
	case r.Method == "POST" && path == "/app-manifests/another-code/conversions":
		// The same key and ID, for the fake's JWT check: another app all the same.
		jsonapi.Write(w, 201, map[string]any{"id": 42, "slug": "agentapi-hub-y", "client_id": "Iv2", "client_secret": "cs", "pem": g.pem(), "webhook_secret": "ws", "owner": map[string]string{"login": "dave", "type": "User"}})
	case r.Method == "GET" && path == "/app/installations/7" && g.checkJWT(r):
		jsonapi.Write(w, 200, map[string]any{"id": 7, "account": map[string]string{"login": "acme", "type": "Organization"}, "repository_selection": "selected"})
	case r.Method == "GET" && path == "/repos/acme/widget/installation" && g.checkJWT(r):
		jsonapi.Write(w, 200, map[string]any{"id": 7})
	case r.Method == "GET" && strings.HasSuffix(path, "/installation"):
		jsonapi.Write(w, 404, map[string]string{"message": "Not Found"})
	case r.Method == "POST" && path == "/app/installations/7/access_tokens" && g.checkJWT(r):
		var body struct {
			Repositories []string `json:"repositories"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Repositories) != 1 || body.Repositories[0] != "widget" {
			jsonapi.Write(w, 422, map[string]string{"message": "one repository"})
			return
		}
		g.mu.Lock()
		g.tokens++
		g.mu.Unlock()
		jsonapi.Write(w, 201, map[string]any{"token": "ghs_widget", "expires_at": time.Now().Add(time.Hour)})
	case !token:
		jsonapi.Write(w, 401, map[string]string{"message": "Bad credentials"})
	case path == "/repos/acme/widget/issues":
		if r.Method == "POST" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			g.sent(body)
			jsonapi.Write(w, 201, map[string]any{"number": 13, "title": body["title"], "body": body["body"]})
			return
		}
		if g.noIssues {
			jsonapi.Write(w, 200, []map[string]any{{"number": 14, "title": "A pull request", "pull_request": map[string]any{}}})
			return
		}
		jsonapi.Write(w, 200, []map[string]any{{"number": 12, "title": "Fix it", "body": "It broke", "comments": 1}})
	case path == "/repos/acme/widget/issues/12/comments":
		if r.Method == "POST" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			g.sent(body)
			jsonapi.Write(w, 201, map[string]any{"id": 2, "body": body["body"], "user": map[string]string{"login": "agentapi-hub-x[bot]"}})
			return
		}
		jsonapi.Write(w, 200, []map[string]any{{"id": 1, "body": "Me too", "user": map[string]string{"login": "dave"}}})
	default:
		jsonapi.Write(w, 404, map[string]string{"message": "Not Found: " + r.Method + " " + path})
	}
}

// sent records what the hub wrote.
func (g *fakeGitHub) sent(body map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.bodies = append(g.bodies, body)
}

func newService(t *testing.T, g *fakeGitHub) (*Service, *memStore) {
	t.Helper()
	client := github.NewClient()
	client.API, client.Web = g.srv.URL, "https://github.example"
	store := &memStore{}
	s, err := New(Config{Store: store, GitHub: client})
	require.NoError(t, err)
	return s, store
}

// The App's own document is all the service needs: one that a hub before
// 7.0 wrote keeps it connected; one without a key is refused.
func TestNewReadsTheApp(t *testing.T) {
	s, err := New(Config{Store: &memStore{data: []byte(`{"app_id": 42, "slug": "x", "pem": "p", "bot_user_id": 7}`)}})
	require.NoError(t, err)
	assert.Equal(t, "x", s.currentApp().Slug)
	_, err = New(Config{Store: &memStore{data: []byte(`{"slug": "x"}`)}})
	assert.Error(t, err)
}

// The App asks for its issues alone.
func TestManifestPermissions(t *testing.T) {
	assert.Equal(t, map[string]string{"issues": "write", "metadata": "read"}, Manifest("https://hub.example", "x")["default_permissions"])
}

func TestIssues(t *testing.T) {
	g := newFakeGitHub(t)
	s, _ := newService(t, g)
	r := chi.NewRouter()
	s.Mount(r)
	call := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	status, body := call("GET", "/api/github/issues?repo=acme/widget", "")
	assert.Equal(t, http.StatusPreconditionFailed, status)
	assert.Equal(t, "github_not_connected", body["code"])

	require.NoError(t, s.saveApp(&github.App{ID: 42, Slug: "agentapi-hub-x", PEM: g.pem()}))
	status, body = call("GET", "/api/github/issues?repo=acme/widget", "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Len(t, body["issues"], 1)
	g.noIssues = true
	status, body = call("GET", "/api/github/issues?repo=acme/widget", "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Equal(t, []any{}, body["issues"], "an empty list, not null")
	status, body = call("GET", "/api/github/comments?repo=acme/widget&issue=12", "")
	require.Equal(t, http.StatusOK, status, body)
	assert.Len(t, body["comments"], 1)

	status, body = call("POST", "/api/github/comments", `{"repo": "acme/widget", "issue": 12, "body": "Done in abc123."}`)
	require.Equal(t, http.StatusCreated, status, body)
	assert.Equal(t, "Done in abc123.", body["body"])
	status, body = call("POST", "/api/github/issues", `{"repo": "acme/widget", "title": " New ", "body": "Text", "labels": ["bug"]}`)
	require.Equal(t, http.StatusCreated, status, body)
	assert.EqualValues(t, 13, body["number"])
	assert.Equal(t, []map[string]any{
		{"body": "Done in abc123."},
		{"title": "New", "body": "Text\n\n" + issueFooter, "labels": []any{"bug"}},
	}, g.bodies)

	status, body = call("GET", "/api/github/issues?repo=acme/other", "")
	assert.Equal(t, http.StatusPreconditionFailed, status)
	assert.Equal(t, "github_not_installed", body["code"])
	long := strings.Repeat("é", maxText+1)
	for _, bad := range [][3]string{
		{"GET", "/api/github/issues?repo=acme", ""},
		{"GET", "/api/github/comments?repo=acme/widget&issue=x", ""},
		{"GET", "/api/github/comments?repo=acme/..&issue=1", ""},
		{"POST", "/api/github/comments", `{"repo": "acme/widget", "issue": 12, "body": " \n"}`},
		{"POST", "/api/github/comments", `{"repo": "acme/widget", "issue": 0, "body": "x"}`},
		{"POST", "/api/github/comments", `{"repo": "acme/widget", "issue": 12, "body": "` + long + `"}`},
		{"POST", "/api/github/issues", `{"repo": "acme/widget", "title": " "}`},
		{"POST", "/api/github/issues", `{"repo": "acme/widget", "title": "x", "body": "` + long + `"}`},
	} {
		status, _ := call(bad[0], bad[1], bad[2])
		assert.Equal(t, http.StatusBadRequest, status, bad[1])
	}
	assert.Len(t, g.bodies, 2, "nothing refused was sent")

	status, _ = call("DELETE", "/api/github", "")
	assert.Equal(t, http.StatusNoContent, status)
	_, body = call("GET", "/api/github", "")
	assert.Equal(t, false, body["connected"])
}

func TestStatus(t *testing.T) {
	web := "https://github.example/"
	assert.Equal(t, Status{Installations: []InstallationStatus{}}, statusOf(web, nil))

	org := &github.App{Slug: "agentapi-hub-x", Owner: "acme", OwnerType: "Organization", Installations: []github.Installation{
		{ID: 7, Account: "acme", AccountType: "Organization", RepositorySelection: "selected"},
		{ID: 8, Account: "dave", AccountType: "User", RepositorySelection: "all"},
	}}
	assert.Equal(t, Status{
		Connected: true, Slug: "agentapi-hub-x", Owner: "acme", OwnerType: "Organization",
		HTMLURL:     "https://github.example/apps/agentapi-hub-x",
		SettingsURL: "https://github.example/organizations/acme/settings/apps/agentapi-hub-x",
		InstallURL:  "https://github.example/apps/agentapi-hub-x/installations/new",
		Installations: []InstallationStatus{
			{ID: 7, Account: "acme", AccountType: "Organization", RepositorySelection: "selected", AvatarURL: "https://github.example/acme.png?size=96", SettingsURL: "https://github.example/organizations/acme/settings/installations/7"},
			{ID: 8, Account: "dave", AccountType: "User", RepositorySelection: "all", AvatarURL: "https://github.example/dave.png?size=96", SettingsURL: "https://github.example/settings/installations/8"},
		},
	}, statusOf(web, org))

	// An app from before the hub kept the owner's kind: its owner's own
	// installation says it, once one says its kind.
	old := &github.App{Slug: "agentapi-hub-x", Owner: "dave", Installations: []github.Installation{{ID: 8, Account: "dave", RepositorySelection: "all"}}}
	status := statusOf(web, old)
	assert.Empty(t, status.OwnerType)
	assert.Empty(t, status.SettingsURL)
	assert.Empty(t, status.Installations[0].SettingsURL)
	old.Installations[0].AccountType = "User"
	status = statusOf(web, old)
	assert.Equal(t, "User", status.OwnerType)
	assert.Equal(t, "https://github.example/settings/apps/agentapi-hub-x", status.SettingsURL)
	assert.Empty(t, old.OwnerType, "the app itself is left as it is")
}

// A connect while the hub has an app keeps that one until GitHub hands the
// new one back: a connect left on GitHub changes nothing.
func TestReconnectReplacesTheAppOnlyOnceSaved(t *testing.T) {
	ctx := context.Background()
	g := newFakeGitHub(t)
	s, store := newService(t, g)
	r := chi.NewRouter()
	s.Mount(r)
	srv := httptest.NewServer(r)
	defer srv.Close()
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(path string) *http.Response {
		resp, err := noRedirect.Get(srv.URL + path)
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	assert.Equal(t, http.StatusFound, get("/github/callback?code=the-code&state="+s.newState()).StatusCode)
	assert.Equal(t, http.StatusOK, get("/github/setup?installation_id=7&setup_action=install").StatusCode)
	_, err := s.config.GitHub.RepoToken(ctx, s.currentApp(), "acme/widget")
	require.NoError(t, err)
	require.Equal(t, 1, g.tokens)

	// The connect page names the app it would replace.
	resp := get("/github/connect")
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), "這個 hub 現在用的是 agentapi-hub-x")
	assert.Equal(t, "agentapi-hub-x", s.currentApp().Slug, "a connect alone changes nothing")
	saved, err := store.saved()
	require.NoError(t, err)
	assert.Equal(t, "agentapi-hub-x", saved.Slug)

	// GitHub hands the new app back: it replaces the old one, which had
	// its installations, and the old one's tokens go.
	assert.Equal(t, http.StatusFound, get("/github/callback?code=another-code&state="+s.newState()).StatusCode)
	saved, err = store.saved()
	require.NoError(t, err)
	assert.Equal(t, "agentapi-hub-y", saved.Slug)
	assert.Equal(t, "User", saved.OwnerType)
	assert.Empty(t, saved.Installations)
	assert.Equal(t, "agentapi-hub-y", s.currentApp().Slug)
	_, err = s.config.GitHub.RepoToken(ctx, s.currentApp(), "acme/widget")
	require.NoError(t, err)
	assert.Equal(t, 2, g.tokens, "a token of the new app, not the old one's kept")
}
