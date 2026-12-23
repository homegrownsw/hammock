package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/homegrownsw/hammock/internal/agentview"
	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Agents starting agents: a separate piece of work goes in a tab of its
// own (in its own Group, when it belongs to another project), as a session
// the user can see and talk to, rather than as a subagent. The two talk as
// a subagent and its parent would: the starter messages the agent it
// started, and that agent may message back the pane that started it, and
// only that one, unasked (caller.go).

type renamePaneArgs struct {
	PaneID string `json:"pane_id,omitempty" jsonschema:"the pane to name; by default your own"`
	Name   string `json:"name" jsonschema:"what to call it, e.g. 'Metro' or 'iOS build': say what it is, not the command. Empty: unnamed again, going by its title"`
}

type startAgentArgs struct {
	Prompt   string `json:"prompt" jsonschema:"what the new agent is to do: everything it needs, as it starts knowing nothing of your session"`
	Group    string `json:"group,omitempty" jsonschema:"the Group (name or id) whose project the work belongs to, e.g. another repository's; by default yours"`
	Cwd      string `json:"cwd,omitempty" jsonschema:"folder to start in (absolute); by default the Group's folder, or yours"`
	Agent    string `json:"agent,omitempty" jsonschema:"'claude' or 'codex'; by default the user's default agent"`
	Worktree string `json:"worktree,omitempty" jsonschema:"start it in a new git worktree (in a jj repository, a jj workspace) of that folder's repository, by this name (made the repository's own way)"`
}

type messageAgentArgs struct {
	PaneID string `json:"pane_id" jsonschema:"an agent you started with start_agent, or the agent that started you"`
	Text   string `json:"text" jsonschema:"the message, sent to it as if typed at its prompt (queued while it's busy)"`
}

func (s *mcpServer) registerAgents(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "rename_pane",
		Description: "Name a pane in your Groups, yours included: the name shows in its header, on its tab and on the shelf, over the terminal's own title. " +
			"Name the panes you open (create_pane and the *_open tools take a name too) after what they are, e.g. 'Metro', 'iOS build', 'API server'.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, a renamePaneArgs) (*mcp.CallToolResult, any, error) {
		id := a.PaneID
		if id == "" {
			id = s.self
		}
		if id == "" {
			return nil, nil, errors.New("give pane_id: you're not running in a Hammock pane")
		}
		if _, err := s.call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_RenamePane{RenamePane: &pb.RenamePane{PaneId: id, Name: a.Name}}}); err != nil {
			return nil, nil, err
		}
		return textResult(map[string]string{"pane_id": id, "name": a.Name}), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "start_agent",
		Description: "Start another agent session in a new tab, for work separate from yours: another problem, or a change in another project " +
			"(pass that project's Group). The user sees it, and can talk to it, as any of their sessions. For work that's part of your own task, use your own subagents instead. " +
			"It's told which pane started it, and can tell you how it went with message_agent; you can message it the same way, and read it with read_pane or session_read. " +
			"Returns its pane id.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, a startAgentArgs) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(a.Prompt) == "" {
			return nil, nil, errors.New("give the new agent a prompt")
		}
		w, err := s.world(ctx)
		if err != nil {
			return nil, nil, err
		}
		req := &pb.StartAgent{Harness: a.Agent, Cwd: a.Cwd, Worktree: a.Worktree}
		if a.Group != "" {
			if req.GroupId, err = w.resolve(a.Group, "group"); err != nil {
				return nil, nil, err
			}
		} else {
			req.GroupId = w.groupOfPane(s.self)
		}
		if req.Cwd == "" {
			for _, g := range w.groups {
				if g.Id == req.GroupId {
					req.Cwd = g.Folder
				}
			}
		}
		if req.Cwd == "" && a.Group == "" {
			if me := w.panes[s.self]; me != nil {
				req.Cwd = me.Cwd
			}
		}
		if req.Cwd == "" {
			return nil, nil, errors.New("give cwd: that Group has no folder")
		}
		if !filepath.IsAbs(req.Cwd) {
			return nil, nil, errors.New("cwd must be absolute")
		}
		req.Prompt = a.Prompt
		if s.self != "" {
			req.Prompt += fmt.Sprintf("\n\n(Another agent started you, from Hammock pane %s. When you're done, or need something from it, tell it with the message_agent tool, pane_id %s.)", s.self, s.self)
		}
		wait := s.reqTTL
		if req.Worktree != "" {
			wait = 11 * time.Minute // the repository's own recipe makes it first
		}
		cctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		r, err := s.send(cctx, &pb.ClientMessage{Msg: &pb.ClientMessage_StartAgent{StartAgent: req}})
		if err != nil {
			return nil, nil, err
		}
		// Its tab's pane, not the tab.
		id := client.CreatedID(r)
		if w2, err := s.world(ctx); err == nil {
			if t := w2.tabs[id]; t != nil {
				return textResult(map[string]string{"pane_id": t.FocusedPaneId, "tab_id": t.Id}), nil, nil
			}
		}
		return textResult(map[string]string{"id": id}), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "message_agent",
		Description: "Send a message to another agent's session, as if typed at its prompt: one you started with start_agent, or the one that started you " +
			"(to say what you found or did, or ask it something). Other agents' sessions ask the user first. Its replies come to you as messages the same way. " +
			"It's told which pane the message is from, so don't start by saying who you are.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, a messageAgentArgs) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(a.Text) == "" {
			return nil, nil, errors.New("give the message's text")
		}
		w, err := s.world(ctx)
		if err != nil {
			return nil, nil, err
		}
		p := w.panes[a.PaneID]
		if p == nil {
			return nil, nil, fmt.Errorf("no pane %q (closed?)", a.PaneID)
		}
		if p.Agent == nil || p.Agent.Harness == "" {
			return nil, nil, fmt.Errorf("no agent is running in pane %s", a.PaneID)
		}
		starter := false
		if me := w.panes[s.self]; me != nil {
			starter = me.CreatedByPaneId == a.PaneID
		}
		if err := s.ensure(ctx, starter || s.owns(w, a.PaneID), "send", a.PaneID, "send its agent: "+oneLineCut(a.Text, 120)); err != nil {
			return nil, nil, err
		}
		text := a.Text
		if s.self != "" {
			text = agentview.FromAgent(s.self, w.nameOfPane(s.self), a.Text)
		}
		if _, err := s.call(ctx, &pb.ClientMessage{Msg: &pb.ClientMessage_AgentSend{AgentSend: &pb.AgentSend{PaneId: a.PaneID, Text: text}}}); err != nil {
			return nil, nil, err
		}
		return textResult(map[string]string{"pane_id": a.PaneID, "done": "sent"}), nil, nil
	})
}

// oneLineCut is s on one line, at most n runes.
func oneLineCut(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
