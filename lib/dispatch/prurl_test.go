package dispatch

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCheckPRURL(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"https://github.com/acme/widget/pull/34",
		"https://github.com/acme/widget/pull/34/",
		"https://GitHub.com/Acme/Widget/pull/34",
	} {
		assert.NoError(t, checkPRURL("https://github.com", "acme/widget", raw), raw)
	}
	for _, raw := range []string{
		"",
		"javascript:alert(1)//github.com/acme/widget/pull/34",
		"http://github.com/acme/widget/pull/34",
		"https://evil.example/acme/widget/pull/34",
		"https://github.com.evil.example/acme/widget/pull/34",
		"https://user@github.com/acme/widget/pull/34",
		"https://github.com/acme/other/pull/34",
		"https://github.com/acme/widget/issues/34",
		"https://github.com/acme/widget/pull/34/files",
		"https://github.com/acme/widget/pull/0",
		"https://github.com/acme/widget/pull/x",
		"https://github.com/acme/widget/pull/+34",
		"https://github.com/acme/widget/pull/34?x=1",
		"https://github.com/acme/widget/pull/34#x",
		"https://github.com/x/acme/widget/pull/34",
	} {
		assert.Error(t, checkPRURL("https://github.com", "acme/widget", raw), raw)
	}
	// A GitHub Enterprise server's web URL, with a path.
	assert.NoError(t, checkPRURL("https://ghe.example/git/", "acme/widget", "https://ghe.example/git/acme/widget/pull/3"))
	assert.Error(t, checkPRURL("https://ghe.example/git", "acme/widget", "https://ghe.example/acme/widget/pull/3"))
}
