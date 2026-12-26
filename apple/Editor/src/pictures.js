// Pictures in an agent's Markdown (![a chart](out/chart.png)).
//
// The page fetches none of them itself. A file's is asked of the app by its
// message and its address as written ("pic:" id ":" address): which file that
// is, and whether it's a picture, the daemon says (internal/agentview's
// pictures.go, which reads the same addresses). One on the web is a box
// naming the site it's from until it's asked for: fetching it tells that site
// the message was read, and whatever its address says, and agents repeat what
// they read.

import image from "markdown-it/lib/rules_inline/image.mjs"
import reference from "markdown-it/lib/rules_block/reference.mjs"
import { esc } from "./highlight.js"

const VIDEO = /\.(mp4|mov|m4v|webm)$/i
/** ![a](/path/My Shot.png), as agents write it: Markdown has a path with spaces in <>. As pictures.go reads it. */
const SPACED = /^!\[((?:[^[\]\\\n]|\\[^\n])*)\]\([ \t]*(?=[^ \t])((?:[^()<>"\n]|\([^()<>"\n]*\))+\.(?:png|jpe?g|gif|webp|svg|heic|heif|avif|bmp|tiff?|ico))[ \t]*(?:"[^"\n]*"[ \t]*)?\)/i
/** More on the web than this in one message and they're all small. */
const MANY = 2

