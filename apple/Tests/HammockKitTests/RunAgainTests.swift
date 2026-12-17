import XCTest
@testable import HammockKit

/// The bar over a pane whose program ended (the Mac's and the iPhone's
/// ExitedPaneBar): when it shows, and what it says.
@MainActor
final class RunAgainTests: XCTestCase {
    private func ended(_ edit: (inout Pane) -> Void = { _ in }) -> Pane {
        var p = Pane.with {
            $0.id = "p"
            $0.kind = .terminal
            $0.exited = true
            $0.exitStatus = 1
        }
        edit(&p)
        return p
    }

    func testAnEndedTerminalCanRunAgain() {
        XCTAssertTrue(ended().canRunAgain)
        XCTAssertFalse(ended { $0.exited = false }.canRunAgain)
        XCTAssertFalse(ended { $0.asleep = true }.canRunAgain)
        XCTAssertFalse(ended { $0.kind = .browser }.canRunAgain)
        // A scheduled run's task runs again instead.
        XCTAssertFalse(ended { $0.scheduleRunID = "r" }.canRunAgain)
    }

    func testItSaysHowItEnded() {
        XCTAssertEqual(ended().exitedStatusLabel, "Exited 1")
        XCTAssertEqual(ended { $0.startError = "no such file" }.exitedStatusLabel, "Couldn't start")
    }

    func testItSaysWhetherItFailed() {
        XCTAssertTrue(ended().exitFailed)
        XCTAssertEqual(ended().exitedDescription, "Exited with status 1")
        XCTAssertFalse(ended { $0.exitStatus = 0 }.exitFailed)
        XCTAssertEqual(ended { $0.exitStatus = 0 }.exitedDescription, "Exited with status 0")
        XCTAssertTrue(ended { $0.exitStatus = -1 }.exitFailed)
        XCTAssertEqual(ended { $0.exitStatus = -1 }.exitedDescription, "Ended by a signal")
        XCTAssertEqual(ended { $0.exitStatus = -1; $0.interrupted = true }.exitedDescription, "Stopped")
        XCTAssertTrue(ended { $0.exitStatus = 0; $0.startError = "no such file" }.exitFailed)
        XCTAssertEqual(ended { $0.startError = "no such file" }.exitedDescription, "Couldn't start")
        XCTAssertFalse(ended { $0.exited = false; $0.exitStatus = 0 }.exitFailed)
    }

    func testAnAgentWithASessionResumes() {
        XCTAssertEqual(ended().runAgainTitle, "Run Again")
        let agent = ended { $0.agent = .with { $0.harness = "claude"; $0.sessionID = "s" } }
        XCTAssertEqual(agent.runAgainTitle, "Resume")
        // Nothing said in it yet: its own command again.
        XCTAssertEqual(ended { $0.agent = .with { $0.harness = "claude" } }.runAgainTitle, "Run Again")
    }
}
