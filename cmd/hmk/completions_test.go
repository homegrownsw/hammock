package main

import (
	"slices"
	"strings"
	"testing"
)

func TestComplete(t *testing.T) {
	refs := func(kinds []string) []candidate {
		var out []candidate
		for _, k := range kinds {
			out = append(out, candidate{k + "_1", "a " + k})
		}
		return out
	}
	for _, c := range []struct {
		line string
		want string // in the order offered
	}{
		{"gro", "group"},
		{"res", "restore restart resume"},
		{"group r", "rename rm reopen"},
		{"group rename ", "group_1"},
		{"split ", "pane_1"},
		{"unread ", "pane_1"},
		{"seen ", "pane_1"},
		{"remind ", "evening tomorrow off"},
		{"remind 45m ", "pane_1"},
		{"split pane_1 --d", "--down"},
		{"tab new --cwd ", ":files"},
		{"browser http://localhost --group ", "group_1"},
		{"browser extension r", "rm"},
		{"grant a", "allow always"},
		{"nav pane_1 b", "back"},
		{"close ", "group_1 pane_1 tab_1"},
		{"window open tab ", "tab_1"},
		{"sim sh", "shot shutdown"},
		{"sim tap ", "pane_1"},
		{"diff --un", "--uncommitted --unified"},
		{"automation add --clau", "--claude"},
		{"log ", "file macos sim logcat read clear"},
		{"tab new -- ", ":files"},
		{"nothing such ", ""},
	} {
		var got []string
		for _, x := range complete(strings.Split(c.line, " "), refs) {
			got = append(got, x.value)
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%q: %q, want %q", c.line, s, c.want)
		}
	}
}

// Every command in the help is offered.
func TestCompleteEveryCommand(t *testing.T) {
	var got []string
	for _, c := range complete([]string{""}, nil) {
		got = append(got, c.value)
	}
	for _, line := range strings.Split(usage, "\n") {
		if name, ok := strings.CutPrefix(line, "  hmk "); ok {
			if name = strings.Fields(name)[0]; !slices.Contains(got, name) {
				t.Errorf("%s isn't offered", name)
			}
		}
	}
}
