// Package androiddevice finds the Android phones, tablets and TVs adb can
// reach from this Mac and drives them for Device panes
// (internal/daemon/androiddev.go):
//
//   - adb lists them (adb devices -l), says how each is connected, and
//     installs, launches and stops apps;
//   - scrcpy's server (scrcpy.go), pushed to the device and run with
//     app_process, streams its screen as H.264 and takes touches, keys,
//     text and the clipboard over a control socket.
//
// Emulators (adb's emulator-N) aren't Devices: they're simulator panes
// (internal/emulator).
package androiddevice

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Prefix marks a real Android device where a simulator's UDID would be (a
// pane's device_udid): "adb:SERIAL". The serial is adb's, an opaque string:
// a USB device's serial number, host:port for one connected over Wi-Fi, or
// an mDNS name for wireless debugging.
const Prefix = "adb:"

// IsDevice reports whether a device id names a real Android device.
func IsDevice(id string) bool { return strings.HasPrefix(id, Prefix) }

// Serial is the device a device id names.
func Serial(id string) string { return strings.TrimPrefix(id, Prefix) }

// IsEmulator reports whether an adb serial is an emulator's (a simulator
// pane's, not a Device's).
func IsEmulator(serial string) bool { return strings.HasPrefix(serial, "emulator-") }

// FindADB is adb: the SDK's (configured: the android-sdk key), else
// $ANDROID_HOME's or $ANDROID_SDK_ROOT's, else Android Studio's, else one on
// PATH or where Homebrew puts it. Empty if there's none.
func FindADB(configuredSDK string) string {
	home, _ := os.UserHomeDir()
	if rest, ok := strings.CutPrefix(configuredSDK, "~/"); ok {
		configuredSDK = filepath.Join(home, rest)
	}
	studio := filepath.Join(home, "Library", "Android", "sdk")
	if runtime.GOOS == "linux" {
		studio = filepath.Join(home, "Android", "Sdk")
	}
	for _, sdk := range []string{configuredSDK, os.Getenv("ANDROID_HOME"), os.Getenv("ANDROID_SDK_ROOT"), studio} {
		if p := filepath.Join(sdk, "platform-tools", "adb"); sdk != "" && isFile(p) {
			return p
		}
	}
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/adb", "/usr/local/bin/adb"} {
		if isFile(p) {
			return p
		}
	}
	return ""
}

// ErrNoADB: there's no adb on this Mac.
var ErrNoADB = errors.New("Hammock needs adb, from Android's SDK Platform-Tools: install Android Studio, or run brew install android-platform-tools")

// Device is an Android device adb knows.
type Device struct {
	Serial string `json:"serial"`
	// adb's state: device (ready), unauthorized (USB debugging not yet
	// allowed), offline, authorizing, connecting, "no permissions".
	State string `json:"state"`
	USB   bool   `json:"usb"` // by cable; else Wi-Fi
	// From adb devices -l, until Props fills in the rest.
	Model   string `json:"model"` // "Pixel 8"
	Product string `json:"-"`
	// What the person named it (Settings ▸ About), else its model.
	Name    string `json:"name"`
	OS      string `json:"os"`  // "15"
	SDK     int    `json:"sdk"` // 35
	TV      bool   `json:"tv"`
	Tablet  bool   `json:"tablet"`
	Density int    `json:"density"` // dpi: 420
	// The screen in pixels, in its natural orientation.
	Width, Height int `json:"-"`
}

// Connected reports whether it can be used now.
func (d Device) Connected() bool { return d.State == "device" }

// Platform is what a pane calls it: "Android" or "Android TV".
func (d Device) Platform() string {
	if d.TV {
		return "Android TV"
	}
	return "Android"
}

// Connection is how it's connected: "USB" or "Wi-Fi".
func (d Device) Connection() string {
	if d.USB {
		return "USB"
	}
	return "Wi-Fi"
}

// DisplayName is its name, else its model, else its serial.
func (d Device) DisplayName() string {
	for _, s := range []string{d.Name, d.Model} {
		if s != "" {
			return s
		}
	}
	return d.Serial
}

