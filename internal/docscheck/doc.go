// Package docscheck reads the repository's Markdown the way GitHub renders
// it, for the tests that check the docs (go test ./internal/docscheck).
//
// TestLinks checks that every relative link, image and #anchor in the
// tracked Markdown resolves, with GitHub's heading slugs ([Slug]).
// TestTwins checks that each English page and its .zh-TW.md twin have the
// same structure ([CompareTwins]): heading levels in order, fenced code
// blocks per section, images in order, and the files linked to.
package docscheck
