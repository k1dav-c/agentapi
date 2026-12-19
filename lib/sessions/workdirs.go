package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/coder/agentapi/lib/agentlog"
	"github.com/coder/agentapi/lib/agentlog/codexlog"
)

// Workdirs finds the working directories an agent ran in on this machine
// from the logs it keeps in one home (Config.Home): the working directory
// each session's log records, so a Store of each reads them all. It reads
// the start of each log once, and a log that doesn't say yet again only
// once it grew. lib/host's scan of the machine's usage holds one per agent
// and home. It is safe for concurrent use.
type Workdirs struct {
	agent, home string
	src         source
	// metas keeps the first lines of Codex's logs, for the Stores of the
	// home too (Config.CodexMetas).
	metas *codexlog.Metas

	mu sync.Mutex
	// logs are what each log said: its directory, or the size it had when
	// it said none.
	logs map[string]logDir
}

// logDir is what the start of a log said of its working directory.
type logDir struct {
	cwd  string
	size int64
}

// NewWorkdirs returns the finder of the directories an agent of agentType
// ("claude", "codex" or "pi") ran in, from its logs in home: Claude Code's
// config directory, Codex's home, Pi's agent directory.
func NewWorkdirs(agentType, home string) (*Workdirs, error) {
	src, ok := sourceFor(agentType)
	if !ok {
		return nil, fmt.Errorf("no session history for agent %q", agentType)
	}
	return &Workdirs{agent: agentType, home: home, src: src, metas: &codexlog.Metas{}, logs: map[string]logDir{}}, nil
}

// LogsDir is where the agent keeps its session logs in home: Claude Code's
// projects, Codex's and Pi's sessions. Two homes whose LogsDir is one
// directory (an account that shares the default's logs, lib/accounts)
// hold the same logs.
func LogsDir(agentType, home string) string {
	if agentType == "claude" {
		return filepath.Join(home, "projects")
	}
	return filepath.Join(home, "sessions")
}

// Config is the Store Config of a directory List found: of its home, with
// the first lines of Codex's logs shared.
func (w *Workdirs) Config(config Config) Config {
	config.Home = w.home
	config.CodexMetas = w.metas
	return config
}

// List lists the working directories the logs record, as recorded, in
// order. A directory that no longer exists is listed too: its logs still
// count.
func (w *Workdirs) List() ([]string, error) {
	if w.src.threads {
		return w.codexDirs()
	}
	// Claude Code's and Pi's logs are in a directory per working
	// directory; Claude Code's subagents' in one per session below it.
	_, dirs, err := entriesIn(LogsDir(w.agent, w.home))
	if err != nil {
		return nil, err
	}
	var logs []string
	for _, dir := range dirs {
		files, err := logsIn(dir)
		if err != nil {
			continue
		}
		logs = append(logs, files...)
	}
	seen := map[string]bool{}
	cwds := []string{}
	listed := map[string]bool{}
	for _, path := range logs {
		listed[path] = true
		if cwd := w.cwdOf(path); cwd != "" && !seen[cwd] {
			seen[cwd] = true
			cwds = append(cwds, cwd)
		}
	}
	w.forget(listed)
	slices.Sort(cwds)
	return cwds, nil
}

// forget drops what was read of the logs no longer listed.
func (w *Workdirs) forget(listed map[string]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for path := range w.logs {
		if !listed[path] {
			delete(w.logs, path)
		}
	}
}

// cwdOf is the working directory the log at path records, "" when it
// records none (yet).
func (w *Workdirs) cwdOf(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	w.mu.Lock()
	known, ok := w.logs[path]
	w.mu.Unlock()
	if ok && (known.cwd != "" || known.size == info.Size()) {
		return known.cwd
	}
	cwd := w.readCWD(path)
	w.mu.Lock()
	w.logs[path] = logDir{cwd: cwd, size: info.Size()}
	w.mu.Unlock()
	return cwd
}

// readCWD reads the start of a session's log for the working directory
// it records: its header's (Pi), else its first line's that has one
// (Claude Code), as a Store identifies a log.
func (w *Workdirs) readCWD(path string) string {
	var cwd string
	headed, skipped, lines := false, 0, 0
	agentlog.ScanFile(path, func(line []byte) bool {
		lines++
		if !headed {
			if w.src.preamble != nil && skipped < w.src.maxPreamble && w.src.preamble(line) {
				skipped++
				return true
			}
			headed = true
			_, _, recorded, ok := w.src.header(line)
			if !ok {
				return false
			}
			if recorded != "" || !w.src.linesRecordCWD {
				cwd = recorded
				return false
			}
		}
		if recorded, ok := agentlog.StringField(line, "cwd"); ok && recorded != "" {
			cwd = recorded
			return false
		}
		return lines < maxIdentifyLines
	})
	return cwd
}

// codexDirs lists the working directories of Codex's threads but its
// subagents'.
func (w *Workdirs) codexDirs() ([]string, error) {
	root := LogsDir(w.agent, w.home)
	rollouts, err := codexlog.Rollouts(root)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var cwds []string
	for _, path := range rollouts {
		meta, err := w.metas.Get(path)
		if err != nil || meta.IsSubAgent() || meta.Payload.CWD == "" || seen[meta.Payload.CWD] {
			continue
		}
		seen[meta.Payload.CWD] = true
		cwds = append(cwds, meta.Payload.CWD)
	}
	slices.Sort(cwds)
	return cwds, nil
}
