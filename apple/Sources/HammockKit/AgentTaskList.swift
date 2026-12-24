import Foundation
import Observation

/// Start an Agent's tasks when there's more than one: a message each and,
/// with worktrees, a branch each, named after the message until it's edited.
/// Empty while the sheet has the one. Kept by the model, so tasks not
/// started are there the next time it opens. No views, and nothing of how
/// an agent's started (start's given that).
@MainActor
@Observable
public final class AgentTaskList {
    /// As many as start together: each is an agent's memory and usage.
    public nonisolated static let limit = 8

    public struct Item: Identifiable, Equatable, Sendable {
        public enum State: Equatable, Sendable {
            case ready, waiting, starting, started
            case failed(String)
        }

        public let id = UUID()
        public var message: String
        /// The branch as typed; nil while it follows the message.
        public var branch: String?
        public fileprivate(set) var state = State.ready
    }

    /// One task, as it starts.
    public struct Start: Equatable, Sendable {
        public let message: String
        /// "": in the folder itself.
        public let branch: String
        /// None before it in this run has started.
        public let isFirst: Bool
    }

    public struct Failure: Error, Equatable {
        public let message: String
        public init(_ message: String) { self.message = message }
    }

    public private(set) var items: [Item] = []
    /// In a New Worktree, as it's set for these tasks.
    public var inWorktrees = true
    /// Branches already in use, which a name from words steers clear of: a
    /// worktree by that name would be used again, two agents in it.
    public private(set) var taken: Set<String> = []
    public private(set) var isRunning = false
    /// Stop was asked for in this run: whoever closed the sheet can't see a row's error.
    public private(set) var stopped = false

    public init() {}

    public var isEmpty: Bool { items.isEmpty }
    public var canAdd: Bool { !isRunning && items.count < Self.limit }

    /// From one task to two: the sheet's own (its branch, if one was typed), and a new one.
    public func begin(message: String, branch: String?) {
        guard items.isEmpty else { return }
        items = [Item(message: message, branch: branch), Item(message: "")]
        inWorktrees = true
    }

    /// Another task, blank; its id, to type in.
    @discardableResult
    public func add() -> UUID? {
        guard canAdd else { return nil }
        let item = Item(message: "")
        items.append(item)
        return item.id
    }

    public func remove(_ id: UUID) {
        guard !isRunning else { return }
        items.removeAll { $0.id == id }
    }

    /// Back to one task, which the sheet has again: what's left, if there's just the one.
    public func takeLast() -> Item? {
        guard !isRunning, items.count == 1 else { return nil }
        return items.removeFirst()
    }

    public func setMessage(_ message: String, of id: UUID) {
        guard !isRunning, let i = index(id) else { return }
        items[i].message = message
    }

    public func setBranch(_ branch: String, of id: UUID) {
        guard !isRunning, let i = index(id) else { return }
        items[i].branch = branch
    }

    /// The branches in use where these will start, as far as anyone knows.
    public func noteTaken(_ branches: some Sequence<String>) {
        taken.formUnion(branches.lazy.map(Self.key))
    }

    // MARK: Branches

    /// Each task's branch, in order: as typed, or from its message, numbered
    /// when another has it. "" when its message has no words to use.
    public var branches: [String] {
        var used = taken.union(items.compactMap { $0.branch.map { Self.key(Self.trim($0)) } })
        return items.map { item in
            if let b = item.branch { return Self.trim(b) }
            let base = Self.branch(from: item.message)
            guard !base.isEmpty else { return "" }
            var name = base, n = 2
            while used.contains(Self.key(name)) { name = "\(base)-\(n)"; n += 1 }
            used.insert(Self.key(name))
            return name
        }
    }

    public enum BranchProblem: Equatable, Sendable {
        case missing, invalid, repeated
    }

