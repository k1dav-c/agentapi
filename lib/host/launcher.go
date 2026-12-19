package host

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/agentapi/internal/version"
	"github.com/coder/agentapi/lib/atomicfile"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/netaddr"
)

// Timings of the launcher.
const (
	// readyTimeout is how long a job's AgentAPI has to serve.
	readyTimeout = 60 * time.Second
	// stopTimeout is how long a job's AgentAPI has to stop before it is
	// killed.
	stopTimeout = 20 * time.Second
	// checkInterval is how often the launcher checks the jobs' AgentAPIs.
	checkInterval = 5 * time.Second
	// scanInterval is how often it looks for repositories again.
	scanInterval = 5 * time.Minute
	// restartWindow and maxRestarts: a job whose AgentAPI exited after
	// maxRestarts restarts in restartWindow is left failed.
	restartWindow = 30 * time.Minute
	maxRestarts   = 5
)

// restartDelays are the waits before a job's AgentAPI that exited starts
// again, by the restarts it had in restartWindow: one for each of the
// maxRestarts, about eight minutes in all before it fails.
var restartDelays = [maxRestarts]time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second, 2 * time.Minute, 5 * time.Minute}

// Launcher starts and stops the jobs of a machine.
type Launcher struct {
	config Config
	logger *slog.Logger
	// files is the token file's credentials, hub the hub's; each job uses
	// the ones it was started with (Job.Credentials).
	files         Credentials
	hub           *HubCredentials
	// secret is what the launcher signs with for the hub: the config
	// file's webhook-secret, read again when the file changes.
	secret *hubSecret
	runID         string
	hostToken     string
	instanceToken string
	hostname      string
	client        *http.Client
	// usageClient sends the usage reports, which take longer.
	usageClient *http.Client
	resolver      *netaddr.Resolver
	// locks serialize what changes a job ("job:<key>") and what changes a
	// clone ("repo:<owner/name>"): a slow clone holds up its repository's
	// jobs, not the machine's.
	locks keyLocks

	// mu guards the fields below and the jobs in store.
	mu    sync.Mutex
	store *store
	// saveDirty is whether the latest jobs.json write failed; check retries
	// it so a transition isn't left only in memory until another change.
	saveDirty bool
	repos     map[string]string
	// reserved are the jobs being started, before they are in the store:
	// they count toward max-jobs, hold their port, and their git gets a
	// token while it clones and fetches.
	reserved map[string]reservation
	now      func() time.Time
}

// reservation is a job being started.
type reservation struct {
	mode  string
	port  int
	agent string
}

// New reads the launcher's jobs and tokens, making the tokens it lacks.
func New(config Config, logger *slog.Logger) (*Launcher, error) {
	if !Supported {
		return nil, errUnsupportedPlatform
	}
	if err := os.MkdirAll(config.JobsDir(), 0o700); err != nil {
		return nil, err
	}
	s, err := loadStore(config.StateFile())
	if err != nil {
		return nil, err
	}
	hostToken, err := readOrMakeToken(config.TokenFile)
	if err != nil {
		return nil, err
	}
	instanceToken, err := readOrMakeToken(config.InstanceTokenFile)
	if err != nil {
		return nil, err
	}
	hostname, _ := os.Hostname()
	secret := &hubSecret{path: config.Path, value: config.HubSecret}
	if info, err := os.Stat(config.Path); err == nil {
		secret.modTime, secret.size = info.ModTime(), info.Size()
	}
	return &Launcher{
		config:        config,
		logger:        logger,
		files:         FileCredentials{Path: config.GitHubTokenFile},
		secret:        secret,
		hub:           &HubCredentials{URL: config.HubURL, Secret: config.HubSecret, SecretOf: secret.get, Hostname: hostname, HostToken: hostToken, Client: &http.Client{Timeout: 30 * time.Second}},
		runID:         randomID(),
		hostToken:     hostToken,
		instanceToken: instanceToken,
		hostname:      hostname,
		client:        &http.Client{Timeout: 10 * time.Second},
		usageClient:   &http.Client{Timeout: 2 * time.Minute},
		resolver:      &netaddr.Resolver{Logger: logger},
		store:         s,
		repos:         map[string]string{},
		reserved:      map[string]reservation{},
		now:           time.Now,
	}, nil
}

