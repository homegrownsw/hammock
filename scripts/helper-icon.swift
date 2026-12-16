// Renders a helper app's icon: Hammock's (or β's) icon with a badge in its
// lower right showing what the helper is (a globe for the browser, a phone
// for the simulator…), so 1Password's Add Browser, System Settings' privacy
// lists and Activity Monitor show which part of Hammock it is.
// Usage: swift scripts/helper-icon.swift BASE_1024.png SF_SYMBOL HEX_COLOUR OUT.icns
// (scripts/helper-icon.sh caches them; scripts/embed-mac-helpers.sh uses it.)
import AppKit

let args = CommandLine.arguments
guard args.count == 5, let base = NSImage(contentsOfFile: args[1]),
      let colourValue = UInt32(args[3], radix: 16) else {
    FileHandle.standardError.write("usage: helper-icon.swift BASE_1024.png SF_SYMBOL HEX_COLOUR OUT.icns\n".data(using: .utf8)!)
    exit(2)
}
let symbol = args[2], out = args[4]
let colour = NSColor(srgbRed: CGFloat(colourValue >> 16 & 0xFF) / 255, green: CGFloat(colourValue >> 8 & 0xFF) / 255,
                     blue: CGFloat(colourValue & 0xFF) / 255, alpha: 1)

func render(_ px: Int) -> Data {
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: px, pixelsHigh: px, bitsPerSample: 8, samplesPerPixel: 4,
                               hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    rep.size = NSSize(width: px, height: px)
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    NSGraphicsContext.current?.imageInterpolation = .high
    let s = CGFloat(px)
    base.draw(in: NSRect(x: 0, y: 0, width: s, height: s))
    // The badge: a white disc in the tile's lower right corner, wholly inside
    // the tile (the middle 824 of 1024, its corners rounded), shadow and all:
    // anything outside it, and macOS shows the icon shrunk in a grey tile.
    let d = s * 0.30
    let disc = NSRect(x: s * 0.87 - d, y: s * 0.13, width: d, height: d)
    NSGraphicsContext.saveGraphicsState()
    let shadow = NSShadow()
    shadow.shadowColor = NSColor.black.withAlphaComponent(0.35)
    shadow.shadowBlurRadius = s * 0.012
    shadow.shadowOffset = NSSize(width: 0, height: -s * 0.004)
    shadow.set()
    NSColor.white.setFill()
    NSBezierPath(ovalIn: disc).fill()
    NSGraphicsContext.restoreGraphicsState()
    // The symbol, in the tile's colour, in the middle of the disc.
    let config = NSImage.SymbolConfiguration(pointSize: d * 0.5, weight: .semibold)
    if let img = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)?.withSymbolConfiguration(config) {
        let tinted = NSImage(size: img.size, flipped: false) { r in
            img.draw(in: r)
            colour.set()
            r.fill(using: .sourceAtop)
            return true
        }
        let fit = min(d * 0.56 / img.size.width, d * 0.56 / img.size.height)
        let w = img.size.width * fit, h = img.size.height * fit
        tinted.draw(in: NSRect(x: disc.midX - w / 2, y: disc.midY - h / 2, width: w, height: h))
    } else {
        FileHandle.standardError.write("no SF Symbol named \(symbol)\n".data(using: .utf8)!)
        exit(1)
    }
    NSGraphicsContext.restoreGraphicsState()
    return rep.representation(using: .png, properties: [:])!
}

let set = URL(fileURLWithPath: NSTemporaryDirectory()).appendingPathComponent("helper-\(getpid()).iconset")
try? FileManager.default.removeItem(at: set)
try FileManager.default.createDirectory(at: set, withIntermediateDirectories: true)
for pt in [16, 32, 128, 256, 512] {
    try render(pt).write(to: set.appendingPathComponent("icon_\(pt)x\(pt).png"))
    try render(pt * 2).write(to: set.appendingPathComponent("icon_\(pt)x\(pt)@2x.png"))
}
let p = Process()
p.executableURL = URL(fileURLWithPath: "/usr/bin/iconutil")
p.arguments = ["-c", "icns", set.path, "-o", out]
try p.run()
p.waitUntilExit()
try? FileManager.default.removeItem(at: set)
exit(p.terminationStatus)
