#if os(macOS)
import AppKit
import SwiftUI
import Testing
import WebKit
@testable import HammockKit

/// A conversation no longer shown is kept a while, then let go.
@MainActor
@Suite(.serialized) struct AgentSessionLifetimeTests {
    private func model() -> AppModel {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        m.apply(.with { $0.full = true; $0.panes = [.with { $0.id = "pn_a"; $0.tabID = "tb_a" }] })
        return m
    }

    private func brieflyKept(_ body: () async throws -> Void) async rethrows {
        let kept = AppModel.agentKept
        AppModel.agentKept = .milliseconds(20)
        defer { AppModel.agentKept = kept }
        try await body()
    }

    @Test func goesOnceItsWaitIsUp() async throws {
        try await brieflyKept {
            let m = model(), s = m.acquireAgent("pn_a")
            m.releaseAgent("pn_a")
            await (try #require(s.leaving)).value
            #expect(m.agentSessions.isEmpty)
        }
    }

    @Test func shownAgainStopsTheWait() throws {
        let m = model(), s = m.acquireAgent("pn_a")
        m.releaseAgent("pn_a")
        let wait = try #require(s.leaving)
        #expect(m.acquireAgent("pn_a") === s)
        #expect(wait.isCancelled && s.leaving == nil)
    }

    @Test func staysWhileAMessageIsUnsent() async throws {
        try await brieflyKept {
            let m = model(), s = m.acquireAgent("pn_a")
            s.sendError = "Not connected."
            m.releaseAgent("pn_a")
            let wait = try #require(s.leaving)
            try await Task.sleep(for: .milliseconds(200))
            #expect(m.agentSessions.values.contains { $0 === s })
            s.sendError = nil
            await wait.value
            #expect(m.agentSessions.isEmpty)
        }
    }
}

/// A conversation's page is let go once the pool no longer keeps it, with
/// its WebKit process, and a conversation not shown holds no session.
@MainActor
struct AgentPageLifetimeTests {
    private final class Weak { weak var page: WKWebView? }

    private func page(in v: NSView) -> AgentPageView? {
        (v as? AgentPageSlot)?.subviews.lazy.compactMap { $0 as? AgentPageView }.first ?? v.subviews.lazy.compactMap(page).first
    }

    private func turn(_ seconds: Double = 0.05) async { try? await Task.sleep(for: .seconds(seconds)) }

    @Test func pagesThePoolDropsAreFreed() async throws {
        let model = AppModel(socketPath: "/nonexistent", clientKind: "test")
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 600, height: 400), styleMask: [.borderless], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        let host = NSHostingView(rootView: AnyView(EmptyView()))
        window.contentView = host
        var shown: [Weak] = []
        for i in 0..<(AgentWebPool.keep + 6) {
            host.rootView = AnyView(AgentConversationView(model: model, paneID: "pn_life\(i)", onOpenFile: { _ in }).id(i))
            host.layoutSubtreeIfNeeded()
            for _ in 0..<100 where page(in: host) == nil {
                await turn()
                host.layoutSubtreeIfNeeded()
            }
            let w = Weak()
            let found = try #require(page(in: host) as AgentPageView?)
            w.page = found
            shown.append(w)
        }
        host.rootView = AnyView(EmptyView())
        host.layoutSubtreeIfNeeded()
        for _ in 0..<400 where shown.filter({ $0.page != nil }).count > AgentWebPool.keep || model.agentSessions.values.contains(where: { $0.refs > 0 }) { await turn() }
        #expect(shown.filter { $0.page != nil }.count <= AgentWebPool.keep)
        #expect(model.agentSessions.values.filter { $0.refs > 0 }.isEmpty) // nothing holds one, so the daemon stops sending them
    }
}

