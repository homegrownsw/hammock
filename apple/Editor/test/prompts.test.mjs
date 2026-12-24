// Previous and Next Prompt in the agent view (src/prompts.js).
// Run: npm test (in apple/Editor), or just editor-test.

import { test } from "node:test"
import assert from "node:assert/strict"
import { promptBefore, promptFrom } from "../src/prompts.js"

test("goes to your message before or after where the view is", () => {
  const tops = [0, 400, 900]
  assert.equal(promptFrom(tops, 1200, -1), 2)
  assert.equal(promptFrom(tops, 900, -1), 1)
  assert.equal(promptFrom(tops, 600, -1), 1)
  assert.equal(promptFrom(tops, 600, 1), 2)
  assert.equal(promptFrom(tops, 400, 1), 2)
})

test("a scroll position a fraction off is still at the message", () => {
  assert.equal(promptFrom([0, 400.4, 900], 400, 1), 2)
  assert.equal(promptFrom([0, 399.6, 900], 400, -1), 0)
})

test("none before the first or after the last", () => {
  assert.equal(promptFrom([0, 400], 0, -1), -1)
  assert.equal(promptFrom([0, 400], 400, 1), -1)
  assert.equal(promptFrom([], 100, -1), -1)
})

test("the last before a message, among earlier ones just loaded", () => {
  assert.equal(promptBefore(["a", "b", "c"], "c"), 1)
  assert.equal(promptBefore(["a", "b"], null), 1)
  assert.equal(promptBefore(["c", "d"], "c"), -1)
  assert.equal(promptBefore([], null), -1)
})
