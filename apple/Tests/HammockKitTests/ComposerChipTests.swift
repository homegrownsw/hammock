import AppKit
import XCTest
@testable import HammockKit

@MainActor
final class ComposerChipTests: XCTestCase {
    private let chip = "\u{FFFC}"
    private var keep: [NSWindow] = []

    /// A composer's text controller with a real text view holding `text`,
    /// the cursor at `cursor` (the end if nil).
    private func controller(_ text: String, cursor: Int? = nil) -> (ComposerTextController, NSTextView) {
        let c = ComposerTextController()
        c.chipImage = { _ in NSImage(size: NSSize(width: 10, height: 10)) }
        let (w, v) = c.attachTestView()
        keep.append(w)
        c.set(ComposerDoc(plain: text))
        if let cursor { v.setSelectedRange(NSRange(location: cursor, length: 0)) }
        return (c, v)
    }

    func testChipAfterASentenceGetsASpaceEitherSide() {
        let (c, v) = controller("Done.")
        c.insertChip(UUID())
        XCTAssertEqual(v.string, "Done. \(chip) ")
    }

    func testChipAfterASpaceGetsNoSecond() {
        let (c, v) = controller("Done. ")
        c.insertChip(UUID())
        XCTAssertEqual(v.string, "Done. \(chip) ")
    }

    func testChipInAnEmptyBox() {
        let (c, v) = controller("")
        c.insertChip(UUID())
        XCTAssertEqual(v.string, "\(chip) ")
    }

    func testChipMidWordIsSetOff() {
        let (c, v) = controller("abcd", cursor: 2)
        c.insertChip(UUID())
        XCTAssertEqual(v.string, "ab \(chip) cd")
    }

    func testChipAtTheStartOfALine() {
        let (c, v) = controller("One\nTwo", cursor: 4)
        c.insertChip(UUID())
        XCTAssertEqual(v.string, "One\n\(chip) Two")
    }

    func testPastedTextKeepsNoLookOfItsOwn() {
        let (c, v) = controller("Hi ")
        c.insertChip(UUID())
        let pasted = NSAttributedString(string: "failed", attributes: [
            .backgroundColor: NSColor.red, .link: URL(string: "https://example.com")!,
            .underlineStyle: NSUnderlineStyle.single.rawValue, .font: NSFont.boldSystemFont(ofSize: 30),
        ])
        v.insertText(pasted, replacementRange: v.selectedRange())
        let st = v.textStorage!
        XCTAssertEqual(st.string, "Hi \(chip) failed")
        let r = (st.string as NSString).range(of: "failed")
        let attrs = st.attributes(at: r.location, effectiveRange: nil)
        XCTAssertNil(attrs[.backgroundColor])
        XCTAssertNil(attrs[.link])
        XCTAssertNil(attrs[.underlineStyle])
        XCTAssertEqual(attrs[.font] as? NSFont, c.font)
        XCTAssertEqual(c.doc.chips.count, 1, "the chip survives")
    }

    /// The command's coloured, the rest isn't, and text that looks right
    /// (emoji in their own font included) isn't laid out again at each key.
    func testTypingRestylesOnlyWhatChanged() {
        let c = ComposerTextController()
        c.highlight = .systemRed
        c.highlighted = { $0.hasPrefix("/review") ? [NSRange(location: 0, length: 7)] : [] }
        let (w, v) = c.attachTestView()
        keep.append(w)
        c.set(ComposerDoc(plain: "/review this 🙂 and 漢字 that"))
        let st = v.textStorage!
        let edits = StorageEdits(st)
        v.insertText(".", replacementRange: NSRange(location: st.length, length: 0))
        XCTAssertEqual(edits.restyled, 0)
        XCTAssertEqual(st.attribute(.foregroundColor, at: 6, effectiveRange: nil) as? NSColor, .systemRed)
        XCTAssertEqual(st.attribute(.foregroundColor, at: 7, effectiveRange: nil) as? NSColor, .labelColor)
        v.insertText("x", replacementRange: NSRange(location: 0, length: 0)) // no longer a command
        XCTAssertEqual(st.attribute(.foregroundColor, at: 4, effectiveRange: nil) as? NSColor, .labelColor)
    }

    /// Typed after an emoji, a digit is in the composer's font, not the emoji's.
    func testADigitAfterAnEmojiIsInTheComposersFont() {
        let (c, v) = controller("🙂")
        v.typingAttributes = v.textStorage!.attributes(at: 0, effectiveRange: nil)
        v.insertText("1", replacementRange: v.selectedRange())
        XCTAssertEqual(v.textStorage!.attribute(.font, at: 2, effectiveRange: nil) as? NSFont, c.font)
        // In place of an emoji and one like it, too.
        v.selectAll(nil)
        v.insertText("1", replacementRange: v.selectedRange())
        XCTAssertEqual(v.string, "1")
        XCTAssertEqual(v.textStorage!.attribute(.font, at: 0, effectiveRange: nil) as? NSFont, c.font)
    }

