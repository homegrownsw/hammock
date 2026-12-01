package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// A Claude Code subagent that stops with background work of its own still
// running (its shells, a subagent it started) is recorded as finished, though
// it isn't: it resumes when that work reports, and Claude Code goes on listing
// it ("waiting on 2 shells"). What says so is the task notification its
// parent gets (in the main transcript, or in its parent subagent's): "Agent
// … is waiting on its own background work". The same task id notifies again
// when it resumes or is done.

// subagentWaits follows transcripts for those notices, reading each only as
// it grows (the main one runs to megabytes).
type subagentWaits struct {
	mu    sync.Mutex
	files map[string]*noticeFollow
}

type noticeFollow struct {
	off int64
	// The latest notice's time, per task id, when it says the subagent is
	// waiting on its own work; absent once a later notice says otherwise.
	waiting map[string]time.Time
}

// waitingSince is when a subagent's latest notice, in its parent's
// transcript, said it's waiting on its own background work (zero if it
// didn't, or there's none).
func (s *subagentWaits) waitingSince(transcript, id string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files == nil {
		s.files = map[string]*noticeFollow{}
	}
	f := s.files[transcript]
	if f == nil {
		f = &noticeFollow{waiting: map[string]time.Time{}}
		s.files[transcript] = f
	}
	f.read(transcript)
	return f.waiting[id]
}

var (
	noticeTaskID  = regexp.MustCompile(`<task-id>\s*([A-Za-z0-9]+)\s*</task-id>`)
	noticeWaiting = "waiting on its own background work"
)

// read takes in what's been appended since it last read, whole lines only.
func (f *noticeFollow) read(path string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return
	}
	if st.Size() < f.off { // rewritten
		f.off, f.waiting = 0, map[string]time.Time{}
	}
	if st.Size() == f.off {
		return
	}
	if _, err := file.Seek(f.off, io.SeekStart); err != nil {
		return
	}
	b, err := io.ReadAll(io.LimitReader(file, st.Size()-f.off))
	if err != nil {
		return
	}
	end := bytes.LastIndexByte(b, '\n')
	if end < 0 {
		return
	}
	f.off += int64(end + 1)
	for line := range bytes.SplitSeq(b[:end], []byte{'\n'}) {
		if bytes.Contains(line, []byte("<task-notification>")) {
			f.line(line)
		}
	}
}

// line reads a transcript line's task notifications: a prompt that is only
// notifications (a user line's, one queued while the agent was busy, or, in
// a subagent's transcript, a queued command attached to its turn), not one
// quoted in a tool's output or a reply.
func (f *noticeFollow) line(line []byte) {
	var l struct {
		Type      string          `json:"type"`
		Timestamp time.Time       `json:"timestamp"`
		Content   json.RawMessage `json:"content"`
		Message   *struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Attachment *struct {
			Type   string          `json:"type"`
			Prompt json.RawMessage `json:"prompt"`
		} `json:"attachment"`
	}
	if json.Unmarshal(line, &l) != nil {
		return
	}
	raw := l.Content
	switch {
	case l.Type == "user" && l.Message != nil:
		raw = l.Message.Content
	case l.Type == "attachment" && l.Attachment != nil && l.Attachment.Type == "queued_command":
		raw = l.Attachment.Prompt
	case l.Type != "queue-operation":
		return
	}
	var text string
	if json.Unmarshal(raw, &text) != nil || !strings.HasPrefix(strings.TrimSpace(text), "<task-notification>") {
		return
	}
	for _, n := range strings.Split(text, "<task-notification>")[1:] {
		m := noticeTaskID.FindStringSubmatch(n)
		if m == nil {
			continue
		}
		if strings.Contains(n, noticeWaiting) {
			f.waiting[m[1]] = l.Timestamp
		} else {
			delete(f.waiting, m[1])
		}
	}
}

// subagentRunning: a subagent at work, by its record (meta) and, when that
// says it's finished, its parent's last word on it. A wait counts only while
// the agent that started it is still running (alive: since when; zero if
// it isn't): Claude Code ending ends its subagents.
func subagentRunning(waits *subagentWaits, session, id string, m subagentMeta, alive time.Time) bool {
	if !m.Finished {
		return true
	}
	if waits == nil || alive.IsZero() {
		return false
	}
	parent := session
	if m.ParentAgentID != "" {
		if !validSubagentID(m.ParentAgentID) {
			return false
		}
		parent = filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents", "agent-"+m.ParentAgentID+".jsonl")
	}
	since := waits.waitingSince(parent, id)
	return !since.IsZero() && !since.Before(alive)
}
