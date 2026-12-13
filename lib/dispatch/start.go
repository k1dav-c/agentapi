package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

func (s *Service) lockJob(key string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	l := &s.jobLocks[h.Sum32()%uint32(len(s.jobLocks))]
	l.Lock()
	return l.Unlock
}

// Dispatch does what req asks.
func (s *Service) Dispatch(ctx context.Context, req Request) (Response, error) {
	owner, name, err := hostapi.ParseRepo(req.Repo)
	if err != nil {
		return Response{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "%v", err)
	}
	if req.Issue <= 0 {
		return Response{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "issue is a positive number")
	}
	key := hostapi.Key{Owner: owner, Name: name, Issue: req.Issue}
	defer s.lockJob(key.String())()

	s.mu.Lock()
	if req.DeliveryID != "" {
		if _, seen := s.deliveries[req.DeliveryID]; seen {
			var job Job
			if j := s.jobs[key.String()]; j != nil {
				job = j.clone()
			}
			s.mu.Unlock()
			return Response{Job: job, Duplicate: true}, nil
		}
	}
	s.mu.Unlock()

	var resp Response
	switch req.Action {
	case ActionStart:
		resp, err = s.start(ctx, key, req)
	case ActionSend:
		resp, err = s.send(ctx, key, req)
	case ActionLinkPR:
		resp, err = s.linkPR(key, req)
	case ActionStop:
		resp, err = s.stop(ctx, key)
	default:
		return Response{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "action %q: want start, send, link_pr or stop", req.Action)
	}
	if err != nil {
		var e *jsonapi.Error
		if errors.As(err, &e) {
			s.logger.Warn("Refused a dispatch", "action", req.Action, "job", key.String(), "code", e.Code, "error", e.Message)
		}
		return Response{}, err
	}
	if req.DeliveryID != "" {
		s.mu.Lock()
		// A start keeps its delivery when it takes it (reserveStart): one
		// that fails after it answered forgets it.
		if !resp.starting {
			s.deliveries[req.DeliveryID] = s.config.Now()
			s.saveLocked()
		}
		s.mu.Unlock()
	}
	return resp, nil
}

func (s *Service) currentApp() *github.App {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.app
}

// repoClient is app's client for repo; without an app, ok is false and
// the dispatch works without GitHub (the machines' own credentials).
func (s *Service) repoClient(ctx context.Context, app *github.App, repo string) (as github.As, ok bool, err error) {
	if app == nil {
		return github.As{}, false, nil
	}
	token, err := s.gh.RepoToken(ctx, app, repo)
	if err != nil {
		if github.IsStatus(err, http.StatusNotFound) {
			return github.As{}, false, jsonapi.Errorf(http.StatusPreconditionFailed, "github_not_installed",
				"the hub's GitHub App isn't installed on %s: install it at %s", repo, app.InstallURL(s.gh.Web, ""))
		}
		return github.As{}, false, jsonapi.Errorf(http.StatusBadGateway, "github_failed", "%v", err)
	}
	return s.gh.With(token), true, nil
}

func (s *Service) job(key string) *Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.jobs[key]; j != nil {
		c := j.clone()
		return &c
	}
	return nil
}

// update changes the job key under s.mu and keeps it, returning it.
func (s *Service) update(key string, change func(*Job)) Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[key]
	if j == nil {
		j = &Job{Key: key, CreatedAt: s.config.Now()}
		s.jobs[key] = j
	}
	change(j)
	j.UpdatedAt = s.config.Now()
	s.saveLocked()
	return j.clone()
}

