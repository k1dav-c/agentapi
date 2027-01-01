package hubdb

import (
	"database/sql"
	"errors"
	"fmt"
)

// migrations take the schema from version i to i+1, so migrations[0]
// creates it; PRAGMA user_version holds the version, in place of the
// versions the hub's JSON files had. A change to the schema is a new
// migration at the end: one that ran never changes.
var migrations = []string{
	`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
-- Small documents, written whole: the settings, the push devices, the
-- providers, OpenRouter's models, the dispatch's machines and jobs, the
-- GitHub App. Each is the JSON its file had, with that file's version.
CREATE TABLE documents (name TEXT PRIMARY KEY, version INTEGER NOT NULL, data BLOB NOT NULL);
-- The instances: record is the JSON of what the file kept of each (hub.Record).
CREATE TABLE instances (
	id TEXT PRIMARY KEY,
	record TEXT NOT NULL,
	stopped INTEGER NOT NULL DEFAULT 0,
	activity TEXT NOT NULL DEFAULT '',
	confirmed_url TEXT NOT NULL DEFAULT '',
	work_since INTEGER NOT NULL DEFAULT 0
);
-- The spans of work the hub saw of each, in Unix seconds.
CREATE TABLE work_spans (
	instance_id TEXT NOT NULL REFERENCES instances(id) ON DELETE CASCADE,
	start INTEGER NOT NULL,
	end INTEGER NOT NULL,
	PRIMARY KEY (instance_id, start)
) WITHOUT ROWID;
-- The activity: the hours' totals, each scope's hours that may still
-- change, how far each instance's work is counted, the breakdown by UTC day,
-- whose each scope is, and what the dispatch's counter last counted of each
-- job.
CREATE TABLE activity_hours (
	at INTEGER PRIMARY KEY, work INTEGER NOT NULL, usd REAL NOT NULL,
	input INTEGER NOT NULL, output INTEGER NOT NULL, cache_write INTEGER NOT NULL, cache_read INTEGER NOT NULL
);
CREATE TABLE activity_recent (
	scope TEXT NOT NULL, at INTEGER NOT NULL, usd REAL NOT NULL,
	input INTEGER NOT NULL, output INTEGER NOT NULL, cache_write INTEGER NOT NULL, cache_read INTEGER NOT NULL,
	PRIMARY KEY (scope, at)
) WITHOUT ROWID;
CREATE TABLE activity_counted (instance_id TEXT PRIMARY KEY, end INTEGER NOT NULL);
CREATE TABLE activity_by (
	key TEXT NOT NULL, day INTEGER NOT NULL, work INTEGER NOT NULL, usd REAL NOT NULL, count INTEGER NOT NULL,
	PRIMARY KEY (key, day)
) WITHOUT ROWID;
CREATE TABLE activity_scopes (scope TEXT PRIMARY KEY, agent TEXT NOT NULL, project TEXT NOT NULL);
CREATE TABLE activity_jobs (job TEXT PRIMARY KEY, round INTEGER NOT NULL, state TEXT NOT NULL, pr TEXT NOT NULL);
-- The webhook deliveries the hub took, until their signature expires.
CREATE TABLE deliveries (id TEXT PRIMARY KEY, expires INTEGER NOT NULL);
CREATE INDEX deliveries_expires ON deliveries (expires);`,
	// The usage history (lib/hub/usage): what each spend scope spent, by
	// model provider and model, hour by hour (UTC) for two weeks and day by
	// day after, and each instance's work time the same way. source says
	// who reported a row: instance (a Tendyard instance's summary) or
	// backfill (its session logs, read once); the scopes' machine and
	// source leave room for another reporter, such as a machine's
	// launcher.
	`CREATE TABLE usage_scopes (
	scope TEXT PRIMARY KEY, source TEXT NOT NULL, instance_id TEXT NOT NULL,
	machine TEXT NOT NULL, agent TEXT NOT NULL, name TEXT NOT NULL, grp TEXT NOT NULL,
	recorded_from INTEGER NOT NULL, backfilled INTEGER NOT NULL, updated INTEGER NOT NULL
);
CREATE TABLE usage_hours (
	scope TEXT NOT NULL, at INTEGER NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL, source TEXT NOT NULL,
	usd REAL NOT NULL, input INTEGER NOT NULL, output INTEGER NOT NULL, cache_write INTEGER NOT NULL, cache_read INTEGER NOT NULL,
	PRIMARY KEY (scope, at, provider, model)
) WITHOUT ROWID;
CREATE TABLE usage_days (
	scope TEXT NOT NULL, day INTEGER NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL, source TEXT NOT NULL,
	usd REAL NOT NULL, input INTEGER NOT NULL, output INTEGER NOT NULL, cache_write INTEGER NOT NULL, cache_read INTEGER NOT NULL,
	PRIMARY KEY (scope, day, provider, model, source)
) WITHOUT ROWID;
CREATE INDEX usage_hours_at ON usage_hours (at);
CREATE INDEX usage_days_day ON usage_days (day);
CREATE TABLE usage_instances (
	instance_id TEXT PRIMARY KEY, machine TEXT NOT NULL, agent TEXT NOT NULL, name TEXT NOT NULL, grp TEXT NOT NULL,
	counted INTEGER NOT NULL, updated INTEGER NOT NULL
);
CREATE TABLE usage_work_hours (instance_id TEXT NOT NULL, at INTEGER NOT NULL, seconds INTEGER NOT NULL, PRIMARY KEY (instance_id, at)) WITHOUT ROWID;
CREATE TABLE usage_work_days (instance_id TEXT NOT NULL, day INTEGER NOT NULL, seconds INTEGER NOT NULL, PRIMARY KEY (instance_id, day)) WITHOUT ROWID;`,
	// The subscription accounts' usage limits (lib/hub/limits): each
	// account's identity, the instances that use it and its windows now, as
	// JSON, and the windows' samples of the last 30 days, at most one per
	// window every 10 minutes.
	`CREATE TABLE limit_accounts (id TEXT PRIMARY KEY, record TEXT NOT NULL);
CREATE TABLE limit_samples (
	account_id TEXT NOT NULL,
	limit_id TEXT NOT NULL,
	observed_at INTEGER NOT NULL,
	used_percent REAL,
	resets_at INTEGER,
	status TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (account_id, limit_id, observed_at)
) WITHOUT ROWID;
CREATE INDEX limit_samples_observed ON limit_samples (observed_at);`,
	// The machines whose launcher reports their usage (lib/hub/usage):
	// when each last did.
	`CREATE TABLE usage_machines (machine TEXT PRIMARY KEY, reported INTEGER NOT NULL);`,
	// The usage history replaces the activity ledger (lib/hub/activity
	// reads it). The ledger's hours, which have no scope, provider or
	// model, go in once under the scope '' (source activity-import) and the
	// instance ''; the history counts each UTC day of them only for what its
	// own rows of the day don't have, so nothing counts twice. Its breakdown
	// by agent and project goes in usage_import_by, for the year in review
	// alone; the dispatch's counts and where its counter stands move to
	// dispatch_counts and dispatch_jobs. Each scope keeps the hour the hub
	// last heard of it (heard) and the windows it missed (gaps, JSON), to
	// fill them from the logs.
	`INSERT INTO usage_hours (scope, at, provider, model, source, usd, input, output, cache_write, cache_read)
SELECT '', at, '', '', 'activity-import', sum(usd), sum(input), sum(output), sum(cache_write), sum(cache_read)
FROM (SELECT at, usd, input, output, cache_write, cache_read FROM activity_hours
	UNION ALL SELECT at, usd, input, output, cache_write, cache_read FROM activity_recent)
GROUP BY at HAVING sum(usd) > 0 OR sum(input) + sum(output) + sum(cache_write) + sum(cache_read) > 0;
INSERT INTO usage_work_hours (instance_id, at, seconds) SELECT '', at, work FROM activity_hours WHERE work > 0;
CREATE TABLE usage_import_by (
	key TEXT NOT NULL, day INTEGER NOT NULL, work INTEGER NOT NULL, usd REAL NOT NULL,
	PRIMARY KEY (key, day)
) WITHOUT ROWID;
INSERT INTO usage_import_by (key, day, work, usd)
SELECT key, day, work, usd FROM activity_by WHERE (key LIKE 'agent/%' OR key LIKE 'project/%') AND (work > 0 OR usd > 0);
CREATE TABLE dispatch_counts (key TEXT NOT NULL, day INTEGER NOT NULL, count INTEGER NOT NULL, PRIMARY KEY (key, day)) WITHOUT ROWID;
INSERT INTO dispatch_counts (key, day, count) SELECT key, day, count FROM activity_by WHERE key LIKE 'dispatch/%' AND count > 0;
ALTER TABLE activity_jobs RENAME TO dispatch_jobs;
UPDATE meta SET key = 'dispatch_jobs_tracked' WHERE key = 'activity_jobs_tracked';
DROP TABLE activity_hours;
DROP TABLE activity_recent;
DROP TABLE activity_counted;
DROP TABLE activity_by;
DROP TABLE activity_scopes;
ALTER TABLE usage_scopes ADD COLUMN heard INTEGER NOT NULL DEFAULT 0;
ALTER TABLE usage_scopes ADD COLUMN gaps TEXT NOT NULL DEFAULT '';
UPDATE usage_scopes SET heard = coalesce((SELECT max(at) FROM usage_hours h WHERE h.scope = usage_scopes.scope), 0);`,
	// What a restart lost before: each launcher's latest figures of its
	// machine's scopes, the last 24 hours' and 7 days' (lib/hub/usage), kept
	// while they count (15 minutes); and the protocol drift the instances'
	// summaries reported (lib/hub/fleetdrift), by instance and by run of it
	// (server_id), whose count restarts with the run, for 30 days.
	`CREATE TABLE usage_machine_scopes (
	machine TEXT NOT NULL, scope TEXT NOT NULL, agent TEXT NOT NULL, name TEXT NOT NULL, reported INTEGER NOT NULL,
	day_usd REAL NOT NULL, day_input INTEGER NOT NULL, day_output INTEGER NOT NULL, day_cache_write INTEGER NOT NULL, day_cache_read INTEGER NOT NULL,
	week_usd REAL NOT NULL, week_input INTEGER NOT NULL, week_output INTEGER NOT NULL, week_cache_write INTEGER NOT NULL, week_cache_read INTEGER NOT NULL,
	PRIMARY KEY (machine, scope)
) WITHOUT ROWID;
CREATE TABLE drift_entries (
	instance_id TEXT NOT NULL, server_id TEXT NOT NULL, kind TEXT NOT NULL, agent TEXT NOT NULL, version TEXT NOT NULL, key TEXT NOT NULL,
	count INTEGER NOT NULL, first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL,
	PRIMARY KEY (instance_id, server_id, kind, agent, version, key)
) WITHOUT ROWID;
CREATE INDEX drift_entries_last_seen ON drift_entries (last_seen);`,
	// The insights (lib/hub/insights): what the pages and the instances
	// recorded, counted by UTC day, event and its properties (no user, no
	// text), with the durations' sum and buckets (comma-separated counts),
	// for 90 days. Whether the hub takes them is the meta row
	// insights_enabled.
	`CREATE TABLE insights_days (
	day TEXT NOT NULL, name TEXT NOT NULL, surface TEXT NOT NULL, device TEXT NOT NULL, framed TEXT NOT NULL,
	agent TEXT NOT NULL, result TEXT NOT NULL, variant TEXT NOT NULL, error TEXT NOT NULL,
	count INTEGER NOT NULL, sum_ms INTEGER NOT NULL, buckets TEXT NOT NULL,
	PRIMARY KEY (day, name, surface, device, framed, agent, result, variant, error)
) WITHOUT ROWID;`,
	// The task cards (lib/hub/tasks): each task an instance worked on, with
	// its prompt and reply, kept until the user deletes it, which empties
	// the row but for its times; and what happened to each, only ever added
	// to. Times are Unix milliseconds, 0 for none. Whether the hub keeps
	// them is the meta row tasks_enabled.
	`CREATE TABLE task_cards (
	id TEXT PRIMARY KEY, scope TEXT NOT NULL, instance TEXT NOT NULL, instance_name TEXT NOT NULL, machine TEXT NOT NULL,
	server_id TEXT NOT NULL DEFAULT '',
	agent TEXT NOT NULL, directory TEXT NOT NULL, session_id TEXT NOT NULL, session_name TEXT NOT NULL,
	message_id INTEGER NOT NULL, status TEXT NOT NULL, started_at INTEGER NOT NULL, ended_at INTEGER NOT NULL,
	prompt TEXT NOT NULL, reply TEXT NOT NULL, reply_cut INTEGER NOT NULL, errors TEXT NOT NULL, cost TEXT NOT NULL,
	review TEXT NOT NULL DEFAULT '', review_note TEXT NOT NULL DEFAULT '', reviewed_at INTEGER NOT NULL DEFAULT 0,
	deleted_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX task_cards_started ON task_cards (scope, started_at);
CREATE TABLE task_events (
	card TEXT NOT NULL, seq INTEGER NOT NULL, at INTEGER NOT NULL, action TEXT NOT NULL, actor TEXT NOT NULL,
	PRIMARY KEY (card, seq)
) WITHOUT ROWID;`,
	// The tasks the user handed out from the hub's page (lib/hub/tasks): when
	// (0 for one asked in the agent's own chat), the ID the card had while it
	// waited in the agent's queue (status queued), the card it does again,
	// and the first card of those rounds.
	`ALTER TABLE task_cards ADD COLUMN handed_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task_cards ADD COLUMN handoff TEXT NOT NULL DEFAULT '';
ALTER TABLE task_cards ADD COLUMN redo_of TEXT NOT NULL DEFAULT '';
ALTER TABLE task_cards ADD COLUMN thread TEXT NOT NULL DEFAULT '';
CREATE INDEX task_cards_queued ON task_cards (instance) WHERE status = 'queued';
CREATE INDEX task_cards_handoff ON task_cards (handoff) WHERE handoff != '';
CREATE INDEX task_cards_redo_of ON task_cards (redo_of) WHERE redo_of != '';
CREATE INDEX task_cards_thread ON task_cards (thread) WHERE thread != '';`,
	// The issue dispatch went with 7.0: its machines and jobs, and the
	// counts the year in review had of it. The GitHub App (the document
	// github_app) stays, for the issues.
	`DELETE FROM documents WHERE name = 'dispatch';
DROP TABLE dispatch_counts;
DROP TABLE dispatch_jobs;
DELETE FROM meta WHERE key = 'dispatch_jobs_tracked';`,
}

// Schema is the newest schema this hub knows.
func Schema() int { return len(migrations) }

// errNewer is a database a newer hub migrated further.
var errNewer = errors.New("of a newer hub")

// migrate runs the migrations the database hasn't had; one of a newer hub
// is refused, rather than written by a hub that doesn't know its tables.
func migrate(db *sql.DB) error {
	var schema int
	if err := db.QueryRow("PRAGMA user_version").Scan(&schema); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if schema > len(migrations) {
		return fmt.Errorf("%w (schema %d; this hub knows %d): run that hub, or move the database aside", errNewer, schema, len(migrations))
	}
	for ; schema < len(migrations); schema++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[schema]); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migrate to schema %d: %w", schema+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schema+1)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
