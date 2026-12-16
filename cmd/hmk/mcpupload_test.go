package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadPaths(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("a.pdf", []byte("%PDF"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("locked.txt", []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("folder", 0o755); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(dir, "a.pdf")

	got, err := uploadPaths([]string{"a.pdf", abs})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range got {
		if r, _ := filepath.EvalSymlinks(p); r != filepath.Join(must(filepath.EvalSymlinks(dir)), "a.pdf") {
			t.Errorf("got %s, want %s", p, abs)
		}
	}

	for _, tc := range []struct {
		paths []string
		want  string
	}{
		{nil, "give the paths"},
		{[]string{"missing.png"}, "no such file"},
		{[]string{"folder"}, "isn't a file"},
		{[]string{"a.pdf", "locked.txt"}, "permission denied"},
	} {
		if os.Geteuid() == 0 && tc.want == "permission denied" {
			continue
		}
		if _, err := uploadPaths(tc.paths); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.paths, err, tc.want)
		}
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
