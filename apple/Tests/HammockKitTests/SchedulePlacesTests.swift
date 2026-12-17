import XCTest
@testable import HammockKit

final class SchedulePlacesTests: XCTestCase {
    func testFindsPlacesInTriggersAndOnlyIf() {
        let s = Schedule.with {
            $0.events = [
                .with { $0.mac = .with { $0.event = .placeArrive; $0.name = "Office" } },
                .with { $0.mac = .with { $0.event = .wifiJoined; $0.name = "Home" } },
            ]
            $0.onlyIf = [.with { $0.kind = .place; $0.place = "Gym" }]
        }
        XCTAssertEqual(s.places(among: ["Office", "Home", "Gym", "Cafe"]), ["Office", "Gym"])
        XCTAssertEqual(s.places(among: ["Cafe"]), [])
    }
}
