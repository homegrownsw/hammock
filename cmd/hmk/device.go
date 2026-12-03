package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/homegrownsw/hammock/internal/client"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// listedDevice is a real device as device_list gives it.
type listedDevice struct {
	ID         string `json:"id"`   // "ios:UDID", "adb:SERIAL"
	UDID       string `json:"udid"` // or adb's serial
	Platform   string `json:"platform"`
	State      string `json:"state"` // an Android device adb can't use: unauthorized, offline…
	Name       string `json:"name"`
	Model      string `json:"model"`
	OS         string `json:"os"`
	Connected  bool   `json:"connected"`
	Connection string `json:"connection"`
	PaneID     string `json:"pane_id"`
	UsedBy     string `json:"used_by"`
	Until      string `json:"until"`
}

func listDevices(call caller) ([]listedDevice, error) {
	r, err := simCall(call, "", "device_list", nil)
	if err != nil {
		return nil, err
	}
	var devs []listedDevice
	err = json.Unmarshal([]byte(r.GetJson()), &devs)
	return devs, err
}

// devicePaneIs reports whether a Device pane shows the device ref names: by
// its name, its id ("ios:UDID", "adb:SERIAL"), or its UDID or serial alone.
func devicePaneIs(p *pb.Pane, ref string) bool {
	if ref == "" {
		return false
	}
	_, bare, _ := strings.Cut(p.DeviceUdid, ":")
	return strings.EqualFold(p.Title, ref) || strings.EqualFold(p.DeviceUdid, ref) || strings.EqualFold(bare, ref)
}