var errUnsupportedPlatform = errors.New("agentapi host runs on Linux and macOS")

// credentialsMode is where a job's git and gh get their token: the hub
// (CredentialsHub) when it asks and the launcher reports to one, else the
// token file if there is one, else none (the machine's own credentials).
func (l *Launcher) credentialsMode(asked string) string {
	switch {
	case asked == hostapi.CredentialsHub && l.hub.Available():
		return hostapi.CredentialsHub
	case l.files.Available():
		return credentialsFile
	default:
		return ""
	}
}

// credentialsFile, in Job.Credentials, is the token file's.
const credentialsFile = "file"

// readOrMakeToken reads the token in path, writing a new random one when
// the file is missing or empty.
func readOrMakeToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		if token := strings.TrimSpace(string(data)); token != "" {
			return token, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := atomicfile.Write(path, ".token-*", []byte(token+"\n")); err != nil {
		return "", err
	}
	return token, nil
}

// Run takes over the jobs the launcher kept, starting again the AgentAPIs
// that stopped, and checks them until ctx ends. The AgentAPIs keep running
// after it returns.
func (l *Launcher) Run(ctx context.Context) {
	l.rescan(ctx)
	l.takeOver()
	go l.reportLoop(ctx)
	if l.config.ReportsUsage() {
		go l.newUsageReporter().run(ctx)
	}
	check := time.NewTicker(checkInterval)
	defer check.Stop()
	scan := time.NewTicker(scanInterval)
	defer scan.Stop()
	for {
		l.check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-scan.C:
			l.rescan(ctx)
		case <-check.C:
		}
	}
}

// takeOver adopts the AgentAPIs of the jobs kept that still run and starts
// the others again. It runs before the launcher serves.
func (l *Launcher) takeOver() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, job := range l.store.jobs {
		switch job.State {
		case hostapi.JobFailed:
			continue
		case hostapi.JobStopping:
			// The launcher stopped while it stopped the job: its AgentAPI
			// mustn't go on unwatched.
			if alive(job.PID, job.InstanceID) {
				kill(job.PID)
			}
			l.fail(job, errors.New("the launcher stopped while it stopped the job; stop it again"))
			continue
		case hostapi.JobStarting, hostapi.JobRunning, hostapi.JobRestarting:
		}
		if alive(job.PID, job.InstanceID) {
			l.logger.Info("Took over a job", "job", job.Key, "pid", job.PID, "port", job.Port)
			job.State, job.since = hostapi.JobStarting, l.now()
			continue
		}
		if !job.RestartAt.IsZero() {
			// Waiting to start again after it exited: check does.
			continue
		}
		l.logger.Info("Starting a job's AgentAPI again", "job", job.Key)
		if err := l.launch(job); err != nil {
			l.fail(job, err)
		}
	}
	_ = l.saveLocked()
}

// check moves the jobs whose AgentAPI serves to running, fails those that
// don't serve in time, and starts again those whose AgentAPI exited. A job
// someone starts or stops now is left to them.
func (l *Launcher) check(ctx context.Context) {
	l.mu.Lock()
	if l.saveDirty {
		_ = l.saveLocked()
	}
	jobs := slices.Clone(l.store.jobs)
	l.mu.Unlock()
	for _, job := range jobs {
		unlock, ok := l.locks.tryLock("job:" + job.Key)
		if !ok {
			continue
		}
		l.checkJob(ctx, job)
		unlock()
	}
}

func (l *Launcher) checkJob(ctx context.Context, job *Job) {
	l.mu.Lock()
	state, pid, marker, since := job.State, job.PID, job.InstanceID, job.since
	l.mu.Unlock()
	if state == hostapi.JobFailed || state == hostapi.JobStopping {
		return
	}
	if !alive(pid, marker) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.relaunchLocked(job)
		_ = l.saveLocked()
		return
	}
	if state != hostapi.JobStarting && state != hostapi.JobRestarting {
		return
	}
	status, err := l.instanceStatus(ctx, job)
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case err == nil && (status.Lifecycle == instanceapi.LifecycleReady || status.Lifecycle == instanceapi.LifecycleRunning):
		job.State, job.Error, job.ServerID = hostapi.JobRunning, "", status.ServerID
	case l.now().Sub(since) > readyTimeout:
		// Alive, but not serving: a PID taken by another process, or an
		// AgentAPI that hangs. Stopped, it is started again by the next
		// check, up to maxRestarts.
		l.logger.Warn("A job's AgentAPI didn't serve in time; stopping it", "job", job.Key, "pid", pid)
		kill(pid)
		job.since = l.now()
	default:
		return
	}
	_ = l.saveLocked()
}

