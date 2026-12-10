import Foundation
import SwiftUI

/// Inline Markdown, for the agent view's native parts (prompt cards, the
/// sidebar): the conversation itself is drawn by the web agent view.
public enum Markdown {
    private static let barePath = try! NSRegularExpression(pattern: #"(?<![\w`(\[/])(/(?:Users|tmp|private|var|opt|Volumes)/[^\s`)\]"'<>]+[^\s`)\]"'<>.,:;])"#)

    /// Inline Markdown as an AttributedString, with bare absolute paths made
    /// into file links.
    public static func inline(_ s: String) -> AttributedString {
        RenderCache.get("in|" + s) { parseInline(s) }
    }

    /// Inline Markdown without links: for a row you tap as a whole (a
    /// session, a tool call), where a path or URL mustn't take the tap.
    public static func inlineText(_ s: String) -> AttributedString {
        RenderCache.get("it|" + s) {
            var a = parseInline(s)
            for run in a.runs where run.link != nil { a[run.range].link = nil }
            return a
        }
    }

    private static func parseInline(_ s: String) -> AttributedString {
        let ns = s as NSString
        var linked = ""
        var last = 0
        for m in barePath.matches(in: s, range: NSRange(location: 0, length: ns.length)) {
            linked += ns.substring(with: NSRange(location: last, length: m.range.location - last))
            // Inside a code span (an odd number of backticks before it): leave it.
            let inCode = ns.substring(to: m.range.location).filter { $0 == "`" }.count % 2 == 1
            let path = ns.substring(with: m.range(at: 1))
            linked += inCode ? path : "[\(path)](file://\(path.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? path))"
            last = m.range.location + m.range.length
        }
        linked += ns.substring(from: last)
        let opts = AttributedString.MarkdownParsingOptions(interpretedSyntax: .inlineOnlyPreservingWhitespace, failurePolicy: .returnPartiallyParsedIfPossible)
        return (try? AttributedString(markdown: linked, options: opts)) ?? AttributedString(s)
    }
}

/// A tiny syntax highlighter: comments, strings, numbers and common keywords.
public enum CodeHighlight {
    private static let keywords: Set<String> = [
        "func", "let", "var", "if", "else", "for", "while", "return", "import", "package", "type", "struct", "class", "enum", "case", "switch",
        "const", "def", "fn", "pub", "use", "go", "defer", "interface", "public", "private", "static", "final", "async", "await", "try", "catch",
        "throw", "throws", "guard", "in", "of", "new", "this", "self", "nil", "null", "true", "false", "none", "None", "True", "False", "export",
        "from", "default", "break", "continue", "extension", "protocol", "range", "map", "select", "chan", "echo", "then", "fi", "do", "done",
    ]
    private static let token = try! NSRegularExpression(pattern: #"(//[^\n]*|#[^\n]*|--[^\n]*)|("(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|`[^`]*`)|\b(\d[\d_.xXa-fA-F]*)\b|\b([A-Za-z_][A-Za-z0-9_]*)\b"#)

    public static func attributed(_ code: String, language: String) -> AttributedString {
        var out = AttributedString(code)
        let ns = code as NSString
        let plain = ["", "text", "txt", "plain", "output", "log"].contains(language.lowercased())
        guard !plain, ns.length < 40_000 else { return out }
        let hashComments = ["sh", "bash", "zsh", "shell", "python", "py", "ruby", "rb", "yaml", "yml", "toml", "make", "makefile", "just", "conf", "dockerfile"].contains(language.lowercased())
        for m in token.matches(in: code, range: NSRange(location: 0, length: ns.length)) {
            guard let r = Range(m.range, in: code), let ar = Range(r, in: out) else { continue }
            if m.range(at: 1).location != NSNotFound {
                let t = ns.substring(with: m.range(at: 1))
                if t.hasPrefix("#"), !hashComments { continue }
                if t.hasPrefix("--"), !["sql", "lua", "haskell", "hs"].contains(language.lowercased()) { continue }
                out[ar].foregroundColor = .secondary
            } else if m.range(at: 2).location != NSNotFound {
                out[ar].foregroundColor = Color(red: 0.77, green: 0.33, blue: 0.24)
            } else if m.range(at: 3).location != NSNotFound {
                out[ar].foregroundColor = Color(red: 0.11, green: 0.52, blue: 0.68)
            } else if keywords.contains(ns.substring(with: m.range(at: 4))) {
                out[ar].foregroundColor = Color(red: 0.62, green: 0.25, blue: 0.70)
            }
        }
        return out
    }
}
