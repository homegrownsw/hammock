import Foundation
import Observation
import SwiftUI

// A browser pane's address bar: suggestions from its Group's history (the
// daemon's, browserhistory.go), and typing the start of an address you've
// been to fills in the rest, selected, so Return goes there and typing on
// replaces it. And clearing a Group's browsing data.

extension AppModel {
    /// The pages in a Group's history matching text, best first ("": the
    /// most visited). None when it can't be asked (a Group shared with you).
    public func browserHistory(_ groupID: String, text: String, limit: Int = 8) async -> [Hammock_V1_BrowserHistoryEntry] {
        guard let conn, group(groupID)?.isRemote != true else { return [] }
        let r = try? await conn.call {
            $0.browserHistoryQuery = .with {
                $0.groupID = groupID
                $0.text = text
                $0.limit = UInt32(limit)
            }
        }
        return r?.browserHistory.entries ?? []
    }

    /// Clears a Group's browsing data. Throws the daemon's reason.
    public func clearBrowsingData(_ groupID: String, history: Bool, cookies: Bool, cache: Bool) async throws {
        guard let conn else { throw DaemonError.notConnected }
        _ = try await conn.call {
            $0.clearBrowsingData_p = .with {
                $0.groupID = groupID
                $0.history = history
                $0.cookies = cookies
                $0.cache = cache
            }
        }
    }

    /// Whether a Group's browsing data can be cleared from here: one of
    /// this computer's (or your Mac's, on a phone), not one shared with you.
    public func canClearBrowsingData(_ groupID: String?) -> Bool {
        guard let groupID, let g = group(groupID) else { return false }
        return !g.isRemote
    }

    func group(_ id: String) -> WorkspaceGroup? { groups.first { $0.id == id } }
}

public enum AddressCompletion {
    /// A page's address as the address bar completes and shows it: without
    /// its scheme and www. (HistoryAddress, the daemon's).
    public static func display(_ url: String) -> String {
        var s = url
        for p in ["https://", "http://", "file://"] where s.hasPrefix(p) {
            s.removeFirst(p.count)
            break
        }
        if s.hasPrefix("www.") { s.removeFirst(4) }
        return s
    }

    /// What the address bar shows for typed: it, then the rest of the first
    /// address (of urls, best first) that starts with it, up to the end of
    /// its site until that's typed, then all of it. Nil when none does, or
    /// typed is words (a search).
    public static func complete(_ typed: String, with urls: [String]) -> String? {
        guard !typed.isEmpty, !typed.contains(where: \.isWhitespace) else { return nil }
        let lower = typed.lowercased()
        for u in urls {
            for var candidate in [display(u), u] where candidate.lowercased().hasPrefix(lower) {
                let site = candidate.range(of: "://")?.upperBound ?? candidate.startIndex
                if let slash = candidate[site...].firstIndex(of: "/"),
                   candidate.distance(from: candidate.startIndex, to: slash) >= typed.count {
                    candidate = String(candidate[...slash])
                }
                guard candidate.count > typed.count else { return nil }
                return typed + candidate.dropFirst(typed.count)
            }
        }
        return nil
    }
}

extension AddressCompletion {
    /// The address to go to for text in the address bar, when it's a page
    /// of urls, or its site (as complete fills it in): with the page's own
    /// scheme (http:// for a site that has no https). Nil for anything else.
    public static func url(for text: String, in urls: [String]) -> String? {
        let lower = text.lowercased()
        for u in urls {
            let d = display(u)
            let dl = d.lowercased()
            if dl == lower || (text.hasSuffix("/") && dl.hasPrefix(lower)) {
                return String(u.prefix(u.count - d.count)) + text
            }
        }
        return nil
    }
}

/// An address bar's suggestions as the person types.
@MainActor @Observable
public final class AddressSuggestions {
    public private(set) var entries: [Hammock_V1_BrowserHistoryEntry] = []
    /// The suggestion picked with the arrow keys, if any.
    public var highlighted: Int?
    /// What was typed (not filled in).
    public private(set) var typed = ""
    @ObservationIgnored private var task: Task<Void, Never>?
    @ObservationIgnored private let model: AppModel
    @ObservationIgnored public var groupID: String

    public init(model: AppModel, groupID: String) {
        self.model = model
        self.groupID = groupID
    }

