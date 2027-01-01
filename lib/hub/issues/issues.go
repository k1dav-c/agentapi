package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/jsonapi"
)

const (
	// maxTitle and maxText are GitHub's limits on a title and a body, in
	// characters.
	maxTitle = 256
	maxText  = 65536
	// issueFooter ends the body of an issue opened from the hub.
	issueFooter = "_由 Tendyard hub 建立。_"
)

// Store keeps the hub's GitHub App across restarts.
type Store interface {
	// LoadApp returns the GitHub App; nil when there is none.
	LoadApp() ([]byte, error)
	// SaveApp keeps the GitHub App at once; nil removes it.
	SaveApp(data []byte) error
}

// Config is how the service runs.
type Config struct {
	Store Store
	// GitHub is the client; nil is GitHub's.
	GitHub *github.Client
	Logger *slog.Logger
	Now    func() time.Time
}

// Service is the hub's GitHub App and the issues it reads and writes.
type Service struct {
	config Config

	mu sync.Mutex
	// app is the hub's App, replaced whole; nil while not connected.
	app *github.App
	// states are the setup's one-time states, and when each expires.
	states map[string]time.Time
}

// New returns the service, with the App the store has.
func New(config Config) (*Service, error) {
	if config.GitHub == nil {
		config.GitHub = github.NewClient()
	}
	if config.Logger == nil {
		config.Logger = slog.New(slog.DiscardHandler)
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	s := &Service{config: config, states: map[string]time.Time{}}
	data, err := config.Store.LoadApp()
	if err != nil {
		return nil, fmt.Errorf("read the GitHub App: %w", err)
	}
	if len(data) > 0 {
		var app github.App
		if err := json.Unmarshal(data, &app); err != nil {
			return nil, fmt.Errorf("parse the GitHub App: %w", err)
		}
		if app.ID == 0 || app.PEM == "" {
			return nil, errors.New("the GitHub App kept has no app_id or pem")
		}
		s.app = &app
	}
	return s, nil
}

// WireTypes are the bodies of the service's routes, for the hub's schema.
var WireTypes = []reflect.Type{
	reflect.TypeFor[Status](),
	reflect.TypeFor[ReposBody](),
	reflect.TypeFor[IssuesBody](),
	reflect.TypeFor[CreateIssueRequest](),
	reflect.TypeFor[CommentsBody](),
	reflect.TypeFor[CommentRequest](),
}

// Status is GET /api/github.
type Status struct {
	Connected bool   `json:"connected"`
	Slug      string `json:"slug,omitempty"`
	Owner     string `json:"owner,omitempty"`
	// OwnerType is the owner's kind, "User" or "Organization"; empty
	// while the hub doesn't know it.
	OwnerType string `json:"owner_type,omitempty"`
	// HTMLURL is the app's public page; SettingsURL its settings, under
	// its owner's (empty while the owner's kind isn't known); InstallURL
	// installs it on an account, or picks the repositories of one it is
	// installed on.
	HTMLURL       string               `json:"html_url,omitempty"`
	SettingsURL   string               `json:"settings_url,omitempty"`
	InstallURL    string               `json:"install_url,omitempty"`
	Installations []InstallationStatus `json:"installations" nullable:"false"`
}

// InstallationStatus is an installation of the hub's app, with its links.
type InstallationStatus struct {
	ID      int64  `json:"id"`
	Account string `json:"account"`
	// AccountType is "User" or "Organization"; empty while the hub doesn't
	// know it.
	AccountType string `json:"account_type,omitempty"`
	// RepositorySelection is "all" or "selected".
	RepositorySelection string `json:"repository_selection"`
	// AvatarURL is the account's picture on GitHub; SettingsURL the
	// installation's page, where the account picks its repositories (empty
	// while the account's kind isn't known).
	AvatarURL   string `json:"avatar_url"`
	SettingsURL string `json:"settings_url,omitempty"`
}

// ReposBody is GET /api/github/repos, IssuesBody GET /api/github/issues and
// CommentsBody GET /api/github/comments.
type (
	ReposBody struct {
		Repos []github.Repo `json:"repos" nullable:"false"`
	}
	IssuesBody struct {
		Issues []github.Issue `json:"issues" nullable:"false"`
	}
	CommentsBody struct {
		Comments []github.Comment `json:"comments" nullable:"false"`
	}
)

// CreateIssueRequest is POST /api/github/issues; the answer is the issue.
type CreateIssueRequest struct {
	Repo   string   `json:"repo"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Labels []string `json:"labels,omitempty"`
}

// CommentRequest is POST /api/github/comments; the answer is the comment.
type CommentRequest struct {
	Repo  string `json:"repo"`
	Issue int    `json:"issue"`
	Body  string `json:"body"`
}

// Mount adds the service's routes for a signed-in browser.
func (s *Service) Mount(r chi.Router) {
	r.Get("/api/github", func(w http.ResponseWriter, _ *http.Request) {
		jsonapi.Write(w, http.StatusOK, statusOf(s.config.GitHub.Web, s.currentApp()))
	})
	r.Delete("/api/github", s.disconnect)
	r.Get("/api/github/repos", s.listRepos)
	r.Get("/api/github/issues", s.listIssues)
	r.Post("/api/github/issues", s.createIssue)
	r.Get("/api/github/comments", s.listComments)
	r.Post("/api/github/comments", s.comment)
	r.Get("/github/connect", s.connect)
	r.Get("/github/callback", s.callback)
	r.Get("/github/setup", s.setup)
}

// statusOf is what GET /api/github says of app (nil: not connected).
func statusOf(web string, app *github.App) Status {
	status := Status{Installations: []InstallationStatus{}}
	if app == nil {
		return status
	}
	web = strings.TrimSuffix(web, "/")
	status.Connected, status.Slug, status.Owner = true, app.Slug, app.Owner
	// An app registered before the hub kept its owner's kind: its owner's
	// own installation says it.
	known := *app
	for _, inst := range app.Installations {
		if known.OwnerType == "" && inst.AccountType != "" && strings.EqualFold(inst.Account, app.Owner) {
			known.OwnerType = inst.AccountType
		}
	}
	status.OwnerType = known.OwnerType
	status.HTMLURL = web + "/apps/" + url.PathEscape(app.Slug)
	status.SettingsURL = known.SettingsURL(web)
	status.InstallURL = app.InstallURL(web, "")
	for _, inst := range app.Installations {
		status.Installations = append(status.Installations, InstallationStatus{
			ID: inst.ID, Account: inst.Account, AccountType: inst.AccountType, RepositorySelection: inst.RepositorySelection,
			AvatarURL: web + "/" + url.PathEscape(inst.Account) + ".png?size=96", SettingsURL: inst.SettingsURL(web),
		})
	}
	return status
}

func (s *Service) currentApp() *github.App {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.app
}

// disconnect forgets the App, which stays on GitHub.
func (s *Service) disconnect(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.app = nil
	s.mu.Unlock()
	s.config.GitHub.Forget()
	if err := s.config.Store.SaveApp(nil); err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// failed is GitHub's refusal, err, as the hub answers it.
func failed(err error) error {
	return jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err)
}

var errNotConnected = jsonapi.Errorf(http.StatusPreconditionFailed, "github_not_connected", "connect the hub to GitHub first")

// repoClient is the App's client for repo.
func (s *Service) repoClient(ctx context.Context, repo string) (github.As, error) {
	if err := github.CheckRepo(repo); err != nil {
		return github.As{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "%v", err)
	}
	app := s.currentApp()
	if app == nil {
		return github.As{}, errNotConnected
	}
	token, err := s.config.GitHub.RepoToken(ctx, app, repo)
	if github.IsStatus(err, http.StatusNotFound) {
		return github.As{}, jsonapi.Errorf(http.StatusPreconditionFailed, "github_not_installed",
			"the hub's GitHub App isn't installed on %s: install it at %s", repo, app.InstallURL(s.config.GitHub.Web, ""))
	}
	if err != nil {
		return github.As{}, failed(err)
	}
	return s.config.GitHub.With(token), nil
}

// listRepos lists the repositories the App is installed on, those pushed to
// or changed latest first.
func (s *Service) listRepos(w http.ResponseWriter, r *http.Request) {
	app := s.currentApp()
	if app == nil {
		jsonapi.WriteError(w, errNotConnected)
		return
	}
	repos := []github.Repo{}
	for _, inst := range app.Installations {
		token, err := s.config.GitHub.InstallationToken(r.Context(), app, inst.ID)
		if err != nil {
			jsonapi.WriteError(w, failed(err))
			return
		}
		list, err := s.config.GitHub.With(token).Repos(r.Context())
		if err != nil {
			jsonapi.WriteError(w, failed(err))
			return
		}
		repos = append(repos, list...)
	}
	slices.SortStableFunc(repos, func(a, b github.Repo) int { return b.Latest().Compare(a.Latest()) })
	jsonapi.Write(w, http.StatusOK, ReposBody{Repos: repos})
}

// listIssues lists the open issues of ?repo=.
func (s *Service) listIssues(w http.ResponseWriter, r *http.Request) {
	repo := r.URL.Query().Get("repo")
	as, err := s.repoClient(r.Context(), repo)
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	issues, err := as.Issues(r.Context(), repo)
	if err != nil {
		jsonapi.WriteError(w, failed(err))
		return
	}
	jsonapi.Write(w, http.StatusOK, IssuesBody{Issues: issues})
}

// createIssue opens an issue, as the App.
func (s *Service) createIssue(w http.ResponseWriter, r *http.Request) {
	var req CreateIssueRequest
	if !jsonapi.Read(w, r, &req) {
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	body := strings.TrimSpace(strings.TrimSpace(req.Body) + "\n\n" + issueFooter)
	switch {
	case req.Title == "" || utf8.RuneCountInString(req.Title) > maxTitle:
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "an issue needs a title of at most %d characters", maxTitle))
		return
	case utf8.RuneCountInString(body) > maxText:
		jsonapi.WriteError(w, tooLong())
		return
	}
	as, err := s.repoClient(r.Context(), req.Repo)
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	issue, err := as.CreateIssue(r.Context(), req.Repo, req.Title, body, req.Labels)
	if err != nil {
		jsonapi.WriteError(w, failed(err))
		return
	}
	s.config.Logger.Info("Opened an issue", "repo", req.Repo, "issue", issue.Number)
	jsonapi.Write(w, http.StatusCreated, issue)
}

// listComments lists the comments on issue ?issue= of ?repo=.
func (s *Service) listComments(w http.ResponseWriter, r *http.Request) {
	repo := r.URL.Query().Get("repo")
	number, err := strconv.Atoi(r.URL.Query().Get("issue"))
	if err != nil || number < 1 {
		jsonapi.WriteError(w, noIssue())
		return
	}
	as, err := s.repoClient(r.Context(), repo)
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	comments, err := as.Comments(r.Context(), repo, number)
	if err != nil {
		jsonapi.WriteError(w, failed(err))
		return
	}
	jsonapi.Write(w, http.StatusOK, CommentsBody{Comments: comments})
}

// comment adds a comment to an issue, as the App.
func (s *Service) comment(w http.ResponseWriter, r *http.Request) {
	var req CommentRequest
	if !jsonapi.Read(w, r, &req) {
		return
	}
	switch {
	case req.Issue < 1:
		jsonapi.WriteError(w, noIssue())
		return
	case strings.TrimSpace(req.Body) == "":
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "a comment needs text"))
		return
	case utf8.RuneCountInString(req.Body) > maxText:
		jsonapi.WriteError(w, tooLong())
		return
	}
	as, err := s.repoClient(r.Context(), req.Repo)
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	comment, err := as.Comment(r.Context(), req.Repo, req.Issue, req.Body)
	if err != nil {
		jsonapi.WriteError(w, failed(err))
		return
	}
	s.config.Logger.Info("Commented on an issue", "repo", req.Repo, "issue", req.Issue)
	jsonapi.Write(w, http.StatusCreated, comment)
}

func noIssue() error {
	return jsonapi.Errorf(http.StatusBadRequest, "bad_request", "issue is an issue's number")
}

func tooLong() error {
	return jsonapi.Errorf(http.StatusBadRequest, "too_long", "GitHub takes at most %d characters", maxText)
}
