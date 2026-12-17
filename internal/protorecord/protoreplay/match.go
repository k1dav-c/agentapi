package protoreplay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// uuidRe matches the random IDs found anywhere: UUIDs, and hex strings of
// 16 digits or more (Pi's session IDs, agentapi-<16 hex>).
var uuidRe = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|\b[0-9a-f]{16,}\b`)

// bindings map the IDs of a recording to the ones of the replay: the
// adapter makes up request IDs, session IDs and message UUIDs afresh each
// time. A value is bound the first time it is compared and must map the
// same way after, both ways. Random IDs (uuidRe) are bound for the whole recording;
// other IDs (request counters) for one process, as each starts over.
type bindings struct {
	uuids *biMap
	ids   *biMap
}

func newBindings() *bindings {
	return &bindings{uuids: newBiMap(), ids: newBiMap()}
}

// forProcess returns bindings that share the UUIDs with b and have the
// process's own IDs.
func (b *bindings) forProcess() *bindings {
	return &bindings{uuids: b.uuids, ids: newBiMap()}
}

func (b *bindings) clone() *bindings {
	return &bindings{uuids: b.uuids.clone(), ids: b.ids.clone()}
}

// set replaces b's maps with c's, a clone of b that matched.
func (b *bindings) set(c *bindings) {
	*b.uuids = *c.uuids
	*b.ids = *c.ids
}

// bind maps recorded to actual, or reports that one of them maps
// elsewhere already.
func (b *bindings) bind(recorded, actual string) bool {
	if uuidRe.MatchString(recorded) && uuidRe.FindString(recorded) == recorded {
		return b.uuids.bind(recorded, actual)
	}
	return b.ids.bind(recorded, actual)
}

// lookup returns what recorded is bound to.
func (b *bindings) lookup(recorded string) (string, bool) {
	if a, ok := b.ids.fwd[recorded]; ok {
		return a, true
	}
	a, ok := b.uuids.fwd[recorded]
	return a, ok
}

// biMap is a one-to-one map.
type biMap struct {
	fwd map[string]string
	rev map[string]string
}

func newBiMap() *biMap {
	return &biMap{fwd: map[string]string{}, rev: map[string]string{}}
}

func (m *biMap) clone() *biMap {
	c := newBiMap()
	for k, v := range m.fwd {
		c.fwd[k] = v
	}
	for k, v := range m.rev {
		c.rev[k] = v
	}
	return c
}

func (m *biMap) bind(recorded, actual string) bool {
	if a, ok := m.fwd[recorded]; ok {
		return a == actual
	}
	if r, ok := m.rev[actual]; ok {
		return r == recorded
	}
	m.fwd[recorded] = actual
	m.rev[actual] = recorded
	return true
}

// isIDKey reports whether a field holds an ID: id, request_id, requestId,
// uuid, sessionId and the like.
func isIDKey(key string) bool {
	k := strings.ToLower(key)
	return k == "id" || k == "uuid" || strings.HasSuffix(k, "_id") || strings.HasSuffix(k, "_uuid") ||
		(strings.HasSuffix(key, "Id") && len(key) > 2) || strings.HasSuffix(key, "Uuid")
}

// isTimeKey reports whether a field holds a time, which isn't compared.
func isTimeKey(key string) bool {
	k := strings.ToLower(key)
	return k == "timestamp" || k == "time" || strings.HasSuffix(k, "_at") || strings.HasSuffix(key, "At") ||
		strings.HasSuffix(k, "timestamp")
}

// decode parses a JSON line, keeping numbers as written.
func decode(line string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// scalar is a JSON scalar as a string, for binding.
func scalar(v any) (string, bool) {
	switch v := v.(type) {
	case string:
		return v, true
	case json.Number:
		return "#" + v.String(), true
	}
	return "", false
}

// match compares a recorded value with the adapter's, binding IDs in b.
// It returns where they differ, or "" if they match.
func match(rec, got any, key, path string, b *bindings) string {
	if isTimeKey(key) {
		return ""
	}
	if isIDKey(key) {
		rs, rok := scalar(rec)
		gs, gok := scalar(got)
		if rok && gok {
			if !b.bind(rs, gs) {
				return fmt.Sprintf("%s: id %q is %q here, but bound to another", path, rs, gs)
			}
			return ""
		}
	}
	switch r := rec.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: recorded an object, got %s", path, short(got))
		}
		for k := range r {
			if _, ok := g[k]; !ok {
				return fmt.Sprintf("%s.%s: missing (recorded %s)", path, k, short(r[k]))
			}
		}
		for k := range g {
			if _, ok := r[k]; !ok {
				return fmt.Sprintf("%s.%s: not recorded (got %s)", path, k, short(g[k]))
			}
		}
		for k := range r {
			if d := match(r[k], g[k], k, path+"."+k, b); d != "" {
				return d
			}
		}
		return ""
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(r) {
			return fmt.Sprintf("%s: recorded %s, got %s", path, short(rec), short(got))
		}
		for i := range r {
			if d := match(r[i], g[i], key, fmt.Sprintf("%s[%d]", path, i), b); d != "" {
				return d
			}
		}
		return ""
	case string:
		g, ok := got.(string)
		if !ok {
			return fmt.Sprintf("%s: recorded %q, got %s", path, r, short(got))
		}
		return matchString(r, g, path, b)
	}
	rj, _ := json.Marshal(rec)
	gj, _ := json.Marshal(got)
	if !bytes.Equal(rj, gj) {
		return fmt.Sprintf("%s: recorded %s, got %s", path, rj, gj)
	}
	return ""
}

// matchString compares two strings, the UUIDs in them bound.
func matchString(rec, got, path string, b *bindings) string {
	if rec == got && !uuidRe.MatchString(rec) {
		return ""
	}
	ru, gu := uuidRe.FindAllString(rec, -1), uuidRe.FindAllString(got, -1)
	if len(ru) != len(gu) || uuidRe.ReplaceAllString(rec, "<uuid>") != uuidRe.ReplaceAllString(got, "<uuid>") {
		return fmt.Sprintf("%s: recorded %q, got %q", path, clip(rec), clip(got))
	}
	for i := range ru {
		if !b.uuids.bind(ru[i], gu[i]) {
			return fmt.Sprintf("%s: uuid %s is %s here, but bound to another", path, ru[i], gu[i])
		}
	}
	return ""
}

// rewrite replaces the recorded IDs in a line the CLI wrote with the ones
// they are bound to, so that the adapter gets back its own. A line
// without any is returned as it is.
func rewrite(line string, b *bindings) string {
	if len(b.ids.fwd) == 0 && len(b.uuids.fwd) == 0 {
		return line
	}
	v, err := decode(line)
	if err != nil {
		return line
	}
	changed := false
	var walk func(v any, key string) any
	walk = func(v any, key string) any {
		switch t := v.(type) {
		case map[string]any:
			for k, x := range t {
				t[k] = walk(x, k)
			}
		case []any:
			for i, x := range t {
				t[i] = walk(x, key)
			}
		case string:
			if a, ok := b.lookup(t); ok && a != t && isIDKey(key) {
				changed = true
				return a
			}
			out := uuidRe.ReplaceAllStringFunc(t, func(u string) string {
				if a, ok := b.uuids.fwd[u]; ok && a != u {
					changed = true
					return a
				}
				return u
			})
			return out
		case json.Number:
			if a, ok := b.ids.fwd["#"+t.String()]; ok && isIDKey(key) && strings.HasPrefix(a, "#") && a != "#"+t.String() {
				changed = true
				return json.Number(strings.TrimPrefix(a, "#"))
			}
		}
		return v
	}
	v = walk(v, "")
	if !changed {
		return line
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return line
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

// responseID is the ID a line answers or asks with: JSON-RPC's and Pi's
// "id", Claude Code's "request_id" or "response.request_id".
func responseID(v any) (string, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	for _, k := range []string{"id", "request_id"} {
		if s, ok := scalar(m[k]); ok {
			return s, true
		}
	}
	if r, ok := m["response"].(map[string]any); ok {
		if s, ok := scalar(r["request_id"]); ok {
			return s, true
		}
	}
	return "", false
}

func short(v any) string {
	data, _ := json.Marshal(v)
	return clip(string(data))
}

func clip(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
