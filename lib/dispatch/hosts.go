package dispatch

import (
	"cmp"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// activeLocked is how many jobs h runs: those its launcher reported last,
// or those the hub started on it since, if more. s.mu is held.
func (s *Service) activeLocked(h *Host) int {
	n := 0
	for _, j := range s.jobs {
		if j.Host == h.Hostname && j.working() {
			n++
		}
	}
	reported := 0
	for _, j := range h.Jobs {
		if j.State != hostapi.JobFailed {
			reported++
		}
	}
	return max(n, reported)
}

func (s *Service) online(h *Host) bool {
	every := time.Duration(cmp.Or(h.HeartbeatSeconds, 60)) * time.Second
	return !h.Stopped && s.config.Now().Sub(h.LastSeen) < missedHeartbeats*every
}

// Hosts are the machines, with whether each is online.
func (s *Service) Hosts() []Host {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostsLocked()
}

func (s *Service) hostsLocked() []Host {
	out := make([]Host, 0, len(s.hosts))
	for _, h := range s.hosts {
		c := *h
		c.Online = s.online(h)
		c.Active = s.activeLocked(h)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Host) int { return strings.Compare(a.Hostname, b.Hostname) })
	return out
}

// Jobs are the jobs, the latest change first.
func (s *Service) Jobs() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.jobsLocked()
}

func (s *Service) jobsLocked() []Job {
	out := make([]Job, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, j.clone())
	}
	slices.SortFunc(out, func(a, b Job) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return out
}

// Board is the machines and the jobs at once, as the hub's stream sends
// them.
type Board struct {
	Jobs  []Job  `json:"jobs"`
	Hosts []Host `json:"hosts"`
}

// Board returns the machines and the jobs now.
func (s *Service) Board() Board {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markOnlineLocked()
	return Board{Jobs: s.jobsLocked(), Hosts: s.hostsLocked()}
}

// BoardJSON is Board marshalled, kept until the next change: the hub's
// browser streams send the same bytes, rather than each build and marshal
// the board for every change.
func (s *Service) BoardJSON() ([]byte, error) {
	s.mu.Lock()
	if s.board.data != nil && s.board.version == s.boardVersion {
		data := s.board.data
		s.mu.Unlock()
		return data, nil
	}
	s.markOnlineLocked()
	board, version := Board{Jobs: s.jobsLocked(), Hosts: s.hostsLocked()}, s.boardVersion
	s.mu.Unlock()
	data, err := json.Marshal(board)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.boardVersion == version {
		s.board.data, s.board.version = data, version
	}
	s.mu.Unlock()
	return data, nil
}

// Subscribe returns a channel that gets a value after the machines or the
// jobs change (read Board then), and cancel, which ends the subscription.
// Changes close together come as one: the channel holds one value.
func (s *Service) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

// notifyLocked tells the subscribers of a change. s.mu is held.
func (s *Service) notifyLocked() {
	s.boardVersion++
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// CheckOnline tells the subscribers when a machine went offline (or came
// back) without an event: its heartbeats stopped. The hub calls it on its
// own heartbeat.
func (s *Service) CheckOnline() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, h := range s.hosts {
		if s.online(h) != s.onlineSeen[name] {
			s.notifyLocked()
			return
		}
	}
}

// markOnlineLocked keeps whether each machine is online, as a Board said
// it. s.mu is held.
func (s *Service) markOnlineLocked() {
	clear(s.onlineSeen)
	for name, h := range s.hosts {
		s.onlineSeen[name] = s.online(h)
	}
}

