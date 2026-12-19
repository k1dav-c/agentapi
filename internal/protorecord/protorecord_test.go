package protorecord

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/coder/agentapi/lib/native/procutil"
)

func TestScrubber(t *testing.T) {
	t.Parallel()
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	scratch := t.TempDir()
	s := NewScrubber(scratch)
	in := `{"cwd":"` + scratch + `/a","log":"` + home + `/.claude/projects/` + encodePath(scratch) + `/x.jsonl",` +
		`"account":{"email":"someone@gmail.com","organization":"Someone's Organization","orgId":"abc"},` +
		`"workspaceName":"Jane's Workspace","note":"mail me at jane@corp.io",` +
		`"key":"sk-ant-api03-AAAAAAAAAAAAAAAAAAAA","auth":"Bearer abcdefghijklmnopqrstuvwxyz",` +
		`"tool":"{\"access_token\":\"tok123\"}","jwt":"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abc"}`
	out := s.String(in)
	assert.Contains(t, out, `"cwd":"/tmp/scratch/a"`)
	assert.Contains(t, out, `"log":"/home/user/.claude/projects/-tmp-scratch/x.jsonl"`)
	assert.Contains(t, out, `"email":"REDACTED"`)
	assert.Contains(t, out, `"organization":"REDACTED"`)
	assert.Contains(t, out, `"orgId":"REDACTED"`)
	assert.Contains(t, out, `"workspaceName":"REDACTED"`)
	assert.Contains(t, out, `mail me at user@example.com`)
	assert.Contains(t, out, `"key":"REDACTED"`)
	assert.Contains(t, out, `"auth":"REDACTED"`)
	assert.Contains(t, out, `\"access_token\":\"REDACTED\"`)
	assert.Contains(t, out, `"jwt":"REDACTED"`)
	assert.Empty(t, Check([]byte(out), home))
}

func TestScrubberWords(t *testing.T) {
	t.Parallel()
	u, err := user.Current()
	require.NoError(t, err)
	if len(u.Username) < 3 {
		t.Skip("short user name")
	}
	out := NewScrubber("").String("by " + u.Username + ", not " + u.Username + "x")
	assert.Equal(t, "by user, not "+u.Username+"x", out)
}

func TestScrubberFixtureRenumbersUUIDs(t *testing.T) {
	t.Parallel()
	f := &Fixture{Records: []Record{
		{Dir: DirStart, P: 1, Argv: []string{"claude", "--session-id=3F1D2C4B-5A69-4788-9A0B-1C2D3E4F5A6B"}},
		{Dir: DirIn, P: 1, Line: `{"a":"9b8c7d6e-5a69-4788-9a0b-1c2d3e4f5a6b","b":"3f1d2c4b-5a69-4788-9a0b-1c2d3e4f5a6b"}`},
	}}
	NewScrubber("").Fixture(f)
	assert.Equal(t, "--session-id=00000000-0000-4000-8000-000000000001", f.Records[0].Argv[1])
	assert.Equal(t, `{"a":"00000000-0000-4000-8000-000000000002","b":"00000000-0000-4000-8000-000000000001"}`, f.Records[1].Line)
}

func TestCheck(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, what string }{
		{`{"line":"{\"email\":\"a@b.co\"}"}`, "credential field"},
		{`token ghp_abcdefghijklmnopqrstuvwxyz0123`, "credential"},
		{`see /home/alice/x`, "home directory"},
		{`write bob@gmail.com`, "email"},
	} {
		findings := Check([]byte(tc.in))
		require.NotEmpty(t, findings, tc.in)
		assert.Equal(t, tc.what, findings[0].What, tc.in)
	}
	assert.Empty(t, Check([]byte(`{"email":"REDACTED","home":"/home/user/.codex","by":"noreply@anthropic.com"}`)))
	assert.NotEmpty(t, Check([]byte("at /opt/secret-place"), "secret-place"))
}

// TestFixturesAreScrubbed fails if a recorded fixture holds anything that
// looks like a secret, personal data or this machine's home directory, or
// an environment that isn't normalized: a synced plugin path, a plugin or
// connector known not to be generic, or lists of installed plugins, MCP
// servers, skills, commands or agents beyond the generic ones.
func TestFixturesAreScrubbed(t *testing.T) {
	t.Parallel()
	paths, err := filepath.Glob("../../lib/native/*/testdata/recorded/*.ndjson")
	require.NoError(t, err)
	require.NotEmpty(t, paths)
	var extra []string
	if home, err := os.UserHomeDir(); err == nil && home != "/" && home != HomeDir {
		extra = append(extra, home)
	}
	if u, err := user.Current(); err == nil && len(u.Username) >= 5 && u.Username != UserName {
		extra = append(extra, u.Username)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, f := range CheckFixture(data, extra...) {
			t.Errorf("%s: %s", path, f)
		}
		f, err := Parse(data)
		require.NoError(t, err, path)
		assert.NotEmpty(t, f.Header.CLIVersion, path)
		assert.Equal(t, ScratchDir, f.Header.CWD, path)
	}
}

