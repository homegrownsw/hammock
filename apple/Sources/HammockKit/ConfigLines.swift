import Foundation

/// The config file's lines, as Settings edits them (AppConfig.set on the
/// Mac; hammockconfig's SetAll is Go's): a key's lines go where its first
/// one was, else at the end, and everything else stays as it is.
public enum ConfigLines {
    /// Marks a line of the file that isn't UTF-8, kept as Latin-1 (a byte a
    /// character) to be written back byte for byte.
    static let notUTF8: Character = "\u{0}"

    /// The file's lines, to edit. A line that isn't UTF-8 is kept as its
    /// bytes (notUTF8), so writing it back changes nothing else.
    public static func lines(_ data: Data) -> [String] {
        data.split(separator: UInt8(ascii: "\n"), omittingEmptySubsequences: false).map { line in
            String(data: line, encoding: .utf8) ?? String(notUTF8) + String(line.map { Character(UnicodeScalar($0)) })
        }
    }

    /// lines' lines as the file's bytes.
    public static func data(_ lines: [String]) -> Data {
        var out = Data()
        for (i, line) in lines.enumerated() {
            if i > 0 { out.append(UInt8(ascii: "\n")) }
            if line.first == notUTF8 {
                out.append(contentsOf: line.dropFirst().unicodeScalars.map { UInt8(truncatingIfNeeded: $0.value) })
            } else {
                out.append(contentsOf: Array(line.utf8))
            }
        }
        return out
    }

    /// Puts key's lines (one a value; none removes it) where its first one
    /// was, dropping the rest, or before the file's final newline.
    public static func replace(_ key: String, _ values: [String], in lines: inout [String]) {
        let isKey: (String) -> Bool = { line in
            // (A line that isn't UTF-8 is still that key's, to replace.)
            let t = (line.first == notUTF8 ? String(line.dropFirst()) : line).trimmingCharacters(in: .whitespaces)
            guard !t.hasPrefix("#"), let eq = t.firstIndex(of: "=") else { return false }
            return t[..<eq].trimmingCharacters(in: .whitespaces) == key
        }
        let newLines = values.map { "\(key) = \($0)" }
        let matches = lines.indices.filter { isKey(lines[$0]) }
        if let first = matches.first {
            for i in matches.reversed() { lines.remove(at: i) }
            lines.insert(contentsOf: newLines, at: first)
        } else if lines.last == "" {
            lines.insert(contentsOf: newLines, at: lines.count - 1)
        } else {
            lines.append(contentsOf: newLines)
        }
    }
}