// devicePaneID is the Device pane showing a device (by name, id, UDID,
// serial or the pane's own id), if one does.
func devicePaneID(w *world, ref string) (string, error) {
	if p := w.panes[ref]; p != nil && p.DevicePhysical {
		return p.Id, nil
	}
	var found []string
	for _, p := range w.panes {
		if p.DevicePhysical && (devicePaneIs(p, ref) || ref == "") {
			found = append(found, p.Id)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		if pid, err := w.resolve(ref, "pane"); err == nil && w.panes[pid].DevicePhysical {
			return pid, nil
		}
		return "", fmt.Errorf("no Device pane shows %q: open one with hmk device open", ref)
	}
	return "", errors.New("several Device panes are open: name the device")
}

func runDevice(w *world, call caller, args []string) error {
	usage := errors.New(`usage: hmk device [list]                       your iPhones, iPads and Android devices (real devices, not simulators)
       hmk device open DEVICE [--group GROUP] [--split PANE [--down]]   show one in a Device pane
       hmk device shot DEVICE [FILE.png]        a screenshot (in points to FILE; else where macOS saves them)
       hmk device tap DEVICE X Y                (points, as in a screenshot)
       hmk device swipe DEVICE X Y X2 Y2
       hmk device type DEVICE TEXT
       hmk device button DEVICE home|lock|volume_up|volume_down, siri (iPhone), back|recents (Android)
       hmk device rotate DEVICE left|right|portrait|upside-down|landscape-left|landscape-right
       hmk device screen DEVICE [BUNDLE_ID]     what's on screen, as its accessibility tree (JSON)
       hmk device apps DEVICE
       hmk device install DEVICE PATH.app|PATH.ipa|PATH.apk
       hmk device launch|terminate|uninstall DEVICE BUNDLE_ID|PACKAGE
       hmk device url DEVICE URL [BUNDLE_ID|PACKAGE]   a web page in its browser, or a deep link in the app
       hmk device clipboard DEVICE [TEXT|-]     with no TEXT, prints its clipboard
       hmk device agents DEVICE on|off         whether agents can ask to use it
       hmk device end DEVICE                   end an agent's use of it
DEVICE is its name, UDID (an iPhone's), serial (an Android device's) or its pane; with one Device pane open it can be "".`)
	sub := "list"
	if len(args) > 1 {
		sub = args[1]
	}
	if sub == "list" {
		devs, err := listDevices(call)
		if err != nil {
			return err
		}
		for _, d := range devs {
			state := map[bool]string{true: d.Connection, false: cmp.Or(d.State, "not connected")}[d.Connected]
			if d.UsedBy != "" {
				state += ", used by " + d.UsedBy + " until " + d.Until
			}
			fmt.Printf("%s  %-28s %-22s %-10s %-8s %s\n", d.UDID, d.Name, d.Model, cmp.Or(d.Platform, "iOS"), d.OS, state)
		}
		return nil
	}
	if len(args) < 3 {
		return usage
	}
	if sub == "open" {
		devs, err := listDevices(call)
		if err != nil {
			return err
		}
		var dev *listedDevice
		for i, d := range devs {
			if strings.EqualFold(d.Name, args[2]) || strings.EqualFold(d.UDID, args[2]) || strings.EqualFold(d.ID, args[2]) {
				dev = &devs[i]
			}
		}
		if dev == nil {
			return fmt.Errorf("no device %q (hmk device list)", args[2])
		}
		spec := &pb.PaneSpec{Simulator: cmp.Or(dev.ID, "ios:"+dev.UDID), CreatedByPaneId: paneEnv("PANE_ID")}
		var m *pb.ClientMessage
		if pref := flagValue(args, "--split"); pref != "" {
			pid, err := w.resolve(pref, "pane")
			if err != nil {
				return err
			}
			dir := pb.Split_DIRECTION_HORIZONTAL
			if hasFlag(args, "--down") {
				dir = pb.Split_DIRECTION_VERTICAL
			}
			m = &pb.ClientMessage{Msg: &pb.ClientMessage_CreatePane{CreatePane: &pb.CreatePane{SplitPaneId: pid, Direction: dir, Spec: spec}}}
		} else {
			sid, err := w.browserGroup(flagValue(args, "--group"))
			if err != nil {
				return err
			}
			m = &pb.ClientMessage{Msg: &pb.ClientMessage_CreateTab{CreateTab: &pb.CreateTab{GroupId: sid, Pane: spec}}}
		}
		r, err := call(m)
		if err != nil {
			return err
		}
		fmt.Println(client.CreatedID(r))
		return nil
	}
	pid, err := devicePaneID(w, args[2])
	if err != nil {
		return err
	}
	rest := args[3:]
	need := func(n int) error {
		if len(rest) < n {
			return usage
		}
		return nil
	}
	num := func(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }
	print := func(r *pb.SimulatorResult, err error) error {
		if err != nil {
			return err
		}
		fmt.Println(r.GetJson())
		return nil
	}
	switch sub {
	case "shot":
		return simShot(w, call, append([]string{pid}, rest...), usage)
	case "tap":
		if err := need(2); err != nil {
			return err
		}
		_, err = simCall(call, pid, "tap", map[string]float64{"x": num(rest[0]), "y": num(rest[1])})
	case "swipe":
		if err := need(4); err != nil {
			return err
		}
		_, err = simCall(call, pid, "swipe", map[string]float64{"x": num(rest[0]), "y": num(rest[1]), "x2": num(rest[2]), "y2": num(rest[3])})
	case "type":
		_, err = simCall(call, pid, "text", map[string]string{"text": strings.Join(rest, " ")})
	case "button":
		if err := need(1); err != nil {
			return err
		}
		_, err = simCall(call, pid, "button", map[string]string{"name": rest[0]})
	case "rotate":
		if err := need(1); err != nil {
			return err
		}
		_, err = simCall(call, pid, "rotate", map[string]string{"value": rest[0]})
	case "screen":
		bundle := ""
		if len(rest) > 0 {
			bundle = rest[0]
		}
		return print(simCall(call, pid, "tree", map[string]string{"bundle": bundle}))
	case "apps":
		return print(simCall(call, pid, "apps", nil))
	case "install":
		if err := need(1); err != nil {
			return err
		}
		return print(simCall(call, pid, "install", map[string]string{"path": rest[0]}))
	case "launch", "terminate", "uninstall":
		if err := need(1); err != nil {
			return err
		}
		_, err = simCall(call, pid, sub, map[string]any{"app": rest[0], "args": rest[1:]})
	case "url":
		if err := need(1); err != nil {
			return err
		}
		a := map[string]string{"url": rest[0]}
		if len(rest) > 1 {
			a["app"] = rest[1]
		}
		_, err = simCall(call, pid, "open_url", a)
	case "clipboard":
		return simClipboard(call, pid, rest, os.Stdin, os.Stdout)
	case "agents":
		if err := need(1); err != nil || (rest[0] != "on" && rest[0] != "off") {
			return usage
		}
		_, err = simCall(call, pid, "agents", map[string]bool{"on": rest[0] == "on"})
	case "end":
		_, err = simCall(call, pid, "end_grant", nil)
	case "team":
		if err := need(1); err != nil {
			return err
		}
		_, err = simCall(call, pid, "setup_team", map[string]string{"team": rest[0]})
	case "retry":
		_, err = simCall(call, pid, "setup_retry", nil)
	default:
		return usage
	}
	return err
}
