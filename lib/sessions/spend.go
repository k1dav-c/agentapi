package sessions

import (
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/instanceapi"
	"github.com/coder/agentapi/lib/pricing"
)

// What a SessionCost adds up to as a hub takes it: the spend of the last
// day and week with the last hours (a Tendyard instance's summary, a
// launcher's usage report) and the days (GET /spend/history, a launcher's
// backfill). Tendyard instances and the launcher (lib/host) share these, so
// they report a scope alike.

// SpendOf adds up the hours of cost that end within the last day and week
// before now: the cost to the cent, and the tokens, in all and by
// provider. It lists the last hours hours with calls too, the one under way
// included, each split by provider and model.
func SpendOf(cost SessionCost, now time.Time, hours int) instanceapi.SummarySpend {
	listed := now.UTC().Truncate(time.Hour).Add(-time.Duration(hours-1) * time.Hour)
	var spend instanceapi.SummarySpend
	w := windowsOf(cost.Hourly, now)
	spend.DayUSD, spend.WeekUSD = w.dayUSD, w.weekUSD
	spend.DayTokens, spend.WeekTokens = SummaryTokens(w.dayTokens), SummaryTokens(w.weekTokens)
	models := modelsByHour(cost.Providers, listed)
	for _, h := range cost.Hourly {
		if !h.Hour.Before(listed) {
			spend.Hours = append(spend.Hours, instanceapi.SummaryHour{
				Hour: h.Hour.UTC(), USD: MicroUSD(h.USD), Tokens: *SummaryTokens(h.Tokens), Models: models[h.Hour.Unix()],
			})
		}
	}
	for _, p := range cost.Providers {
		w := windowsOf(p.Hourly(), now)
		if !w.inWeek {
			continue
		}
		spend.Providers = append(spend.Providers, instanceapi.SummaryProviderSpend{
			Provider: p.Provider, DayUSD: w.dayUSD, WeekUSD: w.weekUSD,
			DayTokens: *SummaryTokens(w.dayTokens), WeekTokens: *SummaryTokens(w.weekTokens),
		})
	}
	slices.SortStableFunc(spend.Providers, func(a, b instanceapi.SummaryProviderSpend) int {
		switch {
		case a.WeekUSD > b.WeekUSD:
			return -1
		case a.WeekUSD < b.WeekUSD:
			return 1
		}
		if a.WeekTokens.Total != b.WeekTokens.Total {
			return b.WeekTokens.Total - a.WeekTokens.Total
		}
		return strings.Compare(a.Provider, b.Provider)
	})
	return spend
}

// MicroUSD is usd to a millionth of a dollar: enough for any sum of them.
func MicroUSD(usd float64) float64 { return math.Round(usd*1e6) / 1e6 }

// modelsByHour splits the hours from from on by provider and model, by
// the hour's start (Unix seconds): the provider first, then the model, in
// order of their IDs.
func modelsByHour(providers []ProviderCost, from time.Time) map[int64][]instanceapi.SummaryModelSpend {
	byHour := map[int64][]instanceapi.SummaryModelSpend{}
	for _, p := range providers {
		for _, h := range p.ModelHourly() {
			if h.Hour.Before(from) {
				continue
			}
			at := h.Hour.Unix()
			byHour[at] = append(byHour[at], instanceapi.SummaryModelSpend{
				Provider: p.Provider, Model: h.Model, USD: MicroUSD(h.USD), Tokens: *SummaryTokens(h.Tokens),
			})
		}
	}
	for _, models := range byHour {
		slices.SortFunc(models, compareModelSpend)
	}
	return byHour
}

// compareModelSpend orders splits by provider, then model.
func compareModelSpend(a, b instanceapi.SummaryModelSpend) int {
	if n := strings.Compare(a.Provider, b.Provider); n != 0 {
		return n
	}
	return strings.Compare(a.Model, b.Model)
}

