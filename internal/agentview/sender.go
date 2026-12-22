package agentview

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"google.golang.org/protobuf/proto"
)

// FromAgent is a message from the agent in a pane (message_agent) as it's
// typed at another's prompt: who it's from, for the agent reading it, then
// the text. name is what the pane is called ("": nothing yet).
func FromAgent(paneID, name, text string) string {
	who := "the agent"
	if name = senderName(name); name != "" {
		who += ` "` + name + `"`
	}
	return fmt.Sprintf("[From %s in Hammock pane %s; answer with message_agent] %s", who, paneID, text)
}

// senderName is a pane's name made safe to quote in the header: on one line.
func senderName(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, `"`, "'")), " ")
}

var (
	fromAgent = regexp.MustCompile(`^\[From the agent(?: "([^"\n]*)")? in Hammock pane ([\w-]+); answer with message_agent\]\s*`)
	// Agents often say who they are as well: "From the Quordle Rescue agent: …".
	introduced = regexp.MustCompile(`^From (?:the )?([^\n:]{1,60}?) agent:\s*`)
	plainWord  = regexp.MustCompile(`^[a-z]+(?:[\s,;:!?]|\.?$|\.\s)`)
)

// sentence is s starting with a capital, when it starts with a plain word
// (not a file's name, or one with capitals of its own).
func sentence(s string) string {
	if w := plainWord.FindString(s); w != "" {
		return strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

// WithSenders is blocks with each message another agent sent marked with who
// it's from, and what says so cut off its text. Those are copies: the parser
// that made them compares its own with what it reads next.
func WithSenders(blocks []*pb.AgentBlock) []*pb.AgentBlock {
	out := blocks
	for i, b := range blocks {
		if b.Kind != pb.AgentBlock_KIND_USER {
			continue
		}
		m := fromAgent.FindStringSubmatch(b.Text)
		if m == nil {
			continue
		}
		text, name := b.Text[len(m[0]):], m[1]
		cut := func(s string) string { return s[len(fromAgent.FindString(s)):] }
		if in := introduced.FindStringSubmatch(text); in != nil && len(in[0]) < len(text) {
			text = sentence(text[len(in[0]):])
			if name == "" {
				name = in[1]
			}
			was := cut
			cut = func(s string) string { s = was(s); return sentence(s[len(introduced.FindString(s)):]) }
		}
		c := proto.Clone(b).(*pb.AgentBlock)
		c.Text, c.RichText = text, cut(b.RichText)
		c.From = &pb.AgentSender{PaneId: m[2], Name: name}
		if &out[0] == &blocks[0] {
			out = slices.Clone(blocks)
		}
		out[i] = c
	}
	return out
}
