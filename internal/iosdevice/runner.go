package iosdevice

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Hammock Helper's test runner on a device: started with xcodebuild
// test-without-building (the products setup.go built), it listens on a
// port on the device, and takes one JSON command a line from a connection
// that first sends its token (helpers/simulator/runner/Tests/Runner.m).

// Process is a running xcodebuild that runs the helper on a device.
type Process struct {
	Port  int
	Token string
	cmd   *exec.Cmd
	done  chan struct{}
	mu    sync.Mutex
	state RunnerState
	last  string // the last error line it printed
}

// RunnerState is what the runner's output says it's doing.
type RunnerState int

const (
	RunnerStarting RunnerState = iota
	RunnerListening
	// The device is locked: xcodebuild waits for it to be unlocked.
	RunnerLocked
	// iOS is asking for the passcode on the device, to allow UI Automation
	// (and gives up after a while).
	RunnerAutomation
	// UI Automation stopped answering (the device locked for a long time):
	// start it again.
	RunnerNotAuthorized
	// The helper's signature is no longer valid: a free team's profile lasts
	// 7 days. Build it again.
	RunnerExpired
	RunnerEnded
)

var (
	reListening     = regexp.MustCompile(`hmk-sim-runner: listening on port (\d+)`)
	reLocked        = regexp.MustCompile(`(?i)unlock .* to continue|device is locked|passcode`)
	reAutomation    = regexp.MustCompile(`(?i)enabling automation mode|automation mode`)
	reNotAuthorized = regexp.MustCompile(`Not authorized for performing UI testing actions`)
	reExpired       = regexp.MustCompile(`(?i)profile has expired|code signature .*(invalid|not valid)|no longer valid|could not be verified|ApplicationVerificationFailed`)
	reError         = regexp.MustCompile(`(?i)error`)
)

// StartRunner starts the helper on the device udid from products (a
// folder setup.go built, holding one .xctestrun), logging xcodebuild's
// output to logPath. change is told each time its state changes.
func StartRunner(products, udid, platform, logPath string, change func(RunnerState, string)) (*Process, error) {
	runs, _ := filepath.Glob(filepath.Join(products, "*.xctestrun"))
	if len(runs) != 1 {
		return nil, errors.New("Hammock Helper isn't built")
	}
	port := 40000 + randInt(20000)
	tok := make([]byte, 24)
	_, _ = rand.Read(tok)
	p := &Process{Port: port, Token: hex.EncodeToString(tok), done: make(chan struct{})}
	// xcodebuild's logs and a result bundle each run, which would otherwise pile up in
	// ~/Library/Developer/Xcode/DerivedData. Nothing is built: only this run's are kept.
	derived := filepath.Join(os.TempDir(), "hmk-device-runner-"+udid)
	os.RemoveAll(derived)
	cmd := exec.Command("xcrun", "xcodebuild", "test-without-building", "-xctestrun", runs[0],
		"-destination", "platform="+BuildPlatform(platform)+",arch=arm64,id="+udid, "-derivedDataPath", derived)
	// The test's environment: xcodebuild hands TEST_RUNNER_X to it as X.
	cmd.Env = append(os.Environ(), fmt.Sprintf("TEST_RUNNER_HMK_DEVICE_RUNNER_PORT=%d", port), "TEST_RUNNER_HMK_DEVICE_RUNNER_TOKEN="+p.Token)
	cmd.Dir = products
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // its children go with it
	// Appended to: the daemon trims a log that grows large (capLogs).
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		logf.Close()
		return nil, err
	}
	p.cmd = cmd
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			fmt.Fprintln(logf, line)
			if s, ok := p.see(line); ok && change != nil {
				change(s, line)
			}
		}
		logf.Close()
	}()
	go func() {
		_ = cmd.Wait()
		pw.Close()
		p.mu.Lock()
		p.state = RunnerEnded
		last := p.last
		p.mu.Unlock()
		close(p.done)
		if change != nil {
			change(RunnerEnded, last)
		}
	}()
	return p, nil
}

