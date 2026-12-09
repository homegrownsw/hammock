import AppKit
import XCTest
@testable import HammockKit

@MainActor
final class ComposerLinkPasteTests: XCTestCase {
    private func html(_ s: String) -> NSPasteboard {
        let pb = NSPasteboard(name: NSPasteboard.Name("hammock-test-\(UUID())"))
        pb.clearContents()
        pb.setString("<meta charset='utf-8'>" + s, forType: .html)
        return pb
    }

    private func linked(_ text: String, _ url: String) -> NSAttributedString {
        NSAttributedString(string: text, attributes: [.link: URL(string: url)!])
    }

    func testCopiedLinkBecomesMarkdown() {
        let pb = html(#"<a href="https://example.com/doc?id=1">Personal Media 2026: Year in Review (Draft)</a>"#)
        XCTAssertEqual(ComposerTextController.linkedText(pb), "[Personal Media 2026: Year in Review (Draft)](https://example.com/doc?id=1)")
    }

    func testTextAroundALinkIsKept() {
        let pb = html(#"See <a href="https://example.com/a">the plan</a> first"#)
        XCTAssertEqual(ComposerTextController.linkedText(pb), "See [the plan](https://example.com/a) first")
    }

    func testALinkThatSaysItsAddressIsJustTheAddress() {
        XCTAssertEqual(ComposerTextController.linkedText(linked("example.com/a/", "https://example.com/a")), "https://example.com/a")
    }

    func testBracketsAndParenthesesAreEscaped() {
        XCTAssertEqual(
            ComposerTextController.linkedText(linked("[Draft] notes", "https://example.com/wiki/A_(b)")),
            #"[\[Draft\] notes](https://example.com/wiki/A_%28b%29)"#
        )
    }

    func testSpacesAroundATitleStayOutsideIt() {
        XCTAssertEqual(ComposerTextController.linkedText(linked(" Doc ", "https://example.com")), " [Doc](https://example.com) ")
    }

    func testAParagraphsNewlineGoesWhenThePlainTextHasNone() {
        let a = NSMutableAttributedString(attributedString: linked("Doc", "https://example.com"))
        a.append(NSAttributedString(string: "\n"))
        XCTAssertEqual(ComposerTextController.linkedText(a, plain: "Doc"), "[Doc](https://example.com)")
    }

    func testTextWithoutLinksPastesAsUsual() {
        XCTAssertNil(ComposerTextController.linkedText(NSAttributedString(string: "Just words")))
        XCTAssertNil(ComposerTextController.linkedText(html("<b>Just</b> words")))
    }
}
