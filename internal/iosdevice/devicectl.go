// Package iosdevice finds the iPhones and iPads paired with this Mac and
// drives them for Device panes (internal/daemon/device.go):
//
//   - devicectl (Xcode's command-line tool for CoreDevice) lists them, says
//     how each is connected, installs and launches apps, and takes
//     screenshots before Hammock Helper is running;
//   - Hammock Helper (helpers/simulator/runner), an XCTest UI-test runner
//     built and signed on this Mac with the person's own Apple developer
//     team (setup.go), does what devicectl can't: touches, buttons, typing,
//     the screen's accessibility tree and quick screenshots (runner.go).
//
// The helper is reached over CoreDevice's tunnel to the device (a private
// IPv6 link, over USB or Wi-Fi, that only this Mac has), and answers only a
// connection that brings the token it was started with.
package iosdevice

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Prefix marks a real iOS device where a simulator's UDID would be (a
// pane's device_udid): "ios:00008130-…".
const Prefix = "ios:"

// IsDevice reports whether a device id names a real iOS device.
func IsDevice(id string) bool { return strings.HasPrefix(id, Prefix) }

// UDID is the device a device id names.
func UDID(id string) string { return strings.TrimPrefix(id, Prefix) }

// Device is an iPhone, iPad or Apple TV paired with this Mac, as devicectl sees it.
type Device struct {
	UDID       string `json:"udid"`
	Identifier string `json:"-"` // CoreDevice's own id
	Name       string `json:"name"`
	Model      string `json:"model"`    // "iPhone 15 Pro Max"
	Platform   string `json:"platform"` // "iOS" (iPhone), "iPadOS", "tvOS"
	OS         string `json:"os"`       // "27.2.1"
	// Wired (USB), Wi-Fi ("localNetwork"), or empty: not reachable now.
	Transport string `json:"transport"`
	// connected, disconnected, unavailable (CoreDevice's tunnel to it).
	Tunnel string `json:"-"`
	// Paired with this Mac (trusted).
	Paired        bool `json:"paired"`
	DeveloperMode bool `json:"developer_mode"`
}

// Connected reports whether the device can be reached now.
func (d Device) Connected() bool { return d.Transport != "" && d.Tunnel != "unavailable" }

// USB reports whether it's connected by cable: its screen can be shown live.
func (d Device) USB() bool { return d.Transport == "wired" }

// Kind is what to call it: "iPhone", "iPad", "Apple TV".
func (d Device) Kind() string {
	switch d.Platform {
	case "iPadOS":
		return "iPad"
	case "tvOS":
		return "Apple TV"
	}
	return "iPhone"
}

// Available reports whether Xcode's devicectl is on this Mac.
func Available() bool {
	_, err := exec.LookPath("xcrun")
	return err == nil && (fileExists("/var/db/xcode_select_link") || fileExists("/Applications/Xcode.app"))
}

