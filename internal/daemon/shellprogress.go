package daemon

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	"github.com/homegrownsw/hammock/internal/procinfo"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
	"github.com/homegrownsw/hammock/internal/shellsteps"
)

// How far a background shell has got, for its view: its command's steps,
// the one running (by what the shell's processes are), and those
// processes. The shell is found among the pane's processes by its
// standard output, which is the file its output is read from.

var shellProgressEvery = time.Second

const (
	shellProcsMax   = 30  // processes listed
	shellProcDepth  = 8   // how deep under the shell
	shellCommandMax = 160 // characters of a process's command line
	shellFindDepth  = 4   // how deep under the pane's own process the shell is looked for
)

// shellProgress is what the watch knows of its shell's progress.
type shellProgress struct {
	command string
	steps   []shellsteps.Step
	cur     int   // the step last seen running; -1 none yet
	since   int64 // when it was first seen running
	item    int   // its loop's item; -1 none
	pid     int   // the shell's process
	start   time.Time
	cpu     map[int]cpuSample
	at      time.Time // last looked
	sent    *pb.AgentShellProgress
}

type cpuSample struct {
	start time.Time
	used  time.Duration
	at    time.Time
}

// shellEntry is the shell as the session's main view lists it.
func (w *agentWatch) shellEntry() *pb.AgentShell {
	w.d.mu.Lock()
	main := w.d.agentWatches[w.p.id]
	w.d.mu.Unlock()
	if main == nil {
		return nil
	}
	main.mu.Lock()
	defer main.mu.Unlock()
	i := slices.IndexFunc(main.shells, func(s *pb.AgentShell) bool { return s.Id == w.shell })
	if i < 0 {
		return nil
	}
	return proto.CloneOf(main.shells[i])
}

// refreshProgress looks again, at most every shellProgressEvery (or now,
// with force), and returns the progress if it changed since last sent.
// Callers hold w.mu.
func (w *agentWatch) refreshProgress(path string, force bool) *pb.AgentShellProgress {
	now := time.Now()
	g := w.progress
	if g == nil {
		g = &shellProgress{cur: -1, item: -1, cpu: map[int]cpuSample{}}
		w.progress = g
	}
	if !force && now.Sub(g.at) < shellProgressEvery {
		return nil
	}
	g.at = now
	sh := w.shellEntry()
	if sh == nil {
		return nil
	}
	w.p.mu.Lock()
	root := w.p.pid
	w.p.mu.Unlock()
	return g.update(sh, root, path, now)
}

// update looks at the shell's processes under root (the pane's own), and
// returns its progress if it changed since last sent.
func (g *shellProgress) update(sh *pb.AgentShell, root int, path string, now time.Time) *pb.AgentShellProgress {
	if sh.Command != g.command || g.steps == nil {
		g.command, g.steps, g.cur, g.item = sh.Command, shellsteps.Split(sh.Command), -1, -1
	}
	var procs []*pb.AgentShellProcess
	if !sh.Finished {
		var args []shellsteps.Proc
		procs, args = g.processes(root, path, now)
		if cur := shellsteps.Running(g.steps, args, g.cur); cur >= 0 {
			if cur != g.cur {
				g.cur, g.since, g.item = cur, now.UnixMilli(), -1
			}
			if it := shellsteps.Item(g.steps[cur].Items, args, g.item); it >= 0 {
				g.item = it
			}
		}
	}
	// Ended without saying how (its agent quit): what it reached is all
	// that's known.
	cut := sh.Finished && !sh.Failed && sh.Summary == ""
	p := &pb.AgentShellProgress{Processes: procs}
	for i, s := range g.steps {
		st := &pb.AgentShellStep{Text: s.Text}
		switch {
		case sh.Finished && !sh.Failed && !cut, i < g.cur:
			st.State = pb.AgentShellStep_STATE_DONE
		case cut:
		case i == g.cur && sh.Finished:
			st.State = pb.AgentShellStep_STATE_FAILED
		case i == g.cur:
			st.State = pb.AgentShellStep_STATE_RUNNING
			st.StartedUnixMs = g.since
			st.Filters = s.Filters
			if g.item >= 0 && g.item < len(s.Items) {
				st.Detail = s.Items[g.item] + " · " + strconv.Itoa(g.item+1) + " of " + strconv.Itoa(len(s.Items))
			}
		}
		p.Steps = append(p.Steps, st)
	}
	if proto.Equal(p, g.sent) {
		return nil
	}
	g.sent = p
	return p
}

