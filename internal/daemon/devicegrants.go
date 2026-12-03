package daemon

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/homegrownsw/hammock/internal/androiddevice"
	"github.com/homegrownsw/hammock/internal/hammockconfig"
	"github.com/homegrownsw/hammock/internal/iosdevice"
	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Agents and real devices: it's the person's own iPhone, with their
// accounts on it, so an agent uses one only while they allow it.
//
//   - Agents see only the devices whose pane switch "Agents can ask to use
//     this device" is on (the config file's device-agents).
//   - Anything an agent does with one, a screenshot included, needs a grant:
//     one agent pane and one device, for a time the person picks (15
//     minutes, an hour, four hours: device-grant-times). Its sub-agents and
//     restarts are the same pane, so they share it. It ends when it runs
//     out (the next call asks again), when the person ends it (the pane's
//     End), or when the device's pane closes.
//   - One agent drives a device at a time: allowing another ends the first's.
//   - Deleting an app asks each time, whatever the grant.
//   - Guests never reach a real device; the person (here, or on their
//     paired phones) needs no grant.

type deviceGrant struct {
	udid      string
	agentPane string
	who       string
	until     time.Time
	timer     *time.Timer
}

// deviceGrantMinutes are the lengths the person can allow, shortest first.
func deviceGrantMinutes() []int32 {
	v, ok := hammockconfig.Value("device-grant-times")
	if !ok || strings.TrimSpace(v) == "" {
		v = "15m, 1h, 4h"
	}
	var out []int32
	for _, s := range strings.Split(v, ",") {
		if d, err := time.ParseDuration(strings.TrimSpace(s)); err == nil && d >= time.Minute && d <= 24*time.Hour {
			out = append(out, int32(d/time.Minute))
		} else if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n > 0 && n <= 24*60 {
			out = append(out, int32(n))
		}
	}
	if len(out) == 0 {
		out = []int32{15, 60, 240}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// deviceGranted reports whether agentPane may use udid now. Callers hold d.mu.
func (d *Daemon) deviceGranted(agentPane, udid string) bool {
	udid = deviceKey(udid)
	g := d.deviceGrants[udid]
	return g != nil && g.agentPane == agentPane && time.Now().Before(g.until)
}

// deviceDriver is the agent using udid now, for its panes. Callers hold d.mu.
func (d *Daemon) deviceDriver(udid string) *pb.DeviceDriver {
	udid = deviceKey(udid)
	g := d.deviceGrants[udid]
	if g == nil || time.Now().After(g.until) {
		return nil
	}
	return &pb.DeviceDriver{AgentPaneId: g.agentPane, Who: g.who, ExpiresUnixMs: g.until.UnixMilli()}
}

// grantDevice lets agentPane use udid for minutes. Callers hold d.mu.
func (d *Daemon) grantDevice(agentPane, udid string, minutes int32) {
	udid = deviceKey(udid)
	if old := d.deviceGrants[udid]; old != nil {
		old.timer.Stop()
	}
	g := &deviceGrant{udid: udid, agentPane: agentPane, who: d.deviceWho(agentPane), until: time.Now().Add(time.Duration(minutes) * time.Minute)}
	g.timer = time.AfterFunc(time.Until(g.until), func() {
		d.mu.Lock()
		if d.deviceGrants[udid] == g {
			d.endDeviceGrant(udid, "its time ran out")
		}
		d.mu.Unlock()
	})
	d.deviceGrants[udid] = g
	go d.publishDevice(udid)
}

// endDeviceGrant ends whatever agent's use of udid. Callers hold d.mu.
func (d *Daemon) endDeviceGrant(udid, why string) {
	udid = deviceKey(udid)
	g := d.deviceGrants[udid]
	if g == nil {
		return
	}
	g.timer.Stop()
	delete(d.deviceGrants, udid)
	delete(d.deviceAgentNames, g.agentPane) // another computer's agent: named again when it asks again
	// (Its start is the grant's own "You allowed" entry.)
	name := d.phoneName(udid)
	switch why {
	case "the agent ended it":
		d.audit("agent:"+g.agentPane, "device-grant-ended", g.agentPane, "stopped using "+name)
	case "you ended it", "you turned off agents' access":
		who := g.who
		if rest, ok := strings.CutPrefix(who, "An agent"); ok {
			who = "an agent" + rest
		}
		d.audit("user", "device-grant-ended", g.agentPane, fmt.Sprintf("ended %s's use of %s", who, name))
	default:
		d.audit("agent:"+g.agentPane, "device-grant-ended", g.agentPane, fmt.Sprintf("can no longer use %s: %s", name, why))
	}
	go d.publishDevice(udid)
}

// endDeviceGrantsOf ends an agent pane's grants (it closed). Callers hold d.mu.
func (d *Daemon) endDeviceGrantsOf(agentPane string) {
	for udid, g := range d.deviceGrants {
		if g.agentPane == agentPane {
			d.endDeviceGrant(udid, "the agent's pane closed")
		}
	}
}

// publishDevice puts a device's state (its driver among it) in its panes.
func (d *Daemon) publishDevice(id string) {
	id = deviceKey(id)
	if isAndroidDeviceID(id) {
		if ad := d.androidDevices.bySerial(androiddevice.Serial(id)); ad != nil {
			ad.publish()
		}
		return
	}
	if dv := d.devices.byUDID(iosdevice.UDID(id)); dv != nil {
		dv.publish()
	}
}

// phoneName names a real device for prompts and the audit log. Callers hold d.mu.
func (d *Daemon) phoneName(id string) string {
	id = deviceKey(id)
	if ad := d.androidDevices.bySerial(androiddevice.Serial(id)); ad != nil && isAndroidDeviceID(id) {
		if name := ad.name(); name != "This device" {
			return name
		}
	}
	if dv := d.devices.byUDID(iosdevice.UDID(id)); dv != nil && isDeviceID(id) {
		dv.mu.Lock()
		name := dv.info.Name
		dv.mu.Unlock()
		if name != "" {
			return name
		}
	}
	for _, p := range d.panes {
		if info := p.snapshotInfo(); info.DeviceUdid == id && info.Title != "" {
			return info.Title
		}
	}
	if isAndroidDeviceID(id) {
		return "an Android device"
	}
	return "an iPhone"
}

// askDevice asks the person to let agentPane use udid, for a time they
// pick; then runs (holding d.mu) with the answer. Callers hold d.mu.
func (d *Daemon) askDevice(agentPane, udid, name, note string, then func(allowed bool)) {
	udid = deviceKey(udid)
	minutes := deviceGrantMinutes()
	who := d.deviceWho(agentPane)
	headline := fmt.Sprintf("%s wants to use %s", who, name)
	if g := d.deviceGrants[udid]; g != nil && g.agentPane != agentPane {
		headline += fmt.Sprintf(" (%s is using it: this ends that)", g.who)
	}
	g := &pendingGrant{
		req: &pb.GrantRequest{
			Id: newID("gr"), RequesterPaneId: agentPane, Action: "device", Description: agentNote(note), Headline: headline,
			CreatedUnixMs: time.Now().UnixMilli(), Minutes: minutes,
		},
		group: d.groupOfPane(agentPane),
	}
	g.timed = func(allowed bool, mins int32) {
		if allowed {
			if !slices.Contains(minutes, mins) {
				mins = minutes[0] // an older client's Allow: the shortest
			}
			d.grantDevice(agentPane, udid, mins)
		}
		then(allowed)
	}
	d.openGrant(g)
}

// askDeviceOnce asks the person about one thing an agent wants to do with
// a device that its grant doesn't cover (deleting an app). Callers hold d.mu.
func (d *Daemon) askDeviceOnce(agentPane, headline, note string, then func(allowed bool)) {
	d.openGrant(&pendingGrant{
		req: &pb.GrantRequest{
			Id: newID("gr"), RequesterPaneId: agentPane, Action: "device-once", Description: agentNote(note),
			Headline: d.deviceWho(agentPane) + " " + headline, CreatedUnixMs: time.Now().UnixMilli(),
		},
		group: d.groupOfPane(agentPane),
		done:  then,
	})
}

// deviceWho names the agent asking: one here by its pane, one on your other
// computer as its daemon said ("Claude in Web ▸ api on Studio"). Callers
// hold d.mu.
func (d *Daemon) deviceWho(agent string) string {
	if w := d.deviceAgentNames[agent]; w != "" {
		return w
	}
	return d.agentWho(agent)
}
