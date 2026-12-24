// The agent view's Markdown and code (src/highlight.js, src/linkify.js).
// Run: npm test (in apple/Editor), or just editor-test.

import { test } from "node:test"
import assert from "node:assert/strict"
import MarkdownIt from "markdown-it"
import { highlight } from "../src/highlight.js"
import { linkBareAddresses, linkPictures } from "../src/linkify.js"

/** A code block's tokens: what's in each span, by its class. */
const tokens = (code, lang) => [...highlight(code, lang).matchAll(/<span class="hl-(.)">(.*?)<\/span>/gs)].map((m) => `${m[1]}:${m[2]}`)

test("a comment is what the language says it is", () => {
  assert.deepEqual(tokens("let a // b", "swift"), ["k:let", "c:// b"])
  assert.deepEqual(tokens("foo(--x) // y", "swift"), ["c:// y"])
  assert.deepEqual(tokens("#if DEBUG\nlet z = #selector(a) + 1", "swift"), ["k:if", "k:let", "n:1"])
  assert.deepEqual(tokens("make --jobs 4 # all", "bash"), ["n:4", "c:# all"])
  assert.deepEqual(tokens("echo $# ok #x", "sh"), ["k:echo", "c:#x"])
  assert.deepEqual(tokens("x = 1#c 'a'", "python"), ["n:1", "c:#c &#39;a&#39;"])
  assert.deepEqual(tokens("select 1 -- one", "sql"), ["k:select", "n:1", "c:-- one"])
})

test("an address isn't a comment", () => {
  assert.deepEqual(tokens("curl https://example.com/a 'b'", "bash"), ["s:&#39;b&#39;"])
  assert.deepEqual(tokens("url(https://example.com/a) 1", "css"), ["n:1"])
  assert.deepEqual(tokens("url(file:///a) 1", "css"), ["n:1"])
})

test("code is escaped", () => {
  assert.equal(highlight("<b>&", "swift"), "&lt;b&gt;&amp;")
  assert.equal(highlight("<b> // <i>", "js"), '&lt;b&gt; <span class="hl-c">// &lt;i&gt;</span>')
  assert.equal(highlight("<b>", ""), "&lt;b&gt;")
})

test("file names aren't web addresses", () => {
  const md = linkBareAddresses(new MarkdownIt({ linkify: true }))
  const links = (s) => [...md.render(s).matchAll(/href="([^"]*)"/g)].map((m) => m[1])
  assert.deepEqual(links("See README.md, main.rs:42, build.sh, src/setup.py and Hammock.app"), [])
  assert.deepEqual(links("example.com and github.com/acme/widgets"), ["http://example.com", "http://github.com/acme/widgets"])
  assert.deepEqual(links("https://example.sh/x and example.rs/docs"), ["https://example.sh/x", "http://example.rs/docs"])
  assert.deepEqual(links("you@example.com, me@example.ca"), ["mailto:you@example.com", "mailto:me@example.ca"])
})

test("a picture in a message is a link, not fetched", () => {
  const md = linkPictures(new MarkdownIt({ html: false }))
  assert.equal(md.renderInline("![a <chart>](https://example.com/a.png?x=1&y=2)"), '<a href="https://example.com/a.png?x=1&amp;y=2">a &lt;chart&gt;</a>')
  assert.equal(md.renderInline("![](https://example.com/a.png)"), '<a href="https://example.com/a.png">https://example.com/a.png</a>')
  assert.equal(md.renderInline("[![badge](https://example.com/b.svg)](https://example.com)"), '<a href="https://example.com">badge</a>')
  assert.equal(md.renderInline("![dot](data:image/gif;base64,R0lGODlhAQABAAAAACw=)"), "dot")
})
