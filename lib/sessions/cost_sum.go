package sessions

import (
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coder/agentapi/lib/agentlog"
	"github.com/coder/agentapi/lib/pricing"
	"github.com/coder/agentapi/lib/provider"
)

// ModelCall is one call a session made to a model, as its log has it.
type ModelCall struct {
	Time   time.Time      `json:"time" doc:"When the call was made."`
	Model  string         `json:"model" doc:"The model called."`
	Tokens pricing.Tokens `json:"tokens" doc:"The tokens it used."`
	// USD is the API-equivalent cost, and Priced false when no price of the
	// model is known (then USD is 0).
	USD    float64 `json:"usd" doc:"What the call costs at the model provider's list prices, in USD: the API-equivalent cost, which a subscription doesn't charge. 0 when the model's price isn't known."`
	Priced bool    `json:"priced" doc:"The model's price is known."`
	// SubagentID is set on a subagent's calls.
	SubagentID string `json:"subagent_id,omitempty" doc:"The subagent that made the call; missing for the agent's own."`
	// Unitemized marks the tokens Claude Code counted that its log doesn't
	// list call by call (compacting the context, among others).
	Unitemized bool `json:"unitemized,omitempty" doc:"Tokens Claude Code counted in its own total but didn't log call by call, such as compacting the context: those up to this point, priced as any call."`
	// Provider is the AgentAPI model provider the call went to, by its ID;
	// empty for the agent's own (provider.Default).
	Provider string `json:"provider,omitempty" doc:"The AgentAPI model provider the call went to, by its ID (as in GET /settings/options); missing for the agent's own provider (default). Codex's log names it; a Claude Code call goes to the provider AgentAPI last recorded its session on before the call (its provider ledger)."`
	// report is a Claude Code cost-state line: what it counted so far.
	report map[string]agentlog.ModelReport
	// key identifies the call across logs: a fork's log copies the calls of
	// the session it forked.
	key string
	// cost is what the agent itself said the call cost (Pi), or -1.
	cost float64
	// providerPriced says USD is at its provider's price of the model
	// (atProviderPrices), not at the store's prices.
	providerPriced bool
}

// ModelCost is what a session spent on one model. Priced is false when
// any of its calls had no price.
type ModelCost struct {
	Model  string         `json:"model" doc:"The model."`
	USD    float64        `json:"usd" doc:"API-equivalent cost in USD."`
	Tokens pricing.Tokens `json:"tokens" doc:"The tokens used."`
	Calls  int            `json:"calls" doc:"How many calls were made."`
	Priced bool           `json:"priced" doc:"The model's price is known; when it isn't, its calls count no cost."`
}

// ProviderCost is what a session (or several) spent on one model provider.
// Priced is false when any of its calls had no price.
type ProviderCost struct {
	Provider string         `json:"provider" doc:"The AgentAPI model provider, by its ID; default for the agent's own."`
	Name     string         `json:"name,omitempty" doc:"The provider's name, as the server's providers have it when it answers; missing for the agent's own, a provider without a name, or one the server no longer has."`
	USD      float64        `json:"usd" doc:"API-equivalent cost in USD, at the list prices of the models called, whichever provider served them."`
	Tokens   pricing.Tokens `json:"tokens" doc:"The tokens used."`
	Calls    int            `json:"calls" doc:"How many calls were made."`
	Priced   bool           `json:"priced" doc:"The price of every model called is known; when one isn't, its calls count no cost."`
	// hourly is what was spent on the provider in each hour with calls,
	// for the summary's spend by provider; modelHourly the same by model,
	// for the hub's usage history.
	hourly      []HourCost
	modelHourly []ModelHourCost
}

// Hourly is what was spent on the provider in each hour (UTC) with calls,
// the earliest first. The caller must not change it.
func (p ProviderCost) Hourly() []HourCost { return p.hourly }

// ModelHourCost is what was spent on one model in one hour.
type ModelHourCost struct {
	Model string
	HourCost
}

// ModelHourly is what was spent on each model of the provider in each
// hour (UTC) with calls, by the hour, the earliest first, then by model.
// The caller must not change it.
func (p ProviderCost) ModelHourly() []ModelHourCost { return p.modelHourly }

