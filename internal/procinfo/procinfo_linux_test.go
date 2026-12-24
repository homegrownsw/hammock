package procinfo

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
)

// A program with threads (Go's, Codex) starts children from any of them.
func TestChildrenOfAnyThread(t *testing.T) {
	started := make(chan error)
	cmd := exec.Command("sleep", "30")
	release := make(chan struct{})
	defer close(release)
	var start func()
	start = func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if syscall.Gettid() == os.Getpid() {
			go start() // the main thread: held here, so the next is another
			<-release
			return
		}
		started <- cmd.Start()
		<-release // the thread lives on
	}
	go start()
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	if got := Children(os.Getpid()); !slices.Contains(got, cmd.Process.Pid) {
		t.Fatalf("child %d not in %v", cmd.Process.Pid, got)
	}
}

// Kernels without CONFIG_PROC_CHILDREN (Unraid's) have no
// /proc/<pid>/task/<pid>/children: the scan finds them all the same.
func TestChildrenByScan(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	scan.Lock()
	scan.children = nil // a scan from before the child started
	scan.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for !slices.Contains(childrenByScan(os.Getpid()), cmd.Process.Pid) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d not found by scan: %v", cmd.Process.Pid, childrenByScan(os.Getpid()))
		}
		time.Sleep(scanEvery)
	}
}
