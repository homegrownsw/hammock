// The agent view's conversation, drawn in a web view (agent.html): an
// experiment beside the native one (AgentViews.swift), which it matches row
// for row. The app keeps the model (AgentSession) and sends the rows that
// changed (AgentWebView.swift); this page draws them and owns the scrolling:
// following the end as rows arrive, keeping your place when rows above you
// change, Latest, and earlier messages. The composer and prompt cards are the
// app's own, floating over the page (its bottom inset).

import MarkdownIt from "markdown-it"
import { fold, matchesIn, rangesIn, textIn, paint, findCSS } from "./find.js"
import { copyLists } from "./copylists.js"
import { esc, highlight } from "./highlight.js"
import { linkBareAddresses } from "./linkify.js"
import { drawPictures, filePicture, missing, webPicture } from "./pictures.js"

const post = (m) => { try { window.webkit.messageHandlers.hammock.postMessage(m) } catch (e) { /* not in the app */ } }
const $ = (id) => document.getElementById(id)
/** What the scrolling did, to the app's DevLog (the agent view's). */
window.addEventListener("error", (e) => post({ type: "log", text: `error: ${e.message} at ${e.lineno}:${e.colno}` }))
const log = (what) => post({ type: "log", text: `${what}: top ${Math.round(se?.scrollTop ?? 0)} max ${Math.round(maxTop?.() ?? 0)} view ${se?.clientHeight} insets ${insetTop}/${insetBottom} follow ${follow}` })
const firstLine = (s) => String(s || "").split("\n")[0]

// ---- what the app sets ----

let cfg = { platform: "mac", codeWrap: "prose", canOpenDiff: false, agentName: "Claude" }
const symbolNames = new Set()

function configure(c) {
  cfg = { ...cfg, ...c }
  const r = document.documentElement.style
  const f = c.fonts || {}
  if (f.family) r.setProperty("--font", f.family)
  if (f.size) r.setProperty("--size", f.size + "px")
  if (f.lineHeight) r.setProperty("--lh", f.lineHeight + "px")
  if (f.gap != null) r.setProperty("--gap", f.gap + "px")
  if (f.code) r.setProperty("--code", f.code)
  if (f.codeSize) r.setProperty("--code-size", f.codeSize + "px")
  if (f.codeLineHeight) r.setProperty("--code-lh", f.codeLineHeight + "px")
  for (const [k, v] of Object.entries(f.lines || {})) r.setProperty(`--lh-${k}`, v + "px")
  if (f.spacing != null) r.setProperty("--sp", f.spacing + "px")
  // SwiftUI sets SF's tracking for the size; WebKit's can differ (its SF
  // Mono was 4% narrower). The app measured a sample in its own fonts: the
  // difference, spread over its letters, is the page's letter spacing.
  document.documentElement.classList.toggle("preview", !!c.preview)
  if (c.calibrate) {
    for (const [key, family, size, prop, weight] of [["body", f.family, f.size, "--track", 400], ["bold", f.family, f.size, "--bold-track", 700],
                                                     ["code", f.code, f.codeSize, "--code-track", 400]]) {
      const cal = c.calibrate[key]
      if (!cal) continue
      const m = $("measure")
      m.style.font = `${weight} ${size}px ${family}`
      m.style.letterSpacing = "0px"
      m.textContent = cal.text
      const web = m.getBoundingClientRect().width
      const track = (cal.width - web) / cal.text.length
      r.setProperty(prop, (Math.abs(track) < 0.01 ? 0 : track) + "px")
      post({ type: "log", text: `${key}: native ${cal.width.toFixed(1)} web ${web.toFixed(1)} track ${track.toFixed(3)}` })
    }
  }
  for (const k of ["caption", "caption2", "callout", "button"]) if (c.metrics?.[k]) r.setProperty("--" + k, c.metrics[k] + "px")
  for (const mode of ["light", "dark"]) {
    for (const [k, v] of Object.entries(c.colors?.[mode] || {})) r.setProperty(`--${mode[0]}-${k}`, v)
  }
  if (c.symbols) {
    let css = ""
    for (const [name, s] of Object.entries(c.symbols)) {
      symbolNames.add(name)
      css += `.sf-${cls(name)}{--m:url(${s.url});--w:${s.w};--h:${s.h}}\n`
    }
    let style = $("symbols")
    if (!style) { style = document.createElement("style"); style.id = "symbols"; document.head.appendChild(style) }
    style.textContent = css
  }
  document.body.classList.toggle("touch", cfg.platform !== "mac")
  if (c.scheme) setScheme(c.scheme)
  document.body.classList.toggle("mac", cfg.platform === "mac")
  document.body.classList.toggle("ios", cfg.platform === "ios")
  if (c.fonts || c.codeWrap || c.canOpenDiff != null) rebuildAll()
  // Lines cut in the middle are cut again in these fonts.
  fitWidth = -1
  requestAnimationFrame(contentResized)
}

/**
 * Light or dark as the app says, not the WebView: Android's follows the
 * system, and the app has its own setting. The page's dark rules (media
 * queries) then apply always, or never.
 */
const mediaWas = new WeakMap()
function setScheme(scheme) {
  for (const sheet of document.styleSheets) {
    let rules
    try { rules = sheet.cssRules } catch { continue }
    for (const rule of rules) {
      if (!(rule instanceof CSSMediaRule)) continue
      if (!mediaWas.has(rule)) mediaWas.set(rule, rule.media.mediaText)
      const was = mediaWas.get(rule)
      if (!was.includes("prefers-color-scheme: dark")) continue
      rule.media.mediaText = scheme === "dark" ? was.replace(/\(prefers-color-scheme: dark\)/, "all") : "not all"
    }
  }
  document.documentElement.style.colorScheme = scheme
}

const cls = (name) => name.replace(/\./g, "-")
/** An SF Symbol, in the text's colour and at its size. */
function sym(name, extra = "") {
  return `<i class="sf sf-${cls(name)}${extra ? " " + extra : ""}" aria-hidden="true"></i>`
}

// ---- Markdown, as the native view reads it ----

// Bare absolute paths become file links, as Markdown.inline makes them.
const barePath = /(?<![\w`(\[/])(\/(?:Users|tmp|private|var|opt|Volumes)\/[^\s`)\]"'<>]+[^\s`)\]"'<>.,:;])/g

function createMd() {
  // Single newlines break lines, as the native view keeps them.
  const md = drawPictures(linkBareAddresses(new MarkdownIt({ html: false, linkify: true, breaks: true })))
  md.renderer.rules.fence = (toks, i) => {
    const t = toks[i]
    return codeBlock(t.content.replace(/\n$/, ""), (t.info || "").trim().split(/\s/)[0])
  }
  md.renderer.rules.code_block = (toks, i) => codeBlock(toks[i].content.replace(/\n$/, ""), "")
  // A path in code can break after a "/", as the native text's does.
  md.renderer.rules.code_inline = (toks, i) => `<code>${esc(toks[i].content).replace(/\//g, "/<wbr>")}</code>`
  md.renderer.rules.text = (toks, i) => esc(toks[i].content).replace(/\//g, "/<wbr>")
  md.renderer.rules.table_open = () => `<div class="tbl sel"><table>`
  md.renderer.rules.table_close = () => `</table></div>`
  md.renderer.rules.ordered_list_open = (toks, i) => {
    const start = toks[i].attrGet("start")
    return start != null ? `<ol start="${esc(start)}" style="counter-reset:n ${Number(start) - 1}">` : "<ol>"
  }
  md.core.ruler.push("hammock_tasks", (state) => {
    const toks = state.tokens
    for (let i = 2; i < toks.length; i++) {
      const inline = toks[i]
      if (inline.type !== "inline" || toks[i - 1].type !== "paragraph_open" || toks[i - 2].type !== "list_item_open") continue
      const first = inline.children?.[0]
      const m = first && first.type === "text" && /^\[([ xX~])\][ \t]/.exec(first.content)
      if (!m) continue
      first.content = first.content.slice(m[0].length)
      const on = m[1] === "x" || m[1] === "X"
      const box = new state.Token("html_inline", "", 0)
      box.content = `<span class="box${on ? " on" : ""}">${on ? "☑︎" : "☐"}</span>`
      inline.children.unshift(box)
      toks[i - 2].attrJoin("class", "task")
    }
  })
  md.core.ruler.push("hammock_paths", (state) => {
    for (const t of state.tokens) {
      if (t.type !== "inline" || !t.children) continue
      const out = []
      let inLink = 0
      for (const c of t.children) {
        if (c.type === "link_open") inLink++
        if (c.type === "link_close") inLink--
        barePath.lastIndex = 0
        if (c.type !== "text" || inLink > 0 || !barePath.test(c.content)) { out.push(c); continue }
        barePath.lastIndex = 0
        let last = 0, m
        const text = (s) => { const x = new state.Token("text", "", 0); x.content = s; return x }
        while ((m = barePath.exec(c.content))) {
          if (m.index > last) out.push(text(c.content.slice(last, m.index)))
          const open = new state.Token("link_open", "a", 1)
          open.attrs = [["href", "file://" + encodeURI(m[1])]]
          out.push(open, text(m[1]), new state.Token("link_close", "a", -1))
          last = m.index + m[0].length
        }
        if (last < c.content.length) out.push(text(c.content.slice(last)))
      }
      t.children = out
    }
  })
  return md
}
const md = createMd()
/** What a message's Markdown is drawn with: its block's id, for its pictures. */
const drawnFor = (id) => ({ id, webState: (ref) => (images.get(ref) ? "loaded" : web.get(ref)) })

/** A message's Markdown: prose blocks, code blocks and tables. */
function markdownEl(text, id) {
  // Prose that runs together (headings, paragraphs, lists, quotes) goes in
  // one block, at the native view's spacing; code and tables stand apart.
  // The parsed elements are moved into place, not written out and parsed again.
  const tmp = document.createElement("div")
  tmp.innerHTML = md.render(text || "", drawnFor(id))
  const root = document.createElement("div")
  root.className = "md"
  let prose = null
  for (const el of Array.from(tmp.children)) {
    if (el.classList.contains("code") || el.classList.contains("tbl") || el.tagName === "HR") {
      prose = null
      root.appendChild(el)
    } else {
      if (!prose) { prose = document.createElement("div"); prose.className = "prose sel"; root.appendChild(prose) }
      prose.appendChild(el)
    }
  }
  return root
}

/** The same, as HTML, for rows made as a whole from a string. */
const markdown = (text, id) => markdownEl(text, id).outerHTML

/** One line of Markdown, without links (a row you tap as a whole). */
function inlineText(s) {
  // One line (a title): no links, and no breaks after "/" (Chromium breaks at
  // <wbr> even where white-space is nowrap).
  return md.renderInline(s || "", { plain: true }).replace(/<a [^>]*>|<\/a>|<wbr>/g, "")
}

/** One line or more, with links (your messages). */
function inlineLinked(s, id) {
  return md.renderInline(s || "", drawnFor(id))
}

// ---- code blocks ----

const PROSE_LANGS = new Set(["markdown", "md", "text", "txt", "plain", "plaintext"])
// What you've switched on a code block (wrapped or not), by what it holds,
// so it lasts as the row is drawn again.
const wrapChoice = new Map()

/** A short name for what a block holds (cyrb53), so its data-key isn't a second copy of its text. */
function hashKey(s) {
  let h1 = 0xdeadbeef, h2 = 0x41c6ce57
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    h1 = Math.imul(h1 ^ c, 2654435761)
    h2 = Math.imul(h2 ^ c, 1597334677)
  }
  h1 = Math.imul(h1 ^ (h1 >>> 16), 2246822507) ^ Math.imul(h2 ^ (h2 >>> 13), 3266489909)
  h2 = Math.imul(h2 ^ (h2 >>> 16), 2246822507) ^ Math.imul(h1 ^ (h1 >>> 13), 3266489909)
  return (4294967296 * (2097151 & h2) + (h1 >>> 0)).toString(36) + "-" + s.length.toString(36)
}

