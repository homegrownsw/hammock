import Foundation
import Observation
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

public typealias AgentBlock = Hammock_V1_AgentBlock
public typealias AgentSubagent = Hammock_V1_AgentSubagent
public typealias AgentShell = Hammock_V1_AgentShell
public typealias AgentShellProgress = Hammock_V1_AgentShellProgress
public typealias AgentPrompt = Hammock_V1_AgentPrompt
public typealias AgentTask = Hammock_V1_AgentTask
public typealias SessionLink = Hammock_V1_AgentLink

/// One pane's agent view: the conversation the daemon parsed from the
/// agent's session file, the prompt on its screen, and the actions that
/// answer it. Shared by the Mac and iOS apps.
@MainActor
@Observable
public final class AgentSession {
    public let paneID: String
    /// Set: a subagent's own transcript (read only), not the pane's agent.
    public let subagentID: String
    /// Set: a background shell's output (read only), not the pane's agent.
    public let shellID: String
    /// The session's subagents, oldest first (the main view's).
    public private(set) var subagents: [AgentSubagent] = []
    /// The session's background shells, oldest first (the main view's).
    public private(set) var shells: [AgentShell] = []
    /// A shell's view: its output, the last of it.
    public private(set) var shellOutput = ""
    /// A shell's view: how far its command has got (nil: not known yet).
    public private(set) var shellProgress: AgentShellProgress?
    /// The agent's task list as it stands (empty: none, or none left).
    public private(set) var tasks: [AgentTask] = []
    /// The session's pull requests and artifacts, oldest first.
    public private(set) var links: [SessionLink] = []
    public private(set) var blocks: [AgentBlock] = []
    /// Each block's place in blocks, by id.
    @ObservationIgnored private var blockIndex: [String: Int] = [:]
    public private(set) var prompt = AgentPrompt()
    public private(set) var working = false
    public private(set) var status = ""
    /// What's typed in the agent's input box in the terminal.
    public private(set) var draft = ""
    /// With no draft, the prompt its input box suggests (its faded
    /// placeholder): the message box shows it, and Tab takes it.
    public private(set) var suggestion = ""
    /// The message box as your devices share it, through the daemon (the
    /// pane's own view only).
    public private(set) var sharedDraft = SharedDraft()
    /// A "!" command's output so far, while it runs (from the screen: the
    /// transcript has it once it's done).
    public private(set) var bangOutput = ""
    public private(set) var hasMore = false
    public private(set) var commands: [String] = []
    /// Those of `commands` that only run at the start of a message (the
    /// agent's built-ins): not offered later in one.
    public private(set) var startCommands: Set<String> = []
    /// The model of the latest reply (e.g. claude-opus-5-5), the context it
    /// took, and the window that counts against.
    public private(set) var agentModel = ""
    /// The effort level of the latest reply (Claude's: low, medium, high,
    /// xhigh, max), "" unknown.
    public private(set) var agentEffort = ""
    public private(set) var contextTokens: Int64 = 0
    public private(set) var contextWindow: Int64 = 0
    public private(set) var error = ""
    public private(set) var loadingOlder = false
    /// The daemon has sent the conversation (or said there isn't one yet):
    /// no blocks after this is an empty chat, not one still loading.
    public private(set) var heard = false
    /// Messages sent from here that the transcript hasn't shown yet.
    public private(set) var pendingSends: [PendingSend] = []
    /// Your messages already in the transcript when the pending ones were sent.
    private var seenUserIDs: Set<String> = []
    /// Set while an answer is being typed, and the error if it didn't match
    /// (shown on the prompt card only).
    public private(set) var answering = false
    public var answerError: String?
    /// Why the last message from the composer didn't go (shown by the
    /// composer, with Retry): cleared by sending again, or editing it.
    public var sendError: String?
    /// When the message box's text last changed by typing: a prompt card
    /// that takes its place waits until typing's a second past before it
    /// takes the keyboard (a "2" typed as it appears would answer it).
    @ObservationIgnored var composerEditedAt: TimeInterval?  // on PromptKey.clock
    /// The message box on screen, if there is one (not while a prompt card
    /// takes its place): what's dropped on the conversation goes to it.
    @ObservationIgnored weak var composer: ComposerTextController?

