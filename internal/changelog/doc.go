// Package changelog reads and rewrites CHANGELOG.md for the Release
// workflow: the notes of a release are the entries under "## Unreleased" at
// the released commit, and once it is out those entries move under
// "## vX.Y.Z" on main as it is then.
//
// The file is a "# Changelog" title, then "## " sections, newest first. A
// section has "### " groups (Features, Bug fixes, ...) of entries; an entry
// is a "- " line with the indented lines that continue it.
package changelog
