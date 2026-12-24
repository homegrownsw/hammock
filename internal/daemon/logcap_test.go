package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A log past the cap keeps its last lines, whole, and whoever has it open
// writes on after them; smaller logs and other files are left alone.
func TestCapLogs(t *testing.T) {
	dir := t.TempDir()
	var lines strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&lines, "line %04d\n", i) // 10 bytes each
	}
	for _, name := range []string{"big.log", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(lines.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	small := lines.String()[:5000]
	if err := os.WriteFile(filepath.Join(dir, "small.log"), []byte(small), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := os.OpenFile(filepath.Join(dir, "big.log"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	capLogs(dir, 5000, 105)
	if _, err := w.WriteString("next\n"); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got, want := read("big.log"), lines.String()[9900:]+"next\n"; got != want {
		t.Errorf("big.log: %q, want %q", got, want)
	}
	if read("small.log") != small {
		t.Error("trimmed a log within the cap")
	}
	if read("notes.txt") != lines.String() {
		t.Error("trimmed a file that isn't a log")
	}
}
