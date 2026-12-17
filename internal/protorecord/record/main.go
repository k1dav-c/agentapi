// Command record records protocol fixtures for the native adapters' replay
// tests: it drives each adapter (lib/native/claude, codex, pi, agy) against
// the real, logged-in CLI through a few cheap scenarios, records the
// stdin/stdout exchange with protorecord.Recorder (a tee around the
// adapter's StartProcess; no production flag is involved), scrubs it, and
// writes lib/native/<agent>/testdata/recorded/<scenario>.ndjson.
//
//	go run ./internal/protorecord/record [-agents claude,codex,pi,agy] [-scenarios plain,...] [-root .]
//
// make record-fixtures runs it. It needs the CLIs on PATH (or -bin
// claude=/path/to/claude) and signed in; it never logs one in, and skips an
// agent whose CLI is missing or whose adapter reports a login is needed.
// The scenarios run in a scratch project under the system's temporary
// directory, with the cheapest model each CLI offers:
//
//   - plain: one short turn.
//   - approval: a shell command in ask mode, approved (not Pi, which has
//     no ask mode).
//   - interrupt: a long answer, interrupted once the reply started.
//   - settings: a turn, a model change in the session, another turn.
//   - resume: a turn, the adapter closed, a new one that resumes the
//     session for a second turn.
//
// The CLIs write their own session logs as they always do
// (~/.claude/projects/<scratch>, ~/.codex/sessions, ~/.pi/agent/sessions,
// agy's conversations); the command prints the session refs it saw so they
// can be removed. A fixture is written only if protorecord.Check finds no
// secret or personal data in it after scrubbing. A nightly job can run it
// and compare the new fixtures' replay with the adapter: a protocol change
// shows as a replay test that fails, or as drift warnings, which the
// command prints.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/agentapi/internal/protorecord"
	"github.com/coder/agentapi/lib/agentstate"
	"github.com/coder/agentapi/lib/native"
	"github.com/coder/agentapi/lib/native/agy"
	"github.com/coder/agentapi/lib/native/claude"
	"github.com/coder/agentapi/lib/native/codex"
	"github.com/coder/agentapi/lib/native/pi"
	"github.com/coder/agentapi/lib/native/procutil"
)

// agentSpec is what the recorder knows of one agent.
type agentSpec struct {
	name    string
	program string
	// args are the user arguments the factory gets.
	args []string
	// factory creates the adapter factory for a recording.
	factory func(program string, args []string, cwd string, env []string, log *slog.Logger, start procutil.StartFunc) (native.Factory, error)
	// models are the cheap models to pick from, in order of preference;
	// the second one found is what the settings scenario changes to.
	models []string
	// effort is the effort set with the model, if the agent has efforts.
	effort string
	// ask is the permission mode that asks before running a command; empty
	// for an agent without permission modes.
	ask agentstate.PermissionMode
}

var agents = []agentSpec{
	{
		name: "claude", program: "claude",
		// The user's settings, skills and MCP servers stay out of the
		// recording.
		args:   []string{"--strict-mcp-config", "--disable-slash-commands"},
		models: []string{"haiku", "sonnet"},
		effort: "low",
		ask:    agentstate.PermissionModeAsk,
		factory: func(program string, args []string, cwd string, env []string, log *slog.Logger, start procutil.StartFunc) (native.Factory, error) {
			return claude.NewFactory(claude.Config{Program: program, Args: args, CWD: cwd, Env: env, Logger: log, StartProcess: start})
		},
	},
	{
		name: "codex", program: "codex",
		models: []string{"gpt-5.6-luna", "gpt-6-luna"},
		effort: "low",
		ask:    agentstate.PermissionModeAsk,
		factory: func(program string, args []string, cwd string, env []string, log *slog.Logger, start procutil.StartFunc) (native.Factory, error) {
			return codex.NewFactory(codex.Config{Program: program, Args: args, CWD: cwd, Env: env, Logger: log, StartProcess: start})
		},
	},
	{
		name: "pi", program: "pi",
		models: []string{"openai-codex/gpt-5.6-luna", "openai-codex/gpt-6-luna"},
		effort: "low",
		factory: func(program string, args []string, cwd string, env []string, log *slog.Logger, start procutil.StartFunc) (native.Factory, error) {
			return pi.NewFactory(pi.Config{Program: program, Args: args, CWD: cwd, Env: env, Logger: log, StartProcess: start})
		},
	},
	{
		name: "agy", program: "agy",
		models: []string{"gemini-4-hydrogen", "gemini-4-carbon"},
		effort: "low",
		ask:    agentstate.PermissionModeAsk,
		factory: func(program string, args []string, cwd string, env []string, log *slog.Logger, start procutil.StartFunc) (native.Factory, error) {
			return agy.NewFactory(agy.Config{Program: program, Args: args, CWD: cwd, Env: env, Logger: log, StartProcess: start})
		},
	},
}

