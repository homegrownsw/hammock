// Find in a page (the Mac's find bar, over the agent view and diff panes):
// case-insensitive matching, matches as DOM ranges, and painting them with
// the CSS Custom Highlight API, which leaves the page's elements alone.

/** s lowercased, keeping its length (a letter that lowercases to two keeps its case). */
export function fold(s) {
  const l = s.toLowerCase()
  if (l.length === s.length) return l
  let out = ""
  for (const c of s) { const d = c.toLowerCase(); out += d.length === c.length ? d : c }
  return out
}

/** Where q (already folded) starts in text (folded), each match after the last. */
export function matchesIn(text, q) {
  const at = []
  if (!q) return at
  for (let i = text.indexOf(q); i >= 0; i = text.indexOf(q, i + q.length)) at.push(i)
  return at
}

/** The index of the last start at or before pos (starts ascending). */
export function locate(starts, pos) {
  let lo = 0, hi = starts.length - 1
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1
    if (starts[mid] <= pos) lo = mid
    else hi = mid - 1
  }
  return lo
}

/** root's text nodes (but those in skip's elements), and where each starts in their text read as one. */
function textNodes(root, skip) {
  const nodes = [], starts = []
  let text = ""
  const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, skip ? {
    acceptNode: (n) => (n.parentElement?.closest(skip) ? NodeFilter.FILTER_REJECT : NodeFilter.FILTER_ACCEPT),
  } : null)
  for (let n = walk.nextNode(); n; n = walk.nextNode()) {
    nodes.push(n)
    starts.push(text.length)
    text += n.nodeValue
  }
  return { nodes, starts, text }
}

/** root's text as rangesIn reads it. */
export const textIn = (root, skip) => textNodes(root, skip).text

/**
 * The matches of q (folded) in root's text, as ranges, with where each
 * starts in that text: its text nodes read as one, so a match can run
 * across elements (a highlighted token, a link). skip: elements whose text
 * doesn't count.
 */
export function rangesIn(root, q, skip) {
  const { nodes, starts, text } = textNodes(root, skip)
  const out = []
  if (!nodes.length) return out
  for (const at of matchesIn(fold(text), q)) {
    const a = locate(starts, at), b = locate(starts, at + q.length - 1)
    const r = new Range()
    r.setStart(nodes[a], at - starts[a])
    r.setEnd(nodes[b], at + q.length - starts[b])
    out.push({ range: r, at })
  }
  return out
}

/** Shows ranges as matches, and current as the current one (null: none). */
export function paint(ranges, current) {
  const hl = globalThis.CSS && CSS.highlights
  if (!hl) return
  hl.delete("find")
  hl.delete("find-current")
  if (ranges.length) hl.set("find", new Highlight(...ranges))
  if (current) {
    const h = new Highlight(current)
    h.priority = 1 // over the others
    hl.set("find-current", h)
  }
}

/** The highlights' colours (Ghostty's, as the terminal's find shows them). */
export const findCSS = `
::highlight(find) { background-color: #ffe082; color: #000; }
::highlight(find-current) { background-color: #f2a57e; color: #000; }
`

