package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/github"
	"github.com/coder/agentapi/lib/jsonstate"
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

// statePolicy is dispatch.json's: a hub doesn't start on a file that
// doesn't parse or is of another version, rather than lose its machines'
// tokens and its jobs.
var statePolicy = jsonstate.Options{Version: stateVersion, Program: "hub"}

// CheckState checks data, dispatch.json as named, as the dispatch would
// read it (statePolicy): for the hub's database, which imports the file of
// a hub before it only if it reads.
func CheckState(name string, data []byte) error {
	var file stateFile
	return jsonstate.Decode(name, data, &file, statePolicy)
}

// loadState takes data, dispatch.json as named (statePolicy); nil is
// none.
func (s *Service) loadState(name string, data []byte) error {
	if data == nil {
		return nil
	}
	var file stateFile
	if err := jsonstate.Decode(name, data, &file, statePolicy); err != nil {
		return err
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
	return parseApp(path, data)
}

// parseApp reads a GitHub App, named name.
func parseApp(name string, data []byte) (*github.App, error) {
	var app github.App
	if err := json.Unmarshal(data, &app); err != nil {
		return nil, fmt.Errorf("read the GitHub App %s: %w", name, err)
	}
	if app.ID == 0 || app.PEM == "" {
		return nil, fmt.Errorf("the GitHub App %s has no app_id or pem", name)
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

// saveLocked has dispatch.json written with the state, in the background.
// s.mu is held.
func (s *Service) saveLocked() {
	s.pruneLocked(s.config.Now())
	s.notifyLocked()
	if s.persist != nil {
		s.persist.Mark()
	}
}

// newWriter returns the writer of the state file, which gathers changes
// for interval.
func (s *Service) newWriter(interval time.Duration) *jsonstate.Writer {
	write := func(path string, data []byte) error { return s.writeState(path, data) }
	return jsonstate.NewWriter(s.config.StatePath, "the dispatch's machines and jobs", s.snapshot,
		jsonstate.WriterOptions{Interval: interval, Logger: s.logger, Write: write})
}

// snapshot is dispatch.json with the state now.
func (s *Service) snapshot() ([]byte, error) {
	s.mu.Lock()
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
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// Flush writes the state file now, if a change waits; a failure leaves it
// waiting.
func (s *Service) Flush() {
	if s.persist != nil {
		_ = s.persist.Flush()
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
		if s.persist != nil {
			_ = s.persist.Close()
		}
	})
}
