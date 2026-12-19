package protorecord

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// The CLIs' handshakes describe the machine and account they run on: the
// plugins, skills, commands, subagents and MCP servers the user installed,
// the account's plan, and the like. None of it is needed to test an
// adapter, and in a public repository it tells which plugins and
// connectors the account has. normalizeEnvironment replaces it with a
// fixed, neutral form. The adapters read none of these lists; where a CLI
// sends one, a short generic list keeps its shape.

// Generic values the environment is normalized to.
var (
	// GenericAgents are the subagents a Claude Code init may list.
	GenericAgents = []string{"general-purpose"}
	// GenericCommands are the commands an agy session may list.
	GenericCommands = []string{"compact"}
	// GenericTools are the tools a Claude Code init may list: its own,
	// without those only some accounts get.
	GenericTools = []string{
		"Task", "AskUserQuestion", "Bash", "Edit", "EnterPlanMode", "ExitPlanMode", "Glob", "Grep",
		"NotebookEdit", "Read", "TodoWrite", "WebFetch", "WebSearch", "Write",
	}
)

// accountKinds are the fields of an account object that say what kind of
// account it is, not whose: Claude Code's apiProvider (firstParty,
// bedrock, ...), Codex's type (chatgpt, apiKey).
var accountKinds = []string{"apiProvider", "type"}

// planKeys are the fields that hold the account's plan or tier.
var planKeys = []string{"planType", "plan_type", "subscription_type", "subscriptionType", "planTier"}

// emptyLists are the fields that list what the user installed; they are
// emptied wherever they hold a list.
var emptyLists = []string{"plugins", "skills", "slash_commands", "mcp_servers", "commands"}

// normalizeEnvironment returns line, a line a CLI wrote, with its
// environment normalized, or line itself if it has none.
func normalizeEnvironment(line string) string {
	if !strings.Contains(line, `"`) {
		return line
	}
	v, err := parseOrdered(line)
	if err != nil {
		return line
	}
	if !normalizeValue(v) {
		return line
	}
	return v.encode()
}

// normalizeValue normalizes the objects in v, and reports whether it
// changed any.
func normalizeValue(v *ovalue) bool {
	changed := false
	switch {
	case v.obj != nil:
		changed = normalizeObject(v.obj)
		for _, m := range v.obj.members {
			changed = normalizeValue(m.value) || changed
		}
	case v.arr != nil:
		for _, e := range v.arr {
			changed = normalizeValue(e) || changed
		}
	}
	return changed
}

