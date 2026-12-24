import Foundation
@testable import HammockKit

/// A daemon that lets a client connect, and answers little else.
final class QuietMac: DaemonStandIn, @unchecked Sendable {
    /// Its panes are on a computer that's offline.
    var offline = false

    func receive(_ msg: ClientMessage, reply: @escaping @Sendable (ServerMessage) -> Void) {
        switch msg.msg {
        case .hello: reply(.with { $0.replyTo = msg.id; $0.helloReply = .init() })
        case .subscribe: reply(.with { $0.replyTo = msg.id; $0.state = .with { $0.full = true } })
        case .attachPane where offline: reply(.with { $0.replyTo = msg.id; $0.error = .with { $0.message = "Studio is offline" } })
        default: break
        }
    }

    /// A model connected to it. `stop` it when done.
    @MainActor func connected() async throws -> AppModel {
        let m = AppModel(standIn: self, clientKind: "test")
        m.start()
        for _ in 0 ..< 500 where !m.connected { try await Task.sleep(for: .milliseconds(10)) }
        return m
    }
}