// start starts work on key, or has another agent take it over. It
// answers once the machine is picked and the job is starting: the
// launcher clones, fetches and starts the job's AgentAPI in the
// background (runStart), longer than a client waits for an answer.
func (s *Service) start(ctx context.Context, key hostapi.Key, req Request) (Response, error) {
	// The App as the start begins is the start's, to its end: GitHub can be
	// disconnected (DELETE /api/github) while it runs, and the start must
	// not find no App after it reserved the job's place.
	app := s.currentApp()
	as, gh, err := s.repoClient(ctx, app, key.Repo())
	if err != nil {
		return Response{}, err
	}
	job := s.job(key.String())
	if job != nil && !job.State.ended() && job.State != JobFailed && (req.Agent == "" || req.Agent == job.Agent) {
		return Response{Job: *job}, nil
	}
	if job != nil && job.State == JobStarting {
		return Response{}, jsonapi.Errorf(http.StatusConflict, "job_starting", "%s starts %s; stop it, or wait until it works, to switch agents", key, job.Agent)
	}
	if job != nil && !job.State.ended() && req.Agent != "" && req.Agent != job.Agent && req.Replace != nil && !*req.Replace {
		return Response{}, jsonapi.Errorf(http.StatusConflict, "job_active", "%s works on %s; replace to switch agents", job.Agent, key)
	}
	// Read before anything stops: an issue GitHub can't give leaves the
	// work as it is.
	meta, err := s.readIssue(ctx, as, gh, key)
	if err != nil {
		return Response{}, err
	}
	a, updated, err := s.reserveStart(key, req, meta, gh)
	if err != nil {
		return Response{}, err
	}
	if s.reserved != nil {
		s.reserved()
	}
	data := promptData{Repo: key.Repo(), Issue: key.Issue, IssueURL: meta.url, DefaultBranch: cmp.Or(meta.defaultBranch, "main"), Credentials: gh, PreviousAgent: agentName(a.Previous), PRURL: updated.PRURL}
	prompt := render("start", data)
	if a.Previous != "" {
		prompt = render("takeover", data)
	}
	start := hostapi.StartRequest{Repo: key.Repo(), Issue: key.Issue, Agent: a.Agent, DefaultBranch: meta.defaultBranch, Prompt: prompt}
	if gh {
		start.GitUser = &hostapi.GitUser{Name: app.BotName(), Email: app.BotEmail()}
		start.Credentials = hostapi.CredentialsHub
	}
	go s.runStart(key, a, req.Agent, start, func(ctx context.Context, job Job) {
		if !gh {
			return
		}
		verb := "開始處理這個 issue"
		if a.Previous != "" {
			verb = fmt.Sprintf("接手這個 issue（之前由 %s 處理）", agentName(a.Previous))
		}
		s.comment(ctx, as, key, key.Issue, fmt.Sprintf("🤖 %s 在 `%s` 上%s。%s", agentName(job.Agent), job.Host, verb, hubLink(app, job.InstanceID)))
		s.dropOtherAgentLabels(ctx, as, key, meta.labels, job.Agent)
	}, func(ctx context.Context, job Job) {
		if gh {
			s.comment(ctx, as, key, key.Issue, fmt.Sprintf("🤖 %s 沒能在 `%s` 上開始處理這個 issue：%s", agentName(job.Agent), job.Host, job.Error))
		}
	})
	return Response{Job: updated, Created: job == nil || job.State.ended(), starting: true}, nil
}

// reserveStart picks the machine of key's start and has the job starting
// on it, under one hold of s.mu, so that the job holds its place there: a
// job that works or failed stays on its machine, where its worktree is;
// a new one (or a new round) goes where pickHostLocked says. s.mu isn't held.
func (s *Service) reserveStart(key hostapi.Key, req Request, meta issueMeta, gh bool) (*startAttempt, Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return nil, Job{}, jsonapi.Errorf(http.StatusServiceUnavailable, "hub_stopping", "the hub is stopping")
	}
	if s.running[key.String()] != nil {
		return nil, Job{}, jsonapi.Errorf(http.StatusConflict, "job_busy", "a start of %s before is still on its way; try again in a while", key)
	}
	job := s.jobs[key.String()]
	ongoing := job != nil && !job.State.ended()
	agent := req.Agent
	var h Host
	if ongoing {
		known := s.hosts[job.Host]
		if known == nil || !s.online(known) {
			return nil, Job{}, jsonapi.Errorf(http.StatusServiceUnavailable, "host_offline", "%s works on %s, which isn't online", key, job.Host)
		}
		h = *known
		agent = cmp.Or(agent, job.Agent)
		if !supports(h, agent) {
			return nil, Job{}, jsonapi.Errorf(http.StatusUnprocessableEntity, "agent_unavailable", "%s, where %s's worktree is, doesn't run %q", h.Hostname, key, agent)
		}
	} else {
		var err error
		if h, err = s.pickHostLocked(key, agent, req.Host, nil); err != nil {
			return nil, Job{}, err
		}
	}
	now := s.config.Now()
	a := &startAttempt{Host: h.Hostname, Agent: cmp.Or(agent, h.DefaultAgent), Pick: !ongoing && req.Host == "", DeliveryID: req.DeliveryID, At: now}
	if ongoing && a.Agent != job.Agent {
		a.Previous = job.Agent
		a.Switch = job.State != JobFailed
	}
	if job == nil {
		job = &Job{Key: key.String(), CreatedAt: now}
		s.jobs[key.String()] = job
	}
	if !ongoing {
		// A new round: its own pull request and cost comment; the runs of
		// the rounds before stay, for the spend of the job.
		job.Round++
		job.PRURL, job.CostCommentID = "", 0
	}
	job.Repo, job.Issue, job.Title, job.IssueURL = key.Repo(), key.Issue, cmp.Or(meta.title, job.Title), meta.url
	job.Host, job.Agent, job.Credentials = h.Hostname, a.Agent, gh
	job.State, job.Error, job.UpdatedAt = JobStarting, "", now
	s.attempts[key.String()], s.running[key.String()] = a, a
	// Under s.mu, which Close cancels s.ctx under before it waits.
	s.starts.Add(1)
	if req.DeliveryID != "" {
		s.deliveries[req.DeliveryID] = now
	}
	s.saveLocked()
	return a, job.clone(), nil
}

