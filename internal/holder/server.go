package holder

import (
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/homegrownsw/hammock/internal/codesign"
)

// Config configures a holder.
type Config struct {
	Socket   string   // Unix socket path to listen on
	Command  []string // argv of the child process
	Dir      string   // working directory for the child
	Env      []string // environment for the child (nil = inherit)
	Cols     uint16
	Rows     uint16
	RingSize int // bytes of output retained for replay (default 8 MiB)
	// Token, when set, must follow the offset in every client's FrameAttach:
	// only the daemon that started the holder knows it, so nothing else
	// that can reach the socket can type into or read the pane.
	Token []byte
	// Peer, when set, must also accept the process at the other end of each
	// connection: the token is in the daemon's state, which anything of
	// yours can read, so it alone doesn't make one the daemon.
	Peer func(PeerProc) bool
	// State, when set, must be locked by the process at the other end of
	// each connection: the daemon of the holder's own state directory, not
	// another hmkd started on a copy of it (statelock.go).
	//
	// On macOS, with Peer or State set, a client must prove over Mach that
	// it's the process at its end of the connection before anything it
	// sends counts, and both are checked of that process as it sent the
	// proof (proof.go): a socket's peer is whoever last used it.
	State *StateLock
	// IdleExit makes the holder exit once the child has exited and no client
	// has been attached for this long. Zero means wait for FrameClose forever.
	IdleExit time.Duration
	// Install is where the holder was started from: the app it's in, or its
	// own executable outside one. When that has been deleted (a development
	// build's worktree removed, the app put in the Bin) and no client has
	// been attached for OrphanExit, no daemon is coming back for this pane:
	// the holder ends it rather than run on unseen. Either unset turns this
	// off.
	Install    string
	OrphanExit time.Duration
	// AdoptOrphans (Linux) makes the holder a child subreaper: what the
	// child's programs leave behind (a double fork, setsid, nohup) is
	// reparented to the holder, not init, so the daemon still finds it
	// under the pane (reap_linux.go). Only for a holder of its own process:
	// it reaps every exited child but the command's.
	AdoptOrphans bool

	// AwaitSize, with Gate, holds the command back until the first resize
	// (applied first) or this long, whichever is sooner: a new pane's
	// program starts at the size its client lays it out at, not a guess
	// corrected a moment later. Some programs (macOS top) mishandle a
	// resize that early, and every program redraws for it. Gate is an
	// executable that runs RunGate when given GateArg (the holder's own):
	// it's the child from the start, so its PID, session and terminal are
	// the program's, and it execs the command once let go.
	AwaitSize time.Duration
	Gate      string

	// Exe and Args (macOS): the holder's own executable and the arguments
	// it was started with (after os.Args[0]). When an update puts another
	// executable at Exe, the holder execs that in its own place, handing
	// the pane over (handoff_darwin.go): macOS judges a pane's programs by
	// their holder, and one still running the executable an update replaced
	// is no longer taken for the app, so loses its privacy grants (Full
	// Disk Access). Unset, the holder runs on as it is.
	Exe  string
	Args []string

	// legacy (tests) makes the holder one from before the proof: it closes
	// a connection whose first frame isn't FrameAttach, and checks Peer and
	// State of the socket's peer.
	legacy bool
}

// maxChunk bounds a single output frame.
const maxChunk = 256 << 10

// client is one attached connection. Its writer streams straight from the
// ring at its own offset, so a slow client never blocks the PTY or other
// clients; it only loses data if it falls a whole ring behind (it then sees
// the offset jump).
type client struct {
	conn   net.Conn
	offset uint64        // next offset to send; guarded by Server.mu
	wake   chan struct{} // cap 1: new output or exit available
	done   chan struct{}
	once   sync.Once
	daemon codesign.Token // the process that proved itself on this connection, if one did
	served chan struct{}  // closed once nothing more is read from it (serve has returned)
}

func (c *client) close() { c.once.Do(func() { close(c.done); c.conn.Close() }) }

