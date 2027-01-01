package usage

import "time"

// DaySpend is what the agents of a type spent on a model in a day.
type DaySpend struct {
	Agent, Model string
	// Custom says the model is of a provider the user set up, rather than
	// the agent's own.
	Custom                               bool
	USD                                  float64
	Input, Output, CacheWrite, CacheRead int64
}

// ownProvider is a split's provider when it is the agent's own.
const ownProvider = "default"

// OfDay is the spend of the UTC day start by agent type and model, and the
// seconds worked by agent type, with the spans going on (working) up to
// now. The import of the activity ledger, which has neither, is left out.
func (u *Usage) OfDay(start, now time.Time, working map[string]Working) ([]DaySpend, map[string]int64, error) {
	var spend []DaySpend
	work := map[string]int64{}
	err := u.scan(time.UTC, start.UTC(), start.UTC().AddDate(0, 0, 1), now, working, func(r row) {
		switch {
		case r.imported:
		case r.spend:
			spend = append(spend, DaySpend{
				Agent: r.sc.agent, Model: r.split.model, Custom: r.split.provider != ownProvider && r.split.provider != "",
				USD: r.usd, Input: r.input, Output: r.output, CacheWrite: r.cacheWrite, CacheRead: r.cacheRead,
			})
		case r.subject != nil:
			work[agentOf(*r.subject)] += r.work
		default:
			work[r.inst.agent] += r.work
		}
	})
	return spend, work, err
}
