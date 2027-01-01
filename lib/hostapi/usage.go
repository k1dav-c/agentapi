package hostapi

import (
	"time"

	"github.com/coder/agentapi/lib/instanceapi"
)

// The usage report of agentapi host: what every session of Claude Code, Codex
// and Pi on its machine spent, Tendyard's or not, by spend scope, signed
// with the machine's key. Only figures: no prompt, title or file.

// UsageReportPath is the hub's route that takes a machine's usage
// report (UsageReport), signed with the machine's key.
const UsageReportPath = "/api/usage/report"

// UsageHours is how many hours a report lists of each scope, the hour
// under way included.
const UsageHours = 48

// UsageReport is POST UsageReportPath: some of the machine's scopes, or
// the days the hub asked for.
type UsageReport struct {
	Machine string       `json:"machine" doc:"The machine, as it joined the hub; its key signs the report."`
	Scopes  []UsageScope `json:"scopes" nullable:"false" doc:"Scopes of the machine's sessions."`
}

// UsageScope is what one spend scope of the machine spent: the sessions of
// one agent in one working directory, whose logs are in one place, as a
// Tendyard instance there would count them.
type UsageScope struct {
	Scope     string `json:"scope" doc:"The scope, as a Tendyard instance of the agent in the directory reports it."`
	Agent     string `json:"agent" doc:"The agent: claude, codex or pi."`
	Directory string `json:"directory" doc:"The working directory's last element (its name), not its path."`
	// Day and Week are the spend of the last 24 hours and 7 days.
	DayUSD     float64                   `json:"day_usd" doc:"API-equivalent cost in USD of the last 24 hours, to the cent."`
	WeekUSD    float64                   `json:"week_usd" doc:"API-equivalent cost in USD of the last 7 days, to the cent."`
	DayTokens  instanceapi.SummaryTokens `json:"day_tokens" doc:"The tokens of the last 24 hours."`
	WeekTokens instanceapi.SummaryTokens `json:"week_tokens" doc:"The tokens of the last 7 days."`
	// Hours are the last UsageHours hours with calls, each split by
	// provider and model.
	Hours []instanceapi.SummaryHour `json:"hours,omitempty" doc:"The last 48 hours with calls, the one under way included, each split by provider and model."`
	// Days answer UsageReportResponse.Backfill: the UTC days from its From
	// and before its Before, as GET /spend/history counts them.
	Days []instanceapi.SpendHistoryDay `json:"days,omitempty" doc:"The UTC days with calls before the hub's backfill time for the scope, when the hub asked for them."`
	// DaysFrom is the From the days count from, said back: an agentapi host
	// before 6.2 doesn't take From and leaves it out.
	DaysFrom *time.Time `json:"days_from,omitempty" doc:"The from the days count the calls from, when the hub asked for one."`
}

// UsageReportResponse is the hub's answer: the scopes whose earlier days
// it wants, and those it refused.
type UsageReportResponse struct {
	Backfill []UsageBackfill `json:"backfill" nullable:"false" doc:"The scopes whose days before before the hub wants, in a report of their days."`
	Refused  []string        `json:"refused" nullable:"false" doc:"The scopes the hub refused: another machine's."`
}

// UsageBackfill asks for a scope's days before Before, and with From,
// those of the hours from it: hours the hub missed.
type UsageBackfill struct {
	Scope  string     `json:"scope" doc:"The scope."`
	From   *time.Time `json:"from,omitempty" doc:"Count the calls made from this hour on only: the first hour the hub missed."`
	Before time.Time  `json:"before" doc:"Count the calls made before this hour only: the hub has the hours from it on."`
}
