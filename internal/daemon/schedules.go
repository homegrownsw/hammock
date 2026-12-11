package daemon

// Scheduled tasks: the daemon starts an agent (Claude Code, Codex) with a
// prompt, or a command, on a schedule, each run a new tab in the
// schedule's Group, and keeps a record of how each run went. A run waiting
// on you goes to Needs You like any agent; one that waits too long is
// stopped. Runs missed while the computer slept catch up once, the same
// day (or within one interval, for cron).

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"google.golang.org/protobuf/proto"

	"github.com/homegrownsw/hammock/internal/agents"
	"github.com/homegrownsw/hammock/internal/client"
	"github.com/homegrownsw/hammock/internal/holder"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/schedtrig"
)

const (
	defaultKeepRuns = 7
	defaultGiveUp   = 240 // minutes
	maxRunRecords   = 30
	maxMissedNoted  = 3
	// lateAfter: a run started this long after it was due says it caught up.
	lateAfter = 2 * time.Minute
	// agentStartGrace: a run's agent not in its pane this long after it
	// started has failed to start (or, having worked, has gone).
	agentStartGrace = time.Minute
	// continuedNoWork: a run sent into a session whose agent isn't seen
	// working on it this long after has failed (its message never went in).
	continuedNoWork = 3 * time.Minute
)

// commandRun: r ran a command (not an agent), whatever the schedule's
// kind is now. Runs from before kinds were kept go by the schedule's.
func commandRun(s *pb.Schedule, r *pb.ScheduleRun) bool {
	return firstNonBlank(r.Kind, s.Kind) == "command"
}

// schedTick is how often schedules are checked (wall-clock times are
// compared, so a sleep in between is noticed on waking).
var schedTick = 15 * time.Second

// schedNow is the clock (tests replace it).
var schedNow = time.Now

// schedZone is the computer's time zone now, which schedules keep to
// (localzone.go; tests replace it).
var schedZone = localZone

// schedTime is the time now in the computer's zone now.
func schedTime() time.Time { return schedNow().In(schedZone()) }

// schedAwake: the computer is fully awake (tests replace it). A Mac
// asleep on battery wakes for seconds at a time to check mail and the
// network (a dark wake), and sleeps again under a run started then.
var schedAwake = fullyAwake

// schedState is the daemon's scheduled tasks. Guarded by d.mu.
type schedState struct {
	list    map[string]*pb.Schedule // this computer's
	sawWork map[string]bool         // run id → its agent has started working (so idle means done)
	sawProc map[string]bool         // run id → its agent's process has been seen in its pane
	// madeBy is the agent that made each schedule it made (with your
	// leave): that agent may run, pause and skip it without asking again
	// (schedulemsgs.go). Kept in the "schedule_makers" setting.
	madeBy map[string]schedMaker
	off    bool // Scheduled Tasks is turned off (Settings ▸ Tools): nothing runs
	// zone is the time zone next runs were worked out in (followZone).
	// Kept in the "schedule_zone" setting, for a change while it was off.
	zone *time.Location
	// Event triggers (schedtriggers.go):
	trig      map[string]*trigState    // trigger id → what it's seen
	hooks     map[string]string        // webhook trigger id → its secret
	lastEvent map[string]time.Time     // schedule id → when an event last started a run
	pending   map[string][]*schedEvent // schedule id → events waiting for its next run (kept: "schedule_pending")
	cal       calState                 // the Mac app's calendars (schedcalendar.go)
	ready     bool                     // the daemon's state is all in: events may start runs
	ghWake    chan struct{}            // look at GitHub now (schedgithub.go)
	filesWake chan struct{}            // look at files now (schedfiles.go)
	checkWake chan struct{}            // see which command checks are due now (schedcheck.go)
	checking  map[string]bool          // command check trigger id → one of its checks is running
	// checksWoke is when the computer last woke, or was last seen not
	// fully awake: command and URL checks wait checkWakeGrace after it.
	checksWoke time.Time
	mac        macState // what's known of this Mac (macwatch.go)
	// checkSaved is when each trigger's last look was last saved and sent
	// (a trigger that looks often is saved for that only now and then:
	// noteChecked).
	checkSaved map[string]int64
	workHours  workHours // the config file's working-hours (schedcalendar.go)
	// Sessions continued (schedcontinue.go): each queued run's message,
	// kept ("schedule_queued") until it's sent, and the runs being typed in.
	queued  map[string]string
	sending map[string]bool
}

// schedMaker is the agent that made a schedule: its pane, and which agent
// was running there (agentIdentity), so a later one in the same pane
// doesn't inherit it.
type schedMaker struct {
	Pane    string `json:"pane"`
	Proc    string `json:"proc,omitempty"`
	Session string `json:"session,omitempty"`
}

func (d *Daemon) loadSchedules() {
	d.sched = schedState{list: map[string]*pb.Schedule{}, sawWork: map[string]bool{}, sawProc: map[string]bool{}, madeBy: map[string]schedMaker{},
		queued: map[string]string{}, sending: map[string]bool{}}
	if json.Unmarshal([]byte(d.store.Setting("schedule_makers")), &d.sched.madeBy) != nil {
		d.sched.madeBy = map[string]schedMaker{} // (an earlier build's, by pane alone: they ask again)
	}
	if json.Unmarshal([]byte(d.store.Setting("schedule_queued")), &d.sched.queued) != nil || d.sched.queued == nil {
		d.sched.queued = map[string]string{}
	}
	if name := d.store.Setting("schedule_zone"); name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			d.sched.zone = loc // the first check follows a change since
		}
	}
	recs, err := d.store.Records("schedule")
	if err != nil {
		d.log.Error("load schedules", "err", err)
		return
	}
	for id, data := range recs {
		s := &pb.Schedule{}
		if err := proto.Unmarshal(data, s); err != nil {
			d.log.Warn("bad schedule record", "id", id, "err", err)
			continue
		}
		d.sched.list[id] = s
		for _, r := range s.Runs {
			if runActive(r) {
				d.sched.sawWork[r.Id] = true // it was under way before the restart
			}
		}
	}
	for _, s := range d.sched.list {
		s.ComputerId = d.id.me.UserId
		// A next run already set stays, even if it's past: the first check
		// then catches it up, or notes it missed (the computer was off).
		if s.NextRunUnixMs == 0 {
			d.scheduleNext(s, schedTime())
		}
	}
}

// runSchedules checks schedules until the daemon stops.
func (d *Daemon) runSchedules() {
	t := time.NewTicker(schedTick)
	defer t.Stop()
	for {
		on := toolOn("schedules") // the config file: read outside d.mu
		wh := configWorkHours()
		d.mu.Lock()
		d.sched.off = !on
		d.sched.workHours = wh
		d.sched.ready = true // (restored by now)
		d.checkSchedules(schedTime())
		d.mu.Unlock()
		select {
		case <-d.done:
			return
		case <-t.C:
		}
	}
}

// checkSchedules starts what's due and follows the runs under way.
// Callers hold d.mu.
func (d *Daemon) checkSchedules(now time.Time) {
	if d.stopped {
		return
	}
	now = now.In(schedZone())
	d.followZone(now)
	// In a dark wake what's due waits for the computer to wake properly
	// (it catches up then, as after any sleep).
	awake := schedAwake()
	if awake {
		d.firePending(now)
		d.checkCalendar(now)
	}
	for _, s := range d.sched.list {
		changed := d.followRuns(s, now)
		if d.refreshScheduleGroup(s) {
			changed = true
		}
		// Runs waiting to go into a session: given up on, or sent.
		if d.followQueued(s, now, awake && !d.sched.off) {
			changed = true
		}
		switch {
		case d.sched.off:
			// Turned off in Settings ▸ Tools: nothing starts, and nothing
			// counts as missed; it runs on from its next time once back on.
			// Runs under way finish.
			if s.NextRunUnixMs != 0 && now.UnixMilli() >= s.NextRunUnixMs {
				d.scheduleNext(s, now)
				changed = true
			}
		case awake && d.dueSchedule(s, now):
			changed = true
		}
		if changed {
			d.saveSchedule(s)
		}
	}
}

// ---------- when ----------