    weak var model: AppModel?
    /// Set: a past session read through the session finder (no pane).
    var pastSession: (harness: String, id: String)?

    /// Who's in the pane, as people say it: "Codex" or "Claude".
    public var agentName: String {
        let h = model?.panes[paneID]?.agent.harness ?? ""
        return AgentCatalog.shortName(of: h.isEmpty ? "claude" : h)
    }
    var refs = 0
    /// No longer shown: the wait before it's let go, until it's shown again.
    var leaving: Task<Void, Never>?
    /// It has what only it knows: a message the agent hasn't taken yet, or
    /// one that failed to send.
    var unfinished: Bool { !pendingSends.isEmpty || sendError != nil }
    /// When this view of it was asked for, and whether its rows have shown
    /// since (DevLog's timings).
    @ObservationIgnored var askedAt: Date?
    @ObservationIgnored var shownSinceAsked = false
    /// When the agent's replies came, by block: those arriving while the
    /// conversation's watched (not loaded with it, or with earlier messages)
    /// are revealed as they appear (RevealsReply).
    @ObservationIgnored var arrived: [String: Date] = [:]
    /// Files fetched (pictures, mostly), up to 32 MB of them: one let go
    /// is fetched again if it's wanted.
    private let images: NSCache<NSString, NSData> = {
        let c = NSCache<NSString, NSData>()
        c.totalCostLimit = 32 << 20
        return c
    }()
    /// Pictures as the agent view's page takes them (data: URLs), made once
    /// per ref, off the main thread (AgentWebBridge).
    @ObservationIgnored private(set) var pageImages: [String: String] = [:]
    @ObservationIgnored private var pageImageBytes = 0

    /// Keeps a picture's data: URL, all of them let go past 64 MB.
    func keepPageImage(_ ref: String, _ url: String) {
        if pageImageBytes + url.utf8.count > 64 << 20 { pageImages = [:]; pageImageBytes = 0 }
        pageImages[ref] = url
        pageImageBytes += url.utf8.count
    }
    /// Pictures decoded, so a row made again (scrolled back to) shows its
    /// picture at once, at its size, not a placeholder that then grows.
    /// Up to 32 MB of them, by their decoded size.
    private let decoded: NSCache<NSString, PlatformImage> = {
        let c = NSCache<NSString, PlatformImage>()
        c.totalCostLimit = 32 << 20
        return c
    }()
    /// A picture as the page drew it (an SVG, which the viewer can't show):
    /// the ref to open it by.
    func keepDrawn(_ ref: String, _ png: Data) -> String {
        let drawn = "drawn:" + ref
        images.setObject(png as NSData, forKey: drawn as NSString, cost: png.count)
        return drawn
    }
    /// The rows you've opened (tool calls, groups, thinking, notes), by
    /// row: kept here, not in the rows, so a row made again (a lazy row
    /// scrolled away and back) stays open.
    public private(set) var opened: Set<String> = []

    func isOpen(_ id: String) -> Bool { opened.contains(id) }

    func setOpen(_ id: String, _ on: Bool) {
        if on { opened.insert(id) } else { opened.remove(id) }
    }

    /// A picture already decoded, if it has been.
    func decodedImage(_ ref: String) -> PlatformImage? { decoded.object(forKey: ref as NSString) }

    /// A picture, fetched and decoded once.
    func image(_ ref: String) async -> PlatformImage? {
        if let i = decodedImage(ref) { return i }
        guard let d = await file(ref), let i = PlatformImage(data: d) else { return nil }
        decoded.setObject(i, forKey: ref as NSString, cost: Self.decodedBytes(i, else: d.count))
        return i
    }

