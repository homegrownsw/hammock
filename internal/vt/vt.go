// Package vt holds the daemon's server-side mirror of each terminal pane's
// state. The real implementation embeds libghostty-vt (build tag "ghostty");
// without it a raw-bytes fallback keeps recent output for replay.
package vt

import (
	"os"
	"path"
	"strings"
	"sync"
	"unicode/utf8"
)

// Mirror consumes every byte a pane's PTY produces and can reproduce the
// terminal's state for newly attaching clients, MCP reads and heuristics.
// Implementations are not safe for concurrent use; callers serialise access.
type Mirror interface {
	// Write feeds PTY output.
	Write(p []byte)
	// Resize changes the terminal size.
	Resize(cols, rows int)
	// Snapshot returns a VT byte stream that reproduces the current screen
	// (and as much scrollback as is practical) when fed into a fresh terminal
	// of the same size.
	Snapshot() []byte
	// Text returns the visible screen (or screen + scrollback) as plain text.
	Text(scrollback bool) string
	// BottomText is the screen's last n rows as text with faint (dim) or
	// grey text left out, as spaces: what an agent's input box holds,
	// without its placeholder.
	BottomText(n int) string
	// SetCellSize sets the cell size in pixels that size queries (XTWINOPS)
	// and Kitty graphics placements use; 0 means unknown.
	SetCellSize(width, height int)
	// BracketedPaste reports whether the program turned on bracketed paste.
	BracketedPaste() bool
	// KittyKeyboard reports whether the program turned on the kitty keyboard
	// protocol (keys like Enter must then be sent as CSI u).
	KittyKeyboard() bool
	// Engine names the implementation, e.g. "libghostty-vt@<commit>".
	Engine() string
	// SetResponder routes the terminal's replies to queries (device
	// attributes, cursor position reports, …) back to the PTY. The daemon's
	// mirror is the only party that answers queries; clients must not, or
	// programs would see duplicate replies.
	SetResponder(fn func([]byte))
	// SetColors sets the colours the user sees, so colour and light/dark queries
	// are answered truthfully; programs that asked (mode 2031) are told when
	// the scheme flips.
	SetColors(c Colors)
	// SetStatusHandler routes program status reports (OSC 7501) to report,
	// and the shell starting a new prompt (OSC 133 A) to prompt, both called
	// during Write. Support is only answered to a program that asks while a
	// handler is set: set it once any replayed output has been written.
	SetStatusHandler(report func(StatusReport), prompt func())
	// SetNotifyHandler routes a program's desktop notifications (OSC 9 and
	// OSC 777) to notify and the bell (BEL) to bell, both called during
	// Write. OSC 9's ConEmu commands (9;4 progress among them) aren't
	// notifications, nor is a BEL that ends a sequence a bell.
	SetNotifyHandler(notify func(Notification), bell func())
	// Compress frees memory the scrollback holds, for a terminal at rest:
	// it's kept compressed until read whole (Snapshot, Text(true)), and new
	// output isn't, until it's called again.
	Compress()
	// Close releases resources.
	Close()
}

// Notification is a program's request to notify you, as it sent it:
// untrusted, and Title empty for OSC 9.
type Notification struct {
	Title, Body string
}

// Colors are a client's terminal colours, as 0xRRGGBB.
type Colors struct {
	Foreground, Background, Cursor uint32
	Palette                        []uint32 // ANSI 0-15
	Dark                           bool
}

// MaxSize is the most columns or rows a terminal may have.
const MaxSize = 10000

// ClampSize keeps a column or row count within 1...MaxSize.
func ClampSize(n int) int { return min(max(n, 1), MaxSize) }

// New returns the best available mirror for a terminal of the given size,
// clamped to 1...MaxSize each way.
func New(cols, rows int) Mirror { return newMirror(ClampSize(cols), ClampSize(rows)) }

// OSC tracks title (OSC 0/2) and working directory (OSC 7) reports in a PTY
// byte stream, independent of the mirror implementation.
type OSC struct {
	state   int
	buf     []byte
	Title   string
	Cwd     string
	Changed bool // set when Title or Cwd changes; callers reset it
}

const maxOSC = 4096

// Write scans p for OSC sequences.
func (o *OSC) Write(p []byte) {
	for _, b := range p {
		switch o.state {
		case 0: // ground
			if b == 0x1b {
				o.state = 1
			}
		case 1: // after ESC
			if b == ']' {
				o.state, o.buf = 2, o.buf[:0]
			} else {
				o.state = 0
			}
		case 2: // in OSC body
			switch {
			case b == 0x07:
				o.finish()
			case b == 0x1b:
				o.state = 3
			case len(o.buf) < maxOSC:
				o.buf = append(o.buf, b)
			}
		case 3: // ESC inside OSC: expect '\' (ST)
			if b == '\\' {
				o.finish()
			} else {
				o.state = 0
			}
		}
	}
}

func (o *OSC) finish() {
	o.state = 0
	s := string(o.buf)
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(s) || s[i] != ';' {
		return
	}
	code, val := s[:i], s[i+1:]
	switch code {
	case "0", "2":
		// A program's bytes, perhaps not UTF-8 (a Latin-1 title) or cut
		// mid-character at maxOSC: what isn't UTF-8 is dropped, or the pane's
		// state couldn't be sent to anyone (protobuf strings must be).
		val = strings.ToValidUTF8(val, "")
		if val != o.Title {
			o.Title, o.Changed = val, true
		}
	case "7":
		if p := fileURLPath(val); p != "" && p != o.Cwd {
			o.Cwd, o.Changed = p, true
		}
	}
}

// fileURLPath extracts the path from file://host/path, percent-decoding it.
// Only this Mac's cwd is taken: the host must be empty, localhost or this
// machine (not a program on an ssh host, or one making things up), and the
// path absolute, clean, UTF-8 and free of control characters.
func fileURLPath(u string) string {
	const prefix = "file://"
	if len(u) < len(prefix) || u[:len(prefix)] != prefix {
		return ""
	}
	rest := u[len(prefix):]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 || !isLocalHost(percentDecode(rest[:slash])) {
		return ""
	}
	p := percentDecode(rest[slash:])
	if !utf8.ValidString(p) || strings.IndexFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 }) >= 0 {
		return ""
	}
	c := path.Clean(p)
	if c != p && c+"/" != p || !path.IsAbs(c) {
		return ""
	}
	return c
}

// localHostname is this machine's name (a seam for tests).
var localHostname = sync.OnceValue(func() string {
	h, _ := os.Hostname()
	return h
})

// isLocalHost reports whether an OSC 7 host names this machine. Shells send
// $HOST, which may or may not carry .local (or the domain), so names are
// compared by their first label too.
func isLocalHost(h string) bool {
	if h == "" || strings.EqualFold(h, "localhost") {
		return true
	}
	me := localHostname()
	if me == "" {
		return false
	}
	first := func(s string) string { s, _, _ = strings.Cut(s, "."); return s }
	return strings.EqualFold(h, me) || strings.EqualFold(first(h), first(me))
}

func percentDecode(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if h, ok := unhex(s[i+1]); ok {
				if l, ok := unhex(s[i+2]); ok {
					out = append(out, h<<4|l)
					i += 2
					continue
				}
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
