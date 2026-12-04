package daemon

import (
	"bufio"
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
//
// One stopped (TaskStop, or Esc on it) was, in older Claude Codes, never
// recorded as finished at all: its parent's notice says it was killed, and
// nothing else does. Newer ones record it as finished and stoppedByUser,
// with no notice, so a parent's last word may still be that it's waiting.
//
// Nor does anything say when a waiting one's work ends without resuming it
// (its shells killed, its Monitors expired): Claude Code just stops listing
// it, and that work's own notices go to the agent. So a waiting subagent
// runs only while some of the work it started (its transcript records each
// background task's id) has no notice that it ended.

// subagentWaits follows transcripts for those notices, reading each only as
// it grows (the main one runs to megabytes).
type subagentWaits struct {
	mu    sync.Mutex
	files map[string]*noticeFollow
	metas map[string]metaEntry // subagents' records, by path (meta)
	dirs  map[string]dirNames  // subagents folders' file names (names)
	// The transcripts read during the passes running (pass), how many are,
	// and since when the set has been kept.
	fresh   map[string]bool
	passes  int
	freshAt time.Time
}

// freshFor is the longest a transcript read during passes is taken as
// read: passes can overlap (the poller's and each agent view's), so the
// count may not reach 0 for a while.
const freshFor = 100 * time.Millisecond

// pass begins a look at all of a session's subagents, until done is
// called: each transcript is read for notices at most once meanwhile
// (lastNotice is asked once per subagent, mostly of the same transcript).
// s may be nil.
func (s *subagentWaits) pass() (done func()) {
	if s == nil {
		return func() {}
	}
	s.mu.Lock()
	if s.passes++; s.passes == 1 {
		s.fresh, s.freshAt = map[string]bool{}, time.Now()
	}
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if s.passes--; s.passes == 0 {
			s.fresh = nil
		}
		s.mu.Unlock()
	}
}

type noticeFollow struct {
	off int64
	// The latest notice per task id.
	last map[string]subNotice
	// The background tasks started here (shells, Monitors, subagents), by id.
	started map[string]bool
}

// subNotice is a task's latest notification: when, whether it said the
// subagent is waiting on its own work (else a subagent's has ended: done,
// failed or killed), and whether it's one a task sends as it ends (not a
// Monitor's event, nor a subagent's waiting).
type subNotice struct {
	at      time.Time
	waiting bool
	ended   bool
}

// lastNotice is a subagent's latest notice in its parent's transcript (zero
// if there's none).
func (s *subagentWaits) lastNotice(transcript, id string) subNotice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.follow(transcript).last[id]
}

// workEnded says whether every background task a subagent started (in its
// transcript, own) has a notice that it ended, in own or in others (its
// parent's, the session's). False if it recorded starting none.
func (s *subagentWaits) workEnded(own string, others ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	mine := s.follow(own)
	started := mine.started
	if len(started) == 0 {
		return false
	}
	follows := []*noticeFollow{mine}
	for _, o := range others {
		follows = append(follows, s.follow(o))
	}
	for id := range started {
		ended := false
		for _, f := range follows {
			if f != nil && f.last[id].ended {
				ended = true
				break
			}
		}
		if !ended {
			return false
		}
	}
	return true
}

// follow is a transcript's notices, read up to now unless already read in
// this pass. s.mu is held.
func (s *subagentWaits) follow(transcript string) *noticeFollow {
	f := s.files[transcript]
	if f == nil {
		if s.files == nil || len(s.files) >= maxFollowed {
			s.files = map[string]*noticeFollow{} // (a pane's sessions come and go)
		}
		f = &noticeFollow{last: map[string]subNotice{}, started: map[string]bool{}}
		s.files[transcript] = f
	}
	if s.fresh != nil && time.Since(s.freshAt) > freshFor {
		s.fresh, s.freshAt = map[string]bool{}, time.Now()
	}
	if !s.fresh[transcript] {
		f.read(transcript)
		if s.fresh != nil {
			s.fresh[transcript] = true
		}
	}
	return f
}

var (
	noticeTaskID  = regexp.MustCompile(`<task-id>\s*([A-Za-z0-9]+)\s*</task-id>`)
	noticeWaiting = "waiting on its own background work"
)

