import Foundation
import Testing
@testable import HammockKit

/// The computer switcher with a linked computer that connects out only (its
/// remote access off): its Groups never show here, so All goes when it's
/// the only one, and choosing it says why the list is empty.
@MainActor
@Suite(.serialized) struct OutOnlySwitcherTests {
    private func model(_ linked: [Hammock_V1_Computer]) -> AppModel {
        let m = AppModel(socketPath: "/nonexistent", clientKind: "test")
        m.apply(.with {
            $0.full = true
            $0.computers = .with { $0.list = [.with { $0.userID = "u_me"; $0.thisComputer = true; $0.name = "Home" }] + linked }
        })
        return m
    }

    private let work = Hammock_V1_Computer.with { $0.userID = "u_work"; $0.name = "Work"; $0.outOnly = true; $0.online = true }
    private let studio = Hammock_V1_Computer.with { $0.userID = "u_studio"; $0.name = "Studio"; $0.online = true }

    @Test func noAllWhenEveryLinkedComputerIsOutOnly() {
        let m = model([work])
        let was = m.computerFilter
        defer { m.computerFilter = was }
        #expect(m.hasLinkedComputers)
        #expect(!m.choosesAll)
        m.computerFilter = ""
        // This computer stands in for All, and choosing it shows everything.
        #expect(m.isChosen(m.thisComputer))
        #expect(m.filterID(m.thisComputer) == "")
        #expect(m.chosenOutOnly == nil)
    }

    @Test func choosingAnOutOnlyComputerExplains() {
        let m = model([work])
        let was = m.computerFilter
        defer { m.computerFilter = was }
        m.computerFilter = m.filterID(m.computer("u_work"))
        #expect(m.isChosen(m.computer("u_work")))
        #expect(!m.isChosen(m.thisComputer))
        #expect(m.chosenOutOnly?.userID == "u_work")
        #expect(m.shownGroups.isEmpty)
        #expect(m.outOnlyExplanation(m.computer("u_work")!, here: "this Mac").contains("Remote access is off on Work"))
    }

    @Test func allStaysWithAnotherLinkedComputer() {
        let m = model([work, studio])
        let was = m.computerFilter
        defer { m.computerFilter = was }
        #expect(m.choosesAll)
        m.computerFilter = ""
        #expect(m.isChosen(nil))
        #expect(!m.isChosen(m.thisComputer))
        m.computerFilter = "u_studio"
        #expect(m.chosenOutOnly == nil)
    }
}
