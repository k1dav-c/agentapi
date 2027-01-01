package host

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func hostCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out bytes.Buffer
	cmd := HostCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(ctx)
	require.NoError(t, ctx.Err(), "it went on")
	return out.String(), err
}

// With the usage report off, serve ends well, so systemd doesn't start it
// again.
func TestServeWithNothingToDo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte("webhook-url: http://hub.invalid/hooks\nwebhook-secret: k\nhost:\n  port: 3291\n  usage-report: false\n"), 0o600))
	out, err := hostCmd(t, "serve", "--config", path)
	require.NoError(t, err)
	assert.Contains(t, out, "nothing to do")

	fakeRun(t)
	out, err = hostCmd(t, "status", "--config", path)
	require.NoError(t, err)
	assert.Contains(t, out, "Hub: http://hub.invalid/hooks\nUsage report: off\n")
}

// The commands a job's git and gh called before 7.0 fail.
func TestRemovedCommandsFail(t *testing.T) {
	for _, name := range []string{"git-credential", "gh-token"} {
		_, err := hostCmd(t, name)
		assert.Error(t, err, name)
	}
}