// read takes in what's been appended since it last read, whole lines only.
func (f *noticeFollow) read(path string) {
	// A stat says whether there's anything new without opening the file.
	if st, err := os.Stat(path); err != nil || st.Size() == f.off {
		return
	}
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
		f.off, f.last, f.started = 0, map[string]subNotice{}, map[string]bool{}
	}
	if st.Size() == f.off {
		return
	}
	if _, err := file.Seek(f.off, io.SeekStart); err != nil {
		return
	}
	// A line at a time, not the whole of what's new at once: the first read
	// of a long session's transcript is megabytes.
	r := bufio.NewReaderSize(io.LimitReader(file, st.Size()-f.off), 64<<10)
	for {
		line, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull { // a long line: gather the rest of it
			long := append([]byte(nil), line...)
			for err == bufio.ErrBufferFull {
				line, err = r.ReadSlice('\n')
				long = append(long, line...)
			}
			line = long
		}
		if err != nil { // (the end, or a line still being written)
			return
		}
		f.off += int64(len(line))
		if bytes.Contains(line, []byte("<task-notification>")) {
			f.line(line[:len(line)-1])
		}
		if bytes.Contains(line, []byte(`"toolUseResult":{`)) && (bytes.Contains(line, []byte(`"backgroundTaskId":"`)) ||
			bytes.Contains(line, []byte(`"taskId":"`)) || bytes.Contains(line, []byte(`"async_launched"`))) {
			f.launch(line[:len(line)-1])
		}
	}
}

// launch reads a tool's result for the background task it started: a
// shell's (backgroundTaskId), a Monitor's (taskId) or a subagent's
// (agentId, launched to run on its own).
func (f *noticeFollow) launch(line []byte) {
	var l struct {
		Result struct {
			BackgroundTaskID string `json:"backgroundTaskId"`
			TaskID           string `json:"taskId"`
			AgentID          string `json:"agentId"`
			Status           string `json:"status"`
		} `json:"toolUseResult"`
	}
	if json.Unmarshal(line, &l) != nil {
		return
	}
	r := l.Result
	if f.started == nil {
		f.started = map[string]bool{}
	}
	for _, id := range []string{r.BackgroundTaskID, r.TaskID} {
		if id != "" {
			f.started[id] = true
		}
	}
	if r.AgentID != "" && r.Status == "async_launched" {
		f.started[r.AgentID] = true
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
		waiting := strings.Contains(n, noticeWaiting)
		// A task's last notice has its status (a shell's exit, a Monitor's
		// stream ending, a subagent done or killed); a Monitor that times
		// out or is cut off says so in an event.
		ended := !waiting && (strings.Contains(n, "<status>") ||
			strings.Contains(n, "<event>[Monitor expired") || strings.Contains(n, "<event>[Monitor stopped"))
		f.last[m[1]] = subNotice{at: l.Timestamp, waiting: waiting, ended: ended}
	}
}

// subagentRunning: a subagent at work, by its record (meta) and its parent's
// last word on it. Unfinished, it runs unless that word says it ended (it
// was stopped) and it hasn't written since. Finished, it runs only while
// that word says it's waiting on its own work, some of that work hasn't
// ended, the agent that got the word still runs (alive: since when; zero
// if it isn't: Claude Code ending ends its subagents), and so does its
// parent, when that's a subagent: one that
// finished with nothing left of its own has heard the last of its children.
func subagentRunning(waits *subagentWaits, session, id string, m subagentMeta, alive time.Time) bool {
	return subRunning(waits, session, id, m, alive, 0)
}

// subNoticeSlack: how long after its ending notice a subagent may still
// write (the notice follows its last line), and not have been resumed.
const subNoticeSlack = 5 * time.Second

func subRunning(waits *subagentWaits, session, id string, m subagentMeta, alive time.Time, depth int) bool {
	subs := filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents")
	parent := session
	if m.ParentAgentID != "" {
		if !validSubagentID(m.ParentAgentID) {
			return !m.Finished
		}
		parent = filepath.Join(subs, "agent-"+m.ParentAgentID+".jsonl")
	}
	if m.StoppedByUser {
		return resumedSinceStop(subs, id)
	}
	if !m.Finished {
		if waits == nil {
			return true
		}
		n := waits.lastNotice(parent, id)
		if n.at.IsZero() || n.waiting {
			return true
		}
		st, err := os.Stat(filepath.Join(subs, "agent-"+id+".jsonl"))
		return err == nil && st.ModTime().After(n.at.Add(subNoticeSlack))
	}
	if waits == nil || alive.IsZero() {
		return false
	}
	if n := waits.lastNotice(parent, id); !n.waiting || n.at.Before(alive) {
		return false
	}
	if waits.workEnded(filepath.Join(subs, "agent-"+id+".jsonl"), parent, session) {
		return false
	}
	if m.ParentAgentID == "" {
		return true
	}
	pm, ok := readSubagentMeta(waits, subs, m.ParentAgentID)
	return ok && depth < 8 && subRunning(waits, session, m.ParentAgentID, pm, alive, depth+1)
}

