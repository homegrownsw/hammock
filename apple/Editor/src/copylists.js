// Copying lists. The page draws a list's numbers and bullets with CSS, which
// WebKit and Chromium leave out of what they copy, so a selection with list
// items in it is put on the clipboard here instead: its text with the markers,
// and as HTML, for apps that paste a list as one.

const squash = (s) => s.replace(/\s+/g, "")

/**
 * The browser's text for a selection, with markers added. runs are the
 * selection's text nodes in order, { text, marker? }: a marker goes before the
 * run's text. The browser decides the line breaks, and may leave a run out
 * (what can't be selected), so each is matched by its letters, not its spaces.
 */
export function withMarkers(text, runs) {
  let out = "", at = 0
  for (const run of runs) {
    const letters = squash(run.text)
    if (!letters) continue
    let start = at
    while (start < text.length && /\s/.test(text[start])) start++
    let end = start, k = 0
    while (end < text.length && k < letters.length) {
      if (text[end] === letters[k]) k++
      else if (!/\s/.test(text[end])) break
      end++
    }
    if (k < letters.length) continue
    out += text.slice(at, start) + (run.marker || "") + text.slice(start, end)
    at = end
  }
  return out + text.slice(at)
}


/** A list item's number, as the page shows it. */
function numberOf(li) {
  const items = [...li.parentElement.children].filter((el) => el.tagName === "LI")
  return Number(li.parentElement.getAttribute("start") ?? 1) + items.indexOf(li)
}

/** What a list item starts with in text, indented by how deep it is. A task's box is text already. */
function markerOf(li) {
  let depth = 0
  for (let el = li.parentElement.parentElement?.closest("li"); el; el = el.parentElement.closest("li")) depth++
  const mark = li.classList.contains("task") ? "" : li.parentElement.tagName === "OL" ? `${numberOf(li)}. ` : "- "
  return "   ".repeat(depth) + mark
}

/** The selected text nodes, each with the selected part and the item it starts, if it does. */
function runsIn(range) {
  const root = range.commonAncestorContainer
  if (root.nodeType === Node.TEXT_NODE) return []
  const runs = []
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT)
  for (let node; (node = walker.nextNode());) {
    if (!range.intersectsNode(node)) continue
    const from = node === range.startContainer ? range.startOffset : 0
    const to = node === range.endContainer ? range.endOffset : node.length
    const text = node.data.slice(from, to)
    if (!text.trim()) continue
    // An item starts with its first text, if the selection has that from its start.
    const li = node.parentElement.closest("li")
    const starts = li && !node.data.slice(0, from).trim() && firstText(li) === node
    runs.push({ text, li, marker: starts ? markerOf(li) : "" })
  }
  return runs
}

function firstText(el) {
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
  for (let node; (node = walker.nextNode());) if (node.data.trim()) return node
  return null
}

/** The selected part of a block, as plain HTML: no classes or styles, and lists that start where the selection does. */
function htmlOf(block, range, items) {
  const part = document.createRange()
  part.selectNodeContents(block)
  if (range.compareBoundaryPoints(Range.START_TO_START, part) > 0) part.setStart(range.startContainer, range.startOffset)
  if (range.compareBoundaryPoints(Range.END_TO_END, part) < 0) part.setEnd(range.endContainer, range.endOffset)
  // Each list cut at its top counts on from its first item copied.
  const cut = []
  for (let el = part.startContainer; el && el !== block.parentElement; el = el.parentElement) {
    if (el.tagName !== "OL") continue
    const first = [...el.children].find((li) => [...items].some((item) => li.contains(item)))
    cut.unshift(first ? numberOf(first) : 1)
  }
  let html = part.cloneContents()
  let el = part.commonAncestorContainer
  if (el.nodeType === Node.TEXT_NODE) el = el.parentElement
  for (; el !== block.parentElement; el = el.parentElement) {
    const copy = el.cloneNode(false)
    copy.append(html)
    html = copy
  }
  // What the selection only touched the edge of.
  for (const li of [...html.querySelectorAll("li")].reverse()) if (!li.textContent.trim()) li.remove()
  for (const x of html.querySelectorAll("wbr, button, .sf, img")) x.remove()
  for (let node = html; node && cut.length; node = node.firstElementChild) {
    if (node.tagName === "OL") node.setAttribute("start", cut.shift())
  }
  for (const x of [html, ...html.querySelectorAll("*")]) {
    for (const { name } of [...x.attributes]) if (name !== "href" && name !== "start") x.removeAttribute(name)
  }
  return html.outerHTML
}

/** Handles a copy whose selection has list items in it; any other is the browser's. */
export function copyLists(e) {
  const sel = document.getSelection()
  if (!sel || sel.isCollapsed || !sel.rangeCount) return
  const text = sel.toString()
  // Words or a line of a list are copied as just that.
  if (!text.trim().includes("\n")) return
  const range = sel.getRangeAt(0)
  const runs = runsIn(range)
  if (!runs.some((r) => r.marker)) return
  const items = new Set(runs.map((r) => r.li).filter(Boolean))
  const root = range.commonAncestorContainer
  const around = root.closest(".sel")
  const blocks = around ? [around] : [...root.querySelectorAll(".sel")].filter((el) => range.intersectsNode(el))
  e.clipboardData.setData("text/plain", withMarkers(text, runs))
  e.clipboardData.setData("text/html", blocks.map((b) => htmlOf(b, range, items)).join(""))
  e.preventDefault()
}
