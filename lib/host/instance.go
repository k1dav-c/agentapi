package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/jsonapi"
)

// freePort is the first port of the range no job uses or holds that this
// machine can listen on.
func (l *Launcher) freePort() (int, error) {
	l.mu.Lock()
	used := map[int]bool{}
	for _, job := range l.store.jobs {
		used[job.Port] = true
	}
	for _, r := range l.reserved {
		used[r.port] = true
	}
	l.mu.Unlock()
	for port := l.config.firstPort; port <= l.config.lastPort; port++ {
		if !used[port] && portFree(port) {
			return port, nil
		}
	}
	return 0, jsonapi.Errorf(http.StatusConflict, "no_port", "no port of %d-%d is free", l.config.firstPort, l.config.lastPort)
}

// portFree reports whether this machine can listen on port.
func portFree(port int) bool {
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// launch starts job's AgentAPI. l.mu is held.
func (l *Launcher) launch(job *Job) error {
	key := job.key()
	files := l.config.jobFiles(key)
	if err := os.MkdirAll(files.dir, 0o700); err != nil {
		return err
	}
	// The server refuses a PID file a running server wrote.
	_ = os.Remove(files.pidFile())
	command, ok := l.config.AgentCommands[job.Agent]
	if !ok {
		return fmt.Errorf("agent %q has no command", job.Agent)
	}
	args := []string{
		"server",
		"--port", strconv.Itoa(job.Port),
		"--type", job.Agent,
		"--name", key.String(),
		"--instance-id", job.InstanceID,
		"--state-db", files.stateDB(job.Run),
		"--pid-file", files.pidFile(),
	}
	if l.config.Path != "" {
		args = append(args, "--config", l.config.Path)
	}
	if job.Prompt != "" {
		args = append(args, "--initial-prompt", job.Prompt)
	}
	args = append(append(args, "--"), command...)
	logFile, err := os.OpenFile(files.log(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	cmd := exec.Command(l.config.AgentAPI, args...)
	cmd.Dir = job.Worktree
	cmd.Env = l.jobEnv(key, job.GitUser, job.Credentials)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	// A freshly started process has a new random identity until /status says
	// what it is; never carry the previous process's into this run.
	job.ServerID = ""
	if err := startDetached(cmd); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("start %s: %w", l.config.AgentAPI, err)
	}
	done := make(chan struct{})
	job.PID, job.done, job.since = cmd.Process.Pid, done, l.now()
	go func() {
		_ = cmd.Wait()
		_ = logFile.Close()
		close(done)
	}()
	return nil
}

// waitReady waits for job's AgentAPI to serve.
func (l *Launcher) waitReady(ctx context.Context, job *Job) error {
	l.mu.Lock()
	done := job.done
	l.mu.Unlock()
	deadline := time.NewTimer(readyTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		status, err := l.instanceStatus(ctx, job)
		if err == nil {
			switch status.Lifecycle {
			case instanceapi.LifecycleReady, instanceapi.LifecycleRunning:
				l.mu.Lock()
				job.State, job.Error, job.ServerID = hostapi.JobRunning, "", status.ServerID
				_ = l.saveLocked()
				l.mu.Unlock()
				return nil
			case instanceapi.LifecycleExited, instanceapi.LifecycleFailed:
				return fmt.Errorf("the agent %s: %s", status.Lifecycle, l.logTail(job))
			case instanceapi.LifecycleStarting, instanceapi.LifecycleRestarting:
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return fmt.Errorf("its AgentAPI exited: %s", l.logTail(job))
		case <-deadline.C:
			return fmt.Errorf("its AgentAPI didn't serve in %s: %s", readyTimeout, l.logTail(job))
		case <-tick.C:
		}
	}
}

// logTail is the end of job's AgentAPI log, for an error.
func (l *Launcher) logTail(job *Job) string {
	data, err := os.ReadFile(l.config.jobFiles(job.key()).log())
	if err != nil {
		return "no log"
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > 5 {
		lines = lines[len(lines)-5:]
	}
	return strings.Join(lines, " | ")
}

// instanceStatus is what the launcher needs of GET /status: the lifecycle,
// and the random identity that distinguishes this process from the previous
// one with the same instance ID.
type instanceStatus struct {
	Lifecycle instanceapi.LifecycleState `json:"lifecycle"`
	ServerID  string                     `json:"server_id"`
}

// instanceStatus returns what GET /status of job's AgentAPI says.
func (l *Launcher) instanceStatus(ctx context.Context, job *Job) (instanceStatus, error) {
	resp, err := l.instanceRequest(ctx, job, http.MethodGet, "/status", nil)
	if err != nil {
		return instanceStatus{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return instanceStatus{}, fmt.Errorf("GET /status: %s", resp.Status)
	}
	var status instanceStatus
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return instanceStatus{}, err
	}
	return status, nil
}

func (l *Launcher) instanceRequest(ctx context.Context, job *Job, method, path string, body []byte) (*http.Response, error) {
	l.mu.Lock()
	port := job.Port
	l.mu.Unlock()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:"+strconv.Itoa(port)+path, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+l.instanceToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return l.client.Do(req)
}

// Message sends a user message to the job's agent, returning its
// AgentAPI's answer.
func (l *Launcher) Message(ctx context.Context, key hostapi.Key, req hostapi.MessageRequest) (int, []byte, error) {
	if strings.TrimSpace(req.Content) == "" {
		return 0, nil, jsonapi.Errorf(http.StatusBadRequest, "bad_request", "content is empty")
	}
	l.mu.Lock()
	job := l.store.get(key.String())
	var state hostapi.JobState
	if job != nil {
		state = job.State
	}
	l.mu.Unlock()
	if job == nil {
		return 0, nil, jsonapi.Errorf(http.StatusNotFound, "job_not_found", "no job %s on this machine", key)
	}
	if state == hostapi.JobFailed || state == hostapi.JobStopping {
		return 0, nil, jsonapi.Errorf(http.StatusConflict, "job_not_running", "job %s is %s", key, state)
	}
	payload := map[string]string{"content": req.Content, "type": "user"}
	if req.DispatchMode != "" {
		payload["dispatch_mode"] = req.DispatchMode
	}
	body, _ := json.Marshal(payload)
	resp, err := l.instanceRequest(ctx, job, http.MethodPost, "/message", body)
	if err != nil {
		return 0, nil, jsonapi.Errorf(http.StatusBadGateway, "instance_unreachable", "job %s: %v", key, err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, answer, err
}