// HostEvent takes a launcher's host.* event, signed with the hub's
// secret.
//
// The hub's secret is every machine's that joined, so it doesn't name one:
// a machine's name is pinned to the launcher's token it first came with
// (trust on first use), and an event with another token is refused, the
// machine online or not, whatever the event (host.stopped too). Otherwise
// a machine with the secret could take over another's name, and with it
// its jobs' GitHub tokens and the dispatches to it. A launcher that lost
// its token is admitted again once the machine is forgotten (ForgetHost).
func (s *Service) HostEvent(eventType string, data json.RawMessage) error {
	var d hostapi.HostEventData
	if err := json.Unmarshal(data, &d); err != nil || d.Hostname == "" || d.URL == "" {
		return errors.New("a host event names no hostname or URL")
	}
	if d.Token == "" {
		return errors.New("a host event has no launcher's token")
	}
	if err := checkLauncherURL(d.URL, s.config.AllowLoopback); err != nil {
		s.logger.Warn("Refused a host event with a URL the hub doesn't call", "host", d.Hostname, "url", d.URL, "event", eventType, "error", err)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.config.Now()
	h := s.hosts[d.Hostname]
	switch {
	case h == nil:
		s.logger.Info("A machine's launcher joined", "host", d.Hostname, "url", d.URL)
		h = &Host{Token: d.Token}
		s.hosts[d.Hostname] = h
	case h.Token == "":
		// Kept by a hub that didn't pin the token.
		h.Token = d.Token
	case !hmac.Equal([]byte(d.Token), []byte(h.Token)):
		s.logger.Warn("Refused a host event with another launcher's token than the machine's", "host", d.Hostname, "url", d.URL, "event", eventType)
		return fmt.Errorf("the machine %s has another launcher's token: forget the machine on the hub to admit this launcher", d.Hostname)
	}
	h.HostInfo = d.HostInfo
	if d.InstanceToken != "" {
		// A launcher older than the field leaves the one it had.
		h.InstanceToken = d.InstanceToken
	}
	h.HeartbeatSeconds = d.HeartbeatSeconds
	h.LastSeen = now
	h.Stopped = eventType == hostapi.EventHostStopped
	if !h.Stopped {
		s.reconcileLocked(h)
	}
	s.saveLocked()
	return nil
}

// InstanceToken is the API token of the AgentAPI instanceID at
// instanceURL when it runs a job, as the job's machine's launcher reported
// it; empty for any other AgentAPI. The instance's ID and URL come in
// events any machine with the hub's secret can sign, so the URL has to be
// on the launcher's own host, which its token pins: another machine
// claiming the job's ID doesn't get the token sent to it.
func (s *Service) InstanceToken(instanceID, instanceURL string) string {
	u, err := url.Parse(instanceURL)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.InstanceID != instanceID {
			continue
		}
		h := s.hosts[j.Host]
		if h == nil || h.InstanceToken == "" {
			return ""
		}
		if launcher, err := url.Parse(h.URL); err != nil || !strings.EqualFold(launcher.Hostname(), u.Hostname()) {
			return ""
		}
		return h.InstanceToken
	}
	return ""
}

// ForgetHost removes a machine and the launcher's token its name is
// pinned to, so a launcher with another token can join under the name. A
// machine online, or with jobs that work, isn't forgotten: stop its jobs
// first.
func (s *Service) ForgetHost(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[name]
	if h == nil {
		return jsonapi.Errorf(http.StatusNotFound, "host_not_found", "no machine %s", name)
	}
	if s.online(h) {
		return jsonapi.Errorf(http.StatusConflict, "host_online", "%s is online: stop its launcher first", name)
	}
	for _, j := range s.jobs {
		if j.Host == name && j.working() {
			return jsonapi.Errorf(http.StatusConflict, "host_busy", "%s works on %s: stop it first", name, j.Key)
		}
	}
	delete(s.hosts, name)
	delete(s.onlineSeen, name)
	s.logger.Info("Forgot a machine", "host", name)
	s.saveLocked()
	return nil
}