// pipeProcess is a Process over pipes, for the recorder.
type pipeProcess struct {
	stdinR  *io.PipeReader
	stdinW  *io.PipeWriter
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter
	done    chan struct{}
}

func (p *pipeProcess) Stdin() io.WriteCloser { return p.stdinW }
func (p *pipeProcess) Stdout() io.Reader     { return p.stdoutR }
func (p *pipeProcess) Wait() error           { <-p.done; return errors.New("exit status 1") }
func (p *pipeProcess) Terminate() error      { return nil }
func (p *pipeProcess) Kill() error           { return nil }
func (p *pipeProcess) StderrTail() string    { return "" }

func TestRecorder(t *testing.T) {
	t.Parallel()
	rec := NewRecorder()
	p := &pipeProcess{done: make(chan struct{})}
	p.stdinR, p.stdinW = io.Pipe()
	p.stdoutR, p.stdoutW = io.Pipe()
	start := rec.Start(func(procutil.Command) (procutil.Process, error) { return p, nil })
	rec.Act(Action{Op: OpStart})
	proc, err := start(procutil.Command{Program: "/usr/local/bin/cli", Args: []string{"--x"}})
	require.NoError(t, err)

	// The CLI echoes what it reads, in two pieces.
	go func() {
		data, _ := io.ReadAll(p.stdinR)
		_, _ = p.stdoutW.Write(data[:3])
		_, _ = p.stdoutW.Write(data[3:])
		_ = p.stdoutW.Close()
		close(p.done)
	}()
	_, err = proc.Stdin().Write([]byte("{\"a\":1}\n{\"b\""))
	require.NoError(t, err)
	_, err = proc.Stdin().Write([]byte(":2}\n"))
	require.NoError(t, err)
	require.NoError(t, proc.Stdin().Close())
	out, err := io.ReadAll(proc.Stdout())
	require.NoError(t, err)
	assert.Equal(t, "{\"a\":1}\n{\"b\":2}\n", string(out))
	require.Error(t, proc.Wait())
	rec.ActErr(OpStart, errors.New("boom"))

	var dirs []string
	for _, r := range Ordered(rec.Records()) {
		dirs = append(dirs, r.Dir+":"+r.Line+strings.Join(r.Argv, " ")+r.Exit)
	}
	assert.Equal(t, []string{
		"act:", "start:cli --x", `in:{"a":1}`, `in:{"b":2}`, "eof:",
		`out:{"a":1}`, `out:{"b":2}`, "exit:exit status 1",
	}, dirs)
	assert.Equal(t, "boom", rec.Records()[0].Act.Err)

	f := &Fixture{Header: Header{Agent: "x", CLIVersion: "1"}, Records: rec.Records()}
	var buf bytes.Buffer
	require.NoError(t, f.Write(&buf))
	g, err := Parse(buf.Bytes())
	require.NoError(t, err)
	assert.Equal(t, FormatVersion, g.Header.Format)
	assert.Equal(t, f.Records, g.Records)
}

func TestOrderedMovesExit(t *testing.T) {
	t.Parallel()
	got := Ordered([]Record{
		{Dir: DirStart, P: 1}, {Dir: DirExit, P: 1, T: 5}, {Dir: DirOut, P: 1, T: 6, Line: "x"}, {Dir: DirAct, T: 7},
	})
	var dirs []string
	for _, r := range got {
		dirs = append(dirs, r.Dir)
	}
	assert.Equal(t, []string{DirStart, DirOut, DirExit, DirAct}, dirs)
}

