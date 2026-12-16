package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/homegrownsw/hammock/internal/agents"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// hmk agent: the agent view in text, for checking what the daemon parses
// and for answering from a shell.
//
//	hmk agent watch PANE              stream the view
//	hmk agent answer PANE N [TEXT]    pick option N of the prompt on screen (with TEXT: typed into it)
//	hmk agent pick PANE N[,N]         multi-select: tick these, then next
//	hmk agent send PANE TEXT          send a message
//	hmk agent send-now PANE          send the messages Claude Code is holding now
func runAgent(args []string) error {
	if len(args) > 0 && agents.Get(args[0]) != nil {
		return runStartAgent(args[0], args[1:])
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "--") {
		return runStartAgent("", args) // none named: the computer's default agent
	}
	if len(args) < 2 {
		return fmt.Errorf("usage: hmk agent [AGENT] [--dir DIR] [--group GROUP] [--worktree NAME] [PROMPT]   (AGENT: %s; none: the default-agent)\n       hmk agent watch|answer|pick|send|send-now PANE …", agentIDs())
	}
	ctx := context.Background()
	c, err := connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	w, err := fetchWorld(ctx, c)
	if err != nil {
		return err
	}
	pane, err := w.resolve(args[1], "pane")
	if err != nil {
		return err
	}
	watch := func() (*pb.AgentView, error) {
		if _, err := c.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_WatchAgent{WatchAgent: &pb.WatchAgent{PaneId: pane, Watch: true}}}); err != nil {
			return nil, err
		}
		for ev := range c.Events {
			if v := ev.GetAgentView(); v != nil {
				return v, nil
			}
		}
		return nil, fmt.Errorf("connection closed")
	}
	switch args[0] {
	case "watch":
		v, err := watch()
		if err != nil {
			return err
		}
		printView(v)
		for ev := range c.Events {
			if v := ev.GetAgentView(); v != nil {
				printView(v)
			}
		}
		return nil
	case "answer", "pick":
		v, err := watch()
		if err != nil {
			return err
		}
		if v.Prompt == nil || v.Prompt.Kind == pb.AgentPrompt_KIND_NONE {
			return fmt.Errorf("no prompt showing")
		}
		a := &pb.AgentAnswer{PaneId: pane, OptionsSeen: v.Prompt.Options, PromptId: v.Prompt.PromptId}
		if len(args) < 3 {
			return fmt.Errorf("usage: hmk agent %s PANE …", args[0])
		}
		if args[0] == "answer" {
			n, _ := strconv.Atoi(args[2])
			a.Option = int32(n)
			if len(args) > 3 {
				a.Option, a.Text = v.Prompt.Other, strings.Join(args[3:], " ")
				if n != 0 {
					a.Option = int32(n)
				}
			}
		} else {
			for _, n := range strings.Split(args[2], ",") {
				i, _ := strconv.Atoi(n)
				a.Toggles = append(a.Toggles, int32(i))
			}
			a.Text = strings.Join(args[3:], " ") // typed into the "other" option too
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, err = c.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_AgentAnswer{AgentAnswer: a}})
		return err
	case "send":
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, err := c.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_AgentSend{AgentSend: &pb.AgentSend{PaneId: pane, Text: strings.Join(args[2:], " ")}}})
		return err
	case "send-now":
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, err := c.Call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_AgentSend{AgentSend: &pb.AgentSend{PaneId: pane, SendNow: true}}})
		return err
	}
	return fmt.Errorf("unknown agent command %q", args[0])
}

func printView(v *pb.AgentView) {
	if v.Error != "" {
		fmt.Fprintln(os.Stderr, "error:", termSafe(v.Error))
	}
	if v.BangOutput != "" {
		printfSafe("── ! output so far: %q\n", v.BangOutput)
	}
	if v.Replace {
		printfSafe("── session %s (%d blocks, more: %v)\n", v.SessionId, len(v.Blocks), v.HasMore)
	}
	for _, b := range v.Blocks {
		kind := strings.ToLower(strings.TrimPrefix(b.Kind.String(), "KIND_"))
		line := b.Title
		if line == "" {
			line = b.Text
		}
		if b.Kind == pb.AgentBlock_KIND_DONE {
			line = fmt.Sprintf("worked %s", time.Duration(b.DurationMs)*time.Millisecond)
		}
		line = strings.ReplaceAll(line, "\n", " ⏎ ")
		if len(line) > 110 {
			line = line[:110] + "…"
		}
		state := ""
		if b.Pending {
			state = " [pending]"
		}
		if b.Error {
			state += " [error]"
		}
		for _, q := range b.Questions {
			line += fmt.Sprintf(" | %s → %q", q.Header, q.Answer)
		}
		printfSafe("%-9s %s%s\n", kind, line, state)
	}
	if p := v.Prompt; p != nil && p.Kind != pb.AgentPrompt_KIND_NONE {
		printfSafe("» prompt %s %q: %q (selected %d, multi %v %v, other %d) %s\n", strings.TrimPrefix(p.Kind.String(), "KIND_"), p.Title, p.Options, p.Selected, p.MultiSelect, p.Checked, p.Other, p.Tabs)
	}
	if v.Working {
		printfSafe("» working: %s\n", v.Status)
	}
	if v.Draft != "" {
		printfSafe("» draft (typed in the terminal): %q\n", v.Draft)
	}
	if v.Suggestion != "" {
		printfSafe("» suggestion (Tab takes it): %q\n", v.Suggestion)
	}
}

