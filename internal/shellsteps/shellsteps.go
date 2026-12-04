// Package shellsteps splits a shell command into the steps it runs one
// after another (at &&, || and ;, and inside a { } or ( ) group that's a
// step of its own), and finds the step running now from the processes
// it's running. It reads the command as text, as an agent writes it: a
// shell's grammar, near enough, not all of it.
package shellsteps

import (
	"path/filepath"
	"strings"
)

// A Step is one command of the shell's, in the order they run.
type Step struct {
	Text string
	// The programs it runs (base names), for finding it among processes.
	Commands []string
	// A for loop's items, written out in the command (none if any is
	// made by the shell: $x, a glob, $(…)).
	Items []string
	// What its output is piped through: the programs after its first |.
	Filters []string
}

type tokKind int

const (
	tWord tokKind = iota
	tOp
)

type token struct {
	kind       tokKind
	raw        string // as written
	val        string // a word with its quotes taken off
	start, end int
	quoted     bool // some of it was quoted or escaped
	dynamic    bool // it has a $, a glob or a `…` in it
}

// Split returns the command's steps.
func Split(cmd string) []Step {
	toks := tokenize(cmd)
	var out []Step
	for _, st := range splitTokens(toks) {
		out = append(out, flatten(cmd, st)...)
	}
	return out
}

// tokenize reads words and operators, a word's quotes, $(…), ${…} and
// `…` kept in it whole.
func tokenize(s string) []token {
	var out []token
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '\\' && i+1 < len(s) && s[i+1] == '\n':
			i += 2 // a line continued
		case c == '#' && (i == 0 || strings.ContainsRune(" \t\n;&|()", rune(s[i-1]))):
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '\n':
			out = append(out, token{kind: tOp, raw: "\n", start: i, end: i + 1})
			i++
		case c == ';' || c == '(' || c == ')':
			n := 1
			if c == ';' && i+1 < len(s) && s[i+1] == ';' {
				n = 2
			}
			out = append(out, token{kind: tOp, raw: s[i : i+n], start: i, end: i + n})
			i += n
		case c == '&' || c == '|':
			// &> and >& are redirections, part of a word.
			if c == '&' && i+1 < len(s) && s[i+1] == '>' {
				i = word(s, i, &out)
				continue
			}
			n := 1
			if i+1 < len(s) && (s[i+1] == c || c == '|' && s[i+1] == '&') {
				n = 2
			}
			out = append(out, token{kind: tOp, raw: s[i : i+n], start: i, end: i + n})
			i += n
		default:
			i = word(s, i, &out)
		}
	}
	return out
}

// word reads one word from i, adding it to out, and says where it ended.
func word(s string, i int, out *[]token) int {
	start := i
	var val strings.Builder
	quoted, dynamic := false, false
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ';' || c == '(' || c == ')' || c == '|':
			goto done
		case c == '&':
			// Part of a redirection (2>&1, &>): else it ends the word.
			if i > start && (s[i-1] == '>' || s[i-1] == '<') || i+1 < len(s) && s[i+1] == '>' {
				val.WriteByte(c)
				i++
				continue
			}
			goto done
		case c == '\\':
			quoted = true
			if i+1 < len(s) {
				val.WriteByte(s[i+1])
				i += 2
			} else {
				i++
			}
		case c == '\'':
			quoted = true
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				val.WriteString(s[i+1:])
				i = len(s)
			} else {
				val.WriteString(s[i+1 : i+1+j])
				i += j + 2
			}
		case c == '"':
			quoted = true
			i++
			for i < len(s) && s[i] != '"' {
				switch {
				case s[i] == '\\' && i+1 < len(s):
					val.WriteByte(s[i+1])
					i += 2
				case s[i] == '$' || s[i] == '`':
					dynamic = true
					j := skipExpansion(s, i)
					val.WriteString(s[i:j])
					i = j
				default:
					val.WriteByte(s[i])
					i++
				}
			}
			i++
		case c == '$' || c == '`':
			dynamic = true
			j := skipExpansion(s, i)
			val.WriteString(s[i:j])
			i = j
		default:
			if c == '*' || c == '?' || c == '[' {
				dynamic = true
			}
			val.WriteByte(c)
			i++
		}
	}
done:
	if i > len(s) {
		i = len(s)
	}
	*out = append(*out, token{kind: tWord, raw: s[start:i], val: val.String(), start: start, end: i, quoted: quoted, dynamic: dynamic})
	return i
}

