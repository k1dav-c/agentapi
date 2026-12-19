package protoreplay_test

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/internal/protorecord"
	"github.com/coder/agentapi/internal/protorecord/protoreplay"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/claude"
	"github.com/coder/agentapi/lib/native/procutil"
)

// failures is a testing.TB that records failures instead of failing,
// for checking that a replay fails.
type failures struct {
	testing.TB
	mu   sync.Mutex
	errs []string
}

func (f *failures) Errorf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs = append(f.errs, fmt.Sprintf(format, args...))
}

func (f *failures) Error(args ...any)                 { f.Errorf("%s", fmt.Sprint(args...)) }
func (f *failures) Fatalf(format string, args ...any) { f.Errorf(format, args...); f.FailNow() }
func (f *failures) Fatal(args ...any)                 { f.Error(args...); f.FailNow() }
func (f *failures) FailNow()                          { runtime.Goexit() }
func (f *failures) Fail()                             {}
func (f *failures) Helper()                           {}

func (f *failures) all() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.errs, "\n")
}

// replayFails replays f with the Claude Code adapter and returns how it
// failed.
func replayFails(t *testing.T, f *protorecord.Fixture) string {
	t.Helper()
	tb := &failures{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		protoreplay.RunFixture(tb, f, claudeOptions())
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the replay didn't end")
	}
	return tb.all()
}

func claudeOptions() protoreplay.Options {
	return protoreplay.Options{
		Timeout: 300 * time.Millisecond,
		Factory: func(env protoreplay.Env) (native.Factory, error) {
			return claude.NewFactory(claude.Config{
				Program: "claude", Args: env.Args, CWD: env.CWD, Env: []string{}, Logger: env.Logger, StartProcess: env.Start,
				AuthStatus: func(_ context.Context, _ procutil.Command) ([]byte, error) {
					return []byte(`{"loggedIn":true}`), nil
				},
			})
		},
	}
}

func loadPlain(t *testing.T) *protorecord.Fixture {
	t.Helper()
	f, err := protorecord.Load("../../../lib/native/claude/testdata/recorded/plain.ndjson")
	require.NoError(t, err)
	return f
}

// edit replaces old with new in the first record of dir whose line has
// old.
func edit(t *testing.T, f *protorecord.Fixture, dir, old, new string) {
	t.Helper()
	for i, r := range f.Records {
		if r.Dir == dir && strings.Contains(r.Line, old) {
			f.Records[i].Line = strings.Replace(r.Line, old, new, 1)
			return
		}
	}
	t.Fatalf("no %s record has %q", dir, old)
}

func TestReplayPasses(t *testing.T) {
	t.Parallel()
	assert.Empty(t, replayFails(t, loadPlain(t)))
}

// A change in what the adapter writes (or what the CLI expects) fails the
// replay with the line that differs.
func TestReplayCatchesWrites(t *testing.T) {
	t.Parallel()
	f := loadPlain(t)
	edit(t, f, protorecord.DirIn, `"model":"haiku"`, `"model":"haiku-2"`)
	got := replayFails(t, f)
	assert.Contains(t, got, "the adapter didn't write the recorded line")
	assert.Contains(t, got, `$.request.model: recorded "haiku-2", got "haiku"`)
}

// A record type the adapter doesn't know fails the replay with the
// adapter's drift warning.
func TestReplayCatchesNewRecords(t *testing.T) {
	t.Parallel()
	f := loadPlain(t)
	edit(t, f, protorecord.DirOut, `"type":"rate_limit_event"`, `"type":"rate_limit_event_v2"`)
	got := replayFails(t, f)
	assert.Contains(t, got, "protocol drift")
	assert.Contains(t, got, "rate_limit_event_v2")
}

// A changed command line fails the replay.
func TestReplayCatchesArgs(t *testing.T) {
	t.Parallel()
	f := loadPlain(t)
	for i, r := range f.Records {
		if r.Dir == protorecord.DirStart {
			f.Records[i].Argv = append(r.Argv, "--new-flag")
		}
	}
	assert.Contains(t, replayFails(t, f), "the command line differs")
}

// A turn the CLI never ends fails the replay.
func TestReplayCatchesLostTurnEnd(t *testing.T) {
	t.Parallel()
	f := loadPlain(t)
	var kept []protorecord.Record
	for _, r := range f.Records {
		if r.Dir == protorecord.DirOut && (strings.Contains(r.Line, `"type":"result"`) || strings.Contains(r.Line, `"state":"idle"`)) {
			continue
		}
		kept = append(kept, r)
	}
	f.Records = kept
	// The adapter doesn't ask for the usage a turn's end makes it ask
	// for, or, where the recording closed the CLI before that request went
	// out (it races the close), never reports the turn completed.
	assert.Regexp(t, `"subtype":"get_usage"|TurnsCompleted:0`, replayFails(t, f))
}
