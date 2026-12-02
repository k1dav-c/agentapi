package jsonstate

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type file struct {
	Version int      `json:"version"`
	Items   []string `json:"items"`
}

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func asideFiles(t *testing.T, path string) []string {
	t.Helper()
	aside, err := filepath.Glob(path + ".corrupt-*")
	require.NoError(t, err)
	return aside
}

// A missing file is none, under every policy.
func TestLoadMissing(t *testing.T) {
	for _, damaged := range []Damaged{Fail, Aside, Drop} {
		v := file{Items: []string{"kept"}}
		res, err := Load(filepath.Join(t.TempDir(), "state.json"), &v, Options{Version: 1, OnDamaged: damaged, KeepBak: true})
		require.NoError(t, err)
		assert.Equal(t, Result{}, res)
		assert.Equal(t, []string{"kept"}, v.Items, "left as it was")
	}
}

func TestLoadCurrent(t *testing.T) {
	content := `{"version": 1, "items": ["a"]}`
	path := write(t, content)
	var v file
	res, err := Load(path, &v, Options{Version: 1, KeepBak: true})
	require.NoError(t, err)
	assert.True(t, res.Loaded)
	assert.NoError(t, res.BakErr)
	assert.Equal(t, []string{"a"}, v.Items)
	bak, err := os.ReadFile(path + ".bak")
	require.NoError(t, err)
	assert.Equal(t, content, string(bak), "the file as it was")
	info, err := os.Stat(path + ".bak")
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	other := write(t, content)
	_, err = Load(other, &v, Options{Version: 1})
	require.NoError(t, err)
	_, err = os.Stat(other + ".bak")
	assert.ErrorIs(t, err, os.ErrNotExist, "no .bak without KeepBak")
}

// A file without a version reads as the current one with Unversioned: one
// written before the file had a version. Without, it is damaged.
func TestLoadUnversioned(t *testing.T) {
	content := `{"items": ["old"]}`
	var v file
	res, err := Load(write(t, content), &v, Options{Version: 1, Unversioned: true})
	require.NoError(t, err)
	assert.True(t, res.Loaded)
	assert.Equal(t, []string{"old"}, v.Items)

	v = file{}
	_, err = Load(write(t, content), &v, Options{Version: 1, Program: "hub"})
	var version *VersionError
	require.ErrorAs(t, err, &version)
	assert.Equal(t, 0, version.Version)
	assert.False(t, version.Newer())
	assert.Contains(t, err.Error(), "version 0, this hub reads 1")

	// With no version to check, any file reads.
	v = file{}
	res, err = Load(write(t, `{"version": 7, "items": ["x"]}`), &v, Options{})
	require.NoError(t, err)
	assert.True(t, res.Loaded)
}

func TestLoadFail(t *testing.T) {
	for name, content := range map[string]string{
		"not json":    `{"version": 1, "items": [`,
		"wrong shape": `{"version": 1, "items": {}}`,
		"newer":       `{"version": 2, "items": []}`,
		"older":       `{"version": 0, "items": []}`,
	} {
		path := write(t, content)
		var v file
		_, err := Load(path, &v, Options{Version: 1})
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), path, name)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, content, string(data), "%s: left as it was", name)
		assert.Empty(t, asideFiles(t, path), name)
	}
}

func TestLoadAside(t *testing.T) {
	at := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	for name, content := range map[string]string{
		"not json":   `{"version": 1, "items": [`,
		"newer":      `{"version": 2, "items": ["x"]}`,
		"no version": `{"items": ["x"]}`,
		"bare array": `["x"]`,
	} {
		path := write(t, content)
		v := file{Items: []string{"before"}}
		res, err := Load(path, &v, Options{Version: 1, OnDamaged: Aside, KeepBak: true, Now: func() time.Time { return at }})
		require.NoError(t, err, name)
		assert.False(t, res.Loaded, name)
		require.Error(t, res.Damaged, name)
		assert.Equal(t, path+".corrupt-20261202T093000Z", res.MovedTo, name)
		assert.Equal(t, file{}, v, "%s: starts empty", name)
		data, err := os.ReadFile(res.MovedTo)
		require.NoError(t, err)
		assert.Equal(t, content, string(data), name)
		_, err = os.Stat(path)
		assert.ErrorIs(t, err, os.ErrNotExist, name)
		_, err = os.Stat(path + ".bak")
		assert.ErrorIs(t, err, os.ErrNotExist, "%s: a damaged file has no .bak", name)
	}
}

// NewerFails keeps a newer file, which Aside would set aside, as an error.
func TestLoadNewerFails(t *testing.T) {
	content := `{"version": 2, "items": ["x"]}`
	path := write(t, content)
	var v file
	_, err := Load(path, &v, Options{Version: 1, NewerFails: true, OnDamaged: Aside})
	var version *VersionError
	require.ErrorAs(t, err, &version)
	assert.True(t, version.Newer())
	assert.Empty(t, asideFiles(t, path))

	// An older version is still damaged.
	path = write(t, `{"version": 0}`)
	res, err := Load(path, &v, Options{Version: 1, NewerFails: true, OnDamaged: Aside})
	require.NoError(t, err)
	assert.Error(t, res.Damaged)
	assert.Len(t, asideFiles(t, path), 1)
}