// Scale is pixels per dp (what simulator panes call points): 2.625 for a
// 420 dpi phone.
func (d Device) Scale() float64 {
	if d.Density > 0 {
		return float64(d.Density) / 160
	}
	return 2
}

// wifiSerial reports whether a serial is a network device's: host:port, or
// wireless debugging's mDNS service name.
func wifiSerial(s string) bool {
	return strings.Contains(s, "._adb-tls-connect._tcp") || strings.Contains(s, "._adb._tcp") || strings.LastIndex(s, ":") > 0
}

// ParseDevices reads adb devices -l: every device but emulators.
func ParseDevices(out string) []Device {
	var devs []Device
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "List of devices") || strings.HasPrefix(line, "*") || strings.HasPrefix(line, "adb ") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 || IsEmulator(f[0]) {
			continue
		}
		d := Device{Serial: f[0], State: f[1]}
		if f[1] == "no" && len(f) > 2 && f[2] == "permissions" {
			d.State = "no permissions"
		}
		usb := false
		for _, kv := range f[2:] {
			k, v, ok := strings.Cut(kv, ":")
			if !ok {
				continue
			}
			switch k {
			case "usb":
				usb = true
			case "model":
				d.Model = strings.ReplaceAll(v, "_", " ")
			case "product":
				d.Product = v
			}
		}
		d.USB = usb || !wifiSerial(d.Serial)
		devs = append(devs, d)
	}
	return devs
}

// ParseGetprop reads getprop's "[key]: [value]" lines.
func ParseGetprop(out string) map[string]string {
	props := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		k, v, ok := strings.Cut(line, "]: [")
		if !ok || !strings.HasPrefix(k, "[") || !strings.HasSuffix(v, "]") {
			continue
		}
		props[k[1:]] = v[:len(v)-1]
	}
	return props
}

// parseWM reads wm size's or wm density's output: the override if there's
// one (what the screen is set to), else the physical value.
func parseWM(out string) string {
	var physical, override string
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Physical size", "Physical density":
			physical = strings.TrimSpace(v)
		case "Override size", "Override density":
			override = strings.TrimSpace(v)
		}
	}
	if override != "" {
		return override
	}
	return physical
}

// propsMark separates the parts of the one shell command Props runs.
const propsMark = "__HMK__"

// propsCommand is what Props runs on the device, in one round trip.
const propsCommand = "getprop; echo " + propsMark + "; settings get global device_name; echo " + propsMark + "; wm density; echo " + propsMark + "; wm size"

// ApplyProps fills in a device from propsCommand's output.
func (d *Device) ApplyProps(out string) {
	parts := strings.Split(out, propsMark)
	for len(parts) < 4 {
		parts = append(parts, "")
	}
	p := ParseGetprop(parts[0])
	if m := p["ro.product.model"]; m != "" {
		d.Model = m
	}
	if m := p["ro.product.marketname"]; m != "" {
		d.Model = m // "Galaxy S24" rather than "SM-S921B"
	} else if m := p["ro.product.vendor.marketname"]; m != "" {
		d.Model = m
	}
	d.OS = p["ro.build.version.release"]
	d.SDK, _ = strconv.Atoi(p["ro.build.version.sdk"])
	ch := strings.Split(p["ro.build.characteristics"], ",")
	d.TV = slices.Contains(ch, "tv")
	d.Tablet = slices.Contains(ch, "tablet")
	if name := strings.TrimSpace(parts[1]); name != "" && name != "null" && !strings.Contains(name, "\n") {
		d.Name = name
	}
	if d.Name == "" {
		d.Name = d.Model
	}
	if v, err := strconv.Atoi(parseWM(parts[2])); err == nil {
		d.Density = v
	} else if v, err := strconv.Atoi(p["ro.sf.lcd_density"]); err == nil {
		d.Density = v
	}
	if w, h, ok := strings.Cut(parseWM(parts[3]), "x"); ok {
		d.Width, _ = strconv.Atoi(w)
		d.Height, _ = strconv.Atoi(h)
	}
}

