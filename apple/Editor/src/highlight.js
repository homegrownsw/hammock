// Code blocks in the agent view, highlighted: comments, strings, numbers and
// common keywords, whatever the language. No DOM here: tests run it in Node.

export const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]))

const KEYWORDS = new Set(("func let var if else for while return import package type struct class enum case switch const def fn pub use go defer " +
  "interface public private static final async await try catch throw throws guard in of new this self nil null true false none None True False " +
  "export from default break continue extension protocol range map select chan echo then fi do done").split(" "))
const PLAIN = new Set(["", "text", "txt", "plain", "output", "log"])
const SHELL = new Set(["sh", "bash", "zsh", "shell"])
const HASH = new Set(["python", "py", "ruby", "rb", "yaml", "yml", "toml", "make", "makefile", "just", "conf", "dockerfile"])
const DASH = new Set(["sql", "lua", "haskell", "hs"])

// A comment is what the language says it is, so another's mark (a shell's
// --flag, an address's //) is code. In a shell, a # inside a word ($#) is too.
const token = (comment) => new RegExp(`(${comment})|` +
  /("(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|`[^`]*`)|\b(\d[\d_.xXa-fA-F]*)\b|\b([A-Za-z_][A-Za-z0-9_]*)\b/.source, "g")
const SHELL_TOKEN = token(/(?<![^\s;()])#[^\n]*/.source), HASH_TOKEN = token(/#[^\n]*/.source)
const DASH_TOKEN = token(/--[^\n]*/.source), SLASH_TOKEN = token(/(?<![:/])\/\/[^\n]*/.source)

/** code as HTML, its tokens in spans (hl-c, hl-s, hl-n, hl-k). */
export function highlight(code, lang) {
  const l = (lang || "").toLowerCase()
  if (PLAIN.has(l) || code.length >= 40000) return esc(code)
  let out = "", last = 0
  for (const m of code.matchAll(SHELL.has(l) ? SHELL_TOKEN : HASH.has(l) ? HASH_TOKEN : DASH.has(l) ? DASH_TOKEN : SLASH_TOKEN)) {
    const c = m[1] !== undefined ? "hl-c" : m[2] !== undefined ? "hl-s" : m[3] !== undefined ? "hl-n" : KEYWORDS.has(m[4]) ? "hl-k" : null
    if (!c) continue
    out += esc(code.slice(last, m.index)) + `<span class="${c}">${esc(m[0])}</span>`
    last = m.index + m[0].length
  }
  return out + esc(code.slice(last))
}
