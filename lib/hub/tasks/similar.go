package tasks

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/coder/agentapi/lib/hubdb"
)

const (
	// similarCards is how many of the latest cards are compared.
	similarCards = 1000
	// maxSimilarText is how much of a task's text is compared, in runes.
	maxSimilarText = 1000
	// minSimilar is the share of a text's weight a task must have to be
	// like it, and minShared how many of its words.
	minSimilar = 0.3
	minShared  = 2
	// accepted is how much more a task the user accepted counts.
	accepted = 1.25
)

// common are the words any task may have, which say nothing of what it is
// about.
var common = func() map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.Fields("the and for with from that this when then there are was not but its into has have can could should would will please make some all any one our you your also what which how why") {
		out[word] = true
	}
	return out
}()

// SimilarTask is a task like the text asked about.
type SimilarTask struct {
	ID       string `json:"id"`
	Instance string `json:"instance" doc:"The instance that worked on it."`
	Prompt   string `json:"prompt" doc:"The start of what was asked."`
	// Score is the share of the text's words the task has, the rare ones
	// counting more, and more for a task the user accepted.
	Score float64 `json:"score" doc:"How much of the text it has, from 0 to 1; a quarter more for a task the user accepted."`
}

// SimilarBody is GET /api/tasks/similar.
type SimilarBody struct {
	Tasks []SimilarTask `json:"tasks" nullable:"false" doc:"The task most like the text of each instance that had one, the most like it first."`
}

// Similar returns, for each instance that worked on something like text, the
// task most like it: one that has enough of the words, those few tasks have
// counting more. A task the user accepted goes before one as much like it,
// and one to redo or abandoned isn't among them.
func (t *Tasks) Similar(text string) ([]SimilarTask, error) {
	found := []SimilarTask{}
	wanted := terms(text)
	if t.db == nil || len(wanted) < minShared {
		return found, nil
	}
	type card struct {
		id, instance, prompt, review string
		terms                        map[string]bool
	}
	var cards []card
	if err := hubdb.Each(t.db.SQL(), "SELECT id, instance, prompt, review FROM task_cards WHERE scope = ? AND deleted_at = 0 AND review NOT IN ('redo', 'abandoned') AND instance != '' AND status != 'queued' ORDER BY started_at DESC, id LIMIT ?", func(scan func(...any) error) error {
		var c card
		if err := scan(&c.id, &c.instance, &c.prompt, &c.review); err != nil {
			return err
		}
		cards = append(cards, c)
		return nil
	}, scopePersonal, similarCards); err != nil {
		return nil, fmt.Errorf("read the tasks: %w", err)
	}
	// Not while the rows are read: that holds the database's connection.
	in := map[string]int{}
	for i := range cards {
		cards[i].terms = terms(cards[i].prompt)
		for term := range cards[i].terms {
			in[term]++
		}
	}
	weight := func(term string) float64 { return math.Log(1 + float64(len(cards)+1)/float64(in[term]+1)) }
	var whole float64
	for term := range wanted {
		whole += weight(term)
	}
	best := map[string]int{}
	for _, c := range cards {
		var share float64
		shared := 0
		for term := range wanted {
			if c.terms[term] {
				shared++
				share += weight(term)
			}
		}
		share /= whole
		if shared < minShared || share < minSimilar {
			continue
		}
		if c.review == "accepted" {
			share *= accepted
		}
		// The latest first: an earlier one takes its place only when it is
		// more like it.
		if at, ok := best[c.instance]; !ok {
			best[c.instance] = len(found)
			found = append(found, SimilarTask{ID: c.id, Instance: c.instance, Prompt: c.prompt, Score: share})
		} else if share > found[at].Score {
			found[at] = SimilarTask{ID: c.id, Instance: c.instance, Prompt: c.prompt, Score: share}
		}
	}
	for i := range found {
		found[i].Prompt = excerpt(found[i].Prompt, nil)
	}
	slices.SortStableFunc(found, func(a, b SimilarTask) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	return found, nil
}

// terms are the words of a text to compare it by: those of three letters or
// more but the common ones, and of Chinese, Japanese and Korean, which has no spaces, each two
// characters next to each other.
func terms(text string) map[string]bool {
	runes := []rune(strings.ToLower(text))
	runes = runes[:min(len(runes), maxSimilarText)]
	out := map[string]bool{}
	cjk := func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
	}
	for i := 0; i < len(runes); {
		switch r := runes[i]; {
		case cjk(r):
			if i+1 < len(runes) && cjk(runes[i+1]) {
				out[string(runes[i:i+2])] = true
			}
			i++
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			start := i
			for i < len(runes) && !cjk(runes[i]) && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i])) {
				i++
			}
			if word := string(runes[start:i]); i-start >= 3 && !common[word] {
				out[word] = true
			}
		default:
			i++
		}
	}
	return out
}
