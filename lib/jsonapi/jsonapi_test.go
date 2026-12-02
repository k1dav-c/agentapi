package jsonapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ReadLimit decodes the body's first value, refusing one over max.
func TestReadLimit(t *testing.T) {
	read := func(body string, max int64) (map[string]int, error) {
		var v map[string]int
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		err := ReadLimit(httptest.NewRecorder(), r, &v, max)
		return v, err
	}
	v, err := read(`{"a": 1}`, 16)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"a": 1}, v)
	v, err = read(`{"a": 1} trailing`, 64)
	require.NoError(t, err, "only the first value is read")
	assert.Equal(t, map[string]int{"a": 1}, v)

	_, err = read(`{"a": 1, "b": 2}`, 8)
	var tooLarge *http.MaxBytesError
	assert.ErrorAs(t, err, &tooLarge)
	_, err = read(`{"a": `, 64)
	assert.Error(t, err)
}
