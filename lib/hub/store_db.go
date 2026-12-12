package hub

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/jsonstate"
)

// The instances in the database: a row each (instances), with what the
// file kept of it, and a row for each span of work it did (work_spans),
// which the store adds as they end and deletes once they leave the week,
// rather than write them all again. The settings are a document.

// persistInterval is how long the hub gathers the changes of the
// instances before it writes them: a summary stream that changes many
// times a second costs one write, not one per change.
const persistInterval = time.Second

// settingsPolicy is the settings document's.
var settingsPolicy = jsonstate.Options{Version: settingsVersion, Program: "hub"}

// settingsDocument is the settings document.
type settingsDocument struct {
	Version int `json:"version"`
	hubSettings
}

// storeRow is what the store writes of an instance: its row, and the spans
// of work the database doesn't have yet (ending after saved).
type storeRow struct {
	id     string
	stored storedInstance
	gone   bool
	// spans are the spans to add; first is the start of the earliest span
	// the instance keeps (those before it go), zero for none.
	spans [][2]int64
	first int64
	// saved is the end of the last span once these are written.
	saved int64
}

// Persist writes the instances that changed and the settings, in tx (a
// hubdb.Part).
func (s *store) Persist(tx *sql.Tx) (func(bool), error) {
	s.mu.Lock()
	rows := make([]storeRow, 0, len(s.dirty))
	ids := make([]string, 0, len(s.dirty))
	for id := range s.dirty {
		ids = append(ids, id)
		i, ok := s.instances[id]
		if !ok {
			rows = append(rows, storeRow{id: id, gone: true})
			continue
		}
		row := storeRow{id: id, stored: i.stored(), saved: i.spansSaved}
		row.stored.Work = nil
		for _, span := range i.work.spans {
			if end := span.end.Unix(); end > i.spansSaved {
				row.spans = append(row.spans, [2]int64{span.start.Unix(), end})
				row.saved = max(row.saved, end)
			}
		}
		if len(i.work.spans) > 0 {
			row.first = i.work.spans[0].start.Unix()
		}
		if !i.work.since.IsZero() {
			row.stored.Work = &storedWork{Since: i.work.since.Unix()}
		}
		rows = append(rows, row)
	}
	clear(s.dirty)
	var settings []byte
	settingsDirty := s.settingsDirty
	if settingsDirty {
		settings, _ = json.Marshal(settingsDocument{Version: settingsVersion, hubSettings: s.settings.clone()})
		s.settingsDirty = false
	}
	s.mu.Unlock()

	done := func(committed bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !committed {
			for _, id := range ids {
				s.dirty[id] = struct{}{}
			}
			s.settingsDirty = s.settingsDirty || settingsDirty
			return
		}
		for _, row := range rows {
			if i, ok := s.instances[row.id]; ok && !row.gone {
				i.spansSaved = max(i.spansSaved, row.saved)
			}
		}
	}
	for _, row := range rows {
		if err := writeInstanceRow(tx, row); err != nil {
			return done, err
		}
	}
	if settingsDirty {
		if err := hubdb.PutDocument(tx, docSettings, settingsVersion, settings); err != nil {
			return done, err
		}
	}
	return done, nil
}

// writeInstanceRow writes row in tx.
func writeInstanceRow(tx *sql.Tx, row storeRow) error {
	if row.gone {
		// Its spans go with it (ON DELETE CASCADE).
		_, err := tx.Exec("DELETE FROM instances WHERE id = ?", row.id)
		return err
	}
	record, err := json.Marshal(row.stored.Record)
	if err != nil {
		return err
	}
	var since int64
	if row.stored.Work != nil {
		since = row.stored.Work.Since
	}
	// An upsert, not a replace: replacing the row would delete its spans.
	if _, err := tx.Exec(`INSERT INTO instances (id, record, stopped, activity, confirmed_url, work_since) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET record = excluded.record, stopped = excluded.stopped, activity = excluded.activity,
confirmed_url = excluded.confirmed_url, work_since = excluded.work_since`,
		row.id, string(record), row.stored.Stopped, row.stored.Activity, row.stored.ConfirmedURL, since); err != nil {
		return err
	}
	for _, span := range row.spans {
		if _, err := tx.Exec("INSERT INTO work_spans (instance_id, start, end) VALUES (?, ?, ?) ON CONFLICT (instance_id, start) DO UPDATE SET end = excluded.end",
			row.id, span[0], span[1]); err != nil {
			return err
		}
	}
	// The spans the instance no longer keeps: older than a week, or past
	// maxWorkSpans.
	if row.first == 0 {
		_, err = tx.Exec("DELETE FROM work_spans WHERE instance_id = ?", row.id)
	} else {
		_, err = tx.Exec("DELETE FROM work_spans WHERE instance_id = ? AND start < ?", row.id, row.first)
	}
	return err
}

