package emulator

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/homegrownsw/hammock/internal/emulator/emupb"
)

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListAVDs(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "Pixel_9.ini"), "path="+filepath.Join(dir, "Pixel_9.avd")+"\ntarget=android-35\n")
	write(t, filepath.Join(dir, "Pixel_9.avd", "config.ini"),
		"avd.ini.displayname=Pixel 9\ntag.id=google_apis_playstore\nhw.lcd.width=1080\nhw.lcd.height=2424\nhw.lcd.density=420\n")
	write(t, filepath.Join(dir, "Fold.ini"), "path=/nowhere/Fold.avd\ntarget=android-35\n") // moved: found beside its .ini
	write(t, filepath.Join(dir, "Fold.avd", "config.ini"), "hw.sensor.hinge=yes\nhw.lcd.width=2208\nhw.lcd.height=1840\n")
	write(t, filepath.Join(dir, "TV.ini"), "path="+filepath.Join(dir, "TV.avd")+"\n")
	write(t, filepath.Join(dir, "TV.avd", "config.ini"), "tag.id=android-tv\nimage.sysdir.1=system-images/android-34/android-tv/arm64-v8a/\n")
	write(t, filepath.Join(dir, "Broken.ini"), "path=/nowhere\n") // no config: skipped

	avds := ListAVDs(dir)
	if len(avds) != 3 {
		t.Fatalf("got %d AVDs: %+v", len(avds), avds)
	}
	fold, pixel, tv := avds[0], avds[1], avds[2]
	if !fold.Foldable || fold.Display != "Fold" || fold.Platform() != PlatformAndroid {
		t.Errorf("fold: %+v", fold)
	}
	if pixel.Display != "Pixel 9" || pixel.API != "android-35" || pixel.Width != 1080 || pixel.Density != 420 || pixel.TV {
		t.Errorf("pixel: %+v", pixel)
	}
	if !tv.TV || tv.Platform() != PlatformAndroidTV {
		t.Errorf("tv: %+v", tv)
	}
}

func TestAVDDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANDROID_AVD_HOME", "")
	t.Setenv("ANDROID_USER_HOME", "")
	t.Setenv("ANDROID_EMULATOR_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	std, xdg := filepath.Join(home, ".android", "avd"), filepath.Join(home, ".local", "share", "android", "avd")
	// One AVD in each, and one in both: a pointer in the standard folder to
	// the XDG one's .avd, as people make by hand. The first folder's wins.
	write(t, filepath.Join(xdg, "Scores.ini"), "path="+filepath.Join(xdg, "Scores.avd")+"\n")
	write(t, filepath.Join(xdg, "Scores.avd", "config.ini"), "avd.ini.displayname=Scores\n")
	write(t, filepath.Join(std, "Scores.ini"), "path="+filepath.Join(xdg, "Scores.avd")+"\n")
	write(t, filepath.Join(std, "Pixel.ini"), "path="+filepath.Join(std, "Pixel.avd")+"\n")
	write(t, filepath.Join(std, "Pixel.avd", "config.ini"), "avd.ini.displayname=Pixel\n")

	dirs := AVDDirs()
	if !slices.Equal(dirs, []string{std, xdg}) {
		t.Fatalf("dirs = %v", dirs)
	}
	var got []string
	for _, a := range ListAVDs(dirs...) {
		got = append(got, a.Name+" in "+a.Dir)
	}
	if want := []string{"Pixel in " + std, "Scores in " + std}; !slices.Equal(got, want) {
		t.Errorf("AVDs = %v, want %v", got, want)
	}

	// ANDROID_USER_HOME comes first; XDG_DATA_HOME moves the fallback.
	t.Setenv("ANDROID_USER_HOME", "/u")
	t.Setenv("XDG_DATA_HOME", "/x")
	if dirs := AVDDirs(); !slices.Equal(dirs, []string{"/u/avd", std, "/x/android/avd"}) {
		t.Errorf("dirs = %v", dirs)
	}
}

