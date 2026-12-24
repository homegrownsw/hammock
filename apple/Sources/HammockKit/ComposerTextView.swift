import SwiftUI
import UniformTypeIdentifiers
#if os(macOS)
import AppKit
import Quartz
import WebKit
typealias PlatformFont = NSFont
typealias PlatformColor = NSColor
#else
import UIKit
typealias PlatformFont = UIFont
typealias PlatformColor = UIColor
#endif

// The composer's text: a native text view (NSTextView, UITextView), as
// SwiftUI's TextField can't hold a picture in its text or colour part of it.
// An attachment's chip is a text attachment, one character (the object
// replacement character), that carries the attachment's id in its file
// wrapper, so it survives being cut, pasted, dragged and undone.

/// A chip in the text, and the id of the attachment it stands for.
final class ChipAttachment: NSTextAttachment {
    var chipID = UUID()

    static let ext = "hammockchip"

    static func make(_ id: UUID, image: PlatformImage, font: PlatformFont) -> ChipAttachment {
        let fw = FileWrapper(regularFileWithContents: Data(id.uuidString.utf8))
        fw.preferredFilename = id.uuidString + "." + ext
        let a = ChipAttachment(data: nil, ofType: nil)
        a.fileWrapper = fw
        a.chipID = id
        // Centred on the text's capitals.
        let y = (font.capHeight - image.size.height) / 2
        #if os(macOS)
        let cell = ChipCell(imageCell: image)
        cell.baseline = y
        a.attachmentCell = cell
        #else
        a.image = image
        a.bounds = CGRect(x: 0, y: y, width: image.size.width, height: image.size.height)
        #endif
        return a
    }

    /// The id a text attachment carries: one of ours, or one that came back
    /// from a pasteboard (just the file wrapper).
    static func id(of a: NSTextAttachment) -> UUID? {
        if let c = a as? ChipAttachment { return c.chipID }
        if let name = a.fileWrapper?.preferredFilename ?? a.fileWrapper?.filename, name.hasSuffix("." + ext) {
            return UUID(uuidString: String(name.dropLast(ext.count + 1)))
        }
        if let d = a.fileWrapper?.regularFileContents ?? a.contents, let s = String(data: d, encoding: .utf8) { return UUID(uuidString: s) }
        return nil
    }
}

#if os(macOS)
private final class ChipCell: NSTextAttachmentCell {
    var baseline: CGFloat = 0
    override func cellBaselineOffset() -> NSPoint { NSPoint(x: 0, y: baseline) }
}
#endif

/// A key the composer handles itself, ahead of the text view: the arrows,
/// Return (taking a suggestion) and Esc (putting them away).
enum ComposerKey { case up, down, accept, dismiss }

/// The composer's text view's settings, and its callbacks: the view's
/// coordinator, which the composer also keeps to edit the text (insert a
/// chip, complete a command) as typing would, undoably.
@MainActor
final class ComposerTextController: NSObject {
    #if os(macOS)
    fileprivate typealias PlatformComposerView = ComposerNSTextView
    #else
    fileprivate typealias PlatformComposerView = ComposerUITextView
    #endif
    fileprivate weak var view: PlatformComposerView? { didSet { if let view { storage(view).delegate = self } } }

    var font: PlatformFont = .systemFont(ofSize: 14)
    var lineSpacing: CGFloat = 0
    var highlight: PlatformColor = .systemBlue
    /// Ranges (UTF-16) to colour: the commands it knows.
    var highlighted: (String) -> [NSRange] = { _ in [] }
    /// A chip's picture (nil: no such attachment, so the chip goes).
    var chipImage: (UUID) -> PlatformImage? = { _ in nil }
    var onChange: (ComposerDoc, Int?) -> Void = { _, _ in }
    var onSubmit: () -> Void = {}
    var onTab: () -> Bool = { false }
    /// The agent's suggested prompt, while the box is empty (nil: none):
    /// the iPhone's edit menu offers it.
    var suggestion: () -> String? = { nil }
    var onSuggestion: (String) -> Void = { _ in }
    var onFiles: ([URL]) -> Void = { _ in }
    var onImages: ([Data]) -> Void = { _ in }
    var onFocus: (Bool) -> Void = { _ in }
    /// Esc (the Mac): true if it was used (dictation stopped).
    var onCancel: () -> Bool = { false }
    /// Keys the composer may take before the text view does (↑ and ↓ to step
    /// through what you've sent): wantsKey says whether it would, onKey does.
    var wantsKey: (ComposerKey) -> Bool = { _ in false }
    var onKey: (ComposerKey) -> Void = { _ in }
    /// Typing or clicking in the text while dictating: the dictation stops,
    /// keeping what it's put in.
    var onDictationInterrupted: () -> Void = {}
    var maxLines = 10

    fileprivate func placed(_ v: PlatformComposerView) {
        view = v
        isGone = false
    }

    /// Its text view has gone: so do the callbacks. They hold the composer,
    /// whose state holds this: the composer, and through its environment the
    /// conversation and its page, would never be let go. (The composer gives
    /// them again each time it's drawn.) A turn later, and not if it has
    /// another by then: SwiftUI may take the old one away first.
    fileprivate func gone(_ v: PlatformComposerView?) {
        Task { @MainActor in if view == nil || view === v { clearCallbacks() } }
    }

    /// Its text view has gone, and it has no other.
    private(set) var isGone = false

    private func clearCallbacks() {
        isGone = true
        highlighted = { _ in [] }
        chipImage = { _ in nil }
        onChange = { _, _ in }
        onSubmit = {}
        onTab = { false }
        suggestion = { nil }
        onSuggestion = { _ in }
        onFiles = { _ in }
        onImages = { _ in }
        onFocus = { _ in }
        onCancel = { false }
        wantsKey = { _ in false }
        onKey = { _ in }
    }