func normalizeObject(o *oobject) bool {
	changed := false
	set := func(key string, to *ovalue) {
		if m := o.get(key); m != nil && m.encode() != to.encode() {
			*m = *to
			changed = true
		}
	}
	for _, key := range emptyLists {
		if m := o.get(key); m != nil && m.arr != nil {
			set(key, &ovalue{arr: []*ovalue{}})
		}
	}
	// Claude Code's init and initialize answer.
	isInit := o.str("type") == "system" && o.str("subtype") == "init"
	isInitialize := o.get("claude_code_version") != nil && o.get("current_permission_mode") != nil
	if isInit || isInitialize {
		if m := o.get("agents"); m != nil && m.arr != nil {
			var agents []*ovalue
			for _, name := range GenericAgents {
				if isInit {
					agents = append(agents, ostring(name))
				} else {
					agents = append(agents, oobj("name", ostring(name), "description", ostring("General-purpose agent.")))
				}
			}
			set("agents", &ovalue{arr: agents})
		}
		if m := o.get("tools"); m != nil && m.arr != nil {
			var tools []*ovalue
			for _, t := range m.arr {
				if t.isStr && slices.Contains(GenericTools, t.s) {
					tools = append(tools, t)
				}
			}
			set("tools", &ovalue{arr: append([]*ovalue{}, tools...)})
		}
		if m := o.get("available_output_styles"); m != nil && m.arr != nil {
			set("available_output_styles", &ovalue{arr: []*ovalue{ostring("default")}})
		}
		if o.get("output_style") != nil {
			set("output_style", ostring("default"))
		}
		if o.get("apiKeySource") != nil {
			set("apiKeySource", ostring("none"))
		}
		if o.get("messaging_socket_path") != nil {
			set("messaging_socket_path", ostring("/tmp/cc-socks/0.sock"))
		}
		if o.get("pid") != nil {
			set("pid", &ovalue{num: "1"})
		}
	}
	// Claude Code's get_settings answer: the user's and the policy's
	// settings; the adapter reads only what is applied.
	if o.get("effective") != nil && o.get("applied") != nil {
		set("effective", oobj())
		if m := o.get("sources"); m != nil {
			set("sources", &ovalue{arr: []*ovalue{}})
		}
	}
	// Claude Code's get_usage answer: besides the limits, a report of
	// how the account was used (sessions, subagents, skills, plugins,
	// MCP servers) and its extra usage. The adapter reads the limits.
	if o.get("rate_limits_available") != nil {
		if o.remove("behaviors") {
			changed = true
		}
		if m := o.get("rate_limits"); m != nil && m.obj != nil {
			if m.obj.keep("limits", "five_hour", "seven_day", "seven_day_opus", "seven_day_sonnet") {
				changed = true
			}
		}
	}
	// agy's commands, among them the user's skills and workflows.
	if m := o.get("availableCommands"); m != nil && m.arr != nil {
		var cmds []*ovalue
		for _, name := range GenericCommands {
			cmds = append(cmds, oobj("name", ostring(name), "description", ostring("Compact the conversation.")))
		}
		set("availableCommands", &ovalue{arr: cmds})
	}
	// Who the CLI is signed in as: Claude Code's initialize account,
	// Codex's account/read account. Every value but the kind of account
	// is the user's, whatever new fields a CLI adds.
	if m := o.get("account"); m != nil && m.obj != nil {
		for _, am := range m.obj.members {
			if !slices.Contains(accountKinds, am.key) && am.value.isStr && am.value.s != "" && am.value.s != Redacted {
				*am.value = *ostring(Redacted)
				changed = true
			}
		}
	}
	// The account's plan or tier: Codex's planType, agy's tier.
	for _, key := range planKeys {
		if m := o.get(key); m != nil && m.isStr && m.s != "" && m.s != Redacted {
			set(key, ostring(Redacted))
		}
	}
	if m := o.get("tier"); m != nil && m.obj != nil {
		set("tier", oobj("name", ostring(Redacted), "id", ostring(Redacted)))
	}
	return changed
}

// ovalue is a JSON value that keeps the order of its objects' members.
type ovalue struct {
	obj   *oobject
	arr   []*ovalue
	s     string
	isStr bool
	// num is a number, true, false or null as written.
	num string
}

type oobject struct{ members []*omember }

type omember struct {
	key   string
	value *ovalue
}

func ostring(s string) *ovalue { return &ovalue{s: s, isStr: true} }

// oobj makes an object of key, value pairs.
func oobj(kv ...any) *ovalue {
	o := &oobject{members: []*omember{}}
	for i := 0; i+1 < len(kv); i += 2 {
		o.members = append(o.members, &omember{key: kv[i].(string), value: kv[i+1].(*ovalue)})
	}
	return &ovalue{obj: o}
}

func (o *oobject) get(key string) *ovalue {
	for _, m := range o.members {
		if m.key == key {
			return m.value
		}
	}
	return nil
}

// remove drops the member key, and reports whether there was one.
func (o *oobject) remove(key string) bool {
	for i, m := range o.members {
		if m.key == key {
			o.members = append(o.members[:i], o.members[i+1:]...)
			return true
		}
	}
	return false
}

// keep drops the members other than keys, and reports whether it dropped
// any.
func (o *oobject) keep(keys ...string) bool {
	n := len(o.members)
	o.members = slices.DeleteFunc(o.members, func(m *omember) bool { return !slices.Contains(keys, m.key) })
	return len(o.members) != n
}

