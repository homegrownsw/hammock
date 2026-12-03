import XCTest
@testable import HammockKit
import CoreGraphics
import ImageIO
import UniformTypeIdentifiers

final class AgentPageImageTests: XCTestCase {
    private func picture(_ w: Int, _ h: Int, alpha: Bool, as type: UTType = .png) -> Data {
        let ctx = CGContext(data: nil, width: w, height: h, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                            bitmapInfo: (alpha ? CGImageAlphaInfo.premultipliedLast : .noneSkipLast).rawValue)!
        ctx.setFillColor(CGColor(red: 0.2, green: 0.4, blue: 0.8, alpha: 1))
        ctx.fill(CGRect(x: 0, y: 0, width: w, height: h))
        let out = NSMutableData()
        let dest = CGImageDestinationCreateWithData(out, type.identifier as CFString, 1, nil)!
        CGImageDestinationAddImage(dest, ctx.makeImage()!, nil)
        XCTAssertTrue(CGImageDestinationFinalize(dest))
        return out as Data
    }

    private func size(_ d: Data) -> (Int, Int) {
        let props = CGImageSourceCopyPropertiesAtIndex(CGImageSourceCreateWithData(d as CFData, nil)!, 0, nil) as! [CFString: Any]
        return (props[kCGImagePropertyPixelWidth] as! Int, props[kCGImagePropertyPixelHeight] as! Int)
    }

    func testABigPictureIsShrunkToWhatThePageShows() throws {
        let small = try XCTUnwrap(AgentWebBridge.pageImage(picture(3200, 1800, alpha: false)))
        XCTAssertEqual(size(small).0, AgentWebBridge.pagePixels)
        XCTAssertEqual(AgentWebBridge.mediaType(small), "image/jpeg")
        // A phone's screenshot, tall: by its height.
        XCTAssertEqual(size(try XCTUnwrap(AgentWebBridge.pageImage(picture(1179, 2556, alpha: false)))).1, AgentWebBridge.pagePixels)
    }

    func testTransparencyKeepsItAPNG() throws {
        let small = try XCTUnwrap(AgentWebBridge.pageImage(picture(2400, 1600, alpha: true)))
        XCTAssertEqual(AgentWebBridge.mediaType(small), "image/png")
    }

    func testSmallPicturesAndGIFsAreSentAsTheyAre() {
        XCTAssertNil(AgentWebBridge.pageImage(picture(1600, 900, alpha: false)))
        XCTAssertNil(AgentWebBridge.pageImage(picture(3000, 2000, alpha: false, as: .gif)))
        XCTAssertNil(AgentWebBridge.pageImage(Data("not a picture".utf8)))
    }
}