function codeBlock(code, lang, { max = 420, wraps = false } = {}) {
  const l = (lang || "").toLowerCase()
  const key = hashKey(l + "\0" + code)
  let wrap = wrapChoice.get(key)
  if (wrap === undefined) wrap = cfg.codeWrap === "always" ? true : cfg.codeWrap === "never" ? false : wraps || PROSE_LANGS.has(l)
  return `<div class="code${wrap ? " wrap" : ""}" style="--max:${max}px" data-key="${esc(key)}">` +
    `<div class="code-head"><span class="lang">${esc(lang || "code")}</span>` +
    `<button data-act="wrap" class="${wrap ? "" : "off"}">${sym("arrow.turn.down.left")}Wrap</button>` +
    `<button data-act="copy">${sym("doc.on.doc")}<span>Copy</span></button></div>` +
    `<pre class="sel"><code>${highlight(code, lang)}</code></pre></div>`
}

// ---- rows ----

const opened = new Set()
/** Elements made since pictures were last looked for (loadImages): only they can hold a box for a picture the page has already. */
let unseen = []

function toolIcon(b) {
  switch (b.tool) {
    case "Bash": return "terminal"
    case "Read": return "doc.text"
    case "Write": return "doc.badge.plus"
    case "Edit": case "MultiEdit": case "NotebookEdit": return "pencil"
    case "Grep": case "Glob": case "ToolSearch": return "magnifyingglass"
    case "WebFetch": case "WebSearch": return "globe"
    case "TodoWrite": return "checklist"
    case "Skill": return "wand.and.stars"
    default: return b.tool?.startsWith("mcp__") ? "puzzlepiece.extension" : "wrench.and.screwdriver"
  }
}

function runningTime(sinceMs) {
  return sinceMs > 0 ? `<span class="time" data-since="${sinceMs}">${elapsed(sinceMs)}</span>` : ""
}
function elapsed(sinceMs) {
  const s = Math.max(0, Math.floor((Date.now() - sinceMs) / 1000))
  if (s < 60) return s + "s"
  if (s < 3600) return `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, "0")}s`
  return `${Math.floor(s / 3600)}h ${String(Math.floor((s % 3600) / 60)).padStart(2, "0")}m`
}

function status(b) {
  if (b.pending) return `<span class="st">${runningTime(b.time)}<span class="spin" role="img" aria-label="Running"></span></span>`
  if (b.error) return `<span class="st bad" role="img" aria-label="Failed">${sym("xmark.circle.fill")}</span>`
  return `<span class="st ok" role="img" aria-label="Done">${sym("checkmark.circle.fill")}</span>`
}

// One chevron, turned down when open: it turns as the row opens (animateRow).
const chev = (open, shown = true) => `<span class="chev${open ? " open" : ""}${shown ? "" : " none"}">${sym("chevron.right")}</span>`

/** Whether a row's button has it open, for VoiceOver. */
const expanded = (open) => ` aria-expanded="${open}"`

function pics(refs, max, numbered = false) {
  // A box, as AgentImageView: loading, then the picture (a video's first
  // frame, with a play badge), or what it is when it can't be shown. A sent
  // message's are numbered, as its chips say (AttachmentTile).
  return refs.map((r, i) => `<span class="tile">` +
    `<span class="pic${isVideo(r) ? " video" : ""}" data-ref="${esc(r)}" role="button" aria-label="${isVideo(r) ? "Open video" : "Open picture"}" style="--max:${max}px"><span class="spin"></span></span>` +
    (numbered ? `<span class="num">#${i + 1}</span>` : "") + `</span>`).join("")
}

function diffView(d, preview) {
  const all = d.lines || []
  const shown = all.slice(0, preview || 5000)
  const more = all.length - shown.length
  const top = all.reduce((m, l) => Math.max(m, l[1] || 0, l[2] || 0), 0)
  const digits = top ? String(top).length : 0
  const pad = (n) => { const s = n ? String(n) : ""; return " ".repeat(Math.max(0, digits - s.length)) + s }
  let lines = ""
  for (const [k, o, n, t] of shown) {
    const gut = digits ? `<span class="gut">${pad(o)} ${pad(n)}  </span>` : ""
    lines += `<div class="ln ${k}">${gut}${esc(t || " ")}</div>`
  }
  const head = `<div class="dhead"><span class="doc">${sym("doc.text")}</span><span class="dname">${esc(d.name)}</span>` +
    (d.folder ? `<span class="dfolder">&lrm;${esc(d.folder)}&lrm;</span>` : "") + `<span class="spacer"></span>` +
    `<button data-act="copydiff" title="Copy the diff">${sym("doc.on.doc")}</button>` +
    (cfg.canOpenDiff ? `<button data-act="opendiff" data-path="${esc(d.path)}" title="Open in Diff Pane">${sym("rectangle.split.2x1")}</button>` : "") + `</div>`
  return `<div class="diff${preview ? " peek" : ""}${more > 0 ? " more" : ""}">${head}<div class="lines${preview ? "" : " sel"}">${lines}</div>` +
    (more > 0 ? `<div class="dmore">${more === 1 ? "1 more line" : more + " more lines"}</div>` : "") + `</div>`
}

function toolRow(b, compact = false) {
  const toggled = opened.has(b.id)
  const open = b.bang ? !toggled : toggled
  const showsInput = !!b.input && (b.tool === "Bash" || !b.tool.startsWith("Read")) && !(b.bang && !b.input.includes("\n"))
  const opens = !!b.diff || showsInput || !!b.output
  let h = `<button class="head" data-toggle="${esc(b.id)}"${opens ? expanded(open) : " disabled"}>`
  if (b.bang) h += `<span class="bang">!</span><span class="cmd mid">${esc(firstLine(b.input))}</span>`
  else h += `<span class="icon">${sym(toolIcon(b))}</span><span class="title mid">${inlineText(b.title || b.tool)}</span>`
  if (b.added > 0 || b.removed > 0) h += `<span class="add">+${b.added}</span><span class="del">−${b.removed}</span>`
  h += `<span class="spacer"></span>${status(b)}${chev(open, opens)}</button>`
  let body = ""
  if (b.images?.length) body += pics(b.images, 300)
  if (!open && b.diff) body += diffView(b.diff, compact ? 4 : 8).replace('class="diff peek', `data-open="${esc(b.id)}" class="diff peek`)
  if (open && opens) {
    if (b.diff) body += diffView(b.diff, 0)
    else if (showsInput) body += codeBlock(b.input, b.tool === "Bash" ? "bash" : "", { max: 200, wraps: true })
    if (b.output) body += codeBlock(b.output, "output", { max: 260, wraps: true })
  }
  return `<div class="tool${compact ? " compact" : ""}${open ? " open" : ""}" data-tid="${esc(b.id)}">${h}${body ? `<div class="body">${body}</div>` : ""}</div>`
}

function groupHead(r) {
  const running = [...r.tools].reverse().find((t) => t.pending)
  const last = r.tools[r.tools.length - 1]
  return `<button class="head" data-toggle="${esc(r.id)}"${expanded(opened.has(r.id))}><span class="icon">${sym("square.stack.3d.up")}</span>` +
    `<span class="title">${esc(r.summary)}</span>` +
    (r.failed ? `<span class="fail">· ${esc(r.failed)}</span>` : "") +
    // What it's doing, or last did (a command's description), as the terminal shows.
    (last?.title ? `<span class="last mid">· ${inlineText(last.title)}</span>` : "") +
    `<span class="spacer"></span>` +
    (running ? `<span class="st">${runningTime(running.time)}<span class="spin"></span></span>` : "") + chev(opened.has(r.id)) + `</button>`
}