// ADB runs adb for one device.
type ADB struct {
	Path   string // adb
	Serial string
}

// command is adb -s SERIAL args….
func (a ADB) command(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, a.Path, append([]string{"-s", a.Serial}, args...)...)
}

// Run runs adb -s SERIAL args… and returns its output; its error is adb's
// own message.
func (a ADB) Run(ctx context.Context, args ...string) (string, error) {
	if a.Path == "" {
		return "", ErrNoADB
	}
	out, err := a.command(ctx, args...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		if s == "" {
			s = err.Error()
		}
		return s, fmt.Errorf("adb %s: %s", args[0], oneLine(s))
	}
	return s, nil
}

// RunGlobal runs adb args… for no device in particular (adb devices -l).
func (a ADB) RunGlobal(ctx context.Context, args ...string) (string, error) {
	if a.Path == "" {
		return "", ErrNoADB
	}
	out, err := exec.CommandContext(ctx, a.Path, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("adb %s: %s", args[0], oneLine(firstNonBlank(string(out), err.Error())))
	}
	return string(out), nil
}

// Shell runs a command on the device: each argument is quoted for the
// device's shell (adb joins them with spaces for sh -c).
func (a ADB) Shell(ctx context.Context, args ...string) (string, error) {
	q := make([]string, len(args))
	for i, s := range args {
		q[i] = ShellQuote(s)
	}
	out, err := a.Run(ctx, "shell", strings.Join(q, " "))
	if err == nil && failed(out) {
		return out, fmt.Errorf("%s: %s", args[0], oneLine(out))
	}
	return out, err
}

// failed reports whether a shell command's output says it failed (adb
// shell's exit status isn't the command's on old devices).
func failed(out string) bool {
	for _, s := range []string{"Error:", "Exception", "Failure [", "Unknown command", "not found"} {
		if strings.Contains(out, s) {
			return true
		}
	}
	return false
}

// ShellQuote quotes s for the device's sh.
func ShellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,@%+", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// List is the devices adb knows now (but emulators), each connected one
// with its name, model and screen.
func List(ctx context.Context, adb string) ([]Device, error) {
	if adb == "" {
		return nil, ErrNoADB
	}
	out, err := exec.CommandContext(ctx, adb, "devices", "-l").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("adb devices: %s", oneLine(firstNonBlank(strings.TrimSpace(string(out)), err.Error())))
	}
	devs := ParseDevices(string(out))
	for i := range devs {
		if devs[i].Connected() {
			_ = devs[i].Props(ctx, adb)
		}
	}
	return devs, nil
}

// Props reads its name, model, Android version and screen from the device.
func (d *Device) Props(ctx context.Context, adb string) error {
	out, err := ADB{adb, d.Serial}.Run(ctx, "shell", propsCommand)
	if err != nil {
		return err
	}
	d.ApplyProps(out)
	return nil
}

// Screenshot is the screen as PNG.
func (a ADB) Screenshot(ctx context.Context) ([]byte, error) {
	if a.Path == "" {
		return nil, ErrNoADB
	}
	var stderr bytes.Buffer
	cmd := a.command(ctx, "exec-out", "screencap", "-p")
	cmd.Stderr = &stderr
	png, err := cmd.Output()
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		return nil, fmt.Errorf("screencap: %s", oneLine(firstNonBlank(stderr.String(), string(png), fmt.Sprint(err))))
	}
	return png, nil
}

// App is an installed app.
type App struct {
	Package string `json:"bundle_id"`
	Version string `json:"version,omitempty"`
}

// ParsePackages reads pm list packages [--show-versioncode].
func ParsePackages(out string) []App {
	var apps []App
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "package:")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		a := App{Package: f[0]}
		for _, kv := range f[1:] {
			if v, ok := strings.CutPrefix(kv, "versionCode:"); ok {
				a.Version = v
			}
		}
		apps = append(apps, a)
	}
	slices.SortFunc(apps, func(a, b App) int { return strings.Compare(a.Package, b.Package) })
	return apps
}