    /// The person typed text (grew: added to what they'd typed, rather than
    /// deleting): it's looked up, and once the suggestions come, complete
    /// gets what to show, starting with text, if one completes it.
    public func update(_ text: String, grew: Bool, complete: @escaping (String) -> Void) {
        typed = text
        highlighted = nil
        task?.cancel()
        task = Task { [weak self, model, groupID] in
            let found = await model.browserHistory(groupID, text: text)
            guard let self, !Task.isCancelled, self.typed == text else { return }
            self.entries = found
            if grew, let full = AddressCompletion.complete(text, with: found.map(\.url)) { complete(full) }
        }
    }

    /// Done typing: no suggestions.
    public func clear() {
        task?.cancel()
        entries = []
        highlighted = nil
        typed = ""
    }

    /// Up (-1) or down (1) the suggestions, and back to what was typed
    /// past either end. The suggestion's address, or nil for what was typed.
    public func move(_ by: Int) -> String? {
        guard !entries.isEmpty else { return nil }
        let next = (highlighted ?? (by > 0 ? -1 : entries.count)) + by
        highlighted = entries.indices.contains(next) ? next : nil
        return highlighted.map { entries[$0].url }
    }
}

/// A page's favicon, or a globe until there is one.
public struct Favicon: View {
    let url: String
    var size: CGFloat = 16

    public init(url: String, size: CGFloat = 16) {
        self.url = url
        self.size = size
    }

    public var body: some View {
        AsyncImage(url: URL(string: url)) { phase in
            if let image = phase.image {
                image.resizable().interpolation(.high).scaledToFit()
                    .frame(width: size - 2, height: size - 2)
                    .clipShape(RoundedRectangle(cornerRadius: 3))
            } else {
                Image(systemName: "globe").foregroundStyle(.secondary).font(.system(size: size - 2))
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

/// A suggestion's row: its favicon, its title, and its address under it.
public struct AddressSuggestionRow: View {
    let entry: Hammock_V1_BrowserHistoryEntry
    let highlighted: Bool

    public init(_ entry: Hammock_V1_BrowserHistoryEntry, highlighted: Bool = false) {
        self.entry = entry
        self.highlighted = highlighted
    }

    public var body: some View {
        let address = AddressCompletion.display(entry.url)
        HStack(spacing: 8) {
            Favicon(url: entry.iconURL, size: 18)
            VStack(alignment: .leading, spacing: 1) {
                Text(entry.title.isEmpty ? address : entry.title)
                    .lineLimit(1)
                if !entry.title.isEmpty {
                    Text(address)
                        .font(.caption)
                        .foregroundStyle(highlighted ? AnyShapeStyle(.primary.opacity(0.8)) : AnyShapeStyle(.secondary))
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}

/// What of a Group's browsing data to clear, and Clear.
public struct ClearBrowsingDataForm: View {
    let model: AppModel
    let groupID: String
    let done: () -> Void
    @State private var history = true
    @State private var cookies = true
    @State private var cache = true
    @State private var clearing = false
    @State private var failure: String?

    public init(model: AppModel, groupID: String, done: @escaping () -> Void) {
        self.model = model
        self.groupID = groupID
        self.done = done
    }

    private var groupName: String { model.group(groupID).map { model.title(of: $0) } ?? "this Group" }

    public var body: some View {
        Form {
            Section {
                Toggle("History", isOn: $history)
                Toggle("Cookies and site data", isOn: $cookies)
                Toggle("Cached images and files", isOn: $cache)
            } header: {
                Text("Clear from \(groupName)’s browser panes")
            } footer: {
                if cookies {
                    Text("Signs you out of websites in this Group.")
                }
            }
            if let failure {
                Text(failure).foregroundStyle(.red)
            }
        }
        .formStyle(.grouped)
        .disabled(clearing)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel", action: done) }
            ToolbarItem(placement: .confirmationAction) {
                Button("Clear", role: .destructive) { clear() }
                    .disabled(!(history || cookies || cache) || clearing)
            }
        }
    }

    private func clear() {
        clearing = true
        failure = nil
        Task {
            do {
                try await model.clearBrowsingData(groupID, history: history, cookies: cookies, cache: cache)
                model.showToast("Browsing data cleared")
                done()
            } catch {
                failure = error.localizedDescription
                clearing = false
            }
        }
    }
}