// devicectl runs xcrun devicectl args… --json-output, and decodes its
// result into out (nil: ignore it). Its error, when it fails, is
// devicectl's own message.
func devicectl(ctx context.Context, out any, args ...string) error {
	f, err := os.CreateTemp("", "hmk-devicectl-*.json")
	if err != nil {
		return err
	}
	path := f.Name()
	f.Close()
	defer os.Remove(path)
	cmd := exec.CommandContext(ctx, "xcrun", append(append([]string{"devicectl"}, args...), "--json-output", path, "--quiet")...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	b, _ := os.ReadFile(path)
	var env struct {
		Error *struct {
			UserInfo struct {
				Desc struct {
					String string `json:"string"`
				} `json:"NSLocalizedDescription"`
				Reason struct {
					String string `json:"string"`
				} `json:"NSLocalizedFailureReason"`
			} `json:"userInfo"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if len(b) > 0 {
		_ = json.Unmarshal(b, &env)
	}
	if env.Error != nil {
		msg := strings.TrimSpace(env.Error.UserInfo.Desc.String)
		if r := strings.TrimSpace(env.Error.UserInfo.Reason.String); r != "" && !strings.Contains(msg, r) {
			msg = strings.TrimSpace(msg + " " + r)
		}
		return errors.New(cmp.Or(msg, "devicectl failed"))
	}
	if runErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 && len(msg) > 400 {
			msg = msg[i+1:]
		}
		return fmt.Errorf("devicectl: %s", cmp.Or(msg, runErr.Error()))
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

type ctlDevice struct {
	Identifier           string `json:"identifier"`
	ConnectionProperties struct {
		PairingState    string `json:"pairingState"`
		TransportType   string `json:"transportType"`
		TunnelState     string `json:"tunnelState"`
		TunnelIPAddress string `json:"tunnelIPAddress"`
	} `json:"connectionProperties"`
	DeviceProperties struct {
		Name                string `json:"name"`
		DeveloperModeStatus string `json:"developerModeStatus"`
		OSVersionNumber     string `json:"osVersionNumber"`
	} `json:"deviceProperties"`
	HardwareProperties struct {
		UDID          string `json:"udid"`
		Platform      string `json:"platform"`
		DeviceType    string `json:"deviceType"`
		MarketingName string `json:"marketingName"`
		Reality       string `json:"reality"`
	} `json:"hardwareProperties"`
}

func (c ctlDevice) device() (Device, bool) {
	hp := c.HardwareProperties
	if hp.Reality != "physical" || (hp.Platform != "iOS" && hp.Platform != "tvOS") || hp.UDID == "" {
		return Device{}, false // simulators, watches, Vision Pro
	}
	platform := hp.Platform
	if hp.DeviceType == "iPad" {
		platform = "iPadOS"
	}
	cp := c.ConnectionProperties
	transport := cp.TransportType
	if transport == "sameMachine" {
		transport = ""
	}
	return Device{
		UDID: hp.UDID, Identifier: c.Identifier, Name: c.DeviceProperties.Name, Model: cmp.Or(hp.MarketingName, hp.DeviceType),
		Platform: platform, OS: c.DeviceProperties.OSVersionNumber, Transport: transport, Tunnel: cp.TunnelState,
		Paired: cp.PairingState == "paired", DeveloperMode: c.DeviceProperties.DeveloperModeStatus == "enabled",
	}, true
}

// List lists the iPhones, iPads and Apple TVs this Mac knows, connected or not.
func List(ctx context.Context) ([]Device, error) {
	var r struct {
		Devices []ctlDevice `json:"devices"`
	}
	if err := devicectl(ctx, &r, "list", "devices"); err != nil {
		return nil, err
	}
	var out []Device
	for _, c := range r.Devices {
		if d, ok := c.device(); ok {
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b Device) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

// Details looks at one device now, connecting to it: its state, and the
// address of CoreDevice's tunnel to it, which changes each time the tunnel
// is made again (a cable plugged in, the Mac waking).
func Details(ctx context.Context, udid string) (Device, string, error) {
	var c ctlDevice
	if err := devicectl(ctx, &c, "device", "info", "details", "--device", udid); err != nil {
		return Device{}, "", err
	}
	d, ok := c.device()
	if !ok {
		return Device{}, "", fmt.Errorf("%s isn't an iPhone, iPad or Apple TV", udid)
	}
	return d, c.ConnectionProperties.TunnelIPAddress, nil
}

// Locked reports whether the device needs its passcode now.
func Locked(ctx context.Context, udid string) (bool, error) {
	var r struct {
		PasscodeRequired bool `json:"passcodeRequired"`
	}
	err := devicectl(ctx, &r, "device", "info", "lockState", "--device", udid)
	return r.PasscodeRequired, err
}

// Screenshot takes a PNG of the device's screen through devicectl (slow:
// a second or two; Hammock Helper's are quicker).
func Screenshot(ctx context.Context, udid string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "hmk-shot-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "shot.png")
	if err := devicectl(ctx, nil, "device", "capture", "screenshot", "--device", udid, "--destination", path); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// App is an app installed on a device.
type App struct {
	BundleID  string `json:"bundle_id"`
	Name      string `json:"name"`
	Version   string `json:"version,omitempty"`
	URL       string `json:"-"` // where it's installed, file:///private/var/containers/…/X.app/
	Removable bool   `json:"-"`
}

// Apps lists the device's apps (the ones people installed; with all, Apple's too).
func Apps(ctx context.Context, udid string, all bool) ([]App, error) {
	var r struct {
		Apps []struct {
			BundleIdentifier string `json:"bundleIdentifier"`
			Name             string `json:"name"`
			Version          string `json:"bundleVersion"`
			URL              string `json:"url"`
			Removable        bool   `json:"removable"`
			Hidden           bool   `json:"hidden"`
			BuiltByDeveloper bool   `json:"builtByDeveloper"`
		} `json:"apps"`
	}
	args := []string{"device", "info", "apps", "--device", udid}
	if all {
		args = append(args, "--include-all-apps")
	}
	if err := devicectl(ctx, &r, args...); err != nil {
		return nil, err
	}
	var out []App
	for _, a := range r.Apps {
		if a.Hidden {
			continue
		}
		out = append(out, App{BundleID: a.BundleIdentifier, Name: a.Name, Version: a.Version, URL: a.URL, Removable: a.Removable})
	}
	slices.SortFunc(out, func(a, b App) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// Install installs a built .app (or .ipa) and returns its bundle id.
func Install(ctx context.Context, udid, path string) (string, error) {
	if err := checkArg("", path); err != nil {
		return "", err
	}
	var r struct {
		InstalledApplications []struct {
			BundleID string `json:"bundleID"`
		} `json:"installedApplications"`
	}
	if err := devicectl(ctx, &r, "device", "install", "app", "--device", udid, path); err != nil {
		return "", err
	}
	if len(r.InstalledApplications) > 0 {
		return r.InstalledApplications[0].BundleID, nil
	}
	return "", nil
}

// Uninstall removes an app.
func Uninstall(ctx context.Context, udid, bundleID string) error {
	if err := checkArg(bundleID, ""); err != nil {
		return err
	}
	return devicectl(ctx, nil, "device", "uninstall", "app", "--device", udid, bundleID)
}

// Launch opens an app (bringing it to the front, started again if
// terminate), with arguments; url, if set, is opened in it (a deep link).
func Launch(ctx context.Context, udid, bundleID string, terminate bool, url string, args []string) error {
	if err := checkArg(bundleID, ""); err != nil {
		return err
	}
	a := []string{"device", "process", "launch", "--device", udid}
	if terminate {
		a = append(a, "--terminate-existing")
	}
	if url != "" {
		a = append(a, "--payload-url", url)
	}
	a = append(a, bundleID)
	if len(args) > 0 {
		a = append(append(a, "--"), args...)
	}
	return devicectl(ctx, nil, a...)
}

// Terminate ends an app's process, if it's running.
func Terminate(ctx context.Context, udid, bundleID string) error {
	if err := checkArg(bundleID, ""); err != nil {
		return err
	}
	apps, err := Apps(ctx, udid, true)
	if err != nil {
		return err
	}
	prefix := ""
	for _, a := range apps {
		if a.BundleID == bundleID {
			prefix = strings.TrimPrefix(a.URL, "file://")
		}
	}
	if prefix == "" {
		return fmt.Errorf("no app %s on the device", bundleID)
	}
	var r struct {
		RunningProcesses []struct {
			PID        int    `json:"processIdentifier"`
			Executable string `json:"executable"`
		} `json:"runningProcesses"`
	}
	if err := devicectl(ctx, &r, "device", "info", "processes", "--device", udid); err != nil {
		return err
	}
	for _, p := range r.RunningProcesses {
		if strings.HasPrefix(strings.TrimPrefix(p.Executable, "file://"), prefix) {
			return devicectl(ctx, nil, "device", "process", "terminate", "--device", udid, "--pid", fmt.Sprint(p.PID))
		}
	}
	return nil // not running
}

// Pasteboard reads the device's clipboard as text.
func Pasteboard(ctx context.Context, udid string) (string, error) {
	cmd := exec.CommandContext(ctx, "xcrun", "devicectl", "device", "pasteboard", "paste", "--device", udid, "--quiet")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("devicectl: %s", cmp.Or(strings.TrimSpace(stderr.String()), err.Error()))
	}
	return string(out), nil
}

// SetPasteboard puts text on the device's clipboard.
func SetPasteboard(ctx context.Context, udid, text string) error {
	cmd := exec.CommandContext(ctx, "xcrun", "devicectl", "device", "pasteboard", "copy", "--device", udid, "--quiet")
	cmd.Stdin = strings.NewReader(text)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("devicectl: %s", cmp.Or(strings.TrimSpace(stderr.String()), err.Error()))
	}
	return nil
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// SetOrientation turns the device (portrait, portraitUpsideDown,
// landscapeLeft, landscapeRight), as apps see it.
func SetOrientation(ctx context.Context, udid, orientation string) error {
	return devicectl(ctx, nil, "device", "orientation", "set", "--device", udid, orientation)
}

var reBundleID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

// checkArg refuses what devicectl would read as an option, or a bundle id
// that isn't one.
func checkArg(bundleID, path string) error {
	if bundleID != "" && !reBundleID.MatchString(bundleID) {
		return fmt.Errorf("%q isn't a bundle id", bundleID)
	}
	if strings.HasPrefix(path, "-") {
		return fmt.Errorf("%q isn't a path", path)
	}
	return nil
}
