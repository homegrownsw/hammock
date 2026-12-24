import CoreGraphics
import Foundation
import ImageIO
import Testing
import UniformTypeIdentifiers
@testable import HammockKit

/// A Group's picture made ready to send (GroupPictureFile).
struct GroupPictureFileTests {
    /// A picture of noise, which compresses badly, as a photo's detail does.
    private func picture(_ w: Int, _ h: Int, alpha: Bool, type: UTType, orientation: Int = 1) throws -> Data {
        let info = alpha ? CGImageAlphaInfo.premultipliedLast : .noneSkipLast
        let ctx = try #require(CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4,
                                         space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: info.rawValue))
        let bytes = try #require(ctx.data).bindMemory(to: UInt32.self, capacity: w * h)
        var seed: UInt32 = 1
        for i in 0 ..< w * h {
            seed = seed &* 1_664_525 &+ 1_013_904_223
            bytes[i] = alpha && i % 2 == 0 ? 0 : seed | 0xFF00_0000
        }
        let out = NSMutableData()
        let dst = try #require(CGImageDestinationCreateWithData(out, type.identifier as CFString, 1, nil))
        CGImageDestinationAddImage(dst, try #require(ctx.makeImage()), [kCGImagePropertyOrientation: orientation] as CFDictionary)
        #expect(CGImageDestinationFinalize(dst))
        return out as Data
    }

    private func read(_ d: Data) throws -> (type: String, width: Int, height: Int) {
        let src = try #require(CGImageSourceCreateWithData(d as CFData, nil))
        let img = try #require(CGImageSourceCreateImageAtIndex(src, 0, nil))
        return (CGImageSourceGetType(src).map { $0 as String } ?? "", img.width, img.height)
    }

    @Test func aPhotoIsSentSmall() throws {
        let photo = try picture(4000, 3000, alpha: false, type: .jpeg)
        let sent = try #require(GroupPictureFile.prepared(photo))
        #expect(try read(sent) == (UTType.jpeg.identifier, 512, 384))
        #expect(sent.count < 1 << 20)
    }

    @Test func aPhotoTakenUprightStaysUpright() throws {
        let sent = try #require(GroupPictureFile.prepared(try picture(800, 600, alpha: false, type: .jpeg, orientation: 6)))
        let r = try read(sent)
        #expect((r.width, r.height) == (384, 512))
    }

    @Test func aSeeThroughPictureStaysSo() throws {
        let sent = try #require(GroupPictureFile.prepared(try picture(64, 64, alpha: true, type: .png)))
        #expect(try read(sent) == (UTType.png.identifier, 64, 64))
    }

    @Test func whatIsNotAPictureIsRefused() {
        #expect(GroupPictureFile.prepared(Data("not a picture".utf8)) == nil)
    }
}