/** What an address is: { file }, { web, host, href }, { data } or null. */
export function classify(src) {
  if (/^data:image\//i.test(src)) return { data: src }
  if (/^file:/i.test(src)) return /^file:(\/\/(localhost)?)?\/(?!\/)/i.test(src) ? { file: src } : null
  if (/^(https?:|\/\/)/i.test(src)) {
    let url
    try { url = new URL(src.startsWith("//") ? "https:" + src : src) } catch { return null }
    const href = url.href
    // Never in the clear, nor with a name and password; what's after # isn't sent.
    url.protocol = "https:"
    url.username = url.password = url.hash = ""
    // The host as it's looked up (xn--…), not as the message spells it.
    return url.host ? { web: url.href, host: url.host, href } : null
  }
  if (!src || /^([#?]|[/\\]{2}|%5C%5C|\/%5C|[a-z][a-z0-9+.-]*:)/i.test(src)) return null
  return { file: src }
}

/**
 * Has md draw pictures, by the env it renders with: id, the message's block
 * ("" when the daemon doesn't have it); plain, for words alone; webState(ref),
 * what a picture on the web is: "" (its box), "loading", "failed" or "loaded".
 */
export function drawPictures(md) {
  // markdown-it refuses file: addresses; a picture's may be one.
  const valid = md.validateLink
  let picture = 0
  md.validateLink = (url) => valid(url) || (picture > 0 && classify(url)?.file != null)
  const allowing = (rule) => (...args) => { picture++; try { return rule(...args) } finally { picture-- } }
  md.inline.ruler.at("image", allowing(image))
  md.block.ruler.at("reference", allowing(reference))

  md.inline.ruler.before("image", "hammock_spaced_picture", (state, silent) => {
    if (state.src.charCodeAt(state.pos) !== 0x21) return false
    const m = SPACED.exec(state.src.slice(state.pos, state.posMax))
    if (!m || !/[ \t]/.test(m[2])) return false
    const src = md.normalizeLink(md.utils.unescapeAll(m[2]))
    if (!classify(src)?.file) return false
    if (!silent) {
      const t = state.push("image", "img", 0)
      t.attrs = [["src", src], ["alt", ""]]
      t.content = m[1]
      t.children = []
      md.inline.parse(m[1], md, state.env, t.children)
    }
    state.pos += m[0].length
    return true
  })

  // Which are small: in a link, a table or a heading, beside words or each other, or one of many.
  md.core.ruler.push("hammock_pictures", (state) => {
    const web = []
    let nested = 0
    for (const t of state.tokens) {
      if (/^(table|heading)_/.test(t.type)) nested += t.nesting
      if (t.type !== "inline") continue
      const kids = t.children || []
      const alone = !nested && kids.every((k) => k.type === "image" || k.type === "softbreak" || k.type === "hardbreak" || (k.type === "text" && !k.content.trim())) &&
        kids.filter((k) => k.type === "image").length === 1
      let link = 0
      for (const k of kids) {
        if (k.type === "link_open" || k.type === "link_close") link += k.nesting
        if (k.type !== "image") continue
        k.meta = { ...k.meta, link: link > 0, small: !alone }
        if (classify(k.attrGet("src") || "")?.web) web.push(k)
      }
    }
    if (web.length > MANY) for (const k of web) k.meta.small = true
  })

  md.renderer.rules.image = (toks, i, options, env, self) => {
    const t = toks[i], src = t.attrGet("src") || ""
    const said = self.renderInlineAsText(t.children || [], options, env).trim()
    const at = classify(src)
    const words = said || (at?.data ? "Picture" : nameOf(src))
    if (env.plain || !at) return esc(words)
    const { link = false, small = false } = t.meta || {}
    if (at.web) {
      const d = { ref: "web:" + at.web, words, host: at.host, href: at.href, small }
      const state = env.webState?.(d.ref) || ""
      if (state === "loaded") return filePicture(d.ref, words, link)
      if (!link) return webPicture(d, state)
      // In a link: its words there, to follow it, and the picture's own button after it.
      ;(env.after ||= []).push(webPicture({ ...d, small: true, linked: true }, state))
      return `<span class="slot" data-ref="${esc(d.ref)}" data-words="${esc(words)}">${esc(words)}</span>`
    }
    if (at.file && (!env.id || VIDEO.test(src))) return missing(at.file, words, link)
    return filePicture(at.data ?? `pic:${encodeURIComponent(env.id)}:${at.file}`, words, link)
  }
  const close = md.renderer.rules.link_close
  md.renderer.rules.link_close = (toks, i, options, env, self) => {
    const after = (env.after || []).join("")
    env.after = []
    return (close ? close(toks, i, options, env, self) : self.renderToken(toks, i, options)) + after
  }
  return md
}

/** A picture with no description, by its file's name. */
function nameOf(src) {
  const last = src.replace(/[?#].*$/, "").split("/").filter(Boolean).pop() || src
  try { return decodeURIComponent(last) } catch { return last }
}

/** A picture's box, until the app sends it (loadImages). In a link it follows the link. */
export function filePicture(ref, words, link = false) {
  return `<span class="pic said" data-ref="${esc(ref)}" data-words="${esc(words)}"${link ? ' data-link="1"' : ' role="button" tabindex="0"'}` +
    ` aria-label="${esc(link ? words : "Open picture: " + words)}" style="--max:360px"><span class="spin"></span></span>`
}

/** What a file's picture is when it can't be shown: its words, linked to the file when they can be. */
export function missing(file, words, link = false) {
  const path = file.replace(/^file:(\/\/(localhost)?)?(?=\/)/i, "")
  return !link && path.startsWith("/") ? `<a href="file://${esc(path)}">${esc(words)}</a>` : esc(words)
}

/**
 * A picture on the web, not fetched: its words and host, and a button to
 * load it. state: "" (not asked for), "loading" or "failed". The small one
 * is a button as a whole; it's also a link, for its menu (Copy Link). linked:
 * beside a link that has its words.
 */
export function webPicture({ ref, words, host, href, small, linked }, state = "") {
  const data = `data-ref="${esc(ref)}" data-words="${esc(words)}" data-host="${esc(host)}" data-href="${esc(href)}"${small ? ' data-small="1"' : ""}${linked ? ' data-linked="1"' : ""}`
  const busy = state === "loading"
  const name = busy ? `Loading picture: ${words}, from ${host}` : `${state === "failed" ? "Couldn’t load. Try again" : "Load picture"}: ${words}, from ${host}`
  const icon = busy ? `<span class="spin"></span>` : `<i class="sf sf-photo" aria-hidden="true"></i>`
  if (small) {
    return `<a class="web small${state ? " " + state : ""}" ${data} href="${esc(href)}" role="button" tabindex="0" data-load="1" aria-label="${esc(name)}"${busy ? ' aria-busy="true"' : ""}>` +
      `${icon}${linked ? "" : `<span class="words">${esc(words)}</span>`}${state === "failed" ? `<span class="why">Couldn’t load</span>` : ""}<span class="host">&lrm;${esc(host)}&lrm;</span></a>`
  }
  return `<span class="web${state ? " " + state : ""}" ${data}${busy ? ' aria-busy="true"' : ""}>${icon}<span class="about"><span class="words">${esc(words)}</span>` +
    `<a class="host" href="${esc(href)}">${esc(host)}</a>${state === "failed" ? `<span class="why">Couldn’t load</span>` : ""}</span>` +
    `<button data-load="1" aria-label="${esc(name)}"${busy ? ' aria-disabled="true"' : ""}>${busy ? "Loading…" : state === "failed" ? "Try Again" : "Load Picture"}</button></span>`
}