// relaunchLocked starts job's AgentAPI, which exited, again: once it
// waited restartDelays for the restarts it had lately, and unless it had
// maxRestarts already, when it leaves the job failed. The restarts are
// kept in jobs.json, so a launcher restarted counts them on. l.mu is held.
func (l *Launcher) relaunchLocked(job *Job) {
	now := l.now()
	job.Restarts = slices.DeleteFunc(job.Restarts, func(t time.Time) bool { return now.Sub(t) > restartWindow })
	if job.RestartAt.IsZero() {
		// It just exited.
		if len(job.Restarts) >= maxRestarts {
			l.fail(job, fmt.Errorf("its AgentAPI exited %d times in %s; see %s", len(job.Restarts)+1, restartWindow, l.config.jobFiles(job.key()).log()))
			return
		}
		delay := restartDelays[len(job.Restarts)]
		job.State, job.RestartAt = hostapi.JobRestarting, now.Add(delay)
		l.logger.Warn("A job's AgentAPI exited; starting it again after a while", "job", job.Key, "pid", job.PID, "delay", delay)
		return
	}
	// The check that set RestartAt comes again a delay later, a moment
	// early: a tick's slack keeps it from waiting one more check.
	if now.Add(100 * time.Millisecond).Before(job.RestartAt) {
		return
	}
	job.RestartAt = time.Time{}
	job.Restarts = append(job.Restarts, now)
	l.logger.Info("Starting a job's AgentAPI again", "job", job.Key, "restart", len(job.Restarts))
	if err := l.launch(job); err != nil {
		l.fail(job, err)
		return
	}
	job.State = hostapi.JobRestarting
}

// fail leaves job failed with err. l.mu is held.
func (l *Launcher) fail(job *Job, err error) {
	l.logger.Error("A job failed", "job", job.Key, "error", err)
	job.State, job.Error = hostapi.JobFailed, err.Error()
}

// saveLocked persists the current jobs, marking a failed write for check to
// retry. l.mu is held. Only a start needs the error, to stop a child it
// couldn't record; elsewhere the retry is enough, and callers ignore it.
func (l *Launcher) saveLocked() error {
	err := l.store.save()
	l.saveDirty = err != nil
	if err != nil {
		l.logger.Error("Couldn't write the launcher's jobs", "path", l.store.path, "error", err)
	}
	return err
}

func (l *Launcher) rescan(ctx context.Context) {
	repos := ScanRepos(ctx, l.config.Scan, l.config.Workdir)
	l.mu.Lock()
	l.repos = repos
	l.mu.Unlock()
}

// gitTimeout bounds the clone or fetch and the worktree of a start: what
// hostapi.StartTimeout leaves for them before readyTimeout.
const gitTimeout = hostapi.StartTimeout - readyTimeout

