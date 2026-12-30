package dispatch

import (
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/hubsync"
	"github.com/coder/agentapi/lib/jsonapi"
)

// MountDispatch adds POST /api/dispatch, for a signed-in browser or a
// client with the dispatch token. authorize is the hub's: it reports
// whether r is signed in to the hub, having counted a bearer token that is
// neither the hub's nor the dispatch token toward its client's limit on
// wrong tokens, and answered says it refused r already (429).
func (s *Service) MountDispatch(r chi.Router, authorize func(http.ResponseWriter, *http.Request) (signedIn, answered bool)) {
	r.Post("/api/dispatch", func(w http.ResponseWriter, r *http.Request) {
		signedIn, answered := authorize(w, r)
		if answered {
			return
		}
		// A client with the dispatch token is the workflow's runner, even
		// on a hub without sign-in.
		token := s.HasDispatchToken(r)
		browser := !token && signedIn
		if !browser && !token {
			jsonapi.WriteError(w, jsonapi.Errorf(http.StatusUnauthorized, "unauthorized", "sign in to the hub, or send the dispatch token"))
			return
		}
		var req Request
		if !jsonapi.Read(w, r, &req) {
			return
		}
		ctx := r.Context()
		if browser {
			ctx = FromHub(ctx)
		}
		resp, err := s.Dispatch(ctx, req)
		if err != nil {
			jsonapi.WriteError(w, err)
			return
		}
		status := http.StatusOK
		if resp.Created {
			status = http.StatusCreated
		}
		jsonapi.Write(w, status, resp)
	})
}

// HasDispatchToken reports whether r sends the dispatch token as a bearer
// token. The hub's authorize, which POST /api/dispatch asks first, counts
// a wrong one toward its client's limit on wrong tokens.
func (s *Service) HasDispatchToken(r *http.Request) bool {
	bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && s.config.DispatchToken != "" && hmac.Equal([]byte(bearer), []byte(s.config.DispatchToken))
}

// MountLauncher adds the route a launcher gets a job's GitHub token from,
// signed with its machine's key.
func (s *Service) MountLauncher(r chi.Router) {
	r.Post(hostapi.HubTokenPath, s.handleToken)
}

// handleToken answers a launcher's request for a job's GitHub token: a
// token for the job's repository alone, to a job that works now on the
// machine that asks and gets the hub's credentials.
func (s *Service) handleToken(w http.ResponseWriter, r *http.Request) {
	asked, err := s.authLauncher(r)
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	hostname, key := asked.machine, asked.job
	job := s.job(key.String())
	if job == nil || job.Host != hostname || !job.working() || !job.Credentials {
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusForbidden, "no_job", "%s has no job %s that gets the hub's token", hostname, key))
		return
	}
	app := s.currentApp()
	if app == nil {
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusServiceUnavailable, "github_not_connected", "the hub has no GitHub App"))
		return
	}
	token, err := s.gh.RepoToken(r.Context(), app, key.Repo())
	if err != nil {
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err))
		return
	}
	if token.WithoutWorkflows {
		if _, said := s.noWorkflows.LoadOrStore(key.Repo(), true); !said {
			s.logger.Warn("The hub's GitHub App hasn't been granted the workflows permission, so a job's push that changes .github/workflows/ is refused: add Workflows (read and write) to the app's repository permissions, then accept the new permissions on its installation",
				"repo", key.Repo(), "settings", app.SettingsURL(s.gh.Web))
		}
	}
	answer := hostapi.Token{Value: token.Value, ExpiresAt: token.ExpiresAt}
	if asked.nonce == "" {
		// A launcher before 6.11 can't open a sealed one.
		if _, said := s.plainTokens.LoadOrStore(hostname, true); !said {
			s.logger.Warn("A launcher before 6.11 gets its jobs' GitHub tokens unsealed, readable on the way over plain HTTP: update it (agentapi update, then agentapi host install --now)", "machine", hostname)
		}
		jsonapi.Write(w, http.StatusOK, answer)
		return
	}
	plain, err := json.Marshal(answer)
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	sealed, err := hubsync.Answer(asked.secret, hostapi.HubTokenInfo, asked.nonce, plain)
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	jsonapi.Write(w, http.StatusOK, sealed)
}

// tokenRequest is a launcher's token request: of machine, for job, signed
// with secret, which seals the answer to nonce.
type tokenRequest struct {
	machine       string
	job           hostapi.Key
	nonce, secret string
}

