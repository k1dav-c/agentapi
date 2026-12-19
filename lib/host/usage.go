package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/accounts"
	"github.com/coder/agentapi/lib/agenthome"
	"github.com/coder/agentapi/lib/agentlog"
	"github.com/coder/agentapi/lib/hostapi"
	"github.com/coder/agentapi/lib/jsonapi"
	"github.com/coder/agentapi/lib/providerlog"
	"github.com/coder/agentapi/lib/sessions"
)

// The launcher's usage report: every few minutes, it reads the session
// logs of Claude Code, Codex and Pi on its machine (their default homes
// and each account's, lib/accounts), sessions run outside Tendyard
// included, and sends the hub what each spend scope spent: the scope a
// Tendyard instance of the agent in the directory reports too, so the hub
// counts it once. Only figures and the directory's name go: no prompt,
// title, file or path.

const (
	// usageInterval is how often the launcher reports the machine's
	// usage.
	usageInterval = 5 * time.Minute
	// usageBatch and usageDaysBatch are how many scopes one report holds,
	// with their hours or with their days.
	usageBatch     = 50
	usageDaysBatch = 10
	// usageDays bounds the days a backfill goes back.
	usageDays = 3660
	// maxUsageStores bounds the directories the launcher reads the logs
	// of.
	maxUsageStores = 2000
)

// agentHome is a place an agent keeps its logs in.
type agentHome struct {
	agent, home string
}

// usageReporter reads the machine's session logs and reports what they
// spent to the hub. Its run is the only one to use it.
type usageReporter struct {
	// post sends a report to the hub and decodes its answer.
	post func(ctx context.Context, report hostapi.UsageReport) (hostapi.UsageReportResponse, error)
	// homes lists where the agents keep their logs.
	homes   func() []agentHome
	machine string
	ledger  *providerlog.Ledger
	logger  *slog.Logger
	now     func() time.Time

	workdirs map[agentHome]*sessions.Workdirs
	stores   map[string]*sessions.Store
	// introduced says the hub got every scope of this run once, those
	// without recent calls included, and asked for their days.
	introduced bool
	failing    bool
}

// newUsageReporter is the launcher's usage reporter.
func (l *Launcher) newUsageReporter() *usageReporter {
	root := accounts.Root(l.config.Path)
	return &usageReporter{
		post:     l.postUsage,
		homes:    func() []agentHome { return machineHomes(root) },
		machine:  l.hostname,
		ledger:   providerlog.Open(filepath.Join(l.config.Dir, providerlog.FileName), providerlog.Options{}),
		logger:   l.logger,
		now:      time.Now,
		workdirs: map[agentHome]*sessions.Workdirs{},
		stores:   map[string]*sessions.Store{},
	}
}

// machineHomes lists where the agents keep their logs on this machine:
// each agent's own home and its accounts' (under root), each place of
// logs once: an account that shares the default's logs (lib/accounts)
// isn't read twice.
func machineHomes(root string) []agentHome {
	var homes []agentHome
	seen := map[string]bool{}
	add := func(agent, home string) {
		logs := agentlog.RealPath(sessions.LogsDir(agent, home))
		if seen[logs] {
			return
		}
		seen[logs] = true
		homes = append(homes, agentHome{agent: agent, home: home})
	}
	for _, agent := range []accounts.Agent{accounts.Claude, accounts.Codex} {
		list, err := accounts.Store{Root: root, Agent: agent}.List()
		if err != nil {
			continue
		}
		for _, a := range list {
			add(string(agent), a.Dir)
		}
	}
	if dir, err := agenthome.PiAgentDir(); err == nil {
		add("pi", dir)
	}
	return homes
}

// scopeUsage is a scope found, with what it spent.
type scopeUsage struct {
	report hostapi.UsageScope
	cost   sessions.SessionCost
}

