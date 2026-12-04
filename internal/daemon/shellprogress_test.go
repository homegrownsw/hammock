package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// A background shell's progress: found by the file its output goes to,
// the step it's on and its loop's item read from what it runs, and every
// step ticked once it ends.
func TestShellProgress(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tasks", "b1.output")
	os.MkdirAll(filepath.Dir(out), 0o700)
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	command := "true && for r in alpha beta; do sh -c 'sleep 1.5; true' x-$r; done; echo done"
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Stdout = f
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()

	sh := &pb.AgentShell{Id: "b1", Command: command}
	g := &shellProgress{cur: -1, item: -1, cpu: map[int]cpuSample{}}
	var p *pb.AgentShellProgress
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if u := g.update(sh, os.Getpid(), out, time.Now()); u != nil {
			p = u
		}
		if p != nil && p.Steps[1].Detail == "beta · 2 of 2" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if p == nil || len(p.Steps) != 3 {
		t.Fatalf("progress %v", p)
	}
	if s := p.Steps; s[0].State != pb.AgentShellStep_STATE_DONE || s[1].State != pb.AgentShellStep_STATE_RUNNING ||
		s[1].Detail != "beta · 2 of 2" || s[2].State != pb.AgentShellStep_STATE_PENDING {
		t.Fatalf("steps %v", s)
	}
	if len(p.Processes) == 0 || p.Processes[0].Depth != 0 || p.Processes[0].Command != "sh -c 'sleep 1.5; true' x-beta" {
		t.Fatalf("processes %v", p.Processes)
	}
	cmd.Wait()
	sh.Finished, sh.Summary = true, "completed (exit code 0)"
	p = g.update(sh, os.Getpid(), out, time.Now())
	for _, s := range p.GetSteps() {
		if s.State != pb.AgentShellStep_STATE_DONE {
			t.Fatalf("ended: %v", p.Steps)
		}
	}
	if len(p.GetProcesses()) != 0 {
		t.Fatalf("ended, still running %v", p.Processes)
	}
}

func TestProcLine(t *testing.T) {
	if got := procLine([]string{"/usr/bin/grep", "-E", "a b", ""}); got != "grep -E 'a b' ''" {
		t.Errorf("procLine = %q", got)
	}
}