// skipExpansion is the end of the $…, $(…), ${…} or `…` at i.
func skipExpansion(s string, i int) int {
	if s[i] == '`' {
		j := strings.IndexByte(s[i+1:], '`')
		if j < 0 {
			return len(s)
		}
		return i + j + 2
	}
	if i+1 >= len(s) {
		return i + 1
	}
	open := s[i+1]
	var close byte
	switch open {
	case '(':
		close = ')'
	case '{':
		close = '}'
	default:
		j := i + 1
		for j < len(s) && (isNameByte(s[j]) || j == i+1 && strings.IndexByte("?!#@*$-0123456789", s[j]) >= 0) {
			j++
			if j == i+2 && !isNameByte(s[i+1]) {
				break
			}
		}
		return j
	}
	depth := 0
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '\'':
			if close == ')' {
				if k := strings.IndexByte(s[j+1:], '\''); k >= 0 {
					j += k + 1
				}
			}
		case '"':
			for j++; j < len(s) && s[j] != '"'; j++ {
				if s[j] == '\\' {
					j++
				}
			}
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return j + 1
			}
		}
	}
	return len(s)
}

func isNameByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// Reserved words that open and close a block, and those after which a
// command comes.
var (
	opens  = map[string]string{"if": "fi", "for": "done", "while": "done", "until": "done", "select": "done", "case": "esac", "{": "}", "repeat": "done"}
	leads  = map[string]bool{"then": true, "do": true, "else": true, "elif": true, "{": true, "!": true, "if": true, "while": true, "until": true, "time": true}
	closes = map[string]bool{"fi": true, "done": true, "esac": true, "}": true}
)

// splitTokens splits at &&, ||, ;, & and newlines outside any block.
func splitTokens(toks []token) [][]token {
	var out [][]token
	var stack []string // the closers awaited
	cmdPos := true
	from := 0
	cut := func(i int) {
		if i > from {
			out = append(out, toks[from:i])
		}
		from = i + 1
	}
	for i, t := range toks {
		if t.kind == tOp {
			inCase := len(stack) > 0 && stack[len(stack)-1] == "esac"
			switch t.raw {
			case "(":
				if !inCase {
					stack = append(stack, ")")
				}
			case ")":
				if !inCase && len(stack) > 0 && stack[len(stack)-1] == ")" {
					stack = stack[:len(stack)-1]
				}
			case "&&", "||", ";", "&", "\n":
				if len(stack) == 0 {
					cut(i)
				}
			}
			cmdPos = t.raw != ")" || inCase // a case's pattern) comes before a command
			continue
		}
		if cmdPos && !t.quoted {
			if c, ok := opens[t.val]; ok {
				stack = append(stack, c)
			} else if closes[t.val] && len(stack) > 0 && stack[len(stack)-1] == t.val {
				stack = stack[:len(stack)-1]
				cmdPos = false
				continue
			}
			cmdPos = leads[t.val]
			continue
		}
		cmdPos = false
	}
	cut(len(toks))
	return out
}

// flatten makes a step of a { } or ( ) group its own steps, else the
// one step.
func flatten(cmd string, toks []token) []Step {
	if inner, ok := group(toks); ok {
		var out []Step
		for _, st := range splitTokens(inner) {
			out = append(out, flatten(cmd, st)...)
		}
		if len(out) > 0 {
			return out
		}
	}
	return []Step{step(cmd, toks)}
}

// group is what's inside toks when they're one { } or ( ) group and
// nothing else but redirections.
func group(toks []token) ([]token, bool) {
	if len(toks) < 2 {
		return nil, false
	}
	var closer string
	switch {
	case toks[0].kind == tOp && toks[0].raw == "(":
		closer = ")"
	case toks[0].kind == tWord && toks[0].raw == "{":
		closer = "}"
	default:
		return nil, false
	}
	end := len(toks)
	for end > 1 && toks[end-1].kind == tWord && isRedirect(toks[end-1].raw) {
		end--
	}
	if end > 2 && toks[end-2].kind == tWord && isBareRedirect(toks[end-2].raw) {
		end -= 2 // > file
	}
	last := toks[end-1]
	if last.raw != closer {
		return nil, false
	}
	// The closer must be the opener's own, not an inner group's.
	depth := 0
	for i := 0; i < end; i++ {
		t := toks[i]
		switch {
		case closer == ")" && t.kind == tOp && t.raw == "(", closer == "}" && t.kind == tWord && t.raw == "{":
			depth++
		case closer == ")" && t.kind == tOp && t.raw == ")", closer == "}" && t.kind == tWord && t.raw == "}":
			depth--
			if depth == 0 && i != end-1 {
				return nil, false
			}
		}
	}
	return toks[1 : end-1], true
}

// isRedirect: a word that redirects (2>&1, >/dev/null, <in, &>log).
func isRedirect(w string) bool {
	w = strings.TrimLeft(w, "0123456789")
	return strings.HasPrefix(w, ">") || strings.HasPrefix(w, "<") || strings.HasPrefix(w, "&>")
}

// isBareRedirect: a redirection whose file is the next word (> file).
func isBareRedirect(w string) bool {
	w = strings.TrimLeft(w, "0123456789")
	switch w {
	case ">", ">>", "<", "&>", "&>>", ">|", "<<<", "<<":
		return true
	}
	return false
}

