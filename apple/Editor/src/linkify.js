// Which bare words in Markdown are web addresses.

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