    /// What the view last reported, so a change from outside is told apart.
    fileprivate(set) var doc = ComposerDoc()
    private var chipsKey = ""

    // MARK: Editing, from the composer

    /// The text, set from code (a draft, after sending): not undoable.
    func set(_ d: ComposerDoc, cursorAtEnd: Bool = true) {
        doc = d
        guard let v = view else { return }
        let s = attributed(d)
        storage(v).setAttributedString(s)
        restyle()
        v.undoManager?.removeAllActions()
        if cursorAtEnd { select(NSRange(location: s.length, length: 0)) }
        report()
    }

    /// Puts a chip where the cursor is (the end, before the text's been
    /// clicked), set off by a space either side, as typing would: "Done."
    /// becomes "Done. [chip] ".
    func insertChip(_ id: UUID) {
        guard let a = chipString(id) else { return }
        insertSpaced(a)
    }

    /// Puts text where the cursor is, set off by a space either side, as a
    /// chip is: a dropped folder's path.
    func insertSpaced(_ string: String) {
        insertSpaced(NSAttributedString(string: string, attributes: typing()))
    }

    private func insertSpaced(_ a: NSAttributedString) {
        guard let v = view else { return }
        let s = NSMutableAttributedString(attributedString: a)
        let r = selected(v)
        let text = storage(v).string as NSString
        let spaced = { (c: unichar) in UnicodeScalar(c).map { CharacterSet.whitespacesAndNewlines.contains($0) } ?? false }
        if r.location > 0, !spaced(text.character(at: r.location - 1)) {
            s.insert(NSAttributedString(string: " ", attributes: typing()), at: 0)
        }
        let end = r.location + r.length
        if end >= text.length || !spaced(text.character(at: end)) { s.append(NSAttributedString(string: " ", attributes: typing())) }
        replace(r, with: s)
    }

    /// Puts the cursor at the end, for something added to the message as a
    /// whole (a file dropped on the conversation rather than in the text).
    func moveToEnd() {
        guard let v = view else { return }
        select(NSRange(location: storage(v).length, length: 0))
    }

    /// Replaces a range as typing would, and puts the cursor after it.
    func replace(_ r: NSRange, with s: NSAttributedString) {
        guard let v = view else { return }
        #if os(macOS)
        guard v.shouldChangeText(in: r, replacementString: s.string) else { return }
        v.textStorage?.replaceCharacters(in: r, with: s)
        v.didChangeText()
        v.setSelectedRange(NSRange(location: r.location + s.length, length: 0))
        #else
        let start = v.position(from: v.beginningOfDocument, offset: r.location)
        let end = v.position(from: v.beginningOfDocument, offset: r.location + r.length)
        if let start, let end, let tr = v.textRange(from: start, to: end) {
            // Through the text input system, for undo.
            v.selectedTextRange = tr
            if s.containsAttachments(in: NSRange(location: 0, length: s.length)) {
                let undoText = NSAttributedString(attributedString: v.attributedText.attributedSubstring(from: r))
                let um = v.undoManager
                v.textStorage.replaceCharacters(in: r, with: s)
                um?.registerUndo(withTarget: self) { c in c.replace(NSRange(location: r.location, length: s.length), with: undoText) }
                v.selectedRange = NSRange(location: r.location + s.length, length: 0)
                textChanged()
            } else {
                v.replace(tr, withText: s.string)
            }
        }
        #endif
    }

    func replace(_ r: NSRange, with string: String) {
        replace(r, with: NSAttributedString(string: string, attributes: typing()))
    }

    /// An input method is still composing (Japanese, Chinese…): its keys
    /// (↑, ↓, Return, Esc) are its own, and the word isn't typed yet.
    var composing: Bool {
        guard let v = view else { return false }
        #if os(macOS)
        return v.hasMarkedText()
        #else
        return v.markedTextRange != nil
        #endif
    }

    /// Where the cursor is (UTF-16), nil while text is selected.
    var caret: Int? {
        guard let v = view else { return nil }
        let r = selected(v)
        return r.length == 0 ? r.location : nil
    }

    func focus() {
        guard let v = view else { return }
        #if os(macOS)
        v.window?.makeFirstResponder(v)
        #else
        if !v.isFirstResponder { v.becomeFirstResponder() }
        #endif
    }

    #if os(macOS)
    /// Takes the keyboard once the text view is in a window (a tab just
    /// selected, the agent view just switched to), unless another text field
    /// has it: the sidebar's search, a rename, the palette. Taken again if
    /// the switch's settling drops it (to the window itself).
    func focusWhenShown() async {
        for _ in 0..<40 {
            if Task.isCancelled { return }
            if let v = view, let w = v.window {
                if w.firstResponder !== v {
                    if let t = w.firstResponder as? NSText, !(t is ComposerNSTextView) { return }
                    if ownConversationFocused(v, in: w) { return }
                    w.makeFirstResponder(v)
                }
                try? await Task.sleep(for: .milliseconds(350))
                guard !Task.isCancelled, v.window === w else { return }
                if w.firstResponder === w || w.firstResponder == nil { w.makeFirstResponder(v) }
                return
            }
            try? await Task.sleep(for: .milliseconds(25))
        }
    }

    /// This pane's conversation has the keyboard: it was clicked (to select
    /// text, say), so ⌘C is its. The web view the box floats over.
    private func ownConversationFocused(_ v: NSView, in w: NSWindow) -> Bool {
        guard let r = w.firstResponder as? NSView,
              let web = sequence(first: r, next: \.superview).first(where: { $0 is WKWebView }) else { return false }
        let box = v.convert(v.bounds, to: nil)
        return web.convert(web.bounds, to: nil).contains(NSPoint(x: box.midX, y: box.midY))
    }
    #endif

