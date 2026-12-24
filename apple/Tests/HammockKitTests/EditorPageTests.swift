import Foundation
import Testing
@testable import HammockKit

@Suite struct EditorPageTests {
    private let page = URL(fileURLWithPath: "/Applications/Hammock.app/Contents/Resources/editor.html")

    @Test func onlyTheBundledPageCounts() {
        #expect(EditorBridge.isPage(page, page))
        #expect(EditorBridge.isPage(URL(string: "file:///Applications/Hammock.app/Contents/Resources/editor.html#x"), page))
        #expect(EditorBridge.isPage(URL(string: "file:///Applications/Hammock.app/Contents/Resources/./editor.html"), page))
        for s in ["file:///Applications/Hammock.app/Contents/Resources/other.html", "file:///tmp/editor.html",
                  "https://example.com/editor.html", "about:blank", "data:text/html,hi"] {
            #expect(!EditorBridge.isPage(URL(string: s), page), "\(s)")
        }
        #expect(!EditorBridge.isPage(nil, page))
    }

    /// Refused edits are given up once the buffer comes again, unless it was
    /// the pane's computer that couldn't be reached.
    @MainActor @Test func refusedEditsAreKeptWhileTheirComputerIsOffline() async throws {
        let mac = QuietMac()
        let m = try await mac.connected()
        defer { m.stop() }
        let s = EditorSession(paneID: "p", model: m)
        s.resync(discardLocal: true)
        #expect(s.discardLocal)
        s.apply(.with { $0.snapshot = true })
        #expect(!s.discardLocal)
        mac.offline = true
        s.resync(discardLocal: true)
        for _ in 0 ..< 500 where s.discardLocal { try await Task.sleep(for: .milliseconds(10)) }
        #expect(!s.discardLocal)
    }

    @Test func previewImagePaths() {
        #expect(PreviewImageHandler.path(for: URL(string: "hammock-file://local/Users/me/app/docs/shot.png")) == "/Users/me/app/docs/shot.png")
        #expect(PreviewImageHandler.path(for: URL(string: "hammock-file://local/Users/me/app/My%20Shot.JPG")) == "/Users/me/app/My Shot.JPG")
        for s in ["hammock-file://local/Users/me/app/../notes.png", "hammock-file://elsewhere/Users/me/a.png",
                  "file:///Users/me/a.png", "https://example.com/a.png"] {
            #expect(PreviewImageHandler.path(for: URL(string: s)) == nil, "\(s)")
        }
    }
}
