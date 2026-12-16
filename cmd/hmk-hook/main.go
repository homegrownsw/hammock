// Command hmk-hook is what agents' hooks run to tell Hammock what they're
// doing: `hmk-hook HARNESS [EVENT] [JSON]` does what `hmk hook HARNESS
// [EVENT] [JSON]` does (hookfwd.Forward), and always exits 0. Agents run it
// around every tool call, so it links only the standard library and
// Hammock's leaf packages, and starts far faster than hmk, whose package
// initialisers (the TUI's, the daemon's) run before main however little it
// does.
package main

import (
	"os"

	"github.com/homegrownsw/hammock/internal/hookfwd"
)

func main() {
	hookfwd.Forward(os.Args[1:], os.Stdin, os.Stdout)
}