func (o *oobject) str(key string) string {
	if v := o.get(key); v != nil && v.isStr {
		return v.s
	}
	return ""
}

func parseOrdered(line string) (*ovalue, error) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	v, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("more than one value")
	}
	return v, nil
}

func parseValue(dec *json.Decoder) (*ovalue, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			o := &oobject{members: []*omember{}}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				o.members = append(o.members, &omember{key: key, value: v})
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return &ovalue{obj: o}, nil
		case '[':
			arr := []*ovalue{}
			for dec.More() {
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return &ovalue{arr: arr}, nil
		}
	case string:
		return ostring(t), nil
	case json.Number:
		return &ovalue{num: t.String()}, nil
	case bool:
		return &ovalue{num: fmt.Sprint(t)}, nil
	case nil:
		return &ovalue{num: "null"}, nil
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

// encode writes v as compact JSON, members in their order.
func (v *ovalue) encode() string {
	var b bytes.Buffer
	v.write(&b)
	return b.String()
}

func (v *ovalue) write(b *bytes.Buffer) {
	switch {
	case v.obj != nil:
		b.WriteByte('{')
		for i, m := range v.obj.members {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, m.key)
			b.WriteByte(':')
			m.value.write(b)
		}
		b.WriteByte('}')
	case v.arr != nil:
		b.WriteByte('[')
		for i, e := range v.arr {
			if i > 0 {
				b.WriteByte(',')
			}
			e.write(b)
		}
		b.WriteByte(']')
	case v.isStr:
		writeString(b, v.s)
	default:
		b.WriteString(v.num)
	}
}

func writeString(b *bytes.Buffer, s string) {
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b.Truncate(b.Len() - 1)
}

// envFindings reports the parts of a line that aren't normalized: a list
// of installed things that isn't empty or generic, a synced plugin path, a
// plugin or connector known not to be generic, or an account's value, plan
// or tier that isn't REDACTED.
func envFindings(line string) []string {
	var out []string
	for _, bad := range []string{"plugins/synced/", "cowork", "statusline", "behaviors"} {
		if strings.Contains(strings.ToLower(line), bad) {
			out = append(out, "non-generic environment: "+bad)
		}
	}
	v, err := parseOrdered(line)
	if err != nil {
		return out
	}
	var walk func(v *ovalue)
	walk = func(v *ovalue) {
		switch {
		case v.obj != nil:
			for _, m := range v.obj.members {
				if slices.Contains(emptyLists, m.key) && m.value.arr != nil && len(m.value.arr) > 0 {
					out = append(out, fmt.Sprintf("non-empty %s: %s", m.key, clipString(m.value.encode())))
				}
				if slices.Contains(planKeys, m.key) && m.value.isStr && m.value.s != "" && m.value.s != Redacted {
					out = append(out, "account plan not redacted: "+m.key)
				}
				switch m.key {
				case "account":
					if m.value.obj != nil {
						for _, am := range m.value.obj.members {
							if !slices.Contains(accountKinds, am.key) && am.value.isStr && am.value.s != "" && am.value.s != Redacted {
								out = append(out, "account field not redacted: "+am.key)
							}
						}
					}
				case "tier":
					if m.value.obj != nil {
						for _, tm := range m.value.obj.members {
							if tm.value.isStr && tm.value.s != Redacted {
								out = append(out, "account tier not redacted: "+tm.key)
							}
						}
					}
				case "agents":
					for _, a := range m.value.arr {
						name := a.s
						if a.obj != nil {
							name = a.obj.str("name")
						}
						if !slices.Contains(GenericAgents, name) {
							out = append(out, "non-generic agent: "+name)
						}
					}
				case "availableCommands":
					for _, c := range m.value.arr {
						if c.obj == nil || !slices.Contains(GenericCommands, c.obj.str("name")) {
							out = append(out, "non-generic command: "+clipString(c.encode()))
						}
					}
				}
				walk(m.value)
			}
		case v.arr != nil:
			for _, e := range v.arr {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

func clipString(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}