/// Back in a conversation whose page was let go, you're where you were in it.
@MainActor
@Suite(.serialized) struct AgentPagePlaceTests {
    private let pool = AgentWebPool.shared
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 600, height: 400), styleMask: [.borderless], backing: .buffered, defer: true)
    private let model = AppModel(socketPath: "/nonexistent", clientKind: "test")
    private let key = "pn_place\(UUID().uuidString)|"

    init() {
        window.isReleasedWhenClosed = false
        AgentWebBridge.pageFile = URL(filePath: #filePath).deletingLastPathComponent().appending(path: "../../Resources/agent.html").standardizedFileURL
    }

    private func turns(_ r: Range<Int>, more: Bool = false, older: Bool = false) -> Hammock_V1_AgentView {
        .with {
            $0.replace = !older
            $0.older = older
            $0.hasMore_p = more
            $0.blocks = r.map { i in .with { $0.id = "b\(i)"; $0.kind = .text; $0.text = "Message \(i)\n\nand more of it." } }
        }
    }

    /// Its page, made for a session of its own, once it has the turns.
    private func open(_ v: Hammock_V1_AgentView, rows: Int? = nil) async throws -> AgentWebBridge {
        let s = AgentSession(paneID: "pn_place", model: model), b = AgentWebBridge()
        pool.adopt(b, as: key)
        let slot = AgentPageSlot(bridge: b)
        slot.frame = NSRect(x: 0, y: 0, width: 600, height: 400)
        window.contentView?.addSubview(slot)
        s.apply(v)
        b.attach(s)
        try await until(b, "document.querySelectorAll('#rows .row').length >= \(rows ?? v.blocks.count)")
        return b
    }

    private func letGo(_ b: AgentWebBridge) throws {
        b.webView.superview?.removeFromSuperview()
        pool.forget(try #require(b.session))
    }

    private func eval(_ b: AgentWebBridge, _ js: String) async -> Any? { try? await b.webView.evaluateJavaScript(js) }

    private func until(_ b: AgentWebBridge, _ js: String) async throws {
        for _ in 0..<500 {
            if await eval(b, js) as? Bool == true { return }
            try await Task.sleep(for: .milliseconds(20))
        }
        Issue.record("never: \(js); top \(await eval(b, "document.scrollingElement.scrollTop") ?? "?")")
    }

    private static let atEnd = "document.scrollingElement.scrollHeight - document.scrollingElement.clientHeight - document.scrollingElement.scrollTop < 2"
    private func top(_ id: String, _ y: Int) -> String {
        "Math.abs((document.querySelector('[data-id=\"\(id)\"]')?.getBoundingClientRect().top ?? 1e6) - (\(y))) < 2"
    }

    /// Reading at row id, some way into it.
    private func read(_ b: AgentWebBridge, at id: String) async throws {
        b.debug("show", id)
        try await until(b, top(id, 0))
        _ = await eval(b, "document.scrollingElement.scrollTop += 12; hammock.setFront(false)")
        for _ in 0..<200 where pool.place(in: b)?["id"] as? String != id { try await Task.sleep(for: .milliseconds(20)) }
        try #require(pool.place(in: b)?["id"] as? String == id)
    }

    @Test func comesBackToTheRowYouWereAt() async throws {
        let b = try await open(turns(0..<40))
        try await until(b, Self.atEnd)
        try await read(b, at: "b10")
        try letGo(b)
        let again = try await open(turns(0..<44)) // more has come since
        try await until(again, top("b10", -12))
        try letGo(again)
    }

    @Test func loadsEarlierMessagesToGetThere() async throws {
        let b = try await open(turns(0..<60))
        try await read(b, at: "b10")
        try letGo(b)
        let again = try await open(turns(40..<60, more: true))
        try await until(again, Self.atEnd)
        let s = try #require(again.session)
        s.apply(turns(20..<40, more: true, older: true))
        s.apply(turns(0..<20, older: true))
        try await until(again, top("b10", -12))
        try letGo(again)
    }

    /// Turns where every tenth is a message of yours.
    private func yours(_ r: Range<Int>, more: Bool = false, older: Bool = false) -> Hammock_V1_AgentView {
        var v = turns(r, more: more, older: older)
        for i in v.blocks.indices where v.blocks[i].id.hasSuffix("0") { v.blocks[i].kind = .user }
        return v
    }

    /// The window isn't on screen, so it draws no frames and its timers are slow: a glide needs neither.
    private func glideAtOnce(_ b: AgentWebBridge) async {
        _ = await eval(b, "window.requestAnimationFrame = (f) => queueMicrotask(() => f(performance.now() + 1e6)); 0")
    }

    /// Previous and Next Prompt go on from where you came back to, through
    /// earlier messages that were loaded to get there and more loaded since.
    @Test(arguments: [false, true]) func goesBetweenYourMessagesFromThere(reduceMotion: Bool) async throws {
        let b = try await open(yours(0..<60))
        try await read(b, at: "b35")
        try letGo(b)
        let again = try await open(yours(40..<60, more: true))
        let s = try #require(again.session)
        s.apply(yours(20..<40, more: true, older: true))
        try await until(again, top("b35", -12))
        await glideAtOnce(again)
        _ = await eval(again, "window.matchMedia = () => ({ matches: \(reduceMotion) }); 0") // whatever this Mac's setting
        again.go(to: .previous)
        try await until(again, top("b30", 12))
        // It stays: the place it came back to doesn't take it back.
        try await Task.sleep(for: .milliseconds(400))
        try await until(again, top("b30", 12))
        again.go(to: .previous)
        try await until(again, top("b20", 12))
        again.go(to: .previous)
        s.apply(yours(0..<20, older: true))
        try await until(again, top("b10", 12))
        again.go(to: .next)
        try await until(again, top("b20", 12))
        try letGo(again)
    }

    /// The first of them, with Show earlier messages above it gone, moves nothing you're reading.
    @Test func earlierMessagesLeaveYouWhereYouAre() async throws {
        let b = try await open(yours(20..<60, more: true))
        try await until(b, Self.atEnd)
        await glideAtOnce(b)
        for id in ["b50", "b40", "b30", "b20"] {
            b.go(to: .previous)
            try await until(b, top(id, 12))
        }
        try #require(b.session).apply(yours(0..<20, older: true))
        try await until(b, "!!document.querySelector('[data-id=\"b0\"]')")
        #expect(await eval(b, top("b20", 12)) as? Bool == true)
        b.go(to: .previous)
        try await until(b, top("b10", 12))
        try letGo(b)
    }

    /// A run of tools shows by its first, which depends on where what's loaded begins.
    @Test func findsARunThatBeginsEarlierNow() async throws {
        func view(from first: Int) -> Hammock_V1_AgentView {
            var v = turns(0..<40)
            for i in first..<16 { v.blocks[i].kind = .tool; v.blocks[i].tool = "Bash" }
            return v
        }
        let b = try await open(view(from: 14), rows: 39)
        try await read(b, at: "g:b14")
        try letGo(b)
        let again = try await open(view(from: 12), rows: 37)
        try await until(again, top("g:b12", -12))
        try letGo(again)
    }

    @Test func followingTheEndIsStillAtTheEnd() async throws {
        let b = try await open(turns(0..<40))
        try await until(b, Self.atEnd)
        for _ in 0..<200 where pool.place(in: b) == nil { try await Task.sleep(for: .milliseconds(20)) }
        try letGo(b)
        let again = try await open(turns(0..<44))
        try await until(again, Self.atEnd)
        try await Task.sleep(for: .milliseconds(400))
        try await until(again, Self.atEnd)
        try letGo(again)
    }
}
#endif