// ClearJobs forgets the jobs of keys that ended: done, or stopped and gone
// from their machine (one still there the hub stops again when it reports
// it). Their comments stay on GitHub; an issue started again later is a
// new job. It returns the keys it forgot.
func (s *Service) ClearJobs(keys []string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	cleared := []string{}
	for _, key := range keys {
		job := s.jobs[key]
		if job == nil || !job.State.ended() || s.running[key] != nil || s.attempts[key] != nil {
			continue
		}
		if h := s.hosts[job.Host]; h != nil && slices.ContainsFunc(h.Jobs, func(j hostapi.JobInfo) bool { return j.Key == key }) {
			continue
		}
		delete(s.jobs, key)
		cleared = append(cleared, key)
	}
	if len(cleared) > 0 {
		s.logger.Info("Cleared ended jobs", "jobs", len(cleared))
		s.saveLocked()
	}
	return cleared
}

// reconcileLocked compares the jobs of h the hub knows with those the
// launcher reports: one the launcher dropped while the hub was away ended,
// one it reports failed failed. A start the hub lost the answer of is
// adopted from the report, or failed if the launcher never had it; a job
// the launcher runs that no start of the hub asked for is stopped, its
// worktree kept. s.mu is held.
func (s *Service) reconcileLocked(h *Host) {
	reported := map[string]hostapi.JobInfo{}
	for _, j := range h.Jobs {
		reported[j.Key] = j
	}
	now := s.config.Now()
	// A run the hub started lately may be newer than the report, which the
	// launcher made before it.
	grace := 2 * time.Duration(cmp.Or(h.HeartbeatSeconds, 60)) * time.Second
	for key, a := range s.attempts {
		if a.Host != h.Hostname || s.running[key] != nil {
			continue
		}
		s.settleLocked(s.jobs[key], a, reported, now.Sub(a.At) > grace)
	}
	for key, lj := range reported {
		// A job being started there (no AgentAPI yet), or failed, holds
		// nothing the hub must free.
		if lj.InstanceID == "" || lj.State == hostapi.JobFailed || s.running[key] != nil {
			continue
		}
		if a := s.attempts[key]; a != nil && a.Host == h.Hostname {
			continue
		}
		if job := s.jobs[key]; job != nil && job.Host == h.Hostname && (job.working() || job.State == JobFailed || job.State == JobStopped) {
			continue
		}
		s.logger.Warn("A machine runs a job no start of the hub asked for; stopping it, keeping its worktree", "job", key, "host", h.Hostname)
		go s.stopOnLauncher(*h, key, true)
	}
	for _, job := range s.jobs {
		if run := job.current(); run != nil && now.Sub(run.StartedAt) < grace {
			continue
		}
		if job.Host != h.Hostname || job.State == JobDone {
			continue
		}
		lj, ok := reported[job.Key]
		if ok && lj.ServerID != "" {
			if run := job.current(); run != nil && run.InstanceID == lj.InstanceID {
				// A launcher can restart a job's AgentAPI without a hub start.
				// Its next report adopts that process for this logical run too.
				run.ServerID = lj.ServerID
			}
		}
		switch {
		case job.State == JobStopped:
			if ok {
				// Stopped while the machine was offline: stop it there now.
				go s.stopOnLauncher(*h, job.Key, false)
			} else {
				job.State, job.UpdatedAt = JobDone, now
			}
		case !ok && job.State != JobFailed && job.State != JobStarting:
			job.State, job.Error, job.UpdatedAt = JobFailed, "the machine no longer has the job", now
			s.endRunLocked(job, "failed")
		case ok && lj.State == hostapi.JobFailed && job.State != JobFailed:
			job.State, job.Error, job.UpdatedAt = JobFailed, lj.Error, now
		}
	}
}

