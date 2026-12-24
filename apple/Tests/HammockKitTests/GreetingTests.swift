import Foundation
import Testing
@testable import HammockKit

/// What the daemon sends while a new connection's greeting is still being
/// taken in (its state is here, Groups' pictures are on their way) counts:
/// it's newer than that state.
@MainActor
@Suite(.serialized) struct GreetingTests {
    /// A daemon with one Group, whose picture it sends only once told to.
    private final class Mac: DaemonStandIn, @unchecked Sendable {
        private let lock = NSLock()
        private var sendPicture: (@Sendable () -> Void)?

        func receive(_ msg: ClientMessage, reply: @escaping @Sendable (ServerMessage) -> Void) {
            let id = msg.id
            switch msg.msg {
            case .hello:
                reply(.with { $0.replyTo = id; $0.helloReply = .init() })
            case .subscribe:
                reply(.with { $0.replyTo = id; $0.state = Self.state(.working, full: true) })
                reply(.with { $0.state = Self.state(.idle, full: false) })
            case .readGroupIcon:
                lock.withLock { sendPicture = { reply(.with { $0.replyTo = id; $0.groupIcon = .init() }) } }
            default: break
            }
        }

        var askedForPicture: Bool { lock.withLock { sendPicture != nil } }
        func answer() { lock.withLock { sendPicture }?() }

        static func state(_ agent: Hammock_V1_AgentState, full: Bool) -> Hammock_V1_StateUpdate {
            .with {
                $0.full = full
                if full {
                    $0.groups = [.with { $0.id = "gp"; $0.name = "A"; $0.iconImage = "hash"; $0.tabIds = ["tb"] }]
                    $0.tabs = [.with { $0.id = "tb"; $0.groupID = "gp" }]
                }
                $0.panes = [.with { $0.id = "pn"; $0.tabID = "tb"; $0.agent = .with { $0.state = agent } }]
            }
        }
    }

    private func wait(_ what: () -> Bool) async {
        for _ in 0 ..< 500 where !what() { try? await Task.sleep(for: .milliseconds(10)) }
    }

    @Test func aChangeDuringTheGreetingWins() async {
        let mac = Mac()
        let m = AppModel(standIn: mac, clientKind: "test")
        defer { m.stop() }
        m.start()
        await wait { mac.askedForPicture }
        // Time for the change to reach the main thread, were it let through.
        try? await Task.sleep(for: .milliseconds(50))
        mac.answer()
        await wait { m.connected && m.panes["pn"]?.agent.state == .idle }
        #expect(m.connected)
        #expect(m.panes["pn"]?.agent.state == .idle)
    }

    @Test func stoppingEndsASignInsWait() async {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        let waiting = Task { await m.nextChallenge() }
        while m.challengeWaiters.isEmpty { await Task.yield() }
        m.stop()
        #expect(await waiting.value.isEmpty)
    }

    @Test func aHeldInboxKeepsWhatCameAfter() {
        let inbox = AppModel.Inbox()
        let msg = { (id: UInt64) in ServerMessage.with { $0.replyTo = id } }
        #expect(inbox.add(msg(1)))
        inbox.hold()
        #expect(!inbox.add(msg(2)))
        #expect(inbox.take().batch.map(\.replyTo) == [1])
        #expect(!inbox.add(msg(3)))
        #expect(inbox.release())
        #expect(inbox.take().batch.map(\.replyTo) == [2, 3])
        // Nothing waited: nobody to ask.
        inbox.hold()
        #expect(!inbox.release())
        #expect(inbox.add(msg(4)))
    }
}
