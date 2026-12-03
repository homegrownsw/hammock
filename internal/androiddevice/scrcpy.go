package androiddevice

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// scrcpy's server (https://github.com/Genymobile/scrcpy, Apache-2.0),
// bundled with the simulator host (helpers/simulator/build.sh), pushed to
// the device and run with app_process. It streams the screen as H.264 on
// one socket and takes input on another; its protocol is internal to each
// release (doc/develop.md), so the server and this client are pinned to
// one version together.

// ScrcpyVersion is the server's release: it refuses a client of any other.
const ScrcpyVersion = "5.0.1"

// The server's path on the device: Hammock's own, so a scrcpy someone runs
// themselves (another version) doesn't replace it.
const scrcpyDevicePath = "/data/local/tmp/hammock-scrcpy-server.jar"

// CodecH264 is the video stream's codec id ("h264").
const CodecH264 = 0x68323634

// Scrcpy is a running scrcpy server on a device: its video and control sockets.
type Scrcpy struct {
	Name  string // the device's name, as the server sends it
	Codec uint32

	cmd     *exec.Cmd
	video   net.Conn
	r       *bufio.Reader
	control net.Conn
	wmu     sync.Mutex

	seq       atomic.Uint64
	mu        sync.Mutex
	clipboard chan string              // the next CLIPBOARD message
	acks      map[uint64]chan struct{} // SET_CLIPBOARD's acknowledgements
	done      chan struct{}
	closeOnce sync.Once
}

// StartScrcpy pushes the server (jar: scrcpy-server, of ScrcpyVersion) to
// the device, runs it and connects to it. log gets the server's output.
func StartScrcpy(ctx context.Context, a ADB, jar string, log io.Writer) (*Scrcpy, error) {
	if a.Path == "" {
		return nil, ErrNoADB
	}
	if _, err := a.Run(ctx, "push", jar, scrcpyDevicePath); err != nil {
		return nil, err
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	scid := fmt.Sprintf("%08x", binary.BigEndian.Uint32(b[:])&0x7fffffff)
	out, err := a.Run(ctx, "forward", "tcp:0", "localabstract:scrcpy_"+scid)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return nil, fmt.Errorf("adb forward: %q", out)
	}
	defer func() {
		// Connected (or failed): the forward isn't needed again.
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = a.Run(c, "forward", "--remove", "tcp:"+strconv.Itoa(port))
	}()
	cmd := exec.Command(a.Path, append([]string{"-s", a.Serial, "shell", "CLASSPATH=" + scrcpyDevicePath, "app_process", "/",
		"com.genymobile.scrcpy.Server", ScrcpyVersion}, ServerArgs(scid)...)...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	s := &Scrcpy{cmd: cmd, clipboard: make(chan string, 1), acks: map[uint64]chan struct{}{}, done: make(chan struct{})}
	fail := func(err error) (*Scrcpy, error) {
		s.Close()
		return nil, err
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	// The forward accepts at once; the server is listening once it sends
	// its dummy byte.
	for i := 0; ; i++ {
		select {
		case <-exited:
			return fail(errors.New("scrcpy's server stopped as it started (see the device's log)"))
		case <-ctx.Done():
			return fail(ctx.Err())
		default:
		}
		c, err := net.DialTimeout("tcp", addr, 2*time.Second)
		if err == nil {
			_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
			var one [1]byte
			if _, err = io.ReadFull(c, one[:]); err == nil {
				_ = c.SetReadDeadline(time.Time{})
				s.video = c
				break
			}
			c.Close()
		}
		if i >= 100 {
			return fail(fmt.Errorf("can't reach scrcpy's server on the device: %v", err))
		}
		time.Sleep(100 * time.Millisecond)
	}
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return fail(err)
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	s.control = c
	s.r = bufio.NewReaderSize(s.video, 1<<20)
	_ = s.video.SetReadDeadline(time.Now().Add(15 * time.Second))
	var meta [64 + 4]byte
	if _, err := io.ReadFull(s.r, meta[:]); err != nil {
		return fail(fmt.Errorf("scrcpy: %v", err))
	}
	_ = s.video.SetReadDeadline(time.Time{})
	s.Name = strings.TrimRight(string(meta[:64]), "\x00")
	s.Codec = binary.BigEndian.Uint32(meta[64:])
	if s.Codec != CodecH264 {
		return fail(fmt.Errorf("scrcpy: video codec %08x, not H.264", s.Codec))
	}
	go s.readControl()
	go func() {
		select {
		case <-exited:
			s.Close()
		case <-s.done:
		}
	}()
	return s, nil
}

// ServerArgs are the server's options: forward tunnel, no audio, H.264 at
// up to 60 frames a second, input on; the clipboard only when asked.
func ServerArgs(scid string) []string {
	return []string{"scid=" + scid, "log_level=info", "tunnel_forward=true", "audio=false", "control=true",
		"video_codec=h264", "max_fps=60", "clipboard_autosync=false", "power_on=true", "cleanup=true"}
}

// Close stops the server.
func (s *Scrcpy) Close() {
	s.closeOnce.Do(func() {
		close(s.done)
		if s.video != nil {
			s.video.Close()
		}
		if s.control != nil {
			s.control.Close()
		}
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
	})
}

// Done is closed once the server's stopped.
func (s *Scrcpy) Done() <-chan struct{} { return s.done }

// ReadPacket reads the video stream's next packet.
func (s *Scrcpy) ReadPacket() (Packet, error) { return ReadPacket(s.r) }

// Send sends a control message.
func (s *Scrcpy) Send(msg []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_ = s.control.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := s.control.Write(msg)
	return err
}

// Clipboard is the device's clipboard's text.
func (s *Scrcpy) Clipboard(ctx context.Context) (string, error) {
	select { // a stale answer
	case <-s.clipboard:
	default:
	}
	if err := s.Send(GetClipboardMsg()); err != nil {
		return "", err
	}
	select {
	case t := <-s.clipboard:
		return t, nil
	case <-s.done:
		return "", errors.New("the device's screen stream stopped")
	case <-ctx.Done():
		return "", errors.New("the device didn't give its clipboard (is it unlocked?)")
	}
}

// SetClipboard puts text on the device's clipboard, and pastes it if paste.
func (s *Scrcpy) SetClipboard(ctx context.Context, text string, paste bool) error {
	seq := s.seq.Add(1)
	ack := make(chan struct{})
	s.mu.Lock()
	s.acks[seq] = ack
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.acks, seq)
		s.mu.Unlock()
	}()
	if err := s.Send(SetClipboardMsg(seq, text, paste)); err != nil {
		return err
	}
	select {
	case <-ack:
		return nil
	case <-s.done:
		return errors.New("the device's screen stream stopped")
	case <-ctx.Done():
		return errors.New("the device didn't take the clipboard")
	}
}

