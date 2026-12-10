package agentview

import (
	"os"
	"slices"
	"strings"
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func hookQuestions() []*pb.AgentQuestion {
	q := func(header, question string, multi bool, labels ...string) *pb.AgentQuestion {
		aq := &pb.AgentQuestion{Header: header, Question: question, MultiSelect: multi}
		for _, l := range labels {
			aq.Options = append(aq.Options, &pb.AgentOption{Label: l})
		}
		return aq
	}
	return []*pb.AgentQuestion{
		q("Seasons", "Which seasons do you like?", true, "Spring", "Summer", "Autumn"),
		q("Layout", "Which layout?", false, "Sidebar", "Stacked"),
		q("Colour", "Pick a colour", false, "Red", "Green"),
	}
}

// restyled is a real screen as a future Claude Code might draw it, which
// ReadScreen can't read: no numbers, no footer it knows.
func restyled(t *testing.T, f string) string {
	b, err := os.ReadFile("testdata/" + f)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, r := range []string{"1. ", "2. ", "3. ", "4. ", "↑/↓ to navigate · ←/→ to switch · enter to select · esc to cancel", "space to toggle · esc to cancel"} {
		s = strings.ReplaceAll(s, r, "")
	}
	if sc := ReadScreen(s); len(sc.Options) != 0 {
		t.Fatalf("%s still reads: %q", f, sc.Options)
	}
	return s
}

// When the screen's menu can't be read, the question it shows is found by
// its text and offered from its hook, and answered with the keys Claude
// Code takes.
func TestHookPrompt(t *testing.T) {
	qs := hookQuestions()
	s := restyled(t, "cc-colour.txt")
	p := HookPrompt(qs, s)
	if p == nil || p.Title != "Pick a colour" || !slices.Equal(p.Options, []string{"Red", "Green"}) || p.MultiSelect ||
		p.Tabs != "←  ☒ Seasons  ☒ Layout  ☐ Colour  ✔ Submit  →" {
		t.Fatalf("colour: %+v", p)
	}
	steps, err := HookAnswerSteps(qs, s, &pb.AgentAnswer{OptionsSeen: p.Options, PromptId: p.PromptId, Option: 2})
	if err != nil || len(steps) != 1 || string(steps[0].Keys) != "2" || !steps[0].Ready(ReadScreen(s)) {
		t.Fatalf("colour steps %v, %v", steps, err)
	}
	// Not typed once the screen has moved on to another question.
	if steps[0].Ready(ReadScreen(restyled(t, "cc-multi.txt"))) {
		t.Error("ready on another question")
	}
	if _, err := HookAnswerSteps(qs, s, &pb.AgentAnswer{OptionsSeen: p.Options, Option: 1, Text: "Blue"}); err == nil {
		t.Error("typed text taken")
	}

	// Multi-select: the toggles' numbers, then on.
	s = restyled(t, "cc-multi.txt")
	p = HookPrompt(qs, s)
	if p == nil || p.Title != "Which seasons do you like?" || !p.MultiSelect || p.Checkboxes != 3 {
		t.Fatalf("multi: %+v", p)
	}
	steps, err = HookAnswerSteps(qs, s, &pb.AgentAnswer{OptionsSeen: p.Options, PromptId: p.PromptId, Toggles: []int32{1, 3}})
	var keys []string
	for _, st := range steps {
		keys = append(keys, string(st.Keys))
	}
	if err != nil || !slices.Equal(keys, []string{"1", "3", "\x1b[C"}) {
		t.Fatalf("multi steps %q, %v", keys, err)
	}

	// The Submit step: every question named above "Submit answers".
	s = restyled(t, "cc-submit-unanswered.txt")
	p = HookPrompt(qs, s)
	if p == nil || !slices.Equal(p.Options, []string{"Submit answers", "Cancel"}) {
		t.Fatalf("submit: %+v", p)
	}
	steps, err = HookAnswerSteps(qs, s, &pb.AgentAnswer{OptionsSeen: p.Options, PromptId: p.PromptId, Option: 1})
	if err != nil || len(steps) != 1 || string(steps[0].Keys) != "1" {
		t.Fatalf("submit steps %v, %v", steps, err)
	}
	// The old Submit step (each question, its answer under it) is the
	// Submit step too, not the question it repeats.
	old := "Review your answers\n\n ● Which seasons do you like?\n   → Spring\n ● Which layout?\n   → Sidebar\n ● Pick a colour\n   → Red\n\nReady?\n\n Submit answers\n Cancel\n"
	if p := HookPrompt(qs, old); p == nil || p.Options[0] != "Submit answers" {
		t.Errorf("old submit: %+v", p)
	}

	// Nothing when the screen shows none of them: the conversation quoting
	// a question, with no options under it, or the question answered.
	if p := HookPrompt(qs, "⏺ I'll ask: Pick a colour\n\n❯ \n"); p != nil {
		t.Errorf("quoted: %+v", p)
	}
	// Nor a question with previews: a number only moves its selection.
	qs[2].Options[0].Preview = "▇▇"
	if p := HookPrompt(qs, restyled(t, "cc-colour.txt")); p != nil {
		t.Errorf("previews: %+v", p)
	}
}