/** A closed run's pictures, under its head. */
function groupPics(r) {
  const imgs = r.tools.flatMap((t) => t.images || [])
  return imgs.length ? `<div class="body pics">${pics(imgs, 300)}</div>` : ""
}

function groupRow(r) {
  const open = opened.has(r.id)
  const body = open ? `<div class="body">${r.tools.map((t) => toolRow(t, true)).join("")}</div>` : groupPics(r)
  return `<div class="tool group${open ? " open" : ""}">${groupHead(r)}${body}</div>`
}

const fromHTML = (html) => { const t = document.createElement("template"); t.innerHTML = html; return t.content.firstElementChild }

/**
 * A run of tools that changed, changed in place: its head, and only the
 * tools in it that changed (a long run grows a call at a time, and its
 * pictures would be decoded again if it were all made again). False when
 * it can't be (it was something else, or opened or closed since).
 */
function patchGroup(el, old, r) {
  const root = el.firstElementChild
  const open = opened.has(r.id)
  if (old?.kind !== "group" || r.kind !== "group" || !root?.classList.contains("group") || root.classList.contains("open") !== open) return false
  const made = []
  // What it last drew is kept on it, rather than drawn again from old to compare.
  const head = groupHead(r)
  if (head !== (root._head ?? groupHead(old))) { const h = fromHTML(head); root.firstElementChild.replaceWith(h); made.push(h) }
  root._head = head
  const body = root.querySelector(":scope > .body")
  if (!open) {
    const pics = groupPics(r)
    if (pics !== (root._pics ?? groupPics(old))) {
      const n = pics ? fromHTML(pics) : null
      if (body && n) body.replaceWith(n); else if (body) body.remove(); else if (n) root.appendChild(n)
      if (n) unseen.push(n)
    }
    root._pics = pics
  } else {
    if (!body) return false
    const had = new Map(old.tools.map((t) => [t.id, t]))
    const kids = new Map([...body.children].map((c) => [c.dataset.tid, c]))
    let prev = null
    for (const t of r.tools) {
      let c = kids.get(t.id)
      kids.delete(t.id)
      if (!c || had.get(t.id) !== t) {
        const n = fromHTML(toolRow(t, true))
        if (c) c.replaceWith(n)
        c = n
        made.push(n)
      }
      const at = prev ? prev.nextElementSibling : body.firstElementChild
      if (at !== c) body.insertBefore(c, at)
      prev = c
    }
    for (const c of kids.values()) c.remove()
  }
  unseen.push(...made)
  for (const m of made) if (m.querySelector(".mid, .code pre, .diff .lines") || m.matches(".mid")) fitSoon(m)
  return true
}

/** Pictures already shown in a row about to be replaced, moved to the new one, not decoded again. */
function keepPictures(from, to) {
  const shownPics = new Map()
  for (const p of from.querySelectorAll(".pic.loaded")) if (!shownPics.has(p.dataset.ref)) shownPics.set(p.dataset.ref, p)
  if (!shownPics.size) return
  for (const box of to.querySelectorAll(".pic:not(.set)")) {
    const p = shownPics.get(box.dataset.ref)
    if (!p) continue
    shownPics.delete(box.dataset.ref)
    box.className = p.className
    box.replaceChildren(...p.childNodes)
  }
}

function userRow(r, pending = false) {
  const refs = r.images || []
  const id = pending ? "" : r.id // on its way, it isn't a block yet
  // Each attachment's chip where it sat in the text (RichBubbleText), when it says.
  const rich = r.rich || ""
  let body
  if (rich.includes("￼")) {
    const parts = rich.split("￼")
    body = parts.map((p, k) => (p ? inlineLinked(p, id) : "") + (k < parts.length - 1 && k < refs.length ? chip(refs[k], k + 1) : "")).join("")
  } else {
    const text = (r.text || "").replace(/￼/g, "")
    body = text.trim() ? inlineLinked(text, id) : ""
  }
  // The bubble keeps its text's line breaks (pre-wrap): without the <br>
  // Markdown makes of each too, a break isn't two.
  body = body.replace(/<br>\n/g, "\n")
  return `<div class="user${pending ? " pending" : ""}">${pics(refs, 200, true)}` +
    (body || r.from ? `<div class="bubble${pending ? "" : " sel"}${r.from ? " agent" : ""}">${r.from ? sender(r.from, !body) : ""}${body}</div>` : "") + `</div>`
}

/** Who sent a message that isn't yours, at its bubble's top: the other agent's icon and its pane's name. */
function sender(f, alone) {
  return `<div class="from${alone ? " alone" : ""}">${f.icon ? `<img src="${esc(f.icon)}" alt="">` : sym("terminal")}<span>Message from <b>${esc(f.name)}</b></span></div>`
}

/** An attachment's chip in a sent message: its thumbnail and number (ChipLabel). */
function chip(ref, n) {
  const url = shown.has(ref) ? images.get(ref) : ""
  const thumb = url ? `<img src="${url}" alt="">` : sym(isVideo(ref) ? "film" : "photo")
  return `<span class="chip"><span class="ct" data-thumb="${esc(ref)}">${thumb}</span>#${n}</span>`
}

function thinkingRow(r) {
  if (r.text.trim()) return markdown(r.text.trim(), r.id)
  const open = opened.has(r.id)
  const words = r.seconds != null ? (r.seconds > 1 ? `Thought for ${r.seconds}s` : "Thought briefly") : "Thinking"
  return `<div class="thought${open ? " open" : ""}"><button class="head" data-toggle="${esc(r.id)}"${r.text ? expanded(open) : " disabled"}>` +
    `<span class="ic">${sym("brain")}</span>${words}${r.text ? chev(open) : ""}</button>` +
    (open ? `<div class="body sel">${esc(r.text)}</div>` : "") + `</div>`
}

function noteRow(b) {
  const open = opened.has(b.id)
  return `<div class="note${open ? " open" : ""}"><button class="head" data-toggle="${esc(b.id)}"${b.output ? expanded(open) : " disabled"}>` +
    `<span>${esc(b.text)}</span>${b.output ? chev(open) : ""}</button>` + (open ? `<div class="body">${markdown(b.output, b.id)}</div>` : "") + `</div>`
}

function questionCard(b) {
  let h = `<div class="card question"><div class="label">${sym("questionmark.bubble")}${esc(cfg.agentName)} asked</div>`
  for (const q of b.questions || []) {
    h += `<div class="q"><div class="ask sel">${esc(q.question)}</div>`
    if (q.answer) {
      h += `<div class="answer">${sym("arrowshape.turn.up.left.fill")}<span class="sel">${esc(q.answer)}</span></div>`
      if (q.notes) h += `<div class="label">${sym("text.bubble")}${esc(q.notes)}</div>`
    } else if (b.pending) h += `<div class="label">Waiting for your answer</div>`
    h += `</div>`
  }
  if (b.output && b.error) h += `<div class="label">${esc(b.output)}</div>`
  return h + `</div>`
}

function planCard(b) {
  const st = b.pending ? `<span class="label">Waiting for approval</span>`
    : b.error ? `<span class="label">${sym("arrow.uturn.backward")}Not approved</span>`
    : `<span class="label ok">${sym("checkmark")}Approved</span>`
  return `<div class="card plan"><div class="plan-head"><span class="label">${sym("list.bullet.clipboard")}Plan</span>${st}</div>${markdown(b.text, b.id)}</div>`
}

function subagentCard(b) {
  const open = opened.has(b.id)
  let h = `<div class="card subagent${open ? " open" : ""}"><button class="sub-head" data-toggle="${esc(b.id)}"${expanded(open)}>` +
    `<span class="icon">${sym("person.2.wave.2")}</span><span class="who"><span>${esc(b.title || "Subagent")}</span>` +
    (b.text ? `<span class="label">${esc(b.text)}</span>` : "") + `</span>` +
    `${status(b)}${chev(open)}</button>`
  if (open) {
    if (b.input) h += `<div class="label">Asked to</div>${markdown(b.input, b.id)}`
    if (b.output) h += `<hr><div class="label">Reported</div>${markdown(b.output, b.id)}`
  }
  return h + `</div>`
}

function filesRow(b) {
  const others = (b.input || "").split("\n").filter((n) => n && !(b.images || []).some((r) => r.endsWith("/" + n)))
  return `<div class="files"><div class="label">${sym("paperclip")}${esc(b.title)}</div>` +
    (b.text ? markdown(b.text, b.id) : "") + pics(b.images || [], 360) +
    (others.length ? `<div class="others">${esc(others.join(", "))}</div>` : "") + `</div>`
}

function rowHTML(r) {
  switch (r.kind) {
    case "user": return userRow(r)
    case "text": return markdown(r.text, r.id)
    case "thinking": return thinkingRow(r)
    case "tool": return toolRow(r.b)
    case "group": return groupRow(r)
    case "files": return filesRow(r.b)
    case "question": return questionCard(r.b)
    case "plan": return planCard(r.b)
    case "subagent": return subagentCard(r.b)
    case "note": return noteRow(r.b)
    case "done": return `<div class="done">${sym("sparkle")}<span>${esc(r.words)}</span></div>`
    default: return ""
  }
}

function build(r) {
  const el = document.createElement("div")
  el.className = "row"
  el.dataset.id = r.id
  // A message's Markdown, its parsed elements put straight in.
  const prose = r.kind === "text" ? r.text : r.kind === "thinking" && r.text.trim() ? r.text.trim() : null
  if (prose != null) el.appendChild(markdownEl(prose, r.id))
  else el.innerHTML = rowHTML(r)
  if (el.querySelector(".mid, .code pre, .diff .lines")) fitSoon(el)
  unseen.push(el)
  return el
}

