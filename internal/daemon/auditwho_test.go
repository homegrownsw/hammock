package daemon

import (
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

// Phones in the audit log: by their kind before they had names, by the name
// they paired with after.
func TestAuditWhoPhones(t *testing.T) {
	d := &Daemon{}
	for actor, want := range map[string]string{
		"ios":                "Your iPhone",
		"android":            "Your Android phone",
		"device:Sam's Pixel": "Sam's Pixel",
		"remote:Sam's Pixel": "A device calling itself “Sam's Pixel”",
		"remote:":            "A device",
	} {
		if got, kind := d.auditWho(actor); got != want || kind != "device" {
			t.Errorf("auditWho(%q) = %q, %q; want %q, device", actor, got, kind, want)
		}
	}
}

// Your linked computers in the audit log: by their names, as computers (not
// guests, though they connect as peers do), so Activity files them under
// your devices.
func TestAuditWhoComputers(t *testing.T) {
	d := &Daemon{}
	d.comp.links = map[string]*pb.StoredLink{"us_studio": {Record: &pb.Computer{Name: "Studio"}}}
	d.people = map[string]*pb.Person{"us_guest": {Name: "Sam"}}
	for actor, want := range map[string][2]string{
		"guest:us_studio":    {"Studio", "computer"},
		"computer:us_studio": {"Studio", "computer"},
		"computer:us_gone":   {"another computer", "computer"},
		"guest:us_guest":     {"Sam", "guest"},
	} {
		if got, kind := d.auditWho(actor); got != want[0] || kind != want[1] {
			t.Errorf("auditWho(%q) = %q, %q; want %q, %q", actor, got, kind, want[0], want[1])
		}
	}
}
