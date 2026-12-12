package dispatch

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/atomicfile"
	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// newState is a one-time state for the GitHub setup, good for ten
// minutes.
func (s *Service) newState() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := hex.EncodeToString(b)
	s.mu.Lock()
	now := s.config.Now()
	for k, at := range s.states {
		if now.After(at) {
			delete(s.states, k)
		}
	}
	s.states[state] = now.Add(10 * time.Minute)
	s.mu.Unlock()
	return state
}

func (s *Service) takeState(state string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.states[state]
	delete(s.states, state)
	return ok && s.config.Now().Before(at)
}

// origin is the hub's address as the browser reached it: where GitHub
// sends it back to, which may be an address only this network reaches.
func origin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// Manifest is the GitHub App the hub registers: private, without a
// webhook (the runner brings the events), with the permissions its jobs
// need.
func Manifest(hubURL, name string) map[string]any {
	return map[string]any{
		"name":            name,
		"url":             hubURL,
		"redirect_url":    hubURL + "/github/callback",
		"setup_url":       hubURL + "/github/setup",
		"setup_on_update": true,
		"public":          false,
		"hook_attributes": map[string]any{"url": hubURL + "/github/unused", "active": false},
		"default_permissions": map[string]string{
			"contents": "write", "pull_requests": "write", "issues": "write", "workflows": "write", "metadata": "read",
		},
	}
}

var connectPage = template.Must(template.New("").Parse(`<!doctype html>
<html lang="zh-Hant"><head><meta charset="utf-8"><title>連接 GitHub</title></head>
<body style="font-family:system-ui;max-width:40rem;margin:3rem auto">
<h1>建立 Tendyard hub 的 GitHub App</h1>
<p>按下按鈕後到 GitHub 確認建立。名稱可以在 GitHub 上修改（GitHub 上不能重名）。建立後會接著請你選擇要安裝的 repository。</p>
{{if .Current}}<p>這個 hub 現在用的是 {{.Current}}。新的 App 建立後才會取代它；在 GitHub 上取消的話，{{.Current}} 照常運作。舊的 App 會留在 GitHub 上，不用時到它的設定頁刪除。</p>{{end}}
<form id="f" method="post" action="{{.Action}}">
<input type="hidden" name="manifest" value="{{.Manifest}}">
<button type="submit">在 GitHub 建立 App{{if .Org}}（組織 {{.Org}}）{{end}}</button>
</form>
<p><small>要建在組織底下時，在網址加上 <code>?org=&lt;組織&gt;</code>。</small></p>
</body></html>`))

var donePage = template.Must(template.New("").Parse(`<!doctype html>
<html lang="zh-Hant"><head><meta charset="utf-8"><title>GitHub</title></head>
<body style="font-family:system-ui;max-width:40rem;margin:3rem auto">
<h1>{{.Title}}</h1><p>{{.Message}}</p>
{{if .Link}}<p><a href="{{.Link}}">{{.LinkText}}</a></p>{{end}}
<p><a href="/">回到 hub</a></p>
</body></html>`))

type donePageData struct{ Title, Message, Link, LinkText string }

func (s *Service) connect(w http.ResponseWriter, r *http.Request) {
	org := r.URL.Query().Get("org")
	action := strings.TrimSuffix(s.gh.Web, "/") + "/settings/apps/new"
	if org != "" {
		if _, _, err := hostapi.ParseRepo(org + "/x"); err != nil {
			jsonapi.WriteError(w, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "org %q isn't an organization's name", org))
			return
		}
		action = strings.TrimSuffix(s.gh.Web, "/") + "/organizations/" + url.PathEscape(org) + "/settings/apps/new"
	}
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	manifest, _ := json.Marshal(Manifest(origin(r), "tendyard-hub-"+hex.EncodeToString(suffix)))
	action += "?state=" + url.QueryEscape(s.newState())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	current := ""
	if app := s.currentApp(); app != nil {
		current = app.Slug
	}
	_ = connectPage.Execute(w, map[string]string{"Action": action, "Manifest": string(manifest), "Org": org, "Current": current})
}