// Start starts the job of req.Issue: the worktree on its branch, then its
// AgentAPI. A job that runs already with the same agent is returned as it
// is (created false). A failed one is started again, with req's agent:
// another agent is a new run in the same worktree.
//
// The start goes on when ctx ends (the hub's request timed out, or the
// hub went away), bounded by its own timeouts (hostapi.StartTimeout): a clone cut
// short would leave half a repository, and an AgentAPI killed as it starts
// a job the hub may yet adopt from the launcher's next report.
func (l *Launcher) Start(ctx context.Context, req hostapi.StartRequest) (hostapi.JobInfo, bool, error) {
	ctx = context.WithoutCancel(ctx)
	owner, name, err := hostapi.ParseRepo(req.Repo)
	if err != nil {
		return hostapi.JobInfo{}, false, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "%v", err)
	}
	if req.Issue <= 0 {
		return hostapi.JobInfo{}, false, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "issue is a positive number")
	}
	key := hostapi.Key{Owner: owner, Name: name, Issue: req.Issue}
	agent := cmp.Or(req.Agent, l.config.Agent)
	if !slices.Contains(l.config.Agents, agent) {
		return hostapi.JobInfo{}, false, jsonapi.Errorf(http.StatusUnprocessableEntity, "agent_unavailable", "this machine doesn't run %q (it runs %v)", agent, l.config.Agents)
	}
	defer l.locks.lock("job:" + key.String())()

	l.mu.Lock()
	existing := l.store.get(key.String())
	l.mu.Unlock()
	if existing != nil {
		return l.restart(ctx, existing, agent, req)
	}

	mode := l.credentialsMode(req.Credentials)
	port, release, err := l.reserve(key, mode, agent)
	if err != nil {
		return hostapi.JobInfo{}, false, err
	}
	defer release()
	gitCtx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	repoDir, worktree, base, err := l.prepare(gitCtx, key, req, mode)
	if err != nil {
		return hostapi.JobInfo{}, false, err
	}
	files := l.config.jobFiles(key)
	if err := os.MkdirAll(files.dir, 0o700); err != nil {
		return hostapi.JobInfo{}, false, err
	}
	job := &Job{
		Key:           key.String(),
		Agent:         agent,
		Run:           files.nextRun(),
		Port:          port,
		InstanceID:    l.hostname + "~" + key.Slug(),
		Repo:          repoDir,
		Worktree:      worktree,
		Branch:        key.Branch(),
		DefaultBranch: base,
		State:         hostapi.JobStarting,
		StartedAt:     l.now(),
		Prompt:        req.Prompt,
		GitUser:       req.GitUser,
		Credentials:   mode,
	}
	if err := l.writeGHShim(key, mode); err != nil {
		return hostapi.JobInfo{}, false, err
	}
	l.mu.Lock()
	l.store.put(job)
	err = l.launch(job)
	if err == nil {
		// A live child whose PID was never saved would be untracked after a
		// launcher restart. Treat this like any other start failure and stop
		// it in failStart; a successful retry there keeps the failed record.
		err = l.saveLocked()
	} else {
		_ = l.saveLocked()
	}
	l.mu.Unlock()
	if err == nil {
		err = l.waitReady(ctx, job)
	}
	if err != nil {
		return l.failStart(job, err)
	}
	l.logger.Info("Started a job", "job", job.Key, "agent", agent, "port", port, "worktree", worktree)
	return l.info(job), true, nil
}

// restart answers a start of a job the launcher has: the one that runs, or
// a failed one started again. l.locks holds the job.
func (l *Launcher) restart(ctx context.Context, job *Job, agent string, req hostapi.StartRequest) (hostapi.JobInfo, bool, error) {
	l.mu.Lock()
	state, current := job.State, job.Agent
	l.mu.Unlock()
	if state != hostapi.JobFailed {
		if current != agent {
			return hostapi.JobInfo{}, false, jsonapi.Errorf(http.StatusConflict, "job_active",
				"%s runs %s here; stop it, keeping the worktree, to switch to %s", job.Key, current, agent)
		}
		return l.info(job), false, nil
	}
	l.mu.Lock()
	if l.activeLocked() >= l.config.MaxJobs {
		n := l.activeLocked()
		l.mu.Unlock()
		return hostapi.JobInfo{}, false, jsonapi.Errorf(http.StatusConflict, "capacity", "this machine runs %d jobs, its most", n)
	}
	// An AgentAPI the launcher lost track of mustn't hold the port.
	if alive(job.PID, job.InstanceID) {
		kill(job.PID)
	}
	l.mu.Unlock()
	port := job.Port
	if !portFree(port) {
		var err error
		if port, err = l.freePort(); err != nil {
			return hostapi.JobInfo{}, false, err
		}
	}
	mode := l.credentialsMode(req.Credentials)
	if err := l.writeGHShim(job.key(), mode); err != nil {
		return hostapi.JobInfo{}, false, err
	}
	l.mu.Lock()
	job.Port, job.Restarts, job.RestartAt, job.Error = port, nil, time.Time{}, ""
	job.Credentials = mode
	if req.GitUser != nil {
		job.GitUser = req.GitUser
	}
	if agent != job.Agent {
		// Another agent: a run of its own, with its first message.
		job.Agent, job.Run, job.Prompt = agent, l.config.jobFiles(job.key()).nextRun(), req.Prompt
	}
	job.State, job.since = hostapi.JobStarting, l.now()
	err := l.launch(job)
	if err == nil {
		err = l.saveLocked()
	} else {
		_ = l.saveLocked()
	}
	l.mu.Unlock()
	if err == nil {
		err = l.waitReady(ctx, job)
	}
	if err != nil {
		return l.failStart(job, err)
	}
	l.logger.Info("Started a failed job again", "job", job.Key, "agent", agent, "port", port)
	return l.info(job), false, nil
}

