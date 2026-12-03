import XCTest
@testable import HammockKit

final class GrantRequestTests: XCTestCase {
    func testAnAgentsRequestCanBeAllowedAlways() {
        let g = Hammock_V1_GrantRequest.with { $0.headline = "Claude in Web ▸ api wants to type into Web ▸ api"; $0.action = "send" }
        XCTAssertTrue(g.canAllowAlways)
        XCTAssertNil(g.originText)
        XCTAssertFalse(g.showsWholeHeadline)
    }

    func testATimedGrantOffersItsLengthsInPlaceOfAlways() {
        let g = Hammock_V1_GrantRequest.with { $0.action = "device"; $0.minutes = [15, 60, 90, 240] }
        XCTAssertFalse(g.canAllowAlways)
        XCTAssertEqual(g.timedChoices.map(\.label), ["15 min", "1 hour", "1 h 30 min", "4 hours"])
        XCTAssertEqual(g.timedChoices.map(\.minutes), [15, 60, 90, 240])
        XCTAssertTrue(Hammock_V1_GrantRequest().timedChoices.isEmpty)
    }

    func testADevicePaneSaysWhyItIsNotShowing() {
        XCTAssertNil(Hammock_V1_Pane.with { $0.deviceNote = "Starting…" }.deviceStatus) // a simulator's
        let unplugged = Hammock_V1_Pane.with { $0.devicePhysical = true; $0.deviceNote = "Not connected" }
        XCTAssertEqual(unplugged.deviceStatus?.text, "Not connected")
        let building = Hammock_V1_Pane.with { $0.devicePhysical = true; $0.deviceSetup = .with { $0.step = "building" } }
        XCTAssertEqual(building.deviceStatus?.text, "Setting up on your Mac…")
        XCTAssertEqual(building.deviceStatus?.waiting, true)
        let passcode = Hammock_V1_Pane.with { $0.devicePhysical = true; $0.deviceSetup = .with { $0.step = "automation"; $0.detail = "Enter your passcode" } }
        XCTAssertEqual(passcode.deviceStatus?.text, "Enter your passcode")
        XCTAssertNil(Hammock_V1_Pane.with { $0.devicePhysical = true }.deviceStatus)
    }

    func testADriversTimeLeft() {
        let now = Date(timeIntervalSince1970: 1000)
        let d = { (s: Double) in Hammock_V1_DeviceDriver.with { $0.expiresUnixMs = Int64((1000 + s) * 1000) } }
        XCTAssertEqual(d(45).timeLeft(now: now), "45 s left")
        XCTAssertEqual(d(11 * 60 + 1).timeLeft(now: now), "12 min left")
        XCTAssertEqual(d(3900).timeLeft(now: now), "1 h 5 min left")
        XCTAssertEqual(d(-5).timeLeft(now: now), "0 s left")
    }

    func testWhatOnlyYouMayDoIsAllowedOnceAndSaysWhereItCameFrom() {
        let g = Hammock_V1_GrantRequest.with {
            $0.headline = "hmk wants to show a pairing code"; $0.action = "person"; $0.person = true
            $0.origin = "From the shell in Web ▸ api"
        }
        XCTAssertFalse(g.canAllowAlways)
        XCTAssertEqual(g.originText, "From the shell in Web ▸ api")
        XCTAssertTrue(g.showsWholeHeadline)
        XCTAssertNil(g.agentNote)
    }

    func testAnAutomationShowsItsTitleAndParts() {
        let g = Hammock_V1_GrantRequest.with {
            $0.headline = "Claude in Web ▸ api wants to add the automation “Nightly”: Claude Code, every day at 02:00, in ~/app: check"
            $0.title = "Claude in Web ▸ api wants to add the automation “Nightly”"
            $0.details = [.with { $0.label = "When"; $0.text = "Every day at 02:00" }]
            $0.action = "schedule"
        }
        XCTAssertTrue(g.hasDetails)
        XCTAssertEqual(g.titleText, g.title)
        XCTAssertFalse(g.showsWholeHeadline)
        // From an older daemon: all of it, in one line.
        let old = Hammock_V1_GrantRequest.with { $0.headline = "x wants to add the automation “Nightly”: …"; $0.action = "schedule" }
        XCTAssertFalse(old.hasDetails)
        XCTAssertEqual(old.titleText, old.headline)
        XCTAssertTrue(old.showsWholeHeadline)
    }
}