    // MARK: Dictation

    /// Words going in as they're heard, where the cursor was: from the
    /// anchor, `dictLength` long, the last `dictVolatile` of it not settled
    /// yet (drawn dimmed). One undo takes the whole of it back.
    private(set) var dictating = false
    private var dictAnchor = 0
    private var dictLength = 0
    private var dictVolatile = 0
    /// The space it put after its words (going in before a word), if any.
    private var dictTrailing = 0
    /// What the selection held when dictation started (it replaces it), for undo.
    private var dictReplaced = NSAttributedString()
    /// Where the cursor sits while dictating: after the words, before any
    /// space it added after them.
    private var dictCaret: Int { dictAnchor + dictLength - dictTrailing }
    /// The dictation itself is changing the text or cursor: not you typing.
    private var applying = false

    func beginDictation() {
        guard let v = view, !dictating else { return }
        let st = storage(v)
        let r = selected(v)
        let safe = NSRange(location: min(r.location, st.length), length: min(r.length, st.length - min(r.location, st.length)))
        dictReplaced = st.attributedSubstring(from: safe)
        applying = true
        if safe.length > 0 { st.replaceCharacters(in: safe, with: "") }
        dictAnchor = safe.location
        dictLength = 0
        dictVolatile = 0
        dictTrailing = 0
        dictating = true
        select(NSRange(location: dictAnchor, length: 0))
        applying = false
        if safe.length > 0 { textChanged() }
    }

    /// What's been heard so far: replaces what the dictation put in before.
    func dictate(final: String, volatile: String) {
        guard dictating, let v = view else { return }
        let st = storage(v)
        guard dictAnchor + dictLength <= st.length else { return }
        // All of it, settled words first (join keeps `final` as its start),
        // with a space before it after a word, and after it before one.
        let body = DictationText.join(final, volatile)
        let ns = st.string as NSString
        let before = dictAnchor > 0 ? ns.substring(with: NSRange(location: dictAnchor - 1, length: 1)).first : nil
        let afterAt = dictAnchor + dictLength
        let after = afterAt < ns.length ? ns.substring(with: NSRange(location: afterAt, length: 1)).first : nil
        let space = DictationText.needsSpace(after: before, for: body) ? " " : ""
        let trailing = !body.isEmpty && after.map { !$0.isWhitespace && !$0.isPunctuation } == true ? " " : ""
        let heard = space + body + trailing
        let unsettled = volatile.isEmpty ? 0 : ((space + body) as NSString).length - ((space + final) as NSString).length
        applying = true
        st.replaceCharacters(in: NSRange(location: dictAnchor, length: dictLength), with: NSAttributedString(string: heard, attributes: typing()))
        dictLength = (heard as NSString).length
        dictTrailing = (trailing as NSString).length
        dictVolatile = max(0, min(unsettled, dictLength - dictTrailing))
        select(NSRange(location: dictCaret, length: 0))
        v.scrollRangeToVisible(NSRange(location: dictCaret, length: 0))
        applying = false
        restyle()
        report()
    }

    /// Dictation's over: its words stay, as one thing to undo.
    func endDictation() {
        guard dictating else { return }
        dictating = false
        dictVolatile = 0
        if dictLength > 0 || dictReplaced.length > 0 {
            registerSwap(at: NSRange(location: dictAnchor, length: dictLength), restoring: dictReplaced)
        }
        dictReplaced = NSAttributedString()
        restyle()
        report()
    }

    /// Dictation couldn't start: the text goes back to how it was (a
    /// selection it replaced included), with nothing to undo.
    func cancelDictation() {
        guard dictating, let v = view else { return }
        let st = storage(v)
        dictating = false
        dictVolatile = 0
        applying = true
        if dictAnchor + dictLength <= st.length {
            st.replaceCharacters(in: NSRange(location: dictAnchor, length: dictLength), with: dictReplaced)
        }
        if dictReplaced.length > 0 {
            #if os(macOS)
            v.setSelectedRange(NSRange(location: dictAnchor, length: dictReplaced.length))
            #else
            v.selectedRange = NSRange(location: dictAnchor, length: dictReplaced.length)
            #endif
        } else {
            select(NSRange(location: dictAnchor, length: 0))
        }
        applying = false
        dictLength = 0
        dictReplaced = NSAttributedString()
        textChanged()
    }

    /// Undo (and redo) for a dictation: puts back what that range held.
    private func registerSwap(at r: NSRange, restoring old: NSAttributedString) {
        guard let v = view, let um = v.undoManager else { return }
        #if os(macOS)
        v.breakUndoCoalescing()
        #endif
        um.registerUndo(withTarget: self) { c in
            guard let v = c.view else { return }
            let st = c.storage(v)
            guard NSMaxRange(r) <= st.length else { return }
            let current = st.attributedSubstring(from: r)
            st.replaceCharacters(in: r, with: old)
            let back = NSRange(location: r.location, length: old.length)
            c.registerSwap(at: back, restoring: current)
            c.select(NSRange(location: NSMaxRange(back), length: 0))
            c.textChanged()
        }
        um.setActionName("Dictation")
    }

    /// You typed or clicked while it was dictating: it stops, keeping its words.
    fileprivate func userEditing() {
        guard dictating, !applying else { return }
        endDictation()
        onDictationInterrupted()
    }

    /// The cursor moved: by you (dictation stops) or by the dictation.
    fileprivate func userMovedCursor(to r: NSRange) {
        guard dictating, !applying else { return }
        if r.length == 0, r.location == dictCaret { return }
        userEditing()
    }

