package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/atomicfile"
	"github.com/coder/agentapi/lib/github"
)

// storedHost is a machine as dispatch.json keeps it: with its launcher's
// token and its jobs' AgentAPIs', which the hub never sends.
type storedHost struct {
	Host
	Token         string `json:"token"`
	InstanceToken string `json:"instance_token,omitempty"`
}

// stateFile is dispatch.json.
type stateFile struct {
	Version    int                      `json:"version"`
	Hosts      []storedHost             `json:"hosts"`
	Jobs       []*Job                   `json:"jobs"`
	Deliveries map[string]time.Time     `json:"deliveries"`
	Starts     map[string]*startAttempt `json:"starts,omitempty"`
}

// startAttempt is a start the hub asked a launcher for, or is about to,
// and hasn't heard the end of. Kept until it has, it lets the hub adopt a
// job the launcher reports though the hub lost the answer of its start
// (the call failed, the hub restarted), and stop one no start asked for.
type startAttempt struct {
	Host  string `json:"host"`
	Agent string `json:"agent"`
	// Previous is the agent of the run the start replaces, for the
	// takeover prompt; Switch has the hub stop that agent first, keeping
	// its worktree (an agent switch, not a failed job started again).
	Previous string `json:"previous,omitempty"`
	Switch   bool   `json:"switch,omitempty"`
	// Pick is a start on a machine the hub picked: another may take it if
	// the launcher has no room.
	Pick       bool      `json:"pick,omitempty"`
	DeliveryID string    `json:"delivery_id,omitempty"`
	At         time.Time `json:"at"`
}

const stateVersion = 1

// loadState reads dispatch.json at path; a missing one is none.
func (s *Service) loadState(path string) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		var file stateFile
		if err := json.Unmarshal(data, &file); err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		if file.Version != stateVersion {
			return fmt.Errorf("read %s: version %d, this hub reads %d", path, file.Version, stateVersion)
		}
		for _, h := range file.Hosts {
			host := h.Host
			host.Token, host.InstanceToken = h.Token, h.InstanceToken
			s.hosts[h.Hostname] = &host
		}
		for _, j := range file.Jobs {
			for i := range j.Runs {
				run := &j.Runs[i]
				// A hub before 5.5 kept only the events' cost, as the
				// run's.
				if run.Events == (Cost{}) && run.Seen == nil {
					run.Events = run.Cost
				}
				run.Cost = run.shown()
			}
			// The hub may have missed the cost of the tasks that ended
			// while it didn't run.
			if run := j.current(); run != nil {
				run.Missed = true
			}
			s.jobs[j.Key] = j
		}
		if file.Deliveries != nil {
			s.deliveries = file.Deliveries
		}
		for key, a := range file.Starts {
			if s.jobs[key] != nil && a != nil {
				s.attempts[key] = a
			}
		}
	}
	return nil
}

// LoadApp reads a GitHub App file; a missing one is none.
func LoadApp(path string) (*github.App, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var app github.App
	if err := json.Unmarshal(data, &app); err != nil {
		return nil, fmt.Errorf("read the GitHub App %s: %w", path, err)
	}
	if app.ID == 0 || app.PEM == "" {
		return nil, fmt.Errorf("the GitHub App %s has no app_id or pem", path)
	}
	return &app, nil
}

// pruneLocked drops the delivery IDs past deliveryTTL, the jobs that
// ended or failed more than keepJobs ago, and the starts of jobs gone,
// with a state file or without. s.mu is held.
func (s *Service) pruneLocked(now time.Time) {
	for id, at := range s.deliveries {
		if now.Sub(at) > deliveryTTL {
			delete(s.deliveries, id)
		}
	}
	for key, j := range s.jobs {
		if (j.State.ended() || j.State == JobFailed) && now.Sub(j.UpdatedAt) > keepJobs {
			delete(s.jobs, key)
		}
	}
	for key := range s.attempts {
		if s.jobs[key] == nil {
			delete(s.attempts, key)
		}
	}
}

// saveLocked has dispatch.json written with the state now, in the
// background. s.mu is held.
func (s *Service) saveLocked() {
	s.pruneLocked(s.config.Now())
	s.notifyLocked()
	if s.config.StatePath == "" {
		return
	}
	file := stateFile{Version: stateVersion, Deliveries: s.deliveries, Starts: s.attempts}
	for _, h := range s.hosts {
		file.Hosts = append(file.Hosts, storedHost{Host: *h, Token: h.Token, InstanceToken: h.InstanceToken})
	}
	for _, j := range s.jobs {
		file.Jobs = append(file.Jobs, j)
	}
	slices.SortFunc(file.Hosts, func(a, b storedHost) int { return strings.Compare(a.Hostname, b.Hostname) })
	slices.SortFunc(file.Jobs, func(a, b *Job) int { return strings.Compare(a.Key, b.Key) })
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		s.logger.Error("Couldn't keep the dispatch's machines and jobs", "error", err)
		return
	}
	s.pending = append(data, '\n')
	select {
	case s.nudge <- struct{}{}:
	default:
	}
}

func (s *Service) writeLoop() {
	defer close(s.stopped)
	retry := false
	for {
		if !retry {
			select {
			case <-s.nudge:
			case <-s.done:
				return
			}
		}
		delay := writeDelay
		if retry {
			// A failed snapshot, or one made while the last write ran, must be
			// tried again even without another state change.
			delay = writeRetryDelay
		}
		select {
		case <-time.After(delay):
		case <-s.done:
			// Close's final Flush tries the pending snapshot once. In particular,
			// a persistent write failure must not leave this retry path spinning
			// on a closed done channel instead of letting Close finish.
			return
		}
		s.Flush()
		s.mu.Lock()
		retry = s.pending != nil
		s.mu.Unlock()
	}
}

// writeStateFile durably replaces path with data.
func writeStateFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(path, ".dispatch-*", data)
}

// Flush writes the state file now, if a change waits. Only writeMu is held
// during I/O, so a newer snapshot can still be produced. A failure puts a
// lone snapshot back; a newer pending snapshot already includes the failed
// one's state and takes its place.
func (s *Service) Flush() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	data := s.pending
	s.pending = nil
	s.mu.Unlock()
	if data == nil {
		return
	}
	if err := s.writeState(s.config.StatePath, data); err != nil {
		s.mu.Lock()
		if s.pending == nil {
			s.pending = data
		}
		s.mu.Unlock()
		s.logger.Error("Couldn't keep the dispatch's machines and jobs", "file", s.config.StatePath, "error", err)
	}
}

// Close ends the starts on their way, which the launchers finish and the
// hub adopts when they report them, writes what waits and stops writing.
func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.cancel()
		s.mu.Unlock()
		s.starts.Wait()
		close(s.done)
		<-s.stopped
		s.Flush()
	})
}
