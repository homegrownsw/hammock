package daemon

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/androiddevice"
	"github.com/homegrownsw/hammock/internal/client"
	"github.com/homegrownsw/hammock/internal/hammockconfig"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Device ids: grants and the config file name an iPhone by its bare UDID
// (as they always have) or its full id, an Android device by its full id.
func TestDeviceKeys(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HMK_CONFIG_DIR", dir)
	if deviceKey("UDID-1") != "ios:UDID-1" || deviceKey("ios:UDID-1") != "ios:UDID-1" || deviceKey("adb:100.64.0.2:5555") != "adb:100.64.0.2:5555" {
		t.Fatal("deviceKey")
	}
	if !isPhysicalDevice("adb:SERIAL") || !isPhysicalDevice("ios:UDID") || isPhysicalDevice("avd:Pixel") || isPhysicalDevice("SIM-UDID") {
		t.Fatal("isPhysicalDevice")
	}
	// An older config's bare UDID still counts, by either name.
	os.WriteFile(filepath.Join(dir, "config"), []byte("device-agents = UDID-1\n"), 0o600)
	if !deviceAgentsOn("UDID-1") || !deviceAgentsOn("ios:UDID-1") || deviceAgentsOn("adb:UDID-1") {
		t.Fatal("a bare UDID in the config")
	}
	if err := setDeviceAgentsOn("adb:SERIAL", true); err != nil {
		t.Fatal(err)
	}
	if err := setDeviceAgentsOn("ios:UDID-2", true); err != nil {
		t.Fatal(err)
	}
	vals, _ := hammockconfig.Repeated("device-agents")
	if !slices.Equal(vals, []string{"UDID-1", "adb:SERIAL", "UDID-2"}) {
		t.Fatalf("device-agents: %v", vals)
	}
	if err := setDeviceAgentsOn("ios:UDID-1", false); err != nil {
		t.Fatal(err)
	}
	if deviceAgentsOn("UDID-1") || !deviceAgentsOn("adb:SERIAL") || !deviceAgentsAllowed("UDID-2") {
		t.Fatal("turning one off")
	}
}

// An Android Device pane ("adb:SERIAL") is gated as an iPhone's: agents
// only with its switch on, and a timed grant.
func TestDeviceGrantAndroid(t *testing.T) {
	t.Setenv("HMK_CONFIG_DIR", t.TempDir())
	none := "" // no adb: the pane says so, nothing runs
	adbForTests.Store(&none)
	defer adbForTests.Store(nil)
	dir := shortDir(t)
	d := startDaemon(t, dir)
	defer d.Shutdown()
	ui := dial(t, dir)
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_Subscribe{Subscribe: &pb.Subscribe{}}})
	cat := &pb.PaneSpec{Command: []string{"/bin/cat"}}
	g := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateGroup{CreateGroup: &pb.CreateGroup{Name: "a"}}}))
	tab := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: g, Pane: cat}}}))
	d.mu.Lock()
	agentPane := d.tabs[tab].FocusedPaneId
	d.mu.Unlock()
	const id = "adb:TEST-SERIAL"
	devPane := client.CreatedID(call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{
		SplitPaneId: agentPane, Spec: &pb.PaneSpec{Simulator: id}}}}))
	waitFor(t, "the pane to say adb is missing", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		info := d.panes[devPane].snapshotInfo()
		return info.DevicePhysical && info.DevicePlatform == "Android" && strings.Contains(info.DeviceNote, "adb")
	})
	if d.androidDevices.bySerial("TEST-SERIAL") == nil || d.devices.byUDID("TEST-SERIAL") != nil {
		t.Fatal("the Android driver doesn't have it")
	}

	agent := dialAs(t, dir, &caller{pane: agentPane, agent: true}, "mcp")
	shot := func() error {
		_, err := try(agent, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "screenshot"}}})
		return err
	}
	if _, err := try(agent, &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{
		SplitPaneId: agentPane, Spec: &pb.PaneSpec{Simulator: id}}}}); err == nil {
		t.Fatal("an agent opened an Android Device pane")
	}
	if err := shot(); err == nil || !strings.Contains(err.Error(), "Agents Can Ask") {
		t.Fatalf("with agents off: %v", err)
	}
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "agents", ArgsJson: `{"on":true}`}}})
	if !deviceAgentsOn(id) || deviceAgentsOn("TEST-SERIAL") {
		t.Fatal("agents still can't ask (or the serial was taken for a UDID)")
	}
	waitFor(t, "the pane to show agents can ask", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.panes[devPane].snapshotInfo().DeviceAgents
	})

	done := make(chan error, 1)
	go func() { done <- shot() }()
	ev := waitEvent(t, ui, func(ev *pb.ServerMessage) bool { return len(ev.GetState().GetGrants()) > 0 })
	gr := ev.GetState().Grants[0]
	if !strings.Contains(gr.Headline, "wants to use") {
		t.Fatalf("asked %q", gr.Headline)
	}
	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_RespondGrant{RespondGrant: &pb.RespondGrant{Id: gr.Id, Decision: pb.RespondGrant_DECISION_ALLOW_ONCE, Minutes: 15}}})
	if err := <-done; err == nil { // no adb: no screenshot
		t.Fatal("a screenshot without adb")
	}
	d.mu.Lock()
	granted := d.deviceGranted(agentPane, id)
	d.mu.Unlock()
	if !granted {
		t.Fatal("not granted after allowing it")
	}
	waitFor(t, "the pane to show its driver", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.panes[devPane].snapshotInfo().DeviceDriver.GetAgentPaneId() == agentPane
	})
	// A phone's remote: only a TV has one.
	if _, err := try(ui, &pb.ClientMessage{Msg: &pb.ClientMessage_SimulatorCall{SimulatorCall: &pb.SimulatorCall{PaneId: devPane, Op: "remote", ArgsJson: `{"name":"up"}`}}}); err == nil {
		t.Fatal("a phone took a remote's press")
	}

	call(t, ui, &pb.ClientMessage{Msg: &pb.ClientMessage_ClosePane{ClosePane: &pb.ClosePane{PaneId: devPane}}})
	waitFor(t, "the grant to end", func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.deviceDriver(id) == nil
	})
	if d.androidDevices.bySerial("TEST-SERIAL") != nil {
		t.Fatal("its driver outlived its pane")
	}
}