// readControl reads the device's messages: the clipboard, and acknowledgements.
func (s *Scrcpy) readControl() {
	r := bufio.NewReader(s.control)
	for {
		m, err := ReadDeviceMsg(r)
		if err != nil {
			s.Close()
			return
		}
		switch m.Type {
		case DeviceMsgClipboard:
			select {
			case s.clipboard <- m.Text:
			default:
			}
		case DeviceMsgAckClipboard:
			s.mu.Lock()
			if ch := s.acks[m.Sequence]; ch != nil {
				close(ch)
				delete(s.acks, m.Sequence)
			}
			s.mu.Unlock()
		}
	}
}

// Packet is one of the video stream's packets: a session (a new capture,
// on start and each rotation, with the frames' size), or a media packet
// (H.264, Annex B: the config, SPS and PPS, or a frame).
type Packet struct {
	Session     bool
	W, H        int // a session's
	Config, Key bool
	PTS         uint64
	Data        []byte
}

// Header is the packet's 12-byte header, as the server writes it.
func (p Packet) Header() [12]byte {
	var h [12]byte
	if p.Session {
		h[0] = 0x80
		binary.BigEndian.PutUint32(h[4:], uint32(p.W))
		binary.BigEndian.PutUint32(h[8:], uint32(p.H))
		return h
	}
	v := p.PTS & (1<<61 - 1)
	if p.Config {
		v |= 1 << 62
	}
	if p.Key {
		v |= 1 << 61
	}
	binary.BigEndian.PutUint64(h[:], v)
	binary.BigEndian.PutUint32(h[8:], uint32(len(p.Data)))
	return h
}

// Encode is the packet as the server sends it: its header, then its data.
func (p Packet) Encode() []byte {
	h := p.Header()
	return append(h[:], p.Data...)
}

// maxPacket bounds a media packet (a 4K keyframe is a few MB).
const maxPacket = 64 << 20

// ReadPacket reads a video packet.
func ReadPacket(r io.Reader) (Packet, error) {
	var h [12]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return Packet{}, err
	}
	if h[0]&0x80 != 0 {
		return Packet{Session: true, W: int(binary.BigEndian.Uint32(h[4:])), H: int(binary.BigEndian.Uint32(h[8:]))}, nil
	}
	v := binary.BigEndian.Uint64(h[:])
	n := binary.BigEndian.Uint32(h[8:])
	if n > maxPacket {
		return Packet{}, fmt.Errorf("scrcpy: a %d-byte packet", n)
	}
	p := Packet{Config: v&(1<<62) != 0, Key: v&(1<<61) != 0, PTS: v & (1<<61 - 1), Data: make([]byte, n)}
	_, err := io.ReadFull(r, p.Data)
	return p, err
}

// Control message types (scrcpy's app/src/control_msg.h).
const (
	msgInjectKeycode  = 0
	msgInjectText     = 1
	msgInjectTouch    = 2
	msgBackOrScreenOn = 4
	msgGetClipboard   = 8
	msgSetClipboard   = 9
	msgResetVideo     = 17
)

// Android's MotionEvent and KeyEvent actions.
const (
	ActionDown = 0
	ActionUp   = 1
	ActionMove = 2
)