// whenSpec says when a schedule is next due after a time (zero: never).
type whenSpec interface{ next(time.Time) time.Time }

// onceSpec is a one-off run's time.
type onceSpec time.Time

func (o onceSpec) next(t time.Time) time.Time {
	if at := time.Time(o); at.After(t) {
		return at.In(t.Location())
	}
	return time.Time{}
}

// neverSpec: a schedule that runs only on its events.
type neverSpec struct{}

func (neverSpec) next(time.Time) time.Time { return time.Time{} }

func scheduleSpec(s *pb.Schedule) (whenSpec, error) {
	switch s.Timing {
	case pb.Schedule_TIMING_ONCE:
		return onceSpec(time.UnixMilli(s.OnceUnixMs)), nil
	case pb.Schedule_TIMING_EVENTS:
		return neverSpec{}, nil
	}
	if strings.TrimSpace(s.Cron) != "" {
		return parseCron(s.Cron)
	}
	return weekdaySpec(s.Weekdays, s.MinuteOfDay), nil
}

// scheduleNext sets when s next runs, after t. Callers hold d.mu.
func (d *Daemon) scheduleNext(s *pb.Schedule, t time.Time) {
	s.NextRunUnixMs = 0
	if s.Paused {
		return
	}
	spec, err := scheduleSpec(s)
	if err != nil {
		s.Error = err.Error()
		return
	}
	if n := spec.next(t.In(schedZone())); !n.IsZero() {
		s.NextRunUnixMs = n.UnixMilli()
	}
}

// followZone notices the computer's time zone changing (you've travelled)
// and moves each schedule's next run to its time in the new zone, telling
// the apps. Where the clock jumped forward, a time it skipped is due now,
// once, and catches up as after a sleep (the same day; within one interval
// for cron). Where it went back, a time already run waits for the next
// (a daily task runs once a day by the clock); nothing runs twice within
// one interval. Callers hold d.mu.
func (d *Daemon) followZone(now time.Time) {
	old, loc := d.sched.zone, now.Location()
	if old == loc {
		return
	}
	d.sched.zone = loc
	if old != nil && old.String() == loc.String() {
		return // the same zone, loaded again
	}
	d.persist(d.store.SetSetting("schedule_zone", loc.String()))
	if old == nil {
		return // the first time: next runs were worked out in it
	}
	d.log.Info("time zone changed", "from", old.String(), "to", loc.String())
	_, was := now.In(old).Zone()
	_, is := now.Zone()
	jump := time.Duration(is-was) * time.Second
	for _, s := range d.sched.list {
		// A run already due is left to dueSchedule, which works out the
		// rest in the new zone.
		if s.Paused || s.NextRunUnixMs == 0 || s.NextRunUnixMs <= now.UnixMilli() || s.Timing != pb.Schedule_TIMING_REPEAT {
			continue // (a one-off's time is a moment, wherever you are)
		}
		spec, err := scheduleSpec(s)
		if err != nil {
			continue
		}
		// From the clock as it read before the change (the times jumped
		// over, if it jumped forward), but never back to a time already
		// run, skipped or missed.
		from := now
		if jump > 0 {
			from = now.Add(-jump)
		}
		var last time.Time // the latest due time run, skipped or missed
		for _, r := range s.Runs {
			if r.DueUnixMs != 0 && (last.IsZero() || r.DueUnixMs > last.UnixMilli()) {
				last = time.UnixMilli(r.DueUnixMs)
			}
		}
		if !last.IsZero() && last.After(from) {
			from = last.In(loc)
		}
		n := spec.next(from)
		// Going west the clock goes back: a time it reads again that's
		// already had its run (08:30 in London, then 08:30 in New York
		// the same day) waits for the next. Only within one interval of
		// the last run, so an hourly one doesn't wait hours.
		if !last.IsZero() {
			if after := spec.next(last.In(old)); !after.IsZero() {
				for every := after.Sub(last); !n.IsZero() && n.Sub(last) < every && !wallClock(n).After(wallClock(last.In(old))); {
					n = spec.next(n)
				}
			}
		}
		// Of the times jumped over, only the latest catches up: the rest
		// weren't missed while asleep.
		for !n.IsZero() && !n.After(now) {
			after := spec.next(n)
			if after.IsZero() || after.After(now) {
				break
			}
			n = after
		}
		next := int64(0)
		if !n.IsZero() {
			next = n.UnixMilli()
		}
		if next == s.NextRunUnixMs {
			continue
		}
		if s.SkipUntilUnixMs == s.NextRunUnixMs+1 { // skipping the next run: still the next
			s.SkipUntilUnixMs = next + 1
		}
		s.NextRunUnixMs = next
		d.saveSchedule(s)
	}
}

// wallClock is t as its clock reads (its date and time, in no zone), to
// compare times in two zones as their clocks read.
func wallClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// catchUpOK: a run due at due may still start at now. A daily (weekday)
// schedule catches up the same day; a cron one within one interval.
func catchUpOK(s *pb.Schedule, due, now time.Time) bool {
	if strings.TrimSpace(s.Cron) == "" {
		y1, m1, d1 := due.Date()
		y2, m2, d2 := now.Date()
		return y1 == y2 && m1 == m2 && d1 == d2
	}
	spec, err := parseCron(s.Cron)
	if err != nil {
		return false
	}
	n := spec.next(due)
	return n.IsZero() || now.Before(n)
}

// dueSchedule starts s if it's due (or notes runs missed while asleep).
// Callers hold d.mu.
func (d *Daemon) dueSchedule(s *pb.Schedule, now time.Time) bool {
	if s.Paused || s.NextRunUnixMs == 0 || now.UnixMilli() < s.NextRunUnixMs {
		return false
	}
	spec, err := scheduleSpec(s)
	if err != nil {
		s.Error, s.NextRunUnixMs = err.Error(), 0
		return true
	}
	// Every time it was due up to now: the latest may run, the rest were missed.
	var dues []time.Time
	for t := time.UnixMilli(s.NextRunUnixMs).In(now.Location()); !t.IsZero() && !t.After(now) && len(dues) < 10000; t = spec.next(t) {
		dues = append(dues, t)
	}
	if len(dues) == 0 {
		d.scheduleNext(s, now)
		return true
	}
	latest := dues[len(dues)-1]
	missed := dues[:len(dues)-1]
	if len(missed) > maxMissedNoted {
		missed = missed[len(missed)-maxMissedNoted:]
	}
	for _, t := range missed {
		d.noteRun(s, &pb.ScheduleRun{Id: newID("sr"), DueUnixMs: t.UnixMilli(), Status: pb.ScheduleRun_STATUS_MISSED, Note: "The computer was asleep or off"})
	}
	switch {
	case latest.UnixMilli() < s.SkipUntilUnixMs:
		d.noteRun(s, &pb.ScheduleRun{Id: newID("sr"), DueUnixMs: latest.UnixMilli(), Status: pb.ScheduleRun_STATUS_SKIPPED, Note: "Skipped by you"})
	case !catchUpOK(s, latest, now):
		d.noteRun(s, &pb.ScheduleRun{Id: newID("sr"), DueUnixMs: latest.UnixMilli(), Status: pb.ScheduleRun_STATUS_MISSED, Note: "The computer was asleep or off"})
	default:
		if _, err := d.startRun(s, latest, false); err != nil {
			d.log.Warn("scheduled run", "schedule", s.Id, "err", err)
		}
	}
	if s.SkipUntilUnixMs != 0 && s.SkipUntilUnixMs <= now.UnixMilli() {
		s.SkipUntilUnixMs = 0
	}
	d.scheduleNext(s, now)
	return true
}

// ---------- running ----------

func runActive(r *pb.ScheduleRun) bool {
	return r.Status == pb.ScheduleRun_STATUS_RUNNING || r.Status == pb.ScheduleRun_STATUS_WAITING
}

