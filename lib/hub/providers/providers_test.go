package providers

import (
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
)

// The providers' document keeps the revision, and a change moves it on,
// keys inherited at unchanged endpoints; a store reads both again. (The
// hub's TestProvidersFilePolicy imports providers.json.)
func TestProvidersRevision(t *testing.T) {
	db, err := hubdb.Open(filepath.Join(t.TempDir(), "hub.db"), slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	old := `{"revision": "3", "providers": [{"id": "gw", "name": "Gateway", "base_url": "https://gw.example/v1", "api_key": "sk-1"}]}`
	require.NoError(t, db.Update(func(tx *sql.Tx) error { return hubdb.PutDocument(tx, DocProviders, providersVersion, []byte(old)) }))

	s, err := newProviderStore(db)
	require.NoError(t, err)
	list, _, revision := s.state()
	assert.Equal(t, "3", revision)
	require.Len(t, list, 1)
	assert.Equal(t, "sk-1", list[0].APIKey)
	_, err = s.replace("3", []providerChange{{Provider: list[0]}})
	require.NoError(t, err)
	again, err := newProviderStore(db)
	require.NoError(t, err)
	list, _, revision = again.state()
	assert.Equal(t, "4", revision)
	assert.Equal(t, "sk-1", list[0].APIKey)
}
