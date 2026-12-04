package procinfo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSelf(t *testing.T) {
	wd, _ := os.Getwd()
	got, err := Cwd(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	a, _ := filepath.EvalSymlinks(wd)
	b, _ := filepath.EvalSymlinks(got)
	if a != b {
		t.Fatalf("cwd %q want %q", got, wd)
	}
	if n, err := Name(os.Getpid()); err != nil || n == "" {
		t.Fatalf("name %q %v", n, err)
	}
}

func TestChildren(t *testing.T) {
	cmd := exec.Command("sleep", "5")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	found := false
	for _, c := range Children(os.Getpid()) {
		if c == cmd.Process.Pid {
			found = true
		}
	}
	if !found {
		t.Fatalf("child %d not in %v", cmd.Process.Pid, Children(os.Getpid()))
	}
	if n, _ := Name(cmd.Process.Pid); n != "sleep" {
		t.Fatalf("name %q", n)
	}
}

func TestParentAndEnv(t *testing.T) {
	if p, err := Parent(os.Getpid()); err != nil || p != os.Getppid() {
		t.Fatalf("parent %d, %v; want %d", p, err, os.Getppid())
	}
	// This test binary, not /bin/sleep: macOS hides platform binaries' environments.
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperSleep")
	cmd.Env = []string{"HMK_TEST_MARK=yes", "OTHER=1"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	time.Sleep(200 * time.Millisecond) // exec'd
	if p, _ := Parent(cmd.Process.Pid); p != os.Getpid() {
		t.Fatalf("child's parent %d", p)
	}
	found := false
	for _, kv := range Env(cmd.Process.Pid) {
		found = found || kv == "HMK_TEST_MARK=yes"
	}
	if !found {
		t.Fatalf("env %q", Env(cmd.Process.Pid))
	}
	if a := Args(cmd.Process.Pid); len(a) != 2 || a[1] != "-test.run=TestHelperSleep" {
		t.Fatalf("args %q", a)
	}
}

// An empty argument (claude "") doesn't end the environment early.
func TestEnvAfterAnEmptyArg(t *testing.T) {
	cmd := exec.Command(os.Args[0], "", "-test.run=TestHelperSleep", "")
	cmd.Env = []string{"HMK_TEST_MARK=yes", "OTHER=1"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	time.Sleep(200 * time.Millisecond) // exec'd
	env := Env(cmd.Process.Pid)
	if len(env) != 2 || env[0] != "HMK_TEST_MARK=yes" || env[1] != "OTHER=1" {
		t.Fatalf("env %q", env)
	}
}

func TestHelperSleep(t *testing.T) {
	if os.Getenv("HMK_TEST_MARK") == "yes" {
		time.Sleep(5 * time.Second)
	}
}

func TestStartTime(t *testing.T) {
	st, err := StartTime(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(st); d < 0 || d > 10*time.Minute {
		t.Fatalf("this process started %v ago", d)
	}
	// The same each time: a process asked about twice is one process.
	for range 200 {
		if again, err := StartTime(os.Getpid()); err != nil || !again.Equal(st) {
			t.Fatalf("asked again: %v (%v), first %v", again, err, st)
		}
	}
}

// A command whose output goes to a file: Stdout names it, and a busy one
// has used processor time.
func TestStdoutAndCPUTime(t *testing.T) {
	out := filepath.Join(t.TempDir(), "x.output")
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command("sh", "-c", "while :; do :; done")
	cmd.Stdout = f
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	time.Sleep(300 * time.Millisecond)
	got, err := Stdout(cmd.Process.Pid)
	want, _ := filepath.EvalSymlinks(out)
	if g, _ := filepath.EvalSymlinks(got); err != nil || g != want {
		t.Fatalf("Stdout = %q, %v; want %q", got, err, want)
	}
	if c, err := CPUTime(cmd.Process.Pid); err != nil || c < 50*time.Millisecond || c > 5*time.Second {
		t.Fatalf("CPUTime = %v, %v", c, err)
	}
}
