package tui

import (
	"bytes"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Input from the host terminal, split into what the TUI acts on (mouse
// reports, pastes, focus changes) and the bytes it passes to panes as typed.

type evKind int

const (
	evBytes evKind = iota
	evMouse
	evPaste
	evFocus
	evColour // the terminal's own colour, answered late (queryColors)
)

type mouseEv struct {
	x, y             int
	button           int // 0 left, 1 middle, 2 right, 3 none
	press, release   bool
	motion           bool
	wheel            int // -1 up, +1 down, 0 none
	shift, alt, ctrl bool
}

type event struct {
	kind  evKind
	data  []byte
	mouse mouseEv
	focus bool
	fg    bool // evColour: the foreground, not the background
	rgb   RGB
}

// inputParser keeps sequences split across reads.
type inputParser struct {
	pending []byte
	held    time.Time // when pending was kept
	paste   *bytes.Buffer
}

// holdFor is how long a sequence cut off at the end of a read waits for the
// rest before it's passed on as typed: the rest of a terminal's report
// arrives well within it.
const holdFor = 50 * time.Millisecond

// stale passes on a held partial sequence that nothing has followed for
// holdFor, as typed bytes, so it isn't kept forever. A partial paste end
// marker stays: the paste waits for its end either way.
func (p *inputParser) stale(now time.Time) []event {
	if at, ok := p.staleAt(); !ok || now.Before(at) {
		return nil
	}
	b := p.pending
	p.pending = nil
	return []event{{kind: evBytes, data: b}}
}

// staleAt is when stale would pass on what's held, if anything.
func (p *inputParser) staleAt() (time.Time, bool) {
	if len(p.pending) == 0 || p.paste != nil {
		return time.Time{}, false
	}
	if bytes.HasPrefix(p.pending, []byte("\x1b]1")) {
		return p.held.Add(time.Second), true // a colour (queryColors): nobody types that
	}
	return p.held.Add(holdFor), true
}

var (
	pasteStart = []byte("\x1b[200~")
	pasteEnd   = []byte("\x1b[201~")
)

func (p *inputParser) parse(b []byte) []event {
	if len(p.pending) > 0 {
		b = append(p.pending, b...)
		p.pending = nil
	}
	var out []event
	var plain []byte
	flush := func() {
		if len(plain) > 0 {
			out = append(out, event{kind: evBytes, data: plain})
			plain = nil
		}
	}
	for len(b) > 0 {
		if p.paste != nil {
			if i := bytes.Index(b, pasteEnd); i >= 0 {
				p.paste.Write(b[:i])
				out = append(out, event{kind: evPaste, data: p.paste.Bytes()})
				p.paste = nil
				b = b[i+len(pasteEnd):]
				continue
			}
			// Keep a possible partial end marker for the next read.
			keep := min(len(b), len(pasteEnd)-1)
			p.paste.Write(b[:len(b)-keep])
			p.pending = append([]byte(nil), b[len(b)-keep:]...)
			return out
		}
		if b[0] != 0x1b {
			plain = append(plain, b[0])
			b = b[1:]
			continue
		}
		switch {
		case bytes.HasPrefix(b, []byte("\x1b[<")):
			end := bytes.IndexAny(b, "Mm")
			if end < 0 {
				if len(b) < 32 {
					flush()
					p.hold(b)
					return out
				}
				plain = append(plain, b[0])
				b = b[1:]
				continue
			}
			if m, ok := parseSGRMouse(b[3:end], b[end] == 'm'); ok {
				flush()
				out = append(out, event{kind: evMouse, mouse: m})
			}
			b = b[end+1:]
		case bytes.HasPrefix(b, pasteStart):
			flush()
			p.paste = &bytes.Buffer{}
			b = b[len(pasteStart):]
		case bytes.HasPrefix(b, []byte("\x1b[I")), bytes.HasPrefix(b, []byte("\x1b[O")):
			flush()
			out = append(out, event{kind: evFocus, focus: b[2] == 'I'})
			b = b[3:]
		case bytes.HasPrefix(b, []byte("\x1b]10;")), bytes.HasPrefix(b, []byte("\x1b]11;")), bytes.HasPrefix(b, []byte("\x1b[?")):
			// The answers to queryColors, after it stopped waiting (a slow
			// connection): never keys, so never a pane's.
			n := replyLen(b)
			if n == 0 {
				if len(b) < 64 {
					flush()
					p.hold(b)
					return out
				}
				plain = append(plain, b[0])
				b = b[1:]
				continue
			}
			flush()
			for _, code := range []string{"10", "11"} {
				if c, ok := parseOSCColor(b[:n], code); ok {
					out = append(out, event{kind: evColour, fg: code == "10", rgb: c})
				}
			}
			b = b[n:]
		case len(b) == 3 && bytes.HasPrefix(b, []byte("\x1b]1")), len(b) == 4 && (bytes.Equal(b, []byte("\x1b]10")) || bytes.Equal(b, []byte("\x1b]11"))):
			flush() // one of those, cut off
			p.hold(b)
			return out
		case len(b) < len(pasteStart) && bytes.HasPrefix(pasteStart, b) && len(b) > 1:
			// A sequence cut off mid-way (from ESC [ on, which may yet be a
			// mouse report): wait for the rest. A lone ESC is the Escape key.
			flush()
			p.hold(b)
			return out
		default:
			plain = append(plain, b[0])
			b = b[1:]
		}
	}
	flush()
	return out
}

// replyLen is how long the terminal's reply at the start of b is, an OSC up
// to its BEL or ST or a CSI up to its final byte: 0 when it isn't all there.
func replyLen(b []byte) int {
	if b[1] == '[' {
		for i := 3; i < len(b); i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				return i + 1
			}
		}
		return 0
	}
	for i := 2; i < len(b); i++ {
		if b[i] == 0x07 {
			return i + 1
		}
		if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
			return i + 2
		}
	}
	return 0
}

