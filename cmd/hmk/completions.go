package main

// hmk completions: tab completion for zsh, bash and fish. Each shell's
// script asks hmk (completions --words) what could come next, and what that
// is comes from the help text, so there's no second list to keep: a command
// hmk --help lists, with its flags and what they take, completes.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/homegrownsw/hammock/internal/client"
)

const completionsUsage = "usage: hmk completions zsh|bash|fish"

func runCompletions(args []string) error {
	if len(args) > 0 && args[0] == "--words" {
		for _, c := range complete(args[1:], paneRefs) {
			fmt.Println(c.value + "\t" + termSafeText(oneLineText(c.about)))
		}
		return nil
	}
	if len(args) != 1 || completionScripts[args[0]] == "" {
		return errors.New(completionsUsage)
	}
	fmt.Print(completionScripts[args[0]])
	return nil
}

func oneLineText(s string) string { return strings.Join(strings.Fields(s), " ") }

// completionScripts: a shell's own file names are offered when hmk says
// ":files" (bash's, by -o default, when there's nothing else).
var completionScripts = map[string]string{
	"zsh": `#compdef hmk
_hmk() {
  local -a found
  local line value about
  while IFS= read -r line; do
    value=${line%%$'\t'*} about=${line#*$'\t'}
    if [[ $value == ":files" ]]; then _files; continue; fi
    found+=("${value//:/\\:}${about:+:$about}")
  done < <(hmk completions --words "${(@)words[2,CURRENT]}" 2>/dev/null)
  (( ${#found} )) && _describe -V hmk found
}
compdef _hmk hmk
`,
	"bash": `_hmk() {
  local line
  COMPREPLY=()
  while IFS= read -r line; do
    line=${line%%$'\t'*}
    [[ $line == ":files" ]] || COMPREPLY+=("$line")
  done < <(hmk completions --words "${COMP_WORDS[@]:1:COMP_CWORD}" 2>/dev/null)
}
complete -o default -F _hmk hmk
`,
	"fish": `function __hmk_complete
    set -l words (commandline -opc) (commandline -ct)
    for line in (hmk completions --words $words[2..-1] 2>/dev/null)
        if string match -q ":files*" -- $line
            __fish_complete_path (commandline -ct)
        else
            echo $line
        end
    end
end
complete -c hmk -f -a '(__hmk_complete)'
`,
}

// candidate is something that could come next, and what it is.
type candidate struct{ value, about string }

// form is one way of running hmk, from its help: the words that name it
// (group, rename), then what it takes.
type form struct {
	path  []string
	args  []string // in order: GROUP, --name, N; "|" where the help has one
	about string
}

var (
	synopsisLine = regexp.MustCompile(`^  hmk (.*)$`)
	synopsisMore = regexp.MustCompile(`^ {11,13}(\[.*)$`)
	literalWord  = regexp.MustCompile(`^[a-z][a-z-]*(\|[a-z][a-z-]*)*$`)
	flagWord     = regexp.MustCompile(`^--?[a-z][a-z-]*$`)
	plainID      = regexp.MustCompile(`^\w[\w.:-]*$`)
)

// forms reads the help.
func forms(help string) []form {
	var out []form
	for _, line := range strings.Split(help, "\n") {
		if m := synopsisMore.FindStringSubmatch(line); m != nil && len(out) > 0 {
			last := &out[len(out)-1]
			last.args = append(last.args, synopsisWords(m[1])...)
			continue
		}
		m := synopsisLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		synopsis, about, _ := strings.Cut(m[1], "  ")
		if about = strings.TrimSpace(about); strings.HasPrefix(about, "[--") {
			synopsis, about = synopsis+" "+about, ""
		}
		// Only its first line, which may stop partway: without a second
		// point, or an aside that isn't finished.
		about, _, _ = strings.Cut(about, ";")
		if i := strings.LastIndex(about, " ("); i > 0 && !strings.Contains(about[i:], ")") {
			about = about[:i]
		}
		words := synopsisWords(synopsis)
		var path []string
		for start := 0; start < len(words); {
			// The words that name it, then its arguments, up to a "|" that
			// starts another: that one's in place of the last word of this.
			var alts [][]string
			i := start
			for ; i < len(words) && literalWord.MatchString(words[i]); i++ {
				alts = append(alts, strings.Split(words[i], "|"))
			}
			end := i
			for end < len(words) && !(words[end] == "|" && end+1 < len(words) && literalWord.MatchString(words[end+1])) {
				end++
			}
			for _, p := range combine(path, alts) {
				out = append(out, form{path: p, args: words[i:end], about: about})
			}
			if start == 0 {
				for _, a := range alts {
					path = append(path, a[0])
				}
				path = path[:max(0, len(path)-1)]
			}
			start = end + 1
		}
	}
	return out
}

// synopsisWords are a synopsis's words, without its brackets.
func synopsisWords(s string) []string {
	return strings.Fields(strings.NewReplacer("[", " ", "]", " ", "(", " ", ")", " ", "...", "").Replace(s))
}

func combine(path []string, alts [][]string) [][]string {
	out := [][]string{slices.Clone(path)}
	for _, a := range alts {
		var next [][]string
		for _, p := range out {
			for _, w := range a {
				next = append(next, append(slices.Clone(p), w))
			}
		}
		out = next
	}
	return out
}

