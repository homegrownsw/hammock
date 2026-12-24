// Links in an agent's Markdown: which bare words are web addresses, and
// pictures.

/** The endings a bare name may have to be one: common ones that aren't a
 * file's too (README.md, main.rs, build.sh and setup.py are also countries'
 * addresses). With its https://, or a path after it, or an @ before, it's
 * a link whatever it ends in. */
const ENDINGS = /\.(com|org|net|edu|gov|io|dev|ai|co|uk|eu|de|us|info)$/i

export function linkBareAddresses(md) {
  const match = md.linkify.match.bind(md.linkify)
  md.linkify.match = (text) => (match(text) || []).filter((l) => l.schema || l.text.includes("/") || ENDINGS.test(l.text.replace(/[:?#].*$/, "")))
  return md
}

/** Pictures as links, by their description: fetching one tells its server
 * that the message was read, and whatever its address says, without anyone
 * having asked. Inside a link, the description alone. */
export function linkPictures(md) {
  const { escapeHtml } = md.utils
  md.renderer.rules.image = (toks, i, options, env, self) => {
    const src = toks[i].attrGet("src") || ""
    const words = escapeHtml(self.renderInlineAsText(toks[i].children || [], options, env) || (/^data:/i.test(src) ? "Picture" : src))
    let depth = 0
    for (const t of toks.slice(0, i)) depth += t.type === "link_open" ? 1 : t.type === "link_close" ? -1 : 0
    return depth > 0 || /^data:/i.test(src) ? words : `<a href="${escapeHtml(src)}">${words}</a>`
  }
  return md
}
