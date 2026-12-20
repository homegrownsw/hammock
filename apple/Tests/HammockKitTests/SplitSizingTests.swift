import CoreGraphics
import XCTest
@testable import HammockKit

final class SplitSizingTests: XCTestCase {
    private let agent = PaneSizeIntent(min: 300, want: 650, grows: true, yields: 0)
    private let terminal = PaneSizeIntent(min: 580, want: 720, grows: true, yields: 1)
    private let diff = PaneSizeIntent(min: 720, want: 1300, grows: true, yields: 3)
    private let files = PaneSizeIntent(min: 150, want: 230, grows: false, yields: 4)
    private let sim = PaneSizeIntent(min: 160, want: 400, grows: false, yields: 5, max: 400)

    private func lengths(_ i: [PaneSizeIntent], _ total: CGFloat, weights: [CGFloat] = [], sizes: [CGFloat] = []) -> [CGFloat] {
        SplitSizing.lengths(i, weights: weights, sizes: sizes, total: total).map { ($0 * 10).rounded() / 10 }
    }

    func testASimulatorTakesItsWidthAndTheTerminalTheRest() {
        XCTAssertEqual(lengths([terminal, sim], 1250), [850, 400])
        // A wider window: only the terminal grows.
        XCTAssertEqual(lengths([terminal, sim], 2000), [1600, 400])
    }

    func testPanesThatGrowShareTheRestEvenly() {
        XCTAssertEqual(lengths([terminal, terminal, sim], 2000), [800, 800, 400])
        // Each still gets what it wants: the diff its width, the agent the rest.
        XCTAssertEqual(lengths([agent, diff], 2400), [1100, 1300])
        XCTAssertEqual(lengths([agent, diff], 3000), [1500, 1500])
    }

    func testShortOfRoomTheAgentGivesWayFirstThenTheTerminal() {
        // The diff keeps its width while the agent can still give.
        XCTAssertEqual(lengths([agent, diff], 1650), [350, 1300])
        // Down to its least, the diff gives the rest.
        XCTAssertEqual(lengths([agent, diff], 1500), [300, 1200])
        // A plain terminal stops at its least before the diff gives.
        XCTAssertEqual(lengths([terminal, diff], 1880), [580, 1300])
        // The simulator gives way last.
        XCTAssertEqual(lengths([terminal, sim], 900), [580, 320])
        // Short even of everyone's least: all shrink alike.
        XCTAssertEqual(lengths([terminal, sim], 370), [290, 80])
    }

    func testWeightsDraggedApartAreShares() {
        // Two terminals dragged to 1:3 in 2000 points.
        XCTAssertEqual(lengths([terminal, terminal], 2000, weights: [0.25, 0.75]), [580, 1420])
        XCTAssertEqual(lengths([terminal, terminal], 3200, weights: [0.25, 0.75]), [800, 2400])
    }

    func testADraggedSizeIsKeptUntilItWouldSqueezeOthers() {
        XCTAssertEqual(lengths([terminal, files], 1500, sizes: [0, 500]), [1000, 500])
        // The terminal gives way to its least first...
        XCTAssertEqual(lengths([terminal, files], 1000, sizes: [0, 500]), [580, 420])
        // ...and the dragged size comes back with the room.
        XCTAssertEqual(lengths([terminal, files], 1500, sizes: [0, 500]), [1000, 500])
        // A simulator can't be dragged past what it can use.
        XCTAssertEqual(lengths([terminal, sim], 1500, sizes: [0, 900]), [1100, 400])
    }

    func testWithNothingToGrowTheRoomGoesToWhatWasntDragged() {
        XCTAssertEqual(lengths([files, sim], 1000), [415, 585])
        XCTAssertEqual(lengths([files, sim], 1000, sizes: [300, 0]), [300, 700])
    }

    func testAPartOfALayoutWantsWhatItsPanesDo() {
        let tree = PaneLayout.with {
            $0.split = .with { s in
                s.direction = .vertical
                s.children = [.with { $0.paneID = "sim" }, .with { $0.paneID = "files" }]
                s.weights = [0.5, 0.5]
            }
        }
        let leaf: (String, Bool, CGFloat) -> PaneSizeIntent = { id, _, _ in id == "sim" ? self.sim : self.files }
        // Stacked, across a side-by-side split: as wide as the widest, and
        // it doesn't grow.
        let across = SplitSizing.intent(of: tree, horizontal: true, cross: 1000, gap: 1, leaf: leaf)
        XCTAssertEqual(across.want, 400)
        XCTAssertFalse(across.grows)
        // Along a stacked split: the two one after the other.
        let along = SplitSizing.intent(of: tree, horizontal: false, cross: 1000, gap: 1, leaf: leaf)
        XCTAssertEqual(along.want, 631)
        XCTAssertEqual(along.min, 311)
    }

    func testAnIPhoneSimulatorWantsItsScreenFittedToThePanesHeight() {
        let phone = SplitSizing.intent(.device(SplitSizing.deviceShape(platform: "iOS")), horizontal: true, cross: 900)
        // 900 high, less the header and margins: 840 of a 902-point-high device, 450 wide, and the margins back.
        XCTAssertEqual(phone.want, 840.0 / 902 * 450 + 32, accuracy: 0.01)
        XCTAssertEqual(phone.max, phone.want)
        XCTAssertFalse(phone.grows)
        XCTAssertEqual(SplitSizing.intent(.terminal, horizontal: true, cross: 900).want, 320)
    }

    func testAPictureOfATabHasTheSharesTheMacGivesItsPanes() {
        let tree = PaneLayout.with {
            $0.split = .with { s in
                s.direction = .horizontal
                s.children = [.with { $0.paneID = "term" }, .with { $0.paneID = "sim" }]
                s.weights = [0.5, 0.5]
            }
        }
        let leaf: (String, Bool, CGFloat) -> PaneSizeIntent = { id, horizontal, cross in
            SplitSizing.intent(id == "sim" ? .device(SplitSizing.deviceShape(platform: "iOS")) : .terminal,
                               horizontal: horizontal, cross: cross)
        }
        // At 1400 by 900, 6 apart, the simulator takes its screen's width and the terminal the rest; drawn 144 wide, 4 apart.
        let rects = Dictionary(uniqueKeysWithValues: tree.rects(in: CGRect(x: 0, y: 0, width: 144, height: 90), gap: 4,
                                                               sizedAt: CGSize(width: 1400, height: 900), fullGap: 6, leaf: leaf))
        let sim: CGFloat = (840.0 / 902 * 450 + 32) / 1394 * 140
        XCTAssertEqual(rects["sim"]!.width, sim, accuracy: 0.01)
        XCTAssertEqual(rects["term"]!.width, 140 - sim, accuracy: 0.01)
        XCTAssertEqual(rects["sim"]!.minX, 140 - sim + 4, accuracy: 0.01)
        XCTAssertEqual(rects["sim"]!.height, 90)
    }
}