    /// Roughly what a picture takes decoded: four bytes a pixel.
    static func decodedBytes(_ i: PlatformImage, else fallback: Int) -> Int {
        #if canImport(UIKit)
        let px = i.size.width * i.scale * i.size.height * i.scale
        #else
        let px = i.representations.map { CGFloat($0.pixelsWide * $0.pixelsHigh) }.max() ?? 0
        #endif
        return px > 0 ? Int(px) * 4 : fallback
    }
    @ObservationIgnored private var imageWaiters: [String: [CheckedContinuation<Data?, Never>]] = [:]

    init(paneID: String, subagentID: String = "", shellID: String = "", model: AppModel) {
        self.paneID = paneID
        self.subagentID = subagentID
        self.shellID = shellID
        self.model = model
    }

    /// Its place in the model's sessions: the pane, and the subagent or
    /// shell if any.
    static func key(_ paneID: String, _ subagentID: String, _ shellID: String = "") -> String {
        if !shellID.isEmpty { return paneID + "$" + shellID }
        return subagentID.isEmpty ? paneID : paneID + "#" + subagentID
    }

    /// Most of a shell's output kept here.
    nonisolated static let shellKept = 256 << 10

    /// A shell's output so far, with what's new: a line redrawn (a carriage
    /// return, as progress bars do) keeps only its last.
    nonisolated static func appendOutput(_ old: String, _ new: String) -> String {
        var s = old + new
        if new.contains("\r") || old.hasSuffix("\r") {
            s = s.replacingOccurrences(of: "\r\n", with: "\n")
            // A line ending in one (still being redrawn) keeps it, so what
            // comes next replaces the line rather than joining it.
            let redrawing = s.hasSuffix("\r")
            s = s.split(separator: "\n", omittingEmptySubsequences: false)
                .map { line in line.split(separator: "\r", omittingEmptySubsequences: false).last { !$0.isEmpty }.map(String.init) ?? "" }
                .joined(separator: "\n")
            if redrawing { s += "\r" }
        }
        if s.utf8.count > shellKept {
            s = String(decoding: Array(s.utf8.suffix(shellKept)), as: UTF8.self)
            if let nl = s.firstIndex(of: "\n") { s = String(s[s.index(after: nl)...]) }
        }
        return s
    }

    /// The blocks as the conversation's rows (tool calls grouped), kept here
    /// so a view doesn't regroup them each time it renders.
    public private(set) var items: [AgentItem] = []

    private static func index(_ bs: [AgentBlock]) -> [String: Int] {
        Dictionary(bs.enumerated().map { ($1.id, $0) }, uniquingKeysWith: { first, _ in first })
    }