// ---- blocks cut to their height ----

/** Blocks shown in full, by what they hold (kept as rows are made again). */
const shownAll = new Set()
const blockKey = (el) => el.closest(".code")?.dataset.key ?? (rowOf(el)?.dataset.id + "\0" + el.textContent.length)

/** A code block or diff taller than it's shown: cut there, "Show all" under it. */
function fitHeights(roots) {
  // Every block measured, then every one changed: a change between two
  // measurements would have the page laid out again for each.
  const els = roots.flatMap((r) => (r.isConnected ? [...r.querySelectorAll(".code pre, .diff:not(.peek) .lines")] : []))
  const keyed = els.map((el) => [el, shownAll.has(blockKey(el))])
  const all = keyed.filter(([, on]) => on).map(([el]) => el)
  const cut = keyed.filter(([, on]) => !on).map(([el]) => [el, el.scrollHeight > el.clientHeight + 1])
  for (const el of all) el.classList.add("all")
  for (const [el, over] of cut) {
    const more = el.nextElementSibling?.classList.contains("showall") ? el.nextElementSibling : null
    if (!over) { more?.remove(); continue }
    if (more) continue
    const lines = el.childElementCount && el.classList.contains("lines") ? el.childElementCount : (el.textContent.match(/\n/g)?.length ?? 0) + 1
    el.insertAdjacentHTML("afterend", `<button class="showall" data-act="showall">Show all ${lines} lines</button>`)
  }
}

// ---- lines cut in the middle ----

// SwiftUI cuts a tool's title and a command in the middle (truncationMode
// .middle), keeping a path's file name; CSS only cuts the end. Done for
// the rows made, and all of them when the width changes: every line put
// back whole, then measured at once, then cut.
const fitting = new Set()
let fitQueued = false, fitWidth = 0
const measureCtx = document.createElement("canvas").getContext("2d")

function fitSoon(el) {
  fitting.add(el)
  if (!fitQueued) { fitQueued = true; requestAnimationFrame(() => { fitQueued = false; const els = [...fitting]; fitting.clear(); fitMiddle(els); fitHeights(els) }) }
}

function fitMiddle(roots) {
  const els = roots.flatMap((r) => (r.isConnected ? [...r.querySelectorAll(".mid")] : []))
  for (const el of els) if (el.dataset.whole != null && el.innerHTML !== el.dataset.whole) { el.innerHTML = el.dataset.whole; el.removeAttribute("title") }
  const over = els.filter((el) => el.scrollWidth > el.clientWidth + 0.5).map((el) => [el, el.clientWidth, getComputedStyle(el)])
  for (const [el, avail, cs] of over) {
    if (el.dataset.whole == null) el.dataset.whole = el.innerHTML
    const full = el.textContent
    measureCtx.font = `${cs.fontStyle} ${cs.fontWeight} ${cs.fontSize} ${cs.fontFamily}`
    // (Not through an emoji: half of one is a box.)
    const cut = (k) => full.slice(0, Math.ceil(k / 2)).replace(/[\uD800-\uDBFF]$/, "") + "…" + full.slice(full.length - Math.floor(k / 2)).replace(/^[\uDC00-\uDFFF]/, "")
    let lo = 0, hi = full.length - 1
    while (lo < hi) { const k = (lo + hi + 1) >> 1; if (measureCtx.measureText(cut(k)).width <= avail) lo = k; else hi = k - 1 }
    el.textContent = cut(lo)
    el.title = full
  }
}

// ---- the rows, as the app sends them ----

const rowsEl = $("rows"), tailEl = $("tail"), mainEl = $("main")
let order = []
const data = new Map()
const els = new Map()
/**
 * The tools of the runs shown, by id. The app sends a run's tool that
 * hasn't changed since it last sent it as {id, same: true}: this one.
 */
const tools = new Map()
let meta = {}

function rebuildAll() {
  for (const id of order) {
    const r = data.get(id)
    const el = els.get(id)
    if (r && el) { const n = build(r); el.replaceWith(n); els.set(id, n) }
  }
  if (lastTail) renderTail(lastTail, true)
  loadImages()
}

function reconcile(next, changed, live, before) {
  const was = new Set(order)
  const fresh = !order.length || !next.some((id) => was.has(id))
  const prepended = !fresh && next[0] !== order[0] && next.indexOf(order[0]) > 0
  const nextSet = new Set(next)
  for (const id of order) if (!nextSet.has(id)) { els.get(id)?.remove(); els.delete(id); data.delete(id) }
  const added = []
  let prev = null
  for (const id of next) {
    let el = els.get(id)
    if (el && changed.has(id) && patchGroup(el, before.get(id), data.get(id))) {
      // Changed where it is.
    } else if (!el || changed.has(id)) {
      const n = build(data.get(id))
      if (el) { keepPictures(el, n); el.replaceWith(n) }
      el = n
      els.set(id, el)
      if (!was.has(id)) added.push(id)
      if (live.has(id) && !fresh) {
        const len = (data.get(id).text || "").length
        if (len > 160 && !matchMedia("(prefers-reduced-motion: reduce)").matches) {
          el.classList.add("reveal")
          el.style.setProperty("--reveal", Math.min(1.6, Math.max(0.45, len / 1800)) + "s")
          el.addEventListener("animationend", () => el.classList.remove("reveal"), { once: true })
        }
      }
    }
    const want = prev ? prev.nextElementSibling : rowsEl.firstElementChild
    if (want !== el) rowsEl.insertBefore(el, want)
    prev = el
  }
  order = next
  return { fresh, prepended, added }
}

let lastTail = null, lastTailJSON = ""
const pendingShown = new Set()
/** The tail's rows as last drawn, by pending id: each drawn again only when it changed. */
const tailRows = new Map()
let workingEl = null

function clearTail() {
  tailEl.innerHTML = ""
  tailRows.clear()
  workingEl = null
  lastTail = null
  lastTailJSON = ""
}

function renderTail(t, force = false) {
  const json = JSON.stringify(t)
  if (!force && json === lastTailJSON) return
  const wasWorking = !!lastTail?.working
  lastTail = t
  lastTailJSON = json
  // Each row made again only when it changed (a ! command's output, as it
  // grows, redraws its own row, not every other).
  const want = []
  const ids = new Set()
  for (const p of t.pending || []) {
    ids.add(p.id)
    const pj = JSON.stringify(p)
    let row = tailRows.get(p.id)
    if (force || !row || row.json !== pj) {
      const el = row?.el ?? document.createElement("div")
      el.className = "row"
      el.dataset.pending = p.id
      el.innerHTML = p.kind === "tool" ? toolRow(p.b) : userRow(p, true)
      row = { json: pj, el }
      tailRows.set(p.id, row)
      if (el.querySelector(".mid, .code pre, .diff .lines")) fitSoon(el)
      unseen.push(el)
      if (!pendingShown.has(p.id)) { pendingShown.add(p.id); el.firstElementChild?.classList.add("arriving") }
    }
    want.push(row.el)
  }
  for (const [id, row] of tailRows) if (!ids.has(id)) { row.el.remove(); tailRows.delete(id) }
  if (t.working) {
    if (!workingEl || force) {
      workingEl?.remove()
      workingEl = document.createElement("div")
      workingEl.className = "row working" + (wasWorking ? "" : " arriving")
      workingEl.innerHTML = `<span class="sparkle">${sym("sparkle")}</span><span class="status"></span>`
    }
    const status = workingEl.querySelector(".status")
    const text = t.status || "Working…"
    if (status.textContent !== text) status.textContent = text
    want.push(workingEl)
  } else if (workingEl) {
    workingEl.remove()
    workingEl = null
  }
  // In order, moving only what's out of place.
  let prev = null
  for (const el of want) {
    const at = prev ? prev.nextElementSibling : tailEl.firstElementChild
    if (at !== el) tailEl.insertBefore(el, at)
    prev = el
  }
}

function applyMeta(m) {
  const before = meta
  meta = { ...meta, ...m }
  const earlier = $("earlier")
  earlier.hidden = !meta.hasMore
  earlier.textContent = meta.loadingOlder ? "Loading…" : "Show earlier messages"
  const empty = $("empty")
  empty.hidden = !meta.error
  $("empty-why").textContent = meta.error || ""
  // Done, or asking something, while you read further up: a dot on Latest.
  if (latestShown && ((before.working && !meta.working) || (!before.prompt && meta.prompt))) { attention = true; drawLatest() }
}

// ---- scrolling ----

// The conversation scrolls in an element of its own, not the page: on the
// iPhone, a page scrolled by script in its first moments (to its end, as
// the conversation opens) could disagree with its UIScrollView about where
// it was, and show blank. An element's scroll view (WebKit makes one, with
// the same momentum and bounce) takes the script's position reliably.
// The Mac scrolls the page itself: it has no such trouble, and WebKit there
// only bounces at the ends of the page, not of an element.
const pageScroll = navigator.maxTouchPoints === 0
document.documentElement.classList.toggle("page-scroll", pageScroll)
const se = pageScroll ? document.scrollingElement : $("scroller")
let insetTop = 0, insetBottom = 0
/** Following the end: rows arriving glide into view. */
let follow = true
/** Just loaded: kept at the end at once while fonts, code and pictures settle. */
let settleUntil = 0
let glider = null
/** The first row in view and where it was, kept in place when what's above it changes. */
let anchor = null
/** A reply that arrived too long to show with the end: the glide stops at its top. */
let replyStop = null
const reduceMotion = () => matchMedia("(prefers-reduced-motion: reduce)").matches

const maxTop = () => Math.max(0, se.scrollHeight - se.clientHeight)
const gap = () => maxTop() - se.scrollTop
const docTop = (el) => el.getBoundingClientRect().top - (pageScroll ? 0 : se.getBoundingClientRect().top) + se.scrollTop

