package hub

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/dispatch"
	"github.com/coder/agentapi/lib/hubdb"
)

// Every field of Hub that can be run, maintained, mounted or closed is in
// parts with that set, unless it is listed here with who does it instead.
func TestEveryPartIsDriven(t *testing.T) {
	elsewhere := map[string]string{
		"ownStorage.Close": "Hub.Close, after the parts",
	}
	d, err := dispatch.New(dispatch.Config{Secret: "s", DispatchToken: "d"})
	require.NoError(t, err)
	t.Cleanup(d.Close)
	// Everything on, so no part is left out.
	storage, err := OpenStorage(filepath.Join(t.TempDir(), "hub.json"), StorageOptions{Backup: &hubdb.BackupConfig{}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = storage.Close() })
	h, err := New(Config{Token: "t", Secret: "s", Dispatch: d, Storage: storage})
	require.NoError(t, err)
	t.Cleanup(func() { _ = h.Close() })

	parts := map[string]part{}
	fields := reflect.TypeFor[Hub]()
	for _, p := range h.parts() {
		assert.NotContains(t, parts, p.name, "listed twice")
		parts[p.name] = p
	}
	checked := 0
	for i := range fields.NumField() {
		field := fields.Field(i)
		p := parts[field.Name]
		for method, set := range map[string]bool{
			"Run": p.run != nil, "Maintain": p.maintain != nil, "Mount": p.mount != nil, "Close": p.close != nil,
		} {
			name := field.Name + "." + method
			if _, has := field.Type.MethodByName(method); !has || elsewhere[name] != "" {
				continue
			}
			checked++
			assert.True(t, set, "%s: %s isn't in parts (parts.go)", field.Name, name)
		}
	}
	assert.Greater(t, checked, 15, "the fields were looked at")
}
