package agy

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/procutil"
	"github.com/coder/agentapi/lib/procenv"
)

// quotaTimeout bounds `agy -p /quota`, which takes about two seconds.
const quotaTimeout = 30 * time.Second

// quotaFunc returns what `agy -p /quota` prints.
type quotaFunc func(ctx context.Context) (string, error)

// runQuota runs `agy -p /quota`: ACP doesn't report the account's limits,
// and in print mode agy answers its read-only commands without a model
// call, one tab-separated record per line.
func (a *Adapter) runQuota(ctx context.Context) (string, error) {
	out, err := procutil.CombinedOutput(ctx, procutil.Command{
		Program: a.cfg.Program,
		Args:    []string{"-p", "/quota"},
		Dir:     a.cfg.CWD,
		Env:     procenv.ForAgent(a.cfg.Env),
		Logger:  a.log,
	}, 64<<10)
	return string(out), err
}

// readQuota reads the account's limits in the background and reports
// them with the usage, unless a read is under way or the adapter is done:
// closing, or agy's output ended. Close stops a read under way. With an
// API key agy has none to show and exits with an error.
func (a *Adapter) readQuota() {
	if a.sess.Context().Err() != nil || a.sess.Host.Closing() || a.sess.Host.OutputEnded() {
		return
	}
	if !a.quotaBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.quotaBusy.Store(false)
		ctx, cancel := context.WithTimeout(a.sess.Context(), quotaTimeout)
		defer cancel()
		out, err := a.quota(ctx)
		limits := parseQuota(out, a.clock.Now())
		if err != nil || len(limits) == 0 {
			a.log.Debug("Antigravity CLI didn't report its usage limits", "error", err)
			return
		}
		a.sess.Post(func() {
			a.loop.usage.RateLimits = limits
			native.ReportUsage(a.sess.Sink(), a.loop.usage)
		})
	}()
}

// parseQuota reads the lines of `agy -p /quota` (agy 1.5):
//
//	Gemini Models	Weekly Limit Remaining	100%	2026-12-09T03:56:36Z
//	Gemini Models	Five Hour Limit Remaining	99%	2026-12-02T08:56:36Z
//
// one limit per model group and window, as how much of it is left.
func parseQuota(out string, now time.Time) []agentstate.RateLimit {
	var limits []agentstate.RateLimit
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(strings.TrimSpace(line), "\t")
		if len(fields) < 3 {
			continue
		}
		group, window := fields[0], strings.ToLower(fields[1])
		left, err := strconv.ParseFloat(strings.TrimSuffix(fields[2], "%"), 64)
		if err != nil || !strings.HasSuffix(fields[2], "%") {
			continue
		}
		var id, label string
		switch {
		case strings.HasPrefix(window, "weekly"):
			id, label = "seven_day", "Weekly limit"
		case strings.HasPrefix(window, "five hour"):
			id, label = "five_hour", "5-hour limit"
		default:
			id, label = strings.ReplaceAll(strings.TrimSuffix(window, " limit remaining"), " ", "_"), fields[1]
		}
		used := max(0, min(100, 100-left))
		limit := agentstate.RateLimit{
			ID:            slug(group) + "_" + id,
			Label:         label + " (" + group + ")",
			UsedPercent:   &used,
			WindowSeconds: native.WindowSeconds(id),
			Status:        agentstate.RateLimitAllowed,
		}
		if len(fields) > 3 {
			if t, err := time.Parse(time.RFC3339, fields[3]); err == nil && t.After(now) {
				t = t.UTC()
				limit.ResetsAt = &t
			}
		}
		switch {
		case left <= 0:
			limit.Status = agentstate.RateLimitRejected
		case left <= 10:
			limit.Status = agentstate.RateLimitAllowedWarning
		}
		limits = append(limits, limit)
	}
	return limits
}

// slug is a model group's name as an ID: "Claude and GPT models" is
// claude_and_gpt_models.
func slug(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), "_")
}
