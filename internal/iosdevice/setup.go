package iosdevice

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha1"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Setting up Hammock Helper on a device: it's a UI-test runner, which iOS
// only runs development-signed for that device, so it can't ship signed.
// It's built on this Mac from the sources the app carries
// (helpers/simulator/runner, with its prepare-device.sh), by Xcode, with a
// team from Xcode's accounts: automatic signing registers the device and
// makes its profile. A free Personal Team's profile lasts 7 days, after which
// it's built again.

// Team is an Apple developer team this Mac can sign apps for: one with an
// Apple Development certificate and its key in the keychain.
type Team struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

var reIdentity = regexp.MustCompile(`^\s*\d+\)\s+([0-9A-F]{40})\s+"Apple Development: `)

// Teams lists the teams this Mac can sign with.
func Teams(ctx context.Context) ([]Team, error) {
	out, err := exec.CommandContext(ctx, "security", "find-identity", "-v", "-p", "codesigning").Output()
	if err != nil {
		return nil, fmt.Errorf("can't read the keychain's signing identities: %w", err)
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(out), "\n") {
		if m := reIdentity.FindStringSubmatch(l); m != nil {
			have[m[1]] = true
		}
	}
	pems, err := exec.CommandContext(ctx, "security", "find-certificate", "-a", "-c", "Apple Development", "-p").Output()
	if err != nil && len(pems) == 0 {
		return nil, nil
	}
	var teams []Team
	for rest := pems; ; {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		sum := sha1.Sum(b.Bytes)
		if !have[strings.ToUpper(hex.EncodeToString(sum[:]))] {
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil || time.Now().After(c.NotAfter) || len(c.Subject.OrganizationalUnit) == 0 {
			continue
		}
		t := Team{ID: c.Subject.OrganizationalUnit[0]}
		if len(c.Subject.Organization) > 0 {
			t.Name = c.Subject.Organization[0]
		}
		if !slices.ContainsFunc(teams, func(o Team) bool { return o.ID == t.ID }) {
			teams = append(teams, t)
		}
	}
	slices.SortFunc(teams, func(a, b Team) int { return cmp.Compare(a.Name, b.Name) })
	return teams, nil
}

// Helper is a build of Hammock Helper for one team.
type Helper struct {
	Dir string // the products: Release-<sdk>/HammockSimRunnerHost.app and one .xctestrun
	// "iOS" (iPhones and iPads) or "tvOS" (an Apple TV).
	Platform string
}

func (h Helper) app() string {
	sdk := "iphoneos"
	if h.Platform == "tvOS" {
		sdk = "appletvos"
	}
	return filepath.Join(h.Dir, "Release-"+sdk, "HammockSimRunnerHost.app")
}

// BuildPlatform is the helper build a device takes: tvOS for an Apple TV,
// else iOS.
func BuildPlatform(platform string) string {
	if platform == "tvOS" {
		return "tvOS"
	}
	return "iOS"
}

// NewHelper is a team's build of the helper for a platform, under dir (the
// daemon's state): one per team, platform and version of its sources.
func NewHelper(dir, team, platform, sources string) Helper {
	platform = BuildPlatform(platform)
	name := team + "-" + sourcesHash(sources)
	if platform == "tvOS" {
		name = team + "-tv-" + sourcesHash(sources)
	}
	return Helper{Dir: filepath.Join(dir, "device-helper", name), Platform: platform}
}

// sourcesHash identifies a version of the helper's sources by their
// contents (not their times: each build of the app copies them afresh, and
// an update that didn't change them shouldn't build the helper again).
func sourcesHash(dir string) string {
	h := sha1.New()
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			b, _ := os.ReadFile(p)
			sum := sha1.Sum(b)
			fmt.Fprintf(h, "%s %x\n", rel, sum)
		}
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// Profile is what a build's provisioning profile allows.
type Profile struct {
	Expires time.Time
	Devices []string // the UDIDs it may run on
}

// Profile reads the build's provisioning profile.
func (h Helper) Profile() (Profile, error) {
	out, err := exec.Command("security", "cms", "-D", "-i", filepath.Join(h.app(), "embedded.mobileprovision")).Output()
	if err != nil {
		return Profile{}, errors.New("Hammock Helper has no provisioning profile")
	}
	extract := func(key, format string) ([]byte, error) {
		cmd := exec.Command("plutil", "-extract", key, format, "-o", "-", "-")
		cmd.Stdin = bytes.NewReader(out)
		return cmd.Output()
	}
	var p Profile
	exp, err := extract("ExpirationDate", "raw")
	if err != nil {
		return Profile{}, errors.New("Hammock Helper's provisioning profile has no expiry date")
	}
	if p.Expires, err = time.Parse(time.RFC3339, strings.TrimSpace(string(exp))); err != nil {
		return Profile{}, err
	}
	if devs, err := extract("ProvisionedDevices", "json"); err == nil {
		_ = json.Unmarshal(devs, &p.Devices)
	}
	return p, nil
}

// Ready reports whether the build can run on udid now; if not, why not.
func (h Helper) Ready(udid string) (bool, string) {
	runs, _ := filepath.Glob(filepath.Join(h.Dir, "*.xctestrun"))
	if len(runs) != 1 || !fileExists(h.app()) {
		return false, "not built"
	}
	p, err := h.Profile()
	if err != nil {
		return false, err.Error()
	}
	if time.Until(p.Expires) < time.Hour {
		return false, "its profile has expired"
	}
	if !slices.Contains(p.Devices, udid) {
		return false, "its profile doesn't include this device"
	}
	return true, ""
}

// Build builds the helper for team into h.Dir with the sources' script
// (prepare-device.sh), logging Xcode's output to logPath. It takes a minute
// or two. It's built for udid, which registers that device with the team.
func (h Helper) Build(ctx context.Context, sources, team, udid, logPath string) error {
	script := filepath.Join(sources, "prepare-device.sh")
	if !fileExists(script) {
		return errors.New("this Hammock has no Hammock Helper to build")
	}
	tmp := h.Dir + ".new"
	os.RemoveAll(tmp)
	if err := os.MkdirAll(filepath.Dir(h.Dir), 0o700); err != nil {
		return err
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, "/bin/bash", script, team, tmp, "", BuildPlatform(h.Platform), udid)
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	_ = os.WriteFile(logPath, out.Bytes(), 0o600)
	if err != nil {
		os.RemoveAll(tmp)
		msg := strings.TrimSpace(out.String())
		if lines := strings.Split(msg, "\n"); len(lines) > 4 {
			msg = strings.Join(lines[len(lines)-4:], "\n")
		}
		return fmt.Errorf("Xcode couldn't build Hammock Helper: %s", cmp.Or(msg, err.Error()))
	}
	// Old builds for this team go: one is enough.
	olds, _ := filepath.Glob(filepath.Join(filepath.Dir(h.Dir), team+"-*"))
	for _, o := range olds {
		if o != tmp && strings.Contains(filepath.Base(o), "-tv-") == (h.Platform == "tvOS") {
			os.RemoveAll(o)
		}
	}
	return os.Rename(tmp, h.Dir)
}