    func apply(_ v: Hammock_V1_AgentView) {
        if v.replace, let asked = askedAt, !shownSinceAsked {
            DevLog.agent("pane \(paneID): rows arrived after \(DevLog.since(asked)): \(v.blocks.count) blocks, \((try? v.serializedBytes() as [UInt8])?.count ?? 0) bytes, had \(blocks.count)")
        }
        // While Claude works the daemon sends its status line several times a
        // second. Every write to an observed property re-renders its readers
        // even when the value is the same, so only write what changed: the
        // transcript re-renders when blocks change, not on each tick.
        var bs = blocks
        var changed = false
        // Kept: rows already shown above a new snapshot's (coming back, or
        // reconnecting, sends the latest turns again).
        var keptAbove = false
        if v.replace {
            bs = v.blocks
            // Earlier messages asked for on a link that dropped never come: they can be asked for again.
            set(\.loadingOlder, false)
            if pastSession == nil, let first = v.blocks.first, let k = blockIndex[first.id], k > 0 {
                bs = Array(blocks[..<k]) + v.blocks
                keptAbove = true
            }
            changed = bs != blocks
            set(\.commands, v.commands)
            set(\.startCommands, Set(v.startCommands))
        } else if v.older {
            let earlier = v.blocks.filter { blockIndex[$0.id] == nil } // (asked for twice, they come twice)
            bs = earlier + bs
            changed = !earlier.isEmpty
            set(\.loadingOlder, false)
        } else {
            // An update: the blocks that changed and those new, found by
            // the index kept up as it goes rather than one made each time.
            for b in v.blocks {
                if let i = blockIndex[b.id] {
                    if bs[i] != b { bs[i] = b; changed = true }
                } else {
                    blockIndex[b.id] = bs.count
                    bs.append(b)
                    changed = true
                    if b.kind == .text { arrived[b.id] = .now }
                }
            }
        }
        if changed {
            blocks = bs
            if v.replace || v.older { blockIndex = Self.index(bs) }
            let grouped = AgentItem.group(bs)
            if grouped != items { items = grouped }
        }
        if (v.replace && !keptAbove) || v.older { set(\.hasMore, v.hasMore_p) }
        if v.replace, !heard { heard = true }
        if v.replace || !v.subagents.isEmpty { set(\.subagents, v.subagents) }
        if v.replace || !v.shells.isEmpty { set(\.shells, v.shells) }
        if v.replace || v.hasTasks { set(\.tasks, v.tasks.tasks) }
        if v.replace || v.hasLinks { set(\.links, v.links.links) }
        if !shellID.isEmpty {
            set(\.shellOutput, v.replace ? Self.appendOutput("", v.shellOutput) : Self.appendOutput(shellOutput, v.shellOutput))
            if v.hasShellProgress { set(\.shellProgress, v.shellProgress) } else if v.replace { set(\.shellProgress, nil) }
        }
        if !v.older {
            set(\.agentModel, v.model)
            set(\.agentEffort, v.effort)
            set(\.contextTokens, v.contextTokens)
            set(\.contextWindow, v.contextWindow)
            // A new prompt (or none): the last one's answer error isn't its.
            if v.prompt.promptID != prompt.promptID { answerError = nil }
            set(\.prompt, v.prompt)
            if working, !v.working, !pendingSends.isEmpty { dropUntaken() }
            set(\.working, v.working)
            set(\.bangOutput, v.bangOutput)
            set(\.status, v.status)
            // What's typed in its input box in the terminal (the message box
            // offers it; sending replaces it).
            if subagentID.isEmpty, pastSession == nil {
                set(\.draft, v.draft)
                set(\.suggestion, v.suggestion)
            }
            // What's in the message box on your other devices: with each
            // replace (rev 0 there: the daemon has none), else when it changed.
            if subagentID.isEmpty, shellID.isEmpty, pastSession == nil, v.replace || v.composerRev > 0 {
                set(\.sharedDraft, SharedDraft(text: v.composerDraft, rev: v.composerRev, writer: v.composerWriter))
            }
            set(\.error, v.error)
        }
        // A sent message shows as pending until a new message of yours
        // appears in the transcript. Not by exact text: one queued while
        // Claude works arrives reworded (spacing, image references).
        if !pendingSends.isEmpty, v.older {
            seenUserIDs.formUnion(blocks.filter(Self.sentByYou).map(\.id)) // history paged in, not new
        } else if !pendingSends.isEmpty {
            for b in blocks where Self.sentByYou(b) && !seenUserIDs.contains(b.id) {
                seenUserIDs.insert(b.id)
                // A "!" command is recorded as the Bash run it is, not a message.
                let n = b.kind == .user ? Self.squashed(b.text) : "!" + Self.squashed(b.input)
                if let i = pendingSends.firstIndex(where: { let p = Self.squashed($0.text); return n.contains(p) || p.contains(n) }) {
                    pendingSends.remove(at: i)
                } else if !pendingSends.isEmpty {
                    pendingSends.removeFirst()
                }
                if pendingSends.isEmpty { break }
            }
        }
    }

    private func set<T: Equatable>(_ key: ReferenceWritableKeyPath<AgentSession, T>, _ value: T) {
        if self[keyPath: key] != value { self[keyPath: key] = value }
    }

