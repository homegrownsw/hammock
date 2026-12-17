package androiddevice

import (
	"bytes"
	"encoding/binary"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestParseDevices(t *testing.T) {
	out := `* daemon not running; starting now at tcp:5037
* daemon started successfully
List of devices attached
SERIAL0001             device usb:1-1 product:shiba model:Pixel_8 device:shiba transport_id:3
100.64.0.2:5555        device product:sunfish model:Pixel_4a device:sunfish transport_id:4
adb-SERIAL0002-AbCdEf._adb-tls-connect._tcp device product:tangorpro model:Pixel_Tablet device:tangorpro transport_id:5
emulator-5554          device product:sdk_gphone64_arm64 model:sdk_gphone64_arm64 device:emu64a transport_id:1
SERIAL0003             unauthorized usb:1-2 transport_id:6
SERIAL0004             offline transport_id:7
SERIAL0005             no permissions (missing udev rules? user is in the plugdev group); see [http://developer.android.com/tools/device.html] usb:1-3 transport_id:8

`
	got := ParseDevices(out)
	want := []Device{
		{Serial: "SERIAL0001", State: "device", USB: true, Model: "Pixel 8", Product: "shiba"},
		{Serial: "100.64.0.2:5555", State: "device", USB: false, Model: "Pixel 4a", Product: "sunfish"},
		{Serial: "adb-SERIAL0002-AbCdEf._adb-tls-connect._tcp", State: "device", USB: false, Model: "Pixel Tablet", Product: "tangorpro"},
		{Serial: "SERIAL0003", State: "unauthorized", USB: true},
		{Serial: "SERIAL0004", State: "offline", USB: true},
		{Serial: "SERIAL0005", State: "no permissions", USB: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseDevices:\n got %+v\nwant %+v", got, want)
	}
	if !got[0].Connected() || got[3].Connected() {
		t.Error("Connected")
	}
	if got[1].Connection() != "Wi-Fi" || got[0].Connection() != "USB" {
		t.Error("Connection")
	}
}

func TestApplyProps(t *testing.T) {
	out := strings.Join([]string{
		"[ro.build.characteristics]: [tv]\n[ro.build.version.release]: [14]\n[ro.build.version.sdk]: [34]\n[ro.product.model]: [SM-X000]\n[ro.product.marketname]: [Galaxy Example]\n[ro.sf.lcd_density]: [320]\n[weird line\n",
		"\nSam's TV\n",
		"\nPhysical density: 320\nOverride density: 280\n",
		"\nPhysical size: 1920x1080\n",
	}, propsMark)
	var d Device
	d.ApplyProps(out)
	if d.Model != "Galaxy Example" || d.Name != "Sam's TV" || d.OS != "14" || d.SDK != 34 || !d.TV || d.Tablet ||
		d.Density != 280 || d.Width != 1920 || d.Height != 1080 {
		t.Fatalf("ApplyProps: %+v", d)
	}
	if d.Platform() != "Android TV" {
		t.Error("Platform", d.Platform())
	}
	if s := d.Scale(); s != 1.75 {
		t.Error("Scale", s)
	}

	// No name set ("null"): its model; no override: the physical density.
	d = Device{}
	d.ApplyProps(strings.Join([]string{"[ro.product.model]: [Pixel 8]\n[ro.build.characteristics]: [nosdcard]\n", "null\n", "Physical density: 420\n", ""}, propsMark))
	if d.Name != "Pixel 8" || d.Density != 420 || d.TV || d.Platform() != "Android" {
		t.Fatalf("ApplyProps: %+v", d)
	}
}

func TestParsePackages(t *testing.T) {
	got := ParsePackages("package:org.example.b versionCode:12\npackage:org.example.a\n\njunk\n")
	want := []App{{Package: "org.example.a"}, {Package: "org.example.b", Version: "12"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"com.example.app":             "com.example.app",
		"https://example.com/a?b=c&d": "'https://example.com/a?b=c&d'",
		"it's":                        `'it'\''s'`,
		"":                            "''",
		"a b; rm -rf /":               "'a b; rm -rf /'",
	} {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %q, want %q", in, got, want)
		}
	}
	if validPackage("-rf") || validPackage("a b") || !validPackage("com.example.app/.Main") {
		t.Error("validPackage")
	}
}

func TestLauncherComponent(t *testing.T) {
	for in, want := range map[string]string{
		"priority=0 preferredOrder=0 match=0x108000 specificIndex=-1 isDefault=false\ncom.android.settings/.Settings\n": "com.android.settings/.Settings",
		"com.example.app/com.example.app.MainActivity":                                                                  "com.example.app/com.example.app.MainActivity",
		"No activity found": "",
		"":                  "",
	} {
		if got := launcherComponent(in); got != want {
			t.Errorf("launcherComponent(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIDs(t *testing.T) {
	if !IsDevice("adb:SERIAL") || IsDevice("ios:UDID") || Serial("adb:100.64.0.2:5555") != "100.64.0.2:5555" {
		t.Error("ids")
	}
}

func TestUsageKeycode(t *testing.T) {
	for usage, want := range map[int]int{4: 29, 29: 54, 30: 8, 38: 16, 39: 7, 40: KeyEnter, 42: KeyDel, 82: KeyDpadUp} {
		if got, ok := UsageKeycode(usage); !ok || got != want {
			t.Errorf("UsageKeycode(%d) = %d, %v; want %d", usage, got, ok, want)
		}
	}
	if _, ok := UsageKeycode(58); ok { // F1
		t.Error("F1 has no keycode here")
	}
}

func TestPackets(t *testing.T) {
	var stream bytes.Buffer
	in := []Packet{
		{Session: true, W: 1080, H: 2400},
		{Config: true, Data: []byte{0, 0, 0, 1, 0x67, 1, 2}},
		{Key: true, PTS: 123456, Data: []byte{0, 0, 0, 1, 0x65, 9}},
		{PTS: 1<<61 - 1, Data: []byte{}},
	}
	for _, p := range in {
		stream.Write(p.Encode())
	}
	// As the server writes them (doc/develop.md): a session's first bit;
	// a media packet's config and key flags.
	b := stream.Bytes()
	if b[0] != 0x80 || binary.BigEndian.Uint32(b[4:]) != 1080 || b[12]&0x40 == 0 || b[12+12+7]&0x20 == 0 {
		t.Fatalf("encoding: % x", b[:40])
	}
	for i, want := range in {
		got, err := ReadPacket(&stream)
		if err != nil {
			t.Fatal(err)
		}
		if want.Data == nil && !want.Session {
			want.Data = []byte{}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("packet %d: got %+v want %+v", i, got, want)
		}
	}
}

func TestControlMessages(t *testing.T) {
	// As scrcpy's client writes them (app/src/control_msg.c).
	touch := TouchMsg(ActionDown, 0x1234567887654321, 100, 200, 1080, 1920, 1)
	want := []byte{
		2, 0, // INJECT_TOUCH_EVENT, AMOTION_EVENT_ACTION_DOWN
		0x12, 0x34, 0x56, 0x78, 0x87, 0x65, 0x43, 0x21, // pointer id
		0, 0, 0, 100, 0, 0, 0, 200, // x, y
		0x04, 0x38, 0x07, 0x80, // 1080, 1920
		0xff, 0xff, // pressure
		0, 0, 0, 0, 0, 0, 0, 0, // action button, buttons
	}
	if !bytes.Equal(touch, want) {
		t.Errorf("touch:\n got % x\nwant % x", touch, want)
	}
	if k := KeycodeMsg(ActionUp, KeyEnter, 5, 0x41); !bytes.Equal(k, []byte{0, 1, 0, 0, 0, 66, 0, 0, 0, 5, 0, 0, 0, 0x41}) {
		t.Errorf("keycode: % x", k)
	}
	if m := TextMsgs("hello"); len(m) != 1 || !bytes.Equal(m[0], []byte{1, 0, 0, 0, 5, 'h', 'e', 'l', 'l', 'o'}) {
		t.Errorf("text: % x", m)
	}
	long := strings.Repeat("é", 200) // 400 bytes: split between characters
	m := TextMsgs(long)
	if len(m) != 2 || len(m[0]) != 5+300 || len(m[1]) != 5+100 {
		t.Errorf("long text: %d messages", len(m))
	}
	if c := SetClipboardMsg(0x0102030405060708, "hi", true); !bytes.Equal(c, []byte{9, 1, 2, 3, 4, 5, 6, 7, 8, 1, 0, 0, 0, 2, 'h', 'i'}) {
		t.Errorf("set clipboard: % x", c)
	}
	if !bytes.Equal(GetClipboardMsg(), []byte{8, 0}) || !bytes.Equal(ResetVideoMsg(), []byte{17}) {
		t.Error("get clipboard, reset video")
	}
	if PointerFinger != 0xfffffffffffffffe || PointerVirtual != 0xfffffffffffffffd {
		t.Error("pointer ids")
	}
}

func TestDeviceMessages(t *testing.T) {
	var b bytes.Buffer
	b.Write([]byte{0, 0, 0, 0, 3, 'a', 'b', 'c'})
	b.Write([]byte{1, 0, 0, 0, 0, 0, 0, 0, 7})
	b.Write([]byte{2, 0, 1, 0, 2, 9, 9})
	b.Write([]byte{0, 0, 0, 0, 0})
	for _, want := range []DeviceMsg{{Type: 0, Text: "abc"}, {Type: 1, Sequence: 7}, {Type: 2}, {Type: 0}} {
		got, err := ReadDeviceMsg(&b)
		if err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	}
	if _, err := ReadDeviceMsg(bytes.NewReader([]byte{42})); err == nil {
		t.Error("an unknown message should fail")
	}
}

func TestParseUI(t *testing.T) {
	dump := `<?xml version='1.0' encoding='UTF-8' standalone='yes' ?><hierarchy rotation="0">
<node index="0" text="" resource-id="" class="android.widget.FrameLayout" package="org.example" content-desc="" enabled="true" bounds="[0,0][1080,2400]">
<node index="0" text="Sign in" resource-id="org.example:id/go" class="android.widget.Button" package="org.example" content-desc="" clickable="true" enabled="true" bounds="[105,420][525,630]" />
</node></hierarchy>`
	roots, err := ParseUI(dump, 2.625)
	if err != nil {
		t.Fatal(err)
	}
	if len(roots) != 1 || len(roots[0].Children) != 1 {
		t.Fatalf("tree: %+v", roots)
	}
	b := roots[0].Children[0]
	if b.Type != "Button" || b.Label != "Sign in" || b.ID != "org.example:id/go" || !b.Clickable || b.Frame != [4]float64{40, 160, 160, 80} {
		t.Fatalf("button: %+v", b)
	}
	if e := ElementAt(roots, 50, 170); e == nil || e.Type != "Button" || e.Children != nil {
		t.Fatalf("ElementAt: %+v", e)
	}
	if e := ElementAt(roots, 10, 10); e == nil || e.Type != "FrameLayout" {
		t.Fatalf("ElementAt outside the button: %+v", e)
	}
}

// The server build.sh bundles is the version this client speaks.
func TestScrcpyVersionMatchesBuild(t *testing.T) {
	b, err := os.ReadFile("../../helpers/simulator/build.sh")
	if err != nil {
		t.Skip(err)
	}
	if !strings.Contains(string(b), `scrcpy_version="`+ScrcpyVersion+`"`) {
		t.Fatalf("helpers/simulator/build.sh doesn't bundle scrcpy %s", ScrcpyVersion)
	}
}
