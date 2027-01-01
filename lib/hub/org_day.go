package hub

import (
	"time"

	"github.com/coder/agentapi/lib/insights"
	"github.com/coder/agentapi/lib/orgstats"
)

// orgDay is what the hub reports of a UTC day to its person's organization
// (lib/hub/orgreport): all of it, and nothing else, so what leaves the hub
// is decided here and by orgstats.Day's fields.
func (h *Hub) orgDay(name string, now time.Time) (orgstats.Day, error) {
	day := orgstats.Day{Day: name, Usage: []orgstats.Usage{}, Work: []orgstats.Work{}, Tasks: []orgstats.Tasks{}, Features: []orgstats.Feature{}}
	start, err := time.Parse(time.DateOnly, name)
	if err != nil {
		return day, err
	}
	_, working := h.store.workingNow()
	spend, work, err := h.usage.OfDay(start, now, working)
	if err != nil {
		return day, err
	}
	// By the names as they are reported: two custom models are one other.
	type model struct {
		agent insights.Agent
		name  string
	}
	models := map[model]int{}
	for _, s := range spend {
		k := model{orgstats.AgentName(s.Agent), orgstats.ModelName(s.Model)}
		if s.Custom {
			k.name = orgstats.ModelOther
		}
		i, ok := models[k]
		if !ok {
			i = len(day.Usage)
			models[k] = i
			day.Usage = append(day.Usage, orgstats.Usage{Agent: k.agent, Model: k.name})
		}
		u := &day.Usage[i]
		u.USD += s.USD
		u.Input += s.Input
		u.Output += s.Output
		u.CacheWrite += s.CacheWrite
		u.CacheRead += s.CacheRead
	}
	seconds := map[insights.Agent]int64{}
	for agent, n := range work {
		seconds[orgstats.AgentName(agent)] += n
	}
	for agent, n := range seconds {
		day.Work = append(day.Work, orgstats.Work{Agent: agent, Seconds: n})
	}
	counts, err := h.tasks.EndedBetween(start, start.AddDate(0, 0, 1))
	if err != nil {
		return day, err
	}
	tasks := map[insights.Agent]orgstats.Tasks{}
	for agent, c := range counts {
		t := tasks[orgstats.AgentName(agent)]
		t.Completed += c.Completed
		t.Failed += c.Failed
		t.Limited += c.Limited
		t.HandedOut += c.HandedOut
		tasks[orgstats.AgentName(agent)] = t
	}
	for agent, t := range tasks {
		t.Agent = agent
		day.Tasks = append(day.Tasks, t)
	}
	features := map[orgstats.Feature]int64{}
	for _, r := range h.insights.OfDay(name) {
		features[orgstats.Feature{Name: r.Name, Surface: r.Surface, Device: r.Device, Agent: r.Agent, Result: r.Result, Variant: r.Variant, Error: r.Error}] += r.Count
	}
	for f, n := range features {
		f.Count = n
		day.Features = append(day.Features, f)
	}
	day.Sort()
	return day, nil
}
