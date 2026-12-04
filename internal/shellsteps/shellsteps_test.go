package shellsteps

import (
	"reflect"
	"testing"
)

func texts(steps []Step) []string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Text)
	}
	return out
}

func TestSplit(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		want []string
	}{
		{"ls", []string{"ls"}},
		{"git add -A && git commit -m 'a && b' || echo failed; echo done", []string{"git add -A", "git commit -m 'a && b'", "echo failed", "echo done"}},
		{"make 2>&1 | tail -5\ngo vet ./...", []string{"make 2>&1 | tail -5", "go vet ./..."}},
		{"cd app && { swift test 2>&1 | grep -E 'passed|failed'; for r in ios mac; do just build $r; done; } 2>&1", []string{"cd app", "swift test 2>&1 | grep -E 'passed|failed'", "for r in ios mac; do just build $r; done"}},
		{"(cd web && npm run build) && echo \"ok; really\"", []string{"cd web", "npm run build", "echo \"ok; really\""}},
		{"if [ -f x ]; then make; else echo no; fi && ls", []string{"if [ -f x ]; then make; else echo no; fi", "ls"}},
		{"echo $(date; whoami) && sleep 1 &> /dev/null", []string{"echo $(date; whoami)", "sleep 1 &> /dev/null"}},
		{"case $x in a) echo a;; b) echo b;; esac; ls", []string{"case $x in a) echo a;; b) echo b;; esac", "ls"}},
		{"server & sleep 2 # wait for it\ncurl localhost", []string{"server", "sleep 2", "curl localhost"}},
		{"{ a; b; } | grep x", []string{"{ a; b; } | grep x"}},
	} {
		if got := texts(Split(tc.cmd)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Split(%q)\n got %q\nwant %q", tc.cmd, got, tc.want)
		}
	}
}

func TestStepParts(t *testing.T) {
	s := Split("FOO=1 env -i timeout 30 swift test 2>&1 | grep -E 'x' | cut -c1-250")[0]
	if !reflect.DeepEqual(s.Commands, []string{"env", "timeout", "swift", "grep", "cut"}) {
		t.Errorf("commands %q", s.Commands)
	}
	if !reflect.DeepEqual(s.Filters, []string{"grep", "cut"}) {
		t.Errorf("filters %q", s.Filters)
	}
	l := Split("for r in build-ios build-mac 'build tv'; do ./scripts/build.sh $r > /dev/null; done")[0]
	if !reflect.DeepEqual(l.Items, []string{"build-ios", "build-mac", "build tv"}) || !reflect.DeepEqual(l.Commands, []string{"build.sh"}) {
		t.Errorf("loop %+v", l)
	}
	if d := Split("for f in *.go; do gofmt $f; done")[0]; d.Items != nil {
		t.Errorf("a glob's items: %q", d.Items)
	}
}

func TestRunning(t *testing.T) {
	steps := Split("git fetch && grep -c x notes.md; swift test 2>&1 | grep -E 'y' | cut -c1-9; for r in ios mac tv; do just build $r; done")
	swift := []Proc{{"/usr/bin/swift-test"}, {"grep", "-E", "y"}, {"cut", "-c1-9"}}
	if got := Running(steps, swift, 0); got != 2 {
		t.Errorf("swift test: step %d", got)
	}
	// Moving on only: grep alone, once past step 1, is step 2's.
	if got := Running(steps, []Proc{{"grep"}}, 2); got != 2 {
		t.Errorf("grep from 2: step %d", got)
	}
	build := []Proc{{"just", "build", "mac"}, {"/bin/zsh", "-c", "xcodebuild"}}
	if got := Running(steps, build, 2); got != 3 {
		t.Errorf("loop: step %d", got)
	}
	if got := Item(steps[3].Items, build, 0); got != 1 {
		t.Errorf("item %d", got)
	}
	if got := Running(steps, []Proc{{"sleep"}}, 0); got != -1 {
		t.Errorf("nothing of its: step %d", got)
	}
	if got := Running(Split("bash scripts/check.sh && python3 -u tools/gen.py"), []Proc{{"python3", "-u", "tools/gen.py"}}, 0); got != 1 {
		t.Errorf("script: step %d", got)
	}
}
