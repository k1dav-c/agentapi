package host

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRepoFromRemote(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:acme/widget.git":         "acme/widget",
		"git@github.com:acme/widget":             "acme/widget",
		"https://github.com/acme/widget.git":     "acme/widget",
		"https://github.com/acme/widget/":        "acme/widget",
		"ssh://git@github.com/acme/my.repo.git":  "acme/my.repo",
		"https://x-access-token@github.com/a/b":  "a/b",
		"https://gitlab.com/acme/widget.git":     "",
		"git@gitlab.com:acme/widget.git":         "",
		"https://github.com/acme":                "",
		"https://evil.com/@github.com/acme/repo": "",
	} {
		got, ok := RepoFromRemote(remote)
		assert.Equal(t, want, got, remote)
		assert.Equal(t, want != "", ok, remote)
	}
}
