package agents

// Claude Code's grace at its usage limit: reaching the limit mid-turn, it
// may let the turn run a little longer, telling the model (in a note the
// person doesn't see) to finish the piece in hand and stop. The turn then
// ends as any other does, with a Stop and no error, though its work isn't
// done. What says so is its transcript (2.1.358): the note, marked
// usageLimitNote "wrap_up" ("release" once the limit has reset), and, just
// after the turn's Stop hooks, "Usage limit reached · set to continue
// automatically at 7:30pm" when it's going to by itself.

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
)

const (
	wrapUpChunk = 256 << 10
	// wrapUpMost is the furthest back a turn's start is looked for.
	wrapUpMost = 16 << 20
)

// claudeLimitNotice is Claude Code saying, in its transcript, that it
// stopped at its limit and carries on by itself.
var claudeLimitNotice = regexp.MustCompile(`(?i)^usage limit reached\b.*\bcontinu(?:e|ing) automatically\b`)

// claudeWrappedUp reads whether the last turn in the transcript at path was
// wrapped up at the usage limit: from the end back to where the turn began.
func claudeWrappedUp(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false
	}
	var t wrapUpTurn
	var rest []byte // the start of a line whose beginning is further back
	for end, least := st.Size(), max(st.Size()-wrapUpMost, 0); end > least; {
		start := max(end-wrapUpChunk, least)
		buf := make([]byte, end-start, int(end-start)+len(rest))
		if _, err := f.ReadAt(buf, start); err != nil {
			return false
		}
		buf = append(buf, rest...)
		end = start
		for {
			i := bytes.LastIndexByte(buf, '\n')
			if i < 0 {
				break
			}
			if wrapped, done := t.line(buf[i+1:]); done {
				return wrapped
			}
			buf = buf[:i]
		}
		rest = buf
	}
	wrapped, _ := t.line(rest)
	return wrapped
}

// wrapUpTurn reads a turn's lines, last first.
type wrapUpTurn struct{ inTurn bool }

// line reads the line before those read so far; done once it says whether
// the turn was wrapped up.
func (t *wrapUpTurn) line(b []byte) (wrapped, done bool) {
	// Most lines are the turn's own work: only the few kinds that can tell
	// are parsed.
	if !bytes.Contains(b, []byte(`"type":"user"`)) && !bytes.Contains(b, []byte(`"type":"system"`)) {
		if bytes.Contains(b, []byte(`"type":"assistant"`)) {
			t.inTurn = true
		}
		return false, false
	}
	var l struct {
		Type           string          `json:"type"`
		Subtype        string          `json:"subtype"`
		Content        json.RawMessage `json:"content"`
		IsMeta         bool            `json:"isMeta"`
		UsageLimitNote string          `json:"usageLimitNote"`
		Message        struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(b, &l) != nil {
		return false, false
	}
	switch l.Type {
	case "system":
		switch l.Subtype {
		case "informational":
			var s string
			if json.Unmarshal(l.Content, &s) == nil && claudeLimitNotice.MatchString(s) {
				return true, true
			}
		case "turn_duration":
			// The end of the turn, or, past its work, of the one before.
			return false, t.inTurn
		}
	case "assistant":
		t.inTurn = true
	case "user":
		if l.UsageLimitNote != "" {
			return l.UsageLimitNote == "wrap_up", true
		}
		// Words, not a tool's result: the message that began the turn.
		if !l.IsMeta && bytes.HasPrefix(l.Message.Content, []byte(`"`)) {
			return false, true
		}
		t.inTurn = true
	}
	return false, false
}