// noteRun adds a run record, newest first, keeping the last maxRunRecords.
// Callers hold d.mu.
func (d *Daemon) noteRun(s *pb.Schedule, r *pb.ScheduleRun) {
	s.Runs = append([]*pb.ScheduleRun{r}, s.Runs...)
	// The oldest go first, but never one under way (it's still followed),
	// or waiting to be sent.
	for i := len(s.Runs) - 1; i >= 0 && len(s.Runs) > maxRunRecords; i-- {
		if !runActive(s.Runs[i]) && s.Runs[i].Status != pb.ScheduleRun_STATUS_QUEUED {
			s.Runs = slices.Delete(s.Runs, i, i+1)
		}
	}
}

// startRun opens a run of s in a new tab of its Group (made again if it's
// been closed). due is when it was due (zero: Run Now). Callers hold d.mu.
func (d *Daemon) startRun(s *pb.Schedule, due time.Time, manual bool) (*pb.ScheduleRun, error) {
	return d.startRunFor(s, due, manual, nil)
}

// startRunFor is startRun, for events (none: its time, or Run Now): they
// go into the run's prompt or environment, and the run says what started
// it. Callers hold d.mu.
func (d *Daemon) startRunFor(s *pb.Schedule, due time.Time, manual bool, evs []*schedEvent) (*pb.ScheduleRun, error) {
	now := schedTime()
	r := &pb.ScheduleRun{Id: newID("sr"), StartedUnixMs: now.UnixMilli(), Manual: manual, Kind: s.Kind}
	if len(evs) > 0 {
		r.Trigger = eventsSummary(evs)
	}
	if !due.IsZero() {
		r.DueUnixMs = due.UnixMilli()
		r.CatchUp = now.Sub(due) > lateAfter
	}
	// Only If: a run it starts by itself is skipped unless they all hold.
	if !manual && len(s.OnlyIf) > 0 {
		if why := d.onlyIfWhy(s, now); why != "" {
			r.Status, r.Note, r.StartedUnixMs = pb.ScheduleRun_STATUS_SKIPPED, why, 0
			d.noteRun(s, r)
			if len(evs) > 0 {
				d.noteHeld(s, evs, "its run was skipped ("+why+")")
			}
			d.audit("schedule:"+s.Id, "schedule-skip", s.Id, s.Name+": "+why)
			return r, nil
		}
	}
	if continued(s) {
		return d.startContinued(s, r, manual, evs), nil
	}
	var active []*pb.ScheduleRun
	for _, x := range s.Runs {
		if runActive(x) {
			active = append(active, x)
		}
	}
	if len(active) > 0 {
		switch s.Overlap {
		case pb.Schedule_OVERLAP_SKIP:
			if !manual {
				r.Status, r.Note, r.StartedUnixMs = pb.ScheduleRun_STATUS_SKIPPED, "The last run was still going", 0
				d.noteRun(s, r)
				d.audit("schedule:"+s.Id, "schedule-skip", s.Id, s.Name+": the last run was still going")
				return r, nil
			}
		case pb.Schedule_OVERLAP_STOP_PREVIOUS:
			for _, x := range active {
				d.stopRun(s, x, pb.ScheduleRun_STATUS_STOPPED, "Stopped for a newer run")
			}
		}
	}
	fail := func(err error) (*pb.ScheduleRun, error) {
		s.Error = err.Error()
		r.Status, r.Note, r.EndedUnixMs = pb.ScheduleRun_STATUS_FAILED, err.Error(), now.UnixMilli()
		d.noteRun(s, r)
		d.notifyRun(s, r)
		return r, err
	}
	cwd := filepath.Clean(expandHome(s.Cwd))
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return fail(fmt.Errorf("there's no folder %s", s.Cwd))
	}
	spec := &pb.PaneSpec{Cwd: cwd}
	var typed, later string // later: a first message typed once it's at its prompt
	if s.Kind == "command" {
		spec.Command = []string{loginShell(), "-l", "-c", s.Prompt}
		if len(evs) > 0 {
			spec.Env = eventEnv(evs)
		}
	} else if a := agents.Get(s.Kind); a != nil && a.Schedulable {
		run := s
		if len(evs) > 0 {
			run = proto.CloneOf(s)
			run.Prompt = eventPrompt(s.Prompt, evs)
		}
		typed, later = startCommand(a, run.Prompt, run)
	} else {
		return fail(fmt.Errorf("unknown kind %q", s.Kind))
	}
	p, err := d.openRunTab(s, r, now, spec, typed)
	if err != nil {
		return fail(err)
	}
	d.noteRun(s, r)
	d.audit("schedule:"+s.Id, "schedule-run", r.TabId, s.Name)
	d.closeOldRuns(s)
	d.typeFirstPrompt(p, later, nil)
	return r, nil
}

// openRunTab opens r's tab in s's Group (made again if it's been closed),
// running spec, or the agent's command line typed, and marks it r's (the
// schedule's, with r under way in it). Callers hold d.mu.
func (d *Daemon) openRunTab(s *pb.Schedule, r *pb.ScheduleRun, now time.Time, spec *pb.PaneSpec, typed string) (*pane, error) {
	g := d.groups[s.GroupId]
	var back *pb.ClosedGroup // closed since, and remembered (closedgroups.go)
	if g == nil {
		if back = d.closedGroups[s.GroupId]; back != nil {
			g = d.bringBackGroup(back) // as it was, with its id
		}
	}
	made := g == nil
	if made {
		// Closed since, and forgotten: made again, as it was named.
		g = d.createGroupQuiet(s.GroupName)
		delete(d.freshGroups, g.Id) // not one you made
		g.Icon, g.Folder = s.GroupIcon, spec.Cwd
		d.persist(d.store.PutGroup(g))
		s.GroupId = g.Id
	}
	if typed != "" {
		// Started as the pane's command (as a resumed agent is), not typed
		// into its shell (agentShellCommand: a long tool list would be cut
		// at the line buffer's 1024 bytes). A shell stays once it exits.
		spec.Command = agentShellCommand(typed)
	}
	t, err := d.createTab(g.Id, runTabName(s, now), spec, "", "")
	if err != nil {
		if made {
			d.dropQuietGroup(g.Id)
			s.GroupId = ""
		}
		if back != nil {
			d.putBackClosedGroup(back)
		}
		return nil, err
	}
	p := d.panes[t.FocusedPaneId]
	if p == nil {
		return nil, errors.New("the run's tab has no pane")
	}
	s.Error = ""
	r.Status, r.TabId, r.PaneId = pb.ScheduleRun_STATUS_RUNNING, t.Id, p.id
	p.mu.Lock()
	p.info.ScheduleId, p.info.ScheduleRunId = s.Id, r.Id
	if typed != "" {
		p.info.Agent = &pb.Agent{Harness: s.Kind, State: pb.AgentState_AGENT_STATE_STARTING, StateSinceUnixMs: now.UnixMilli(), Heuristic: true}
	}
	p.mu.Unlock()
	d.persist(d.store.PutPane(p.snapshotInfo()))
	d.paneChanged(p)
	return p, nil
}

// runTabName names a run's tab: the schedule and when it started.
func runTabName(s *pb.Schedule, t time.Time) string {
	name := firstNonBlank(s.Name, "Automation")
	return name + " · " + t.Format("Mon 15:04")
}

// stopRun ends a run under way: Esc to an agent, ^C to a command. Its
// pane stays. A run in a tab of yours (borrowed) is only marked: the
// agent there is yours. Callers hold d.mu.
func (d *Daemon) stopRun(s *pb.Schedule, r *pb.ScheduleRun, status pb.ScheduleRun_Status, note string) {
	if r.Status == pb.ScheduleRun_STATUS_QUEUED {
		d.dropQueued(r)
	} else if p := d.panes[r.PaneId]; p != nil && !r.Borrowed {
		key := "\x1b"
		if commandRun(s, r) {
			key = "\x03"
		}
		p.mu.Lock()
		p.postLocked(func(hc *holder.Client) { _ = hc.Input([]byte(key)) })
		p.mu.Unlock()
		u := &pb.StateUpdate{}
		d.clearAttentionForPane(p.id, u)
		if len(u.ClearedAttentionIds) > 0 {
			d.publish(u)
		}
	}
	r.Status, r.Note, r.EndedUnixMs, r.WaitingSinceUnixMs = status, note, schedNow().UnixMilli(), 0
	delete(d.sched.sawWork, r.Id)
	d.notifyRun(s, r)
}