// Apps lists the apps installed on it: the person's (all: the system's too).
func (a ADB) Apps(ctx context.Context, all bool) ([]App, error) {
	args := []string{"pm", "list", "packages", "--show-versioncode"}
	if !all {
		args = append(args, "-3")
	}
	out, err := a.Shell(ctx, args...)
	if err != nil {
		// Before Android 9: no versions.
		args = slices.DeleteFunc(args, func(s string) bool { return s == "--show-versioncode" })
		if out, err = a.Shell(ctx, args...); err != nil {
			return nil, err
		}
	}
	return ParsePackages(out), nil
}

// Install installs an .apk (again, keeping its data); it returns the
// package it added, when it was new.
func (a ADB) Install(ctx context.Context, path string) (string, error) {
	if !strings.HasSuffix(strings.ToLower(path), ".apk") {
		return "", errors.New("install: the path of an .apk (build an App Bundle into one with bundletool)")
	}
	if !isFile(path) {
		return "", fmt.Errorf("install: no file at %s", path)
	}
	before, _ := a.Apps(ctx, false)
	out, err := a.Run(ctx, "install", "-r", path)
	if err != nil {
		return "", err
	}
	if !strings.Contains(out, "Success") {
		return "", fmt.Errorf("install: %s", oneLine(out))
	}
	after, _ := a.Apps(ctx, false)
	for _, app := range after {
		if !slices.ContainsFunc(before, func(b App) bool { return b.Package == app.Package }) {
			return app.Package, nil
		}
	}
	return "", nil
}

// validPackage reports whether s could be a package name (or
// package/activity), so it's never taken for an option.
func validPackage(s string) bool {
	return s != "" && !strings.HasPrefix(s, "-") && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '/' || r == '$')
	}) < 0
}

// Launch starts an app fresh by its package (or package/activity), with
// arguments for am start (extras: --es key value…).
func (a ADB) Launch(ctx context.Context, pkg string, args []string) error {
	if !validPackage(pkg) {
		return fmt.Errorf("launch: %q isn't an app's package name", pkg)
	}
	app, _, _ := strings.Cut(pkg, "/")
	if _, err := a.Shell(ctx, "am", "force-stop", app); err != nil {
		return err
	}
	component := ""
	if strings.Contains(pkg, "/") {
		component = pkg
	} else {
		out, err := a.Shell(ctx, "cmd", "package", "resolve-activity", "--brief", "-c", "android.intent.category.LAUNCHER", pkg)
		if err != nil {
			// Android before 7 has no resolve-activity. Monkey refuses to
			// run on a device without physical keys unless it sends it none.
			out, err := a.Shell(ctx, "monkey", "--pct-syskeys", "0", "-p", pkg, "-c", "android.intent.category.LAUNCHER", "1")
			if err == nil && strings.Contains(out, "No activities found") {
				err = fmt.Errorf("launch: %s has no app to open (is it installed?)", pkg)
			}
			return err
		}
		if component = launcherComponent(out); component == "" {
			return fmt.Errorf("launch: %s has no app to open (is it installed?)", pkg)
		}
	}
	_, err := a.Shell(ctx, append([]string{"am", "start", "-W", "-n", component}, args...)...)
	return err
}

// launcherComponent is the package/activity on the last line of
// resolve-activity --brief's output, or "" when it found none.
func launcherComponent(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); validPackage(last) && strings.Contains(last, "/") {
		return last
	}
	return ""
}

// Terminate stops an app.
func (a ADB) Terminate(ctx context.Context, pkg string) error {
	if !validPackage(pkg) {
		return fmt.Errorf("terminate: %q isn't an app's package name", pkg)
	}
	_, err := a.Shell(ctx, "am", "force-stop", pkg)
	return err
}

// Uninstall deletes an app and its data.
func (a ADB) Uninstall(ctx context.Context, pkg string) error {
	if !validPackage(pkg) {
		return fmt.Errorf("uninstall: %q isn't an app's package name", pkg)
	}
	out, err := a.Run(ctx, "uninstall", pkg)
	if err == nil && !strings.Contains(out, "Success") {
		err = fmt.Errorf("uninstall: %s", oneLine(out))
	}
	return err
}

