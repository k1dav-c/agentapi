package protorecord

import (
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Placeholders the scrubber puts in place of personal data.
const (
	ScratchDir   = "/tmp/scratch"
	HomeDir      = "/home/user"
	UserName     = "user"
	HostName     = "host"
	Email        = "user@example.com"
	Redacted     = "REDACTED"
	uuidTemplate = "00000000-0000-4000-8000-%012d"
)

var (
	// No word boundaries: a UUID can stand next to "_" (Claude Code's
	// plugins/synced/<org>_<id>).
	uuidRe  = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	emailRe = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	// secretRes match credentials by their shape.
	secretRes = []*regexp.Regexp{
		regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{8,}`),
		regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{20,}`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]*`),
		regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`),
		regexp.MustCompile(`\bya29\.[0-9A-Za-z_-]{10,}`),
		regexp.MustCompile(`\b1//[0-9A-Za-z_-]{30,}`),
		regexp.MustCompile(`\bxox[abprs]-[0-9A-Za-z-]{10,}`),
		regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/-]{16,}=*`),
	}
	// secretKeyRe matches JSON string fields that hold credentials or
	// account data, whatever their value looks like; secretKeyEscRe the
	// same in JSON that is itself a string (a tool's output).
	secretKeyRe    = secretKeyRegexp(`"`)
	secretKeyEscRe = secretKeyRegexp(`\\"`)
	// homeRe matches a home directory other than the placeholder.
	homeRe = regexp.MustCompile(`(?:/home|/Users)/([A-Za-z0-9._-]+)`)
)

// secretKeys are the JSON fields whose values are scrubbed.
const secretKeys = `[a-z_]*email[a-z_]*|[a-z_]*token|[a-z_]*tokens|api_?key|[a-z_]*secret|password|authorization|cookie|` +
	`org(?:anization)?(?:_?(?:id|uuid|name))?|account_?(?:id|uuid|name)|chatgpt_?account_?id|user_?(?:id|uuid|name)|` +
	`project_?id|workspace_?(?:id|name)|full_?name`

// secretKeyRegexp matches a field of secretKeys with quote as its quote:
// groups 1 and 3 are around the value, group 2.
func secretKeyRegexp(quote string) *regexp.Regexp {
	value := `(?:[^"\\]|\\[^"])*`
	if quote == `"` {
		value = `(?:[^"\\]|\\.)*`
	}
	return regexp.MustCompile(`(?i)(` + quote + `(?:` + secretKeys + `)` + quote + `\s*:\s*` + quote + `)(` + value + `)(` + quote + `)`)
}

// Scrubber replaces personal data and secrets in a fixture.
type Scrubber struct {
	// literals are replaced in order, longest first.
	literals [][2]string
	// words are replaced where they stand alone (the user and host names).
	words [][2]string
}

// NewScrubber returns a scrubber for a recording made in scratch, by the
// current user on this machine. The scratch directory becomes ScratchDir,
// the home directory HomeDir, the user and host names UserName and
// HostName.
func NewScrubber(scratch string) *Scrubber {
	s := &Scrubber{}
	if scratch != "" {
		s.addPath(scratch, ScratchDir)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		s.addPath(home, HomeDir)
	}
	if u, err := user.Current(); err == nil {
		if len(u.Username) >= 3 {
			s.words = append(s.words, [2]string{u.Username, UserName})
		}
		if len(u.Name) >= 3 && u.Name != u.Username {
			s.words = append(s.words, [2]string{u.Name, "User"})
		}
	}
	if h, err := os.Hostname(); err == nil && len(h) >= 3 && h != "localhost" {
		s.words = append(s.words, [2]string{h, HostName})
	}
	sort.SliceStable(s.literals, func(i, j int) bool { return len(s.literals[i][0]) > len(s.literals[j][0]) })
	return s
}

// addPath replaces path, and the path it resolves to, with to, also
// where they are encoded as a directory name the way Claude Code names its
// projects (/tmp/a.b → -tmp-a-b).
func (s *Scrubber) addPath(path, to string) {
	paths := []string{path}
	if real, err := filepath.EvalSymlinks(path); err == nil && real != path {
		paths = append(paths, real)
	}
	for _, p := range paths {
		s.literals = append(s.literals, [2]string{p, to}, [2]string{encodePath(p), encodePath(to)})
	}
}

// encodePath is path as Claude Code's project directory name.
func encodePath(path string) string {
	return regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(path, "-")
}

// AddLiteral replaces old with new as well, before the built-in rules.
func (s *Scrubber) AddLiteral(old, new string) {
	if old != "" {
		s.literals = append([][2]string{{old, new}}, s.literals...)
	}
}

// String scrubs one string: paths, credentials, emails, user and host
// names. UUIDs are left to Fixture, which renumbers them consistently.
func (s *Scrubber) String(in string) string {
	out := in
	for _, l := range s.literals {
		out = strings.ReplaceAll(out, l[0], l[1])
	}
	for _, re := range []*regexp.Regexp{secretKeyRe, secretKeyEscRe} {
		out = re.ReplaceAllStringFunc(out, func(m string) string {
			parts := re.FindStringSubmatch(m)
			if parts[2] == "" || parts[2] == Redacted {
				return m
			}
			return parts[1] + Redacted + parts[3]
		})
	}
	for _, re := range secretRes {
		out = re.ReplaceAllString(out, Redacted)
	}
	out = emailRe.ReplaceAllStringFunc(out, func(m string) string {
		if allowedEmail(m) {
			return m
		}
		return Email
	})
	for _, w := range s.words {
		out = replaceWord(out, w[0], w[1])
	}
	return out
}

