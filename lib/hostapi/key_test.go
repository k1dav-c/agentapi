package hostapi

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseKey(t *testing.T) {
	for _, s := range []string{"acme/widget#12", "acme~widget~12"} {
		k, err := ParseKey(s)
		require.NoError(t, err, s)
		assert.Equal(t, Key{Owner: "acme", Name: "widget", Issue: 12}, k)
		assert.Equal(t, "acme/widget#12", k.String())
		assert.Equal(t, "acme~widget~12", k.Slug())
		assert.Equal(t, "agent/issue-12", k.Branch())
	}
	for _, s := range []string{"", "acme#1", "acme/widget#0", "acme/widget#-1", "acme/widget#01", "acme/../x#1", "a/b/c#1", "acme/wid get#1", "acme~widget", "../x~y~1"} {
		_, err := ParseKey(s)
		assert.Error(t, err, s)
	}
}
