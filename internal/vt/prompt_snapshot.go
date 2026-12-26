//go:build ghostty

package vt

import (
	"bytes"
	"strings"

	"go.mitchellh.com/libghostty"
)

// A snapshot's text has none of the marks a shell puts round its prompts
// (OSC 133), which going to the previous or next prompt and copying a
// command's output look for. markPrompts puts them back, by the row: a row
// the shell's prompt is on, its command included, or one of output. Where on
// the row the prompt ends and the command starts isn't kept.

const (
	outputMark  = "\x1b]133;C\x1b\\" // a command's output, from here
	commandMark = "\x1b]133;B\x1b\\" // typing at a prompt, from here
	endMark     = "\x1b]133;D\x1b\\" // a command ended (says nothing of its row)
)

// semanticPrompt follows the shell's marks as they're written.
func (m *ghosttyMirror) semanticPrompt(_ *libghostty.Terminal, e libghostty.TerminalSemanticPrompt) {
	switch e.Kind {
	case libghostty.SemanticPromptStart:
		m.prompts, m.atPrompt = true, true
		if m.onPrompt != nil && e.PromptKind == libghostty.PromptPrimary {
			m.onPrompt()
		}
	case libghostty.SemanticPromptInputStart:
		m.atPrompt = true
	case libghostty.SemanticPromptOutputStart, libghostty.SemanticPromptCommandEnd:
		m.atPrompt = false
	}
}

// followRedraw notes what the shell says it redraws of its prompt when the
// terminal's resized (all of it unless it says: redraw=0, 1 or last), which
// the marks it's sent with must say again. libghostty reads it from a new
// prompt's mark, OSC 133 A, and doesn't tell. A mark can come in two writes:
// markTail is the start of one still to end.
func (m *ghosttyMirror) followRedraw(p []byte) {
	const start = "\x1b]133;A"
	if len(m.markTail) > 0 {
		p = append(m.markTail, p...)
		m.markTail = nil
	}
	for {
		i := bytes.Index(p, []byte(start))
		if i < 0 {
			// The end of it might start one.
			for n := min(len(start)-1, len(p)); n > 0; n-- {
				if bytes.HasSuffix(p, []byte(start[:n])) {
					m.markTail = []byte(start[:n])
					break
				}
			}
			return
		}
		p = p[i+len(start):]
		end := bytes.IndexAny(p, "\a\x1b")
		if end < 0 {
			if len(p) < maxMark {
				m.markTail = append([]byte(start), p...)
			}
			return
		}
		for _, o := range strings.Split(string(p[:end]), ";") {
			switch o {
			case "redraw=0", "redraw=1", "redraw=last":
				m.redraw = ";" + o
			}
		}
		p = p[end:]
	}
}

// maxMark is the longest mark followRedraw waits for the end of.
const maxMark = 1024

// reset forgets the marks, with the screen they were on (RIS).
func (m *ghosttyMirror) reset(*libghostty.Terminal) {
	m.prompts, m.atPrompt, m.redraw = false, false, ""
}

// rowKind is what's on row y, from the top of the scrollback: a prompt, and
// if not, whether it starts with typing (a shell can place a command's later
// lines itself, their rows unmarked, as Nushell does).
func (m *ghosttyMirror) rowKind(y uint32, inPrompt bool) (row libghostty.RowSemanticPrompt, typing bool) {
	row = libghostty.RowSemanticNone
	ref, err := m.t.GridRef(libghostty.Point{Tag: libghostty.PointTagScreen, Y: y})
	if err != nil {
		return row, false
	}
	if r, err := ref.Row(); err == nil {
		row, _ = r.Semantic()
	}
	if inPrompt && row == libghostty.RowSemanticNone {
		if c, err := ref.Cell(); err == nil {
			s, _ := c.Semantic()
			typing = s == libghostty.CellSemanticInput
		}
	}
	return row, typing
}

// markPrompts is text, the formatted screen and scrollback, with the marks.
func (m *ghosttyMirror) markPrompts(text []byte) []byte {
	if !m.prompts {
		return text
	}
	promptMark := "\x1b]133;A" + m.redraw + "\x1b\\"
	out := make([]byte, 0, len(text)+len(text)/16+64)
	inPrompt := false
	// Rows are apart by \r\n, which nothing else in it has.
	for y := uint32(0); ; y++ {
		row, typing := m.rowKind(y, inPrompt)
		switch {
		case row == libghostty.RowSemanticPromptPrimary, row == libghostty.RowSemanticPromptContinuation && !inPrompt:
			out = append(out, promptMark...)
			inPrompt = true
		case typing:
			// The first says the row isn't a prompt's, the second that it's typing.
			out = append(append(out, outputMark...), commandMark...)
		case row == libghostty.RowSemanticNone && inPrompt:
			out = append(out, outputMark...)
			inPrompt = false
		}
		i := bytes.Index(text, []byte("\r\n"))
		if i < 0 {
			break
		}
		out = append(out, text[:i+2]...)
		text = text[i+2:]
	}
	out = append(out, text...)
	// (atPrompt outlasts typing marked only to the end of its line, OSC 133 I.)
	if at, err := m.t.CursorAtPrompt(); m.atPrompt && err == nil && at {
		return append(out, commandMark...)
	}
	return append(out, endMark...)
}