// activeLocked is how many jobs run or are being started. l.mu is held.
func (l *Launcher) activeLocked() int {
	n := len(l.reserved)
	for _, job := range l.store.jobs {
		if job.State != hostapi.JobFailed {
			n++
		}
	}
	return n
}

// reserve holds a place and a port for key while it is prepared, and lets
// its git get a token; release lets them go.
func (l *Launcher) reserve(key hostapi.Key, mode, agent string) (port int, release func(), err error) {
	l.mu.Lock()
	if n := l.activeLocked(); n >= l.config.MaxJobs {
		l.mu.Unlock()
		return 0, nil, jsonapi.Errorf(http.StatusConflict, "capacity", "this machine runs %d jobs, its most", n)
	}
	l.reserved[key.String()] = reservation{mode: mode, agent: agent}
	l.mu.Unlock()
	release = func() {
		l.mu.Lock()
		delete(l.reserved, key.String())
		l.mu.Unlock()
	}
	if port, err = l.freePort(); err != nil {
		release()
		return 0, nil, err
	}
	l.mu.Lock()
	l.reserved[key.String()] = reservation{mode: mode, port: port, agent: agent}
	l.mu.Unlock()
	return port, release, nil
}

// prepare gets key's repository up to date and its worktree on the job's
// branch, one job of a repository at a time.
func (l *Launcher) prepare(ctx context.Context, key hostapi.Key, req hostapi.StartRequest, mode string) (repoDir, worktree, base string, err error) {
	defer l.locks.lock("repo:" + key.Repo())()
	repoDir, err = l.repoDir(ctx, key, mode)
	if err != nil {
		return "", "", "", err
	}
	env := l.gitEnv(key, req.GitUser, mode)
	if _, err := git(ctx, repoDir, env, "fetch", "--quiet", "origin"); err != nil {
		return "", "", "", jsonapi.Errorf(http.StatusBadGateway, "git_failed", "%v", err)
	}
	base = cmp.Or(req.DefaultBranch, defaultBranch(ctx, repoDir))
	worktree = filepath.Join(repoDir+worktreesSuffix, strconv.Itoa(key.Issue))
	if err := ensureWorktree(ctx, repoDir, worktree, key.Branch(), base, env); err != nil {
		return "", "", "", err
	}
	return repoDir, worktree, base, nil
}

func (l *Launcher) failStart(job *Job, err error) (hostapi.JobInfo, bool, error) {
	l.mu.Lock()
	if alive(job.PID, job.InstanceID) {
		kill(job.PID)
	}
	l.fail(job, err)
	_ = l.saveLocked()
	l.mu.Unlock()
	return hostapi.JobInfo{}, false, jsonapi.Errorf(http.StatusInternalServerError, "start_failed", "start %s: %v", job.Key, err)
}

func (l *Launcher) info(job *Job) hostapi.JobInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return job.info()
}

// StopOptions are DELETE /jobs/{key}'s.
type StopOptions struct {
	// KeepWorktree keeps the worktree and the branch, to switch agents.
	KeepWorktree bool
	// KeepState keeps the job's state databases.
	KeepState bool
}