// followRuns brings s's runs under way up to date with their panes.
// Callers hold d.mu.
func (d *Daemon) followRuns(s *pb.Schedule, now time.Time) bool {
	changed := false
	for _, r := range s.Runs {
		if r.TabId != "" && !r.TabClosed && d.tabs[r.TabId] == nil {
			r.TabClosed, changed = true, true
		}
		if !runActive(r) {
			continue
		}
		if d.followRun(s, r, now) {
			changed = true
		}
	}
	return changed
}

// followRun updates one run from its pane. Callers hold d.mu.
func (d *Daemon) followRun(s *pb.Schedule, r *pb.ScheduleRun, now time.Time) bool {
	p := d.panes[r.PaneId]
	if p == nil {
		r.Status, r.Note, r.EndedUnixMs = pb.ScheduleRun_STATUS_STOPPED, "Its tab was closed", now.UnixMilli()
		delete(d.sched.sawWork, r.Id)
		return true
	}
	info := p.snapshotInfo()
	if commandRun(s, r) {
		return false // its exit says how it went (scheduleCommandExited)
	}
	if info.Exited {
		return d.endRun(s, r, pb.ScheduleRun_STATUS_FAILED, "Its shell exited")
	}
	a := info.Agent
	if a == nil {
		// No agent in the pane: it never started (not installed, or it
		// exited at once), or it's gone without saying so (no hooks).
		if now.Sub(time.UnixMilli(r.StartedUnixMs)) < agentStartGrace {
			return false
		}
		if d.sched.sawWork[r.Id] {
			return d.endRun(s, r, pb.ScheduleRun_STATUS_READY, "The agent exited")
		}
		return d.endRun(s, r, pb.ScheduleRun_STATUS_FAILED, "The agent didn't start: is "+firstNonBlank(r.Kind, s.Kind)+" installed, and does it start in "+s.Cwd+"?")
	}
	if a.SessionId != "" && r.SessionId != a.SessionId {
		r.SessionId = a.SessionId
		d.followSession(s, p)
	}
	// Its process gone (crashed, killed) with no hook to say so: ended.
	p.mu.Lock()
	pid := p.pid
	p.mu.Unlock()
	if slices.Contains(info.Processes, firstNonBlank(r.Kind, s.Kind)) || pid != 0 && findAgent(pid) == firstNonBlank(r.Kind, s.Kind) {
		d.sched.sawProc[r.Id] = true
	} else if d.sched.sawProc[r.Id] {
		delete(d.sched.sawProc, r.Id)
		if d.sched.sawWork[r.Id] {
			return d.endRun(s, r, pb.ScheduleRun_STATUS_READY, firstNonBlank(a.Summary, "The agent exited"))
		}
		return d.endRun(s, r, pb.ScheduleRun_STATUS_FAILED, "The agent exited before it started")
	}
	switch a.State {
	case pb.AgentState_AGENT_STATE_WORKING:
		d.sched.sawWork[r.Id] = true
		if r.Status != pb.ScheduleRun_STATUS_RUNNING {
			r.Status, r.WaitingSinceUnixMs = pb.ScheduleRun_STATUS_RUNNING, 0
			return true
		}
	case pb.AgentState_AGENT_STATE_NEEDS_INPUT:
		d.sched.sawWork[r.Id] = true
		if r.Status != pb.ScheduleRun_STATUS_WAITING {
			r.Status, r.WaitingSinceUnixMs = pb.ScheduleRun_STATUS_WAITING, now.UnixMilli()
			return true
		}
		giveUp := time.Duration(cmpOrInt(s.GiveUpMinutes, defaultGiveUp)) * time.Minute
		if now.Sub(time.UnixMilli(r.WaitingSinceUnixMs)) >= giveUp {
			if r.Continued {
				// A session carried on: the run is only marked. The agent
				// still asks, in a session that goes on after the run.
				d.endRun(s, r, pb.ScheduleRun_STATUS_GAVE_UP, "Gave up after waiting "+humanMinutes(giveUp)+" for you")
				return true
			}
			d.stopRun(s, r, pb.ScheduleRun_STATUS_GAVE_UP, "Gave up after waiting "+humanMinutes(giveUp)+" for you")
			d.audit("schedule:"+s.Id, "schedule-gave-up", r.TabId, s.Name)
			return true
		}
	case pb.AgentState_AGENT_STATE_IDLE:
		if !d.sched.sawWork[r.Id] && r.Continued && !d.sched.sending[r.Id] && now.Sub(time.UnixMilli(r.StartedUnixMs)) >= continuedNoWork {
			// Its message went in, but the agent never took it up (it
			// wasn't at its prompt, or the paste was lost): not under way,
			// so later runs, and your own next turn, aren't taken for it.
			return d.endRun(s, r, pb.ScheduleRun_STATUS_FAILED, "Its message never went into the session")
		}
		if !d.sched.sawWork[r.Id] || a.Subagents > 0 || a.RunningCommand {
			return false
		}
		return d.endRun(s, r, pb.ScheduleRun_STATUS_READY, a.Summary)
	case pb.AgentState_AGENT_STATE_ERRORED:
		if p.waitingOnLimit() {
			return false // it carries on once its usage limit resets (limitresume.go)
		}
		return d.endRun(s, r, pb.ScheduleRun_STATUS_FAILED, firstNonBlank(a.Summary, "The agent hit an error"))
	case pb.AgentState_AGENT_STATE_EXITED:
		if d.sched.sawWork[r.Id] {
			return d.endRun(s, r, pb.ScheduleRun_STATUS_READY, a.Summary)
		}
		return d.endRun(s, r, pb.ScheduleRun_STATUS_FAILED, "The agent exited before it started")
	}
	return false
}

// endRun finishes a run and tells you, as the schedule says. Callers hold d.mu.
func (d *Daemon) endRun(s *pb.Schedule, r *pb.ScheduleRun, status pb.ScheduleRun_Status, note string) bool {
	r.Status, r.Note, r.EndedUnixMs, r.WaitingSinceUnixMs = status, firstLine(note), schedNow().UnixMilli(), 0
	delete(d.sched.sawWork, r.Id)
	delete(d.sched.sawProc, r.Id)
	d.notifyRun(s, r)
	d.closeOldRuns(s)
	return true
}

// scheduleTurnDone notes that a run's agent finished a turn (so idle now
// means done, even if it was never seen working). Callers hold d.mu.
func (d *Daemon) scheduleTurnDone(p *pane) {
	if _, r := d.paneRun(p); r != nil {
		d.sched.sawWork[r.Id] = true // (not for one ended: nothing would clear it)
	}
}

// paneRun is the run under way in p: the one it's marked with (a run's own
// tab), else one sent into it as a tab of yours (borrowed). Callers hold d.mu.
func (d *Daemon) paneRun(p *pane) (*pb.Schedule, *pb.ScheduleRun) {
	info := p.snapshotInfo()
	if s := d.sched.list[info.ScheduleId]; s != nil {
		for _, r := range s.Runs {
			if r.Id == info.ScheduleRunId && runActive(r) {
				return s, r
			}
		}
	}
	for _, s := range d.sched.list {
		for _, r := range s.Runs {
			if r.Borrowed && r.PaneId == p.id && runActive(r) {
				return s, r
			}
		}
	}
	return nil, nil
}

// scheduleAgentChanged follows a run's agent as soon as its state changes
// (not at the next tick), and a session runs go into to a new one in its
// tab; a run waiting for that agent goes in as soon as it's free. Callers
// hold d.mu.
func (d *Daemon) scheduleAgentChanged(p *pane) {
	for _, s := range d.sched.list {
		if continued(s) {
			d.followSession(s, p)
		}
	}
	s, r := d.paneRun(p)
	if s != nil && d.followRun(s, r, schedTime()) {
		d.saveSchedule(s)
	}
	for _, s := range d.sched.list {
		if continued(s) && slices.ContainsFunc(s.Runs, func(r *pb.ScheduleRun) bool { return r.Status == pb.ScheduleRun_STATUS_QUEUED }) {
			if d.followQueued(s, schedTime(), schedAwake() && !d.sched.off) {
				d.saveSchedule(s)
			}
		}
	}
}

