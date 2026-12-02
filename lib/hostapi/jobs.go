package hostapi

import (
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/coder/agentapi/lib/util"
)

// JobState is what a job's AgentAPI is doing, as the launcher sees it.
type JobState string

const (
	// JobStarting is a job whose AgentAPI the launcher started and hasn't
	// seen serve yet.
	JobStarting JobState = "starting"
	// JobRunning is a job whose AgentAPI serves.
	JobRunning JobState = "running"
	// JobRestarting is a job whose AgentAPI exited, which the launcher
	// starts again.
	JobRestarting JobState = "restarting"
	// JobFailed is a job whose AgentAPI exited too often: the launcher
	// leaves it stopped until the job is started again.
	JobFailed JobState = "failed"
	// JobStopping is a job the launcher is stopping.
	JobStopping JobState = "stopping"
)

var JobStateValues = []JobState{JobStarting, JobRunning, JobRestarting, JobFailed, JobStopping}

func (JobState) Schema(r huma.Registry) *huma.Schema {
	return util.OpenAPISchema(r, "LauncherJobState", JobStateValues)
}

// GitUser is who a job's commits are by.
type GitUser struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// JobInfo is what the launcher tells of a job: its API's answers and its
// reports to the hub, without the first message, git identity and paths
// of the clone it keeps for itself.
type JobInfo struct {
	Key           string    `json:"key"`
	Agent         string    `json:"agent"`
	Run           int       `json:"run"`
	Port          int       `json:"port"`
	InstanceID    string    `json:"instance_id"`
	ServerID      string    `json:"server_id,omitempty"`
	Branch        string    `json:"branch"`
	DefaultBranch string    `json:"default_branch"`
	Worktree      string    `json:"worktree"`
	State         JobState  `json:"state"`
	Error         string    `json:"error,omitempty"`
	Credentials   string    `json:"credentials,omitempty"`
	PID           int       `json:"pid,omitempty"`
	StartedAt     time.Time `json:"started_at"`
}