// authLauncher reads a launcher's token request: signed with the key of
// the machine it names (or the shared secret, for a machine without one),
// not answered before, and with the launcher's token of the
// machine it names. It returns the request, or a *jsonapi.Error.
func (s *Service) authLauncher(r *http.Request) (tokenRequest, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, jsonapi.MaxBody))
	if err != nil {
		return tokenRequest{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "unreadable request")
	}
	var req hostapi.HubTokenRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return tokenRequest{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "%v", err)
	}
	// Signed with the key of the machine it names: another machine's key
	// can't ask for this one's jobs.
	signer, err := s.config.Machines.Verify(req.Hostname, r.Header, body)
	if err != nil {
		return tokenRequest{}, jsonapi.Errorf(http.StatusUnauthorized, "unauthorized", "%v", err)
	}
	if !s.config.Machines.OnceSigned(r.Header) {
		return tokenRequest{}, jsonapi.Errorf(http.StatusConflict, "replayed", "the request was answered already")
	}
	key, err := hostapi.ParseKey(req.Job)
	if err != nil {
		return tokenRequest{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "%v", err)
	}
	// The machine proves its name with its launcher's token too, which the
	// hub has from its events: the shared secret, which every machine that
	// joined with it has, doesn't name it.
	bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	machine := s.hosts[req.Hostname]
	known := machine != nil && machine.Token != "" && hmac.Equal([]byte(bearer), []byte(machine.Token))
	s.mu.Unlock()
	if !known {
		return tokenRequest{}, jsonapi.Errorf(http.StatusUnauthorized, "unauthorized", "send the launcher's token of %s", req.Hostname)
	}
	return tokenRequest{machine: req.Hostname, job: key, nonce: req.Nonce, secret: signer.Key}, nil
}

// GitHubStatus is GET /api/github.
type GitHubStatus struct {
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
	Installations []InstallationStatus `json:"installations"`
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

// githubStatus is what GET /api/github says of app (nil: not connected).
func githubStatus(web string, app *github.App) GitHubStatus {
	status := GitHubStatus{Installations: []InstallationStatus{}}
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

// MountSession adds the routes for a signed-in browser: the machines, the
// jobs, the GitHub App's setup and the issues.
func (s *Service) MountSession(r chi.Router) {
	r.Get("/api/hosts", func(w http.ResponseWriter, _ *http.Request) {
		jsonapi.Write(w, http.StatusOK, HostsBody{Hosts: s.Hosts()})
	})
	r.Delete("/api/hosts/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.ForgetHost(chi.URLParam(r, "name")); err != nil {
			jsonapi.WriteError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	r.Get("/api/jobs", func(w http.ResponseWriter, _ *http.Request) {
		jsonapi.Write(w, http.StatusOK, JobsBody{Jobs: s.Jobs()})
	})
	r.Post("/api/jobs/clear", func(w http.ResponseWriter, r *http.Request) {
		var body ClearJobsRequest
		if !jsonapi.Read(w, r, &body) {
			return
		}
		if len(body.Keys) > maxClearJobs {
			jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadRequest, "too_many_jobs", "at most %d jobs at once", maxClearJobs))
			return
		}
		jsonapi.Write(w, http.StatusOK, ClearJobsBody{Cleared: s.ClearJobs(body.Keys)})
	})
	r.Get("/api/github", func(w http.ResponseWriter, _ *http.Request) {
		jsonapi.Write(w, http.StatusOK, githubStatus(s.gh.Web, s.currentApp()))
	})
	r.Delete("/api/github", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.Lock()
		s.app = nil
		s.mu.Unlock()
		s.gh.Forget()
		if s.config.Store != nil {
			if err := s.config.Store.SaveApp(nil); err != nil {
				jsonapi.WriteError(w, err)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
	r.Get("/api/github/repos", s.listRepos)
	r.Get("/api/github/issues", s.listIssues)
	r.Post("/api/github/issues", s.createIssue)
	r.Get("/github/connect", s.connect)
	r.Get("/github/callback", s.callback)
	r.Get("/github/setup", s.setup)
}

func (s *Service) listRepos(w http.ResponseWriter, r *http.Request) {
	app := s.currentApp()
	if app == nil {
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusPreconditionFailed, "github_not_connected", "connect the hub to GitHub first"))
		return
	}
	repos := []github.Repo{}
	for _, inst := range app.Installations {
		token, err := s.gh.InstallationToken(r.Context(), app, inst.ID)
		if err != nil {
			jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err))
			return
		}
		list, err := s.gh.With(token).Repos(r.Context())
		if err != nil {
			jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err))
			return
		}
		repos = append(repos, list...)
	}
	sortRepos(repos)
	jsonapi.Write(w, http.StatusOK, ReposBody{Repos: repos})
}