// Stop stops the job's AgentAPI and removes what the job left.
func (l *Launcher) Stop(ctx context.Context, key hostapi.Key, opts StopOptions) error {
	defer l.locks.lock("job:" + key.String())()
	l.mu.Lock()
	job := l.store.get(key.String())
	if job == nil {
		l.mu.Unlock()
		return jsonapi.Errorf(http.StatusNotFound, "job_not_found", "no job %s on this machine", key)
	}
	job.State = hostapi.JobStopping
	pid, marker := job.PID, job.InstanceID
	repo, worktree, branch := job.Repo, job.Worktree, job.Branch
	_ = l.saveLocked()
	l.mu.Unlock()

	l.stopProcess(key, pid, marker)
	var errs []error
	if !opts.KeepWorktree {
		errs = l.removeWorktree(ctx, key, repo, worktree, branch)
	}
	files := l.config.jobFiles(key)
	if opts.KeepState {
		_ = os.RemoveAll(files.bin())
		_ = os.Remove(files.pidFile())
	} else if err := os.RemoveAll(files.dir); err != nil {
		errs = append(errs, err)
	}
	l.mu.Lock()
	l.store.remove(key.String())
	_ = l.saveLocked()
	l.mu.Unlock()
	l.logger.Info("Stopped a job", "job", key.String(), "kept_worktree", opts.KeepWorktree, "kept_state", opts.KeepState)
	if err := errors.Join(errs...); err != nil {
		return jsonapi.Errorf(http.StatusInternalServerError, "cleanup_failed", "stopped %s, but: %v", key, err)
	}
	return nil
}

// stopProcess stops a job's AgentAPI, pid if marker still names it: it
// asks, then kills it after stopTimeout.
func (l *Launcher) stopProcess(key hostapi.Key, pid int, marker string) {
	if !alive(pid, marker) {
		return
	}
	if err := terminate(pid); err != nil {
		l.logger.Warn("Couldn't stop a job's AgentAPI", "job", key.String(), "pid", pid, "error", err)
	}
	deadline := l.now().Add(stopTimeout)
	for alive(pid, marker) && l.now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	if alive(pid, marker) {
		l.logger.Warn("A job's AgentAPI didn't stop; killing it", "job", key.String(), "pid", pid)
		kill(pid)
	}
}

// Jobs are the launcher's jobs, with those being prepared (a clone, a
// fetch) as starting, without an AgentAPI yet: the hub waits for a start
// it lost the answer of while the launcher reports it.
func (l *Launcher) Jobs() []hostapi.JobInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]hostapi.JobInfo, 0, len(l.store.jobs)+len(l.reserved))
	for _, job := range l.store.jobs {
		out = append(out, job.info())
	}
	for _, key := range slices.Sorted(maps.Keys(l.reserved)) {
		if l.store.get(key) == nil {
			out = append(out, hostapi.JobInfo{Key: key, Agent: l.reserved[key].agent, State: hostapi.JobStarting})
		}
	}
	return out
}

// Info is what the launcher tells the hub of the machine.
func (l *Launcher) Info(ctx context.Context) hostapi.HostInfo {
	l.mu.Lock()
	repos := slices.Sorted(maps.Keys(l.repos))
	l.mu.Unlock()
	jobs := l.Jobs()
	return hostapi.HostInfo{
		Hostname:             l.hostname,
		URL:                  l.PublicURL(ctx),
		AgentAPIVersion:      version.Version,
		Repos:                repos,
		Agents:               l.config.Agents,
		DefaultAgent:         l.config.Agent,
		MaxJobs:              l.config.MaxJobs,
		Clone:                l.config.CloneMissing(),
		CredentialsAvailable: l.files.Available(),
		HubCredentials:       l.hub.Available(),
		Jobs:                 jobs,
	}
}

// PublicURL is the URL the hub reaches the launcher at.
func (l *Launcher) PublicURL(ctx context.Context) string {
	u := l.config.PublicURL
	if u == "" {
		u = "http://{hostname}:{port}"
		if l.config.HubURL != "" {
			u = "http://{ip}:{port}"
		}
	}
	u = instanceapi.ExpandPlaceholders(u, l.config.Port)
	if instanceapi.HasIP(u) {
		ip, err := l.resolver.ResolveContext(ctx, netaddr.Target(l.config.HubURL))
		if err != nil || ip == "" {
			ip = l.hostname
		}
		u = instanceapi.ExpandIP(u, ip)
	}
	return u
}
