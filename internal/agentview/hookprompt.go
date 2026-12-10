package agentview

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"unicode"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Claude Code's question tool, when ReadScreen can't read its menu (Claude
// Code redrew it, as it did once, lower-casing its footer and replacing its
// tab bar): the question is known in full from its PreToolUse hook, so the
// card is built from that. The screen then only has to say which question is
// showing, found by its text, which no restyling moves, with an option's
// label under it so it isn't the conversation quoting it. Answers are the
// keys Claude Code has always taken: a number picks an option (or ticks it,
// in a multi-select, and → goes on), and the Submit step's 1 submits.
//
// Questions with previews aren't offered: a number only moves their
// selection, and Enter would go on past the question if it didn't.

// hookTail is how far up the screen a question showing is looked for.
const hookTail = 40

// squash is s without spaces or box sides, for finding text the screen
// wraps, indents or draws a gutter beside.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '│' || r == '┃' || r == '|' {
			return -1
		}
		return r
	}, s)
}

// head is the first n runes of s.
func head(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

func tail(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n "), "\n")
	return strings.Join(lines[max(0, len(lines)-hookTail):], "\n")
}

// showingQuestion is the index of the question qs shows on screen, or -1:
// its text near the bottom, with its first option's label after it. The
// lowest on screen when several are (the conversation above can quote one).
func showingQuestion(qs []*pb.AgentQuestion, text string) int {
	s := squash(tail(text))
	best, at := -1, -1
	for i, q := range qs {
		key := head(squash(q.Question), 48)
		if key == "" || len(q.Options) == 0 {
			continue
		}
		j := strings.LastIndex(s, key)
		if j < 0 || j <= at {
			continue
		}
		// (The Submit step lists questions with their answers, then its own.)
		if after := s[j+len(key):]; !strings.Contains(after, head(squash(q.Options[0].Label), 24)) || strings.Contains(after, "Submitanswers") {
			continue
		}
		best, at = i, j
	}
	return best
}

// showingSubmit says whether the screen shows the Submit step of several
// questions: none of them showing, but each named (its header, or its
// question) above "Submit answers".
func showingSubmit(qs []*pb.AgentQuestion, text string) bool {
	if len(qs) < 2 || showingQuestion(qs, text) >= 0 {
		return false
	}
	s := squash(tail(text))
	end := strings.LastIndex(s, "Submitanswers")
	if end < 0 {
		return false
	}
	for _, q := range qs {
		h, k := squash(q.Header), head(squash(q.Question), 48)
		if (h == "" || !strings.Contains(s[:end], h)) && (k == "" || !strings.Contains(s[:end], k)) {
			return false
		}
	}
	return true
}

func hookable(qs []*pb.AgentQuestion) bool {
	for _, q := range qs {
		for _, o := range q.Options {
			if o.Preview != "" {
				return false
			}
		}
	}
	return len(qs) > 0
}

var submitOptions = []string{"Submit answers", "Cancel"}

// HookPrompt is the card for Claude's question tool when the screen's menu
// can't be read: qs is the call's questions (from its hook) and text the
// screen. Nil when the screen shows none of them.
func HookPrompt(qs []*pb.AgentQuestion, text string) *pb.AgentPrompt {
	if !hookable(qs) {
		return nil
	}
	k := showingQuestion(qs, text)
	if k < 0 {
		if !showingSubmit(qs, text) {
			return nil
		}
		var asked []string
		for _, q := range qs {
			asked = append(asked, q.Question)
		}
		return &pb.AgentPrompt{Kind: pb.AgentPrompt_KIND_QUESTION, BlockId: "asking", Title: "Submit your answers?",
			Options: submitOptions, Descriptions: make([]string, 2), Tabs: hookTabs(qs, len(qs)),
			PromptId: promptKey("hook submit\x00"+strings.Join(asked, "\x00"), submitOptions)}
	}
	q := qs[k]
	p := &pb.AgentPrompt{Kind: pb.AgentPrompt_KIND_QUESTION, BlockId: "asking", Title: q.Question, MultiSelect: q.MultiSelect}
	for _, o := range q.Options {
		p.Options = append(p.Options, o.Label)
		p.Descriptions = append(p.Descriptions, o.Description)
	}
	if q.MultiSelect {
		p.Checked, p.Checkboxes = make([]bool, len(p.Options)), int32(len(p.Options))
	}
	if len(qs) > 1 {
		p.Tabs = hookTabs(qs, k)
	}
	p.PromptId = promptKey("hook\x00"+q.Question, p.Options)
	return p
}

// hookTabs is a tab bar in the words the apps read ("←  ☒ Colour  ☐ Fruits
// ✔ Submit  →"), the questions before the one showing (k) taken as answered.
func hookTabs(qs []*pb.AgentQuestion, k int) string {
	out := []string{"←"}
	for i, q := range qs {
		name := cmp.Or(q.Header, fmt.Sprintf("Question %d", i+1))
		if i < k {
			out = append(out, "☒ "+name)
		} else {
			out = append(out, "☐ "+name)
		}
	}
	return strings.Join(append(out, "✔ Submit", "→"), "  ")
}

// HookAnswerSteps scripts an answer to the card HookPrompt made, each key
// typed only while the screen still shows the question it's for.
func HookAnswerSteps(qs []*pb.AgentQuestion, text string, a *pb.AgentAnswer) ([]Step, error) {
	cur := HookPrompt(qs, text)
	if cur == nil {
		return nil, ErrMismatch
	}
	if a.PromptId != "" && a.PromptId != cur.PromptId {
		return nil, ErrChanged
	}
	if !sameOptions(cur.Options, a.OptionsSeen) {
		return nil, ErrMismatch
	}
	if a.Text != "" || a.Notes != "" {
		return nil, errors.New("answer this one in the terminal: it can't take typed text from here")
	}
	k := showingQuestion(qs, text)
	showing := func(sc Screen) bool { return showingQuestion(qs, sc.Text) == k }
	if k < 0 {
		showing = func(sc Screen) bool { return showingSubmit(qs, sc.Text) }
	}
	n := len(cur.Options)
	// What's ticked isn't known: taken as nothing, as it starts.
	if cur.MultiSelect && a.Option == 0 {
		var steps []Step
		for _, o := range a.Toggles {
			if o < 1 || int(o) > n {
				return nil, fmt.Errorf("no option %d", o)
			}
			steps = append(steps, Step{Ready: showing, Keys: digit(int(o)), What: cur.Options[o-1]})
		}
		return append(steps, Step{Ready: showing, Keys: keyRight, What: "next"}), nil
	}
	if a.Option < 1 || int(a.Option) > n {
		return nil, fmt.Errorf("no option %d", a.Option)
	}
	return []Step{{Ready: showing, Keys: digit(int(a.Option)), What: cur.Options[a.Option-1]}}, nil
}