// scan reads every log of the machine's agents and returns each scope's
// figures at now.
func (r *usageReporter) scan(now time.Time) []scopeUsage {
	var found []scopeUsage
	seen := map[string]bool{}
	for _, h := range r.homes() {
		w, ok := r.workdirs[h]
		if !ok {
			var err error
			if w, err = sessions.NewWorkdirs(h.agent, h.home); err != nil {
				continue
			}
			r.workdirs[h] = w
		}
		dirs, err := w.List()
		if err != nil {
			r.logger.Debug("Couldn't list an agent's session logs", "agent", h.agent, "home", h.home, "error", err)
			continue
		}
		for _, dir := range dirs {
			key := h.agent + "\n" + h.home + "\n" + dir
			store, ok := r.stores[key]
			if !ok {
				if len(r.stores) >= maxUsageStores {
					continue
				}
				store, err = sessions.New(h.agent, dir, w.Config(sessions.Config{Logger: r.logger, Providers: r.ledger}))
				if err != nil {
					continue
				}
				r.stores[key] = store
			}
			scope := store.SpendScope()
			if seen[scope] {
				// Another path to the same directory.
				continue
			}
			seen[scope] = true
			costs, err := store.Costs()
			if err != nil {
				r.logger.Debug("Couldn't read what a directory's sessions spent", "agent", h.agent, "error", err)
				continue
			}
			spend := sessions.SpendOf(costs.Total, now, hostapi.UsageHours)
			found = append(found, scopeUsage{cost: costs.Total, report: hostapi.UsageScope{
				Scope: scope, Agent: h.agent, Directory: filepath.Base(store.Dir()),
				DayUSD: spend.DayUSD, WeekUSD: spend.WeekUSD, DayTokens: *spend.DayTokens, WeekTokens: *spend.WeekTokens,
				Hours: spend.Hours,
			}})
		}
	}
	return found
}

// report scans the machine and reports it: the scopes with calls this
// week, or all of them the first time, then the days of those the hub
// asks for.
func (r *usageReporter) report(ctx context.Context) error {
	now := r.now()
	found := r.scan(now)
	byScope := map[string]scopeUsage{}
	var send []hostapi.UsageScope
	for _, s := range found {
		byScope[s.report.Scope] = s
		if !r.introduced || s.report.WeekUSD > 0 || s.report.WeekTokens.Total > 0 || len(s.report.Hours) > 0 {
			send = append(send, s.report)
		}
	}
	var backfill []hostapi.UsageBackfill
	for batch := range chunks(send, usageBatch) {
		resp, err := r.post(ctx, hostapi.UsageReport{Machine: r.machine, Scopes: batch})
		if err != nil {
			return err
		}
		backfill = append(backfill, resp.Backfill...)
	}
	var days []hostapi.UsageScope
	for _, b := range backfill {
		s, ok := byScope[b.Scope]
		if !ok {
			continue
		}
		withDays := s.report
		var from time.Time
		if b.From != nil {
			from = b.From.UTC().Truncate(time.Hour)
			withDays.DaysFrom = &from
		}
		withDays.Days = sessions.SpendHistoryOf(s.cost, usageDays, from, b.Before.UTC().Truncate(time.Hour), now)
		days = append(days, withDays)
	}
	for batch := range chunks(days, usageDaysBatch) {
		if _, err := r.post(ctx, hostapi.UsageReport{Machine: r.machine, Scopes: batch}); err != nil {
			return err
		}
	}
	r.introduced = true
	return nil
}

// chunks yields s n at a time; nothing for an empty s.
func chunks[T any](s []T, n int) func(func([]T) bool) {
	return func(yield func([]T) bool) {
		for len(s) > 0 {
			end := min(n, len(s))
			if !yield(s[:end]) {
				return
			}
			s = s[end:]
		}
	}
}

// run reports the machine's usage now and every usageInterval until ctx
// ends.
func (r *usageReporter) run(ctx context.Context) {
	tick := time.NewTicker(usageInterval)
	defer tick.Stop()
	for {
		if err := r.report(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			if !r.failing {
				r.logger.Warn("Couldn't report the machine's usage to the hub; trying again later", "error", err)
			}
			r.failing = true
		} else if r.failing {
			r.logger.Info("Reporting the machine's usage to the hub again")
			r.failing = false
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// errNoUsageRoute is a hub that doesn't take usage reports (before 6.1).
var errNoUsageRoute = errors.New("the hub doesn't take usage reports: update it")

// postUsage sends report to the hub, signed with the machine's key.
func (l *Launcher) postUsage(ctx context.Context, report hostapi.UsageReport) (hostapi.UsageReportResponse, error) {
	var answer hostapi.UsageReportResponse
	body, err := json.Marshal(report)
	if err != nil {
		return answer, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	resp, err := signedPost(ctx, l.usageClient, hubBase(l.config.HubURL)+hostapi.UsageReportPath, l.secret.get(), "usage.report", "host~"+l.hostname, body, l.hostToken)
	if err != nil {
		return answer, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, jsonapi.MaxBody))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return answer, errNoUsageRoute
	case resp.StatusCode != http.StatusOK:
		if _, message := jsonapi.ReadError(data); message != "" {
			return answer, errors.New("the hub: " + message)
		}
		return answer, fmt.Errorf("the hub answered %s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return answer, fmt.Errorf("the hub's answer: %w", err)
	}
	if len(answer.Refused) > 0 {
		l.logger.Warn("The hub refused some of the machine's usage as another machine's", "scopes", len(answer.Refused))
	}
	return answer, nil
}
