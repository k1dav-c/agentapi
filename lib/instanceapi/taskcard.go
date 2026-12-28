package instanceapi

import (
	"time"

	"github.com/coder/agentapi/lib/pricing"
)

const (
	// MaxTaskReply is how much of a task's reply a card carries, in bytes.
	MaxTaskReply = 64 << 10
	// MaxTaskCards is how many cards a batch holds.
	MaxTaskCards = 100
)

// TaskCard is a task as an instance sends it to its hub, which keeps it
// after the instance is gone: the task, the text of the agent's reply and
// what it cost. An instance sends it when the task starts, and again when
// it ended.
type TaskCard struct {
	// ID and StartedAt are the task's (Task): with the instance's ID they
	// name the card, so one sent again is the same card.
	ID        int        `json:"id"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Status    TaskStatus `json:"status"`
	Prompt    string     `json:"prompt"`
	// Reply is the agent's last message of the task, up to MaxTaskReply;
	// ReplyCut says it was longer.
	Reply    string    `json:"reply,omitempty"`
	ReplyCut bool      `json:"reply_cut,omitempty"`
	Errors   []string  `json:"errors,omitempty"`
	Cost     *TaskCost `json:"cost,omitempty"`
	// SessionID is the agent's session the task is in, and SessionName the
	// name the agent gave it.
	SessionID   string `json:"session_id,omitempty"`
	SessionName string `json:"session_name,omitempty"`
}

// Final reports whether the task ended.
func (c TaskCard) Final() bool { return c.Status != TaskStatusRunning }

// TaskCost is what a task's model calls cost at list prices.
type TaskCost struct {
	USD    float64        `json:"usd" doc:"The API-equivalent cost at list prices."`
	Tokens pricing.Tokens `json:"tokens"`
	Calls  int            `json:"calls" doc:"The model calls counted."`
}

// TasksBatch is the data of tasks.batch: the cards since the last batch the
// hub took. An empty one asks whether the hub keeps task cards.
type TasksBatch struct {
	Tasks []TaskCard `json:"tasks"`
}

// TasksAnswer is the hub's answer to a tasks.batch it took.
type TasksAnswer struct {
	// Enabled: the hub keeps task cards. Off, it kept none of the batch,
	// and the instance stops sending them.
	Enabled bool `json:"enabled"`
}