// WithProviderNames returns c with the name of each of its providers but
// the agent's own: name's of its ID, empty for none. The providers are a
// copy when any is named, so c, which a reading of the costs may share,
// stays as it was.
func (c SessionCost) WithProviderNames(name func(id string) string) SessionCost {
	var named []ProviderCost
	for i, p := range c.Providers {
		if p.Provider == provider.Default {
			continue
		}
		n := name(p.Provider)
		if n == p.Name {
			continue
		}
		if named == nil {
			named = slices.Clone(c.Providers)
		}
		named[i].Name = n
	}
	if named != nil {
		c.Providers = named
	}
	return c
}

// providerName is the provider a call with provider id went to, as
// ProviderCost names it.
func providerName(id string) string {
	if id == "" {
		return provider.Default
	}
	return id
}

// HourCost is what was spent in one hour.
type HourCost struct {
	Hour   time.Time      `json:"hour" doc:"The start of the hour, in UTC."`
	USD    float64        `json:"usd" doc:"API-equivalent cost in USD."`
	Tokens pricing.Tokens `json:"tokens" doc:"The tokens used, those of models without a known price included."`
}

// SessionCost is what a session (or several) spent, its subagents
// included.
type SessionCost struct {
	USD    float64        `json:"usd" doc:"API-equivalent cost in USD: what the tokens cost at the model providers' list prices, which a subscription doesn't charge."`
	Tokens pricing.Tokens `json:"tokens" doc:"The tokens used."`
	Calls  int            `json:"calls" doc:"How many model calls were made."`
	// Models are the models called, the most expensive first.
	Models []ModelCost `json:"models" nullable:"false" doc:"What was spent on each model, the most expensive first."`
	// Hourly are the hours with calls, the earliest first.
	Hourly []HourCost `json:"hourly" nullable:"false" doc:"What was spent in each hour (UTC) with calls, the earliest first, for totals over days, weeks or months in the reader's time zone."`
	// Providers are the model providers called, the most expensive first.
	Providers []ProviderCost `json:"providers" nullable:"false" doc:"What was spent on each AgentAPI model provider (default for the agent's own), the most expensive first, then the one with the most tokens."`
}

// costSum adds calls up into a SessionCost, finding a call's model and
// hour by key: a long session makes tens of thousands of calls over
// hundreds of hours. Calls follow each other in time, mostly of one model:
// the last model and hour are kept at hand.
type costSum struct {
	c         SessionCost
	models    map[string]int
	hours     map[int64]int
	providers map[string]int
	// providerHours finds an hour in the hourly of a provider of
	// c.Providers, by the provider's index and the hour.
	providerHours map[providerHour]int
	// modelHours finds an hour of a model in the modelHourly of a
	// provider of c.Providers.
	modelHours map[modelHour]int
	// model is the index of the last call's model in c.Models, hour of
	// its hour in c.Hourly, which starts at hourStart (Unix seconds);
	// provider of its provider in c.Providers, and providerHour of its
	// hour in that provider's hourly, which starts at providerStart.
	model, hour            int
	hourStart              int64
	provider, providerHour int
	providerStart          int64
}

// providerHour is an hour of a provider's: its index in a sum's providers
// and the hour's start (Unix seconds).
type providerHour struct {
	provider int
	hour     int64
}

// modelHour is an hour of a model of a provider's: the provider's index in
// a sum's providers, the model and the hour's start (Unix seconds).
type modelHour struct {
	provider int
	model    string
	hour     int64
}

// add counts call.
func (s *costSum) add(call ModelCall) {
	c := &s.c
	c.USD += call.USD
	c.Tokens = c.Tokens.Add(call.Tokens)
	c.Calls++
	if s.model < 0 || c.Models[s.model].Model != call.Model {
		i, ok := s.models[call.Model]
		if !ok {
			c.Models = append(c.Models, ModelCost{Model: call.Model, Priced: call.Priced})
			i = len(c.Models) - 1
			s.models[call.Model] = i
		}
		s.model = i
	}
	m := &c.Models[s.model]
	m.Priced = m.Priced && call.Priced
	m.USD += call.USD
	m.Tokens = m.Tokens.Add(call.Tokens)
	m.Calls++
	if at := call.Time.Unix(); s.hour < 0 || at < s.hourStart || at >= s.hourStart+3600 {
		hour := call.Time.UTC().Truncate(time.Hour)
		j, ok := s.hours[hour.Unix()]
		if !ok {
			c.Hourly = append(c.Hourly, HourCost{Hour: hour})
			j = len(c.Hourly) - 1
			s.hours[hour.Unix()] = j
		}
		s.hour, s.hourStart = j, hour.Unix()
	}
	h := &c.Hourly[s.hour]
	h.USD += call.USD
	h.Tokens = h.Tokens.Add(call.Tokens)
	name := providerName(call.Provider)
	if s.provider < 0 || c.Providers[s.provider].Provider != name {
		s.provider = s.providerIndex(name, call.Priced)
		s.providerHour = -1
	}
	p := &c.Providers[s.provider]
	p.Priced = p.Priced && call.Priced
	p.USD += call.USD
	p.Tokens = p.Tokens.Add(call.Tokens)
	p.Calls++
	if at := call.Time.Unix(); s.providerHour < 0 || at < s.providerStart || at >= s.providerStart+3600 {
		s.providerHour = s.providerHourIndex(s.provider, call.Time.UTC().Truncate(time.Hour))
		s.providerStart = p.hourly[s.providerHour].Hour.Unix()
	}
	ph := &p.hourly[s.providerHour]
	ph.USD += call.USD
	ph.Tokens = ph.Tokens.Add(call.Tokens)
	mh := &p.modelHourly[s.modelHourIndex(s.provider, call.Model, ph.Hour)]
	mh.USD += call.USD
	mh.Tokens = mh.Tokens.Add(call.Tokens)
}

