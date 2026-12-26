import Foundation
@testable import HammockKit
import Testing

/// What the Mac is told of an iPhone's screen, on every connection.
@MainActor struct OnScreenTests {
    private final class Mac: DaemonStandIn, @unchecked Sendable {
        private let lock = NSLock()
        private var told: [Hammock_V1_Presence] = []

        func receive(_ msg: ClientMessage, reply: @escaping @Sendable (ServerMessage) -> Void) {
            switch msg.msg {
            case .hello: reply(.with { $0.replyTo = msg.id; $0.helloReply = .init() })
            case .subscribe: reply(.with { $0.replyTo = msg.id; $0.state = .with { $0.full = true } })
            case .presence(let p): lock.withLock { told.append(p) }
            default: break
            }
        }

        /// The `n`th told: its panes, the one in front last, and that it never says `foreground`.
        func panes(_ n: Int) async -> [String]? {
            for _ in 0 ..< 500 where lock.withLock({ told.count }) <= n { try? await Task.sleep(for: .milliseconds(10)) }
            return lock.withLock {
                guard told.indices.contains(n) else { return nil }
                let p = told[n]
                #expect(!p.foreground)
                #expect(p.onScreen == !p.visiblePaneIds.isEmpty)
                #expect(p.focusedPaneID == p.visiblePaneIds.last ?? "")
                return p.visiblePaneIds
            }
        }
    }

    @Test func followsTheScreen() async {
        let mac = Mac()
        let m = AppModel(standIn: mac, clientKind: "ios")
        defer { m.stop() }
        let first = UUID(), second = UUID()
        m.setOnScreen("p1", by: first) // before it's connected
        m.start()
        #expect(await mac.panes(0) == ["p1"])

        // The next screen comes before the last one's gone.
        m.setOnScreen("p2", by: second)
        #expect(await mac.panes(1) == ["p1", "p2"])
        m.setOnScreen(nil, by: first)
        #expect(await mac.panes(2) == ["p2"])

        m.dropLink()
        #expect(await mac.panes(3) == ["p2"])
        for _ in 0 ..< 500 where !m.connected { try? await Task.sleep(for: .milliseconds(10)) }

        // The app left the screen; left with the link down, that's still said.
        m.setOnScreen(nil, by: second)
        #expect(await mac.panes(4) == [])
        m.dropLink()
        #expect(await mac.panes(5) == [])
    }
}
