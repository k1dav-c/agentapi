package activity

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hub/usage"
	"github.com/coder/agentapi/lib/hubdb"
)

// Activity and the year in review answer as the activity ledger of 6.1
// did (testdata/ledger-golden.json, which it wrote from the scenario's
// events), now that they read the usage history: on a hub that records the
// events itself, and on a database the ledger left, migrated.

// golden is what the ledger answered, by "activity <at> <zone>" and
// "wrapped <at> <zone> <year>".
func golden(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "ledger-golden.json"))
	require.NoError(t, err)
	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &out))
	return out
}

// subjectOf is the scenario's instance n as the usage history has it.
func subjectOf(n int) usage.Subject {
	i := scenarioInstances[n]
	return usage.Subject{ID: i.id, Name: i.name, Agent: i.agent}
}

// scenarioWorking is the work going on at at, as the hub has it.
func scenarioWorking(at time.Time) map[string]usage.Working {
	working := map[string]usage.Working{}
	for id, since := range scenarioOngoing(at) {
		for n, i := range scenarioInstances {
			if i.id == id {
				working[id] = usage.Working{Since: since, Subject: subjectOf(n)}
			}
		}
	}
	return working
}

// lag is what the ledger's breakdown didn't have yet at at, by key
// (agent/<type>, project/<name>), that the history's has: the spend of
// the hours a summary could still list (the last 48 hours, which the
// ledger added to the breakdown only once final) and the work going on.
func lag(events []scenarioEvent, at time.Time) map[string]activityRow {
	latest := map[string]map[int64]float64{}
	owner := map[string]int{}
	var folded time.Time
	for _, e := range events {
		if e.at.After(at) || e.kind != eventSpend {
			continue
		}
		folded = e.at
		owner[e.scope] = e.instance
		if latest[e.scope] == nil {
			latest[e.scope] = map[int64]float64{}
		}
		for _, h := range e.hours {
			latest[e.scope][h.Hour.Unix()] = h.USD
		}
	}
	out := map[string]activityRow{}
	add := func(n int, work int64, usd float64) {
		i := scenarioInstances[n]
		agent := "agent/" + string(i.agent)
		if i.agent == "x-agent" {
			agent = "agent/other"
		}
		project := "project/" + i.name
		if i.name == "" {
			project = "project/" + i.id
		}
		for _, key := range []string{agent, project} {
			r := out[key]
			r.work += work
			r.usd += usd
			out[key] = r
		}
	}
	for scope, hours := range latest {
		for hour, usd := range hours {
			if hour >= folded.Add(-48*time.Hour).Unix() {
				add(owner[scope], 0, usd)
			}
		}
	}
	for id, since := range scenarioOngoing(at) {
		for n, i := range scenarioInstances {
			if i.id != id {
				continue
			}
			for _, e := range events {
				if e.kind == eventWork && e.instance == n && !e.at.After(at) && e.end.After(since) {
					since = e.end
				}
			}
			add(n, int64(at.Sub(since)/time.Second), 0)
		}
	}
	return out
}

// compare checks a's answers at at against the ledger's, the breakdown
// with what lag says it lacked.
// live says the history recorded the events itself: its breakdown began
// with its first hour.
func compare(t *testing.T, a *Activity, want map[string]json.RawMessage, at time.Time, lacked map[string]activityRow, live bool) {
	t.Helper()
	working := scenarioWorking(at)
	for _, zone := range scenarioZones {
		loc, err := time.LoadLocation(zone)
		require.NoError(t, err)
		key := fmt.Sprintf("activity %s %s", at.Format(time.RFC3339), zone)
		days, err := a.days(loc, maxActivityDays, at, working)
		require.NoError(t, err)
		var ledger activityBody
		require.NoError(t, json.Unmarshal(want[key], &ledger))
		assert.Equal(t, ledger, days, key)

		for _, year := range []int{at.In(loc).Year(), at.In(loc).Year() - 1} {
			key := fmt.Sprintf("wrapped %s %s %d", at.Format(time.RFC3339), zone, year)
			body, err := a.wrapped(loc, year, at, working)
			require.NoError(t, err)
			var ledger wrappedBody
			require.NoError(t, json.Unmarshal(want[key], &ledger))
			if len(ledger.Days) > 0 {
				for n, agent := range ledger.Agents {
					l := lacked["agent/"+agent.Agent]
					ledger.Agents[n].WorkSeconds += l.work
					ledger.Agents[n].USD = roundUSD(agent.USD + l.usd)
				}
				for n, project := range ledger.Projects {
					l := lacked["project/"+project.Name]
					ledger.Projects[n].WorkSeconds += l.work
					ledger.Projects[n].USD = roundUSD(project.USD + l.usd)
				}
			}
			if live && zone == "America/Los_Angeles" && ledger.BreakdownSince != "" {
				// The ledger's breakdown began with its first row's UTC day;
				// the history's with its first hour, 16:00 the day before in
				// Los Angeles.
				assert.Equal(t, "2026-02-01", ledger.BreakdownSince)
				ledger.BreakdownSince = "2026-01-31"
			}
			assert.Equal(t, ledger, body, key)
		}
	}
}