func (c *client) notify() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Server is a running holder.
type Server struct {
	cfg  Config
	ln   net.Listener
	pty  *os.File    // nil once the child has exited, in a holder resumed after it did
	proc *os.Process // the child: the one started, or the one handed over (handoff.go)
	done chan struct{}

	mu         sync.Mutex
	ring       *Ring
	clients    map[*client]struct{}
	cols, rows uint16
	exited     bool
	exitStatus int32
	exitSignal int32 // the signal that ended the child, 0 if it exited itself
	lastDetach time.Time
	idleKick   chan struct{} // wakes idleWatch (cap 1); nil without one
	closing    bool
	closeAsked bool // a client sent FrameClose (shutdown may not have begun)
	// handingOver turns new clients away while the holder hands the pane
	// over (handoff_darwin.go): they reconnect to the new image.
	handingOver bool

	gate *os.File // the write end of a waiting gate's pipe (AwaitSize); guarded by mu

	inMu   sync.Mutex
	inCond *sync.Cond
	inBuf  [][]byte
	inHeld bool // a gate waits (AwaitSize): input is kept for its command, not echoed to it or read by it
	// inPaused keeps input queued while the holder hands itself over, and
	// inWriting says writePTY is writing a batch it took (both under inMu).
	inPaused, inWriting bool

	handoff handoff // re-exec after an update (handoff_darwin.go)
	// handedOver are the daemons proven to the holder before a handoff
	// (handoff.go), set as it resumes.
	handedOver atomic.Pointer[[]codesign.Token]

	proofs   proofs   // connections waiting for their proof (proof.go)
	proofSvc proofSvc // the Mach service proofs come to
}

// Start launches the child on a new PTY and begins serving the socket.
func Start(cfg Config) (*Server, error) {
	if len(cfg.Command) == 0 {
		return nil, errors.New("holder: no command")
	}
	if cfg.RingSize == 0 {
		cfg.RingSize = 8 << 20
	}
	if cfg.Cols == 0 || cfg.Rows == 0 {
		cfg.Cols, cfg.Rows = 80, 24
	}
	ln, err := listen(cfg.Socket)
	if err != nil {
		return nil, fmt.Errorf("holder: listen: %w", err)
	}
	if err := os.Chmod(cfg.Socket, 0o600); err != nil {
		ln.Close()
		return nil, err
	}

	if cfg.AdoptOrphans {
		becomeSubreaper() // before the child starts: nothing it leaves gets past
	}
	cmd := exec.Command(cfg.Command[0], cfg.Command[1:]...)
	var gate, gateR *os.File
	if cfg.AwaitSize > 0 && cfg.Gate != "" && cmd.Err == nil {
		// The command is found here, as without a gate, so a missing one
		// still fails the start.
		if gateR, gate, err = os.Pipe(); err != nil {
			ln.Close()
			os.Remove(cfg.Socket)
			return nil, err
		}
		cmd = exec.Command(cfg.Gate, append([]string{GateArg, cmd.Path}, cfg.Command...)...)
		cmd.ExtraFiles = []*os.File{gateR} // fd 3
	}
	cmd.Dir = cfg.Dir
	cmd.Env = cfg.Env
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cfg.Cols, Rows: cfg.Rows})
	if gateR != nil {
		gateR.Close()
	}
	if err != nil {
		if gate != nil {
			gate.Close()
		}
		ln.Close()
		os.Remove(cfg.Socket)
		return nil, fmt.Errorf("holder: start: %w", err)
	}

	s := &Server{
		cfg: cfg, ln: ln, pty: f, proc: cmd.Process, done: make(chan struct{}),
		ring: NewRing(cfg.RingSize), clients: map[*client]struct{}{},
		cols: cfg.Cols, rows: cfg.Rows, lastDetach: time.Now(), gate: gate,
	}
	if gate != nil {
		time.AfterFunc(cfg.AwaitSize, func() { s.openGate("no size came") })
	}
	s.inCond = sync.NewCond(&s.inMu)
	s.inHeld = gate != nil
	if cfg.AdoptOrphans {
		go reapOrphans(cmd.Process.Pid, s.done)
	}
	s.run()
	return s, nil
}

