package host

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/userconfig"
)

// The launcher signs with the key agentapi hub join or rotate wrote last.
func TestHubSecretFollowsTheConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, userconfig.Save(path, userconfig.Config{"webhook-secret": "shared"}))
	config, err := LoadConfig(path)
	require.NoError(t, err)
	secret := &hubSecret{path: path, value: config.HubSecret}
	info, err := os.Stat(path)
	require.NoError(t, err)
	secret.modTime, secret.size = info.ModTime(), info.Size()
	assert.Equal(t, "shared", secret.get())

	require.NoError(t, userconfig.Save(path, userconfig.Config{"webhook-secret": "amk1_new"}))
	// A file system with coarse times still sees the size change; make
	// sure the time differs too.
	later := info.ModTime().Add(time.Second)
	require.NoError(t, os.Chtimes(path, later, later))
	assert.Equal(t, "amk1_new", secret.get())

	require.NoError(t, os.Remove(path))
	assert.Equal(t, "amk1_new", secret.get(), "a file it can't read keeps the key it had")
}
