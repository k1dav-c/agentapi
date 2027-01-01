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

// ReadError reads the hub's errors, an AgentAPI's, and nothing from an
// answer that is neither.
func TestReadError(t *testing.T) {
	for _, c := range []struct{ body, code, message string }{
		{`{"code": "job_ended", "message": "the job ended", "error": "the job ended"}`, "job_ended", "the job ended"},
		{`{"error": "the job ended"}`, "", "the job ended"},
		{`{"title": "Conflict", "detail": "the agent is busy"}`, "", "the agent is busy"},
		{"plain text", "", ""},
		{"", "", ""},
	} {
		code, message := ReadError([]byte(c.body))
		assert.Equal(t, c.code, code, c.body)
		assert.Equal(t, c.message, message, c.body)
	}
}

// WriteStatus answers ErrorBody with the status's own code, as every
// error of the hub's does.
func TestWriteStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteStatus(rec, http.StatusTooManyRequests, "slow down")
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.JSONEq(t, `{"code":"too_many_requests","message":"slow down","error":"slow down"}`, rec.Body.String())
}
