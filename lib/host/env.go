package host

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/procenv"
)

// gitEnv is the environment of git for key: the launcher's own git and,
// through jobEnv, the job's. With credentials, github.com goes through
// HTTPS and the launcher's credential helper only, SSH remotes included.
func (l *Launcher) gitEnv(key hostapi.Key, user *hostapi.GitUser, mode string) []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		// The GIT_CONFIG_COUNT entries of the environment the launcher runs
		// in; GIT_CONFIG_GLOBAL and the like stay.
		if name == "GIT_CONFIG_COUNT" || strings.HasPrefix(name, "GIT_CONFIG_KEY_") || strings.HasPrefix(name, "GIT_CONFIG_VALUE_") || name == EnvJob {
			return true
		}
		return user != nil && (strings.HasPrefix(name, "GIT_AUTHOR_") || strings.HasPrefix(name, "GIT_COMMITTER_"))
	})
	env = append(env, EnvJob+"="+key.Slug(), "GIT_TERMINAL_PROMPT=0")
	var config [][2]string
	if mode != "" {
		helper := "!" + shellQuote(l.config.AgentAPI) + " host git-credential --socket " + shellQuote(l.config.SocketPath())
		config = append(config,
			// An empty helper drops the ones configured before, such as a
			// stored personal token.
			[2]string{"credential.https://github.com.helper", ""},
			[2]string{"credential.https://github.com.helper", helper},
			// The helper gets the repository's path, and answers for the
			// job's repository alone.
			[2]string{"credential.https://github.com.useHttpPath", "true"},
			[2]string{"url.https://github.com/.insteadOf", "git@github.com:"},
			[2]string{"url.https://github.com/.insteadOf", "ssh://git@github.com/"},
		)
	}
	if user != nil {
		config = append(config, [2]string{"user.name", user.Name}, [2]string{"user.email", user.Email})
		env = append(env,
			"GIT_AUTHOR_NAME="+user.Name, "GIT_AUTHOR_EMAIL="+user.Email,
			"GIT_COMMITTER_NAME="+user.Name, "GIT_COMMITTER_EMAIL="+user.Email)
	}
	if len(config) > 0 {
		env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(config)))
		for i, kv := range config {
			env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
		}
	}
	return env
}

// jobEnv is the environment of job's AgentAPI: none of AgentAPI's
// variables of the shell the launcher runs in (a PID file of another
// AgentAPI would be overwritten) nor of an agent session, the job's API
// token, its git setup and gh's shim first on PATH.
func (l *Launcher) jobEnv(key hostapi.Key, user *hostapi.GitUser, mode string) []string {
	env := procenv.ForAgent(procenv.WithoutAgentAPI(l.gitEnv(key, user, mode)))
	env = append(env, EnvJob+"="+key.Slug(), "AGENTAPI_API_TOKEN="+l.instanceToken)
	if l.config.reportsToHub() {
		// The hub adds up each job's cost from its task events.
		env = append(env, "AGENTAPI_WEBHOOK_EVENTS="+strings.Join(withTaskEvents(l.config.HubEvents), " "))
	}
	if _, err := os.Stat(filepath.Join(l.config.jobFiles(key).bin(), "gh")); err == nil {
		for i, kv := range env {
			if path, ok := strings.CutPrefix(kv, "PATH="); ok {
				env[i] = "PATH=" + l.config.jobFiles(key).bin() + string(os.PathListSeparator) + path
			}
		}
	}
	return env
}

// writeGHShim puts a gh in the job's bin that runs the real one with the
// job's token, when there are credentials and gh is installed.
func (l *Launcher) writeGHShim(key hostapi.Key, mode string) error {
	bin := l.config.jobFiles(key).bin()
	_ = os.RemoveAll(bin)
	if mode == "" {
		return nil
	}
	gh, err := exec.LookPath("gh")
	if err != nil {
		return nil
	}
	if gh, err = filepath.Abs(gh); err != nil {
		return err
	}
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return err
	}
	script := "#!/bin/sh\n# Written by agentapi host: gh with this job's GitHub token.\n" +
		"token=$(" + shellQuote(l.config.AgentAPI) + " host gh-token --socket " + shellQuote(l.config.SocketPath()) + ") || exit 1\n" +
		"GH_TOKEN=\"$token\" exec " + shellQuote(gh) + " \"$@\"\n"
	return os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o700)
}

// token is the GitHub token of a job that runs here, or is being
// started, for its git and gh. caller is the process that asks, when the
// platform tells (0 when it doesn't): it must run in the job's AgentAPI,
// or be the launcher's own git while it starts the job, so an agent of
// another job can't take this one's token.
func (l *Launcher) token(ctx context.Context, key hostapi.Key, caller int) (hostapi.Token, error) {
	l.mu.Lock()
	var mode string
	owner := 0
	if job := l.store.get(key.String()); job != nil && job.State != hostapi.JobFailed && job.State != hostapi.JobStopping {
		mode, owner = job.Credentials, job.PID
	} else if r, ok := l.reserved[key.String()]; ok {
		mode, owner = r.mode, os.Getpid()
	} else {
		l.mu.Unlock()
		return hostapi.Token{}, jsonapi.Errorf(http.StatusNotFound, "job_not_found", "no job %s runs on this machine", key)
	}
	l.mu.Unlock()
	if caller != 0 && !descendsFrom(caller, owner) {
		return hostapi.Token{}, jsonapi.Errorf(http.StatusForbidden, "not_the_job", "process %d doesn't run in job %s", caller, key)
	}
	var creds Credentials
	switch mode {
	case hostapi.CredentialsHub:
		creds = l.hub
	case credentialsFile:
		creds = l.files
	default:
		return hostapi.Token{}, jsonapi.Errorf(http.StatusServiceUnavailable, "no_credentials", "job %s uses this machine's own GitHub credentials", key)
	}
	token, err := creds.Token(ctx, key)
	if err != nil {
		return hostapi.Token{}, jsonapi.Errorf(http.StatusBadGateway, "token_failed", "%v", err)
	}
	return token, nil
}

// withTaskEvents are the config file's webhook events with the task
// events and the instance events the hub needs.
func withTaskEvents(events []string) []string {
	if len(events) == 0 {
		events = []string{"instance.*"}
	}
	out := slices.Clone(events)
	for _, need := range []string{"instance.*", "task.*"} {
		if !slices.Contains(out, need) && !slices.Contains(out, "*") {
			out = append(out, need)
		}
	}
	return out
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