function setTop(y) { se.scrollTop = Math.max(0, Math.min(maxTop(), y)) }

function endTarget() {
  if (replyStop?.isConnected) return Math.min(maxTop(), docTop(replyStop) - insetTop - 24)
  return maxTop()
}

/** To target(), moving, as SwiftUI's .smooth: the target read each frame, so it follows rows still arriving. */
function glide(target, ms = 320, then) {
  if (reduceMotion()) { setTop(target()); then?.(); return }
  const from = se.scrollTop, t0 = performance.now()
  const g = { target }
  glider = g
  const step = (now) => {
    if (glider !== g) return
    const t = Math.min(1, (now - t0) / ms)
    const e = 1 - Math.pow(1 - t, 3)
    setTop(from + (target() - from) * e)
    if (t < 1) requestAnimationFrame(step)
    else { glider = null; recordAnchor(); drawLatest(); then?.() }
  }
  requestAnimationFrame(step)
}

function glideToEnd() {
  if (glider?.toEnd) return // already going there: it reads the end each frame
  glide(endTarget, 320, () => {
    // A reply too long to show with the end: stopped at its first line, no
    // longer following (Latest is for the rest).
    if (replyStop) { replyStop = null; follow = false; drawLatest() }
  })
  if (glider) glider.toEnd = true
}

function cancelGlide() { glider = null }

/** The first row in view, below the bar. */
function firstInView() {
  const kids = [...rowsEl.children, ...tailEl.children]
  let lo = 0, hi = kids.length - 1, found = null
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    const r = kids[mid].getBoundingClientRect()
    if (r.bottom > insetTop + 1) { found = kids[mid]; hi = mid - 1 } else lo = mid + 1
  }
  return found
}

function recordAnchor() {
  const found = firstInView()
  anchor = found ? { el: found, top: found.getBoundingClientRect().top } : null
}

function restoreAnchor() {
  if (held && performance.now() < held.until) return toPlace()
  if (!anchor || !anchor.el.isConnected) return recordAnchor()
  const d = anchor.el.getBoundingClientRect().top - anchor.top
  if (Math.abs(d) > 0.5) setTop(se.scrollTop + d)
  anchor.top = anchor.el.getBoundingClientRect().top
}

// Your place, told to the app as you move: it lets a page go some time after
// the conversation was last shown, and gives its place to the next one
// (update's `place`).

/** A place to go back to, its row not here yet: earlier messages are asked for until it is, up to a point. */
let seek = null
/** Just put back: kept there while the page settles. */
let held = null
const seekPages = 10
let placeTimer = 0, placeTold = ""

function placeSoon() { placeTimer ||= setTimeout(tellPlace, 250) }

function tellPlace() {
  clearTimeout(placeTimer); placeTimer = 0
  if (seek || !order.length || !se.clientHeight) return
  const place = { open: [...opened].slice(-200), all: [...shownAll].slice(-200) }
  if (!follow) {
    // (Among messages not yet in the conversation: by the last that is.)
    const top = firstInView()
    const row = top?.dataset.id ? top : rowsEl.lastElementChild
    place.id = row.dataset.id
    place.offset = Math.round(row.getBoundingClientRect().top - insetTop)
  }
  const told = JSON.stringify(place)
  if (told === placeTold) return
  placeTold = told
  post({ type: "place", place })
}

/** The row a place is by: a tool's may be in a run by now, begun by another. */
const placeRow = (id) => (data.has(id) ? id : order.find((o) => data.get(o)?.tools?.some((t) => "g:" + t.id === id)))

function seekPlace() {
  const id = placeRow(seek.id)
  if (id) {
    held = { id, offset: seek.offset, until: performance.now() + 1500 }
    seek = null
    follow = false; replyStop = null; settleUntil = 0
    cancelGlide()
    toPlace()
  } else if (!meta.hasMore || seek.pages >= seekPages) {
    seek = null // gone, or too far back: at the end
  } else if (!meta.loadingOlder && seek.first !== order[0]) {
    seek.first = order[0]
    seek.pages++
    post({ type: "loadOlder" })
  }
}

function toPlace() {
  const el = els.get(held.id)
  if (el) setTop(docTop(el) - insetTop - held.offset)
  recordAnchor()
}

/** Going somewhere else. */
function forgetPlace() { seek = held = null }

/** The content changed size (rows, pictures, fonts, the pane's width). */
/** The view's own height, last seen: a change of it isn't new content. */
let viewHeight = 0

function contentResized() {
  // The view resized (back in its window, a pane resized), not the content:
  // at the end, it stays there at once; a glide is for what arrives.
  const w = mainEl.clientWidth
  if (w !== fitWidth) { fitWidth = w; fitMiddle([rowsEl, tailEl]); fitHeights([rowsEl, tailEl]) }
  const vh = se.clientHeight
  if (vh !== viewHeight) {
    viewHeight = vh
    if (follow && vh > 0) { cancelGlide(); setTop(maxTop()); drawLatest(); return }
  }
  if (performance.now() < settleUntil) log("resized")
  if (follow) {
    if (performance.now() < settleUntil) { cancelGlide(); setTop(maxTop()) }
    else if (gap() > 0.5 || glider) glideToEnd()
  } else if (!glider) restoreAnchor()
  drawLatest()
}
new ResizeObserver(contentResized).observe(mainEl)
window.addEventListener("resize", contentResized)
document.fonts?.ready.then(() => { fitWidth = -1; contentResized() })

// Your hand on it ends any glide; where you leave it decides following.
// Only your hand: WebKit and UIKit move the page themselves too (putting a
// new page back at its top, clamping as it shrinks), and those don't mean
// you've scrolled away. A scroll counts as yours while you touch, and while
// scrolls keep coming after your last input (momentum, a scroll bar drag).
let touching = false, lastInput = -1e9
const input = () => { lastInput = performance.now(); cancelGlide(); replyStop = null; forgetPlace() }
for (const ev of ["wheel", "mousedown"]) window.addEventListener(ev, input, { passive: true })
// A drag down the conversation pulls the keyboard away, as the native one's does.
// Not a drag selecting text: on the iPhone that would resign the page and
// take the selection with it.
let touchY = null, dismissed = false
window.addEventListener("touchstart", (e) => { touching = true; touchY = e.touches[0]?.clientY ?? null; dismissed = false; input(); post({ type: "touch" }) }, { passive: true })
window.addEventListener("touchmove", (e) => {
  input()
  const y = e.touches[0]?.clientY
  if (!dismissed && touchY != null && y - touchY > 24) {
    dismissed = true
    if (document.getSelection()?.isCollapsed !== false) post({ type: "dismissKeyboard" })
  }
}, { passive: true })
for (const ev of ["touchend", "touchcancel"]) window.addEventListener(ev, () => { touching = false; touchY = null; lastInput = performance.now() }, { passive: true })
/** A message's pictures by the keyboard, as buttons (Return on a small box, a link too, is a click already). */
window.addEventListener("keydown", (e) => {
  const at = e.target.closest?.(".pic.said[tabindex], .web.small")
  if (at && (e.key === " " || (e.key === "Enter" && at.matches(".pic")))) { e.preventDefault(); e.stopImmediatePropagation(); at.click() }
})
window.addEventListener("keydown", (e) => { if (["PageUp", "PageDown", "ArrowUp", "ArrowDown", "Home", "End", " "].includes(e.key)) input() })
let scrollQueued = false
const scrolls = pageScroll ? window : se
scrolls.addEventListener("scroll", () => {
  if (glider || scrollQueued) return
  scrollQueued = true
  requestAnimationFrame(() => {
    scrollQueued = false
    if (glider) return
    const now = performance.now()
    if (touching || now - lastInput < 250) {
      lastInput = now
      follow = gap() < 60
      // Near the top, the messages before it come by themselves (kept in
      // place as they're added). Only as you scroll: a page laid out from
      // its top mustn't pull in the whole history.
      if (se.scrollTop < se.clientHeight && meta.hasMore && !meta.loadingOlder) post({ type: "loadOlder" })
    } else if (follow && gap() > 0.5) {
      // Moved, not by you, while following: back to the end, once whatever
      // moved it is done.
      log("moved")
      setTimeout(() => { if (follow && !glider) setTop(maxTop()) }, 0)
    } else if (!follow && held && now < held.until) toPlace()
    recordAnchor()
    drawLatest()
  })
}, { passive: true })

function setInsets(i) {
  const top = Math.round(i.top || 0), bottom = Math.round(i.bottom || 0)
  if (top === insetTop && bottom === insetBottom) return
  const wasFollowing = follow && gap() < 60
  insetTop = top; insetBottom = bottom
  log("insets")
  document.documentElement.style.setProperty("--top", top + "px")
  document.documentElement.style.setProperty("--bottom", bottom + "px")
  if (wasFollowing) {
    // The keyboard or the message box: moving with it, not jumping.
    if (performance.now() < settleUntil) setTop(maxTop())
    else { cancelGlide(); glide(maxTop, 260) }
  } else restoreAnchor()
}

// ---- Latest ----

let latestShown = false, seenLast = null, attention = false

function drawLatest() {
  placeSoon()
  const g = gap()
  if (!latestShown && g > 350 && performance.now() > settleUntil) {
    latestShown = true
    seenLast = order[order.length - 1]
    attention = false
  } else if (latestShown && g < 150) {
    latestShown = false
  }
  const b = $("latest")
  if (b.hidden === latestShown) b.hidden = !latestShown
  if (!latestShown) return
  const i = order.indexOf(seenLast)
  const n = i < 0 ? 0 : order.length - 1 - i
  // Every scroll frame comes here: the button's made again only when what it says changes.
  const key = n + (attention ? "!" : "")
  if (b.dataset.drawn === key) return
  b.dataset.drawn = key
  b.innerHTML = `${sym("arrow.down")}<span>${n > 0 ? n + " new" : "Latest"}</span>${attention ? '<span class="dot"></span>' : ""}`
}