// replaceWord replaces old where it isn't part of a longer word.
func replaceWord(in, old, new string) string {
	re := regexp.MustCompile(`(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(old) + `($|[^A-Za-z0-9_])`)
	for {
		out := re.ReplaceAllString(in, "${1}"+new+"${2}")
		if out == in {
			return out
		}
		in = out
	}
}

// allowedEmail reports whether an address is no one's: a placeholder or a
// product's no-reply address.
func allowedEmail(addr string) bool {
	a := strings.ToLower(addr)
	return a == Email || strings.HasSuffix(a, "@example.com") || strings.HasPrefix(a, "noreply@") || strings.HasPrefix(a, "no-reply@")
}

// Fixture normalizes the CLI's environment in what it wrote (see
// normalizeEnvironment), scrubs every string of a fixture, then renumbers the UUIDs (the
// session, thread and account IDs) in order of appearance, the same UUID
// to the same number throughout, so a replay still sees which are equal.
func (s *Scrubber) Fixture(f *Fixture) {
	uuids := map[string]string{}
	fix := func(in string) string {
		out := s.String(in)
		return uuidRe.ReplaceAllStringFunc(out, func(u string) string {
			key := strings.ToLower(u)
			if r, ok := uuids[key]; ok {
				return r
			}
			r := fmt.Sprintf(uuidTemplate, len(uuids)+1)
			uuids[key] = r
			return r
		})
	}
	f.Header.CWD = fix(f.Header.CWD)
	f.Header.Note = fix(f.Header.Note)
	for i := range f.Header.Args {
		f.Header.Args[i] = fix(f.Header.Args[i])
	}
	for i := range f.Records {
		r := &f.Records[i]
		if r.Dir == DirOut {
			r.Line = normalizeEnvironment(r.Line)
		}
		r.Line = fix(r.Line)
		r.Exit = fix(r.Exit)
		for j := range r.Argv {
			r.Argv[j] = fix(r.Argv[j])
		}
		if r.Act != nil {
			r.Act.Text = fix(r.Act.Text)
			r.Act.Err = fix(r.Act.Err)
		}
	}
}

// Finding is something in a fixture that looks like a secret or personal
// data.
type Finding struct {
	Line int
	What string
	// Match is the start of what matched.
	Match string
}

func (f Finding) String() string {
	return fmt.Sprintf("line %d: %s: %q", f.Line, f.What, f.Match)
}

// Check looks for secrets and personal data in data, a fixture or any
// other text file: credentials by shape or by their JSON field, emails,
// home directories other than HomeDir, and each of extra (the real home
// directory, say).
func Check(data []byte, extra ...string) []Finding {
	var out []Finding
	for i, raw := range strings.Split(string(data), "\n") {
		// A fixture's lines are JSON strings in JSON: check them unescaped.
		line := strings.ReplaceAll(raw, `\"`, `"`)
		add := func(what, match string) {
			if len(match) > 40 {
				match = match[:40] + "…"
			}
			out = append(out, Finding{Line: i + 1, What: what, Match: match})
		}
		for _, re := range secretRes {
			for _, m := range re.FindAllString(line, -1) {
				add("credential", m)
			}
		}
		for _, m := range secretKeyRe.FindAllStringSubmatch(line, -1) {
			if v := m[2]; v != "" && v != Redacted && !strings.EqualFold(v, "null") {
				add("credential field", m[0])
			}
		}
		for _, m := range emailRe.FindAllString(line, -1) {
			if !allowedEmail(m) && !strings.Contains(m, "@anthropic.com") && !strings.Contains(m, "@openai.com") {
				add("email", m)
			}
		}
		for _, m := range homeRe.FindAllStringSubmatch(line, -1) {
			if m[1] != UserName {
				add("home directory", m[0])
			}
		}
		for _, e := range extra {
			if e != "" && strings.Contains(line, e) {
				add("personal", e)
			}
		}
	}
	return out
}

// CheckFixture is Check for a fixture, plus the environment of each line
// the CLI wrote: lists of what the user installed must be empty or
// generic, and the signed-in account's values (but its kind), plan and
// tier REDACTED (see normalizeEnvironment).
func CheckFixture(data []byte, extra ...string) []Finding {
	out := Check(data, extra...)
	for i, raw := range strings.Split(string(data), "\n") {
		var r Record
		if json.Unmarshal([]byte(raw), &r) != nil || r.Line == "" {
			continue
		}
		for _, what := range envFindings(r.Line) {
			out = append(out, Finding{Line: i + 1, What: what, Match: clipString(r.Line)})
		}
	}
	// Every UUID is one the scrubber numbered: an account's or an
	// organization's can't be told from a session's.
	for i, raw := range strings.Split(string(data), "\n") {
		for _, u := range uuidRe.FindAllString(raw, -1) {
			if !strings.HasPrefix(u, "00000000-0000-4000-8000-") {
				out = append(out, Finding{Line: i + 1, What: "UUID not renumbered", Match: u})
			}
		}
	}
	return out
}
