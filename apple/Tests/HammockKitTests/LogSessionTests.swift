import Foundation
import Testing
@testable import HammockKit

@MainActor
@Suite(.serialized) struct LogSessionTests {
    private func entries(_ seqs: ClosedRange<Int64>) -> [LogEntry] {
        seqs.map { seq in .with { $0.seq = .init(seq) } }
    }

    /// Older entries asked for before the filter changed don't come: they can
    /// be asked for again. A page that comes twice is shown once.
    @Test func olderEntriesCanBeAskedForAgain() async throws {
        let m = try await QuietMac().connected()
        defer { m.stop() }
        let s = LogSession(paneID: "p", model: m)
        s.apply(.with { $0.replace = true; $0.hasMore_p = true; $0.entries = entries(5...6) })
        s.loadOlder()
        #expect(s.loadingOlder)
        s.setLevels([.error])
        s.apply(.with { $0.older = true; $0.entries = entries(3...4) }) // the old filter's
        s.apply(.with { $0.replace = true; $0.hasMore_p = true; $0.filter = s.filter; $0.entries = entries(5...6) })
        #expect(!s.loadingOlder)
        #expect(s.entries.map(\.seq) == [5, 6])
        let older = Hammock_V1_LogView.with { $0.older = true; $0.filter = s.filter; $0.entries = entries(3...4) }
        s.apply(older)
        s.apply(older)
        #expect(s.entries.map(\.seq) == [3, 4, 5, 6])
    }
}