func (s *Service) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !s.takeState(q.Get("state")) {
		s.page(w, http.StatusBadRequest, donePageData{Title: "連接失敗", Message: "這個連結已過期或不是這個 hub 發出的，請重新開始。", Link: "/github/connect", LinkText: "重新連接 GitHub"})
		return
	}
	app, err := s.gh.ConvertManifest(r.Context(), q.Get("code"))
	if err != nil {
		s.page(w, http.StatusBadGateway, donePageData{Title: "連接失敗", Message: err.Error(), Link: "/github/connect", LinkText: "重新連接 GitHub"})
		return
	}
	app.HubURL = origin(r)
	// The new app replaces the one the hub had, if any, only now: a
	// connect left on GitHub keeps the hub's app working.
	if err := s.saveApp(&app); err != nil {
		s.page(w, http.StatusInternalServerError, donePageData{Title: "連接失敗", Message: err.Error()})
		return
	}
	// The tokens kept are the old app's.
	s.gh.Forget()
	s.logger.Info("Registered the hub's GitHub App", "slug", app.Slug, "owner", app.Owner)
	http.Redirect(w, r, app.InstallURL(s.gh.Web, s.newState()), http.StatusFound)
}

func (s *Service) setup(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// GitHub brings back the state of the install link the hub gave; an
	// installation made on GitHub itself comes without one. Either way
	// GitHub's answer below says whether it is this app's.
	if state := q.Get("state"); state != "" && !s.takeState(state) {
		s.page(w, http.StatusBadRequest, donePageData{Title: "安裝失敗", Message: "這個連結已過期或不是這個 hub 發出的。"})
		return
	}
	app := s.currentApp()
	if app == nil {
		s.page(w, http.StatusPreconditionFailed, donePageData{Title: "尚未連接 GitHub", Message: "先建立 hub 的 GitHub App。", Link: "/github/connect", LinkText: "連接 GitHub"})
		return
	}
	id, err := strconv.ParseInt(q.Get("installation_id"), 10, 64)
	if err != nil {
		s.page(w, http.StatusBadRequest, donePageData{Title: "安裝失敗", Message: "GitHub 沒有帶回 installation_id。"})
		return
	}
	// The installation ID comes from the browser: GitHub's answer says
	// whether it is this app's.
	inst, err := s.gh.AppInstallation(r.Context(), app, id)
	if err != nil {
		s.page(w, http.StatusBadGateway, donePageData{Title: "安裝失敗", Message: err.Error()})
		return
	}
	s.mu.Lock()
	updated := *app
	updated.Installations = nil
	for _, i := range app.Installations {
		if i.ID != inst.ID {
			updated.Installations = append(updated.Installations, i)
		}
	}
	updated.Installations = append(updated.Installations, inst)
	s.mu.Unlock()
	if err := s.saveApp(&updated); err != nil {
		s.page(w, http.StatusInternalServerError, donePageData{Title: "安裝失敗", Message: err.Error()})
		return
	}
	s.gh.Forget()
	s.logger.Info("The hub's GitHub App is installed", "account", inst.Account, "installation", inst.ID)
	s.page(w, http.StatusOK, donePageData{
		Title:   "GitHub 已連接",
		Message: fmt.Sprintf("%s 已安裝在 %s。之後在 issue 加上 agent 或 agent:<agent> label 就會派工。", app.Slug, inst.Account),
		Link:    app.InstallURL(s.gh.Web, ""), LinkText: "調整安裝的 repository",
	})
}

func (s *Service) saveApp(app *github.App) error {
	if s.config.Store != nil {
		data, err := json.MarshalIndent(app, "", "  ")
		if err != nil {
			return err
		}
		if err := s.config.Store.SaveApp(data); err != nil {
			return err
		}
	} else if s.config.AppPath != "" {
		data, err := json.MarshalIndent(app, "", "  ")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(s.config.AppPath), 0o700); err != nil {
			return err
		}
		if err := atomicfile.Write(s.config.AppPath, ".github-app-*", data); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.app = app
	s.mu.Unlock()
	return nil
}

func (s *Service) page(w http.ResponseWriter, status int, data donePageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_ = donePage.Execute(w, data)
}