type discardLog struct{}

func (discardLog) Info(string, ...any) {}

// The host's connection to a device's stream gets scrcpy's framing: the
// codec id, the session and config so far, then frames from a keyframe on.
func TestAndroidStreamServe(t *testing.T) {
	dir := shortDir(t)
	d := &Daemon{cfg: Config{Dir: dir}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ad := &adbDevice{hub: &adbHub{d: d}, serial: "100.64.0.2:5555", ctx: ctx, cancel: cancel, clients: map[*adbStreamClient]struct{}{}}
	ad.listen(discardLog{})
	defer ad.stopListening()
	if len(filepath.Base(ad.sock)) > 20 {
		t.Fatalf("socket name %q", ad.sock)
	}
	session := androiddevice.Packet{Session: true, W: 1080, H: 2400}
	config := androiddevice.Packet{Config: true, Data: []byte{0, 0, 0, 1, 0x67, 1}}
	ad.packet(session)
	ad.packet(config)
	ad.packet(androiddevice.Packet{PTS: 1, Data: []byte{0, 0, 0, 1, 0x41, 1}}) // before the host connects

	c, err := net.Dial("unix", ad.sock)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	var codec [4]byte
	if _, err := io.ReadFull(r, codec[:]); err != nil || binary.BigEndian.Uint32(codec[:]) != androiddevice.CodecH264 {
		t.Fatalf("codec: % x %v", codec, err)
	}
	for _, want := range []androiddevice.Packet{session, config} {
		got, err := androiddevice.ReadPacket(r)
		if err != nil || got.Session != want.Session || got.Config != want.Config || got.W != want.W {
			t.Fatalf("got %+v %v, want %+v", got, err, want)
		}
	}
	waitFor(t, "the host's connection", func() bool {
		ad.mu.Lock()
		defer ad.mu.Unlock()
		return len(ad.clients) == 1
	})
	ad.packet(androiddevice.Packet{PTS: 2, Data: []byte{0, 0, 0, 1, 0x41, 2}})            // skipped: no keyframe yet
	ad.packet(androiddevice.Packet{PTS: 3, Key: true, Data: []byte{0, 0, 0, 1, 0x65, 3}}) // the keyframe
	ad.packet(androiddevice.Packet{PTS: 4, Data: []byte{0, 0, 0, 1, 0x41, 4}})            // and after it
	for _, pts := range []uint64{3, 4} {
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		got, err := androiddevice.ReadPacket(r)
		if err != nil || got.PTS != pts {
			t.Fatalf("got %+v %v, want pts %d", got, err, pts)
		}
	}
	// Turned: a new session, and its scale follows the picture.
	ad.info = androiddevice.Device{Density: 420, Width: 1080, Height: 2400}
	ad.packet(androiddevice.Packet{Session: true, W: 1200, H: 540})
	ad.mu.Lock()
	scale := ad.scaleLocked()
	ad.mu.Unlock()
	if scale != 2.625*1200/2400 {
		t.Fatalf("scale %v", scale)
	}
	x, y, w, h := ad.px(100, 50)
	if w != 1200 || h != 540 || x != 131 || y != 66 {
		t.Fatalf("px: %d,%d in %dx%d", x, y, w, h)
	}
}