// scheduleCommandExited records how a command run went, and says whether
// its pane stays open. Callers hold d.mu.
func (d *Daemon) scheduleCommandExited(p *pane, status int32) (keepOpen bool) {
	info := p.snapshotInfo()
	s := d.sched.list[info.ScheduleId]
	if s == nil {
		return false
	}
	for _, r := range s.Runs {
		if r.Id != info.ScheduleRunId {
			continue
		}
		if !commandRun(s, r) {
			return false
		}
		r.ExitCode = status
		if runActive(r) {
			if status == 0 {
				d.endRun(s, r, pb.ScheduleRun_STATUS_READY, "")
			} else {
				d.endRun(s, r, pb.ScheduleRun_STATUS_FAILED, fmt.Sprintf("Exited with status %d", status))
			}
		}
		d.saveSchedule(s)
		return status != 0 || !s.CloseOnSuccess
	}
	return false
}

// agentAsking: p's agent is waiting on your answer (a permission prompt,
// a question), so what you type next answers it.
func agentAsking(p *pane) bool {
	a := p.snapshotInfo().Agent
	return a != nil && a.State == pb.AgentState_AGENT_STATE_NEEDS_INPUT
}

// keepRun marks a run you've typed into: its tab stays when newer runs
// come. Answering its agent's question (asking: it was asking when you
// pressed Return) is the run going on, not you taking it over, so it
// still closes as usual. Callers hold d.mu.
func (d *Daemon) keepRun(p *pane, asking bool) {
	if asking {
		return
	}
	tab := p.tabID()
	for _, s := range d.sched.list {
		for _, r := range s.Runs {
			if r.TabId == tab && !r.TabClosed && !r.Borrowed { // (a tab of yours stays anyway)
				if !r.Kept {
					r.Kept = true
					d.saveSchedule(s)
				}
				return
			}
		}
	}
}

// runOwnsTab: the run's tab holds only the run's pane and panes it opened
// (hmk show), and is still in the schedule's Group: closing it closes
// nothing of yours. Callers hold d.mu.
func (d *Daemon) runOwnsTab(s *pb.Schedule, r *pb.ScheduleRun) bool {
	t := d.tabs[r.TabId]
	if t == nil || t.GroupId != s.GroupId {
		return false
	}
	for _, id := range tabPanes(t) {
		if id == r.PaneId {
			continue
		}
		if p := d.panes[id]; p == nil || p.snapshotInfo().CreatedByPaneId != r.PaneId {
			return false
		}
	}
	return true
}

// closeOldRuns closes run tabs beyond keep_runs (oldest first), leaving
// runs under way and ones you've typed into. Callers hold d.mu.
func (d *Daemon) closeOldRuns(s *pb.Schedule) {
	if continued(s) {
		return // its runs share the session's tab: nothing to close
	}
	keep := int(cmpOrInt(s.KeepRuns, defaultKeepRuns))
	n := 0
	for _, r := range s.Runs {
		if r.TabId == "" || r.TabClosed || r.Kept || r.Borrowed {
			continue
		}
		if d.tabs[r.TabId] == nil {
			r.TabClosed = true
			continue
		}
		n++
		if n > keep && !runActive(r) && d.runOwnsTab(s, r) {
			_ = d.closeTab(r.TabId)
			r.TabClosed = true
		}
	}
}

// refreshScheduleGroup keeps the Group's name and emoji, to bring it back
// with. Callers hold d.mu.
func (d *Daemon) refreshScheduleGroup(s *pb.Schedule) bool {
	g := d.groups[s.GroupId]
	if g == nil || g.Name == s.GroupName && g.Icon == s.GroupIcon {
		return false
	}
	s.GroupName, s.GroupIcon = g.Name, g.Icon
	return true
}

// notifyRun tells away phones how a run went, as the schedule says (the
// Mac and iPhone apps notify from the run's status themselves).
// Callers hold d.mu.
func (d *Daemon) notifyRun(s *pb.Schedule, r *pb.ScheduleRun) {
	ready := r.Status == pb.ScheduleRun_STATUS_READY
	problem := r.Status == pb.ScheduleRun_STATUS_FAILED || r.Status == pb.ScheduleRun_STATUS_GAVE_UP
	if !ready && !problem || !scheduleNotifies(s, ready) {
		return
	}
	body := r.Note
	switch r.Status {
	case pb.ScheduleRun_STATUS_READY:
		body = firstNonBlank(body, "Ready")
	case pb.ScheduleRun_STATUS_FAILED:
		body = "Failed: " + firstNonBlank(body, "see its tab")
	case pb.ScheduleRun_STATUS_GAVE_UP:
		body = firstNonBlank(body, "Gave up waiting for you")
	}
	sub := ""
	if g := d.groups[s.GroupId]; g != nil {
		sub = strings.TrimSpace(g.Icon + " " + groupLabel(g))
	}
	event := "finished"
	if problem {
		event = "errored"
	}
	d.push(event, r.Id, pushNote{Title: firstNonBlank(s.Name, "Automation"), Subtitle: sub, Body: body, Pane: r.PaneId}, nil)
}

// scheduleNotifies: s wants a notification for a run that's ready (or,
// with ready false, one that went wrong).
func scheduleNotifies(s *pb.Schedule, ready bool) bool {
	switch s.Notify {
	case pb.Schedule_NOTIFY_READY:
		return true
	case pb.Schedule_NOTIFY_PROBLEMS:
		return !ready
	case pb.Schedule_NOTIFY_NEVER:
		return false
	}
	return !ready || s.Kind != "command" // by kind: agents when ready, commands only about problems
}

// ---------- changing them ----------

// saveSchedule persists s and tells clients. Callers hold d.mu.
func (d *Daemon) saveSchedule(s *pb.Schedule) {
	if d.sched.checkSaved == nil {
		d.sched.checkSaved = map[string]int64{}
	}
	for _, t := range s.Events {
		if t.CheckedUnixMs > 0 {
			d.sched.checkSaved[t.Id] = t.CheckedUnixMs // (what's sent now has it)
		}
	}
	d.persist(d.store.PutRecord("schedule", s.Id, s))
	d.publish(&pb.StateUpdate{Schedules: []*pb.Schedule{proto.CloneOf(s)}})
}

