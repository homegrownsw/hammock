package agentview

import (
	"slices"
	"testing"

	pb "github.com/homegrownsw/hammock/internal/proto/hammockv1"
)

func TestPictureFiles(t *testing.T) {
	dirs := []string{"/work/app"}
	for _, tc := range []struct {
		text, addr string
		want       []string
	}{
		{"![a](/tmp/a.png)", "/tmp/a.png", []string{"/tmp/a.png"}},
		{"See ![a](out/Chart.PNG \"title\") here", "out/Chart.PNG", []string{"/work/app/out/Chart.PNG"}},
		{"![a](../b.png)", "../b.png", []string{"/work/b.png"}},
		{"![a](~/Pictures/a.png)", "~/Pictures/a.png", []string{"/Users/me/Pictures/a.png"}},
		{"![a](file:///tmp/a%20b.png)", "file:///tmp/a%20b.png", []string{"/tmp/a b.png", "/tmp/a%20b.png"}},
		{"![a](file://localhost/tmp/a.png)", "file://localhost/tmp/a.png", []string{"/tmp/a.png"}},
		{"![a](</tmp/a b.png>)", "/tmp/a%20b.png", []string{"/tmp/a b.png"}},
		{"![a](/tmp/Shot 1 (2).png)", "/tmp/Shot%201%20(2).png", []string{"/tmp/Shot 1 (2).png"}},
		{"![a](/tmp/100%.png)", "/tmp/100%25.png", []string{"/tmp/100%.png"}},
		{"![a](/tmp/caf\u00e9.png)", "/tmp/caf%C3%A9.png", []string{"/tmp/caf\u00e9.png"}},
		{"![a](/tmp/a\\_b&amp;c.png)", "/tmp/a_b&c.png", []string{"/tmp/a_b&c.png"}},
		{"![a][shot]\n\n[shot]: /tmp/a.png", "/tmp/a.png", []string{"/tmp/a.png"}},
		{"[![a](/tmp/a.png)](https://example.com)", "/tmp/a.png", []string{"/tmp/a.png"}},
		{"| a |\n|---|\n| ![a](a.png) |", "a.png", []string{"/work/app/a.png"}},

		// The page shows tags as text.
		{"<div align=\"center\">\n![a](a.png)\n</div>", "a.png", []string{"/work/app/a.png"}},
		{"<!-- x --> ![a](a.png)", "a.png", []string{"/work/app/a.png"}},
		{"***[![a](a.png)](b)***", "a.png", []string{"/work/app/a.png"}},

		// Not a picture the message shows.
		{"![a](/tmp/a.png)", "/tmp/b.png", nil},
		{"[a](/tmp/a.png) and /tmp/a.png", "/tmp/a.png", nil},
		{"`![a](/tmp/a.png)`", "/tmp/a.png", nil},
		{"```\n![a](/tmp/a b.png)\n```", "/tmp/a%20b.png", nil},
		{"    ![a](a.png)", "a.png", nil},
		// Not a file's address.
		{"![a](https://example.com/a.png)", "https://example.com/a.png", nil},
		{"![a](//example.com/a.png)", "//example.com/a.png", nil},
		{"![a](file://example.com/a.png)", "file://example.com/a.png", nil},
		{"![a](</\\\\example.com/a.png>)", "/%5Cexample.com/a.png", nil},
		{"![a](/tmp/a%00.png)", "/tmp/a%00.png", []string{"/tmp/a%00.png"}},
	} {
		b := &pb.AgentBlock{Kind: pb.AgentBlock_KIND_TEXT, Text: tc.text}
		var p Pictures
		for range 2 { // read, then remembered
			if got := p.Files(b, tc.addr, dirs, "/Users/me"); !slices.Equal(got, tc.want) {
				t.Errorf("%s: %q, want %q", tc.text, got, tc.want)
			}
		}
	}
	var p Pictures
	// Yours has no blocks: no code by its indent.
	if got := p.Files(&pb.AgentBlock{Kind: pb.AgentBlock_KIND_USER, Text: "    ![a](a.png)"}, "a.png", dirs, ""); len(got) != 1 {
		t.Errorf("a message of yours: %q", got)
	}
	// A command's output isn't drawn as Markdown.
	if got := p.Files(&pb.AgentBlock{Kind: pb.AgentBlock_KIND_TOOL, Tool: "Bash", Output: "![a](/tmp/a.png)"}, "/tmp/a.png", dirs, ""); got != nil {
		t.Errorf("a command's output: %q", got)
	}
}

// Claude's shell moves: a message's pictures are where it was then.
func TestClaudePictureFolder(t *testing.T) {
	c := NewClaude("/work")
	c.Feed([]byte(`{"type":"assistant","uuid":"a1","cwd":"/work/site","message":{"role":"assistant","content":[{"type":"text","text":"![a](a.png)"}]}}`))
	c.Feed([]byte(`{"type":"assistant","uuid":"a2","cwd":"/work","message":{"role":"assistant","content":[{"type":"text","text":"![a](b.png)"}]}}`))
	if a, b := c.Dir("a1"), c.Dir("a2"); a != "/work/site" || b != "/work" {
		t.Fatalf("%q, %q", a, b)
	}
}

func TestPictureRef(t *testing.T) {
	if id, addr, ok := PictureRef("pic:a%3A1:file:///tmp/a%20b.png"); !ok || id != "a:1" || addr != "file:///tmp/a%20b.png" {
		t.Fatalf("%q %q %v", id, addr, ok)
	}
	for _, ref := range []string{"file:/tmp/a.png", "pic:", "pic:a1", "pic:a1:", "pic::a.png"} {
		if _, _, ok := PictureRef(ref); ok {
			t.Errorf("%s read", ref)
		}
	}
}

func TestImageType(t *testing.T) {
	for data, want := range map[string]string{
		"\x89PNG\r\n\x1a\n0000":        "image/png",
		"\x00\x00\x00\x18ftypheic0000": "image/heic",
		"\x00\x00\x00\x18ftypmp420000": "",
		"II*\x000000":                  "image/tiff",
		"\ufeff<?xml version=\"1.0\"?>\n<!-- a -->\n<svg xmlns=\"http://www.w3.org/2000/svg\"/>": "image/svg+xml",
		"<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"x.dtd\"><svg></svg>":                 "image/svg+xml",
		"<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><svg/>":                                  "image/svg+xml",
		"<!DOCTYPE svg [<!ENTITY a \"b\">]><svg/>":                                               "image/svg+xml",
		"BM\x46\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00\x28\x00\x00\x00":                     "image/bmp",
		"BM is a car maker\nsecret":                                                              "",
		"<!-- c -->\nsecret\n<svg/>":                                                             "",
		"<?php $pw='x' ?>\n<svg/>":                                                               "",
		"<html><svg></svg></html>":                                                               "",
		"<!-- <svg> -->\nsecret":                                                                 "",
		"secret <svg>":                                                                           "",
		"%PDF-1.7":                                                                               "",
	} {
		if got := ImageType([]byte(data)); got != want {
			t.Errorf("%q: %q, want %q", data, got, want)
		}
	}
}
