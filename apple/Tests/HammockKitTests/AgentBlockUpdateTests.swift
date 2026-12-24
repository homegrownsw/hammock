import XCTest
@testable import HammockKit

/// A view's blocks as snapshots, earlier pages and updates arrive: an
/// update changes the block with its id wherever it is, or adds one.
@MainActor
final class AgentBlockUpdateTests: XCTestCase {
    private func block(_ id: String, _ text: String, _ kind: Hammock_V1_AgentBlock.Kind = .text) -> AgentBlock {
        .with { $0.id = id; $0.kind = kind; $0.text = text }
    }

    private func texts(_ s: AgentSession) -> [String] { s.blocks.map { "\($0.id)=\($0.text)" } }

    func testUpdatesFindTheirBlockAfterSnapshotsAndEarlierPages() {
        let s = AgentSession(paneID: "p1", model: AppModel(socketPath: "/nonexistent", clientKind: "test"))
        s.apply(.with { $0.replace = true; $0.blocks = [block("c", "c"), block("d", "d")] })
        s.apply(.with { $0.older = true; $0.blocks = [block("a", "a"), block("b", "b")] })
        s.apply(.with { $0.blocks = [block("b", "b2"), block("e", "e")] })
        XCTAssertEqual(texts(s), ["a=a", "b=b2", "c=c", "d=d", "e=e"])

        // Coming back sends the latest turns again: those above are kept.
        s.apply(.with { $0.replace = true; $0.blocks = [block("d", "d"), block("e", "e2")] })
        XCTAssertEqual(texts(s), ["a=a", "b=b2", "c=c", "d=d", "e=e2"])
        s.apply(.with { $0.blocks = [block("a", "a2"), block("f", "f")] })
        XCTAssertEqual(texts(s), ["a=a2", "b=b2", "c=c", "d=d", "e=e2", "f=f"])
        XCTAssertEqual(s.items.map(\.id), ["a", "b", "c", "d", "e", "f"])
    }

    /// Earlier messages asked for on a link that dropped can be asked for
    /// again, and a page that comes twice is shown once.
    func testEarlierMessagesSurviveADroppedLink() async throws {
        let m = try await QuietMac().connected()
        defer { m.stop() }
        let s = AgentSession(paneID: "p1", model: m)
        let latest = Hammock_V1_AgentView.with { $0.replace = true; $0.hasMore_p = true; $0.blocks = [block("c", "c")] }
        s.apply(latest)
        s.loadOlder()
        XCTAssertTrue(s.loadingOlder)
        s.apply(latest)
        XCTAssertFalse(s.loadingOlder)
        let earlier = Hammock_V1_AgentView.with { $0.older = true; $0.blocks = [block("a", "a"), block("b", "b")] }
        s.apply(earlier)
        s.apply(earlier)
        XCTAssertEqual(texts(s), ["a=a", "b=b", "c=c"])
    }

    /// The whole conversation loaded, a turn that began in an earlier page
    /// has all its edits, even when that page brought nothing more.
    func testATurnsEditsAreListedOnceItsStartIsLoaded() {
        let s = AgentSession(paneID: "p1", model: AppModel(socketPath: "/nonexistent", clientKind: "test"))
        let edit = AgentBlock.with { $0.id = "e"; $0.kind = .tool; $0.tool = "Edit"; $0.input = "a.go"; $0.diff = "+x" }
        let done = AgentBlock.with { $0.id = "d"; $0.kind = .done; $0.durationMs = 60_000 }
        s.apply(.with { $0.replace = true; $0.hasMore_p = true; $0.blocks = [edit, done] })
        XCTAssertEqual(s.items.last?.edits, [])
        s.apply(.with { $0.older = true })
        XCTAssertFalse(s.hasMore)
        XCTAssertEqual(s.items.last?.edits, ["e"])
    }

    func testThinkingWithWordsStandsOnItsOwnAndBlankThinkingFolds() {
        let tool = block("t1", "", .tool), tool2 = block("t2", "", .tool)
        let items = AgentItem.group([tool, block("k1", " \n\t", .thinking), tool2, block("k2", "\nNow.", .thinking)])
        XCTAssertEqual(items.map(\.id), ["g:t1", "k2"])
        XCTAssertEqual(items[0].tools.map(\.id), ["t1", "t2"])
    }
}
