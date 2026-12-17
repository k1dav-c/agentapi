package native

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
)

// Policy is what a conversation does by itself when a turn or the agent
// stops: continue a turn a usage limit stopped, try a failed turn again,
// start an agent that exited again. The zero value is the defaults, with
// AutoContinue off.
type Policy struct {
	// AutoContinue schedules a message that continues a turn a usage limit
	// stopped for when the limit resets, if the agent says when
	// (--auto-continue).
	AutoContinue bool
	// AccountAutoSwitch: when a usage limit stops a turn, the
	// conversation starts the agent on the next account that is signed in
	// and not limited, on the same session, and continues the turn there
	// (--account-auto-switch). Without one, it does what AutoContinue
	// says. It needs Config.Accounts.
	AccountAutoSwitch bool
	// RetryDelays are the waits before a turn that failed on a transient
	// upstream error (StopReasonTransient) is tried again: one per retry in
	// a row, after which the failure is an error (--retry-delays). Nil
	// means DefaultRetryDelays; empty turns retries off (RetriesOff).
	RetryDelays []time.Duration
	// RestartDelays are the waits before the conversation starts the agent
	// again after it exited on its own, or failed a start the conversation
	// made by itself: one per attempt, after which it gives up and no agent
	// runs until a restart. Once an agent ran five minutes, its exit starts
	// with the first again. Nil means 2, 10 and 30 seconds; empty means
	// none.
	RestartDelays []time.Duration
}

// DefaultPermissionMode is the permission mode an adapter starts a session
// in when the user chose none: bypass, AgentAPI's default, unless AgentAPI
// runs as root (euid 0) outside a sandbox, where it is ask, so that tools
// don't run as root without asking. A sandbox is IS_SANDBOX=1 in env, the
// agent's environment, as Claude Code reads it. Each adapter maps the mode
// to its agent's; the user can still pick bypass in the settings.
func DefaultPermissionMode(euid int, env []string) agentstate.PermissionMode {
	if RootWithoutSandbox(euid, env) {
		return agentstate.PermissionModeAsk
	}
	return agentstate.PermissionModeBypass
}

// RootWithoutSandbox reports whether a process that runs as euid with the
// environment env is root outside a sandbox (IS_SANDBOX=1); see
// DefaultPermissionMode. Callers pass the id the agent runs as: agy its
// effective uid, Claude its real uid, as each agent checks.
func RootWithoutSandbox(euid int, env []string) bool {
	return euid == 0 && EnvValue(env, "IS_SANDBOX") != "1"
}

// EnvValue returns the value of the variable name in env, the last one if
// it is set more than once (as exec does).
func EnvValue(env []string, name string) string {
	value := ""
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			value = v
		}
	}
	return value
}

// RootDefaultWarning is what an adapter logs once, at startup, when
// DefaultPermissionMode is ask because AgentAPI runs as root.
const RootDefaultWarning = "AgentAPI runs as root, so the agent starts in the ask permission mode and " +
	"asks before it runs tools, unless you choose a mode. Set IS_SANDBOX=1 if AgentAPI runs in a sandbox."

// defaultRetryDelays are DefaultRetryDelays: 15 retries, about an hour in
// all.
var defaultRetryDelays = append([]time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}, slices.Repeat([]time.Duration{5 * time.Minute}, 12)...)

// defaultRestartDelays are Policy.RestartDelays' default.
var defaultRestartDelays = []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second}

// DefaultRetryDelays returns Policy.RetryDelays' default: 30 seconds, a
// minute, 2 minutes, then 5 minutes twelve times (--retry-delays
// 30s,1m,2m,5m*12).
func DefaultRetryDelays() []time.Duration {
	return slices.Clone(defaultRetryDelays)
}

// RetriesOff reports whether p turns retries off: its RetryDelays are
// empty rather than nil. A failed turn that waited to be tried again when
// AgentAPI stopped doesn't wait any more then.
func (p Policy) RetriesOff() bool {
	return p.RetryDelays != nil && len(p.RetryDelays) == 0
}

// withDefaults returns p with the defaults for the delays it leaves nil.
func (p Policy) withDefaults() Policy {
	if p.RetryDelays == nil {
		p.RetryDelays = defaultRetryDelays
	}
	if p.RestartDelays == nil {
		p.RestartDelays = defaultRestartDelays
	}
	return p
}

// FormatDelays writes delays the way --retry-delays takes them, a run of
// one delay as delay*n: DefaultRetryDelays is 30s, 1m, 2m, 5m*12.
func FormatDelays(delays []time.Duration) []string {
	var out []string
	for i := 0; i < len(delays); {
		n := 1
		for i+n < len(delays) && delays[i+n] == delays[i] {
			n++
		}
		field := formatDelay(delays[i])
		if n > 1 {
			field += "*" + strconv.Itoa(n)
		}
		out = append(out, field)
		i += n
	}
	return out
}

// formatDelay writes a retry delay the way a flag gives it: 30s, 2m, 1m30s.
func formatDelay(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d < time.Minute:
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return fmt.Sprintf("%dm%ds", d/time.Minute, (d%time.Minute)/time.Second)
}
