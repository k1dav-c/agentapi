package activity

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestWriteLedgerGolden runs the scenario through the 6.1 activity ledger
// and writes what GET /api/activity and GET /api/wrapped answered, and the
// ledger's database, into testdata. AGENTAPI_TEST_WRITE_GOLDEN=1 runs it.
func TestWriteLedgerGolden(t *testing.T) {
	if os.Getenv("AGENTAPI_TEST_WRITE_GOLDEN") == "" {
		t.Skip("writes testdata")
	}
	dir := t.TempDir()
	db, err := openDB(dir)
	require.NoError(t, err)
	a, err := New(db, scenarioStart)
	require.NoError(t, err)
	golden := map[string]any{}
	read := func(at time.Time) {
		ongoing := scenarioOngoing(at)
		for _, zone := range scenarioZones {
			loc, err := time.LoadLocation(zone)
			require.NoError(t, err)
			golden[fmt.Sprintf("activity %s %s", at.Format(time.RFC3339), zone)] = a.days(loc, maxActivityDays, at, ongoing)
			for _, year := range []int{at.In(loc).Year(), at.In(loc).Year() - 1} {
				golden[fmt.Sprintf("wrapped %s %s %d", at.Format(time.RFC3339), zone, year)] = a.wrapped(loc, year, at, ongoing)
			}
		}
	}
	feed := func(events []scenarioEvent) {
		for _, e := range events {
			switch e.kind {
			case eventWork:
				i := scenarioInstances[e.instance]
				a.AddWork(WhoOf(i.id, i.name, i.agent), e.start, e.end, e.at)
			case eventSpend:
				i := scenarioInstances[e.instance]
				a.SetSpend(e.scope, WhoOf(i.id, i.name, i.agent), e.hours, e.at)
			case eventBoard:
				a.countJobs(e.board, e.at)
			}
		}
	}
	events := scenarioEvents(scenarioEnd)
	mid := 0
	for mid < len(events) && !events[mid].at.After(scenarioMid) {
		mid++
	}
	feed(events[:mid])
	read(scenarioMid)
	feed(events[mid:])
	read(scenarioEnd)
	require.NoError(t, a.Close())

	data, err := json.MarshalIndent(golden, "", " ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join("testdata", "ledger-golden.json"), append(data, '\n'), 0o644))

	// The database as the 6.1 hub left it: its schema and the ledger's rows.
	var dump strings.Builder
	q := db.SQL()
	var version int
	require.NoError(t, q.QueryRow("PRAGMA user_version").Scan(&version))
	rows, err := q.Query("SELECT sql FROM sqlite_master WHERE sql IS NOT NULL ORDER BY rowid")
	require.NoError(t, err)
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s))
		dump.WriteString(s + ";\n")
	}
	require.NoError(t, rows.Close())
	for _, table := range []string{"meta", "activity_hours", "activity_recent", "activity_counted", "activity_by", "activity_scopes", "activity_jobs"} {
		rows, err := q.Query("SELECT * FROM " + table + " ORDER BY 1, 2")
		require.NoError(t, err)
		cols, err := rows.Columns()
		require.NoError(t, err)
		for rows.Next() {
			values := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			require.NoError(t, rows.Scan(ptrs...))
			lits := make([]string, len(values))
			for i, v := range values {
				switch v := v.(type) {
				case string:
					lits[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
				case []byte:
					lits[i] = "'" + strings.ReplaceAll(string(v), "'", "''") + "'"
				case float64:
					lits[i] = fmt.Sprintf("%v", v)
					if !strings.ContainsAny(lits[i], ".e") {
						lits[i] += ".0"
					}
				default:
					lits[i] = fmt.Sprint(v)
				}
			}
			fmt.Fprintf(&dump, "INSERT INTO %s VALUES (%s);\n", table, strings.Join(lits, ", "))
		}
		require.NoError(t, rows.Close())
	}
	fmt.Fprintf(&dump, "PRAGMA user_version = %d;\n", version)
	require.NoError(t, db.Close())
	require.NoError(t, os.WriteFile(filepath.Join("testdata", "ledger-6.1.sql"), []byte(dump.String()), 0o644))
}
