import Foundation
import Testing
@testable import HammockKit

/// A sign-in left waiting for a dropped connection's challenge gives up when
/// the next connection starts, so it can't take that connection's challenge
/// and leave the new sign-in waiting forever.
@MainActor
@Suite(.serialized) struct ChallengeWaitTests {
    @Test func startWakesAStaleChallengeWait() async {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        defer { m.stop() }
        let stale = Task { await m.nextChallenge() }
        while m.challengeWaiters.isEmpty { await Task.yield() }
        m.start()
        #expect(await stale.value.isEmpty)
        #expect(m.challengeWaiters.isEmpty)
    }
}