    /// Switches the agent's model (Claude's /model, with an alias such as
    /// "opus" or "sonnet[1m]").
    public func switchModel(to alias: String) {
        runCommand("/model " + alias)
    }

    /// Sets Claude's effort level (/effort, with "low" to "max"): it shows
    /// from the next reply.
    public func switchEffort(to level: String) {
        runCommand("/effort " + level)
    }

    /// Pages in older turns.
    public func loadOlder() {
        guard hasMore, !loadingOlder, let first = blocks.first, model?.connection != nil else { return }
        loadingOlder = true
        if let past = pastSession {
            // A past session (the finder's preview): read, not watched.
            Task {
                let r = try? await model?.connection?.call { $0.readSession = .with { $0.harness = past.harness; $0.id = past.id; $0.beforeBlockID = first.id } }
                if let v = r?.agentView { apply(v) } else { loadingOlder = false }
            }
            return
        }
        model?.connection?.send { $0.watchAgent = .with { $0.paneID = self.paneID; $0.subagentID = self.subagentID; $0.shellID = self.shellID; $0.watch = true; $0.beforeBlockID = first.id } }
    }

    /// Picks option n (1-based) of the prompt on screen; with text, types it
    /// into that option (the "other" option); with notes, sends them with
    /// the pick (a question with previews: AgentPrompt.notes).
    public func answer(option: Int, text: String = "", notes: String = "") async {
        await answer { $0.option = Int32(option); $0.text = text; $0.notes = notes }
    }

    /// Multi-select: tick exactly these options (1-based), and the "other"
    /// option with text typed into it if there's any, then move on.
    public func answer(ticking options: [Int], text: String = "") async {
        await answer { $0.toggles = options.map(Int32.init); $0.text = text }
    }

    private func answer(_ build: @escaping (inout Hammock_V1_AgentAnswer) -> Void) async {
        guard let conn = model?.connection else { return }
        let seen = prompt.options
        let promptID = prompt.promptID
        answering = true
        answerError = nil
        defer { answering = false }
        do {
            _ = try await conn.call {
                $0.agentAnswer = .with {
                    $0.paneID = self.paneID
                    $0.optionsSeen = seen
                    $0.promptID = promptID // only into the prompt shown
                    build(&$0)
                }
            }
        } catch {
            answerError = error.localizedDescription
        }
    }

    /// Sends a message (with images, attached by path), queued by the agent
    /// if it's working. Inline: text has a mark (U+FFFC) where each
    /// attachment goes. local: the attachments as the composer has them, to
    /// show the message with until the transcript does. False if it didn't
    /// go (not connected): the caller gives the text back.
    @discardableResult
    func send(_ text: String, attachments: [(name: String, data: Data, path: String?)], inline: Bool = false, local: [BubbleAttachment] = [], pending: Bool = true) async -> Bool {
        sendError = nil
        // Not connected yet (a phone still dialling has a connection, not a
        // link): say so at once, rather than waiting on a call that may never go.
        guard let conn = model?.connection, model?.connected == true else {
            sendError = "Not connected. Your message wasn't sent."
            return false
        }
        let p = PendingSend(text: ComposerDoc(text: text).plain.trimmingCharacters(in: .whitespacesAndNewlines),
                            rich: inline && !local.isEmpty ? text.trimmingCharacters(in: .whitespacesAndNewlines) : "",
                            attachments: local)
        if pending {
            if pendingSends.isEmpty { seenUserIDs = Set(blocks.filter(Self.sentByYou).map(\.id)) }
            if !p.text.isEmpty || !p.attachments.isEmpty { pendingSends.append(p) }
        }
        do {
            _ = try await conn.call {
                $0.agentSend = .with {
                    $0.paneID = self.paneID
                    $0.text = text
                    $0.inline = inline
                    $0.attachments = attachments.map { a in
                        if let path = a.path { return .with { $0.name = a.name; $0.path = path } }
                        let (name, data) = claudeReadable(a.name, a.data)
                        return .with { $0.name = name; $0.data = data }
                    }
                }
            }
        } catch {
            pendingSends.removeAll { $0.id == p.id }
            sendError = error.localizedDescription
            return false
        }
        return true
    }