// see notes a line of the runner's output; it reports a new state.
func (p *Process) see(line string) (RunnerState, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.state
	switch {
	case reListening.MatchString(line):
		s = RunnerListening
	case reNotAuthorized.MatchString(line):
		s = RunnerNotAuthorized
	case reExpired.MatchString(line):
		s = RunnerExpired
	case reAutomation.MatchString(line):
		s = RunnerAutomation
	case reLocked.MatchString(line) && p.state != RunnerListening:
		s = RunnerLocked
	}
	if reError.MatchString(line) {
		p.last = strings.TrimSpace(line)
	}
	if s == p.state {
		return s, false
	}
	p.state = s
	return s, true
}

// State is what it's doing now.
func (p *Process) State() RunnerState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

// Done is closed once it's ended.
func (p *Process) Done() <-chan struct{} { return p.done }

// Stop ends it (and the test on the device with it).
func (p *Process) Stop() {
	if p.cmd != nil && p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
		}
	}
}

// Conn is a connection to the helper on a device.
type Conn struct {
	c  net.Conn
	r  *bufio.Reader
	mu sync.Mutex
	// From its first line: the device's orientation (UIDeviceOrientation),
	// and its screen in points and pixels per point.
	Orientation int
	W, H, Scale float64
}

// Dial connects to the helper through CoreDevice's tunnel (addr, the
// device's tunnel address, from Details).
func Dial(ctx context.Context, addr string, port int, token string) (*Conn, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp6", net.JoinHostPort(addr, fmt.Sprint(port)))
	if err != nil {
		return nil, err
	}
	conn := &Conn{c: c, r: bufio.NewReaderSize(c, 1<<20)}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, token+"\n"); err != nil {
		c.Close()
		return nil, err
	}
	var ready struct {
		Ready  bool    `json:"ready"`
		Device int     `json:"device"`
		W      float64 `json:"w"`
		H      float64 `json:"h"`
		Scale  float64 `json:"scale"`
	}
	line, err := conn.r.ReadBytes('\n')
	if err == nil {
		err = json.Unmarshal(line, &ready)
	}
	if err != nil || !ready.Ready {
		c.Close()
		return nil, fmt.Errorf("Hammock Helper didn't answer: %v", err)
	}
	_ = c.SetDeadline(time.Time{})
	conn.Orientation, conn.W, conn.H, conn.Scale = ready.Device, ready.W, ready.H, ready.Scale
	return conn, nil
}

// ErrNotAuthorized is the helper saying UI Automation has stopped
// answering it: it has to be started again.
var ErrNotAuthorized = errors.New("UI Automation stopped answering Hammock Helper")

// ReplyError is Hammock Helper's own answer that a command failed: the
// connection is fine.
type ReplyError string

func (e ReplyError) Error() string { return string(e) }

// Call sends one command and waits for its reply, whose fields (besides
// ok, error and device) go into out.
func (c *Conn) Call(ctx context.Context, cmd map[string]any, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(60 * time.Second)
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	_ = c.c.SetDeadline(deadline)
	defer c.c.SetDeadline(time.Time{})
	if _, err := c.c.Write(append(b, '\n')); err != nil {
		return err
	}
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		return err
	}
	var r struct {
		Error  string `json:"error"`
		Device *int   `json:"device"`
	}
	if err := json.Unmarshal(line, &r); err != nil {
		return err
	}
	if r.Device != nil {
		c.Orientation = *r.Device
	}
	if r.Error != "" {
		if strings.Contains(r.Error, "Not authorized") || strings.Contains(r.Error, "Interrupting test") {
			return ErrNotAuthorized
		}
		return ReplyError(r.Error)
	}
	if out != nil {
		return json.Unmarshal(line, out)
	}
	return nil
}

// Close closes the connection (the helper keeps running for the next).
func (c *Conn) Close() error { return c.c.Close() }

func randInt(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}
