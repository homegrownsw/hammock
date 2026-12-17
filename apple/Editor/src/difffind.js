// Find in a diff pane (src/diff.js): where a file's matches are, worked
// out from its two sides (a file's code is only drawn near the screen).

import { Text } from "@codemirror/state"
import { Chunk } from "@codemirror/merge"
import { fold, matchesIn } from "./find.js"

/** A side's text as CodeMirror splits it into lines. */
export const textOf = (s) => Text.of(s.split(/\r\n?|\n/))

/**
 * The matches of q (folded) in a file's diff, in the order they show, each
 * { side: "old"|"new", line, at }: the new side's every line, and the old
 * side's lines taken out (unified, which shows the rest once, as the new
 * side's) or all of them (split), each where it shows beside the new side.
 * Lines folded away as unchanged count too: they're unfolded to be shown.
 */
export function diffMatches(oldText, newText, q, { unified = false, diffConfig } = {}) {
  if (!q) return []
  const a = textOf(oldText || ""), b = textOf(newText || "")
  const chunks = oldText && newText ? Chunk.build(a, b, diffConfig) : []
  const out = []
  if (newText) {
    for (let n = 1; n <= b.lines; n++) {
      for (const at of matchesIn(fold(b.line(n).text), q)) out.push({ side: "new", line: n, at, row: 2 * n + 1 })
    }
  }
  if (!oldText) return out
  // Each old line's row beside the new side: in a change, just above the
  // lines that replaced it; unchanged, beside its twin.
  const after = (t, pos) => (pos > t.length ? t.lines + 1 : t.lineAt(pos).number)
  let ci = 0, delta = 0
  const whole = !newText // a file taken out: every line is a deletion
  for (let n = 1; n <= a.lines; n++) {
    const pos = a.line(n).from
    // Past the changes before it (one only adding lines, at or before it, too).
    while (ci < chunks.length && chunks[ci].toA <= pos) {
      delta = after(b, chunks[ci].toB) - after(a, chunks[ci].toA)
      ci++
    }
    const c = chunks[ci]
    const changed = whole || (c && c.fromA <= pos && pos < c.toA)
    if (unified && !changed) continue
    const row = whole ? 1 : changed ? after(b, c.fromB) : n + delta
    for (const at of matchesIn(fold(a.line(n).text), q)) out.push({ side: "old", line: n, at, row: 2 * row })
  }
  return out.sort((x, y) => x.row - y.row || x.line - y.line || x.at - y.at)
}