    /// An emoji changed for one that shares half its characters is drawn whole.
    func testAnEmojiChangedForAnotherKeepsItsFont() {
        let (_, v) = controller("🙂")
        let font = v.textStorage!.attribute(.font, at: 0, effectiveRange: nil) as? NSFont
        v.insertText("🙃", replacementRange: NSRange(location: 0, length: 2))
        for i in 0 ... 1 { XCTAssertEqual(v.textStorage!.attribute(.font, at: i, effectiveRange: nil) as? NSFont, font) }
    }

    /// Text undone to after the text size changed is in the new size.
    func testUndoneTextIsInTheFontNow() {
        let (c, v) = controller("")
        guard let undo = v.undoManager else { return XCTFail("no undo manager") }
        undo.groupsByEvent = false
        for word in ["hello", "hallo"] {
            undo.beginUndoGrouping()
            v.insertText(word, replacementRange: NSRange(location: 0, length: v.string.utf16.count))
            v.breakUndoCoalescing()
            undo.endUndoGrouping()
        }
        c.font = .systemFont(ofSize: 20)
        c.refresh(chipsKey: "")
        undo.undo()
        XCTAssertEqual(v.string, "hello")
        for i in 0 ..< v.string.utf16.count { XCTAssertEqual(v.textStorage!.attribute(.font, at: i, effectiveRange: nil) as? NSFont, c.font) }
    }

    /// Words dictated but not settled are dimmed, a command among them too.
    func testUnsettledDictationIsDimmedOverACommand() {
        let (c, v) = controller("")
        c.highlighted = { $0.hasPrefix("/compact") ? [NSRange(location: 0, length: 8)] : [] }
        c.beginDictation()
        c.dictate(final: "", volatile: "/compact focus")
        var run = NSRange()
        XCTAssertEqual(v.textStorage!.attribute(.foregroundColor, at: 0, longestEffectiveRange: &run, in: NSRange(location: 0, length: 14)) as? NSColor, .tertiaryLabelColor)
        XCTAssertEqual(run.length, 14)
    }

    /// How many characters' attributes were set, other than on typing them.
    private final class StorageEdits: NSObject {
        var restyled = 0
        init(_ st: NSTextStorage) {
            super.init()
            NotificationCenter.default.addObserver(self, selector: #selector(edited), name: NSTextStorage.didProcessEditingNotification, object: st)
        }
        @objc private func edited(_ n: Notification) {
            if let st = n.object as? NSTextStorage, !st.editedMask.contains(.editedCharacters) { restyled += st.editedRange.length }
        }
    }

    func testMoveToEndPutsTheChipLast() {
        let (c, v) = controller("Look at this.", cursor: 0)
        c.moveToEnd()
        c.insertChip(UUID())
        XCTAssertEqual(v.string, "Look at this. \(chip) ")
    }

    private func pasteboard(_ urls: [URL]) -> NSPasteboard {
        let pb = NSPasteboard(name: NSPasteboard.Name("hammock-test-\(UUID().uuidString)"))
        pb.clearContents()
        pb.writeObjects(urls as [NSURL])
        return pb
    }

    func testDroppedFolderGoesInAsItsPath() {
        let (c, v) = controller("Look in")
        var attached: [URL] = []
        c.onFiles = { attached = $0 }
        let pb = pasteboard([URL(fileURLWithPath: "/Users/me/Developer/app", isDirectory: true)])
        defer { pb.releaseGlobally() }
        XCTAssertTrue(c.dropAtEnd(pb))
        XCTAssertEqual(v.string, "Look in /Users/me/Developer/app ")
        XCTAssertEqual(attached, [])
    }

    func testPicturesAttachAndOtherFilesGoInAsPaths() {
        let (c, v) = controller("")
        var attached: [URL] = []
        c.onFiles = { attached = $0 }
        let shot = URL(fileURLWithPath: "/tmp/shot.png")
        let pb = pasteboard([shot, URL(fileURLWithPath: "/tmp/notes.txt"), URL(fileURLWithPath: "/tmp/a b.md")])
        defer { pb.releaseGlobally() }
        XCTAssertTrue(c.dropAtEnd(pb))
        XCTAssertEqual(v.string, "/tmp/notes.txt /tmp/a b.md ")
        XCTAssertEqual(attached, [shot])
    }

    func testTakesFilesButNotText() {
        let c = ComposerTextController()
        let pb = NSPasteboard(name: NSPasteboard.Name("hammock-test-\(UUID().uuidString)"))
        defer { pb.releaseGlobally() }
        pb.clearContents()
        pb.writeObjects([URL(fileURLWithPath: "/tmp/shot.png") as NSURL])
        XCTAssertTrue(c.takesFiles(pb))
        pb.clearContents()
        pb.writeObjects([URL(fileURLWithPath: "/tmp/clip.mov") as NSURL])
        XCTAssertTrue(c.takesFiles(pb))
        pb.clearContents()
        pb.writeObjects([URL(fileURLWithPath: "/tmp/notes.txt") as NSURL])
        XCTAssertTrue(c.takesFiles(pb))
        pb.clearContents()
        pb.setString("hello", forType: .string)
        XCTAssertFalse(c.takesFiles(pb))
    }
}