// run starts the server's goroutines, for a holder started or resumed.
func (s *Server) run() {
	s.handoff.init(s)
	watchIdle := s.cfg.IdleExit > 0 || (s.cfg.Install != "" && s.cfg.OrphanExit > 0)
	if watchIdle {
		s.idleKick = make(chan struct{}, 1) // (before anything that kicks it)
	}
	if s.pty != nil {
		go s.writePTY()
	}
	if !s.exited {
		go s.readPTY()
	}
	go s.accept()
	if watchIdle {
		go s.idleWatch()
	}
	go s.handoff.watch(s)
}

// listen listens on path, taking the place of what's there unless it's
// another holder's live socket: a holder started for the same pane just
// before (by a daemon that stopped before it answered) would otherwise run
// on unseen, its program with it, once its socket's path is taken. A
// socket nothing listens on (its holder was killed) is replaced, as is a
// link or a second name for a socket (left by whatever copied the state
// dir: the daemon never reconnects through one), or any other file.
func listen(path string) (net.Listener, error) {
	ln, err := net.Listen("unix", path)
	if err == nil || !errors.Is(err, syscall.EADDRINUSE) && !errors.Is(err, os.ErrExist) {
		return ln, err
	}
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 {
		if sys, ok := st.Sys().(*syscall.Stat_t); !ok || uint64(sys.Nlink) == 1 {
			if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
				c.Close()
				return nil, fmt.Errorf("another pane-holder is listening on %s", path)
			}
		}
	}
	_ = os.Remove(path)
	return net.Listen("unix", path)
}

// PID returns the child's process id.
func (s *Server) PID() int { return s.proc.Pid }

// Done is closed when the holder has shut down.
func (s *Server) Done() <-chan struct{} { return s.done }

// Shutdown stops the holder, hanging up the child if it is still running.
func (s *Server) Shutdown() { s.shutdown("asked") }

// shutdown stops it, saying why on stderr (the holder's log), so a pane
// whose holder went can be explained.
func (s *Server) shutdown(why string) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	s.closing = true
	exited := s.exited
	logf("shutting down (%s); child exited=%v status=%d", why, s.exited, s.exitStatus)
	clients := s.clients
	s.clients = map[*client]struct{}{}
	if s.gate != nil {
		s.gate.Close() // let go without the go-ahead: it exits, its command never run
		s.gate = nil
	}
	s.mu.Unlock()

	if !exited {
		_ = syscall.Kill(-s.proc.Pid, syscall.SIGHUP)
	}
	s.ln.Close()
	os.Remove(s.cfg.Socket)
	for c := range clients {
		c.close()
	}
	close(s.done)
	s.inMu.Lock()
	s.inBuf = nil
	s.inCond.Broadcast() // wake writePTY so it sees done
	s.inMu.Unlock()
}

func (s *Server) readPTY() {
	buf := make([]byte, 64<<10)
	for {
		// Between reads, never holding output it hasn't kept: where a
		// handoff stops it (handoff_darwin.go).
		if !s.handoff.awaitOutput(s) {
			continue
		}
		n, err := s.pty.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.ring.Write(buf[:n])
			for c := range s.clients {
				c.notify()
			}
			s.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
	s.handoff.readerEnded()
	status, sig := int32(-1), int32(0)
	ps, err := s.proc.Wait()
	if err == nil {
		status = int32(ps.ExitCode())
		if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			sig = int32(ws.Signal())
		}
	}
	logf("child exited, status %d (%v)", status, ps)
	s.pty.Close()
	s.mu.Lock()
	s.exited, s.exitStatus, s.exitSignal = true, status, sig
	for c := range s.clients {
		c.notify()
	}
	s.mu.Unlock()
	s.idleKicked()
}