// modelHourIndex is the index of model's hour in the modelHourly of the
// provider at index i of s.c.Providers, which it adds to.
func (s *costSum) modelHourIndex(i int, model string, hour time.Time) int {
	key := modelHour{provider: i, model: model, hour: hour.Unix()}
	j, ok := s.modelHours[key]
	if !ok {
		p := &s.c.Providers[i]
		p.modelHourly = append(p.modelHourly, ModelHourCost{Model: model, HourCost: HourCost{Hour: hour}})
		j = len(p.modelHourly) - 1
		s.modelHours[key] = j
	}
	return j
}

// providerIndex is the index of provider name in s.c.Providers, which it
// adds to.
func (s *costSum) providerIndex(name string, priced bool) int {
	i, ok := s.providers[name]
	if !ok {
		s.c.Providers = append(s.c.Providers, ProviderCost{Provider: name, Priced: priced})
		i = len(s.c.Providers) - 1
		s.providers[name] = i
	}
	return i
}

// providerHourIndex is the index of hour in the hourly of the provider at
// index i of s.c.Providers, which it adds to.
func (s *costSum) providerHourIndex(i int, hour time.Time) int {
	key := providerHour{provider: i, hour: hour.Unix()}
	j, ok := s.providerHours[key]
	if !ok {
		p := &s.c.Providers[i]
		p.hourly = append(p.hourly, HourCost{Hour: hour})
		j = len(p.hourly) - 1
		s.providerHours[key] = j
	}
	return j
}

// sorted puts the models and hours in order.
func (c SessionCost) sorted() SessionCost {
	if c.Models == nil {
		c.Models = []ModelCost{}
	}
	if c.Hourly == nil {
		c.Hourly = []HourCost{}
	}
	slices.SortStableFunc(c.Models, func(a, b ModelCost) int {
		switch {
		case a.USD > b.USD:
			return -1
		case a.USD < b.USD:
			return 1
		}
		return strings.Compare(a.Model, b.Model)
	})
	slices.SortFunc(c.Hourly, byHour)
	if c.Providers == nil {
		c.Providers = []ProviderCost{}
	}
	slices.SortStableFunc(c.Providers, func(a, b ProviderCost) int {
		switch {
		case a.USD > b.USD:
			return -1
		case a.USD < b.USD:
			return 1
		}
		if ta, tb := tokenTotal(a.Tokens), tokenTotal(b.Tokens); ta != tb {
			return tb - ta
		}
		return strings.Compare(a.Provider, b.Provider)
	})
	for _, p := range c.Providers {
		slices.SortFunc(p.hourly, byHour)
		slices.SortFunc(p.modelHourly, func(a, b ModelHourCost) int {
			if n := a.Hour.Compare(b.Hour); n != 0 {
				return n
			}
			return strings.Compare(a.Model, b.Model)
		})
	}
	return c
}

// byHour orders hours by their start.
func byHour(a, b HourCost) int { return a.Hour.Compare(b.Hour) }

// tokenTotal is how many tokens t counts, of every kind.
func tokenTotal(t pricing.Tokens) int {
	return t.Input + t.CacheRead + t.CacheWrite + t.CacheWrite1h + t.Output
}

