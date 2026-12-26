import Foundation

/// How a file fetched from a computer is best shown.
public enum PreviewKind: Equatable, Sendable {
    /// Read as text.
    case text(String)
    case pdf
    /// Not text (a movie, an archive): the system's preview, if it has one.
    case other

    /// Text has no NUL near its start, as git tells; a byte that isn't UTF-8
    /// (an old encoding, a damaged log) is read as "\u{FFFD}". At most `limit` bytes are shown.
    public static func of(_ data: Data, limit: Int = 400_000) -> PreviewKind {
        if data.starts(with: Data("%PDF-".utf8)) { return .pdf }
        if data.prefix(8000).contains(0) { return .other }
        return .text(String(decoding: data.prefix(limit), as: UTF8.self))
    }
}