function toLatest() {
  forgetPlace()
  follow = true
  replyStop = null
  cancelGlide()
  // Far up, most of the way at once: a glide through the whole conversation is a blur.
  const far = gap() - se.clientHeight * 1.5
  if (far > 0) setTop(se.scrollTop + far)
  glideToEnd()
  latestShown = false
  drawLatest()
}

// ---- the update from the app ----

function update(u) {
  if (u.replace) {
    rowsEl.innerHTML = ""; clearTail()
    order = []; data.clear(); els.clear(); tools.clear()
    // Pictures that couldn't be shown are asked for again.
    for (const [ref, url] of images) if (!url) images.delete(ref)
    asked = new Set(images.keys())
    asking.clear(); toAsk = []
    follow = true; replyStop = null; cancelGlide()
    held = null; placeTold = ""
    const { id, offset, open = [], all = [] } = u.place || {}
    for (const o of open) opened.add(o)
    for (const a of all) shownAll.add(a)
    seek = id ? { id, offset, pages: 0, first: null } : null
  }
  const wasLoading = meta.loadingOlder
  if (u.meta) applyMeta(u.meta)
  if (seek && wasLoading && !meta.loadingOlder) seek.first = null // answered, or never will be: ask again
  if (!follow) recordAnchor()
  const wasFollowing = follow
  let result = null
  if (u.order) {
    const changed = new Set()
    const live = new Set()
    const before = new Map()
    let missing = false
    for (const r of u.rows || []) {
      if (r.tools) r.tools = r.tools.map((t) => (t.same ? (tools.get(t.id) ?? ((missing = true), { ...t, tool: "", title: "" })) : t))
      before.set(r.id, data.get(r.id))
      data.set(r.id, r); changed.add(r.id); if (r.live) live.add(r.id)
    }
    const next = u.order.filter((id) => data.has(id))
    // Earlier messages loaded where you asked for them: what you were
    // reading stays in view, with them above it.
    // (At the end, in a conversation too short to scroll far, you still are.)
    if (!seek && order.length && next[0] !== order[0] && next.indexOf(order[0]) > 0 && gap() >= 60) { follow = false; recordAnchor() }
    result = reconcile(next, changed, live, before)
    tools.clear()
    for (const id of order) for (const t of data.get(id)?.tools || []) tools.set(t.id, t)
    if (u.replace) dropOldPictures()
    // A tool the app thought the page had, and it hadn't: everything again.
    if (missing) post({ type: "resync" })
  }
  if (u.tail) renderTail(u.tail)
  // In what this update made: a box made before it already has its picture, or waits for image().
  loadImages(unseen)
  if (result?.fresh) {
    setTop(maxTop())
    follow = true
    settleUntil = performance.now() + 1200
    recordAnchor()
    log("loaded")
  } else if (result?.prepended && follow) {
    setTop(maxTop())
  } else if (result && wasFollowing && follow) {
    // A reply too long to show with the end: glide to its top, no further.
    for (const id of result.added) {
      const r = data.get(id), el = els.get(id)
      if (r?.kind === "text" && r.live && el.offsetHeight > se.clientHeight - insetTop - insetBottom - 40) replyStop = el
    }
  }
  if (seek && order.length) seekPlace()
  // Sent while scrolled up: down to see it go.
  if (u.sent) toLatest()
  drawLatest()
  findSoon()
}

// ---- pictures ----

const images = new Map() // ref → data URL
let asked = new Set()

/** Pictures that loaded, by ref. */
const shown = new Set()
const isVideo = (ref) => /\.(mp4|mov|m4v|webm)$/i.test(ref)

/** Another conversation shown: the last one's pictures go. */
function dropOldPictures() {
  const here = new Set([...rowsEl.querySelectorAll(".pic")].map((box) => box.dataset.ref)) // its messages' own
  for (const r of data.values()) for (const list of [r.images, r.b?.images, ...(r.tools || []).map((t) => t.images)]) for (const ref of list || []) here.add(ref)
  for (const ref of images.keys()) if (!here.has(ref)) { images.delete(ref); asked.delete(ref); shown.delete(ref) }
}

/** Each picture box not yet set, in roots (connected) or the whole page: its picture, or asked for. */
function loadImages(roots = null) {
  const find = (what) => (roots ? new Set(roots.flatMap((r) => (r.isConnected ? [...r.querySelectorAll(what)] : []))) : document.querySelectorAll(what))
  const boxes = find(".pic:not(.set)")
  // On the web: whether the app has it already, from when it was last loaded.
  for (const { dataset: { ref } } of find(".web")) if (!web.has(ref)) { web.set(ref, ""); post({ type: "image", ref, kept: true }) }
  unseen = []
  for (const box of boxes) {
    const ref = box.dataset.ref
    if (images.has(ref)) setImage(box, images.get(ref))
    else if (ref.startsWith("data:")) setImage(box, ref)
    else if (!asked.has(ref)) {
      asked.add(ref)
      if (ref.startsWith("pic:")) { toAsk.push(ref); askNext() } else post({ type: "image", ref })
    }
  }
}

/** Files' pictures in messages, however many one has: a few asked for at a time. */
const asking = new Set()
let toAsk = []

function askNext() {
  while (asking.size < 4 && toAsk.length) {
    const ref = toAsk.shift()
    asking.add(ref)
    post({ type: "image", ref })
  }
}

// Pictures on the web, by "web:" and address. The app fetches one only when
// it's told to load it; it keeps them while it runs, so a page made again
// asks which it has (kept).
const web = new Map() // ref → "" (not loaded, as far as the app knows), "loading" or "failed"
const boxesOf = (ref) => [...document.querySelectorAll(`.web[data-ref="${CSS.escape(ref)}"]`)]

/** n in el's place, with the keyboard if el had it. */
function swap(el, n) {
  const had = el.contains(document.activeElement)
  el.replaceWith(n)
  if (had) (n.matches("[tabindex]") ? n : n.querySelector("[tabindex], button"))?.focus({ preventScroll: true })
}

function setWeb(ref, state) {
  web.set(ref, state)
  for (const el of boxesOf(ref)) swap(el, fromHTML(webPicture({ ...el.dataset }, state)))
}

/** You asked for a picture on the web. */
function loadWeb(ref) {
  if (web.get(ref) === "loading" || images.get(ref)) return
  setWeb(ref, "loading")
  post({ type: "image", ref })
}

/** One on the web, from the app: null when it hasn't got it, "" when it couldn't be loaded. */
async function webImage(ref, url) {
  if (url == null) return
  // Decoded first, so its box becomes the picture at its size.
  const img = new Image()
  if (url) { img.src = url; try { await img.decode() } catch { url = "" } }
  if (!url) return setWeb(ref, "failed")
  web.delete(ref)
  images.set(ref, url)
  // What you're reading stays where it is; at the end still, it goes on following.
  const following = follow
  cancelGlide(); follow = false
  recordAnchor()
  boxesOf(ref).forEach((el, i) => {
    // In a link, its words there become the picture, which follows it.
    // (Past the buttons of others in the same link.)
    let link = el.dataset.linked ? el.previousElementSibling : null
    while (link?.matches(".web[data-linked]")) link = link.previousElementSibling
    const slot = link?.querySelector(`.slot[data-ref="${CSS.escape(ref)}"]`)
    const pic = fromHTML(filePicture(ref, el.dataset.words, !!slot))
    if (slot) {
      if (el === document.activeElement) link.focus({ preventScroll: true })
      slot.replaceWith(pic); el.remove()
    } else swap(el, pic)
    if (i) setImage(pic, url)
    else { pic.classList.add("set"); showImage(pic, img, url) }
  })
  if (following) requestAnimationFrame(() => requestAnimationFrame(() => { if (gap() < 60) follow = true }))
}

function setImage(box, url) {
  box.classList.add("set")
  if (!url && box.matches(".said")) {
    // One in a message: its words, linked to the file. Asked for again when the message changes.
    const { ref, words, link } = box.dataset
    images.delete(ref); asked.delete(ref)
    const t = document.createElement("template")
    t.innerHTML = missing(ref.startsWith("pic:") ? ref.slice(ref.indexOf(":", 4) + 1) : "", words, !!link)
    box.replaceWith(t.content)
    return
  }
  if (!url) {
    box.classList.add("failed")
    box.innerHTML = sym(box.classList.contains("video") ? "film" : "photo")
    return
  }
  const img = new Image()
  img.addEventListener("load", () => showImage(box, img, url), { once: true })
  img.addEventListener("error", () => setImage(box, ""), { once: true })
  img.src = url
}

/** A picture that has loaded, in its box. */
function showImage(box, img, url) {
  img.alt = box.dataset.words || ""
  // Shown: its chips in the message's text can show it too.
  if (!shown.has(box.dataset.ref)) {
    shown.add(box.dataset.ref)
    for (const t of document.querySelectorAll(".ct[data-thumb]")) if (t.dataset.thumb === box.dataset.ref) t.innerHTML = `<img src="${url}" alt="">`
  }
  box.classList.add("loaded")
  // Beside words, one much taller than they are goes on a line of its own.
  if (box.matches(".said") && img.naturalHeight > 60 && [...box.parentNode.childNodes].some((n) => n.nodeType === Node.TEXT_NODE && n.data.trim())) box.classList.add("tall")
  box.replaceChildren(img)
  if (box.classList.contains("video")) box.insertAdjacentHTML("beforeend", `<span class="play">${sym("play.fill")}</span>`)
}