// cleanSchedule checks a schedule as sent and fills in what's left out.
// Callers hold d.mu.
func (d *Daemon) cleanSchedule(in *pb.Schedule) (*pb.Schedule, error) {
	s := proto.CloneOf(in)
	s.Kind = strings.ToLower(strings.TrimSpace(s.Kind))
	if s.Kind == "" {
		s.Kind = "claude"
	}
	if a := agents.Get(s.Kind); s.Kind != "command" && (a == nil || !a.Schedulable) {
		return nil, fmt.Errorf("a schedule runs an agent (%s) or a command, not %q", strings.Join(schedulableKinds(), ", "), s.Kind)
	}
	s.Prompt = strings.TrimSpace(s.Prompt)
	// An agent's prompt is typed into the tab's shell: a control character
	// there (^C, ^U, Esc, a tab) would act on the line, not be part of it.
	if s.Kind != "command" && strings.ContainsFunc(s.Prompt, func(r rune) bool { return r != '\n' && (r < 0x20 || r == 0x7f) }) {
		return nil, errors.New("the prompt can't contain control characters")
	}
	if strings.ContainsFunc(s.Prompt+s.Name, bidiControl) {
		return nil, errors.New("the prompt and name can't contain characters that reorder text")
	}
	if strings.ContainsRune(s.Prompt, 0) {
		return nil, errors.New("the command can't contain a NUL")
	}
	if s.Prompt == "" {
		if s.Kind == "command" {
			return nil, errors.New("give the command to run")
		}
		return nil, errors.New("give the agent a prompt")
	}
	cwd := filepath.Clean(expandHome(strings.TrimSpace(s.Cwd)))
	if !filepath.IsAbs(cwd) {
		return nil, errors.New("the folder must be an absolute path")
	}
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("there's no folder %s", cwd)
	}
	s.Cwd = cwd
	s.Name = oneLine(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s.Name), 80)
	if s.Name == "" {
		s.Name = oneLine(s.Prompt, 40)
	}
	s.Cron = strings.TrimSpace(s.Cron)
	if s.Cron != "" {
		if _, err := parseCron(s.Cron); err != nil {
			return nil, err
		}
	}
	if s.MinuteOfDay < 0 || s.MinuteOfDay >= 24*60 {
		return nil, errors.New("the time of day must be between 00:00 and 23:59")
	}
	days := map[int32]bool{}
	for _, w := range s.Weekdays {
		if w < 0 || w > 6 {
			return nil, fmt.Errorf("weekday %d: 0 is Sunday, 6 Saturday", w)
		}
		days[w] = true
	}
	s.Weekdays = nil
	for w := int32(0); w < 7; w++ {
		if days[w] {
			s.Weekdays = append(s.Weekdays, w)
		}
	}
	if len(s.Weekdays) == 7 {
		s.Weekdays = nil
	}
	if s.KeepRuns < 0 || s.GiveUpMinutes < 0 {
		return nil, errors.New("keep_runs and give_up_minutes can't be negative")
	}
	switch s.CodexSandbox {
	case "", "read-only", "workspace-write", "danger-full-access":
	default:
		return nil, fmt.Errorf("codex sandbox %q: read-only, workspace-write or danger-full-access", s.CodexSandbox)
	}
	switch s.CodexApproval {
	case "", "untrusted", "on-failure", "on-request", "never":
	default:
		return nil, fmt.Errorf("codex approval %q: untrusted, on-failure, on-request or never", s.CodexApproval)
	}
	var tools []string
	for _, t := range s.AllowedTools {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(tools, t) {
			tools = append(tools, t)
		}
	}
	s.AllowedTools = tools
	if err := d.cleanEvents(s, d.sched.list[s.Id]); err != nil {
		return nil, err
	}
	if err := d.cleanSession(s, d.sched.list[s.Id]); err != nil {
		return nil, err
	}
	// The Group: the one named, else the one working in that folder, else
	// a new one for it (named after the folder).
	if s.GroupId != "" && d.groups[s.GroupId] == nil {
		// Its own Group, closed since: kept (the next run brings it back).
		old := d.sched.list[s.Id]
		if old == nil || s.Id == "" || old.GroupId != s.GroupId {
			return nil, fmt.Errorf("no such group %q", s.GroupId)
		}
		s.GroupName, s.GroupIcon = old.GroupName, old.GroupIcon
		return s, nil
	}
	if s.GroupId == "" {
		s.GroupId = d.groupUsingDir(cwd)
	}
	if g := d.groups[s.GroupId]; g != nil {
		s.GroupName, s.GroupIcon = g.Name, g.Icon
	} else if s.GroupName == "" {
		s.GroupName = client.DirTitle(cwd)
	}
	return s, nil
}

// putSchedule creates (no id) or replaces a schedule. who: who made it, in
// words. Callers hold d.mu.
func (d *Daemon) putSchedule(in *pb.Schedule, who string) (*pb.Schedule, error) {
	s, err := d.cleanSchedule(in)
	if err != nil {
		return nil, err
	}
	old := d.sched.list[s.Id]
	if s.Id == "" {
		s.Id = newID("sc")
		s.CreatedUnixMs = schedNow().UnixMilli()
		s.CreatedBy = who
	} else if old == nil {
		return nil, fmt.Errorf("no such schedule %q", s.Id)
	} else {
		// The daemon's own fields stay as they were.
		s.Runs, s.CreatedUnixMs, s.CreatedBy, s.SkipUntilUnixMs = old.Runs, old.CreatedUnixMs, old.CreatedBy, old.SkipUntilUnixMs
	}
	s.ComputerId, s.Error = d.id.me.UserId, ""
	d.scheduleNext(s, schedTime())
	d.sched.list[s.Id] = s
	d.triggersChanged()
	d.saveSchedule(s)
	action := "schedule-create"
	if old != nil {
		action = "schedule-edit"
	}
	d.audit("schedule:"+s.Id, action, s.Id, d.scheduleSummary(s))
	return s, nil
}

// schedulableKinds are the agents a schedule can run.
func schedulableKinds() []string {
	var out []string
	for _, a := range agents.All {
		if a.Schedulable {
			out = append(out, a.ID)
		}
	}
	return out
}

// scheduleSummary describes a schedule in words, for grants and the audit
// log: "Morning briefing: Claude Code, weekdays at 08:30, in ~/Notes: /morning-briefing".
func (d *Daemon) scheduleSummary(s *pb.Schedule) string {
	what := "the command"
	if a := agents.Get(s.Kind); a != nil {
		what = a.Name
	}
	home, _ := os.UserHomeDir()
	dir := s.Cwd
	if home != "" && strings.HasPrefix(dir, home) {
		dir = "~" + strings.TrimPrefix(dir, home)
	}
	// What it may do first (a card shows a few lines), then the prompt.
	out := fmt.Sprintf("“%s”: %s, %s, in %s", s.Name, what, scheduleWhen(s, d.trigName), dir)
	if s.Kind == "codex" {
		out += fmt.Sprintf(" (sandbox: %s, approval: %s)", firstNonBlank(s.CodexSandbox, "your Codex setting"), firstNonBlank(s.CodexApproval, "your Codex setting"))
	}
	if len(s.AllowedTools) > 0 {
		out += fmt.Sprintf(" (allowed: %s)", strings.Join(s.AllowedTools, ", "))
	}
	switch s.Session {
	case pb.Schedule_SESSION_OWN:
		out += ", each run carrying on its own session"
	case pb.Schedule_SESSION_PICKED:
		out += ", each run sent into your session " + firstNonBlank(shownText(s.SessionName), s.SessionId)
	}
	if s.SessionWarning != "" {
		out += ". Note: " + shownText(s.SessionWarning)
	}
	out += ": " + shownText(s.Prompt) // whole: every client shows all of a request
	return out
}

// scheduleTitle names a schedule in a grant's title: “Morning briefing”.
func scheduleTitle(s *pb.Schedule) string {
	return "“" + shownText(s.Name) + "”"
}

// scheduleDetails is what scheduleSummary says, in parts, for a grant to
// show one beneath another: each whole, the prompt with its lines.
func (d *Daemon) scheduleDetails(s *pb.Schedule) []*pb.GrantDetail {
	var out []*pb.GrantDetail
	add := func(label, text string, code bool) {
		if text != "" {
			out = append(out, &pb.GrantDetail{Label: label, Text: text, Code: code})
		}
	}
	what := "A command"
	if a := agents.Get(s.Kind); a != nil {
		what = a.Name
	}
	when := scheduleTimes(s)
	if len(s.Events) > 0 {
		on := eventsWords(s, d.trigName)
		if when == "" {
			when = "When " + on
		} else {
			when += ", and when " + on
		}
	}
	add("Runs", what, false)
	add("When", capitalize(firstNonBlank(when, "never")), false)
	home, _ := os.UserHomeDir()
	dir := s.Cwd
	if home != "" && strings.HasPrefix(dir, home) {
		dir = "~" + strings.TrimPrefix(dir, home)
	}
	add("In", dir, false)
	if s.Kind == "codex" {
		add("Codex", fmt.Sprintf("Sandbox: %s · Approval: %s", firstNonBlank(s.CodexSandbox, "your Codex setting"), firstNonBlank(s.CodexApproval, "your Codex setting")), false)
	}
	var tools []string
	for _, t := range s.AllowedTools {
		tools = append(tools, shownText(t))
	}
	add("Allowed tools", strings.Join(tools, "\n"), true)
	switch s.Session {
	case pb.Schedule_SESSION_OWN:
		add("Session", "Each run carries on its own session", false)
	case pb.Schedule_SESSION_PICKED:
		add("Session", "Each run is sent into your session "+firstNonBlank(shownText(s.SessionName), s.SessionId), false)
	}
	add("Note", shownText(s.SessionWarning), false)
	add("Prompt", shownLines(s.Prompt), false)
	return out
}

// scheduleWhen says when a schedule runs, in words.
func scheduleWhen(s *pb.Schedule, names schedtrig.Names) string {
	when := scheduleTimes(s)
	if len(s.Events) > 0 {
		on := "when: " + eventsWords(s, names)
		if when == "" {
			return on
		}
		return when + ", and " + on
	}
	return firstNonBlank(when, "never")
}

