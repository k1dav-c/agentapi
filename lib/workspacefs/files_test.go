package workspacefs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What a Dir refuses says why, for lib/httpapi's status; the chat shows
// the message. The endpoints' tests are lib/httpapi's (files_test.go).
func TestDirRefusals(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600))
	refusal := func(err error) (ErrorKind, string) {
		t.Helper()
		var refused *Error
		require.True(t, errors.As(err, &refused), "%v", err)
		return refused.Kind, refused.Message
	}

	rel, err := Dir(dir).Resolve(filepath.Join(dir, "a.txt"))
	require.NoError(t, err)
	assert.Equal(t, "a.txt", rel)

	_, err = Dir(dir).Resolve(" ")
	kind, message := refusal(err)
	assert.Equal(t, Invalid, kind)
	assert.Equal(t, "path is empty", message)
	_, err = Dir("").Resolve("a.txt")
	kind, _ = refusal(err)
	assert.Equal(t, NotFound, kind)
	_, err = Dir(dir).Resolve("../a.txt")
	kind, message = refusal(err)
	assert.Equal(t, Forbidden, kind)
	assert.Equal(t, "../a.txt is outside the agent's working directory", message)

	_, err = Dir(dir).Content("missing.txt")
	kind, message = refusal(err)
	assert.Equal(t, NotFound, kind)
	assert.Equal(t, "missing.txt doesn't exist", message)
	_, err = Dir(dir).Content(".")
	kind, _ = refusal(err)
	assert.Equal(t, Invalid, kind, "not a file")

	file, info, err := Dir(dir).Open("a.txt")
	require.NoError(t, err)
	assert.EqualValues(t, 1, info.Size())
	require.NoError(t, file.Close())
}

// A file in a temporary directory shows by its absolute path, opened inside
// that directory; the rest of the machine stays refused.
func TestDirTempFiles(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	tmp, err := os.MkdirTemp(TempDirs()[0], "workspacefs-tmp-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	body := filepath.Join(tmp, "pr-body.md")
	require.NoError(t, os.WriteFile(body, []byte("# Summary\n"), 0o600))
	page := filepath.Join(tmp, "page.html")
	require.NoError(t, os.WriteFile(page, []byte("<p>hi</p>"), 0o600))
	// A symlink in the temporary directory to a file outside it.
	const outside = "/etc/hostname"
	if _, err := os.Stat(outside); err != nil {
		t.Skip("needs", outside)
	}
	link := filepath.Join(tmp, "link.txt")
	require.NoError(t, os.Symlink(outside, link))
	// The working directory's own name for a file in it still comes first.
	dir := Dir(filepath.Join(work, "repo"))
	require.NoError(t, os.Mkdir(string(dir), 0o700))

	content, err := dir.Content(body)
	require.NoError(t, err)
	assert.Equal(t, filepath.ToSlash(body), content.Relative)
	assert.Equal(t, "# Summary\n", content.Text)

	diff, err := dir.Diff(t.Context(), body)
	require.NoError(t, err)
	assert.Equal(t, DiffNotInRepo, diff.Status)
	assert.Equal(t, filepath.ToSlash(body), diff.Relative)

	_, shown, err := dir.Preview(t.Context(), page)
	require.NoError(t, err)
	assert.Equal(t, filepath.ToSlash(page), shown)

	file, _, err := dir.Open(body)
	require.NoError(t, err)
	require.NoError(t, file.Close())

	_, err = dir.Content(link)
	assert.Equal(t, Forbidden, errorKind(err), "a symlink out of the temporary directory: %v", err)

	for _, path := range []string{outside, TempDirs()[0]} {
		_, err = dir.Content(path)
		assert.NotNil(t, err, path)
		if errorKind(err) == Forbidden {
			assert.Contains(t, err.Error(), "outside the agent's working directory and the temporary directory")
		}
	}
	// A relative path is the working directory's, never the temporary one's.
	_, err = dir.Content(filepath.Base(body))
	assert.Equal(t, NotFound, errorKind(err))
}
