import Foundation
import Testing

@testable import HammockKit

@Suite struct PreviewKindTests {
    @Test func textIsReadAsText() {
        #expect(PreviewKind.of(Data("let café = 1\n".utf8)) == .text("let café = 1\n"))
        #expect(PreviewKind.of(Data()) == .text(""))
    }

    @Test func anOldEncodingIsStillText() {
        #expect(PreviewKind.of(Data([0x63, 0x61, 0x66, 0xE9, 0x0A])) == .text("caf\u{FFFD}\n"))
    }

    @Test func aPDFIsOne() {
        #expect(PreviewKind.of(Data("%PDF-1.7\n".utf8)) == .pdf)
    }

    @Test(arguments: [Data([0x50, 0x4B, 3, 4, 0, 0]), Data([0, 0, 0, 0x20, 0x66, 0x74, 0x79, 0x70])])
    func otherFilesAreThePreviewers(data: Data) {
        #expect(PreviewKind.of(data) == .other)
    }
}
