package provider_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/provider"
)

func TestJoinedHub(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	write := func(content string) {
		t.Helper()
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	hub := func(j *provider.JoinedHub) []string {
		url, secret := j.Hub()
		return []string{url, secret}
	}

	// The hub the server started with (a flag over the file's).
	write("webhook-url: http://file/hooks\nwebhook-secret: file-secret\n")
	j := provider.NewJoinedHub(path, "http://flag/hooks", "flag-secret")
	assert.Equal(t, []string{"http://flag/hooks", "flag-secret"}, hub(j))

	// agentapi hub join writes another.
	write("webhook-url: http://joined/hooks\nwebhook-secret: joined-secret\n")
	assert.Equal(t, []string{"http://joined/hooks", "joined-secret"}, hub(j))

	// agentapi hub leave.
	write("providers: []\n")
	assert.Equal(t, []string{"", ""}, hub(j))

	// A file that can't be read changes nothing.
	write("webhook-url: [\n")
	assert.Equal(t, []string{"http://flag/hooks", "flag-secret"}, hub(j))

	// Without a config file, the start's.
	assert.Equal(t, []string{"http://flag/hooks", "s"}, hub(provider.NewJoinedHub("", "http://flag/hooks", "s")))
	// A machine joined before: the file is where the server's webhook came from.
	write("webhook-url: http://file/hooks\nwebhook-secret: file-secret\n")
	assert.Equal(t, []string{"http://file/hooks", "file-secret"}, hub(provider.NewJoinedHub(path, "http://file/hooks", "file-secret")))
}
