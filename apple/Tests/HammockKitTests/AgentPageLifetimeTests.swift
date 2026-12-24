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
#endif