// runStartAgent: hmk agent claude|codex [--dir DIR] [--group GROUP] [--on
// COMPUTER] [--worktree NAME] [PROMPT…] starts the agent in a new tab (in
// DIR, by default here; on a linked computer, its home folder), in GROUP or
// else the folder's Group, or a new one; with --worktree, in a new git
// worktree of DIR's repository.
func runStartAgent(harness string, args []string) error {
	usage := fmt.Errorf("usage: hmk agent [AGENT] [--dir DIR] [--group GROUP] [--on COMPUTER] [--worktree NAME] [PROMPT]   (AGENT: %s; none: the computer's default-agent)\n(on another computer, DIR is absolute or ~/…, its home)", agentIDs())
	req := &pb.StartAgent{Harness: harness}
	var words []string
	groupRef, on := "", ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case (a == "--dir" || a == "--group" || a == "--on" || a == "--worktree" || a == "-w") && i+1 < len(args):
			switch a {
			case "--dir":
				req.Cwd = args[i+1]
			case "--group":
				groupRef = args[i+1]
			case "--worktree", "-w":
				req.Worktree = args[i+1]
			default:
				on = args[i+1]
			}
			i++
		case strings.HasPrefix(a, "--"):
			return usage
		default:
			words = append(words, a)
		}
	}
	req.Prompt = strings.Join(words, " ")
	wait := 30 * time.Second
	if req.Worktree != "" {
		wait = 11 * time.Minute // the repository's own recipe makes it first
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	c, err := connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	w, err := fetchWorld(ctx, c)
	if err != nil {
		return err
	}
	paneGroup := ""
	if p := w.panes[paneEnv("PANE_ID")]; p != nil {
		if t := w.tabs[p.TabId]; t != nil {
			paneGroup = t.GroupId
		}
	}
	if err := w.placeAgent(req, groupRef, on, paneGroup); err != nil {
		return err
	}
	m := &pb.ClientMessage{Msg: &pb.ClientMessage_StartAgent{StartAgent: req}}
	r, err := c.Call(ctx, m)
	r, err = askIfRefused(c, m, r, err)
	if err != nil {
		return err
	}
	fmt.Println(r.GetCreated().GetId())
	return nil
}

// placeAgent works out where hmk agent starts: on --on's computer, or in
// --group (on whichever computer that Group is: an --on that disagrees is
// refused), else the pane's Group it was run in. Its folder defaults to
// here (the working directory), or "~" on another computer.
func (w *world) placeAgent(req *pb.StartAgent, groupRef, on, paneGroup string) error {
	var err error
	if on != "" {
		// "this" (or this computer's name) is as no --on at all.
		if req.ComputerId, err = w.onComputer([]string{"--on", on}); err != nil {
			return err
		}
	}
	there := req.ComputerId
	switch {
	case groupRef != "":
		if req.GroupId, err = w.resolve(groupRef, "group"); err != nil {
			return err
		}
		host := ""
		for _, g := range w.groups {
			if g.Id == req.GroupId {
				host = g.HostUserId
			}
		}
		if on != "" && host != req.ComputerId {
			where := "this computer"
			if host != "" {
				where = cmp.Or(w.computerName(&pb.Group{HostUserId: host}), "another computer")
			}
			return fmt.Errorf("%s is on %s, not %s: leave out --on, or pick a Group there", groupRef, where, on)
		}
		there, req.ComputerId = host, "" // the Group says where
	case there == "":
		req.GroupId = paneGroup // run in a pane: its Group
	}
	switch {
	case there == "":
		if req.Cwd == "" {
			req.Cwd, _ = os.Getwd()
		}
		req.Cwd = absDir(req.Cwd)
	case req.Cwd == "":
		req.Cwd = "~" // a folder there, not here
	default:
		// A folder there: absolute, or under its home. One under this
		// computer's home (the shell expanded a ~) goes as ~/… there.
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if rest, ok := strings.CutPrefix(filepath.Clean(req.Cwd), home); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
				req.Cwd = "~" + rest
			}
		}
		if !filepath.IsAbs(req.Cwd) && req.Cwd != "~" && !strings.HasPrefix(req.Cwd, "~/") {
			return fmt.Errorf("--dir %s: a folder on another computer is absolute, or ~/… (its home)", req.Cwd)
		}
	}
	return nil
}

// agentIDs lists the agents Hammock knows: "claude, codex, …".
func agentIDs() string {
	ids := make([]string, len(agents.All))
	for i, a := range agents.All {
		ids[i] = a.ID
	}
	return strings.Join(ids, ", ")
}