func TestListRunning(t *testing.T) {
	dir := t.TempDir()
	me := os.Getpid()
	write(t, filepath.Join(dir, fmt.Sprintf("pid_%d.ini", me)),
		"avd.id=Pixel_9\ngrpc.port=8554\ngrpc.token=abc\nport.serial=5554\n")
	write(t, filepath.Join(dir, "pid_999999.ini"), "avd.id=Gone\ngrpc.port=8556\n") // its process has gone
	rs := ListRunning(dir)
	if len(rs) != 1 {
		t.Fatalf("got %+v", rs)
	}
	r := rs[0]
	if r.AVD != "Pixel_9" || !r.Reachable() || r.ADBSerial() != "emulator-5554" || r.JWT {
		t.Errorf("%+v", r)
	}
	// Studio's: signed tokens, no token of its own.
	write(t, filepath.Join(dir, fmt.Sprintf("pid_%d.ini", me)), "avd.id=Pixel_9\ngrpc.port=8554\ngrpc.jwks=/x/jwks\n")
	if r, ok := RunningAVD(dir, "Pixel_9"); !ok || r.Reachable() || !r.JWT {
		t.Errorf("studio's: %+v %v", r, ok)
	}
}

func TestHelperEmulator(t *testing.T) {
	if os.Getenv("HMK_TEST_EMULATOR") == "" {
		t.Skip("run by TestStop")
	}
	time.Sleep(time.Minute)
}

