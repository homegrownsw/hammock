import XCTest
@testable import HammockKit

/// What Copy Path and Reveal in Finder use for each kind of pane (the Mac's
/// Pane menu and palette, the iPhone's pane menu).
final class PanePathsTests: XCTestCase {
    func testEachKindHasItsOwnPath() {
        XCTAssertEqual(Pane.with { $0.kind = .terminal; $0.cwd = "/Users/me/app" }.paths, ["/Users/me/app"])
        XCTAssertEqual(Pane.with { $0.kind = .editor; $0.cwd = "/Users/me"; $0.editor.path = "/Users/me/app/a.go" }.paths, ["/Users/me/app/a.go"])
        XCTAssertEqual(Pane.with { $0.kind = .diff; $0.cwd = "/Users/me"; $0.diff.repo = "/Users/me/app" }.paths, ["/Users/me/app"])
        XCTAssertEqual(Pane.with { $0.kind = .browser; $0.cwd = "/Users/me" }.paths, [])
    }

    func testAFilesPaneHasItsSelectionElseItsFolder() {
        var p = Pane.with { $0.kind = .files; $0.files.root = "/Users/me/app" }
        XCTAssertEqual(p.paths, ["/Users/me/app"])
        p.files.selected = ["/Users/me/app/a", "/Users/me/app/b"]
        XCTAssertEqual(p.paths, ["/Users/me/app/a", "/Users/me/app/b"])
    }

    func testNoPathIsNone() {
        XCTAssertEqual(Pane.with { $0.kind = .editor }.paths, [])
        XCTAssertEqual(Pane.with { $0.kind = .terminal }.paths, [])
    }
}