    /// Settings changed (font, colours, chips' pictures): restyles the text.
    func refresh(chipsKey key: String) {
        guard let v = view else { return }
        if key != chipsKey {
            chipsKey = key
            // Chips drawn again (a thumbnail arrived, the appearance changed).
            let st = storage(v)
            var swaps: [(NSRange, NSAttributedString)] = []
            st.enumerateAttribute(.attachment, in: NSRange(location: 0, length: st.length)) { val, r, _ in
                guard let a = val as? NSTextAttachment, let id = ChipAttachment.id(of: a), let s = chipString(id) else { return }
                swaps.append((r, s))
            }
            if !swaps.isEmpty {
                let sel = selected(v)
                st.beginEditing()
                for (r, s) in swaps.reversed() { st.replaceCharacters(in: r, with: s) }
                st.endEditing()
                select(sel)
            }
        }
        restyle()
        #if os(macOS)
        v.typingAttributes = typing()
        #else
        v.typingAttributes = typing()
        #endif
    }

    // MARK: The text

    fileprivate func typing() -> [NSAttributedString.Key: Any] {
        let p = NSMutableParagraphStyle()
        p.lineSpacing = lineSpacing
        #if os(macOS)
        return [.font: font, .foregroundColor: NSColor.labelColor, .paragraphStyle: p]
        #else
        return [.font: font, .foregroundColor: UIColor.label, .paragraphStyle: p]
        #endif
    }

    private func chipString(_ id: UUID) -> NSAttributedString? {
        guard let img = chipImage(id) else { return nil }
        let s = NSMutableAttributedString(attachment: ChipAttachment.make(id, image: img, font: font))
        s.addAttributes(typing(), range: NSRange(location: 0, length: s.length))
        return s
    }

    private func attributed(_ d: ComposerDoc) -> NSAttributedString {
        let out = NSMutableAttributedString()
        var k = 0
        var run = ""
        func flush() {
            if !run.isEmpty { out.append(NSAttributedString(string: run, attributes: typing())) }
            run = ""
        }
        for ch in d.text {
            if ch == attachMark {
                flush()
                if k < d.chips.count, let s = chipString(d.chips[k]) { out.append(s) }
                k += 1
            } else {
                run.append(ch)
            }
        }
        flush()
        return out
    }

    #if os(macOS)
    private func storage(_ v: ComposerNSTextView) -> NSTextStorage { v.textStorage! }
    private func selected(_ v: ComposerNSTextView) -> NSRange { v.selectedRange() }
    private func select(_ r: NSRange) {
        guard let v = view else { return }
        v.setSelectedRange(NSRange(location: min(r.location, v.textStorage!.length), length: 0))
    }
    #else
    private func storage(_ v: ComposerUITextView) -> NSTextStorage { v.textStorage }
    private func selected(_ v: ComposerUITextView) -> NSRange { v.selectedRange }
    private func select(_ r: NSRange) {
        guard let v = view else { return }
        v.selectedRange = NSRange(location: min(r.location, v.textStorage.length), length: 0)
    }
    #endif

    /// After any change: chips that aren't (any more) attachments it has
    /// go, chips back from a pasteboard are drawn again, the text gets its
    /// font and colours (pasted text keeps none of its own), and the
    /// composer hears what it now says.
    fileprivate func textChanged() {
        guard let v = view else { return }
        let st = storage(v)
        var sel = selected(v)
        var edits: [(NSRange, NSAttributedString?)] = []
        st.enumerateAttribute(.attachment, in: NSRange(location: 0, length: st.length)) { val, r, _ in
            guard let a = val as? NSTextAttachment else { return }
            guard let id = ChipAttachment.id(of: a), let s = chipString(id) else {
                edits.append((r, nil))
                return
            }
            if !(a is ChipAttachment) { edits.append((r, s)) }
        }
        if !edits.isEmpty {
            st.beginEditing()
            for (r, s) in edits.reversed() {
                if let s { st.replaceCharacters(in: r, with: s) } else {
                    st.deleteCharacters(in: r)
                    if sel.location > r.location { sel.location -= r.length }
                }
            }
            st.endEditing()
            select(sel)
        }
        restyle()
        report()
    }

    private func restyle() {
        guard let v = view else { return }
        // Not while an input method is composing: its marked text has its own look.
        #if os(macOS)
        if v.hasMarkedText() { return }
        #else
        if v.markedTextRange != nil { return }
        #endif
        let st = storage(v)
        // The text's colours: the commands', and dictated words the recogniser
        // may still change, dimmed (a command among them too).
        var colours = highlighted(st.string).map { ($0, highlight) }
        if dictating, dictVolatile > 0 {
            #if os(macOS)
            let dim = NSColor.tertiaryLabelColor
            #else
            let dim = UIColor.tertiaryLabel
            #endif
            let r = NSRange(location: dictCaret - dictVolatile, length: dictVolatile)
            colours = colours.flatMap { c, colour in
                let end = min(NSMaxRange(c), r.location), start = max(c.location, NSMaxRange(r))
                return [NSRange(location: c.location, length: max(0, end - c.location)), NSRange(location: start, length: max(0, NSMaxRange(c) - start))]
                    .filter { $0.length > 0 }.map { ($0, colour) }
            }
            colours.append((r, dim))
        }
        // Only its own look: pasted text's backgrounds, links and underlines
        // go. It's rich text only to hold the chips. What looks right already
        // is left alone: setting it lays the text out again, all of it, which
        // a long message can't afford at each key.
        let plain = typing()
        // A font the text system put in (for emoji, Chinese) is checked where
        // the text changed, or everywhere for a new font.
        // (A character either side too: what's put in for it may depend on what follows.)
        let text = st.string as NSString
        var edited = NSRange(location: 0, length: text.length)
        if styledFont == font {
            edited = edits.map { r in
                let from = max(0, r.location - 1), to = min(text.length, NSMaxRange(r) + 1)
                return from < to ? text.rangeOfComposedCharacterSequences(for: NSRange(location: from, length: to - from)) : NSRange()
            } ?? NSRange()
        }
        var wrong: [(NSRange, [NSAttributedString.Key: Any])] = []
        func want(_ colour: PlatformColor?, in r: NSRange) {
            guard r.length > 0 else { return }
            var look = plain
            if let colour { look[.foregroundColor] = colour }
            st.enumerateAttributes(in: r) { has, run, _ in
                var run = run
                if Self.looks(has, like: look) {
                    guard let own = has[.font] as? PlatformFont, own != font else { return }
                    run = NSIntersectionRange(run, edited)
                    guard run.length > 0, !Self.puts(own, for: font, in: text.substring(with: run)) else { return }
                }
                var a = look
                if let chip = has[.attachment] { a[.attachment] = chip }
                wrong.append((run, a))
            }
        }
        var at = 0
        for (r, colour) in colours.sorted(by: { $0.0.location < $1.0.location }) where r.location >= at && NSMaxRange(r) <= st.length {
            want(nil, in: NSRange(location: at, length: r.location - at))
            want(colour, in: r)
            at = NSMaxRange(r)
        }
        want(nil, in: NSRange(location: at, length: st.length - at))
        styledFont = font
        edits = nil
        guard !wrong.isEmpty else { return }
        st.beginEditing()
        for (r, a) in wrong { st.setAttributes(a, range: r) }
        st.endEditing()
    }