// A file Aside can't move is an error.
func TestLoadAsideFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a directory the test can't write")
	}
	path := write(t, `{"version": 1, "items": [`)
	dir := filepath.Dir(path)
	require.NoError(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	var v file
	_, err := Load(path, &v, Options{Version: 1, OnDamaged: Aside})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "moving it aside failed")
}

func TestLoadDrop(t *testing.T) {
	for name, content := range map[string]string{
		"not json": `{"version": 1, "items": [`,
		// A field of the wrong type: nothing of it is kept.
		"wrong shape": `{"version": 1, "items": ["a", 2]}`,
		"newer":       `{"version": 2, "items": ["x"]}`,
	} {
		path := write(t, content)
		v := file{Items: []string{"before"}}
		res, err := Load(path, &v, Options{Version: 1, Unversioned: true, OnDamaged: Drop})
		require.NoError(t, err, name)
		assert.False(t, res.Loaded, name)
		assert.Error(t, res.Damaged, name)
		assert.Equal(t, file{}, v, "%s: starts empty", name)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, content, string(data), "%s: left for the next write", name)
		assert.Empty(t, asideFiles(t, path), name)
	}
}

// A file that can't be read is an error, whatever the policy.
func TestLoadUnreadable(t *testing.T) {
	path := t.TempDir() // a directory
	for _, damaged := range []Damaged{Fail, Aside, Drop} {
		var v file
		_, err := Load(path, &v, Options{Version: 1, OnDamaged: damaged})
		assert.Error(t, err)
	}
}

func TestWriteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "state.json")
	require.NoError(t, WriteFile(path, []byte("x")))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "x", string(data))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	info, err = os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}

// Changes that come together are one write, within the interval; Close
// writes what is pending at once.
func TestWriterGathersChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	var writes atomic.Int32
	interval := 200 * time.Millisecond
	w := NewWriter(path, "test", func() ([]byte, error) {
		return []byte{byte('0' + writes.Add(1))}, nil
	}, WriterOptions{Interval: interval})
	for range 100 {
		w.Mark()
	}
	require.Eventually(t, func() bool { return writes.Load() == 1 }, 3*interval, 10*time.Millisecond)
	time.Sleep(interval / 2)
	assert.Equal(t, int32(1), writes.Load(), "one write for all of them")

	w.Mark()
	require.NoError(t, w.Close())
	assert.Equal(t, int32(2), writes.Load(), "close writes what is pending")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "2", string(data))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	require.NoError(t, w.Close(), "a second close does nothing")
	assert.Equal(t, int32(2), writes.Load())
}

// A failed write is tried again after RetryDelay without another change.
func TestWriterRetries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	var mu sync.Mutex
	attempts := 0
	w := NewWriter(path, "test", func() ([]byte, error) { return []byte("x"), nil }, WriterOptions{
		Interval: 10 * time.Millisecond,
		Write: func(path string, data []byte) error {
			mu.Lock()
			attempts++
			first := attempts == 1
			mu.Unlock()
			if first {
				return errors.New("injected write failure")
			}
			return WriteFile(path, data)
		},
	})
	t.Cleanup(func() { _ = w.Close() })
	w.Mark()
	require.Eventually(t, func() bool {
		_, err := os.Stat(path)
		return err == nil
	}, 5*RetryDelay, 10*time.Millisecond)
	mu.Lock()
	assert.Equal(t, 2, attempts)
	mu.Unlock()
}

// A change made while a write fails is written with the next one.
func TestWriterFailureKeepsLaterChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	var state atomic.Value
	state.Store("before")
	entered, release := make(chan struct{}), make(chan struct{})
	writes := 0
	w := NewWriter(path, "test", func() ([]byte, error) { return []byte(state.Load().(string)), nil }, WriterOptions{
		Interval: time.Hour,
		Write: func(path string, data []byte) error {
			writes++
			if writes == 1 {
				close(entered)
				<-release
				return errors.New("injected write failure")
			}
			return WriteFile(path, data)
		},
	})
	t.Cleanup(func() { _ = w.Close() })
	w.Mark()
	flushed := make(chan error)
	go func() { flushed <- w.Flush() }()
	<-entered
	state.Store("after")
	w.Mark()
	close(release)
	require.Error(t, <-flushed)
	require.NoError(t, w.Flush())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "after", string(data))
	require.NoError(t, w.Flush(), "nothing pending")
	assert.Equal(t, 2, writes)
}

// Close tries a write that keeps failing once, rather than wait on it.
func TestWriterCloseStopsRetrying(t *testing.T) {
	attempted := make(chan struct{})
	var once sync.Once
	w := NewWriter(filepath.Join(t.TempDir(), "state.json"), "test", func() ([]byte, error) { return []byte("x"), nil }, WriterOptions{
		Write: func(string, []byte) error {
			once.Do(func() { close(attempted) })
			return errors.New("injected persistent write failure")
		},
	})
	w.Mark()
	select {
	case <-attempted:
	case <-time.After(5 * time.Second):
		t.Fatal("the change was never written")
	}
	closed := make(chan error)
	go func() { closed <- w.Close() }()
	select {
	case err := <-closed:
		assert.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Close keeps retrying a failing write")
	}
}