func TestNormalizeEnvironment(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, in, want string }{
		{
			"claude init",
			`{"type":"system","subtype":"init","cwd":"/tmp/scratch","tools":["Bash","DesignSync","Read"],"mcp_servers":[{"name":"x","status":"connected"}],` +
				`"slash_commands":["mine"],"apiKeySource":"user","output_style":"Mine","agents":["claude","Explore"],"skills":["s"],` +
				`"plugins":[{"name":"p","path":"/home/user/.claude/plugins/synced/a_b/p"}],"messaging_socket_path":"/tmp/cc-socks/42.sock","model":"m"}`,
			`{"type":"system","subtype":"init","cwd":"/tmp/scratch","tools":["Bash","Read"],"mcp_servers":[],"slash_commands":[],"apiKeySource":"none",` +
				`"output_style":"default","agents":["general-purpose"],"skills":[],"plugins":[],"messaging_socket_path":"/tmp/cc-socks/0.sock","model":"m"}`,
		},
		{
			"claude initialize",
			`{"response":{"commands":[{"name":"x"}],"agents":[{"name":"claude","description":"mine"}],"available_output_styles":["default","Mine"],` +
				`"account":{"email":"REDACTED","subscriptionType":"Some Plan","apiProvider":"firstParty"},"pid":7,"claude_code_version":"2","current_permission_mode":"default"}}`,
			`{"response":{"commands":[],"agents":[{"name":"general-purpose","description":"General-purpose agent."}],"available_output_styles":["default"],` +
				`"account":{"email":"REDACTED","subscriptionType":"REDACTED","apiProvider":"firstParty"},"pid":1,"claude_code_version":"2","current_permission_mode":"default"}}`,
		},
		{
			"claude get_usage",
			`{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"seven_day":{"utilization":1},"extra_usage":{"user_disabled":true},"seven_day_x":null},"behaviors":{"day":{}}}`,
			`{"subscription_type":"REDACTED","rate_limits_available":true,"rate_limits":{"seven_day":{"utilization":1}}}`,
		},
		{
			"claude get_settings",
			`{"effective":{"theme":"dark"},"sources":[{"source":"policySettings"}],"applied":{"model":"m"}}`,
			`{"effective":{},"sources":[],"applied":{"model":"m"}}`,
		},
		{
			"codex account",
			`{"id":2,"result":{"account":{"type":"chatgpt","planType":"team"}}}`,
			`{"id":2,"result":{"account":{"type":"chatgpt","planType":"REDACTED"}}}`,
		},
		{
			"agy",
			`{"params":{"update":{"availableCommands":[{"name":"my-skill","description":"mine"}]}},"_meta":{"antigravity":{"tier":{"name":"Pro","id":"p"}}}}`,
			`{"params":{"update":{"availableCommands":[{"name":"compact","description":"Compact the conversation."}]}},"_meta":{"antigravity":{"tier":{"name":"REDACTED","id":"REDACTED"}}}}`,
		},
		{
			"claude initialize account, new field",
			`{"response":{"account":{"email":"a@b.co","organization":"Acme's Organization","subscriptionType":"Claude Max","apiProvider":"firstParty","seat":"x"},"claude_code_version":"2","current_permission_mode":"default"}}`,
			`{"response":{"account":{"email":"REDACTED","organization":"REDACTED","subscriptionType":"REDACTED","apiProvider":"firstParty","seat":"REDACTED"},"claude_code_version":"2","current_permission_mode":"default"}}`,
		},
		{
			"codex account/read",
			`{"id":2,"result":{"account":{"type":"chatgpt","email":"a@b.co","planType":"team","workspaceName":"Acme"},"requiresOpenaiAuth":true}}`,
			`{"id":2,"result":{"account":{"type":"chatgpt","email":"REDACTED","planType":"REDACTED","workspaceName":"REDACTED"},"requiresOpenaiAuth":true}}`,
		},
		{"nothing to do", `{"b":1, "a":"x"}`, `{"b":1, "a":"x"}`},
	} {
		got := normalizeEnvironment(tc.in)
		assert.Equal(t, tc.want, got, tc.name)
		assert.Empty(t, envFindings(got), tc.name)
	}
	assert.NotEmpty(t, envFindings(`{"plugins":[{"name":"x"}]}`))
	assert.NotEmpty(t, envFindings(`{"path":"/home/user/.claude/plugins/synced/a/b"}`))
	assert.NotEmpty(t, envFindings(`{"agents":["mine"]}`))
}

// TestCheckFixtureAccount fails a fixture that names the signed-in
// account: its email, organization, workspace, plan or IDs.
func TestCheckFixtureAccount(t *testing.T) {
	t.Parallel()
	fixture := func(line string) []byte {
		data, err := json.Marshal(Record{Dir: DirOut, P: 1, Line: line})
		require.NoError(t, err)
		return data
	}
	for _, line := range []string{
		`{"response":{"account":{"email":"REDACTED","organization":"Acme's Organization","apiProvider":"firstParty"}}}`,
		`{"response":{"account":{"email":"REDACTED","subscriptionType":"Claude Max","apiProvider":"firstParty"}}}`,
		`{"result":{"account":{"type":"chatgpt","email":"REDACTED","planType":"team"}}}`,
		`{"result":{"account":{"type":"chatgpt","workspaceName":"Acme"}}}`,
		`{"result":{"account":{"type":"chatgpt","seat":"x"}}}`,
		`{"result":{"userId":"user-AbCdEf0123456789"}}`,
		`{"result":{"workspaceRouting":{"chatgptAccountId":"00000000-0000-4000-8000-000000000003"}}}`,
		`{"oauthAccount":{"accountUuid":"00000000-0000-4000-8000-000000000003"}}`,
		`{"oauthAccount":{"organizationUuid":"00000000-0000-4000-8000-000000000004"}}`,
		`{"oauthAccount":{"organizationName":"Acme"}}`,
		`{"subscription_type":"max","rate_limits_available":true}`,
		`{"_meta":{"tier":{"name":"Pro","id":"REDACTED"}}}`,
	} {
		assert.NotEmpty(t, CheckFixture(fixture(line)), line)
	}
	for _, line := range []string{
		`{"response":{"account":{"email":"REDACTED","organization":"REDACTED","subscriptionType":"REDACTED","apiProvider":"firstParty"}}}`,
		`{"result":{"account":{"type":"chatgpt","email":"REDACTED","planType":"REDACTED","workspaceName":"REDACTED"},"userId":"REDACTED",` +
			`"workspaceRouting":{"chatgptAccountId":"REDACTED","backendOrigin":"https://chatgpt.com"}}}`,
		`{"result":{"account":null,"requiresOpenaiAuth":true}}`,
	} {
		assert.Empty(t, CheckFixture(fixture(line)), line)
	}
}
