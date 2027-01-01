package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReportsUsage(t *testing.T) {
	off := false
	assert.True(t, Config{}.ReportsUsage())
	assert.False(t, Config{UsageReport: &off}.ReportsUsage())
}

// A config file from before 7.0, with the keys of the issue jobs, loads.
func TestLoadConfigIgnoresTheJobsKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`webhook-url: http://hub.example/hooks
webhook-secret: key
webhook-events: [task.*]
host:
  port: 3291
  public-url: http://{ip}:{port}
  github-token-file: ~/.agentapi/github.token
  scan: [~/src]
  ports: not-ports
  max-jobs: 4
  agents: [aider]
  agent-commands: {claude: [claude]}
  clone: false
  usage-report: false
`), 0o600))
	config, err := LoadConfig(path)
	require.NoError(t, err)
	assert.True(t, config.HasHub())
	assert.Equal(t, "key", config.HubSecret)
	assert.False(t, config.ReportsUsage())

	config, err = LoadConfig(filepath.Join(t.TempDir(), "none.yaml"))
	require.NoError(t, err)
	assert.False(t, config.HasHub())
	assert.True(t, config.ReportsUsage())
}
