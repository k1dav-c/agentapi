package gitdraft

import (
	"fmt"
	"strings"
)

// DiffBudget is how much of a patch a prompt carries, in bytes.
const DiffBudget = 200_000

// TruncateDiff returns diff cut to budget bytes. The budget is shared
// fairly across the files (a share one file doesn't use goes to the
// others, so one large generated file can't crowd out the rest), and each
// file is cut on a line boundary with a marker that says how much of it
// was left out.
func TruncateDiff(diff string, budget int) string {
	if len(diff) <= budget {
		return diff
	}
	sections := splitDiff(diff)
	if len(sections) == 1 {
		return clipSection(diff, budget)
	}
	sizes := make([]int, len(sections))
	for i, s := range sections {
		sizes[i] = len(s)
	}
	shares := shareFairly(sizes, budget)
	var b strings.Builder
	for i, s := range sections {
		b.WriteString(clipSection(s, shares[i]))
	}
	return b.String()
}

// splitDiff splits a patch before each "diff --git " line.
func splitDiff(diff string) []string {
	var sections []string
	for {
		i := strings.Index(diff, "\ndiff --git ")
		if i < 0 {
			return append(sections, diff)
		}
		sections = append(sections, diff[:i+1])
		diff = diff[i+1:]
	}
}

// shareFairly divides budget among sizes: each gets an equal share, and
// what a smaller one doesn't need is divided again among the others.
func shareFairly(sizes []int, budget int) []int {
	shares := make([]int, len(sizes))
	active := make([]int, len(sizes))
	for i := range sizes {
		active[i] = i
	}
	for len(active) > 0 && budget > 0 {
		share := budget / len(active)
		if share == 0 {
			break
		}
		var still []int
		for _, i := range active {
			grant := min(sizes[i]-shares[i], share)
			shares[i] += grant
			budget -= grant
			if shares[i] < sizes[i] {
				still = append(still, i)
			}
		}
		active = still
	}
	return shares
}

// clipSection cuts section to limit bytes with an omission marker, at the
// last line break unless that would drop most of what fits (one very long
// line).
func clipSection(section string, limit int) string {
	if len(section) <= limit {
		return section
	}
	if limit <= 0 {
		return ""
	}
	marker := func(omitted int) string { return fmt.Sprintf("\n...(diff truncated, %d bytes omitted)\n", omitted) }
	if m := marker(len(section)); len(m) >= limit {
		return cutRunes(m, limit)
	}
	target := limit - len(marker(len(section)))
	cut := target
	if i := strings.LastIndexByte(section[:target], '\n'); i > target/2 {
		cut = i
	}
	kept := cutRunes(section, cut)
	return kept + marker(len(section)-len(kept))
}
