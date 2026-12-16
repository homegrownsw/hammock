// Package hookfwd forwards an agent's hook event to the daemon's hook socket:
// what `hmk hook` and hmk-hook do. Agents run a hook on every tool call, so
// this package and what it imports stay a leaf (the standard library and
// statedir): hmk-hook links only them and starts in a few milliseconds,
// where hmk's package initialisers alone take tens.
package hookfwd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/homegrownsw/hammock/internal/statedir"
)

// Program is the forwarder's file name, beside hmk: `hmk-hook HARNESS …`
// takes what `hmk hook HARNESS …` does.
const Program = "hmk-hook"

// Event is what's sent to the daemon's hook socket: one JSON object per
// connection (daemon.HookEvent reads it).
type Event struct {
	PaneID  string          `json:"pane_id"`
	Harness string          `json:"harness"` // an agents.Agent's ID: "claude", "codex"…
	Event   string          `json:"event"`   // optional override of the payload's event name
	Payload json.RawMessage `json:"payload"`
}

// Forward forwards an agent hook event to the daemon. It must never block or
// fail the agent: errors are swallowed and it returns quickly.
//
//	hook claude            (Claude Code: event JSON on stdin)
//	hook codex             (Codex hooks.json: event JSON on stdin)
//	hook codex '{"type":…}' (Codex notify, from older installs: event JSON as the last argument)
//	hook cursor            (Cursor's hooks.json: event JSON on stdin; prints {})
//	hook antigravity EVENT (Antigravity CLI's hooks.json: event JSON on stdin; prints {})
func Forward(args []string, stdin io.Reader, stdout io.Writer) {
	if len(args) > 0 && (args[0] == "cursor" || args[0] == "antigravity") {
		// Cursor reads every hook's stdout as its decision, and takes an
		// unreadable one as "block" for its permission events; {} is a
		// valid answer for each event that leaves its decision alone (an
		// empty one counts as the hook failing).
		// Antigravity CLI wants a JSON object from every hook; {} injects
		// nothing and decides nothing.
		defer fmt.Fprintln(stdout, "{}")
	}
	paneID := os.Getenv("HMK_PANE_ID")
	if paneID == "" || len(args) == 0 {
		return // not running inside Hammock
	}
	harness := args[0]
	var payload []byte
	event := ""
	if len(args) > 1 && strings.HasPrefix(strings.TrimSpace(args[len(args)-1]), "{") {
		payload = []byte(args[len(args)-1])
		if len(args) > 2 {
			event = args[1]
		}
	} else {
		if len(args) > 1 {
			event = args[1]
		}
		payload = readPayload(stdin)
	}
	if !json.Valid(payload) {
		payload = []byte("{}")
	}
	if harness != "cursor" && fromCursor(payload) {
		// Cursor also runs Claude Code's hooks (~/.claude/settings.json),
		// so Hammock's Claude hook fires in Cursor too: its own hooks say it,
		// and this one answers as they do.
		fmt.Fprintln(stdout, "{}")
		return
	}
	if harness != "grok" && fromGrok() {
		return // Grok runs Claude Code's hooks too: its own say it
	}
	sock := os.Getenv("HMK_HOOK_SOCKET")
	if sock == "" {
		sock = statedir.HookSocket(statedir.Default())
	}
	conn, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	_ = json.NewEncoder(conn).Encode(Event{PaneID: paneID, Harness: harness, Event: event, Payload: payload})
	_, _ = io.Copy(io.Discard, conn)
}

// fromGrok: this hook was run by Grok (which sets GROK_HOOK_EVENT for every
// hook it runs).
func fromGrok() bool { return os.Getenv("GROK_HOOK_EVENT") != "" }

// payloadMax is the most of a hook's stdin passed on as it is. A bigger
// payload (a PreToolUse for a Write of a large file, say) is passed on with
// its long strings cut to stringMax, so its event name, session and tool
// still arrive.
const (
	payloadMax = 1 << 20
	stringMax  = 4 << 10
)

// readPayload reads a hook event's JSON from r: as it is when it's small
// enough, else slimmed by slimJSON.
func readPayload(r io.Reader) []byte {
	head, _ := io.ReadAll(io.LimitReader(r, payloadMax+1))
	if len(head) <= payloadMax {
		return head
	}
	return slimJSON(io.MultiReader(bytes.NewReader(head), r), stringMax)
}

// slimJSON re-encodes the JSON read from r with each string longer than max
// bytes cut short (on a rune), without holding the whole of it in memory as
// it does. If the JSON ends early or is malformed, what came before is kept
// and closed off.
func slimJSON(r io.Reader, max int) []byte {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	type level struct {
		object bool
		n      int // values written
	}
	var (
		out   bytes.Buffer
		stack []level
		key   []byte // an object's key, written with its value
	)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if d, ok := tok.(json.Delim); ok && (d == '}' || d == ']') {
			out.WriteByte(byte(d))
			stack = stack[:len(stack)-1]
		} else {
			top := len(stack) - 1
			if s, ok := tok.(string); ok {
				if top >= 0 && stack[top].object && key == nil {
					key, _ = json.Marshal(s)
					continue
				}
				if len(s) > max {
					s = s[:max]
					for len(s) > 0 && !utf8.ValidString(s) {
						s = s[:len(s)-1]
					}
					tok = s
				}
			}
			if top >= 0 {
				if stack[top].n > 0 {
					out.WriteByte(',')
				}
				if stack[top].object {
					out.Write(key)
					out.WriteByte(':')
					key = nil
				}
			}
			if d, ok := tok.(json.Delim); ok {
				out.WriteByte(byte(d))
				stack = append(stack, level{object: d == '{'})
				continue
			}
			b, _ := json.Marshal(tok)
			out.Write(b)
		}
		if len(stack) == 0 {
			break // the one value
		}
		stack[len(stack)-1].n++
	}
	// Ended early: close what's open (a key without its value was never
	// written).
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i].object {
			out.WriteByte('}')
		} else {
			out.WriteByte(']')
		}
	}
	return out.Bytes()
}

// fromCursor: payload is a Cursor hook's (each has cursor_version).
func fromCursor(payload []byte) bool {
	var p struct {
		CursorVersion *string `json:"cursor_version"`
	}
	return json.Unmarshal(payload, &p) == nil && p.CursorVersion != nil
}