// readStateDB is what the database keeps of the instances and the
// settings, as the file of instances had it.
func readStateDB(db *hubdb.DB) (stateFile, error) {
	file := stateFile{Version: stateVersion}
	rows, err := db.SQL().Query("SELECT id, record, stopped, activity, confirmed_url, work_since FROM instances ORDER BY id")
	if err != nil {
		return file, fmt.Errorf("read the instances: %w", err)
	}
	index := map[string]int{}
	for rows.Next() {
		var (
			id, record, activity, confirmed string
			stopped                         bool
			since                           int64
		)
		if err := rows.Scan(&id, &record, &stopped, &activity, &confirmed, &since); err != nil {
			_ = rows.Close()
			return file, err
		}
		si := storedInstance{Stopped: stopped, Activity: activity, ConfirmedURL: confirmed, Work: &storedWork{Since: since}}
		if err := json.Unmarshal([]byte(record), &si.Record); err != nil {
			_ = rows.Close()
			return file, fmt.Errorf("read the instance %s: %w", id, err)
		}
		si.ID = id
		index[id] = len(file.Instances)
		file.Instances = append(file.Instances, si)
	}
	if err := closeRows(rows); err != nil {
		return file, err
	}
	spans, err := db.SQL().Query("SELECT instance_id, start, end FROM work_spans ORDER BY instance_id, start")
	if err != nil {
		return file, fmt.Errorf("read the spans of work: %w", err)
	}
	for spans.Next() {
		var (
			id         string
			start, end int64
		)
		if err := spans.Scan(&id, &start, &end); err != nil {
			_ = spans.Close()
			return file, err
		}
		if n, ok := index[id]; ok {
			work := file.Instances[n].Work
			work.Spans = append(work.Spans, [2]int64{start, end})
		}
	}
	if err := closeRows(spans); err != nil {
		return file, err
	}
	var settings settingsDocument
	ok, err := loadDocument(db, docSettings, &settings, settingsPolicy)
	if err != nil {
		return file, err
	}
	if ok {
		file.Settings = &settings.hubSettings
	}
	return file, nil
}

func closeRows(rows *sql.Rows) error {
	err := rows.Err()
	if closeErr := rows.Close(); err == nil {
		err = closeErr
	}
	return err
}

// importInstances imports the file of instances of a hub before the
// database (instancesPolicy).
func importInstances(tx *sql.Tx, path string, logger *slog.Logger) (bool, error) {
	file, loaded, err := readState(path, logger)
	if err != nil || !loaded {
		return false, err
	}
	for _, si := range file.Instances {
		if si.ID == "" {
			continue
		}
		row := storeRow{id: si.ID, stored: si}
		if si.Work != nil {
			for _, span := range si.Work.Spans {
				if span[1] > span[0] {
					row.spans = append(row.spans, span)
				}
			}
			row.stored.Work = &storedWork{Since: si.Work.Since}
		}
		for n, span := range row.spans {
			if n == 0 || span[0] < row.first {
				row.first = span[0]
			}
		}
		if err := writeInstanceRow(tx, row); err != nil {
			return false, err
		}
	}
	if file.Settings != nil {
		data, err := json.Marshal(settingsDocument{Version: settingsVersion, hubSettings: file.Settings.clone()})
		if err != nil {
			return false, err
		}
		if err := hubdb.PutDocument(tx, docSettings, settingsVersion, data); err != nil {
			return false, err
		}
	}
	return true, nil
}
