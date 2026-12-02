package agy

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterArgs(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		args []string
		kept []string
		err  string
	}{
		{name: "none"},
		{name: "values", args: []string{"--agent", "reviewer", "--add-dir=../a", "--add-dir", "../b", "--sandbox"},
			kept: []string{"--agent", "reviewer", "--add-dir=../a", "--add-dir", "../b", "--sandbox"}},
		{name: "acp first", args: []string{"acp", "--disable-telemetry"}, kept: []string{"--disable-telemetry"}},
		{name: "one dash", args: []string{"-agent", "reviewer", "-sandbox"}, kept: []string{"-agent", "reviewer", "-sandbox"}},
		{name: "unknown option keeps its values", args: []string{"--new-flag", "x", "--agent", "a"}, kept: []string{"--new-flag", "x", "--agent", "a"}},
		{name: "prompt", args: []string{"fix the bug"}, err: `remove the prompt "fix the bug"`},
		{name: "prompt after a switch", args: []string{"--sandbox", "fix it"}, err: `remove the prompt "fix it"`},
		{name: "headless", args: []string{"-p", "hi"}, err: "-p is not supported"},
		{name: "login", args: []string{"-login"}, err: "--login is not supported by the native transport: it makes agy exit"},
		{name: "model", args: []string{"--model", "x"}, err: "pick it in the settings"},
		{name: "resume", args: []string{"--conversation=abc"}, err: "--conversation is not supported"},
		{name: "subcommand", args: []string{"mcp", "list"}, err: "agy mcp is a command of its own"},
		{name: "missing value", args: []string{"--agent"}, err: "needs a value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			kept, err := filterArgs(test.args)
			if test.err != "" {
				assert.ErrorContains(t, err, test.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.kept, kept)
		})
	}
}

func TestSkipsPermissions(t *testing.T) {
	t.Parallel()
	assert.False(t, skipsPermissions(nil))
	assert.True(t, skipsPermissions([]string{"--dangerously-skip-permissions"}))
	assert.True(t, skipsPermissions([]string{"-dangerously-skip-permissions=true"}))
	assert.False(t, skipsPermissions([]string{"--dangerously-skip-permissions=false"}))
}

func TestACPArgs(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{"acp"}, acpArgs(nil))
	assert.Equal(t, []string{"acp", "--sandbox"}, acpArgs([]string{"--sandbox"}))
}

func TestTrimTimes(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "Command exited with code 0.\n\nCommand output:\na.go",
		trimTimes("Created At: 2026-12-02T04:10:30Z\nCompleted At: 2026-12-02T04:10:30Z\nCommand exited with code 0.\n\nCommand output:\na.go"))
	assert.Equal(t, "plain", trimTimes("plain"))
}