// merge counts what c, a sum of calls, counts.
func (s *costSum) merge(c SessionCost) {
	s.c.USD += c.USD
	s.c.Tokens = s.c.Tokens.Add(c.Tokens)
	s.c.Calls += c.Calls
	for _, m := range c.Models {
		i, ok := s.models[m.Model]
		if !ok {
			s.c.Models = append(s.c.Models, ModelCost{Model: m.Model, Priced: m.Priced})
			i = len(s.c.Models) - 1
			s.models[m.Model] = i
		}
		sm := &s.c.Models[i]
		sm.Priced = sm.Priced && m.Priced
		sm.USD += m.USD
		sm.Tokens = sm.Tokens.Add(m.Tokens)
		sm.Calls += m.Calls
	}
	for _, h := range c.Hourly {
		j, ok := s.hours[h.Hour.Unix()]
		if !ok {
			s.c.Hourly = append(s.c.Hourly, HourCost{Hour: h.Hour})
			j = len(s.c.Hourly) - 1
			s.hours[h.Hour.Unix()] = j
		}
		sh := &s.c.Hourly[j]
		sh.USD += h.USD
		sh.Tokens = sh.Tokens.Add(h.Tokens)
	}
	for _, p := range c.Providers {
		i := s.providerIndex(p.Provider, p.Priced)
		sp := &s.c.Providers[i]
		sp.Priced = sp.Priced && p.Priced
		sp.USD += p.USD
		sp.Tokens = sp.Tokens.Add(p.Tokens)
		sp.Calls += p.Calls
		for _, h := range p.hourly {
			j := s.providerHourIndex(i, h.Hour)
			sh := &s.c.Providers[i].hourly[j]
			sh.USD += h.USD
			sh.Tokens = sh.Tokens.Add(h.Tokens)
		}
		for _, h := range p.modelHourly {
			j := s.modelHourIndex(i, h.Model, h.Hour)
			sh := &s.c.Providers[i].modelHourly[j]
			sh.USD += h.USD
			sh.Tokens = sh.Tokens.Add(h.Tokens)
		}
	}
	s.provider = -1
}

func newCostSum() costSum {
	return costSum{
		models: make(map[string]int), hours: make(map[int64]int),
		providers: make(map[string]int), providerHours: make(map[providerHour]int), modelHours: make(map[modelHour]int),
		model: -1, hour: -1, provider: -1, providerHour: -1,
	}
}

// CostOf sums calls.
func CostOf(calls []ModelCall) SessionCost {
	sum := newCostSum()
	for _, call := range calls {
		sum.add(call)
	}
	return sum.c.sorted()
}

// DirectoryCost is what each session of a directory spent, and all of them.
type DirectoryCost struct {
	// Sessions maps a session's ID to its calls, its subagents' included.
	// A call a fork copied from an earlier session counts in that one.
	Sessions map[string][]ModelCall
	// Total is what the sessions' costs add up to.
	Total SessionCost
	// costs are what each session spent.
	costs map[string]SessionCost
}

// Cost is what session id spent.
func (d DirectoryCost) Cost(id string) SessionCost {
	if c, ok := d.costs[id]; ok {
		return c
	}
	return CostOf(d.Sessions[id])
}

// CallsDigest identifies calls, in order, so a client that has them can
// ask for the ones after them only: FNV-1a over each call's time, model,
// tokens, cost, subagent and provider, a line each
// ("%d|%s|%d|%d|%d|%d|%d|%x|%s|%t\n" of them, with "|%s" of the provider
// before the newline when it isn't the agent's own: the digests of calls
// before providers stay theirs). Empty for none. A chat asks for it on every turn, of sessions
// of tens of thousands of calls: the lines are written into one buffer.
func CallsDigest(calls []ModelCall) string {
	if len(calls) == 0 {
		return ""
	}
	h := fnv.New64a()
	var line []byte
	for _, call := range calls {
		t := call.Tokens
		line = strconv.AppendInt(line[:0], call.Time.UnixNano(), 10)
		line = append(append(line, '|'), call.Model...)
		for _, n := range [...]int{t.Input, t.CacheRead, t.CacheWrite, t.CacheWrite1h, t.Output} {
			line = strconv.AppendInt(append(line, '|'), int64(n), 10)
		}
		line = strconv.AppendUint(append(line, '|'), math.Float64bits(call.USD), 16)
		line = append(append(line, '|'), call.SubagentID...)
		line = strconv.AppendBool(append(line, '|'), call.Unitemized)
		if call.Provider != "" {
			line = append(append(line, '|'), call.Provider...)
		}
		_, _ = h.Write(append(line, '\n'))
	}
	return strconv.FormatUint(h.Sum64(), 16)
}