// scheduleTimes says when a schedule runs by the clock ("" for never).
func scheduleTimes(s *pb.Schedule) string {
	switch s.Timing {
	case pb.Schedule_TIMING_ONCE:
		return "once, at " + time.UnixMilli(s.OnceUnixMs).In(schedZone()).Format("Mon 2 Jan 2006 15:04")
	case pb.Schedule_TIMING_EVENTS:
		return ""
	}
	if s.Cron != "" {
		return "cron “" + s.Cron + "”"
	}
	at := fmt.Sprintf("%02d:%02d", s.MinuteOfDay/60, s.MinuteOfDay%60)
	names := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	switch {
	case len(s.Weekdays) == 0:
		return "every day at " + at
	case slices.Equal(s.Weekdays, []int32{1, 2, 3, 4, 5}):
		return "weekdays at " + at
	case slices.Equal(s.Weekdays, []int32{0, 6}):
		return "weekends at " + at
	}
	var ds []string
	for _, w := range s.Weekdays {
		ds = append(ds, names[w])
	}
	return strings.Join(ds, ", ") + " at " + at
}

func (d *Daemon) deleteSchedule(id string) error {
	s := d.sched.list[id]
	if s == nil {
		return fmt.Errorf("no such schedule %q", id)
	}
	delete(d.sched.list, id)
	if _, ok := d.sched.madeBy[id]; ok {
		delete(d.sched.madeBy, id)
		d.saveScheduleMakers()
	}
	d.persist(d.store.DeleteRecord("schedule", id))
	for _, r := range s.Runs {
		d.dropQueued(r)
	}
	delete(d.sched.pending, id)
	delete(d.sched.lastEvent, id)
	d.saveLastEvent()
	d.triggersChanged()
	d.publish(&pb.StateUpdate{DeletedScheduleIds: []string{id}})
	d.audit("schedule:"+id, "schedule-delete", id, d.scheduleSummary(s))
	return nil
}

// ---------- remembering tools (Always Allow for This Schedule) ----------

// toolRule is the --allowedTools rule for a tool call, as Claude's own
// "don't ask again" words it: a Bash command by its first word or two, a
// web fetch by its site, anything else by the tool's name. noRule for a
// command whose first word runs whatever follows it (runsAnything): its
// rule would allow nearly anything in every run.
func toolRule(tool string, input map[string]any) string {
	switch tool {
	case "":
		return ""
	case "Bash":
		cmd, _ := input["command"].(string)
		f := strings.Fields(firstLine(cmd))
		if len(f) == 0 || runsAnything(f) {
			return noRule
		}
		prefix := f[0]
		if len(f) > 1 && !strings.HasPrefix(f[1], "-") && !strings.ContainsAny(f[1], "/.'\"$|&;<>") {
			prefix += " " + f[1]
		}
		return "Bash(" + prefix + ":*)"
	case "WebFetch":
		if u, _ := input["url"].(string); u != "" {
			if pu, err := url.Parse(u); err == nil && pu.Hostname() != "" {
				return "WebFetch(domain:" + pu.Hostname() + ")"
			}
		}
	}
	return tool
}

// noRule is toolRule's answer for a command no rule should allow in every
// run: Always Allow for This Schedule says so, and allows nothing.
const noRule = "-"

// runsAnything: a command's words f begin with something that runs
// whatever follows it, so a rule by its first word or two would allow
// nearly anything: a shell or interpreter (bash -c, python3 -c), a command
// runner (env, sudo, xargs, npx; the launchers in program.go), a variable
// set first (FOO=1 cmd), or a package manager or tool running a command
// (uv run, npm exec, pnpm dlx) or with only flags to go by (npm -y …).
func runsAnything(f []string) bool {
	base := normalizeProgram(filepath.Base(f[0]))
	if strings.ContainsAny(f[0], "=$`(") || shells[base] || commandRunners[base] {
		return true
	}
	if !launchers[base] {
		return false
	}
	if !withSubcommands[base] {
		return true // an interpreter, or a command runner
	}
	return len(f) < 2 || strings.HasPrefix(f[1], "-") || launcherVerbs[f[1]] || f[1] == "dlx" || f[1] == "x"
}

// commandRunners run a command given them, beyond program.go's launchers.
// find (-exec, -ok), fd (--exec) and awk (system(), pipes) are everyday
// commands, but a rule is a prefix: Bash(find:*) remembered for a plain
// find would allow a later find -exec too.
var commandRunners = map[string]bool{
	"xargs": true, "eval": true, "exec": true, "command": true, "builtin": true, "source": true, ".": true,
	"osascript": true, "parallel": true, "script": true, "unbuffer": true, "stdbuf": true, "chroot": true,
	"flock": true, "ssh": true, "screen": true, "tmux": true,
	"find": true, "gfind": true, "fd": true, "awk": true, "gawk": true, "mawk": true, "nawk": true,
}

// withSubcommands are launchers whose own subcommands are worth a rule
// (npm test, uv sync, bundle install) but for run, exec and the like.
var withSubcommands = map[string]bool{
	"npm": true, "pnpm": true, "yarn": true, "bun": true, "deno": true, "uv": true, "corepack": true,
	"bundle": true, "poetry": true, "pipx": true, "pipenv": true, "hatch": true, "pdm": true, "rye": true,
	"pixi": true, "conda": true, "mamba": true, "mise": true, "devbox": true, "op": true, "doppler": true,
	"dotenvx": true,
}

// scheduleToolFor is the rule to remember for the tool p's agent is asking
// to use: the call it made just before its permission prompt came, if
// Claude's own words for the prompt name that tool and, for a command, the
// screen shows it. Callers hold d.mu.
func (d *Daemon) scheduleToolFor(p *pane, screen string) (string, error) {
	info := p.snapshotInfo()
	s := d.sched.list[info.ScheduleId]
	if s == nil {
		return "", errors.New("this pane isn't a scheduled run")
	}
	if s.Kind != "claude" {
		return "", errors.New("only Claude runs remember tools")
	}
	p.mu.Lock()
	rule, asked := p.askedRule, p.askedFor
	p.mu.Unlock()
	if rule == noRule && askedAbout(asked, "Bash") {
		return "", errors.New("this command could run anything, so it can't be allowed in every run: allow it once instead")
	}
	if rule == "" || rule == noRule || !askedAbout(asked, rule) || !commandShown(screen, rule) {
		return "", errors.New("can't tell which tool it's asking for: allow it once instead")
	}
	return rule, nil
}

// rememberScheduleTool adds rule to p's schedule's allowed tools. Callers hold d.mu.
func (d *Daemon) rememberScheduleTool(p *pane, rule string) {
	s := d.sched.list[p.snapshotInfo().ScheduleId]
	if s == nil || rule == "" || rule == noRule || slices.Contains(s.AllowedTools, rule) {
		return
	}
	s.AllowedTools = append(s.AllowedTools, rule)
	d.saveSchedule(s)
	d.audit("user", "schedule-allow", s.Id, s.Name+": "+rule)
}

// ---------- hmk show ----------

// showOutput opens target in a browser pane: into, if one's named;
// otherwise the one shown in for nextTo before, or one in nextTo's tab
// already on that page, or a new one beside nextTo. The file is read (and
// Markdown rendered) off the lock. Callers don't hold d.mu.
func (d *Daemon) showOutput(nextTo, into, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("show what? Give a file or a URL")
	}
	d.mu.Lock()
	_, err := d.showDest(nextTo, into)
	cwd := ""
	if p := d.panes[nextTo]; p != nil {
		cwd = p.cwd()
	}
	d.mu.Unlock()
	if err != nil {
		return "", err
	}
	page, label, err := d.outputURL(target, cwd)
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.placeOutput(nextTo, into, page, label)
}

