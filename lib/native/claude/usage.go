package claude

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
)

// contextUsageTimeout bounds the get_context_usage request after a turn.
const contextUsageTimeout = 10 * time.Second

// rateLimitInfo is the rate_limit_info of a rate_limit_event frame.
type rateLimitInfo struct {
	// Status, ResetsAt and RateLimitType are about the limit that applies
	// now.
	Status        string `json:"status"`
	ResetsAt      int64  `json:"resetsAt"`
	RateLimitType string `json:"rateLimitType"`
	// UnifiedWindows holds every window, with how much of it is used.
	UnifiedWindows map[string]struct {
		Utilization *float64 `json:"utilization"`
		ResetsAt    int64    `json:"resetsAt"`
	} `json:"unifiedWindows"`
}

// windowOrder sorts the windows Claude Code knows; others follow by name.
var windowOrder = []string{"five_hour", "seven_day", "seven_day_opus", "seven_day_sonnet"}

// windowLabels name the windows; another one is named after its ID.
var windowLabels = map[string]string{
	"five_hour":        "5-hour limit",
	"seven_day":        "Weekly limit",
	"seven_day_opus":   "Weekly Opus limit",
	"seven_day_sonnet": "Weekly Sonnet limit",
}

func windowLabel(id string) string {
	if label, ok := windowLabels[id]; ok {
		return label
	}
	return strings.ReplaceAll(id, "_", " ")
}

// handleRateLimit records a rate_limit_event. Read loop only.
func (a *Adapter) handleRateLimit(raw json.RawMessage) {
	var info rateLimitInfo
	if a.drift.Decode("rate_limit_event", raw, &info) != nil {
		return
	}
	// The event has some of the windows (Claude Code 2.1.302 sends the one
	// that applies, once per process): it updates those, and get_usage
	// the rest.
	limits := slices.Clone(a.usage.RateLimits)
	for id, w := range info.UnifiedWindows {
		limit := agentstate.RateLimit{ID: id, Label: windowLabel(id), ResetsAt: native.ResetTime(w.ResetsAt), WindowSeconds: native.WindowSeconds(id)}
		if w.Utilization != nil {
			// Two decimals: 0.29 is 29%, not 28.999999999999996.
			percent := math.Round(*w.Utilization*10000) / 100
			limit.UsedPercent = &percent
		}
		limits = withLimit(limits, limit)
	}
	if info.RateLimitType != "" {
		i := slices.IndexFunc(limits, func(l agentstate.RateLimit) bool { return l.ID == info.RateLimitType })
		if i < 0 {
			limits = append(limits, agentstate.RateLimit{ID: info.RateLimitType, Label: windowLabel(info.RateLimitType), WindowSeconds: native.WindowSeconds(info.RateLimitType)})
			i = len(limits) - 1
		}
		limits[i].Status = info.Status
		if resetsAt := native.ResetTime(info.ResetsAt); resetsAt != nil {
			// Without unified windows (older CLIs), only the event says
			// when the next window starts.
			limits[i].ResetsAt = resetsAt
		}
	}
	a.setRateLimits(limits)
}

// withLimit puts limit in limits in place of the one with its ID, keeping
// that one's status, or adds it.
func withLimit(limits []agentstate.RateLimit, limit agentstate.RateLimit) []agentstate.RateLimit {
	i := slices.IndexFunc(limits, func(l agentstate.RateLimit) bool { return l.ID == limit.ID })
	if i < 0 {
		return append(limits, limit)
	}
	if limit.Status == "" {
		limit.Status = limits[i].Status
	}
	limits[i] = limit
	return limits
}

// setRateLimits records the limits, in windowOrder, and reports them. Read
// loop only.
func (a *Adapter) setRateLimits(limits []agentstate.RateLimit) {
	slices.SortFunc(limits, func(x, y agentstate.RateLimit) int {
		xi, yi := slices.Index(windowOrder, x.ID), slices.Index(windowOrder, y.ID)
		switch {
		case xi >= 0 && yi >= 0:
			return xi - yi
		case xi >= 0:
			return -1
		case yi >= 0:
			return 1
		}
		return strings.Compare(x.ID, y.ID)
	})
	a.usage.RateLimits = limits
	a.reportUsage()
}

// usageTimeout bounds a get_usage request.
const usageTimeout = 15 * time.Second