    /// Runs one of the agent's commands for a control (the model menu,
    /// the context gauge's Compact and Clear), not as a message: if it
    /// can't go, a toast says so, and the message box's failed-send notice
    /// (whose Retry would send what's typed there) is left alone.
    public func runCommand(_ command: String) {
        Task {
            guard let conn = model?.connection, model?.connected == true else {
                model?.showToast("Not connected: \(command) didn't run.")
                return
            }
            do {
                _ = try await conn.call { $0.agentSend = .with { $0.paneID = self.paneID; $0.text = command } }
            } catch {
                model?.showToast("\(command) didn't run: \(error.localizedDescription)")
            }
        }
    }

    /// Sends text as typed, with nothing attached.
    @discardableResult
    public func send(_ text: String, pending: Bool = true) async -> Bool {
        await send(text, attachments: [], pending: pending)
    }

    /// The "!" command waiting that's running: the first (they run in turn).
    var runningBang: UUID? { pendingSends.first(where: \.isBang)?.id }

    /// Done working, with messages it never took (a "!" command stopped
    /// in the terminal, messages Esc took back into its input box): they
    /// aren't coming. A moment later, in case one's on its way still. Not
    /// while a "!" command is still printing: it isn't a turn, so Claude
    /// isn't working, and what was sent after it is waiting for it.
    private func dropUntaken() {
        let ids = Set(pendingSends.map(\.id))
        Task { [weak self] in
            try? await Task.sleep(for: .seconds(3))
            guard let self, !self.working, self.bangOutput.isEmpty else { return }
            self.pendingSends.removeAll { ids.contains($0.id) }
        }
    }

    /// A block that's something you sent: a message, or a "!" command,
    /// which is a Bash run that's a turn of its own (Claude's own runs are
    /// in the turn of the message they answer).
    private static func sentByYou(_ b: AgentBlock) -> Bool {
        b.kind == .user || (b.kind == .tool && b.tool == "Bash" && b.turnID == b.id)
    }

    /// Files for an "@" mention typed in the composer: the pane's Group's
    /// (the daemon's quick open list, best match first), each named as the
    /// agent would (relative to its folder when it's in there).
    func mentionFiles(_ query: String, limit: Int = 8) async -> [String] {
        guard let conn = model?.connection,
              let r = try? await conn.call({ $0.listFiles = .with { $0.paneID = self.paneID; $0.query = query; $0.limit = UInt32(limit) } })
        else { return [] }
        let cwd = model?.panes[paneID]?.cwd ?? ""
        return r.fileList.paths.map { ComposerSuggestion.path($0, folder: r.fileList.folder, cwd: cwd) }
    }

    /// What you've sent in the conversation, oldest first: your messages,
    /// and "!" commands as you typed them (the composer's history).
    var sentMessages: [String] {
        blocks.compactMap { b in
            if b.kind == .user { return b.hasFrom ? nil : b.text }
            return Self.sentByYou(b) ? "!" + b.input : nil
        }
    }

    private static func squashed(_ s: String) -> String {
        s.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    }

    /// Whether messages sent while it works can be sent now: Claude Code
    /// holds them until its turn ends, and its Ctrl+Enter sends them at once.
    public var canSendNow: Bool {
        let h = model?.panes[paneID]?.agent.harness ?? ""
        return subagentID.isEmpty && pastSession == nil && (h.isEmpty || h == "claude")
    }

    /// Tells your other devices what's in this pane's message box (writer:
    /// the box, so it knows its own when it comes back). False: it didn't
    /// go (not connected).
    @discardableResult
    func shareDraft(_ text: String, writer: String) -> Bool {
        guard subagentID.isEmpty, shellID.isEmpty, pastSession == nil, let conn = model?.connection, model?.connected == true else { return false }
        conn.send { $0.setComposerDraft = .with { $0.paneID = self.paneID; $0.text = text; $0.writer = writer } }
        return true
    }

