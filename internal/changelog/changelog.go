// Package changelog reads and rewrites CHANGELOG.md for the Release
// workflow: the notes of a release are the entries under "## Unreleased" at
// the released commit, and once it is out those entries move under
// "## vX.Y.Z" on main as it is then.
//
// The file is a "# Changelog" title, then "## " sections, newest first. A
// section has "### " groups (Features, Bug fixes, ...) of entries; an entry
// is a "- " line with the indented lines that continue it.
package changelog

import (
	"fmt"
	"strings"
)

const unreleased = "## Unreleased"

// Notes returns the body of the "## Unreleased" section, trimmed, or "" when
// there is none or it is empty.
func Notes(text string) string {
	_, body, _, ok := split(text)
	if !ok {
		return ""
	}
	return strings.TrimSpace(body)
}

// Release moves the entries released at a commit under "## v<version>". at
// is CHANGELOG.md at the released commit, latest the file on main now, which
// may have entries of later commits under "## Unreleased" too: those stay
// there, and only the entries at also has move. An entry is matched by its
// text and group. It returns latest unchanged when it already has the
// version's section or nothing of at's is left to move.
func Release(at, latest, version string) (string, error) {
	heading := "## v" + strings.TrimPrefix(version, "v")
	if hasLine(latest, heading) {
		return latest, nil
	}
	_, atBody, _, ok := split(at)
	if !ok {
		return latest, nil
	}
	released := map[string]bool{}
	for _, e := range entries(atBody) {
		released[e.key()] = true
	}
	head, body, tail, ok := split(latest)
	if !ok {
		return latest, nil
	}
	var moved, kept []entry
	for _, e := range entries(body) {
		if released[e.key()] {
			moved = append(moved, e)
		} else {
			kept = append(kept, e)
		}
	}
	if len(moved) == 0 {
		return latest, nil
	}
	if strings.TrimSpace(head) == "" {
		return "", fmt.Errorf("CHANGELOG.md has no title before %q", unreleased)
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(head, "\n"))
	b.WriteString("\n\n")
	if len(kept) > 0 {
		b.WriteString(unreleased + "\n\n" + render(kept) + "\n")
	}
	b.WriteString(heading + "\n\n" + render(moved))
	if tail != "" {
		b.WriteString("\n" + tail)
	}
	return b.String(), nil
}

// split returns what comes before "## Unreleased", its body, and the rest
// from the next "## " heading on.
func split(text string) (head, body, tail string, ok bool) {
	lines := strings.SplitAfter(text, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimRight(line, "\r\n") == unreleased {
			start = i
			break
		}
	}
	if start < 0 {
		return text, "", "", false
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") {
			end = i
			break
		}
	}
	return strings.Join(lines[:start], ""), strings.Join(lines[start+1:end], ""), strings.Join(lines[end:], ""), true
}

func hasLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimRight(l, "\r") == line {
			return true
		}
	}
	return false
}

// entry is one "- " item and the "### " group it is in ("" before any).
type entry struct {
	group string
	text  string
}

func (e entry) key() string { return e.group + "\x00" + e.text }

// entries reads a section's body: each "- " line starts an entry that runs
// to the next entry or group, so text between entries (a continuation line,
// a paragraph) stays with the entry before it.
func entries(body string) []entry {
	var out []entry
	group := ""
	var cur []string
	flush := func() {
		text := strings.TrimRight(strings.Join(cur, "\n"), "\n\t ")
		if strings.TrimSpace(text) != "" {
			out = append(out, entry{group: group, text: text})
		}
		cur = nil
	}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "### "):
			flush()
			group = line
		case strings.HasPrefix(line, "- "):
			flush()
			cur = append(cur, line)
		default:
			cur = append(cur, line)
		}
	}
	flush()
	return out
}

// render writes entries back, grouped under their "### " headings in the
// order the groups first appear.
func render(es []entry) string {
	var order []string
	byGroup := map[string][]string{}
	for _, e := range es {
		if _, seen := byGroup[e.group]; !seen {
			order = append(order, e.group)
		}
		byGroup[e.group] = append(byGroup[e.group], e.text)
	}
	var b strings.Builder
	for i, g := range order {
		if i > 0 {
			b.WriteString("\n")
		}
		if g != "" {
			b.WriteString(g + "\n\n")
		}
		for _, text := range byGroup[g] {
			b.WriteString(text + "\n")
		}
	}
	return b.String()
}