func (s *Service) listIssues(w http.ResponseWriter, r *http.Request) {
	repo := r.URL.Query().Get("repo")
	if _, _, err := hostapi.ParseRepo(repo); err != nil {
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "%v", err))
		return
	}
	as, ok, err := s.repoClient(r.Context(), s.currentApp(), repo)
	if err == nil && !ok {
		err = jsonapi.Errorf(http.StatusPreconditionFailed, "github_not_connected", "connect the hub to GitHub first")
	}
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	issues, err := as.Issues(r.Context(), repo)
	if err != nil {
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err))
		return
	}
	jsonapi.Write(w, http.StatusOK, IssuesBody{Issues: issues})
}

// sortRepos puts the repositories pushed to or changed latest first: the
// page reads the issues of the first ones.
func sortRepos(repos []github.Repo) {
	slices.SortStableFunc(repos, func(a, b github.Repo) int { return b.Latest().Compare(a.Latest()) })
}

// CreateIssueRequest is POST /api/github/issues.
type CreateIssueRequest struct {
	Repo   string   `json:"repo"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Labels []string `json:"labels,omitempty"`
	// Assign starts work on the new issue.
	Assign *Assign `json:"assign,omitempty"`
}

// Assign is who works on a new issue: an agent (empty is the machine's
// default) and a machine (empty lets the hub pick).
type Assign struct {
	Agent string `json:"agent,omitempty"`
	Host  string `json:"host,omitempty"`
}

// HostsBody is GET /api/hosts, JobsBody GET /api/jobs, ReposBody GET
// /api/github/repos and IssuesBody GET /api/github/issues.
type (
	HostsBody struct {
		Hosts []Host `json:"hosts"`
	}
	JobsBody struct {
		Jobs []Job `json:"jobs"`
	}
	ReposBody struct {
		Repos []github.Repo `json:"repos"`
	}
	IssuesBody struct {
		Issues []github.Issue `json:"issues"`
	}
)

// maxClearJobs bounds the jobs POST /api/jobs/clear takes at once.
const maxClearJobs = 1000

// ClearJobsRequest is POST /api/jobs/clear: the ended jobs to forget, by
// key; ClearJobsBody its answer, those the hub forgot (one that hasn't
// ended, or is still on its machine, stays).
type (
	ClearJobsRequest struct {
		Keys []string `json:"keys" nullable:"false" maxItems:"1000"`
	}
	ClearJobsBody struct {
		Cleared []string `json:"cleared" nullable:"false"`
	}
)

// CreateIssueResponse is its answer.
type CreateIssueResponse struct {
	Issue github.Issue `json:"issue"`
	Job   *Job         `json:"job,omitempty"`
}

func (s *Service) createIssue(w http.ResponseWriter, r *http.Request) {
	var req CreateIssueRequest
	if !jsonapi.Read(w, r, &req) {
		return
	}
	if _, _, err := hostapi.ParseRepo(req.Repo); err != nil || strings.TrimSpace(req.Title) == "" {
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "an issue has a repo (owner/name) and a title"))
		return
	}
	as, ok, err := s.repoClient(r.Context(), s.currentApp(), req.Repo)
	if err == nil && !ok {
		err = jsonapi.Errorf(http.StatusPreconditionFailed, "github_not_connected", "connect the hub to GitHub first")
	}
	if err != nil {
		jsonapi.WriteError(w, err)
		return
	}
	labels := req.Labels
	if req.Assign != nil {
		labels = append(labels, agentLabel(req.Assign.Agent))
	}
	body := strings.TrimRight(req.Body, "\n") + "\n\n_由 Tendyard hub 建立。_"
	issue, err := as.CreateIssue(r.Context(), req.Repo, req.Title, body, labels)
	if err != nil {
		jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err))
		return
	}
	resp := CreateIssueResponse{Issue: issue}
	if req.Assign != nil {
		dispatched, err := s.Dispatch(r.Context(), Request{
			Action: ActionStart, DeliveryID: fmt.Sprintf("hub-issue-%s#%d", req.Repo, issue.Number),
			Repo: req.Repo, Issue: issue.Number, Agent: req.Assign.Agent, Host: req.Assign.Host,
		})
		if err != nil {
			jsonapi.WriteError(w, err)
			return
		}
		resp.Job = &dispatched.Job
	}
	jsonapi.Write(w, http.StatusCreated, resp)
}

func agentLabel(agent string) string {
	if agent == "" {
		return "agent"
	}
	return "agent:" + agent
}