    /// Sends the messages Claude Code is holding now, not when its turn ends
    /// (Ctrl+Enter in its terminal).
    public func sendNow() {
        guard let conn = model?.connection else { return }
        Task {
            do {
                _ = try await conn.call { $0.agentSend = .with { $0.paneID = self.paneID; $0.sendNow = true } }
            } catch {
                sendError = error.localizedDescription
            }
        }
    }

    /// Stops the agent (Esc).
    public func interrupt() { model?.send(paneID, Data([0x1B])) }

    /// An image or a referenced file, fetched once and cached.
    public func file(_ ref: String) async -> Data? {
        // On the web: fetched when you asked for it (AgentWebView), never here.
        if ref.hasPrefix(WebPictures.prefix) { return WebPictures.shared.picture(ref) }
        if let d = images.object(forKey: ref as NSString) { return d as Data }
        if imageWaiters[ref] != nil {
            return await withCheckedContinuation { imageWaiters[ref, default: []].append($0) }
        }
        imageWaiters[ref] = []
        var data: Data?
        if let conn = model?.connection, let r = try? await conn.call({ $0.readAgentFile = .with { $0.paneID = self.paneID; $0.subagentID = self.subagentID; $0.shellID = self.shellID; $0.ref = ref } }) {
            data = r.agentFile.data
            images.setObject(r.agentFile.data as NSData, forKey: ref as NSString, cost: r.agentFile.data.count)
        }
        for w in imageWaiters.removeValue(forKey: ref) ?? [] { w.resume(returning: data) }
        return data
    }
}

extension AppModel {
    /// Returns the pane's agent session (or one of its subagents' or
    /// background shells'), watching on first use.
    public func acquireAgent(_ paneID: String, subagent: String = "", shell: String = "") -> AgentSession {
        let key = AgentSession.key(paneID, subagent, shell)
        let s = agentSessions[key] ?? AgentSession(paneID: paneID, subagentID: subagent, shellID: shell, model: self)
        agentSessions[key] = s
        s.refs += 1
        s.leaving?.cancel()
        s.leaving = nil
        if s.refs == 1 {
            s.askedAt = .now
            s.shownSinceAsked = false
            DevLog.agent("pane \(paneID): asked (\(s.blocks.isEmpty ? "new" : "kept, \(s.blocks.count) blocks"), \(connection == nil ? "not connected" : "connected"))")
            connection?.send { $0.watchAgent = .with { $0.paneID = paneID; $0.subagentID = subagent; $0.shellID = shell; $0.watch = true } }
        }
        return s
    }

    public func releaseAgent(_ paneID: String, subagent: String = "", shell: String = "") {
        let key = AgentSession.key(paneID, subagent, shell)
        guard let s = agentSessions[key] else { return }
        s.refs -= 1
        guard s.refs <= 0 else { return }
        // Kept a while: switching back to the agent view (from the terminal,
        // another tab) shows it at once, without fetching it all again. Longer
        // while it has something unfinished, unless its pane has closed.
        s.leaving?.cancel()
        s.leaving = Task { @MainActor [weak self, weak s] in
            repeat {
                do { try await Task.sleep(for: Self.agentKept) } catch { return }
            } while s?.unfinished == true && self?.panes.unobserved(paneID) != nil
            guard let self, let s, s.refs <= 0, self.agentSessions[key] === s else { return }
            self.agentSessions[key] = nil
            AgentWebPool.shared.forget(s)
            self.connection?.send { $0.watchAgent = .with { $0.paneID = paneID; $0.subagentID = subagent; $0.shellID = shell; $0.watch = false } }
        }
    }

    /// How long a conversation no longer shown is kept.
    static var agentKept: Duration = .seconds(120)