// processes are what the shell runs now, as listed, and their arguments
// for finding the step they belong to.
func (g *shellProgress) processes(root int, path string, now time.Time) ([]*pb.AgentShellProcess, []shellsteps.Proc) {
	if !g.alive() {
		g.pid = findShell(root, path)
		g.start = time.Time{}
		if g.pid != 0 {
			g.start, _ = procinfo.StartTime(g.pid)
		}
	}
	if g.pid == 0 {
		return nil, nil
	}
	var out []*pb.AgentShellProcess
	var args []shellsteps.Proc
	seen := map[int]bool{}
	var walk func(pid int, parent []string, depth, level int)
	walk = func(pid int, parent []string, depth, level int) {
		if level > shellProcDepth || len(out) >= shellProcsMax {
			return
		}
		kids := procinfo.Children(pid)
		// Alike side by side (a build's compilers): one line, counted.
		type group struct {
			pids []int
			args []string
		}
		var groups []*group
		byName := map[string]*group{}
		for _, c := range kids {
			a := procinfo.Args(c)
			if len(a) == 0 {
				continue
			}
			if slices.Equal(a, parent) {
				walk(c, a, depth, level+1) // a subshell, forked: what it runs is the shell's
				continue
			}
			args = append(args, a)
			name := filepath.Base(a[0])
			if gr := byName[name]; gr != nil {
				gr.pids = append(gr.pids, c)
				continue
			}
			gr := &group{pids: []int{c}, args: a}
			byName[name] = gr
			groups = append(groups, gr)
		}
		for _, gr := range groups {
			if len(out) >= shellProcsMax {
				return
			}
			e := &pb.AgentShellProcess{Depth: int32(depth), Count: int32(len(gr.pids))}
			if len(gr.pids) > 1 {
				e.Command = filepath.Base(gr.args[0])
			} else {
				e.Command = procLine(gr.args)
			}
			var pct float64
			for _, c := range gr.pids {
				seen[c] = true
				st, err := procinfo.StartTime(c)
				if err == nil && (e.StartedUnixMs == 0 || st.UnixMilli() < e.StartedUnixMs) {
					e.StartedUnixMs = st.UnixMilli()
				}
				pct += g.cpuPercent(c, st, now)
			}
			e.CpuPercent = int32(pct + 0.5)
			out = append(out, e)
			if len(gr.pids) == 1 {
				walk(gr.pids[0], gr.args, depth+1, level+1)
			}
		}
	}
	walk(g.pid, procinfo.Args(g.pid), 0, 0)
	for pid := range g.cpu {
		if !seen[pid] {
			delete(g.cpu, pid)
		}
	}
	return out, args
}

// alive: the shell's process found before is still it.
func (g *shellProgress) alive() bool {
	if g.pid == 0 {
		return false
	}
	st, err := procinfo.StartTime(g.pid)
	return err == nil && st.Equal(g.start)
}

// cpuPercent is the share of one core pid used since last asked (since it
// began, the first time).
func (g *shellProgress) cpuPercent(pid int, start, now time.Time) float64 {
	used, err := procinfo.CPUTime(pid)
	if err != nil {
		return 0
	}
	prev, ok := g.cpu[pid]
	g.cpu[pid] = cpuSample{start, used, now}
	if !ok || !prev.start.Equal(start) {
		prev = cpuSample{start, 0, start}
	}
	wall := now.Sub(prev.at)
	if wall <= 0 || start.IsZero() {
		return 0
	}
	return max(0, float64(used-prev.used)/float64(wall)*100)
}

// findShell is the process under root whose standard output is path: the
// background shell writing it.
func findShell(root int, path string) int {
	if root == 0 || path == "" {
		return 0
	}
	want := resolved(path)
	level := []int{root}
	for depth := 0; depth < shellFindDepth && len(level) > 0; depth++ {
		var next []int
		for _, pid := range level {
			for _, c := range procinfo.Children(pid) {
				if out, err := procinfo.Stdout(c); err == nil && resolved(out) == want {
					return c
				}
				next = append(next, c)
			}
		}
		level = next
	}
	return 0
}

func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// procLine is a process's arguments on one line: its program by name,
// an argument with spaces in quotes, shortened.
func procLine(a []string) string {
	parts := make([]string, len(a))
	for i, s := range a {
		if i == 0 {
			s = filepath.Base(s)
		}
		s = strings.Join(strings.Fields(s), " ")
		if strings.ContainsAny(s, " \t") || s == "" {
			s = "'" + s + "'"
		}
		parts[i] = s
	}
	s := strings.Join(parts, " ")
	if utf8.RuneCountInString(s) > shellCommandMax {
		r := []rune(s)
		s = string(r[:shellCommandMax-1]) + "…"
	}
	return s
}
