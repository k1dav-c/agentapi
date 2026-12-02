package sessions

import (
	"maps"
	"math"
	"slices"

	"github.com/coder/agentapi/lib/agentlog"
	"github.com/coder/agentapi/lib/pricing"
)

// price returns call at the store's prices, or at what the agent said. A
// model without a price is logged once, the first time a call of it is.
func (s *Store) price(c agentlog.Call) ModelCall {
	call := priced(ModelCall{
		Time: c.Time, Model: s.intern(c.Model), Tokens: c.Tokens, Provider: s.intern(c.Provider),
		report: c.Report, key: c.Key, cost: c.Cost,
	}, s.prices)
	if !call.Priced && call.report == nil && call.Model != "" {
		if _, warned := s.unpriced.LoadOrStore(call.Model, true); !warned {
			s.logger.Warn("Session log has calls to a model without a known price; they count no cost (--prices adds one)",
				"agent", s.agent, "model", call.Model)
		}
	}
	return call
}

// intern returns model, the one copy of the name the store keeps: a long
// session makes tens of thousands of calls, to a few models (and
// providers, which it keeps too).
func (s *Store) intern(model string) string {
	if model == "" {
		return ""
	}
	s.modelsMu.Lock()
	defer s.modelsMu.Unlock()
	if name, ok := s.models[model]; ok {
		return name
	}
	if s.models == nil {
		s.models = make(map[string]string)
	}
	s.models[model] = model
	return model
}

// priced returns call with its cost at prices, or at what the agent said.
func priced(call ModelCall, prices *pricing.Table) ModelCall {
	if call.report != nil {
		return call
	}
	if call.cost >= 0 {
		call.USD, call.Priced = call.cost, true
		return call
	}
	if p, ok := prices.Lookup(call.Model); ok {
		call.USD, call.Priced = p.Cost(call.Tokens), true
	}
	return call
}

// unitemizedMin is the smallest cost of tokens Claude Code counted but
// didn't log that is added as unitemized, and the smallest difference
// between its cost and ours that is drift: below it, rounding.
const unitemizedMin = 0.01

// costDrift is Claude Code's own cost of a model's tokens and what the
// prices make of them, where they differ by more than rounding.
type costDrift struct{ reported, priced float64 }

// drifted reports whether Claude Code's cost reported differs from ours,
// priced: by more than unitemizedMin and 1%.
func drifted(reported, priced float64) bool {
	diff := math.Abs(reported - priced)
	return diff >= unitemizedMin && diff > 0.01*math.Abs(reported)
}

// reconcile turns Claude Code's cost-state lines among calls into calls
// for the tokens it counted but didn't log call by call: at each line,
// the tokens it counted for a model so far less those of the calls of that
// model up to then, priced at prices. The session's calls, its subagents'
// included, then add up to Claude Code's own token count. A difference in
// cost alone (the same tokens at other prices) adds no call: the models
// it is found for are returned. The lines themselves are dropped.
func reconcile(calls []ModelCall, prices *pricing.Table) ([]ModelCall, map[string]costDrift) {
	var reports []ModelCall
	calls = slices.DeleteFunc(calls, func(c ModelCall) bool {
		if c.report != nil {
			reports = append(reports, c)
			return true
		}
		return false
	})
	if len(reports) == 0 {
		return calls, nil
	}
	if !slices.IsSortedFunc(calls, byTime) {
		slices.SortStableFunc(calls, byTime)
	}
	counted := make(map[string]agentlog.ModelReport)
	var drift map[string]costDrift
	next := 0
	var added []ModelCall
	for _, r := range reports {
		if r.Time.IsZero() {
			// Before any line with a time: nothing to compare it with.
			continue
		}
		for ; next < len(calls) && !calls[next].Time.After(r.Time); next++ {
			c := counted[calls[next].Model]
			c.USD += calls[next].USD
			c.Tokens = c.Tokens.Add(calls[next].Tokens)
			counted[calls[next].Model] = c
		}
		// By model, in order: the calls added at one time keep it.
		for _, model := range slices.Sorted(maps.Keys(r.report)) {
			reported := r.report[model]
			c := counted[model]
			tokens := pricing.Tokens{
				Input:      max(0, reported.Tokens.Input-c.Tokens.Input),
				CacheRead:  max(0, reported.Tokens.CacheRead-c.Tokens.CacheRead),
				CacheWrite: max(0, reported.Tokens.CacheWrite-c.Tokens.CacheWrite-c.Tokens.CacheWrite1h),
				Output:     max(0, reported.Tokens.Output-c.Tokens.Output),
			}
			price, known := prices.Lookup(model)
			if !tokens.IsZero() && (!known || price.Cost(tokens) >= unitemizedMin) {
				call := ModelCall{Time: r.Time, Model: model, Tokens: tokens, Unitemized: true, cost: -1}
				if known {
					call.USD, call.Priced = price.Cost(tokens), true
				}
				added = append(added, call)
				c.USD += call.USD
				c.Tokens = c.Tokens.Add(tokens)
				counted[model] = c
			}
			// The same tokens, another cost: the prices differ. Where the
			// log has more tokens than Claude Code counted, the costs
			// differ for that.
			same := c.Tokens.Input == reported.Tokens.Input && c.Tokens.CacheRead == reported.Tokens.CacheRead &&
				c.Tokens.CacheWrite+c.Tokens.CacheWrite1h == reported.Tokens.CacheWrite && c.Tokens.Output == reported.Tokens.Output
			if known && same && drifted(reported.USD, c.USD) {
				if drift == nil {
					drift = make(map[string]costDrift)
				}
				drift[model] = costDrift{reported: reported.USD, priced: c.USD}
			}
		}
	}
	if len(added) == 0 {
		return calls, drift
	}
	if !slices.IsSortedFunc(added, byTime) {
		calls = append(calls, added...)
		slices.SortStableFunc(calls, byTime)
		return calls, drift
	}
	// Both in order: merged, the calls first at one time, as sorting them
	// one after the other would.
	merged := make([]ModelCall, 0, len(calls)+len(added))
	for len(calls) > 0 && len(added) > 0 {
		if added[0].Time.Before(calls[0].Time) {
			merged, added = append(merged, added[0]), added[1:]
		} else {
			merged, calls = append(merged, calls[0]), calls[1:]
		}
	}
	merged = append(merged, calls...)
	return append(merged, added...), drift
}

// byTime orders calls by their time.
func byTime(a, b ModelCall) int { return a.Time.Compare(b.Time) }
