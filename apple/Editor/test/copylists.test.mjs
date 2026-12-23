// Copying lists out of the agent view (src/copylists.js).
// Run: npm test (in apple/Editor), or just editor-test.

import { test } from "node:test"
import assert from "node:assert/strict"
import { withMarkers } from "../src/copylists.js"

test("markers go before their items, and the browser's line breaks stay", () => {
  const runs = [{ text: "In the picture:" }, { text: "Obserwowani", marker: "1. " }, { text: ": the people I follow" }, { text: "Obserwujący", marker: "2. " }]
  assert.equal(withMarkers("In the picture:\n\nObserwowani: the people I follow\nObserwujący", runs),
    "In the picture:\n\n1. Obserwowani: the people I follow\n2. Obserwujący")
})

test("text the browser spaces differently still matches", () => {
  assert.equal(withMarkers("one two\nthree\n", [{ text: "one\n  two", marker: "- " }, { text: "three", marker: "- " }]), "- one two\n- three\n")
})

test("text the browser leaves out is passed over", () => {
  assert.equal(withMarkers("one\ntwo", [{ text: "one", marker: "1. " }, { text: "Copy" }, { text: "two", marker: "2. " }]), "1. one\n2. two")
})
