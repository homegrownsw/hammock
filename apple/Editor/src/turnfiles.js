// What a turn's edits did, file by file: the agent view's row at a turn's end.

/** A path's name and folder. */
function split(path) {
  const i = path.lastIndexOf("/")
  return { name: path.slice(i + 1) || path, folder: i > 0 ? path.slice(0, i) : "" }
}

/**
 * The files a turn's edits (their blocks, as the app sends them) touched, in
 * the order first edited, each once: its edits' diffs, and their added and
 * removed lines summed. A sum, not a net diff: a line edited twice counts twice.
 */
export function turnFiles(edits) {
  const files = new Map()
  let added = 0, removed = 0
  for (const b of edits) {
    added += b.added
    removed += b.removed
    let f = files.get(b.input)
    if (!f) files.set(b.input, (f = { ...split(b.input), path: b.input, added: 0, removed: 0, diffs: [] }))
    f.added += b.added
    f.removed += b.removed
    if (b.diff) f.diffs.push(b.diff)
  }
  return { files: [...files.values()], added, removed }
}
