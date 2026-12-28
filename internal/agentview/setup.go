package agentview

import (
	"regexp"
	"strings"
)

// Claude Code's first run, before there's a session: a theme, how to sign
// in (a page in the browser, and a code to paste back), security notes, its
// terminal setup. Its last steps are the trust dialog, which the agent view
// shows as a card, and the input box.
var (
	// A line of its own that only a step of the setup shows. Not only the
	// header: it scrolls off the top of a short pane.
	setupLine = regexp.MustCompile(`^\s*(Welcome to Claude Code v\d\S*|Let's get started\.|` +
		`Choose the text style that looks best with your terminal|Select login method:|Using 3rd-party platforms|` +
		`Paste code here if prompted.*|Login successful\..*|Security notes:|Use Claude Code's terminal setup\?)\s*$`)
	// Its input box's ❯ is at the edge of the screen; a menu's is indented.
	pastSetup = regexp.MustCompile(`^❯|^\s*([❯›]\s*)?(\d+\.\s+)?Yes, I trust this folder\s*$`)
)

// ClaudeSetup says whether Claude Code's screen shows it still being set up:
// the lowest line that says either way does (a shell's own ❯ can be above
// it). was is what it said last: with no such line, between two steps or at
// one that isn't known here, it's as it was.
func ClaudeSetup(text string, was bool) bool {
	for l := range strings.SplitSeq(text, "\n") {
		if pastSetup.MatchString(l) {
			was = false
		} else if setupLine.MatchString(l) {
			was = true
		}
	}
	return was
}
