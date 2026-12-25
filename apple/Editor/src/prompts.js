// Previous and Next Prompt in the agent view: which of your messages to go to.

/**
 * The index of your message to go to from a scroll position, or -1.
 * tops: where each would be at the top of the view, as scroll positions,
 * first to last. at: where the view is, or is going. dir: -1 the one
 * before, 1 the one after. The one already there is neither.
 */
export function promptFrom(tops, at, dir) {
  return dir < 0 ? tops.findLastIndex((y) => y < at - 1) : tops.findIndex((y) => y > at + 1)
}

/** The index of the last of your messages before one of them (null: the last), or -1. */
export function promptBefore(ids, id) {
  const i = id == null ? -1 : ids.indexOf(id)
  return (i < 0 ? ids.length : i) - 1
}