func (p *inputParser) hold(b []byte) {
	p.pending = append([]byte(nil), b...)
	p.held = time.Now()
}

// parseSGRMouse decodes "Cb;Cx;Cy" (1-based cells).
func parseSGRMouse(s []byte, release bool) (mouseEv, bool) {
	parts := bytes.Split(s, []byte(";"))
	if len(parts) != 3 {
		return mouseEv{}, false
	}
	cb, e1 := strconv.Atoi(string(parts[0]))
	cx, e2 := strconv.Atoi(string(parts[1]))
	cy, e3 := strconv.Atoi(string(parts[2]))
	if e1 != nil || e2 != nil || e3 != nil {
		return mouseEv{}, false
	}
	m := mouseEv{x: cx - 1, y: cy - 1, shift: cb&4 != 0, alt: cb&8 != 0, ctrl: cb&16 != 0}
	switch {
	case cb&64 != 0:
		if cb&3 == 0 {
			m.wheel = -1
		} else if cb&3 == 1 {
			m.wheel = 1
		}
		m.button = 3
	case cb&32 != 0:
		m.motion = true
		m.button = cb & 3
	default:
		m.button = cb & 3
		m.press, m.release = !release, release
	}
	return m, true
}

// key is one decoded keypress, for menus, the palette and text fields.
type key struct {
	name string // "enter", "esc", "backspace", "up", "down", "left", "right", "tab", "shift-tab", "home", "end", "delete", "ctrl-a".."ctrl-z", "alt-enter", "word-left", "word-right", "word-delete"; "" for a character
	r    rune
}

// keySeqs are the escape sequences keysOf knows.
var keySeqs = map[string]string{
	"\x1b[A": "up", "\x1b[B": "down", "\x1b[C": "right", "\x1b[D": "left",
	"\x1bOA": "up", "\x1bOB": "down", "\x1bOC": "right", "\x1bOD": "left",
	"\x1b[H": "home", "\x1b[F": "end", "\x1b[3~": "delete", "\x1b[Z": "shift-tab",
	"\x1bOH": "home", "\x1bOF": "end",
	"\x1b[1~": "home", "\x1b[4~": "end", "\x1b[5~": "pgup", "\x1b[6~": "pgdown",
	"\x1b\r": "alt-enter", "\x1b\n": "alt-enter",
	// Option or Control with an arrow or Delete, as terminals send them.
	"\x1bb": "word-left", "\x1b[1;3D": "word-left", "\x1b[1;5D": "word-left",
	"\x1bf": "word-right", "\x1b[1;3C": "word-right", "\x1b[1;5C": "word-right",
	"\x1b\x7f": "word-delete", "\x1b\x08": "word-delete",
}

// pastedKeys is pasted text as typed into a field of one line: its line
// ends and tabs are spaces, and nothing in it is a command.
func pastedKeys(b []byte) []key {
	var out []key
	for _, r := range strings.TrimSpace(strings.ReplaceAll(string(b), "\r\n", "\n")) {
		if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		if unicode.IsControl(r) {
			continue
		}
		out = append(out, key{r: r})
	}
	return out
}

// wordLeft and wordRight are where a word before or after i in r begins or
// ends, as Option with an arrow moves.
func wordLeft(r []rune, i int) int {
	for i > 0 && !wordRune(r[i-1]) {
		i--
	}
	for i > 0 && wordRune(r[i-1]) {
		i--
	}
	return i
}

func wordRight(r []rune, i int) int {
	for i < len(r) && !wordRune(r[i]) {
		i++
	}
	for i < len(r) && wordRune(r[i]) {
		i++
	}
	return i
}

func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// dropWord is s without its last word.
func dropWord(s string) string {
	r := []rune(s)
	return string(r[:wordLeft(r, len(r))])
}

// keysOf decodes typed bytes into keys. A lone ESC at the end of a read is
// the Escape key.
func keysOf(b []byte) []key {
	var out []key
	for len(b) > 0 {
		c := b[0]
		switch {
		case c == '\r' || c == '\n':
			out = append(out, key{name: "enter"})
		case c == '\t':
			out = append(out, key{name: "tab"})
		case c == 0x7f || c == 0x08:
			out = append(out, key{name: "backspace"})
		case c == 0x1b:
			matched := false
			for s, name := range keySeqs {
				if bytes.HasPrefix(b, []byte(s)) {
					out = append(out, key{name: name})
					b = b[len(s):]
					matched = true
					break
				}
			}
			if matched {
				continue
			}
			if len(b) == 1 || (b[1] != '[' && b[1] != 'O') {
				out = append(out, key{name: "esc"})
			} else {
				// Unknown CSI: skip to its final byte.
				i := 2
				for i < len(b) && (b[i] < 0x40 || b[i] > 0x7e) {
					i++
				}
				b = b[min(i+1, len(b)):]
				continue
			}
		case c < 0x20:
			out = append(out, key{name: "ctrl-" + string(rune('a'+c-1))})
		default:
			r, n := utf8.DecodeRune(b)
			out = append(out, key{r: r})
			b = b[n:]
			continue
		}
		b = b[1:]
	}
	return out
}