    /// The font `restyle` last gave the text, and where the text has been
    /// edited since (nil: nowhere).
    private var styledFont: PlatformFont?
    private var edits: NSRange?

    /// Notes an edit: `r`, in the text as it now is, `delta` longer than what was there.
    fileprivate func edited(_ r: NSRange, delta: Int) {
        guard let was = edits else { edits = r; return }
        let end = NSMaxRange(was) <= r.location ? NSMaxRange(was) : NSMaxRange(was) + delta
        let from = min(was.location, r.location)
        edits = NSRange(location: from, length: max(end, NSMaxRange(r)) - from)
    }

    /// Whether text with these attributes looks like `look`, a chip and its font aside.
    private static func looks(_ has: [NSAttributedString.Key: Any], like look: [NSAttributedString.Key: Any]) -> Bool {
        var has = has, look = look
        // (UIKit notes the font asked for beside the one it put in.)
        for k in [NSAttributedString.Key.attachment, .font, .init("NSOriginalFont")] { has[k] = nil; look[k] = nil }
        return (has as NSDictionary).isEqual(look as NSDictionary)
    }

    /// Whether `other` is the font the text system puts in for all of `s`, asked
    /// for `font`. (A digit typed after an emoji has the emoji's, and needn't.)
    private static func puts(_ other: PlatformFont, for font: PlatformFont, in s: String) -> Bool {
        let fixed = NSMutableAttributedString(string: s, attributes: [.font: font])
        let all = NSRange(location: 0, length: fixed.length)
        fixed.fixAttributes(in: all)
        var same = true
        fixed.enumerateAttribute(.font, in: all) { f, _, stop in
            if f as? PlatformFont != other { same = false; stop.pointee = true }
        }
        return same
    }

    fileprivate func report() {
        guard let v = view else { return }
        let st = storage(v)
        var d = ComposerDoc(text: st.string)
        st.enumerateAttribute(.attachment, in: NSRange(location: 0, length: st.length)) { val, _, _ in
            if let a = val as? NSTextAttachment, let id = ChipAttachment.id(of: a) { d.chips.append(id) }
        }
        doc = d
        let r = selected(v)
        onChange(d, r.length == 0 ? r.location : nil)
    }

    // MARK: Pasting and dropping files

    /// Pictures and movies (files, or a picture on its own) become
    /// attachments; other files and folders go in as their paths; text and
    /// chips paste as usual.
    #if os(macOS)
    fileprivate func takeFiles(_ pb: NSPasteboard) -> Bool {
        switch Self.media(pb) {
        case .files(let media, let others):
            if !others.isEmpty { insertSpaced(Self.paths(others)) }
            if !media.isEmpty { onFiles(media) }
        case .image(let png): onImages([png])
        case nil: return false
        }
        return true
    }

    /// Whether takeFiles would take what's on it.
    func takesFiles(_ pb: NSPasteboard) -> Bool { Self.media(pb) != nil }

    /// Paths as they go into the message, one after another.
    static func paths(_ urls: [URL]) -> String {
        urls.map { u in
            let p = u.path(percentEncoded: false)
            return p.count > 1 && p.hasSuffix("/") ? String(p.dropLast()) : p
        }.joined(separator: " ")
    }

    /// Dropped on the conversation, not the text: attached at the end of
    /// the message.
    func dropAtEnd(_ pb: NSPasteboard) -> Bool {
        guard takesFiles(pb) else { return false }
        moveToEnd()
        return takeFiles(pb)
    }

    private enum Media { case files(media: [URL], others: [URL]), image(Data) }

    private static func media(_ pb: NSPasteboard) -> Media? {
        let types = pb.types ?? []
        if types.contains(.rtfd) || types.contains(.string) && !types.contains(.fileURL) { return nil }
        let urls = fileURLs(pb)
        if !urls.isEmpty {
            let media = urls.filter(isMedia)
            return .files(media: media, others: urls.filter { !isMedia($0) })
        }
        if let png = pb.data(forType: .png) { return .image(png) }
        if let tiff = pb.data(forType: .tiff), let rep = NSBitmapImageRep(data: tiff), let png = rep.representation(using: .png, properties: [:]) {
            return .image(png)
        }
        return nil
    }

