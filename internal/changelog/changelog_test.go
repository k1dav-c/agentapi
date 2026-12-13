package changelog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const released = `# Changelog

## Unreleased

### Features

- A new thing, described on
  two lines.

### Bug fixes

- A fix.

## v1.0.0

### Features

- The first.
`

func TestNotes(t *testing.T) {
	t.Parallel()
	require.Equal(t, "### Features\n\n- A new thing, described on\n  two lines.\n\n### Bug fixes\n\n- A fix.", Notes(released))
	require.Empty(t, Notes("# Changelog\n\n## v1.0.0\n\n- The first.\n"))
	require.Empty(t, Notes("# Changelog\n\n## Unreleased\n\n## v1.0.0\n"))
}

func TestReleaseRenames(t *testing.T) {
	t.Parallel()
	out, err := Release(released, released, "1.1.0")
	require.NoError(t, err)
	require.Equal(t, `# Changelog

## v1.1.0

### Features

- A new thing, described on
  two lines.

### Bug fixes

- A fix.

## v1.0.0

### Features

- The first.
`, out)
	// Once done, again changes nothing.
	again, err := Release(released, out, "v1.1.0")
	require.NoError(t, err)
	require.Equal(t, out, again)
}

func TestReleaseKeepsLaterEntries(t *testing.T) {
	t.Parallel()
	// main gained an entry after the released commit, in a group of its own
	// and in one the release has.
	latest := `# Changelog

## Unreleased

### Features

- A new thing, described on
  two lines.
- A later thing.

### Bug fixes

- A fix.

### Changes

- A later change.

## v1.0.0

### Features

- The first.
`
	out, err := Release(released, latest, "1.1.0")
	require.NoError(t, err)
	require.Equal(t, `# Changelog

## Unreleased

### Features

- A later thing.

### Changes

- A later change.

## v1.1.0

### Features

- A new thing, described on
  two lines.

### Bug fixes

- A fix.

## v1.0.0

### Features

- The first.
`, out)
}

func TestReleaseNothingToMove(t *testing.T) {
	t.Parallel()
	plain := "# Changelog\n\n## v1.0.0\n\n- The first.\n"
	out, err := Release(plain, plain, "1.0.1")
	require.NoError(t, err)
	require.Equal(t, plain, out)
	// The released entries were reworded on main since: nothing matches, so
	// nothing moves.
	reworded := "# Changelog\n\n## Unreleased\n\n### Bug fixes\n\n- A better fix.\n\n## v1.0.0\n\n- The first.\n"
	out, err = Release(released, reworded, "1.1.0")
	require.NoError(t, err)
	require.Equal(t, reworded, out)
}

func TestReleaseRealFile(t *testing.T) {
	t.Parallel()
	// The repository's own file reads without losing a line.
	text := "# Changelog\n\n## Unreleased\n\n### Bug fixes\n\n- A fix with `code`, and\n  a second line.\n\n## v5.17.1\n\n### Bug fixes\n\n- Old.\n"
	out, err := Release(text, text, "5.17.2")
	require.NoError(t, err)
	require.Equal(t, "# Changelog\n\n## v5.17.2\n\n### Bug fixes\n\n- A fix with `code`, and\n  a second line.\n\n## v5.17.1\n\n### Bug fixes\n\n- Old.\n", out)
}