// runStart has the launcher start a's job, apart from the request that
// asked: an agent switch stops the old agent first, and a launcher with
// no room has another machine take a job the hub picked one for. started
// and failed tell GitHub. A launcher that doesn't answer (the call failed
// on the way, or the hub closed) leaves the start to the machine's next
// report (reconcileLocked).
func (s *Service) runStart(key hostapi.Key, a *startAttempt, asked string, start hostapi.StartRequest, started, failed func(context.Context, Job)) {
	defer s.starts.Done()
	defer func() {
		s.mu.Lock()
		delete(s.running, key.String())
		s.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(s.ctx, startTimeout)
	defer cancel()
	var tried []string
	target := func() Host {
		s.mu.Lock()
		defer s.mu.Unlock()
		if h := s.hosts[a.Host]; h != nil {
			return *h
		}
		return Host{HostInfo: hostapi.HostInfo{Hostname: a.Host}}
	}
	if a.Switch {
		err := s.callLauncher(ctx, target(), http.MethodDelete, "/jobs/"+key.Slug()+"?keep_worktree=true&keep_state=true", nil, nil)
		if jsonapi.IsCode(err, "job_not_found") {
			err = nil
		}
		if !s.afterCall(key, a, err, failed, func(job *Job) { s.endRunLocked(job, "replaced") }) {
			return
		}
	}
	for {
		h := target()
		start.Agent = a.Agent
		var answer hostapi.StartResponse
		err := s.callLauncher(ctx, h, http.MethodPost, "/jobs", start, &answer)
		if jsonapi.IsCode(err, "capacity") && a.Pick && s.movePick(key, a, asked, append(tried, h.Hostname)) {
			tried = append(tried, h.Hostname)
			continue
		}
		var job Job
		if s.afterCall(key, a, err, failed, func(j *Job) {
			s.finishStartLocked(j, a, answer.Job)
			job = j.clone()
		}) {
			s.logger.Info("Dispatched an issue", "job", key.String(), "host", job.Host, "agent", job.Agent, "instance", job.InstanceID)
			ghCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			started(ghCtx, job)
			cancel()
		}
		return
	}
}

// afterCall takes the end of a call of a's start: done changes the job
// when the call went through, a launcher's refusal fails the job, and a
// call that got no answer leaves the start to the machine's next report.
// A start no longer the job's (the job was stopped) is stopped on the
// launcher. It reports whether the start goes on.
func (s *Service) afterCall(key hostapi.Key, a *startAttempt, err error, failed func(context.Context, Job), done func(*Job)) bool {
	s.mu.Lock()
	job := s.jobs[key.String()]
	if job == nil || s.attempts[key.String()] != a {
		h := s.hosts[a.Host]
		s.mu.Unlock()
		if h != nil && (err == nil || jsonapi.IsCode(err, "host_no_answer")) {
			s.logger.Info("Stopping a job stopped while it started", "job", key.String(), "host", a.Host)
			s.stopOnLauncher(*h, key.String(), false)
		}
		return false
	}
	switch {
	case err == nil:
		done(job)
		s.saveLocked()
		s.mu.Unlock()
		return true
	case jsonapi.IsCode(err, "host_no_answer") || s.ctx.Err() != nil:
		s.mu.Unlock()
		s.logger.Warn("A machine didn't answer a start; its next report says how it went", "job", key.String(), "host", a.Host, "error", err)
		return false
	}
	s.failStartLocked(job, a, err)
	failedJob := job.clone()
	s.mu.Unlock()
	s.logger.Warn("A start failed", "job", key.String(), "host", a.Host, "error", err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	failed(ctx, failedJob)
	return false
}

// movePick has a's job start on another machine than those in tried,
// which had no room, if one has. s.mu isn't held.
func (s *Service) movePick(key hostapi.Key, a *startAttempt, asked string, tried []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	job := s.jobs[key.String()]
	if job == nil || s.attempts[key.String()] != a {
		return false
	}
	h, err := s.pickHostLocked(key, asked, "", tried)
	if err != nil {
		return false
	}
	s.logger.Info("A machine had no room for a start; trying another", "job", key.String(), "full", a.Host, "host", h.Hostname)
	a.Host, a.Agent = h.Hostname, cmp.Or(asked, h.DefaultAgent)
	job.Host, job.Agent, job.UpdatedAt = a.Host, a.Agent, s.config.Now()
	s.saveLocked()
	return true
}

// finishStartLocked has job work on the AgentAPI its launcher started for
// a, as lj. s.mu is held.
func (s *Service) finishStartLocked(job *Job, a *startAttempt, lj hostapi.JobInfo) {
	now := s.config.Now()
	delete(s.attempts, job.Key)
	if run := job.current(); run != nil && run.Agent == a.Agent && a.Previous == "" {
		// A failed job's AgentAPI started again: the same run goes on, under
		// the new process's identity.
		run.InstanceID, run.ServerID, run.Missed = lj.InstanceID, lj.ServerID, true
	} else {
		s.endRunLocked(job, "replaced")
		job.Runs = append(job.Runs, Run{Round: job.Round, Agent: a.Agent, Host: a.Host, InstanceID: lj.InstanceID, ServerID: lj.ServerID, StartedAt: now})
	}
	job.Host, job.Agent, job.InstanceID = a.Host, a.Agent, lj.InstanceID
	job.DefaultBranch = lj.DefaultBranch
	job.State, job.Error, job.UpdatedAt = JobWorking, "", now
}

// failStartLocked leaves job failed with err, forgetting the delivery of
// its start: the workflow run again starts it again. s.mu is held.
func (s *Service) failStartLocked(job *Job, a *startAttempt, err error) {
	delete(s.attempts, job.Key)
	if a.DeliveryID != "" {
		delete(s.deliveries, a.DeliveryID)
	}
	s.endRunLocked(job, "failed")
	job.State, job.Error, job.UpdatedAt = JobFailed, err.Error(), s.config.Now()
}

func (s *Service) send(ctx context.Context, key hostapi.Key, req Request) (Response, error) {
	job := s.job(key.String())
	if job == nil {
		return Response{}, jsonapi.Errorf(http.StatusNotFound, "job_not_found", "no job works on %s", key)
	}
	if job.State.ended() {
		return Response{}, jsonapi.Errorf(http.StatusConflict, "job_ended", "the work on %s ended", key)
	}
	if job.State == JobStarting {
		return Response{}, jsonapi.Errorf(http.StatusConflict, "job_starting", "%s is starting on %s; send again once it works", key, job.Host)
	}
	if strings.TrimSpace(req.Message) == "" && len(req.Comments) == 0 {
		return Response{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "a send has a message or comments")
	}
	h, ok := s.hostByName(job.Host)
	if !ok {
		return Response{}, jsonapi.Errorf(http.StatusServiceUnavailable, "host_offline", "%s works on %s, which isn't online", key, job.Host)
	}
	content := render("review", promptData{
		Repo: key.Repo(), Issue: key.Issue, PRURL: job.PRURL,
		Author: cmp.Or(req.Author, "使用者"), ReviewState: req.ReviewState, Message: req.Message, Comments: req.Comments,
		Fence: newFence(),
	})
	var answer json.RawMessage
	if err := s.callLauncher(ctx, h, http.MethodPost, "/jobs/"+key.Slug()+"/message", hostapi.MessageRequest{Content: content, DispatchMode: req.DispatchMode}, &answer); err != nil {
		return Response{}, err
	}
	source := sourceOf(ctx, req)
	updated := s.update(key.String(), func(j *Job) {
		if j.State == JobReview {
			j.State = JobWorking
		}
		m := Message{At: s.config.Now(), Source: source, Agent: j.Agent, Text: strings.TrimSpace(req.Message), ReviewState: req.ReviewState, Comments: len(req.Comments)}
		if source != SourceHub {
			m.Author = req.Author
		}
		j.addMessage(m)
	})
	return Response{Job: updated}, nil
}

// fromHubKey marks a dispatch's context as a signed-in browser's.
type fromHubKey struct{}

// FromHub is ctx for a dispatch someone signed in to the hub sent.
func FromHub(ctx context.Context) context.Context {
	return context.WithValue(ctx, fromHubKey{}, true)
}

// sourceOf is where a send came from: the hub's page, else a review (it
// has a state) or an /agent comment, through the workflow.
func sourceOf(ctx context.Context, req Request) MessageSource {
	switch {
	case ctx.Value(fromHubKey{}) != nil:
		return SourceHub
	case req.ReviewState != "":
		return SourceReview
	default:
		return SourceComment
	}
}

func (s *Service) linkPR(key hostapi.Key, req Request) (Response, error) {
	if s.job(key.String()) == nil {
		return Response{}, jsonapi.Errorf(http.StatusNotFound, "job_not_found", "no job works on %s", key)
	}
	if err := checkPRURL(s.gh.Web, key.Repo(), req.PRURL); err != nil {
		// The hub's page links to it: only a pull request of the issue's
		// repository on GitHub goes there.
		s.logger.Warn("Refused a link_pr's pr_url", "job", key.String(), "pr_url", req.PRURL, "error", err)
		return Response{}, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "pr_url %q isn't a pull request of %s on %s: %v", req.PRURL, key.Repo(), s.gh.Web, err)
	}
	updated := s.update(key.String(), func(j *Job) {
		j.PRURL = req.PRURL
		if j.working() && j.State != JobStarting {
			j.State = JobReview
		}
	})
	return Response{Job: updated}, nil
}

func (s *Service) stop(ctx context.Context, key hostapi.Key) (Response, error) {
	job := s.job(key.String())
	if job == nil {
		return Response{}, jsonapi.Errorf(http.StatusNotFound, "job_not_found", "no job works on %s", key)
	}
	if job.State.ended() {
		return Response{Job: *job}, nil
	}
	state := JobDone
	s.mu.Lock()
	starting := s.running[key.String()] != nil
	s.mu.Unlock()
	if starting {
		// The launcher holds the job while it starts it: the start, once
		// it answers, stops it (afterCall).
	} else if h, ok := s.hostByName(job.Host); ok {
		if err := s.callLauncher(ctx, h, http.MethodDelete, "/jobs/"+key.Slug(), nil, nil); err != nil && !jsonapi.IsCode(err, "job_not_found") {
			return Response{}, err
		}
	} else {
		state = JobStopped
	}
	as, gh, err := s.repoClient(ctx, s.currentApp(), key.Repo())
	if err != nil {
		s.logger.Warn("Couldn't reach GitHub as the app to clean up a job", "job", key.String(), "error", err)
	}
	if gh {
		if err := as.DeleteBranch(ctx, key.Repo(), key.Branch()); err != nil {
			s.logger.Warn("Couldn't delete a job's branch", "job", key.String(), "error", err)
		}
	}
	updated := s.update(key.String(), func(j *Job) {
		delete(s.attempts, key.String())
		s.endRunLocked(j, "stopped")
		j.State = state
	})
	if gh {
		s.postCost(ctx, as, key, updated)
	}
	s.logger.Info("Stopped an issue's work", "job", key.String(), "state", state)
	return Response{Job: updated}, nil
}
