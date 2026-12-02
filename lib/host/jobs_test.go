package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A jobs.json that doesn't parse, or of another version, stops the
// launcher rather than lose its jobs (storePolicy); a missing one is none.
func TestStorePolicy(t *testing.T) {
	s, err := loadStore(filepath.Join(t.TempDir(), "jobs.json"))
	require.NoError(t, err)
	assert.Empty(t, s.jobs)
	for name, content := range map[string]string{
		"newer":      `{"version": 2, "jobs": []}`,
		"no version": `{"jobs": []}`,
		"not json":   `{"version": 1, "jobs": [`,
	} {
		path := filepath.Join(t.TempDir(), "jobs.json")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		_, err := loadStore(path)
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "read "+path, name)
	}
	path := filepath.Join(t.TempDir(), "jobs.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"version": 2}`), 0o600))
	_, err = loadStore(path)
	assert.EqualError(t, err, "read "+path+": version 2, this launcher reads 1")
}