    /// Whether a pane runs an agent the agent view understands.
    public func supportsAgentView(_ pane: Pane) -> Bool {
        pane.hasAgent && AgentCatalog.hasAgentView(pane.agent.harness) && pane.agent.state != .exited
    }

    func rewatchAgents() {
        for s in agentSessions.values {
            DevLog.agent("pane \(s.paneID): asked again on reconnecting")
            s.askedAt = .now
            s.shownSinceAsked = false
            connection?.send { $0.watchAgent = .with { $0.paneID = s.paneID; $0.subagentID = s.subagentID; $0.shellID = s.shellID; $0.watch = true } }
        }
    }
}

/// Claude reads PNG, JPEG, GIF and WebP: anything else that's an image (a
/// phone's HEIC photo, say) goes as JPEG.
func claudeReadable(_ name: String, _ data: Data) -> (String, Data) {
    let magic = [UInt8](data.prefix(12))
    let png = magic.starts(with: [0x89, 0x50, 0x4E, 0x47]), jpeg = magic.starts(with: [0xFF, 0xD8, 0xFF])
    let gif = magic.starts(with: [0x47, 0x49, 0x46]), webp = magic.count == 12 && magic[8...11] == [0x57, 0x45, 0x42, 0x50]
    if png || jpeg || gif || webp { return (name, data) }
    guard let image = PlatformImage(data: data) else { return (name, data) }
    #if canImport(UIKit)
    guard let jpg = image.jpegData(compressionQuality: 0.85) else { return (name, data) }
    #else
    guard let tiff = image.tiffRepresentation, let rep = NSBitmapImageRep(data: tiff),
          let jpg = rep.representation(using: .jpeg, properties: [.compressionFactor: 0.85]) else { return (name, data) }
    #endif
    return ((name as NSString).deletingPathExtension + ".jpg", jpg)
}

/// A message sent from here, until the transcript shows it.
public struct PendingSend: Identifiable {
    public let id = UUID()
    /// As the transcript will show it (no chips), to know it there by.
    public let text: String
    /// With its chips' marks (none: "").
    let rich: String
    let attachments: [BubbleAttachment]

    /// A "!" command (an agent's shell mode), as the Bash run it's shown as
    /// once the transcript has it, still running. Nil: a message.
    static let runPrefix = "pending-run-"

    func bangRun(output: String = "") -> AgentBlock? {
        guard attachments.isEmpty, text.hasPrefix("!") else { return nil }
        let cmd = text.dropFirst().trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cmd.isEmpty else { return nil }
        return .with {
            $0.id = Self.runPrefix + id.uuidString
            $0.kind = .tool
            $0.tool = "Bash"
            $0.input = cmd
            $0.title = "Ran `" + (cmd.split(separator: "\n").first.map(String.init) ?? cmd) + "`"
            $0.output = output
            $0.pending = true
        }
    }

    var isBang: Bool { bangRun() != nil }
}

/// A view's hold on an agent session (AppModel.acquireAgent): released when
/// it's let go, so a view keeps its session for as long as its state lives,
/// whatever order SwiftUI says it appeared and disappeared in.
@MainActor
public final class AgentLease {
    public let session: AgentSession
    private let model: AppModel
    private let paneID, subagent, shell: String

    public init(_ model: AppModel, _ paneID: String, subagent: String = "", shell: String = "") {
        self.model = model
        self.paneID = paneID
        self.subagent = subagent
        self.shell = shell
        session = model.acquireAgent(paneID, subagent: subagent, shell: shell)
    }

    deinit {
        let (model, paneID, subagent, shell) = (model, paneID, subagent, shell)
        Task { @MainActor in model.releaseAgent(paneID, subagent: subagent, shell: shell) }
    }
}

/// A pane's message box as the daemon has it from your devices: rev counts
/// its changes (0: it has none), writer is the box it was typed in.
public struct SharedDraft: Equatable, Sendable {
    public var text = ""
    public var rev: Int64 = 0
    public var writer = ""
}
