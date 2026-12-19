package instanceapi

import "time"

// SpendHistory is GET /spend/history: what the agent's sessions in the
// working directory spent each UTC day, as far back as their logs go, for a
// hub that keeps the usage beyond the summary's 25 hours. The hub reads it
// once per scope, for the days before it recorded the scope's hours itself
// (before), and for the hours it missed (from and before).
type SpendHistory struct {
	Scope string `json:"scope" doc:"The scope of the sessions, as the summary's spend has it: AgentAPIs with one scope add up the same sessions."`
	// From is the from asked for, as counted (the start of its hour); nil
	// without one, and from AgentAPIs before 6.2, which count every call.
	From *time.Time `json:"from,omitempty" doc:"With from: the start of its hour, from which the days count the calls. AgentAPIs before 6.2 don't take from and leave it out."`
	// Days are the days with calls, the earliest first.
	Days []SpendHistoryDay `json:"days" nullable:"false" doc:"Each UTC day with calls, the earliest first, as far back as the logs go and days asks; with before, the calls made before it only."`
}

// SpendHistoryDay is what the sessions spent in one UTC day.
type SpendHistoryDay struct {
	Date   string              `json:"date" doc:"The day, in UTC, as YYYY-MM-DD."`
	USD    float64             `json:"usd" doc:"API-equivalent cost in USD of the day's calls, at list prices."`
	Tokens SummaryTokens       `json:"tokens" doc:"The tokens of the day's calls, models without a known price included."`
	Models []SummaryModelSpend `json:"models" nullable:"false" doc:"The day's calls by AgentAPI model provider and model, the provider first, then the model, in order of their IDs."`
}