// A hub that records the scenario in the usage history answers as the
// ledger did; its breakdown adds the spend of the last 48 hours and the
// work going on, which the ledger's added later.
func TestLedgerAnswersFromHistory(t *testing.T) {
	want := golden(t)
	a, u, _, closeAll := openActivity(t, t.TempDir(), scenarioStart)
	defer func() { require.NoError(t, closeAll()) }()
	events := scenarioEvents(scenarioEnd)
	fed := 0
	feed := func(until time.Time) {
		for ; fed < len(events) && !events[fed].at.After(until); fed++ {
			e := events[fed]
			switch e.kind {
			case eventWork:
				u.AddWork(subjectOf(e.instance), e.start, e.end, e.at)
			case eventSpend:
				u.SetSpend(e.scope, subjectOf(e.instance), e.hours, e.at)
			case eventBoard:
				a.Counts.countJobs(e.board, e.at)
			}
		}
	}
	feed(scenarioMid)
	compare(t, a, want, scenarioMid, lag(events, scenarioMid), true)
	feed(scenarioEnd)
	compare(t, a, want, scenarioEnd, lag(events, scenarioEnd), true)
}

// A database the ledger left (testdata/ledger-6.1.sql, at 6.1's schema),
// migrated, answers as the ledger did; the history's own record of the
// last 7 days of work, which a hub replays from its instances' spans at
// its first start, counts once. Its breakdown adds the work going on.
func TestLedgerMigrates(t *testing.T) {
	want := golden(t)
	dir := t.TempDir()
	dump, err := os.ReadFile(filepath.Join("testdata", "ledger-6.1.sql"))
	require.NoError(t, err)
	raw, err := sql.Open("sqlite", filepath.Join(dir, hubdb.FileName))
	require.NoError(t, err)
	tx, err := raw.Begin()
	require.NoError(t, err)
	for _, statement := range strings.Split(string(dump), ";\n") {
		if strings.TrimSpace(statement) != "" && !strings.HasPrefix(statement, "PRAGMA") {
			_, err := tx.Exec(statement)
			require.NoError(t, err, statement)
		}
	}
	require.NoError(t, tx.Commit())
	_, err = raw.Exec(string(dump[strings.LastIndex(string(dump), "PRAGMA"):]))
	require.NoError(t, err)
	require.NoError(t, raw.Close())

	a, u, db, closeAll := openActivity(t, dir, scenarioEnd)
	defer func() { require.NoError(t, closeAll()) }()
	for _, table := range []string{"activity_hours", "activity_recent", "activity_counted", "activity_by", "activity_scopes", "activity_jobs"} {
		var n int
		require.NoError(t, db.SQL().QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", table).Scan(&n))
		assert.Zero(t, n, "%s is gone", table)
	}
	// The first start replays the instances' spans of the last 7 days.
	events := scenarioEvents(scenarioEnd)
	for _, e := range events {
		if e.kind == eventWork && e.end.After(scenarioEnd.Add(-7*24*time.Hour)) {
			u.AddWork(subjectOf(e.instance), e.start, e.end, scenarioEnd)
		}
	}
	lacked := map[string]activityRow{}
	for key, l := range lag(events, scenarioEnd) {
		lacked[key] = activityRow{work: l.work}
	}
	compare(t, a, want, scenarioEnd, lacked, false)

	// The counter goes on from where the ledger's stood.
	a.Counts.mu.Lock()
	tracked, jobs := a.Counts.jobsTracked, len(a.Counts.jobs)
	a.Counts.mu.Unlock()
	assert.True(t, tracked)
	assert.NotZero(t, jobs)
}
