// Package workspacefs reads the files of the agent's working directory for
// the chat's file viewer: a file's text (Content), its uncommitted changes
// (Diff, through git commands that run none of the programs a repository
// can configure), a self-contained preview of an HTML file (Preview), a
// file to serve (Open) and the search for a path the agent named (Find).
// What it refuses is an *Error, whose Kind lib/httpapi turns into a status
// (400, 403 or 404); lib/httpapi's fileAPI is its only user.
//
// A [Dir] resolves paths inside the working directory, symlinks followed
// and checked, and also takes an absolute path inside a temporary
// directory ([TempDirs]: os.TempDir and, on Unix, /tmp), where agents write
// scratch files. A file there is opened inside its directory (os.Root), so
// a symlink can't lead out. Only regular files are read, up to
// [MaxViewedBytes].
//
// Diff runs git read-only in the repository (rev-parse, ls-files,
// cat-file, with fsmonitor off) and compares copies of the committed and
// current file with `git diff --no-index` in a temporary directory, without
// the user's or the system's git configuration. lib/gitdraft follows the
// same rule for the whole repository.
//
// Find walks breadth-first, case-insensitively, skips hidden directories
// and dependencies unless the path goes into them, and stops after 50,000
// entries or 2 seconds. Preview inlines what the page refers to through
// lib/htmlpreview, inside the file's root.
package workspacefs
