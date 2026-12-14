package jsonapi

import (
	"errors"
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

func TestDo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			Write(w, http.StatusOK, map[string]int{"a": 1})
		case "/empty":
			w.WriteHeader(http.StatusNoContent)
		case "/refused":
			WriteError(w, Errorf(http.StatusConflict, "job_ended", "the job ended"))
		default:
			http.Error(w, "plain text", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	do := func(path string, out any) error {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		require.NoError(t, err)
		return Do(srv.Client(), req, out)
	}
	var v map[string]int
	require.NoError(t, do("/ok", &v))
	assert.Equal(t, map[string]int{"a": 1}, v)
	require.NoError(t, do("/ok", nil))
	require.NoError(t, do("/empty", &v))

	var refused *Error
	require.ErrorAs(t, do("/refused", &v), &refused)
	assert.Equal(t, Error{Status: http.StatusConflict, Code: "job_ended", Message: "the job ended"}, *refused)
	require.ErrorAs(t, do("/plain", &v), &refused)
	assert.Equal(t, Error{Status: http.StatusInternalServerError}, *refused, "no message of its own")

	srv.Close()
	err := do("/ok", &v)
	require.Error(t, err)
	assert.False(t, errors.As(err, &refused), "no answer")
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