/**
 * A picture opened in the app's viewer. One the app can't draw (an SVG), or
 * hasn't got (one written into the message itself), goes as it's drawn here.
 */
function openPicture(box) {
  const ref = box.dataset.ref, img = box.querySelector("img")
  let png
  if (img && (/^data:image\/svg/.test(img.src) || ref.startsWith("data:"))) {
    const w = img.naturalWidth || img.width, h = img.naturalHeight || img.height
    const scale = Math.min(4, 2000 / Math.max(w, h, 1))
    const c = document.createElement("canvas")
    c.width = Math.max(1, Math.round(w * scale)); c.height = Math.max(1, Math.round(h * scale))
    c.getContext("2d").drawImage(img, 0, 0, c.width, c.height)
    try { png = c.toDataURL("image/png") } catch { return }
  }
  post({ type: "openImage", ref, ...(png && { png }) })
}

/** A picture the app sent ("" when it couldn't: what it is shows instead). */
function image(ref, url) {
  if (ref.startsWith("web:")) return webImage(ref, url)
  if (asking.delete(ref)) askNext()
  if (!asked.has(ref)) return // the last conversation's, come late
  images.set(ref, url)
  for (const box of document.querySelectorAll(".pic:not(.set)")) if (box.dataset.ref === ref) setImage(box, url)
}

// ---- what you do ----

function rowOf(el) { return el.closest(".row") }

function redraw(rowEl) {
  findSoon()
  if (rowEl.dataset.id) {
    const r = data.get(rowEl.dataset.id)
    const n = build(r)
    rowEl.replaceWith(n)
    els.set(r.id, n)
    loadImages()
    return n
  }
  renderTail(lastTail, true)
  return null
}

/** SwiftUI's spring (response, bounce), as a CSS easing and how long it takes to settle. */
function spring(response, bounce) {
  const w = (2 * Math.PI) / response, z = 1 - bounce, wd = w * Math.sqrt(1 - z * z)
  const x = (t) => 1 - Math.exp(-z * w * t) * (Math.cos(wd * t) + ((z * w) / wd) * Math.sin(wd * t))
  const dur = Math.log(1000) / (z * w)
  const pts = []
  for (let i = 0; i <= 40; i++) pts.push(x((dur * i) / 40).toFixed(4))
  pts[40] = "1"
  return { ease: `linear(${pts.join(", ")})`, ms: Math.round(dur * 1000) }
}
/** .snappy, as the native rows open and close with. */
const SNAPPY = spring(0.5, 0.15)

/**
 * A row opening or closing as SwiftUI's do: its height springing between
 * the two, what it shows or hides fading. `swap` makes the row as it'll be;
 * closing, it's made at the end, so what goes fades out in place.
 */
function animateRow(row, swap, opening) {
  const before = row.getBoundingClientRect().height
  if (reduceMotion()) return { el: swap(), height: null }
  // What's under the row's head: what opening shows, or closing hides.
  const parts = (el) => [...(el.firstElementChild?.children || [])].filter((c) => !c.matches(".head, .sub-head"))
  const kinds = (el) => new Set(parts(el).map((p) => p.className))
  // The head's chevron, turning with the row.
  const caret = (el) => el.firstElementChild?.querySelector(":scope > .head > .chev .sf, :scope > .sub-head > .chev .sf")
  const turn = (el, from, to, fill) => caret(el)?.animate([{ transform: `rotate(${from}deg)` }, { transform: `rotate(${to}deg)` }], { duration: SNAPPY.ms, easing: SNAPPY.ease, fill })
  let el = row, after
  if (opening) {
    const old = kinds(row)
    el = swap()
    fitHeights([el])
    after = el.getBoundingClientRect().height
    for (const p of parts(el)) if (!old.has(p.className)) p.animate([{ opacity: 0 }, { opacity: 1 }], { duration: SNAPPY.ms * 0.6, easing: "ease-out" })
    turn(el, 0, 90)
  } else {
    // Measured as it'll be, then the old one shrinks to it.
    const probe = swap()
    fitHeights([probe])
    after = probe.getBoundingClientRect().height
    const stays = kinds(probe)
    probe.replaceWith(row)
    els.set(row.dataset.id, row)
    for (const p of parts(row)) if (!stays.has(p.className)) p.animate([{ opacity: 1 }, { opacity: 0 }], { duration: SNAPPY.ms * 0.4, easing: "ease-in", fill: "forwards" })
    turn(row, 90, 0, "forwards")
  }
  if (Math.abs(after - before) < 1) { if (!opening) swap(); return { el, height: after } }
  el.style.height = before + "px"
  el.style.overflow = "clip"
  el.getBoundingClientRect()
  const a = el.animate([{ height: before + "px" }, { height: after + "px" }], { duration: SNAPPY.ms, easing: SNAPPY.ease })
  el.style.height = after + "px"
  a.finished.then(() => {
    if (!el.isConnected) return
    el.style.height = ""; el.style.overflow = ""
    if (!opening) swap()
  }, () => {})
  return { el, height: after }
}

/** A row you opened: brought into view (all of it if it fits, else its top), or kept at the end if it shows from there. */
function reveal(el, wasFollowing, height) {
  const box = el.getBoundingClientRect()
  const r = height == null ? box : { top: box.top, height, bottom: box.top + height }
  const viewTop = insetTop, viewBottom = se.clientHeight - insetBottom
  if (wasFollowing && docTop(el) - insetTop >= maxTop() - 1) { follow = true; glideToEnd(); return }
  let y = null
  if (r.height > viewBottom - viewTop || r.top < viewTop) y = se.scrollTop + r.top - viewTop - 8
  else if (r.bottom > viewBottom) y = se.scrollTop + r.bottom - viewBottom + 8
  if (y != null) glide(() => Math.min(maxTop(), y), 300)
}

document.addEventListener("click", (e) => {
  // A picture's box loads it, wherever it's clicked but on the host, a link.
  const box = e.target.closest("[data-load]") ? e.target.closest(".web") : !e.target.closest("a[href]") && document.getSelection()?.isCollapsed !== false && e.target.closest(".web")
  if (box) { e.preventDefault(); loadWeb(box.dataset.ref); return }
  const a = e.target.closest("a[href]")
  if (a) { e.preventDefault(); post({ type: "link", href: a.getAttribute("href") }); return }
  const img = e.target.closest(".pic.loaded")
  if (img) { openPicture(img); return }
  const act = e.target.closest("[data-act]")
  if (act) {
    const code = act.closest(".code")
    switch (act.dataset.act) {
      case "copy": {
        post({ type: "copy", text: code.querySelector("pre").textContent })
        const label = act.querySelector("span")
        act.querySelector(".sf").outerHTML = sym("checkmark")
        label.textContent = "Copied"
        setTimeout(() => { act.querySelector(".sf").outerHTML = sym("doc.on.doc"); label.textContent = "Copy" }, 1200)
        return
      }
      case "wrap": {
        const on = !code.classList.contains("wrap")
        wrapChoice.set(code.dataset.key, on)
        code.classList.toggle("wrap", on)
        act.classList.toggle("off", !on)
        fitSoon(code)
        return
      }
      case "copydiff": {
        const row = rowOf(act), id = row?.dataset.id
        const d = findDiff(data.get(id), act) || findDiff(pendingRow(row), act)
        if (d) post({ type: "copy", text: d.raw })
        // Its own icon kept while the checkmark shows: a second tap meanwhile
        // mustn't take the checkmark for it.
        if (act.dataset.icon == null) act.dataset.icon = act.innerHTML
        act.innerHTML = sym("checkmark")
        clearTimeout(act._copied)
        act._copied = setTimeout(() => { act.innerHTML = act.dataset.icon; delete act.dataset.icon }, 1500)
        return
      }
      case "opendiff": post({ type: "openDiff", path: act.dataset.path }); return
      case "showall": {
        const block = act.previousElementSibling
        shownAll.add(blockKey(block))
        recordAnchor()
        block.classList.add("all")
        act.remove()
        return
      }
    }
  }
  const peek = e.target.closest("[data-open]")
  const toggle = e.target.closest("[data-toggle]")
  const id = peek?.dataset.open || toggle?.dataset.toggle
  if (!id || toggle?.disabled) return
  const row = rowOf(peek || toggle)
  if (peek) opened.add(id)
  else if (opened.has(id)) opened.delete(id)
  else opened.add(id)
  const wasFollowing = follow && gap() < 60
  const opening = peek || opened.has(id) !== !!data.get(id)?.b?.bang
  follow = false
  recordAnchor()
  if (!row.dataset.id) {
    const n = redraw(row) || row
    if (opening && n?.isConnected) reveal(n, wasFollowing)
    else follow = wasFollowing
    return
  }
  const { el: n, height } = animateRow(row, () => redraw(row), opening)
  if (opening && n?.isConnected) reveal(n, wasFollowing, height)
  else follow = wasFollowing
})

function pendingRow(row) {
  const id = row?.dataset.pending
  const p = lastTail?.pending?.find((x) => x.id === id)
  return p?.kind === "tool" ? { b: p.b } : null
}

function findDiff(r, act) {
  if (!r) return null
  const blocks = r.b ? [r.b] : r.tools || []
  const path = act.closest(".diff")?.querySelector("[data-act=opendiff]")?.dataset.path
  return (blocks.find((b) => b.diff && (!path || b.diff.path === path)) || blocks.find((b) => b.diff))?.diff
}

$("earlier").addEventListener("click", () => { if (!meta.loadingOlder) post({ type: "loadOlder" }) })
$("latest").addEventListener("click", toLatest)

// Pending messages' menu: Send Now, while the agent holds them.
document.addEventListener("contextmenu", (e) => {
  if (e.target.closest(".user.pending")) { e.preventDefault(); post({ type: "pendingMenu", x: e.clientX, y: e.clientY }) }
})

