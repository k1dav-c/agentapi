package hub

import (
	"time"

	"github.com/coder/agentapi/lib/hubdb"
)

// backupStatus is the backup event of the browser's stream: how the
// snapshots of the hub's database go, which the overview shows when they
// fail.
type backupStatus struct {
	// Last is when the last snapshot that succeeded was taken; absent
	// before the first.
	Last time.Time `json:"last,omitzero"`
	// FailingSince is when the snapshots started failing, and Error the
	// last failure's; absent while they succeed.
	FailingSince time.Time `json:"failing_since,omitzero"`
	Error        string    `json:"error,omitempty"`
}

func newBackupStatus(status hubdb.BackupStatus) backupStatus {
	return backupStatus{Last: status.Last, FailingSince: status.FailingSince, Error: status.Error}
}
