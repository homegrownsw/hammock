// Find in the agent view and diff panes (src/find.js, src/difffind.js).
// Run: npm test (in apple/Editor), or just editor-test.

import { test } from "node:test"
import assert from "node:assert/strict"
import { fold, matchesIn, locate } from "../src/find.js"
import { diffMatches } from "../src/difffind.js"

test("matches ignore case, one after another", () => {
  assert.deepEqual(matchesIn(fold("Needle, needle, NEEDLE"), "needle"), [0, 8, 16])
  assert.deepEqual(matchesIn("aaaa", "aa"), [0, 2])
  assert.deepEqual(matchesIn("abc", ""), [])
  // Lowercasing keeps every offset where it was.
  assert.equal(fold("İx").length, "İx".length)
})

test("locate finds the text node a match starts in", () => {
  assert.equal(locate([0, 5, 9], 0), 0)
  assert.equal(locate([0, 5, 9], 7), 1)
  assert.equal(locate([0, 5, 9], 9), 2)
})

const shape = (ms) => ms.map((m) => `${m.side}:${m.line}:${m.at}`)

test("a diff's matches, in the order they show", () => {
  const old = "one\nfoo two\nthree\nfoo same\nfour"
  const neu = "one\nbar foo\nthree\nfoo same\nfour\nfoo end"
  // Unified: the line taken out above its replacement; unchanged lines once.
  assert.deepEqual(shape(diffMatches(old, neu, "foo", { unified: true })), ["old:2:0", "new:2:4", "new:4:0", "new:6:0"])
  // Split: each side's, row by row.
  assert.deepEqual(shape(diffMatches(old, neu, "foo")), ["old:2:0", "new:2:4", "old:4:0", "new:4:0", "new:6:0"])
})

test("a file added or taken out has one side", () => {
  assert.deepEqual(shape(diffMatches("", "a Foo\nfoo", "foo", { unified: true })), ["new:1:2", "new:2:0"])
  assert.deepEqual(shape(diffMatches("foo\nx foo", "", "foo", { unified: true })), ["old:1:0", "old:2:2"])
})

test("old lines after a change line up with their twins", () => {
  const old = "a\nb\nc\nfoo"
  const neu = "a\nnew1\nnew2\nnew3\nc\nfoo"
  assert.deepEqual(shape(diffMatches(old, neu, "foo")), ["old:4:0", "new:6:0"])
  const rows = diffMatches(old, neu, "foo").map((m) => m.row)
  assert.equal(rows[0] + 1, rows[1])
})
