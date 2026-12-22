package agentview

import (
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func TestWithSenders(t *testing.T) {
	for _, c := range []struct {
		name, in, text, from, pane string
	}{
		{"named", FromAgent("pn_a1", "Quordle Rescue", "The tests pass."), "The tests pass.", "Quordle Rescue", "pn_a1"},
		{"no name", FromAgent("pn_a1", "", "Done:\n\n- one"), "Done:\n\n- one", "", "pn_a1"},
		{"a name with quotes and lines", FromAgent("pn_a1", "Fix \"it\"\nnow", "Done"), "Done", "Fix 'it' now", "pn_a1"},
		{"named by its introduction", FromAgent("pn_a1", "", "From the Quordle Rescue agent: the list is ready"), "The list is ready", "Quordle Rescue", "pn_a1"},
		{"named, and introduced", FromAgent("pn_a1", "Rescue", "From the Quordle Rescue agent: main.go is fixed"), "main.go is fixed", "Rescue", "pn_a1"},
		{"only an introduction", FromAgent("pn_a1", "", "From the Rescue agent:"), "From the Rescue agent:", "", "pn_a1"},
		{"yours", "From the Rescue agent: done", "From the Rescue agent: done", "", ""},
		{"yours, quoting one", "Why did I get " + FromAgent("pn_a1", "", "hi"), "Why did I get " + FromAgent("pn_a1", "", "hi"), "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := &pb.AgentBlock{Id: "u1", Kind: pb.AgentBlock_KIND_USER, Text: c.in}
			got := WithSenders([]*pb.AgentBlock{b})[0]
			if got.Text != c.text || got.GetFrom().GetName() != c.from || got.GetFrom().GetPaneId() != c.pane {
				t.Errorf("got %q from %v", got.Text, got.From)
			}
			if b.Text != c.in {
				t.Errorf("the parser's own block changed: %q", b.Text)
			}
		})
	}
}

func TestWithSendersKeepsAttachmentsPlaces(t *testing.T) {
	b := &pb.AgentBlock{Kind: pb.AgentBlock_KIND_USER, Text: FromAgent("pn_a1", "", "Look:  please"), RichText: FromAgent("pn_a1", "", "Look: \ufffc please")}
	if got := WithSenders([]*pb.AgentBlock{b})[0]; got.RichText != "Look: \ufffc please" {
		t.Errorf("rich text %q", got.RichText)
	}
}
