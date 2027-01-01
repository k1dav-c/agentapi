package tasks

import (
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// Counts are how many tasks ended, and how.
type Counts struct {
	Completed, Failed, Limited int64
	// HandedOut are those of them all handed out from the hub's page.
	HandedOut int64
}

// EndedBetween counts the cards of the tasks that ended from from up to to,
// by agent type. A deleted card, which kept nothing, doesn't count.
func (t *Tasks) EndedBetween(from, to time.Time) (map[string]Counts, error) {
	counts := map[string]Counts{}
	if t.db == nil {
		return counts, nil
	}
	err := hubdb.Each(t.db.SQL(), `SELECT agent, status, count(*), sum(handed_at > 0) FROM task_cards
WHERE scope = ? AND deleted_at = 0 AND ended_at >= ? AND ended_at < ? GROUP BY agent, status`, func(scan func(...any) error) error {
		var agent, status string
		var n, handed int64
		if err := scan(&agent, &status, &n, &handed); err != nil {
			return err
		}
		c := counts[agent]
		switch instanceapi.TaskStatus(status) {
		case instanceapi.TaskStatusCompleted:
			c.Completed += n
		case instanceapi.TaskStatusFailed:
			c.Failed += n
		case instanceapi.TaskStatusLimited:
			c.Limited += n
		case instanceapi.TaskStatusRunning:
			return nil
		default:
			return nil
		}
		c.HandedOut += handed
		counts[agent] = c
		return nil
	}, scopePersonal, from.UnixMilli(), to.UnixMilli())
	return counts, err
}
