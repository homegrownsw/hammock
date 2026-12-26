// Pictures in an agent's Markdown (src/pictures.js).

import { test } from "node:test"
import assert from "node:assert/strict"
import MarkdownIt from "markdown-it"
import { classify, drawPictures, webPicture } from "../src/pictures.js"

const md = drawPictures(new MarkdownIt({ html: false, linkify: true, breaks: true }))
const render = (text, env = {}) => md.render(text, { id: "a1", ...env })
const attr = (html, name) => [...html.matchAll(new RegExp(`${name}="([^"]*)"`, "g"))].map((m) => m[1])
const refs = (text, env) => attr(render(text, env), "data-ref")

test("a file's picture is asked for by its message and its address", () => {
  assert.deepEqual(refs("![a](/tmp/a.png)"), ["pic:a1:/tmp/a.png"])
  assert.deepEqual(refs("![a](out/Chart.PNG)"), ["pic:a1:out/Chart.PNG"])
  assert.deepEqual(refs("![a](~/a.png) ![b](../b.svg)"), ["pic:a1:~/a.png", "pic:a1:../b.svg"])
  assert.deepEqual(refs("![a](file:///tmp/a%20b.png)"), ["pic:a1:file:///tmp/a%20b.png"])
  assert.deepEqual(refs("![a](</tmp/a b.png>)"), ["pic:a1:/tmp/a%20b.png"])
  assert.deepEqual(refs("![a](/tmp/Shot 1 (2).PNG)"), ["pic:a1:/tmp/Shot%201%20(2).PNG"])
  assert.deepEqual(refs("![a](/tmp/100%.png)"), ["pic:a1:/tmp/100%25.png"])
  assert.deepEqual(refs("![a][s]\n\n[s]: file:///tmp/a.png"), ["pic:a1:file:///tmp/a.png"])
  assert.deepEqual(refs("| a |\n|---|\n| ![a](a.png) |"), ["pic:a1:a.png"])
  assert.deepEqual(refs("![a](a.png)", { id: "b:1" }), ["pic:b%3A1:a.png"])
  // Code is code.
  assert.deepEqual(refs("`![a](/tmp/a b.png)`"), [])
})

test("a picture keeps its description, escaped", () => {
  const html = render('![a "<b>" *chart*](a.png)')
  assert.equal(attr(html, "data-words")[0], "a &quot;&lt;b&gt;&quot; chart")
  assert.match(html, /role="button" tabindex="0" aria-label="Open picture: a /)
  assert.equal(attr(render("![](out/my%20chart.png)"), "data-words")[0], "my chart.png")
})

test("a picture that can't be asked for is its words, linked to a file it names in full", () => {
  assert.equal(md.renderInline("![a](/tmp/a.png)", {}), '<a href="file:///tmp/a.png">a</a>')
  assert.equal(md.renderInline("![clip](/tmp/a.mp4)", { id: "a1" }), '<a href="file:///tmp/a.mp4">clip</a>')
  assert.equal(md.renderInline("![a](a.png)", {}), "a")
  for (const src of ["file://server/a.png", "ftp://example.com/a.png", "#a", "/\\example.com/a.png"]) assert.equal(classify(src), null, src)
  assert.equal(md.renderInline("![a](/tmp/a.png) ![b](https://example.com/b.png)", { plain: true }), "a b")
})

test("a picture on the web is a box naming where it's from, with nothing the page would fetch", () => {
  const html = render("![a chart](https://example.com/a.png?x=1&y=2#z)")
  assert.doesNotMatch(html, /<img|src=|url\(/)
  assert.deepEqual(attr(html, "data-ref"), ["web:https://example.com/a.png?x=1&amp;y=2"])
  assert.match(html, /<a class="host" href="https:\/\/example.com\/a.png\?x=1&amp;y=2#z">example.com<\/a>/)
  assert.match(html, /<button data-load="1" aria-label="Load picture: a chart, from example.com">Load Picture<\/button>/)
})

test("the host is the one it would be fetched from", () => {
  const host = (src) => classify(src)?.host
  assert.equal(host("https://example.com@evil.example/a.png"), "evil.example")
  assert.equal(host("https://EXAMPLE.com:8443/a.png"), "example.com:8443")
  assert.equal(host("https://ex\u0430mple.com/a.png"), "xn--exmple-4nf.com")
  assert.equal(host("//example.com/a.png"), "example.com")
  assert.equal(host("https://2130706433/a.png"), "127.0.0.1")
  // Fetched over https, with no name or password.
  assert.equal(classify("http://me:secret@example.com/a.png").web, "https://example.com/a.png")
  assert.equal(classify("https://"), null)
})

test("small beside words, in a link or a table, or one of many", () => {
  const small = (text) => (render(text).match(/data-small/g) || []).length
  const a = "![a](https://example.com/a.png)", b = "![b](https://example.com/b.png)", c = "![c](https://example.com/c.png)"
  assert.equal(small(a), 0)
  assert.equal(small(`${a}\n\n- ${b}`), 0)
  assert.equal(small(`Here: ${a}`), 1)
  assert.equal(small(`${a} ${b}`), 2)
  assert.equal(small(`# ${a}`), 1)
  assert.equal(small(`| x |\n|---|\n| ${a} |`), 1)
  assert.equal(small(`${a}\n\n${b}\n\n${c}`), 3)
})

test("in a link, its words follow the link and its button is beside it", () => {
  const html = md.renderInline("[![build](https://ci.example/b.svg)](https://example.com) done", { id: "a1" })
  assert.match(html, /^<a href="https:\/\/example.com"><span class="slot" [^>]*>build<\/span><\/a><a class="web small" [^>]*data-linked="1"[^>]*data-load="1"/)
  assert.match(html, /<\/a> done$/)
  const loaded = md.renderInline("[![build](https://ci.example/b.svg)](https://example.com)", { id: "a1", webState: () => "loaded" })
  assert.match(loaded, /^<a href="https:\/\/example.com"><span class="pic said" [^>]*data-link="1"[^>]*><span class="spin"><\/span><\/span><\/a>$/)
})

test("a box says it's loading, and that it couldn't", () => {
  const d = { ref: "web:https://example.com/a.png", words: "a", host: "example.com", href: "https://example.com/a.png" }
  assert.match(webPicture(d, "loading"), /<button [^>]*aria-disabled="true">Loading…<\/button>/)
  assert.match(webPicture(d, "failed"), /Couldn’t load<\/span>.*>Try Again<\/button>/)
  assert.match(webPicture({ ...d, small: true }, "failed"), /aria-label="Couldn’t load. Try again: a, from example.com".*Couldn’t load.*example.com/)
})