    private static func fileURLs(_ pb: NSPasteboard) -> [URL] {
        pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL] ?? []
    }

    /// A picture or movie, attached rather than named by its path.
    private static func isMedia(_ url: URL) -> Bool {
        guard !url.hasDirectoryPath, let t = UTType(filenameExtension: url.pathExtension) else { return false }
        return t.conforms(to: .image) || t.conforms(to: .movie)
    }

    /// linkedText of the rich text on a pasteboard.
    static func linkedText(_ pb: NSPasteboard) -> String? {
        guard let a = pb.readObjects(forClasses: [NSAttributedString.self])?.first as? NSAttributedString else { return nil }
        return linkedText(a, plain: pb.string(forType: .string))
    }
    #else
    /// linkedText of the rich text on a pasteboard.
    static func linkedText(_ pb: UIPasteboard) -> String? {
        let kinds: [(UTType, NSAttributedString.DocumentType)] = [(.rtfd, .rtfd), (.rtf, .rtf), (.html, .html)]
        for (type, kind) in kinds {
            guard let d = pb.data(forPasteboardType: type.identifier) else { continue }
            let opts: [NSAttributedString.DocumentReadingOptionKey: Any] = [.documentType: kind, .characterEncoding: String.Encoding.utf8.rawValue]
            guard let a = try? NSAttributedString(data: d, options: opts, documentAttributes: nil) else { return nil }
            return linkedText(a, plain: pb.string)
        }
        return nil
    }
    #endif

    // MARK: Pasting links

    /// Rich text with links in it (a document's title copied from a browser
    /// or a chat) as the message should have it: each link written in
    /// Markdown, `[title](address)`, or as its address when that's what it
    /// says, so the agent gets the link and not only its words. Nil with no
    /// link, or with a chip or picture in it: that pastes as usual. `plain`
    /// is the pasteboard's plain text: when it doesn't end a line, neither
    /// does this (HTML's paragraphs add one).
    nonisolated static func linkedText(_ a: NSAttributedString, plain: String? = nil) -> String? {
        let all = NSRange(location: 0, length: a.length)
        var attached = false
        a.enumerateAttribute(.attachment, in: all) { v, _, stop in
            if v != nil { attached = true; stop.pointee = true }
        }
        if attached { return nil }
        let ns = a.string as NSString
        var out = "", linked = false
        a.enumerateAttribute(.link, in: all) { v, r, _ in
            let text = ns.substring(with: r)
            guard let url = (v as? URL) ?? (v as? String).flatMap({ URL(string: $0) }) else { out += text; return }
            linked = true
            out += markdownLink(text, url)
        }
        guard linked else { return nil }
        if let plain, !plain.hasSuffix("\n") {
            while out.hasSuffix("\n") { out.removeLast() }
        }
        return out
    }

    /// One link, keeping the spaces around its title outside it.
    nonisolated private static func markdownLink(_ text: String, _ url: URL) -> String {
        let address = url.absoluteString
        let title = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let lead = String(text.prefix { $0.isWhitespace })
        let trail = title.isEmpty ? "" : String(text.reversed().prefix { $0.isWhitespace }.reversed())
        let bare = { (s: String) in
            var s = s
            for p in ["https://", "http://", "mailto:"] where s.hasPrefix(p) { s.removeFirst(p.count) }
            if s.hasSuffix("/") { s.removeLast() }
            return s
        }
        if title.isEmpty || bare(title) == bare(address) { return lead + address + trail }
        let escaped = title
            .replacingOccurrences(of: "\\", with: "\\\\")
            .replacingOccurrences(of: "[", with: "\\[")
            .replacingOccurrences(of: "]", with: "\\]")
            .components(separatedBy: .newlines).joined(separator: " ")
        let target = address.replacingOccurrences(of: " ", with: "%20")
            .replacingOccurrences(of: "(", with: "%28").replacingOccurrences(of: ")", with: "%29")
        return lead + "[" + escaped + "](" + target + ")" + trail
    }
}

#if os(macOS)
typealias TextEditActions = NSTextStorageEditActions
#else
typealias TextEditActions = NSTextStorage.EditActions
#endif

extension ComposerTextController: NSTextStorageDelegate {
    nonisolated func textStorage(_ st: NSTextStorage, didProcessEditing mask: TextEditActions, range: NSRange, changeInLength delta: Int) {
        guard mask.contains(.editedCharacters) else { return }
        MainActor.assumeIsolated { edited(range, delta: delta) }
    }
}

#if os(macOS)

// MARK: - Mac

final class ComposerNSTextView: NSTextView {
    weak var controller: ComposerTextController?

    /// NSTextView would take QuickLook's panel over for its own selected
    /// attachments (none: "No items selected"), from the attachments tray's.
    override func acceptsPreviewPanelControl(_ panel: QLPreviewPanel!) -> Bool { false }

    override func paste(_ sender: Any?) {
        if controller?.takeFiles(.general) == true { return }
        if let s = ComposerTextController.linkedText(.general) {
            insertText(s, replacementRange: selectedRange())
            return
        }
        super.paste(sender)
    }

    override func performDragOperation(_ sender: any NSDraggingInfo) -> Bool {
        if sender.draggingSource as? NSTextView !== self, let c = controller, c.takesFiles(sender.draggingPasteboard) {
            // Where it was dropped, not where the cursor was.
            let i = characterIndexForInsertion(at: convert(sender.draggingLocation, from: nil))
            if i != NSNotFound { setSelectedRange(NSRange(location: min(i, textStorage?.length ?? 0), length: 0)) }
            return c.takeFiles(sender.draggingPasteboard)
        }
        return super.performDragOperation(sender)
    }