// settleLocked ends the start a of job, which no goroutine of the hub
// waits for, from what its launcher reports: the job it started, or
// failed, or, once late, none. s.mu is held.
func (s *Service) settleLocked(job *Job, a *startAttempt, reported map[string]hostapi.JobInfo, late bool) {
	if job == nil {
		return
	}
	lj, ok := reported[job.Key]
	switch {
	case ok && lj.InstanceID == "":
		// The launcher is still at it (a clone).
	case ok && lj.Agent != a.Agent && a.Switch:
		// The old agent was never stopped: it goes on.
		delete(s.attempts, job.Key)
		job.State, job.Agent, job.Error = JobWorking, a.Previous, fmt.Sprintf("the switch to %s didn't finish; start it again", a.Agent)
		job.UpdatedAt = s.config.Now()
	case ok && lj.State == hostapi.JobFailed:
		s.failStartLocked(job, a, errors.New(lj.Error))
	case ok && lj.Agent == a.Agent:
		s.logger.Info("Adopted a job its machine started though the hub missed the answer", "job", job.Key, "host", a.Host)
		s.finishStartLocked(job, a, lj)
	case late:
		s.failStartLocked(job, a, fmt.Errorf("%s didn't start the job", a.Host))
	}
}

// stopOnLauncher stops key on h, keeping its worktree and state if keep.
func (s *Service) stopOnLauncher(h Host, key string, keep bool) {
	k, err := hostapi.ParseKey(key)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	path := "/jobs/" + k.Slug()
	if keep {
		path += "?keep_worktree=true&keep_state=true"
	}
	if err := s.callLauncher(ctx, h, http.MethodDelete, path, nil, nil); err != nil && !jsonapi.IsCode(err, "job_not_found") {
		s.logger.Warn("Couldn't stop a job on its machine", "job", key, "host", h.Hostname, "error", err)
	}
}

func (s *Service) hostByName(name string) (Host, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[name]
	if h == nil || !s.online(h) {
		return Host{}, false
	}
	return *h, true
}

func supports(h Host, agent string) bool {
	if agent == "" {
		return h.DefaultAgent != ""
	}
	return slices.Contains(h.Agents, agent)
}

// pickHostLocked is the machine to start key on, other than those in
// skip: the one asked for, else one online that runs the agent and has
// room, with the repository if one has, the fewest jobs first. The jobs
// starting count toward a machine's room: a pick and its job's start
// (reserveStart) under one hold of s.mu reserve the place. s.mu is held.
func (s *Service) pickHostLocked(key hostapi.Key, agent, want string, skip []string) (Host, error) {
	var hosts []Host
	for _, h := range s.hosts {
		if s.online(h) && !slices.Contains(skip, h.Hostname) {
			c := *h
			c.Active = s.activeLocked(h)
			hosts = append(hosts, c)
		}
	}
	slices.SortFunc(hosts, func(a, b Host) int {
		return cmp.Or(cmp.Compare(a.Active, b.Active), strings.Compare(a.Hostname, b.Hostname))
	})
	room := func(h Host) bool { return h.Active < h.MaxJobs }
	has := func(h Host) bool { return slices.Contains(h.Repos, key.Repo()) }
	if want != "" {
		i := slices.IndexFunc(hosts, func(h Host) bool { return h.Hostname == want })
		if i < 0 {
			return Host{}, jsonapi.Errorf(http.StatusServiceUnavailable, "host_offline", "the machine %s isn't online", want)
		}
		h := hosts[i]
		switch {
		case !supports(h, agent):
			return Host{}, jsonapi.Errorf(http.StatusUnprocessableEntity, "agent_unavailable", "%s doesn't run %q (it runs %v)", want, agent, h.Agents)
		case !has(h) && !h.Clone:
			return Host{}, jsonapi.Errorf(http.StatusUnprocessableEntity, "repo_missing", "%s has no clone of %s", want, key.Repo())
		case !room(h):
			return Host{}, jsonapi.Errorf(http.StatusConflict, "capacity", "%s runs %d jobs, its most", want, h.Active)
		}
		return h, nil
	}
	var cloners []Host
	for _, h := range hosts {
		if !supports(h, agent) || !room(h) {
			continue
		}
		if has(h) {
			return h, nil
		}
		if h.Clone {
			cloners = append(cloners, h)
		}
	}
	if len(cloners) > 0 {
		return cloners[0], nil
	}
	return Host{}, jsonapi.Errorf(http.StatusServiceUnavailable, "no_host", "no machine online runs %s for %s with room", cmp.Or(agent, "an agent"), key.Repo())
}