// Stop ends the emulator it's given, and touches nothing (no adb, no signal)
// when its pid has gone to another emulator or another program since.
func TestStop(t *testing.T) {
	sdk, dir := t.TempDir(), t.TempDir()
	calls := filepath.Join(sdk, "calls")
	os.MkdirAll(filepath.Join(sdk, "platform-tools"), 0o755)
	adb := "#!/bin/sh\necho \"$@\" >> '" + calls + "'\nkill $(cat '" + sdk + "/pid')\n"
	if err := os.WriteFile(filepath.Join(sdk, "platform-tools", "adb"), []byte(adb), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(name string) (int, chan error) {
		b, err := os.ReadFile(os.Args[0])
		if err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(t.TempDir(), name)
		os.WriteFile(exe, b, 0o755)
		cmd := exec.Command(exe, "-test.run=^TestHelperEmulator$")
		cmd.Env = append(os.Environ(), "HMK_TEST_EMULATOR=1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() { cmd.Process.Kill() })
		write(t, filepath.Join(dir, fmt.Sprintf("pid_%d.ini", cmd.Process.Pid)),
			"avd.id="+name+"\ngrpc.port=8554\ngrpc.token=abc\nport.serial=5554\n")
		return cmd.Process.Pid, done
	}
	running := func(done chan error) bool {
		select {
		case <-done:
			return false
		case <-time.After(300 * time.Millisecond):
			return true
		}
	}

	_, done := run("someone-elses")
	other, _ := RunningAVD(dir, "someone-elses")
	if !other.Started.IsZero() {
		t.Errorf("another program's start is given: %+v", other)
	}
	Stop(sdk, other)
	if !running(done) {
		t.Error("stopped another program")
	}

	pid, done := run("qemu-system-test")
	write(t, filepath.Join(sdk, "pid"), fmt.Sprint(pid))
	emu, ok := RunningAVD(dir, "qemu-system-test")
	if !ok || emu.Started.IsZero() || !emu.SameProcess(pid, emu.Started) {
		t.Fatalf("the emulator: %+v %v", emu, ok)
	}
	before := emu
	before.Started = emu.Started.Add(-time.Hour)
	Stop(sdk, before)
	if !running(done) {
		t.Fatal("stopped the emulator that has the pid now")
	}
	if b, _ := os.ReadFile(calls); len(b) > 0 {
		t.Fatalf("adb was asked: %s", b)
	}
	Stop(sdk, emu)
	if running(done) {
		t.Error("still running")
	}
	if b, _ := os.ReadFile(calls); strings.TrimSpace(string(b)) != "-s emulator-5554 emu kill" {
		t.Errorf("adb: %q", b)
	}
}

func TestDeviceIDs(t *testing.T) {
	if !IsAVD("avd:Pixel_9") || IsAVD("00000000-0000-4000-8000-000000000001") || AVDName("avd:Pixel_9") != "Pixel_9" {
		t.Fatal("avd ids")
	}
}

// TestLive boots an AVD and drives it: HMK_EMULATOR_TEST=<avd name> (it's
// shut down after).
func TestLive(t *testing.T) {
	avd := os.Getenv("HMK_EMULATOR_TEST")
	if avd == "" {
		t.Skip("set HMK_EMULATOR_TEST to an AVD's name")
	}
	info, ok := FindAVD(AVDDirs(), avd)
	if !ok {
		t.Fatalf("no AVD named %s", avd)
	}
	sdk := SDKDir("")
	log, _ := os.Create(cmp.Or(os.Getenv("HMK_EMULATOR_LOG"), filepath.Join(t.TempDir(), "emu.log")))
	if _, err := Boot(sdk, info, log); err != nil {
		t.Fatal(err)
	}
	r, err := WaitRunning(DiscoveryDir(), avd, 2*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer Stop(sdk, r)
	c, err := Dial(r)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	for {
		st, err := c.Status(ctx)
		if err == nil && st.Booted {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("never booted: %v", err)
		}
		time.Sleep(time.Second)
	}
	fr, err := NewFrames(filepath.Join(t.TempDir(), "frames"), 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	defer fr.Close()
	got := make(chan [2]int, 1024)
	sctx, scancel := context.WithTimeout(ctx, 6*time.Second)
	defer scancel()
	streamed := make(chan error, 1)
	go func() {
		streamed <- c.StreamFrames(sctx, fr, func(w, h int, seq uint32) {
			select {
			case got <- [2]int{w, h}:
			default:
			}
		})
	}()
	time.Sleep(time.Second)
	for i := 0; i < 4; i++ {
		_ = c.Key(ctx, map[bool]string{true: "ArrowDown", false: "ArrowUp"}[i%2 == 0], KeyPress)
		time.Sleep(400 * time.Millisecond)
	}
	<-sctx.Done()
	t.Log("stream:", <-streamed)
	if len(got) < 2 {
		t.Fatalf("%d frames", len(got))
	}
	size := <-got
	t.Logf("%d frames, %dx%d", len(got)+1, size[0], size[1])
	// The clipboard both ways, and a tap (fingers down and up).
	if err := c.SetClipboard(ctx, "hammock-clip"); err != nil {
		t.Fatal(err)
	}
	if text, err := c.Clipboard(ctx); err != nil || text != "hammock-clip" {
		t.Fatalf("clipboard: %q %v", text, err)
	}
	if err := c.Touches(ctx, Touch{ID: 1, X: 100, Y: 100, Pressure: 1}); err != nil {
		t.Fatal(err)
	}
	if err := c.Touches(ctx, Touch{ID: 1, X: 100, Y: 100}); err != nil {
		t.Fatal(err)
	}
	if turn, err := c.Rotation(ctx); err != nil || turn != 0 {
		t.Fatalf("rotation: %v %v", turn, err)
	}
	if png, w, h, err := c.Screenshot(ctx); err != nil || len(png) == 0 {
		t.Fatalf("screenshot: %v", err)
	} else {
		t.Logf("screenshot %dx%d, %d bytes", w, h, len(png))
	}
}

func TestSDKDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	if d := SDKDir(""); d != "" && !strings.HasPrefix(d, home) {
		t.Fatalf("no SDK anywhere: got %q", d)
	}
	sdk := filepath.Join(home, "sdks", "android")
	write(t, filepath.Join(sdk, "emulator", "emulator"), "")
	if d := SDKDir("~/sdks/android"); d != sdk {
		t.Fatalf("configured with ~: got %q, want %q", d, sdk)
	}
	t.Setenv("ANDROID_HOME", sdk)
	if d := SDKDir(""); d != sdk {
		t.Fatalf("ANDROID_HOME: got %q", d)
	}
}

func TestHasKeyboard(t *testing.T) {
	status := func(entries ...string) *emupb.EmulatorStatus {
		l := &emupb.EntryList{}
		for i := 0; i < len(entries); i += 2 {
			l.Entry = append(l.Entry, &emupb.Entry{Key: entries[i], Value: entries[i+1]})
		}
		return &emupb.EmulatorStatus{HardwareConfig: l}
	}
	for _, c := range []struct {
		st   *emupb.EmulatorStatus
		want bool
	}{
		{status("hw.lcd.width", "1080", "hw.keyboard", "no"), false},
		{status("hw.keyboard", "false"), false},
		{status("hw.keyboard", "true"), true},
		{status("hw.keyboard", "yes"), true},
		{status("hw.lcd.width", "1080"), true}, // not said: as before
		{&emupb.EmulatorStatus{}, true},
	} {
		if got := HasKeyboard(c.st); got != c.want {
			t.Errorf("HasKeyboard(%v) = %v, want %v", c.st.GetHardwareConfig(), got, c.want)
		}
	}
}
