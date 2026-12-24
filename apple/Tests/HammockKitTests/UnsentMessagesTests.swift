#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import HammockKit

/// A message that didn't go is back in its pane's box, pictures and all,
/// whichever box that is by then.
@MainActor
@Suite(.serialized) final class UnsentMessagesTests {
    private let pane = "pn_unsent"
    private let session: AgentSession
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 600, height: 300), styleMask: [.borderless], backing: .buffered, defer: true)
    private let host = NSHostingView(rootView: AnyView(EmptyView()))

    init() {
        session = AgentSession(paneID: pane, model: AppModel(socketPath: "/nonexistent", clientKind: "test"))
        window.isReleasedWhenClosed = false
        window.contentView = host
        ComposerDrafts.keep(pane, doc: ComposerDoc(), attachments: [])
        UnsentMessages.shared.took(pane)
    }

    private func until(_ what: () -> Bool) async {
        for _ in 0..<200 where !what() {
            host.layoutSubtreeIfNeeded()
            try? await Task.sleep(for: .milliseconds(20))
        }
    }

    /// Another box for the pane.
    private func open() async throws -> ComposerTextController {
        host.rootView = AnyView(EmptyView())
        await until { session.composer == nil }
        host.rootView = AnyView(Composer(session: session).id(UUID()))
        await until { session.composer != nil }
        return try #require(session.composer)
    }

    private func leave() { host.rootView = AnyView(EmptyView()); host.layoutSubtreeIfNeeded() }

    private var picture: Data {
        let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 4, pixelsHigh: 4, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true,
                                   isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
        return rep.representation(using: .png, properties: [:])!
    }

    /// Sends it with a picture, not connected, and leaves before it fails.
    private func sendAndLeave(_ text: String) async throws -> ComposerDoc {
        let box = try await open()
        box.set(ComposerDoc(plain: text))
        box.onImages([picture])
        await until { box.doc.chips.count == 1 }
        let sent = box.doc
        try #require(sent.chips.count == 1)
        box.onSubmit()
        leave()
        await until { session.sendError != nil }
        try #require(session.sendError != nil)
        return sent
    }

    @Test func comesBackAfterYouLeft() async throws {
        let sent = try await sendAndLeave("look at this")
        let box = try await open()
        await until { !box.doc.isBlank }
        #expect(box.doc == sent)
        await until { ComposerDrafts.kept(pane).attachments.count == 1 }
        #expect(ComposerDrafts.kept(pane).attachments.first?.data == picture)
        #expect(UnsentMessages.shared.byPane[pane] == nil)
    }

    @Test func waitsThroughTheAppQuitting() async throws {
        let sent = try await sendAndLeave("look at this")
        await until { UnsentMessages.shared.byPane[pane] != nil }
        let next = UnsentMessages()
        next.restore(pane)
        #expect(next.byPane[pane]?.doc == sent)
        #expect(next.byPane[pane]?.attachments.map(\.data) == [picture])
    }

    @Test func waitsForWhatYouTypedSince() async throws {
        let box = try await open()
        box.set(ComposerDoc(plain: "typed since"))
        UnsentMessages.shared.add(pane, .init(doc: ComposerDoc(plain: "didn't go"), attachments: []))
        try await Task.sleep(for: .milliseconds(100))
        #expect(box.doc.text == "typed since")
        box.set(ComposerDoc())
        await until { !box.doc.isBlank }
        #expect(box.doc.text == "didn't go")
    }

    @Test func severalComeBackInOrder() {
        UnsentMessages.shared.add(pane, .init(doc: ComposerDoc(plain: "one"), attachments: []))
        UnsentMessages.shared.add(pane, .init(doc: ComposerDoc(plain: "two"), attachments: []))
        #expect(UnsentMessages.shared.byPane[pane]?.doc.text == "one\n\ntwo")
    }
}
#endif