func (s *Server) accept() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		// Who connected, before anything is read or a nonce sent: macOS
		// gives a socket's peer as the last process to use it, which could
		// otherwise be one it was handed to that only wrote the first frame.
		var at PeerProc
		if uc, ok := conn.(*net.UnixConn); ok && (proofSupported || s.cfg.Peer != nil || s.cfg.State != nil) {
			at = sockPeer(uc)
		}
		go s.serve(conn, at)
	}
}

func (s *Server) serve(conn net.Conn, at PeerProc) {
	first, err := ReadFrame(conn)
	if err != nil {
		conn.Close()
		return
	}
	checked := s.cfg.Peer != nil || s.cfg.State != nil
	mach := proofSupported && !s.cfg.legacy
	proven := false
	switch {
	case first.Type == FrameProve && mach:
		if err := s.awaitProof(conn, at); err != nil {
			logf("refused a client (pid %d): its proof: %v", at.PID, err)
			conn.Close()
			return
		}
		proven = true
		if first, err = ReadFrame(conn); err != nil {
			conn.Close()
			return
		}
	case first.Type == FrameAttach && checked && mach:
		// Never the socket checks instead, whoever asks: they're what a
		// process that execs hmkd in its own place passes (proof.go).
		logf("refused a client (pid %d): it attached without proving itself (a daemon from before the proof?)", at.PID)
		conn.Close()
		return
	}
	if first.Type != FrameAttach || len(first.Payload) < 8 {
		conn.Close()
		return
	}
	if len(s.cfg.Token) > 0 && subtle.ConstantTimeCompare(first.Payload[8:], s.cfg.Token) != 1 {
		conn.Close()
		return
	}
	if checked && !proven {
		// Linux, which has no proof (and tests' legacy holders): the
		// socket's peer, a speed bump there (peerpid_linux.go).
		var p PeerProc
		if uc, ok := conn.(*net.UnixConn); ok {
			p = sockPeer(uc)
		}
		if p.PID <= 0 || !sameProc(at, p) {
			logf("refused a client (pid %d, connected as pid %d): not the process that connected", p.PID, at.PID)
			conn.Close()
			return
		}
		if s.cfg.Peer != nil && !s.cfg.Peer(p) {
			logf("refused a client (pid %d): not the daemon", p.PID)
			conn.Close()
			return
		}
		if s.cfg.State != nil {
			err := s.cfg.State.HeldBy(p.PID)
			if err == nil && !peerStill(p) {
				err = errors.New("it went, or isn't the process that connected")
			}
			if err != nil {
				logf("refused a client (pid %d): not the daemon of this pane's state: %v", p.PID, err)
				conn.Close()
				return
			}
		}
	}
	c := &client{conn: conn, offset: binary.BigEndian.Uint64(first.Payload), wake: make(chan struct{}, 1), done: make(chan struct{}), served: make(chan struct{})}
	defer close(c.served)
	if proven {
		c.daemon = at.Token
	}

	s.mu.Lock()
	if s.closing || s.handingOver {
		s.mu.Unlock()
		conn.Close()
		return
	}
	info := Info{
		PID: int32(s.proc.Pid), Cols: s.cols, Rows: s.rows,
		RingStart: s.ring.Start(), RingEnd: s.ring.End(),
		Exited: s.exited, ExitStatus: s.exitStatus,
	}
	s.clients[c] = struct{}{}
	s.mu.Unlock()
	s.idleKicked()

	if WriteFrame(conn, FrameInfo, info.marshal()) != nil {
		s.detach(c)
		return
	}
	go s.write(c)
	defer s.detach(c)

	for {
		f, err := ReadFrame(conn)
		if err != nil {
			return
		}
		switch f.Type {
		case FrameInput:
			// Queued: a program that isn't reading stdin must not stop us
			// handling Signal and Close frames.
			s.queueInput(f.Payload)
		case FrameResize:
			if len(f.Payload) >= 4 {
				cols := binary.BigEndian.Uint16(f.Payload[0:])
				rows := binary.BigEndian.Uint16(f.Payload[2:])
				if cols == 0 || rows == 0 {
					break // no terminal is that size
				}
				s.mu.Lock()
				s.cols, s.rows = cols, rows
				if !s.exited {
					// Under the lock: a waiting gate's timer, opening it
					// meanwhile, must find the PTY at the size it says.
					_ = pty.Setsize(s.pty, &pty.Winsize{Cols: cols, Rows: rows})
				}
				s.mu.Unlock()
				s.openGate("")
			}
		case FrameSignal:
			if len(f.Payload) >= 4 {
				s.signal(syscall.Signal(int32(binary.BigEndian.Uint32(f.Payload))))
			}
		case FrameClose:
			// Marked first: a handoff waiting for this reader to finish
			// mustn't take the pane on (handoff_darwin.go).
			s.mu.Lock()
			s.closeAsked = true
			s.mu.Unlock()
			go s.shutdown("the daemon closed the pane")
			return
		}
	}
}