/** Running times (runningTime's), kept up to date by WebKit: empty, and nothing to look through, while nothing runs. */
const timers = document.getElementsByClassName("time")

setInterval(() => {
  if (document.documentElement.classList.contains("parked")) return // out of sight: brought up to date as it shows
  for (const t of timers) {
    const text = elapsed(Number(t.dataset.since))
    if (t.textContent !== text) t.textContent = text
  }
}, 1000)

/** The demo's takes (DemoDirector: scroll), as a finger would: top, bottom, latest, or by n points. */
/** Dev aid (AgentDebug.swift): a row at the top, opened or closed as a click does, or the end. */
function debug(cmd, arg) {
  const row = arg && $("rows").querySelector(`[data-id="${CSS.escape(arg)}"]`)
  switch (cmd) {
    case "show":
      if (!row) return
      cancelGlide(); forgetPlace(); follow = false
      setTop(docTop(row) - insetTop)
      recordAnchor(); drawLatest()
      return
    case "toggle":
      row?.querySelector("[data-toggle]")?.click()
      return
    case "end": return toLatest()
    case "eval": {
      // "PATH\tCODE": what CODE returns, written to PATH by the app.
      const [path, code] = arg.split("\t")
      let text
      try { text = String((0, eval)(code)) } catch (e) { text = "error: " + e.message }
      return post({ type: "debugResult", path, text })
    }
  }
}

function debugScroll(to) {
  if (to === "latest") return toLatest()
  cancelGlide(); forgetPlace()
  if (to === "bottom") { follow = true; return glideToEnd() }
  follow = false
  const y = to === "top" ? 0 : se.scrollTop + Number(to || 0)
  glide(() => Math.max(0, Math.min(maxTop(), y)), 600)
}

/** The iPhone's status bar tapped: to the top, as a scroll view goes there,
 * and the messages before it after (kept in place as they're added). */
function toTop() {
  cancelGlide(); forgetPlace(); replyStop = null; follow = false
  glide(() => 0, 400, () => { if (meta.hasMore && !meta.loadingOlder) post({ type: "loadOlder" }) })
}

/** Shown, or parked out of sight (animations wait). */
function setFront(front) {
  if (!front) tellPlace()
  document.documentElement.classList.toggle("parked", !front)
  if (front) for (const t of timers) t.textContent = elapsed(Number(t.dataset.since))
}

document.addEventListener("copy", copyLists)

// ---- find (the Mac's find bar) ----

// What's looked for is counted in each row as if it were all open, and a
// match in a part that's closed (a tool's output, a run of tools) opens it
// as it's gone to. The marks are CSS highlights (find.js).
const findStyle = document.createElement("style")
findStyle.textContent = findCSS
document.head.appendChild(findStyle)
/** What isn't the conversation's text: buttons, a block's language, running times, a picture not loaded. */
const FIND_SKIP = ".showall, .code-head, .dhead button, .time, .web"
const finder = { q: "", at: null } // at: the current match, { key: its row, k: which in the row }
const fullTexts = new WeakMap()

/** The ids a row opens and closes by, each with whether it's open when in `opened` (a ! command's is the other way round). */
function toggles(r) {
  switch (r?.kind) {
    case "tool": case "note": case "subagent": return [[r.b.id, !r.b.bang]]
    case "group": return [[r.id, true], ...r.tools.map((t) => [t.id, !t.bang])]
    default: return []
  }
}
const setOpen = (id, inSet, open) => { if (open === inSet) opened.add(id); else opened.delete(id) }

/** A row's text with everything in it open, folded. */
function fullText(r) {
  let t = fullTexts.get(r)
  if (t != null) return t
  const ts = toggles(r), was = ts.map(([id]) => opened.has(id))
  for (const [id, inSet] of ts) setOpen(id, inSet, true)
  const html = rowHTML(r)
  ts.forEach(([id], i) => { if (was[i]) opened.add(id); else opened.delete(id) })
  t = fold(textIn(fromHTML(`<div>${html}</div>`), FIND_SKIP))
  fullTexts.set(r, t)
  return t
}

/** The rows, in order, each with how many matches it has. */
function findRows() {
  const rows = []
  const add = (key, el, r) => {
    const n = toggles(r).length ? matchesIn(fullText(r), finder.q).length : matchesIn(fold(textIn(el, FIND_SKIP)), finder.q).length
    if (n) rows.push({ key, el, r, n })
  }
  for (const id of order) { const el = els.get(id); if (el) add(id, el, data.get(id)) }
  for (const el of tailEl.children) {
    const p = el.dataset.pending && lastTail?.pending?.find((x) => x.id === el.dataset.pending)
    if (p) add("p:" + p.id, el, p.kind === "tool" ? { kind: "tool", b: p.b } : null)
  }
  return rows
}

/** Which match (from 0) `at` is now, -1 when its row has gone. */
function findIndex(rows, at) {
  if (!at) return -1
  let base = 0
  for (const row of rows) {
    if (row.key === at.key) return base + Math.min(at.k, row.n - 1)
    base += row.n
  }
  return -1
}

function findAt(rows, index) {
  let base = 0
  for (const row of rows) {
    if (index < base + row.n) return { row, k: index - base }
    base += row.n
  }
  return null
}

/** Opens what in a row holds matches: a run of tools, and those in it that have one. */
function openFor(row) {
  const r = row.r
  if (r.kind === "group") {
    setOpen(r.id, true, true)
    for (const t of r.tools) if (matchesIn(fullText({ kind: "tool", b: t }), finder.q).length) setOpen(t.id, !t.bang, true)
  } else {
    for (const [id, inSet] of toggles(r)) setOpen(id, inSet, true)
  }
  if (row.key.startsWith("p:")) {
    renderTail(lastTail, true)
    return tailEl.querySelector(`[data-pending="${CSS.escape(row.key.slice(2))}"]`)
  }
  return redraw(row.el)
}

/**
 * Looks for q, newest to oldest as a terminal's find does: step 0 as it
 * changes (the newest match from the bottom of the view), 1 the next
 * (older, up the conversation), -1 the previous (newer).
 */
function find(q, step) {
  q = fold(q)
  const fresh = q !== finder.q
  finder.q = q
  if (!q) { finder.at = null; paint([], null); post({ type: "found", count: 0, current: 0 }); return }
  const rows = findRows(), total = rows.reduce((n, r) => n + r.n, 0)
  let index = fresh ? -1 : findIndex(rows, finder.at)
  if (index < 0) {
    // The last match in the last row reaching into view, else the first.
    index = 0
    let base = total
    const bottom = se.clientHeight - insetBottom
    for (let i = rows.length - 1; i >= 0; i--) {
      base -= rows[i].n
      if (rows[i].el.getBoundingClientRect().top < bottom) { index = base + rows[i].n - 1; break }
    }
    if (step < 0) index = (index + 1) % total
  } else if (step) {
    index = (index - step + total) % total
  }
  const hit = total ? findAt(rows, index) : null
  finder.at = hit ? { key: hit.row.key, k: hit.k } : null
  showFound(rows, total, hit, true)
}

/** Marks the matches, the current one brought into view (go) when it's out of it. */
function showFound(rows, total, hit, go) {
  let current = null
  if (hit) {
    let got = rangesIn(hit.row.el, finder.q, FIND_SKIP)
    if (got.length < hit.row.n && toggles(hit.row.r).length && go) {
      const el = openFor(hit.row)
      if (el) { hit.row.el = el; got = rangesIn(el, finder.q, FIND_SKIP) }
    }
    current = got[Math.min(hit.k, got.length - 1)]?.range ?? null
  }
  if (current && go) {
    // In a block cut to its height: all of it shown.
    const block = current.startContainer.parentElement?.closest(".code pre, .diff .lines")
    if (block && !block.classList.contains("all")) {
      shownAll.add(blockKey(block))
      block.classList.add("all")
      if (block.nextElementSibling?.classList.contains("showall")) block.nextElementSibling.remove()
    }
    const r = current.getBoundingClientRect()
    const top = insetTop, bottom = se.clientHeight - insetBottom
    if (r.top < top + 20 || r.bottom > bottom - 20) {
      cancelGlide()
      forgetPlace(); follow = false
      setTop(se.scrollTop + r.top - (pageScroll ? 0 : se.getBoundingClientRect().top) - top - (bottom - top) / 3)
      recordAnchor()
      drawLatest()
    }
  }
  const all = []
  for (const el of [...rowsEl.children, ...tailEl.children]) for (const m of rangesIn(el, finder.q, FIND_SKIP)) all.push(m.range)
  paint(all, current)
  // Counted from 1 at the newest, as a terminal's find counts.
  post({ type: "found", count: total, current: hit ? total - findIndex(rows, finder.at) : 0 })
}

/** The conversation changed: counted and marked again, the current match kept. */
let findTimer = 0
function findSoon() {
  if (!finder.q || findTimer) return
  findTimer = setTimeout(() => {
    findTimer = 0
    if (!finder.q) return
    const rows = findRows(), total = rows.reduce((n, r) => n + r.n, 0)
    const index = findIndex(rows, finder.at)
    showFound(rows, total, index >= 0 ? findAt(rows, index) : null, false)
  }, 150)
}

window.hammock = { debug, setFront, configure, update, setInsets, image, toLatest, toTop, debugScroll, find }
// Ready once the empty page is on screen: on the iPhone, WebKit puts a new
// page back at its top as its first frame reaches the screen, and a
// conversation already scrolled to its end by then was moved with it.
// Or a moment later all the same: a page loaded ahead, out of sight
// (AgentWebPool's spare), gets no frames until it's shown.
let readySent = false
const sayReady = () => { if (!readySent) { readySent = true; post({ type: "ready" }) } }
requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(sayReady, 50)))
setTimeout(sayReady, 400)