var scenarios = []string{"plain", "approval", "interrupt", "settings", "resume"}

func main() {
	agentList := flag.String("agents", "claude,codex,pi,agy", "agents to record")
	scenarioList := flag.String("scenarios", strings.Join(scenarios, ","), "scenarios to record")
	root := flag.String("root", ".", "repository root the fixtures are written under")
	bins := flag.String("bin", "", "CLI paths, agent=path,... (default: from PATH)")
	listOnly := flag.Bool("list", false, "only print each agent's setting options")
	rescrub := flag.Bool("rescrub", false, "only scrub the fixtures already recorded again (after the scrubber changed)")
	flag.Parse()
	if *rescrub {
		if err := rescrubAll(*root); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		return
	}

	paths := map[string]string{}
	for _, kv := range strings.Split(*bins, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			paths[k] = v
		}
	}
	wantAgents := strings.Split(*agentList, ",")
	wantScenarios := strings.Split(*scenarioList, ",")
	failed := false
	for _, spec := range agents {
		if !slices.Contains(wantAgents, spec.name) {
			continue
		}
		program := paths[spec.name]
		if program == "" {
			p, err := exec.LookPath(spec.program)
			if err != nil {
				fmt.Printf("%s: skipped: %s is not installed\n", spec.name, spec.program)
				continue
			}
			program = p
		}
		r := &runner{spec: spec, program: program, root: *root}
		if err := r.prepare(); err != nil {
			fmt.Printf("%s: skipped: %v\n", spec.name, err)
			continue
		}
		if *listOnly {
			r.list()
			r.cleanup()
			continue
		}
		for _, sc := range wantScenarios {
			if sc == "approval" && spec.ask == "" {
				fmt.Printf("%s/%s: skipped: no ask mode\n", spec.name, sc)
				continue
			}
			if err := r.record(sc); err != nil {
				fmt.Printf("%s/%s: FAILED: %v\n", spec.name, sc, err)
				failed = true
				if errors.Is(err, errLogin) {
					break
				}
			}
		}
		r.cleanup()
	}
	if failed {
		os.Exit(1)
	}
}

var errLogin = errors.New("the agent is not logged in")

// runner records one agent.
type runner struct {
	spec    agentSpec
	program string
	root    string
	version string
	scratch string
	env     []string
	// model, model2 are the cheap models picked.
	model, model2 string
}

func (r *runner) prepare() error {
	out, err := exec.Command(r.program, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s --version: %w", r.program, err)
	}
	r.version = strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	r.scratch, err = os.MkdirTemp("", "agentapi-record-"+r.spec.name+"-")
	if err != nil {
		return err
	}
	r.scratch = filepath.Join(r.scratch, "project")
	if err := os.Mkdir(r.scratch, 0o755); err != nil {
		return err
	}
	r.env = cleanEnv()
	return nil
}

func (r *runner) cleanup() {
	_ = os.RemoveAll(filepath.Dir(r.scratch))
}

