package statedb

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// outboxKeyPrefix starts the keys of the outbox's writes, which a Reset
// keeps: the cards outlive their conversation.
const outboxKeyPrefix = "outbox:"

// PutTaskCard stores a task card the hub hasn't taken yet.
func (d *DB) PutTaskCard(key string, card instanceapi.TaskCard) {
	data, ok := d.encode("task card", card)
	if !ok {
		return
	}
	d.enqueueData(outboxKeyPrefix+key, data, func(tx *sql.Tx, data []byte) error {
		_, err := tx.Exec("INSERT INTO task_outbox(key, data) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET data = excluded.data", key, data)
		return err
	})
}

// DeleteTaskCard removes a task card: the hub took it, or takes none.
func (d *DB) DeleteTaskCard(key string) {
	d.enqueue(outboxKeyPrefix+key, func(tx *sql.Tx, _ []byte) error {
		_, err := tx.Exec("DELETE FROM task_outbox WHERE key = ?", key)
		return err
	})
}

// TaskCards returns the stored task cards by key. One that can't be read is
// left out.
func (d *DB) TaskCards() (map[string]instanceapi.TaskCard, error) {
	cards := map[string]instanceapi.TaskCard{}
	err := hubdb.Each(d.db, "SELECT key, data FROM task_outbox", func(scan func(...any) error) error {
		var key string
		var data []byte
		if err := scan(&key, &data); err != nil {
			return err
		}
		var card instanceapi.TaskCard
		if err := json.Unmarshal(data, &card); err != nil {
			d.logger.Warn("Left out a task card the state database can't read", "key", key, "error", err)
			return nil
		}
		cards[key] = card
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the task cards: %w", err)
	}
	return cards, nil
}