// complete is what the last of words could be, given those before it. refs
// lists the panes, tabs and Groups there are.
func complete(words []string, refs func(kinds []string) []candidate) []candidate {
	if len(words) == 0 {
		words = []string{""}
	}
	before, cur := words[:len(words)-1], words[len(words)-1]
	if slices.Contains(before, "--") {
		return only([]candidate{{":files", ""}}, cur) // a command of its own
	}
	all := forms(usage)
	// The forms whose name has been typed, the longest such name's.
	var here []form
	named := 0
	for _, f := range all {
		if n := len(f.path); n <= len(before) && n >= named && slices.Equal(f.path, before[:n]) {
			if n > named {
				here, named = nil, n
			}
			here = append(here, f)
		}
	}
	var out []candidate
	add := func(c candidate) {
		if !slices.ContainsFunc(out, func(o candidate) bool { return o.value == c.value }) {
			out = append(out, c)
		}
	}
	n := len(before)
	for _, f := range all { // the next word of a name
		if len(f.path) > n && slices.Equal(f.path[:n], before) {
			about := ""
			if len(f.path) == n+1 {
				about = f.about
			}
			add(candidate{f.path[n], about})
		}
	}
	// What follows a flag, else the flags and the next argument.
	var takes []string
	if n > named && flagWord.MatchString(before[n-1]) {
		for _, f := range here {
			for i, a := range f.args {
				if slices.Contains(strings.Split(a, "|"), before[n-1]) && i+1 < len(f.args) && isPlaceholder(f.args[i+1]) {
					takes = append(takes, strings.Split(f.args[i+1], "|")...)
				}
			}
		}
	}
	if len(takes) == 0 {
		for _, f := range here {
			for _, a := range f.args {
				for _, w := range strings.Split(a, "|") {
					if flagWord.MatchString(w) && !slices.Contains(before, w) {
						add(candidate{w, ""})
					}
				}
			}
			if pos := f.positional(before[named:]); pos != "" {
				takes = append(takes, strings.Split(pos, "|")...)
			}
		}
	}
	kinds := map[string]bool{}
	for _, t := range takes {
		switch t {
		case "PANE":
			kinds["pane"] = true
		case "TAB", "INTO":
			kinds["tab"] = true
		case "GROUP", "G":
			kinds["group"] = true
		case "REF":
			for _, k := range []string{"pane", "tab", "group"} {
				if slices.Contains(before, k) {
					kinds[k] = true
				}
			}
		case "FILE", "DIR", "FOLDER", "PATH":
			add(candidate{":files", ""})
		default:
			if literalWord.MatchString(t) {
				add(candidate{t, ""})
			}
		}
	}
	if len(kinds) > 0 && !strings.HasPrefix(cur, "-") {
		for _, c := range refs(slices.Sorted(maps.Keys(kinds))) {
			add(c)
		}
	}
	return only(out, cur)
}

// only keeps what cur begins; flags only once one is begun.
func only(list []candidate, cur string) []candidate {
	return slices.DeleteFunc(list, func(c candidate) bool {
		if c.value == ":files" {
			return strings.HasPrefix(cur, "-")
		}
		return !strings.HasPrefix(c.value, cur) || strings.HasPrefix(c.value, "-") && !strings.HasPrefix(cur, "-")
	})
}

func isPlaceholder(w string) bool { return w != "|" && !strings.HasPrefix(w, "-") }

// positional is the argument that comes after given: "PANE", "URL|back".
func (f form) positional(given []string) string {
	takesValue := map[string]bool{}
	var pos []string
	for i := 0; i < len(f.args); i++ {
		a := f.args[i]
		if a == "|" {
			continue
		}
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if i+1 < len(f.args) && isPlaceholder(f.args[i+1]) && !strings.Contains(a, "|") {
			takesValue[a] = true
			i++
		}
	}
	n := 0
	for i := 0; i < len(given); i++ {
		if strings.HasPrefix(given[i], "-") {
			if takesValue[given[i]] {
				i++
			}
			continue
		}
		n++
	}
	if n >= len(pos) {
		return ""
	}
	return pos[n]
}

// paneRefs are the ids of the panes, tabs and Groups there are, each with
// its title; none when the daemon isn't running.
func paneRefs(kinds []string) []candidate {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := client.Dial(ctx, socketPath(), "cli", "hmk")
	if err != nil {
		return nil
	}
	defer c.Close()
	w, err := fetchWorld(ctx, c)
	if err != nil {
		return nil
	}
	var out []candidate
	offer := func(id, about string) {
		if plainID.MatchString(id) { // a linked computer's are its own choice
			out = append(out, candidate{id, about})
		}
	}
	for _, g := range w.groups {
		title := client.GroupTitle(g, w.groups, w.panes)
		if slices.Contains(kinds, "group") {
			offer(g.Id, title)
		}
		for _, tid := range g.TabIds {
			t := w.tabs[tid]
			if t == nil {
				continue
			}
			where := client.TabTitle(t, g) + " (" + title + ")"
			if slices.Contains(kinds, "tab") {
				offer(t.Id, where)
			}
			if slices.Contains(kinds, "pane") {
				for _, id := range slices.Sorted(maps.Keys(w.panes)) {
					if w.panes[id].TabId == tid {
						offer(id, where)
					}
				}
			}
		}
	}
	return out
}