// Pointer ids scrcpy gives meaning: a finger, and a second one for a pinch.
const (
	PointerFinger  = ^uint64(1) // -2
	PointerVirtual = ^uint64(2) // -3
)

// maxText is the most text one INJECT_TEXT carries, in bytes.
const maxText = 300

// TouchMsg injects a touch: action (ActionDown, ActionMove, ActionUp) at x,
// y, pixels of the video's current frame, which is w×h.
func TouchMsg(action uint8, pointer uint64, x, y, w, h int, pressure float64) []byte {
	b := make([]byte, 32)
	b[0] = msgInjectTouch
	b[1] = action
	binary.BigEndian.PutUint64(b[2:], pointer)
	putPosition(b[10:], x, y, w, h)
	binary.BigEndian.PutUint16(b[22:], u16fp(pressure))
	// action button and buttons: none (a finger, not a mouse)
	return b
}

func putPosition(b []byte, x, y, w, h int) {
	binary.BigEndian.PutUint32(b[0:], uint32(int32(x)))
	binary.BigEndian.PutUint32(b[4:], uint32(int32(y)))
	binary.BigEndian.PutUint16(b[8:], uint16(w))
	binary.BigEndian.PutUint16(b[10:], uint16(h))
}

// u16fp is a 0–1 float as 16-bit fixed point.
func u16fp(f float64) uint16 {
	f = math.Max(0, math.Min(1, f))
	u := uint32(f * 65536)
	if u > 0xffff {
		u = 0xffff
	}
	return uint16(u)
}

// KeycodeMsg injects a key's down or up.
func KeycodeMsg(action uint8, keycode, repeat, meta int) []byte {
	b := make([]byte, 14)
	b[0] = msgInjectKeycode
	b[1] = action
	binary.BigEndian.PutUint32(b[2:], uint32(keycode))
	binary.BigEndian.PutUint32(b[6:], uint32(repeat))
	binary.BigEndian.PutUint32(b[10:], uint32(meta))
	return b
}

// TextMsgs inject text, in as many messages as it takes (each at most
// maxText bytes, split between characters). The server types what
// Android's keyboard map has keys for: ASCII.
func TextMsgs(text string) [][]byte {
	var out [][]byte
	for text != "" {
		n := len(text)
		if n > maxText {
			n = maxText
			for n > 0 && !utf8.RuneStart(text[n]) {
				n--
			}
		}
		out = append(out, withString([]byte{msgInjectText}, text[:n]))
		text = text[n:]
	}
	return out
}

// withString appends s, led by its length (u32).
func withString(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(s)))
	return append(b, s...)
}

// GetClipboardMsg asks for the clipboard (answered with a CLIPBOARD message).
func GetClipboardMsg() []byte { return []byte{msgGetClipboard, 0} }

// SetClipboardMsg sets the clipboard (acknowledged with seq), and pastes it if paste.
func SetClipboardMsg(seq uint64, text string, paste bool) []byte {
	b := make([]byte, 10, 14+len(text))
	b[0] = msgSetClipboard
	binary.BigEndian.PutUint64(b[1:], seq)
	if paste {
		b[9] = 1
	}
	return withString(b, text)
}

// ResetVideoMsg restarts the capture: a new session, config and keyframe.
func ResetVideoMsg() []byte { return []byte{msgResetVideo} }

// BackOrScreenOnMsg presses Back, or turns the screen on if it's off.
func BackOrScreenOnMsg(action uint8) []byte { return []byte{msgBackOrScreenOn, action} }

// Device message types (scrcpy's app/src/device_msg.h).
const (
	DeviceMsgClipboard    = 0
	DeviceMsgAckClipboard = 1
	DeviceMsgUHIDOutput   = 2
)

// DeviceMsg is a message from the device on the control socket.
type DeviceMsg struct {
	Type     byte
	Text     string // CLIPBOARD
	Sequence uint64 // ACK_CLIPBOARD
}

// ReadDeviceMsg reads one message from the device.
func ReadDeviceMsg(r io.Reader) (DeviceMsg, error) {
	var t [1]byte
	if _, err := io.ReadFull(r, t[:]); err != nil {
		return DeviceMsg{}, err
	}
	m := DeviceMsg{Type: t[0]}
	switch t[0] {
	case DeviceMsgClipboard:
		var n [4]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return m, err
		}
		l := binary.BigEndian.Uint32(n[:])
		if l > 1<<24 {
			return m, fmt.Errorf("scrcpy: a %d-byte clipboard", l)
		}
		b := make([]byte, l)
		_, err := io.ReadFull(r, b)
		m.Text = string(b)
		return m, err
	case DeviceMsgAckClipboard:
		var b [8]byte
		_, err := io.ReadFull(r, b[:])
		m.Sequence = binary.BigEndian.Uint64(b[:])
		return m, err
	case DeviceMsgUHIDOutput:
		var h [4]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return m, err
		}
		_, err := io.CopyN(io.Discard, r, int64(binary.BigEndian.Uint16(h[2:])))
		return m, err
	}
	return m, fmt.Errorf("scrcpy: unknown device message %d", t[0])
}