// OpenURL opens a URL (a web page, or a deep link: in the app given, else
// whichever handles it).
func (a ADB) OpenURL(ctx context.Context, url, pkg string) error {
	args := []string{"am", "start", "-a", "android.intent.action.VIEW", "-d", url}
	if pkg != "" {
		if !validPackage(pkg) {
			return fmt.Errorf("open_url: %q isn't an app's package name", pkg)
		}
		args = append(args, pkg)
	}
	_, err := a.Shell(ctx, args...)
	return err
}

// Rotations are Android's user_rotation values, by sim_rotate's names.
var Rotations = map[string]int{"portrait": 0, "landscape-left": 1, "upside-down": 2, "landscape-right": 3}

// Rotation is how the screen is turned (user_rotation: 0–3).
func (a ADB) Rotation(ctx context.Context) int {
	out, err := a.Shell(ctx, "settings", "get", "system", "user_rotation")
	if n, perr := strconv.Atoi(strings.TrimSpace(out)); err == nil && perr == nil {
		return n & 3
	}
	return 0
}

// Rotate turns the screen (0–3: a quarter turn left each), and keeps it
// there (auto-rotate off).
func (a ADB) Rotate(ctx context.Context, rotation int) error {
	if _, err := a.Shell(ctx, "settings", "put", "system", "accelerometer_rotation", "0"); err != nil {
		return err
	}
	_, err := a.Shell(ctx, "settings", "put", "system", "user_rotation", strconv.Itoa(rotation&3))
	return err
}

// InputText types ASCII text with input text (no scrcpy): spaces as %s.
func (a ADB) InputText(ctx context.Context, text string) error {
	for _, r := range text {
		if r > 126 || (r < 32 && r != '\n') {
			return errors.New("type: only plain ASCII can be typed on this device without its screen stream")
		}
	}
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			if err := a.KeyEvent(ctx, KeyEnter); err != nil {
				return err
			}
		}
		if line == "" {
			continue
		}
		if _, err := a.Shell(ctx, "input", "text", strings.ReplaceAll(line, " ", "%s")); err != nil {
			return err
		}
	}
	return nil
}

// KeyEvent presses a key (an Android keycode) with input keyevent.
func (a ADB) KeyEvent(ctx context.Context, keycode int) error {
	_, err := a.Shell(ctx, "input", "keyevent", strconv.Itoa(keycode))
	return err
}

// Tap taps at a point, in pixels, with input tap.
func (a ADB) Tap(ctx context.Context, x, y int) error {
	_, err := a.Shell(ctx, "input", "tap", strconv.Itoa(x), strconv.Itoa(y))
	return err
}

// Swipe drags from one point to another, in pixels, over ms.
func (a ADB) Swipe(ctx context.Context, x, y, x2, y2, ms int) error {
	_, err := a.Shell(ctx, "input", "swipe", strconv.Itoa(x), strconv.Itoa(y), strconv.Itoa(x2), strconv.Itoa(y2), strconv.Itoa(max(ms, 1)))
	return err
}

// UIDump is the screen's view hierarchy, as uiautomator dumps it (XML).
func (a ADB) UIDump(ctx context.Context) (string, error) {
	if a.Path == "" {
		return "", ErrNoADB
	}
	out, err := a.command(ctx, "exec-out", "uiautomator", "dump", "/dev/tty").Output()
	s := string(out)
	if i := strings.Index(s, "<?xml"); i >= 0 {
		s = s[i:]
		if j := strings.LastIndex(s, "</hierarchy>"); j >= 0 {
			return s[:j+len("</hierarchy>")], nil
		}
	}
	if err == nil {
		err = errors.New(oneLine(firstNonBlank(s, "no hierarchy")))
	}
	return "", fmt.Errorf("uiautomator: %v", err)
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 300 {
		s = string([]rune(s)[:300]) + "…"
	}
	return s
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
