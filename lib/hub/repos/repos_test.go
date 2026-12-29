package repos

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/hubdb"
	"github.com/coder/agentapi/lib/instanceapi"
)

// A hub that starts again has the reports it had.
func TestReposAreKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	open := func() (*hubdb.DB, *Repos) {
		db, err := hubdb.Open(path, slog.New(slog.NewTextHandler(io.Discard, nil)))
		require.NoError(t, err)
		r, err := New(db)
		require.NoError(t, err)
		return db, r
	}
	db, r := open()
	r.Take("a", []instanceapi.GitRepo{{Name: "acme/api", Path: "/api"}})
	r.Take("b", []instanceapi.GitRepo{{Name: "acme/web", Path: "/web"}})
	r.Forget("b")
	require.NoError(t, r.Close())
	require.NoError(t, db.Close())
	db, r = open()
	defer func() { require.NoError(t, db.Close()) }()
	list := r.List(func(string) (string, bool) { return "dev", true })
	require.Len(t, list, 1)
	assert.Equal(t, "acme/api", list[0].Name)
	assert.Empty(t, r.List(func(string) (string, bool) { return "", false }), "an instance the hub doesn't know")
}

func TestDecode(t *testing.T) {
	list, err := Decode([]byte(`{"repos":[{"name":"acme/api","path":"/api","new_field":1},{"name":"api","path":"/x"},{"name":"acme/a\nb","path":"/x"},{"name":"acme/b"}]}`))
	require.NoError(t, err)
	require.Len(t, list, 1)
	_, err = Decode([]byte(`[]`))
	assert.Error(t, err)
}