// write streams ring output (then the exit status) to c until it detaches.
func (s *Server) write(c *client) {
	defer s.detach(c)
	sentExit := false
	// Each output frame is built in place, its header and the ring's bytes
	// copied once into buf, which is kept for the next unless a burst grew
	// it past keepFrameBuf.
	var buf []byte
	for {
		s.mu.Lock()
		frame, at := s.ring.AppendFrom(append(buf[:0], make([]byte, outputHeader)...), c.offset, maxChunk)
		n := len(frame) - outputHeader
		c.offset = at + uint64(n)
		exited, status, sig := s.exited, s.exitStatus, s.exitSignal
		s.mu.Unlock()

		switch {
		case n > 0:
			putOutputHeader(frame, at)
			if _, err := c.conn.Write(frame); err != nil {
				return
			}
			if buf = frame; cap(buf) > keepFrameBuf {
				buf = nil
			}
			continue
		case exited && !sentExit:
			// The signal after the status: a daemon from before it reads
			// only the status.
			if WriteFrame(c.conn, FrameExit, append(i32(status), i32(sig)...)) != nil {
				return
			}
			sentExit = true
		}
		select {
		case <-c.wake:
		case <-c.done:
			return
		}
	}
}

func (s *Server) detach(c *client) {
	s.mu.Lock()
	if _, ok := s.clients[c]; ok {
		delete(s.clients, c)
		s.lastDetach = time.Now()
	}
	s.mu.Unlock()
	s.idleKicked()
	c.close()
}

// idleKicked has idleWatch look again: a client came or went, or the
// child exited.
func (s *Server) idleKicked() {
	if s.idleKick == nil {
		return
	}
	select {
	case s.idleKick <- struct{}{}:
	default:
	}
}

// orphanEvery is how often a holder alone past OrphanExit looks whether
// its build has been deleted.
const orphanEvery = time.Second

// idleWatch ends the holder once it's idle (IdleExit) or orphaned
// (OrphanExit). It sleeps while a client is attached, as the daemon
// always is, and otherwise until the next deadline.
func (s *Server) idleWatch() {
	t := time.NewTimer(time.Hour)
	t.Stop()
	defer t.Stop()
	for {
		s.mu.Lock()
		alone := len(s.clients) == 0
		since := time.Since(s.lastDetach)
		exited := s.exited
		s.mu.Unlock()
		idleOn := s.cfg.IdleExit > 0 && exited && alone
		orphanOn := s.cfg.Install != "" && s.cfg.OrphanExit > 0 && alone
		if idleOn && since > s.cfg.IdleExit {
			s.shutdown("idle: the child exited and no one was attached")
			return
		}
		if orphanOn && since > s.cfg.OrphanExit && gone(s.cfg.Install) {
			s.shutdown("orphaned: this build was deleted and no one has been attached since")
			return
		}
		wait := time.Duration(-1) // none: until kicked
		if idleOn {
			wait = s.cfg.IdleExit - since
		}
		if orphanOn {
			w := max(s.cfg.OrphanExit-since, orphanEvery)
			if wait < 0 || w < wait {
				wait = w
			}
		}
		var fire <-chan time.Time
		if wait >= 0 {
			t.Reset(wait + time.Millisecond) // (past it: since > deadline)
			fire = t.C
		}
		select {
		case <-s.done:
			return
		case <-s.idleKick:
		case <-fire:
		}
		t.Stop()
	}
}