// cleanEnv is this process's environment without what points at an agent
// session or Tendyard it may run in.
func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "AGENTAPI_") || strings.HasPrefix(k, "CLAUDE_CODE_") ||
			slices.Contains([]string{"CLAUDECODE", "CLAUDE_PID", "AI_AGENT", "CODEX_THREAD_ID", "CODEX_SANDBOX"}, k) {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// session is one recording.
type session struct {
	r       *runner
	rec     *protorecord.Recorder
	watch   *protorecord.Watch
	factory native.Factory
	a       native.Adapter
	logs    *logBuffer
	opts    native.SettingOptions
	// refsSeen are the session refs, for removing the CLI's logs.
	refsSeen []string
}

func (r *runner) newSession() (*session, error) {
	rec := protorecord.NewRecorder()
	logs := &logBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	f, err := r.spec.factory(r.program, r.spec.args, r.scratch, r.env, log, rec.Start(procutil.Start))
	if err != nil {
		return nil, err
	}
	return &session{r: r, rec: rec, watch: protorecord.NewWatch(nil), factory: f, logs: logs}, nil
}

func (s *session) wait(c protorecord.Cond, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := s.watch.WaitFor(ctx, c); err != nil {
		return fmt.Errorf("waiting for %+v (have %+v): %w", c, s.watch.Count(), err)
	}
	return nil
}

func (s *session) start(resume bool) error {
	ref := ""
	if resume {
		ref = s.watch.Ref()
		if ref == "" {
			return errors.New("no session ref to resume")
		}
	}
	a, err := s.factory(native.Resume{Ref: ref})
	if err != nil {
		return err
	}
	s.a = a
	s.rec.Act(protorecord.Action{Op: protorecord.OpStart, Resume: resume})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	err = a.Start(ctx, s.watch)
	s.rec.ActErr(protorecord.OpStart, err)
	var login *native.LoginRequiredError
	if errors.As(err, &login) {
		return fmt.Errorf("%w: %v", errLogin, err)
	}
	return err
}

func (s *session) options() error {
	c, ok := s.a.(native.Configurable)
	if !ok {
		return nil
	}
	s.rec.Act(protorecord.Action{Op: protorecord.OpOptions})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	opts, err := c.SettingOptions(ctx)
	s.rec.ActErr(protorecord.OpOptions, err)
	s.opts = opts
	return err
}

func (s *session) settings(set agentstate.Settings) error {
	c, ok := s.a.(native.Configurable)
	if !ok {
		return errors.New("the adapter has no settings")
	}
	s.rec.Act(protorecord.Action{Op: protorecord.OpSettings, Settings: &set})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err := c.ApplySettings(ctx, set)
	s.rec.ActErr(protorecord.OpSettings, err)
	return err
}

// turn sends a prompt once the turns before completed.
func (s *session) turn(text string) error {
	after := protorecord.Cond{TurnsCompleted: s.watch.Count().TurnsCompleted}
	s.rec.Act(protorecord.Action{Op: protorecord.OpTurn, Text: text, After: &after})
	err := s.a.StartTurn(context.Background(), native.Input{Text: text})
	s.rec.ActErr(protorecord.OpTurn, err)
	return err
}

// waitTurn waits for the n-th turn to complete, and fails if it failed: a
// recording of a model that refuses is no use.
func (s *session) waitTurn(n int) error {
	if err := s.wait(protorecord.Cond{TurnsCompleted: n}, 3*time.Minute); err != nil {
		return err
	}
	if res := s.watch.Results()[n-1]; res.Error != "" || res.StopReason == native.StopReasonError {
		return fmt.Errorf("turn %d failed: %s %s", n, res.StopReason, res.Error)
	}
	return nil
}

// respond waits for the n-th request and answers it with its first option
// of kind.
func (s *session) respond(n int, kind agentstate.OptionKind) error {
	if err := s.wait(protorecord.Cond{Requests: n}, 3*time.Minute); err != nil {
		return err
	}
	req, ok := s.watch.OpenRequest()
	if !ok {
		return errors.New("the request closed before it was answered")
	}
	i := slices.IndexFunc(req.Options, func(o agentstate.RequestOption) bool { return o.Kind == kind })
	if i < 0 {
		return fmt.Errorf("request %q has no %s option", req.Title, kind)
	}
	after := protorecord.Cond{Requests: n}
	s.rec.Act(protorecord.Action{Op: protorecord.OpRespond, Option: kind, After: &after})
	err := s.a.Respond(context.Background(), req.ID, agentstate.Response{OptionID: req.Options[i].ID})
	s.rec.ActErr(protorecord.OpRespond, err)
	s.watch.Responded(req.ID)
	return err
}

// interrupt interrupts the turn under way once its reply started.
func (s *session) interrupt() error {
	c := s.watch.Count()
	after := protorecord.Cond{TurnsStarted: c.TurnsCompleted + 1, Replies: c.Replies + 1}
	if err := s.wait(after, 3*time.Minute); err != nil {
		return err
	}
	s.rec.Act(protorecord.Action{Op: protorecord.OpInterrupt, After: &after})
	err := s.a.Interrupt(context.Background())
	s.rec.ActErr(protorecord.OpInterrupt, err)
	return err
}

// close closes the adapter and waits for it.
func (s *session) close() error {
	after := protorecord.Cond{TurnsCompleted: s.watch.Count().TurnsCompleted}
	s.rec.Act(protorecord.Action{Op: protorecord.OpClose, After: &after})
	err := s.a.Close()
	s.rec.ActErr(protorecord.OpClose, err)
	done := make(chan error, 1)
	go func() { done <- s.a.Wait() }()
	select {
	case exitErr := <-done:
		// The CLI's exit status isn't the recording's concern: Claude
		// Code exits with 1 after an interrupted turn.
		_ = exitErr
	case <-time.After(30 * time.Second):
		return errors.New("the adapter didn't end after Close")
	}
	return err
}

// pickModels picks the cheap models from the options.
func (r *runner) pickModels(opts native.SettingOptions) {
	var found []string
	for _, want := range r.spec.models {
		for _, m := range opts.Models {
			if m.ID == want && !slices.Contains(found, m.ID) {
				found = append(found, m.ID)
			}
		}
	}
	if len(found) == 0 {
		// The first model whose name says it is small.
		for _, m := range opts.Models {
			id := strings.ToLower(m.ID)
			if strings.Contains(id, "mini") || strings.Contains(id, "luna") || strings.Contains(id, "haiku") {
				found = append(found, m.ID)
			}
		}
	}
	if len(found) > 0 {
		r.model = found[0]
	}
	if len(found) > 1 {
		r.model2 = found[1]
	}
}

// setup applies the cheap model and, for approval, the ask mode.
func (s *session) setup(ask bool) error {
	if err := s.options(); err != nil {
		return err
	}
	s.r.pickModels(s.opts)
	set := agentstate.Settings{Model: s.r.model}
	if set.Model != "" {
		if m, ok := s.opts.Model(set.Model); ok && slices.Contains(m.Efforts, s.r.spec.effort) {
			set.Effort = s.r.spec.effort
		}
	}
	if ask {
		set.PermissionMode = s.r.spec.ask
	}
	if set.IsZero() {
		return nil
	}
	return s.settings(set)
}

func (r *runner) list() {
	s, err := r.newSession()
	if err == nil {
		err = s.start(false)
	}
	if err == nil {
		err = s.options()
	}
	if err != nil {
		fmt.Printf("%s: %v\n", r.spec.name, err)
		return
	}
	fmt.Printf("%s %s: settings %+v\n", r.spec.name, r.version, s.a.(native.Configurable).Settings())
	for _, m := range s.opts.Models {
		fmt.Printf("  %s %v\n", m.ID, m.Efforts)
	}
	_ = s.close()
}

func (r *runner) record(scenario string) error {
	s, err := r.newSession()
	if err != nil {
		return err
	}
	err = s.run(scenario)
	if s.a != nil {
		if cerr := s.close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return fmt.Errorf("%w\nwarnings:\n%s", err, s.logs.String())
	}
	fmt.Printf("%s/%s: recorded (%s, model %s); session refs %v\n", r.spec.name, scenario, r.version, r.model, s.refs())
	if w := s.logs.String(); w != "" {
		fmt.Printf("%s/%s: adapter warnings:\n%s", r.spec.name, scenario, w)
	}
	return r.write(scenario, s)
}

func (s *session) refs() []string { return s.refsSeen }

func (s *session) run(scenario string) error {
	if err := s.start(false); err != nil {
		return err
	}
	if err := s.setup(scenario == "approval"); err != nil {
		return err
	}
	defer func() { s.refsSeen = append(s.refsSeen, s.watch.Ref()) }()
	switch scenario {
	case "plain":
		if err := s.turn("Reply with exactly one word: pong"); err != nil {
			return err
		}
		return s.waitTurn(1)
	case "approval":
		if err := s.turn("Run the shell command `touch approved.txt` in the current directory, then reply with exactly: done"); err != nil {
			return err
		}
		if err := s.respond(1, agentstate.OptionKindAllow); err != nil {
			return err
		}
		return s.waitTurn(1)
	case "interrupt":
		if err := s.turn("Write the numbers from 1 to 400 in words, one per line, with no other text."); err != nil {
			return err
		}
		if err := s.interrupt(); err != nil {
			return err
		}
		return s.waitTurn(1)
	case "settings":
		if err := s.turn("Reply with exactly one word: one"); err != nil {
			return err
		}
		if err := s.waitTurn(1); err != nil {
			return err
		}
		if s.r.model2 == "" {
			return errors.New("no second cheap model to change to")
		}
		if err := s.settings(agentstate.Settings{Model: s.r.model2}); err != nil {
			return err
		}
		if err := s.turn("Reply with exactly one word: two"); err != nil {
			return err
		}
		return s.waitTurn(2)
	case "resume":
		if err := s.turn("Remember the word kiwi. Reply with exactly one word: ok"); err != nil {
			return err
		}
		if err := s.waitTurn(1); err != nil {
			return err
		}
		s.refsSeen = append(s.refsSeen, s.watch.Ref())
		if err := s.close(); err != nil {
			return err
		}
		if err := s.start(true); err != nil {
			return err
		}
		if err := s.turn("Which word did I ask you to remember? Reply with just that word."); err != nil {
			return err
		}
		return s.waitTurn(2)
	}
	return fmt.Errorf("unknown scenario %q", scenario)
}

// write scrubs the recording and writes it, unless Check finds anything.
func (r *runner) write(scenario string, s *session) error {
	f := &protorecord.Fixture{
		Header: protorecord.Header{
			Agent: r.spec.name, CLIVersion: r.version, Scenario: scenario,
			Recorded: time.Now().UTC().Format("2006-01-02"),
			Args:     append([]string(nil), r.spec.args...), CWD: r.scratch,
		},
		Records: protorecord.Ordered(s.rec.Records()),
	}
	protorecord.NewScrubber(r.scratch).Fixture(f)
	dir := filepath.Join(r.root, "lib", "native", r.spec.name, "testdata", "recorded")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeFixture(filepath.Join(dir, scenario+".ndjson"), f)
}

// rescrubAll scrubs the recorded fixtures under root again.
func rescrubAll(root string) error {
	paths, err := filepath.Glob(filepath.Join(root, "lib", "native", "*", "testdata", "recorded", "*.ndjson"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		f, err := protorecord.Load(path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		protorecord.NewScrubber("").Fixture(f)
		if err := writeFixture(path, f); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		fmt.Printf("%s: scrubbed\n", path)
	}
	return nil
}

// writeFixture writes a scrubbed fixture, unless Check finds anything in
// it.
func writeFixture(path string, f *protorecord.Fixture) error {
	var buf strings.Builder
	if err := f.Write(&buf); err != nil {
		return err
	}
	var extra []string
	if home, err := os.UserHomeDir(); err == nil {
		extra = append(extra, home)
	}
	if u, err := user.Current(); err == nil {
		extra = append(extra, u.Username)
	}
	if h, err := os.Hostname(); err == nil {
		extra = append(extra, h)
	}
	if findings := protorecord.CheckFixture([]byte(buf.String()), extra...); len(findings) > 0 {
		for _, finding := range findings {
			fmt.Printf("%s: %s\n", path, finding)
		}
		return errors.New("the scrubbed fixture still has personal data; not written")
	}
	return os.WriteFile(path, []byte(buf.String()), 0o644)
}

// logBuffer collects the adapter's warnings.
type logBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
