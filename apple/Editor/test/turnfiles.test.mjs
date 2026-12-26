// What a turn's edits did, file by file (src/turnfiles.js).
// Run: npm test (in apple/Editor), or just editor-test.

import { test } from "node:test"
import assert from "node:assert/strict"
import { turnFiles } from "../src/turnfiles.js"

const edit = (input, added, removed, raw) => ({ tool: "Edit", input, added, removed, diff: raw ? { path: input, raw } : undefined })

test("a file edited twice counts once, its lines summed", () => {
  const t = turnFiles([edit("src/a.js", 2, 1, "one"), edit("b.md", 1, 0, "two"), edit("src/a.js", 1, 1, "three")])
  assert.deepEqual(t.files.map((f) => [f.name, f.folder, f.added, f.removed]), [["a.js", "src", 3, 2], ["b.md", "", 1, 0]])
  assert.deepEqual(t.files[0].diffs.map((d) => d.raw), ["one", "three"])
  assert.deepEqual([t.added, t.removed], [4, 2])
})

test("an edit without a diff is still a file edited", () => {
  const t = turnFiles([edit("plot.ipynb", 0, 0)])
  assert.deepEqual(t.files.map((f) => [f.path, f.diffs.length]), [["plot.ipynb", 0]])
})