// readRateLimits asks Claude Code for the subscription's limits
// (get_usage, which calls no model): at the start and after each turn,
// since its rate_limit_event comes once per process and with only the
// window that applies. The answer is handled in the read loop.
func (a *Adapter) readRateLimits() {
	ctx, cancel := context.WithTimeout(context.Background(), usageTimeout)
	defer cancel()
	if _, err := a.request(ctx, "get_usage", nil, a.subscriptionUsage); err != nil {
		a.log.Debug("Claude Code didn't report its usage limits", "error", err)
	}
}

// usageWindow is a window of get_usage's rate_limits by name.
type usageWindow struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           string   `json:"resets_at"`
}

// usageLimit is one of get_usage's rate_limits.limits, as Claude Code
// 2.1.302 lists them: {"kind":"weekly_all","group":"weekly","percent":47,
// "percent_precise":46.3,"resets_at":"...","severity":"normal"}, and
// weekly_scoped with scope.model.display_name for a model's own.
type usageLimit struct {
	Kind           string   `json:"kind"`
	Group          string   `json:"group"`
	Percent        *float64 `json:"percent"`
	PercentPrecise *float64 `json:"percent_precise"`
	ResetsAt       string   `json:"resets_at"`
	Severity       string   `json:"severity"`
	Scope          *struct {
		Model *struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}

// subscriptionUsage records a get_usage answer. Read loop only.
func (a *Adapter) subscriptionUsage(response json.RawMessage) {
	var usage struct {
		RateLimitsAvailable bool `json:"rate_limits_available"`
		RateLimits          *struct {
			Limits         []usageLimit `json:"limits"`
			FiveHour       *usageWindow `json:"five_hour"`
			SevenDay       *usageWindow `json:"seven_day"`
			SevenDayOpus   *usageWindow `json:"seven_day_opus"`
			SevenDaySonnet *usageWindow `json:"seven_day_sonnet"`
		} `json:"rate_limits"`
	}
	if a.drift.Decode("get_usage response", response, &usage) != nil || !usage.RateLimitsAvailable || usage.RateLimits == nil {
		// An API key or a model provider: no subscription limits.
		return
	}
	limits := slices.Clone(a.usage.RateLimits)
	if len(usage.RateLimits.Limits) > 0 {
		for _, l := range usage.RateLimits.Limits {
			limits = withLimit(limits, l.rateLimit())
		}
	} else {
		for id, w := range map[string]*usageWindow{"five_hour": usage.RateLimits.FiveHour, "seven_day": usage.RateLimits.SevenDay,
			"seven_day_opus": usage.RateLimits.SevenDayOpus, "seven_day_sonnet": usage.RateLimits.SevenDaySonnet} {
			if w != nil {
				limits = withLimit(limits, agentstate.RateLimit{ID: id, Label: windowLabel(id), UsedPercent: precise(w.UtilizationPrecise, w.Utilization), ResetsAt: parseReset(w.ResetsAt), WindowSeconds: native.WindowSeconds(id)})
			}
		}
	}
	a.setRateLimits(limits)
}

// rateLimit is the limit in the IDs of rate_limit_event's windows:
// weekly_all is seven_day, a model's weekly limit seven_day_<model>.
func (l usageLimit) rateLimit() agentstate.RateLimit {
	id := l.Kind
	model := ""
	if l.Scope != nil && l.Scope.Model != nil {
		model = l.Scope.Model.DisplayName
	}
	switch {
	case l.Kind == "weekly_all":
		id = "seven_day"
	case l.Group == "weekly" && model != "":
		id = "seven_day_" + strings.ToLower(strings.ReplaceAll(model, " ", "_"))
	case strings.Contains(l.Kind, "five_hour") || strings.Contains(l.Group, "five_hour") || l.Group == "session":
		id = "five_hour"
	case model != "":
		id = l.Kind + "_" + strings.ToLower(strings.ReplaceAll(model, " ", "_"))
	}
	label := windowLabel(id)
	if _, known := windowLabels[id]; !known && l.Group == "weekly" && model != "" {
		label = "Weekly " + model + " limit"
	}
	limit := agentstate.RateLimit{ID: id, Label: label, UsedPercent: precise(l.PercentPrecise, l.Percent), ResetsAt: parseReset(l.ResetsAt), WindowSeconds: native.WindowSeconds(id)}
	if l.Group == "weekly" {
		limit.WindowSeconds = native.WeekSeconds
	}
	switch l.Severity {
	case "":
	case "normal":
		limit.Status = agentstate.RateLimitAllowed
	default:
		// Close to the limit, or at it: rate_limit_event says rejected.
		limit.Status = agentstate.RateLimitAllowedWarning
	}
	return limit
}

// precise is the more precise of two percentages, to two decimals.
func precise(exact, rounded *float64) *float64 {
	p := exact
	if p == nil {
		p = rounded
	}
	if p == nil {
		return nil
	}
	v := math.Round(*p*100) / 100
	return &v
}

// parseReset parses a reset time of get_usage; nil for none.
func parseReset(s string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

// limitReached reports whether Claude Code said that a limit was reached
// and has yet to reset. Read loop only.
func (a *Adapter) limitReached() bool {
	now := a.cfg.Clock.Now()
	for _, l := range a.usage.RateLimits {
		if l.Status == agentstate.RateLimitRejected && (l.ResetsAt == nil || l.ResetsAt.After(now)) {
			return true
		}
	}
	return false
}

// resultUsage is the usage of a result frame: the turn's model calls.
type resultUsage struct {
	InputTokens          int `json:"input_tokens"`
	CacheReadInputTokens int `json:"cache_read_input_tokens"`
	CacheCreation        struct {
		OneHour  int `json:"ephemeral_1h_input_tokens"`
		FiveMins int `json:"ephemeral_5m_input_tokens"`
	} `json:"cache_creation"`
}

// cacheTTL is how long the prompt cache a turn wrote is kept, or 0 when it
// wrote none. Claude Code writes 1-hour entries on a subscription, 5-minute
// ones with an API key, on Bedrock or Vertex, and past a subscription's
// limits.
func (u *resultUsage) cacheTTL() time.Duration {
	switch {
	case u.CacheCreation.OneHour > 0:
		return time.Hour
	case u.CacheCreation.FiveMins > 0:
		return 5 * time.Minute
	}
	return 0
}

// cacheUsed records when the prompt cache expires after a turn that called
// the model: its last use was just now. A turn that only read the cache
// keeps the time to live of the one before. Read loop only.
func (a *Adapter) cacheUsed(u *resultUsage) {
	if u == nil || u.InputTokens+u.CacheReadInputTokens+u.CacheCreation.OneHour+u.CacheCreation.FiveMins == 0 {
		return
	}
	ttl := u.cacheTTL()
	if ttl == 0 && a.usage.PromptCache != nil {
		ttl = time.Duration(a.usage.PromptCache.TTLSeconds) * time.Second
	}
	if ttl == 0 {
		return
	}
	a.usage.PromptCache = &agentstate.PromptCache{TTLSeconds: int(ttl / time.Second), ExpiresAt: a.cfg.Clock.Now().Add(ttl).UTC()}
	a.reportUsage()
}

// readContextUsage asks how full the context window is, after a turn. The
// answer is handled in the read loop.
func (a *Adapter) readContextUsage() {
	ctx, cancel := context.WithTimeout(context.Background(), contextUsageTimeout)
	defer cancel()
	if _, err := a.request(ctx, "get_context_usage", nil, a.contextUsage); err != nil {
		a.log.Debug("Claude Code didn't report its context usage", "error", err)
	}
}

// contextUsage records a get_context_usage answer. Read loop only.
func (a *Adapter) contextUsage(response json.RawMessage) {
	var usage struct {
		TotalTokens int `json:"totalTokens"`
		MaxTokens   int `json:"maxTokens"`
	}
	if a.drift.Decode("get_context_usage response", response, &usage) != nil || usage.MaxTokens <= 0 {
		return
	}
	a.usage.Context = &agentstate.ContextUsage{Used: usage.TotalTokens, Size: usage.MaxTokens}
	a.reportUsage()
}

// reportUsage tells the conversation about the usage, with the account
// whose rate limits they are once the CLI reported any. Read loop only.
func (a *Adapter) reportUsage() {
	usage := a.usage
	if len(usage.RateLimits) > 0 {
		a.mu.Lock()
		usage.Account = a.identity
		a.mu.Unlock()
	}
	native.ReportUsage(a.sink, usage)
}