// resumedSinceStop: a subagent recorded as stopped by the person has
// written to its transcript since that record (it was resumed, and the
// record not yet rewritten).
func resumedSinceStop(subs, id string) bool {
	meta, err := os.Stat(filepath.Join(subs, "agent-"+id+".meta.json"))
	if err != nil {
		return false
	}
	st, err := os.Stat(filepath.Join(subs, "agent-"+id+".jsonl"))
	return err == nil && st.ModTime().After(meta.ModTime().Add(subNoticeSlack))
}

// readSubagentMeta reads a subagent's record (agent-<id>.meta.json).
func readSubagentMeta(waits *subagentWaits, subs, id string) (subagentMeta, bool) {
	return waits.meta(filepath.Join(subs, "agent-"+id+".meta.json"))
}

// metaEntry is a subagent's record as last read, and the file's size and
// time then.
type metaEntry struct {
	size int64
	mod  time.Time
	m    subagentMeta
	ok   bool
	// settled: the file's time was old enough when it was read (settled).
	settled bool
}

// dirNames is a folder's file names as last listed, and its time then.
type dirNames struct {
	mod     time.Time
	names   []string
	settled bool // as metaEntry's
}

// settled says whether a file last changed at mod can be told from a later
// change by its time alone: some filesystems' clocks tick every few
// milliseconds (ext4's), so a change in the same tick as the one read leaves
// the time as it was. A record read so soon after a change is read again
// next time.
func settled(mod time.Time) bool { return time.Since(mod) > time.Second }

// names lists a subagents folder's files, again only when the folder has
// changed (a file added, removed or renamed): opening a folder to list it
// costs far more than a stat. s may be nil (nothing kept).
func (s *subagentWaits) names(dir string) ([]string, error) {
	list := func() ([]string, error) {
		entries, err := os.ReadDir(dir)
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		return names, err
	}
	if s == nil {
		return list()
	}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	e, hit := s.dirs[dir]
	s.mu.Unlock()
	if hit && e.mod.Equal(st.ModTime()) && e.settled {
		return e.names, nil
	}
	names, err := list()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.dirs == nil || len(s.dirs) >= maxMetas {
		s.dirs = map[string]dirNames{}
	}
	s.dirs[dir] = dirNames{mod: st.ModTime(), names: names, settled: settled(st.ModTime())}
	s.mu.Unlock()
	return names, nil
}

// maxMetas bounds the records kept: a pane's sessions come and go.
const maxMetas = 4096

// maxFollowed bounds the transcripts followed for notices (lastNotice): a
// session's own, and each subagent's that started others.
const maxFollowed = 256

// meta reads a subagent's record at path, from what was last read while the
// file hasn't changed since: a session's are all read every poll, of every
// pane and agent view, and a long one has hundreds (a stat is far cheaper
// than an open). s may be nil (nothing kept).
func (s *subagentWaits) meta(path string) (subagentMeta, bool) {
	var m subagentMeta
	if s == nil {
		b, err := os.ReadFile(path)
		return m, err == nil && json.Unmarshal(b, &m) == nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return m, false
	}
	s.mu.Lock()
	e, hit := s.metas[path]
	s.mu.Unlock()
	if hit && e.size == st.Size() && e.mod.Equal(st.ModTime()) && e.settled {
		return e.m, e.ok
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return m, false
	}
	ok := json.Unmarshal(b, &m) == nil
	s.mu.Lock()
	if s.metas == nil || len(s.metas) >= maxMetas {
		s.metas = map[string]metaEntry{}
	}
	s.metas[path] = metaEntry{size: st.Size(), mod: st.ModTime(), m: m, ok: ok, settled: settled(st.ModTime())}
	s.mu.Unlock()
	return m, ok
}
