package tasks

import (
	"errors"
	"fmt"
	"time"

	_ "time/tzdata"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// stacks is every kept card of a scope with its place among its instance's,
// the newest first, and whether it is queued or running; without those a
// later round did again. A reviewed card isn't running, whatever it says:
// its instance went without a word.
const stacks = `SELECT id, instance, status, review, handed_at,
	status IN ('queued', 'running') AND review = '' AS active,
	row_number() OVER (PARTITION BY instance ORDER BY started_at DESC, id) AS place
FROM task_cards WHERE scope = ? AND deleted_at = 0` + latestCards

// addEarlier says on each instance's newest card in list what is under it.
func (t *Tasks) addEarlier(list []TaskSummary) error {
	earlier := map[string]TaskEarlier{}
	err := hubdb.Each(t.db.SQL(), `SELECT max(CASE WHEN place = 1 THEN id END),
	sum(place > 1 AND NOT active),
	sum(place > 1 AND NOT active AND status IN ('failed', 'limited') AND review = ''),
	sum(place > 1 AND NOT active AND status = 'completed' AND handed_at != 0 AND review NOT IN ('accepted', 'abandoned'))
FROM (`+stacks+`) GROUP BY instance`, func(scan func(...any) error) error {
		var newest string
		var e TaskEarlier
		if err := scan(&newest, &e.Count, &e.Failed, &e.ToReview); err != nil {
			return err
		}
		earlier[newest] = e
		return nil
	}, scopePersonal)
	if err != nil {
		return fmt.Errorf("count the earlier tasks: %w", err)
	}
	for i := range list {
		if e := earlier[list[i].ID]; e.Count > 0 {
			list[i].Earlier = &e
		}
	}
	return nil
}

// overviewDays is how many days TasksOverview has, today included.
const overviewDays = 7

// TasksOverview is GET /api/tasks/overview: where the tasks stand, and what
// ended on each of the last days.
type TasksOverview struct {
	Running  int        `json:"running" doc:"The tasks an agent works on now."`
	ToReview int        `json:"to_review" doc:"Those the user handed out and neither accepted nor abandoned yet: what handed=open lists."`
	Days     []TasksDay `json:"days" nullable:"false" doc:"The last 7 days, the earliest first and today last."`
}

// TasksDay is what ended on a day. Deleted cards, which kept nothing, don't
// count.
type TasksDay struct {
	Date      string  `json:"date" doc:"The day, as YYYY-MM-DD in the time zone asked for."`
	Completed int     `json:"completed"`
	Failed    int     `json:"failed"`
	Limited   int     `json:"limited" doc:"Those a usage limit stopped."`
	Seconds   int64   `json:"seconds" doc:"How long they took, added up."`
	USD       float64 `json:"usd" doc:"What they cost, at list prices."`
}

// Overview sums the cards up, the days in loc.
func (t *Tasks) Overview(loc *time.Location, now time.Time, instances Instances) (TasksOverview, error) {
	year, month, day := now.In(loc).Date()
	o := TasksOverview{Days: make([]TasksDay, overviewDays)}
	// Where each day starts: one isn't always 24 hours.
	starts := make([]time.Time, overviewDays)
	for i := range o.Days {
		starts[i] = time.Date(year, month, day-overviewDays+1+i, 0, 0, 0, 0, loc)
		o.Days[i].Date = starts[i].Format(time.DateOnly)
	}
	if t.db == nil {
		return o, nil
	}
	err := hubdb.Each(t.db.SQL(), `SELECT status, started_at, ended_at, CASE WHEN cost = '' THEN 0.0 ELSE coalesce(json_extract(cost, '$.usd'), 0.0) END
FROM task_cards WHERE scope = ? AND deleted_at = 0 AND ended_at >= ?`, func(scan func(...any) error) error {
		var status string
		var started, ended int64
		var usd float64
		if err := scan(&status, &started, &ended, &usd); err != nil {
			return err
		}
		i := overviewDays - 1
		for i > 0 && ended < starts[i].UnixMilli() {
			i--
		}
		d := &o.Days[i]
		switch instanceapi.TaskStatus(status) {
		case instanceapi.TaskStatusCompleted:
			d.Completed++
		case instanceapi.TaskStatusFailed:
			d.Failed++
		case instanceapi.TaskStatusLimited:
			d.Limited++
		case instanceapi.TaskStatusRunning:
			return nil
		default:
			return nil
		}
		d.Seconds += max(0, ended-started) / 1000
		d.USD += usd
		return nil
	}, scopePersonal, starts[0].UnixMilli())
	if err != nil {
		return o, fmt.Errorf("count the tasks: %w", err)
	}
	type run struct {
		id, serverID string
		started      int64
	}
	var running []run
	err = hubdb.Each(t.db.SQL(), "SELECT instance, server_id, started_at FROM task_cards WHERE scope = ? AND deleted_at = 0 AND status = ?", func(scan func(...any) error) error {
		var r run
		if err := scan(&r.id, &r.serverID, &r.started); err != nil {
			return err
		}
		running = append(running, r)
		return nil
	}, scopePersonal, instanceapi.TaskStatusRunning)
	if err != nil {
		return o, fmt.Errorf("count the running tasks: %w", err)
	}
	// Not while the rows are read: that holds the database's connection.
	for _, r := range running {
		if !instances.gone(string(instanceapi.TaskStatusRunning), r.id, r.serverID, time.UnixMilli(r.started), now) {
			o.Running++
		}
	}
	if err := t.db.SQL().QueryRow("SELECT count(*) FROM task_cards WHERE scope = ?"+openCards, scopePersonal).Scan(&o.ToReview); err != nil {
		return o, fmt.Errorf("count the tasks to review: %w", err)
	}
	return o, nil
}

// timeZone is the time zone tz names, UTC when it is empty.
func timeZone(tz string) (*time.Location, error) {
	loc, err := time.LoadLocation(tz)
	if err != nil || tz == "Local" {
		return nil, errors.New("tz must name a time zone, such as Asia/Taipei")
	}
	return loc, nil
}