// spendWindows are the cost (to the cent) and tokens of the hours that end
// within the last day and week; inWeek says there are any of the week.
type spendWindows struct {
	dayUSD, weekUSD       float64
	dayTokens, weekTokens pricing.Tokens
	inWeek                bool
}

// windowsOf adds up the hours of hourly that end within the last day and
// week before now.
func windowsOf(hourly []HourCost, now time.Time) spendWindows {
	day, week := now.Add(-24*time.Hour), now.Add(-7*24*time.Hour)
	var w spendWindows
	for _, h := range hourly {
		end := h.Hour.Add(time.Hour)
		if end.After(week) {
			w.weekUSD += h.USD
			w.weekTokens = w.weekTokens.Add(h.Tokens)
			w.inWeek = true
		}
		if end.After(day) {
			w.dayUSD += h.USD
			w.dayTokens = w.dayTokens.Add(h.Tokens)
		}
	}
	w.dayUSD = math.Round(w.dayUSD*100) / 100
	w.weekUSD = math.Round(w.weekUSD*100) / 100
	return w
}

// SummaryTokens are tokens as a summary has them: both of Anthropic's
// cache writes in one, and their total.
func SummaryTokens(t pricing.Tokens) *instanceapi.SummaryTokens {
	s := instanceapi.SummaryTokens{Input: t.Input, Output: t.Output, CacheWrite: t.CacheWrite + t.CacheWrite1h, CacheRead: t.CacheRead}
	s.Total = s.Input + s.Output + s.CacheWrite + s.CacheRead
	return &s
}

// SpendHistoryOf adds up cost's hours by UTC day and by provider and
// model: the days days up to now's, and with from, the hours from it on,
// with before, those before it.
func SpendHistoryOf(cost SessionCost, days int, from, before, now time.Time) []instanceapi.SpendHistoryDay {
	today := now.UTC().Truncate(24 * time.Hour)
	first := today.AddDate(0, 0, -(days - 1))
	type split struct {
		day             int64
		provider, model string
	}
	type sum struct {
		usd    float64
		tokens pricing.Tokens
	}
	byDay := map[int64]*sum{}
	bySplit := map[split]*sum{}
	for _, p := range cost.Providers {
		for _, h := range p.ModelHourly() {
			if h.Hour.Before(first) || (!from.IsZero() && h.Hour.Before(from)) || (!before.IsZero() && !h.Hour.Before(before)) {
				continue
			}
			day := h.Hour.UTC().Truncate(24 * time.Hour).Unix()
			for _, s := range []*sum{lookup(byDay, day), lookup(bySplit, split{day, p.Provider, h.Model})} {
				s.usd += h.USD
				s.tokens = s.tokens.Add(h.Tokens)
			}
		}
	}
	list := make([]instanceapi.SpendHistoryDay, 0, len(byDay))
	index := map[int64]int{}
	for _, day := range slices.Sorted(maps.Keys(byDay)) {
		s := byDay[day]
		index[day] = len(list)
		list = append(list, instanceapi.SpendHistoryDay{
			Date: time.Unix(day, 0).UTC().Format(time.DateOnly), USD: MicroUSD(s.usd), Tokens: *SummaryTokens(s.tokens),
			Models: []instanceapi.SummaryModelSpend{},
		})
	}
	for k, s := range bySplit {
		d := &list[index[k.day]]
		d.Models = append(d.Models, instanceapi.SummaryModelSpend{Provider: k.provider, Model: k.model, USD: MicroUSD(s.usd), Tokens: *SummaryTokens(s.tokens)})
	}
	for i := range list {
		slices.SortFunc(list[i].Models, compareModelSpend)
	}
	return list
}

// lookup is m's entry of k, made when missing.
func lookup[K comparable, V any](m map[K]*V, k K) *V {
	v, ok := m[k]
	if !ok {
		v = new(V)
		m[k] = v
	}
	return v
}