    override func draggingEntered(_ sender: any NSDraggingInfo) -> NSDragOperation {
        let op = super.draggingEntered(sender)
        if sender.draggingSource as? NSTextView !== self, sender.draggingPasteboard.types?.contains(.fileURL) == true { return .copy }
        return op
    }
}

extension ComposerTextController {
    /// Tests: a text view of its own, made as the composer makes one, with
    /// undo (its window's, which the test keeps).
    func attachTestView() -> (window: NSWindow, view: NSTextView) {
        let tv = ComposerNSTextView(usingTextLayoutManager: false)
        tv.controller = self
        tv.delegate = self
        tv.isRichText = true
        tv.allowsUndo = true
        let w = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 300, height: 100), styleMask: [.titled], backing: .buffered, defer: true)
        w.isReleasedWhenClosed = false
        w.contentView = tv
        view = tv
        return (w, tv)
    }
}

struct ComposerTextView: NSViewRepresentable {
    let controller: ComposerTextController
    /// Changes when the chips' pictures do (numbers, thumbnails, appearance).
    let chipsKey: String
    /// What it says, so SwiftUI measures it again (sizeThatFits) as it
    /// grows: typing changes nothing else it's given.
    let text: String

    func makeCoordinator() -> ComposerTextController { controller }

    func makeNSView(context: Context) -> NSScrollView {
        let tv = ComposerNSTextView(usingTextLayoutManager: false)
        tv.controller = controller
        tv.delegate = context.coordinator
        tv.isRichText = true
        tv.importsGraphics = true
        tv.allowsImageEditing = false
        tv.allowsUndo = true
        tv.drawsBackground = false
        tv.isAutomaticQuoteSubstitutionEnabled = false
        tv.isAutomaticDashSubstitutionEnabled = false
        tv.isAutomaticTextReplacementEnabled = false
        // No Writing Tools button beside the text: it's a message to an agent.
        tv.writingToolsBehavior = .none
        tv.textContainerInset = .zero
        tv.textContainer?.lineFragmentPadding = 0
        tv.textContainer?.widthTracksTextView = true
        tv.isVerticallyResizable = true
        tv.isHorizontallyResizable = false
        tv.autoresizingMask = [.width]
        tv.registerForDraggedTypes([.fileURL, .png, .tiff])
        let sv = NSScrollView()
        sv.drawsBackground = false
        sv.hasVerticalScroller = true
        sv.autohidesScrollers = true
        sv.borderType = .noBorder
        sv.documentView = tv
        controller.placed(tv)
        tv.typingAttributes = controller.typing()
        controller.set(controller.doc)
        return sv
    }

    func updateNSView(_ sv: NSScrollView, context: Context) {
        controller.refresh(chipsKey: chipsKey)
    }

    static func dismantleNSView(_ sv: NSScrollView, coordinator: ComposerTextController) {
        coordinator.gone(sv.documentView as? ComposerNSTextView)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView sv: NSScrollView, context: Context) -> CGSize? {
        guard let tv = sv.documentView as? NSTextView, let lm = tv.layoutManager, let tc = tv.textContainer else { return nil }
        let width = proposal.width ?? 300
        tc.containerSize = NSSize(width: width, height: .greatestFiniteMagnitude)
        lm.ensureLayout(for: tc)
        let line = lm.defaultLineHeight(for: controller.font) + controller.lineSpacing
        var h = lm.usedRect(for: tc).height
        if tv.string.isEmpty || tv.string.hasSuffix("\n") { h = max(h, line) }
        return CGSize(width: width, height: min(max(h, line), line * CGFloat(controller.maxLines)).rounded(.up))
    }
}

extension ComposerTextController: NSTextViewDelegate {
    func textDidChange(_ notification: Notification) { textChanged() }

    func textViewDidChangeSelection(_ notification: Notification) {
        guard let v = view else { return }
        let r = v.selectedRange()
        userMovedCursor(to: r)
        onChange(doc, r.length == 0 ? r.location : nil)
    }

    func textView(_ textView: NSTextView, shouldChangeTextIn affectedCharRange: NSRange, replacementString: String?) -> Bool {
        // Typing while dictating stops it, and then types as usual.
        userEditing()
        return true
    }

    func textDidBeginEditing(_ notification: Notification) { onFocus(true) }
    func textDidEndEditing(_ notification: Notification) { onFocus(false) }

    func textView(_ textView: NSTextView, doCommandBy sel: Selector) -> Bool {
        switch sel {
        case #selector(NSResponder.insertNewline(_:)):
            // Return sends; ⇧↩ (and ⌥↩) start a new line.
            let mods = NSApp.currentEvent?.modifierFlags ?? []
            if mods.contains(.shift) || mods.contains(.option) {
                textView.insertNewlineIgnoringFieldEditor(nil)
            } else if wantsKey(.accept) {
                onKey(.accept)
            } else {
                onSubmit()
            }
            return true
        case #selector(NSResponder.insertTab(_:)):
            if !onTab() { textView.window?.selectNextKeyView(nil) }
            return true
        case #selector(NSResponder.insertBacktab(_:)):
            textView.window?.selectPreviousKeyView(nil)
            return true
        case #selector(NSResponder.cancelOperation(_:)):
            // Esc stops dictating, before anything else it does.
            if onCancel() { return true }
            guard wantsKey(.dismiss) else { return false }
            onKey(.dismiss)
            return true
        case #selector(NSResponder.moveUp(_:)), #selector(NSResponder.moveDown(_:)):
            let k: ComposerKey = sel == #selector(NSResponder.moveUp(_:)) ? .up : .down
            guard wantsKey(k) else { return false }
            onKey(k)
            return true
        default:
            return false
        }
    }
}

#else

// MARK: - iPhone

final class ComposerUITextView: UITextView {
    weak var controller: ComposerTextController?

