package main

import "testing"

func TestByPrefix(t *testing.T) {
	ids := []string{"jn_abc", "jn_abcd", "jn_xyz12"}
	for _, c := range []struct{ ref, want string }{
		{"jn_abc", "jn_abc"}, // whole, though another begins with it
		{"jn_abcd", "jn_abcd"},
		{"jn_xyz", "jn_xyz12"},
		{"jn_ab", ""},
		{"jn_x", ""}, // only one, but it doesn't say which was meant
		{"jn_", ""},
		{"", ""},
		{"jn_nobody", "jn_nobody"}, // the daemon says there's none
	} {
		if got, err := byPrefix(c.ref, ids); got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("byPrefix(%q) = %q, %v; want %q", c.ref, got, err, c.want)
		}
	}
	if got, err := byPrefix("jn_abc", []string{"jn_abcd", "jn_abce"}); err == nil {
		t.Errorf("took %q for one that could be two", got)
	}
}

func TestPairedDevice(t *testing.T) {
	paired := []string{"dv_phone1", "dv_tablet"}
	for _, c := range []struct{ ref, want string }{
		{"dv_phone1", "dv_phone1"},
		{"dv_tab", "dv_tablet"},
		{"dv_phone2", ""},
		{"", ""},
	} {
		if got, err := pairedDevice(c.ref, paired); got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("pairedDevice(%q) = %q, %v; want %q", c.ref, got, err, c.want)
		}
	}
}