// showDest checks the panes a show names: into must be a browser pane,
// and without one, nextTo must exist. Callers hold d.mu.
func (d *Daemon) showDest(nextTo, into string) (*pane, error) {
	if into != "" {
		p := d.panes[into]
		if p == nil {
			return nil, fmt.Errorf("no such pane %q", into)
		}
		if !p.isBrowser() || strings.HasPrefix(p.snapshotInfo().Url, DevToolsURL) {
			return nil, fmt.Errorf("%s isn't a browser pane showing a page (hmk show --split PANE opens one beside it)", into)
		}
		return p, nil
	}
	if d.panes[nextTo] == nil {
		return nil, fmt.Errorf("no such pane %q", nextTo)
	}
	return nil, nil
}

// placeOutput puts page in the browser pane into, or (with none named) the
// one showPaneFor finds, or a new one beside nextTo. Callers hold d.mu.
func (d *Daemon) placeOutput(nextTo, into, page, label string) (string, error) {
	dest, err := d.showDest(nextTo, into)
	if err != nil {
		return "", err
	}
	if dest == nil {
		dest = d.showPaneFor(d.panes[nextTo], page)
	}
	id := ""
	if dest != nil {
		id = dest.id
		d.browsers.navigate(id, "load", page)
		// Its address now (the page confirms it as it loads), so a show
		// looking for a pane already on a page doesn't find this one's last.
		dest.mu.Lock()
		dest.info.Url = page
		dest.mu.Unlock()
		d.paneChangedIfLive(dest)
		if into == "" {
			d.markShown(dest, nextTo)
		}
	} else {
		np, err := d.splitPane(nextTo, pb.Split_DIRECTION_HORIZONTAL, &pb.PaneSpec{Url: page, CreatedByPaneId: nextTo}, false)
		if err != nil {
			return "", err
		}
		id = np.id
		d.markShown(np, nextTo)
	}
	// A scheduled run: what it showed is its output.
	if p := d.panes[nextTo]; p != nil {
		info := p.snapshotInfo()
		if s := d.sched.list[info.ScheduleId]; s != nil {
			for _, r := range s.Runs {
				if r.Id == info.ScheduleRunId {
					r.Output = label
					d.saveSchedule(s)
					break
				}
			}
		}
	}
	return id, nil
}

// showPaneFor is the browser pane in p's tab to show page in for p: the
// one shown in for p before (kept with that pane, so it outlasts p's agent
// and the daemon restarting), else one already on page (the first, by id);
// nil if there's neither. Callers hold d.mu.
func (d *Daemon) showPaneFor(p *pane, page string) *pane {
	tab, want := p.tabID(), pageKey(page)
	var same *pane
	for _, q := range d.panes {
		if q == p || !q.isBrowser() || q.tabID() != tab {
			continue
		}
		info := q.snapshotInfo()
		if info.ShownForPaneId == p.id {
			return q
		}
		if pageKey(info.Url) == want && (same == nil || q.id < same.id) {
			same = q
		}
	}
	return same
}

// markShown records that q shows things for pane id, unless it already
// shows them for another pane that's still open. Callers hold d.mu.
func (d *Daemon) markShown(q *pane, id string) {
	q.mu.Lock()
	was := q.info.ShownForPaneId
	if was == id || (was != "" && d.panes[was] != nil) {
		q.mu.Unlock()
		return
	}
	q.info.ShownForPaneId = id
	q.mu.Unlock()
	d.paneChangedIfLive(q)
}

// pageKey is a URL as compared to find a pane already on that page: the
// path decoded (%20 and a space are the same), scheme and host in lower
// case, no fragment.
func pageKey(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil {
		return strings.TrimSpace(s)
	}
	scheme, host, path := strings.ToLower(u.Scheme), strings.ToLower(u.Host), u.Path
	if scheme == "file" {
		if host == "localhost" {
			host = ""
		}
		path = filepath.Clean(path)
	} else if path == "" {
		path = "/"
	}
	k := scheme + "://" + host + path
	if u.RawQuery != "" {
		k += "?" + u.RawQuery
	}
	return k
}

// outputURL is the page for a file or URL: Markdown is rendered (to a page
// kept with the daemon's data), files open as file:// pages.
func (d *Daemon) outputURL(target, cwd string) (page, label string, err error) {
	if u, err := url.Parse(target); err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "file") {
		if u.Scheme != "file" {
			return target, target, nil
		}
		target = u.Path
	}
	path := expandHome(target)
	if !filepath.IsAbs(path) {
		if cwd == "" {
			return "", "", errors.New("give an absolute path")
		}
		path = filepath.Join(cwd, path)
	}
	path = filepath.Clean(path)
	st, err := os.Stat(path)
	if err != nil {
		return "", "", fmt.Errorf("can't show %s: %w", path, err)
	}
	if !st.Mode().IsRegular() {
		return "", "", fmt.Errorf("%s isn't a file", path)
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		html, err := d.renderMarkdownFile(path)
		if err != nil {
			return "", "", err
		}
		return fileURL(html), path, nil
	}
	return fileURL(path), path, nil
}

func fileURL(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }

func cmpOrInt(v, def int32) int32 {
	if v > 0 {
		return v
	}
	return def
}

// humanMinutes says a duration in hours or minutes ("4 hours", "90 minutes").
func humanMinutes(t time.Duration) string {
	m := int(t.Minutes())
	switch {
	case m%60 == 0 && m == 60:
		return "an hour"
	case m%60 == 0:
		return fmt.Sprintf("%d hours", m/60)
	case m == 1:
		return "a minute"
	}
	return fmt.Sprintf("%d minutes", m)
}

// scheduleRunActive: p is a scheduled run still under way. Callers hold d.mu.
func (d *Daemon) scheduleRunActive(p *pane) bool {
	info := p.snapshotInfo()
	if s := d.sched.list[info.ScheduleId]; s != nil {
		for _, r := range s.Runs {
			if r.Id == info.ScheduleRunId {
				return runActive(r)
			}
		}
	}
	return false
}

// commandShown: a Bash rule's command words are on screen (the prompt
// shows the command; a subagent's at the same time isn't what it shows).
func commandShown(screen, rule string) bool {
	if screen == "" || !strings.HasPrefix(rule, "Bash(") {
		return true // (no screen in tests; other tools: by name)
	}
	return strings.Contains(screen, strings.TrimSuffix(strings.TrimPrefix(rule, "Bash("), ":*)"))
}

// askedAbout: Claude's permission notification ("Claude needs your
// permission to use Bash") names rule's tool: its name, or an MCP tool's
// own part of it. With none, it can't be told.
func askedAbout(asked, rule string) bool {
	if asked == "" {
		return false
	}
	tool, _, _ := strings.Cut(rule, "(")
	if strings.HasPrefix(tool, "mcp__") {
		tool = tool[strings.LastIndex(tool, "__")+2:]
	}
	for _, w := range strings.FieldsFunc(asked, func(r rune) bool { return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-') }) {
		if w == tool {
			return true
		}
	}
	return false
}

// bidiControl: characters that reorder text as it's shown (so what's shown
// can read differently from what runs).
func bidiControl(r rune) bool { return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) }

// directionMark: invisible marks that only nudge direction (often pasted
// along with right-to-left text): fine to keep, left out when shown.
func directionMark(r rune) bool { return r == 0x061C || r == 0x200E || r == 0x200F }

// shownText is s as the person is shown it: one line (newlines as ⏎), no
// control or reordering characters.
func shownText(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == 0x2028 || r == 0x2029:
			return '⏎'
		case r < 0x20 || (r >= 0x7f && r <= 0x9f) || bidiControl(r) || directionMark(r):
			return -1
		}
		return r
	}, s)
}

// shownLines is s as the person is shown it in full: its lines kept (and
// trimmed of blank ones at either end), tabs as spaces, no other control
// or reordering characters.
func shownLines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == 0x2028 || r == 0x2029 || r == '\r':
			return '\n'
		case r == '\t':
			return ' '
		case r < 0x20 || (r >= 0x7f && r <= 0x9f) || bidiControl(r) || directionMark(r):
			return -1
		}
		return r
	}, s)
	return strings.Trim(s, "\n")
}

// saveScheduleMakers keeps sched.madeBy. Callers hold d.mu.
func (d *Daemon) saveScheduleMakers() {
	b, _ := json.Marshal(d.sched.madeBy)
	d.persist(d.store.SetSetting("schedule_makers", string(b)))
}