    /// What's wrong with each task's branch (nil: nothing), in order.
    public var branchProblems: [BranchProblem?] {
        let names = branches
        let keys = names.map(Self.key)
        return names.indices.map { i in
            if names[i].isEmpty { return .missing }
            if !AppModel.canNameWorktree(names[i]) { return .invalid }
            return keys[..<i].contains(keys[i]) ? .repeated : nil
        }
    }

    public func canStart(worktrees: Bool) -> Bool {
        !isRunning && !items.isEmpty && (!worktrees || branchProblems.allSatisfy { $0 == nil })
    }

    /// What two branches can't share: their folder (a / in one becomes a -),
    /// on a disk that ignores case.
    private nonisolated static func key(_ branch: String) -> String {
        branch.lowercased().replacingOccurrences(of: "/", with: "-")
    }

    private nonisolated static func trim(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// A branch named after a message: the first words of its first line that
    /// has any, in plain letters and digits ("Fix the login redirect":
    /// "fix-login-redirect"). "" when it has none.
    public nonisolated static func branch(from message: String) -> String {
        for line in message.split(whereSeparator: \.isNewline) {
            let words = Self.words(in: String(line))
            guard !words.isEmpty else { continue }
            let telling = words.filter { !["a", "an", "the", "please"].contains($0) }
            var name = ""
            for w in telling.isEmpty ? words : telling {
                if name.isEmpty { name = String(w.prefix(maxLength)); continue }
                guard name.count + 1 + w.count <= maxLength else { break }
                name += "-" + w
            }
            return name
        }
        return ""
    }

    private nonisolated static let maxLength = 40

    /// A line's words in a to z and 0 to 9: other scripts spelt in Latin
    /// letters, accents dropped, and a link as the end of its path.
    private nonisolated static func words(in line: String) -> [String] {
        let short = line.prefix(400).split(whereSeparator: \.isWhitespace).map { w -> String in
            guard let scheme = w.range(of: "://") else { return String(w) }
            return w[scheme.upperBound...].prefix { $0 != "?" && $0 != "#" }.split(separator: "/").suffix(2).joined(separator: " ")
        }.joined(separator: " ")
        let latin = short.applyingTransform(StringTransform("Any-Latin; Latin-ASCII"), reverse: false) ?? short
        return latin.lowercased()
            .filter { !"'’`".contains($0) } // don't: dont
            .split { !($0.isASCII && ($0.isLetter || $0.isNumber)) }
            .map(String.init)
    }

    // MARK: Starting

    /// Starts them one after another, in order: a worktree's recipe may not
    /// be safe beside itself. One that fails keeps its place, with why, and
    /// the rest carry on; those that started go once it's over.
    public func start(worktrees: Bool, with one: (Start) async -> Result<Void, Failure>) async {
        guard canStart(worktrees: worktrees) else { return }
        let run = Array(zip(items.map(\.id), branches))
        isRunning = true
        stopped = false
        for i in items.indices { items[i].state = .waiting }
        var isFirst = true
        for (id, branch) in run {
            guard !stopped, let i = index(id) else { break }
            items[i].state = .starting
            // Its worktree may be there even if the start fails: trying again
            // is for that one, whatever its message says by then.
            if worktrees { items[i].branch = branch }
            let result = await one(Start(message: items[i].message.trimmingCharacters(in: .whitespacesAndNewlines),
                                         branch: worktrees ? branch : "", isFirst: isFirst))
            guard let i = index(id) else { continue }
            switch result {
            case .success:
                items[i].state = .started
                isFirst = false
                if worktrees { noteTaken([branch]) }
            case .failure(let why):
                items[i].state = .failed(why.message)
            }
        }
        items.removeAll { $0.state == .started }
        isRunning = false
    }

    /// No more after the one starting now, which can't be called back.
    public func stop() {
        guard isRunning else { return }
        stopped = true
        for i in items.indices where items[i].state == .waiting { items[i].state = .ready }
    }

    private func index(_ id: UUID) -> Int? { items.firstIndex { $0.id == id } }
}