// wrappers run the command after them (their options and arguments
// skipped as far as can be told).
var wrappers = map[string]bool{"env": true, "sudo": true, "nohup": true, "time": true, "exec": true, "command": true, "nice": true, "xargs": true, "timeout": true, "caffeinate": true, "builtin": true, "noglob": true}

// step reads a step's commands, its loop's items and its filters.
func step(cmd string, toks []token) Step {
	s := Step{Text: strings.TrimSpace(cmd[toks[0].start:toks[len(toks)-1].end])}
	cmdPos, depth, piped := true, 0, false
	wrapped := false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == tOp {
			switch t.raw {
			case "(":
				depth++
			case ")":
				depth--
			case "|", "|&":
				piped = depth == 0
			default:
				piped = false
			}
			cmdPos, wrapped = true, false
			continue
		}
		if isRedirect(t.raw) {
			if isBareRedirect(t.raw) {
				i++
			}
			continue
		}
		if !cmdPos {
			continue
		}
		if !t.quoted {
			if t.val == "for" || t.val == "select" {
				i = s.loop(toks, i)
				cmdPos = false
				continue
			}
			if _, ok := opens[t.val]; ok {
				depth++
			}
			if closes[t.val] {
				depth--
				cmdPos = false
				continue
			}
			if leads[t.val] || t.val == "in" {
				continue
			}
		}
		if isAssignment(t.val) && !t.quoted {
			continue
		}
		if wrapped && (strings.HasPrefix(t.val, "-") || isNumber(t.val)) {
			continue
		}
		name := filepath.Base(t.val)
		if t.dynamic || name == "" || name == "." {
			cmdPos = false
			continue
		}
		if !contains(s.Commands, name) {
			s.Commands = append(s.Commands, name)
		}
		if piped && depth == 0 {
			s.Filters = append(s.Filters, name)
			piped = false
		}
		wrapped = wrappers[name]
		cmdPos = wrapped
	}
	return s
}

// loop reads a for loop's items from toks[i] (for), and says where they end.
func (s *Step) loop(toks []token, i int) int {
	if s.Items != nil || i+2 >= len(toks) || toks[i+2].val != "in" {
		return i + 1
	}
	var items []string
	j := i + 3
	for ; j < len(toks) && toks[j].kind == tWord && toks[j].val != "do"; j++ {
		if toks[j].dynamic {
			items = nil
			for j < len(toks) && toks[j].kind == tWord {
				j++
			}
			return j - 1
		}
		items = append(items, toks[j].val)
	}
	s.Items = items
	return j - 1
}

func isAssignment(w string) bool {
	i := strings.IndexByte(w, '=')
	if i <= 0 {
		return false
	}
	for k := 0; k < i; k++ {
		if !isNameByte(w[k]) && !(w[k] == '+' && k == i-1) {
			return false
		}
	}
	return true
}

func isNumber(w string) bool {
	if w == "" {
		return false
	}
	for _, c := range w {
		if (c < '0' || c > '9') && c != '.' && c != 's' && c != 'm' {
			return false
		}
	}
	return true
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// A Proc is a process the shell runs, by its arguments.
type Proc []string

// interpreters run the script named after them.
var interpreters = map[string]bool{"sh": true, "bash": true, "zsh": true, "python": true, "python3": true, "node": true, "ruby": true, "perl": true, "osascript": true}

// names are a process's program and, for an interpreter, its script.
func (p Proc) names() []string {
	if len(p) == 0 {
		return nil
	}
	n := []string{filepath.Base(strings.TrimPrefix(p[0], "-"))}
	if interpreters[n[0]] {
		for _, a := range p[1:] {
			if !strings.HasPrefix(a, "-") {
				n = append(n, filepath.Base(a))
				break
			}
		}
	}
	return n
}

// runs: one of the step's programs is p's (swift running as swift-test
// counts).
func runs(s Step, p Proc) bool {
	for _, n := range p.names() {
		for _, c := range s.Commands {
			if n == c || strings.HasPrefix(n, c+"-") || strings.TrimSuffix(n, filepath.Ext(n)) == c {
				return true
			}
		}
	}
	return false
}

// Running is the step that's running, from from on (steps only move
// forward), by the processes running now: the one most of them belong
// to, the earliest of those that tie. -1 if none does.
func Running(steps []Step, procs []Proc, from int) int {
	best, score := -1, 0
	for i := max(from, 0); i < len(steps); i++ {
		n := 0
		for _, p := range procs {
			if runs(steps[i], p) {
				n++
			}
		}
		if n > score {
			best, score = i, n
		}
	}
	return best
}

// Item is the for loop item being worked on, from from on: the first
// one a process's arguments name. -1 if none does.
func Item(items []string, procs []Proc, from int) int {
	for i := max(from, 0); i < len(items); i++ {
		if len(items[i]) < 2 {
			continue
		}
		for _, p := range procs {
			for _, a := range p[min(1, len(p)):] {
				if strings.Contains(a, items[i]) {
					return i
				}
			}
		}
	}
	return -1
}