// gone reports whether path no longer exists. Only a
// definite "not there" counts: a disk that can't be read right now isn't a
// reason to end someone's pane.
func gone(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

func (s *Server) queueInput(p []byte) {
	s.inMu.Lock()
	s.inBuf = append(s.inBuf, p)
	s.inCond.Signal()
	s.inMu.Unlock()
}

// writePTY feeds queued input to the PTY; it may block while the program
// isn't reading, without holding anything else up.
func (s *Server) writePTY() {
	for {
		s.inMu.Lock()
		for len(s.inBuf) == 0 || s.inHeld || s.inPaused {
			select {
			case <-s.done:
				s.inMu.Unlock()
				return
			default:
			}
			s.inCond.Wait()
		}
		batch := s.inBuf
		s.inBuf = nil
		s.inWriting = true
		s.inMu.Unlock()
		closed := false
		for _, p := range batch {
			if _, err := s.pty.Write(p); err != nil && (errors.Is(err, os.ErrClosed) || errors.Is(err, io.EOF)) {
				closed = true
				break
			}
		}
		s.inMu.Lock()
		s.inWriting = false
		s.inCond.Broadcast() // a handoff waiting for the batch to be written
		s.inMu.Unlock()
		if closed {
			return
		}
	}
}

// signal sends sig to the PTY's foreground process group (the running job,
// not just the shell), falling back to the child's group. Not to a gate
// (AwaitSize): its command hasn't started, so there's nothing to interrupt,
// and the gate mustn't end before it has.
func (s *Server) signal(sig syscall.Signal) {
	s.mu.Lock()
	gated := s.gate != nil
	s.mu.Unlock()
	if gated {
		logf("dropped signal %v: the command hasn't started", sig)
		return
	}
	pgrp := 0
	if rc, err := s.pty.SyscallConn(); err == nil {
		_ = rc.Control(func(fd uintptr) {
			if v, err := unix.IoctlGetInt(int(fd), unix.TIOCGPGRP); err == nil {
				pgrp = v
			}
		})
	}
	if pgrp <= 0 {
		pgrp = s.proc.Pid
	}
	_ = syscall.Kill(-pgrp, sig)
}

// logf writes a timestamped line to stderr (the holder's log file).
func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "%s pane-holder: %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// GateArg, first in its arguments, has a holder's executable run RunGate
// (Config.Gate).
const GateArg = "--pane-holder-gate"

// openGate lets a waiting gate exec the command (AwaitSize), now that the
// PTY has its size (why: or not, and why not).
func (s *Server) openGate(why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gate == nil {
		return
	}
	if why != "" {
		logf("starting the command at %dx%d: %s", s.cols, s.rows, why)
	}
	_, _ = s.gate.Write([]byte{1})
	s.gate.Close()
	s.gate = nil
	s.inMu.Lock()
	s.inHeld = false
	s.inCond.Broadcast() // input sent while it waited goes to the command now
	s.inMu.Unlock()
}

// RunGate is a holder's child until the holder lets it go (Config.Gate):
// args are GateArg's, the command's path and then its argv. It waits on fd
// 3 for the go-ahead and execs the command in its place, so the command
// keeps its PID, session and terminal. Without it (the holder went) it
// exits. It never returns.
func RunGate(args []string) {
	if len(args) < 2 {
		fmt.Fprintln(os.Stderr, "pane-holder: gate: no command")
		os.Exit(2)
	}
	f := os.NewFile(3, "gate")
	b := make([]byte, 1)
	if n, _ := f.Read(b); n != 1 {
		os.Exit(1)
	}
	f.Close()
	err := syscall.Exec(args[0], args[1:], os.Environ())
	fmt.Fprintf(os.Stderr, "%s: %v\n", args[1], err)
	os.Exit(127)
}