    /// A picture on its own (no text with it: a web snippet carries both)
    /// is attached; rich text with links in it pastes with their addresses
    /// (linkedText); anything else pastes as usual.
    override func paste(_ sender: Any?) {
        let pb = UIPasteboard.general
        if pb.hasImages, !pb.hasStrings, let images = pb.images, !images.isEmpty {
            controller?.onImages(images.compactMap { img in
                let alpha = img.cgImage.map { ![.none, .noneSkipFirst, .noneSkipLast].contains($0.alphaInfo) } ?? false
                return alpha ? img.pngData() : img.jpegData(compressionQuality: 0.9)
            })
            return
        }
        if let s = ComposerTextController.linkedText(pb) {
            insertText(s)
            return
        }
        super.paste(sender)
    }

    override var keyCommands: [UIKeyCommand]? {
        let tab = UIKeyCommand(input: "\t", modifierFlags: [], action: #selector(tabPressed))
        tab.wantsPriorityOverSystemBehavior = true
        let send = UIKeyCommand(input: "\r", modifierFlags: .command, action: #selector(sendPressed))
        // A hardware keyboard's arrows: only taken when the composer wants
        // them (canPerformAction), else they move the cursor as usual.
        let up = UIKeyCommand(input: UIKeyCommand.inputUpArrow, modifierFlags: [], action: #selector(upPressed))
        let down = UIKeyCommand(input: UIKeyCommand.inputDownArrow, modifierFlags: [], action: #selector(downPressed))
        let accept = UIKeyCommand(input: "\r", modifierFlags: [], action: #selector(acceptPressed))
        let dismiss = UIKeyCommand(input: UIKeyCommand.inputEscape, modifierFlags: [], action: #selector(dismissPressed))
        for c in [up, down, accept, dismiss] { c.wantsPriorityOverSystemBehavior = true }
        return [tab, send, up, down, accept, dismiss]
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        // An input method composing a word has the keys: never taken from it
        // (⌘↩ would send a word not yet committed, Tab take a suggestion).
        if let k = Self.keys[action] { return markedTextRange == nil && (controller?.wantsKey(k) ?? false) }
        if action == #selector(tabPressed) || action == #selector(sendPressed) { return markedTextRange == nil }
        if action == #selector(paste(_:)), UIPasteboard.general.hasImages { return true }
        return super.canPerformAction(action, withSender: sender)
    }

    private static let keys: [Selector: ComposerKey] = [
        #selector(upPressed): .up, #selector(downPressed): .down, #selector(acceptPressed): .accept, #selector(dismissPressed): .dismiss,
    ]

    @objc private func tabPressed() { _ = controller?.onTab() }
    @objc private func sendPressed() { controller?.onSubmit() }
    @objc private func upPressed() { controller?.onKey(.up) }
    @objc private func downPressed() { controller?.onKey(.down) }
    @objc private func acceptPressed() { controller?.onKey(.accept) }
    @objc private func dismissPressed() { controller?.onKey(.dismiss) }
}

struct ComposerTextView: UIViewRepresentable {
    let controller: ComposerTextController
    let chipsKey: String
    /// What it says, so SwiftUI measures it again (sizeThatFits) as it
    /// grows: typing changes nothing else it's given.
    let text: String

    func makeCoordinator() -> ComposerTextController { controller }

    func makeUIView(context: Context) -> ComposerUITextView {
        let tv = ComposerUITextView(usingTextLayoutManager: false)
        tv.controller = controller
        tv.delegate = context.coordinator
        tv.backgroundColor = .clear
        tv.textContainerInset = .zero
        tv.textContainer.lineFragmentPadding = 0
        tv.isScrollEnabled = true
        // The status bar's tap is for what's above it (UIKit scrolls none
        // when two scroll views on screen would take it).
        tv.scrollsToTop = false
        tv.allowsEditingTextAttributes = false
        tv.writingToolsBehavior = .none
        tv.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        controller.placed(tv)
        tv.typingAttributes = controller.typing()
        controller.set(controller.doc)
        return tv
    }

    func updateUIView(_ tv: ComposerUITextView, context: Context) {
        controller.refresh(chipsKey: chipsKey)
    }

    static func dismantleUIView(_ tv: ComposerUITextView, coordinator: ComposerTextController) {
        coordinator.gone(tv)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView tv: ComposerUITextView, context: Context) -> CGSize? {
        let width = proposal.width ?? 300
        let line = controller.font.lineHeight + controller.lineSpacing
        let h = tv.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude)).height
        return CGSize(width: width, height: min(max(h, line), line * CGFloat(controller.maxLines)).rounded(.up))
    }
}

extension ComposerTextController: UITextViewDelegate {
    func textViewDidChange(_ textView: UITextView) { textChanged() }

    func textViewDidChangeSelection(_ textView: UITextView) {
        let r = textView.selectedRange
        userMovedCursor(to: r)
        onChange(doc, r.length == 0 ? r.location : nil)
    }

    func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText text: String) -> Bool {
        // Typing while dictating stops it, and then types as usual.
        userEditing()
        return true
    }

    /// The edit menu (a tap in the box once it has the keyboard) offers the
    /// agent's suggestion, as well as Paste.
    func textView(_ textView: UITextView, editMenuForTextIn range: NSRange, suggestedActions: [UIMenuElement]) -> UIMenu? {
        guard let s = suggestion() else { return nil }
        let use = UIAction(title: "Use Suggestion") { [weak self] _ in self?.onSuggestion(s) }
        return UIMenu(children: [use] + suggestedActions)
    }

    func textViewDidBeginEditing(_ textView: UITextView) { onFocus(true) }
    func textViewDidEndEditing(_ textView: UITextView) { onFocus(false) }
}

#endif
