import CoreGraphics
import CryptoKit
import Foundation
import ImageIO
import Testing
import UniformTypeIdentifiers
@testable import PreenKit

// Every picture here is drawn by the test. Every file is in a temporary folder.

private final class Folder {
    let path: String
    init() {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("preen-pictures-\(UUID().uuidString)")
        try! FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        var buffer = [CChar](repeating: 0, count: Int(MAXPATHLEN))
        _ = realpath(url.path, &buffer)
        path = String(decoding: buffer.prefix(while: { $0 != 0 }).map { UInt8(bitPattern: $0) }, as: UTF8.self)
    }
    deinit { try? FileManager.default.removeItem(atPath: path) }
    func file(_ name: String, _ data: Data) -> String {
        let p = path + "/" + name
        try! data.write(to: URL(fileURLWithPath: p))
        return p
    }
}

private func identity(_ path: String) -> PictureFileID {
    var s = stat()
    precondition(lstat(path, &s) == 0)
    return PictureFileID(device: UInt64(UInt32(bitPattern: s.st_dev)), inode: s.st_ino, size: s.st_size,
                         ctimeNs: Int64(s.st_ctimespec.tv_sec) * 1_000_000_000 + Int64(s.st_ctimespec.tv_nsec))
}

private func input(_ path: String, id: String? = nil, shot: String = "") -> PictureInput {
    PictureInput(id: id ?? path, path: path, identity: identity(path), shot: shot)
}

private func failure(_ body: () throws -> Void) -> PictureFailure? {
    do { try body(); return nil } catch { return error as? PictureFailure }
}

private struct Random {
    var state: UInt64
    mutating func next() -> Double {
        state &+= 0x9E37_79B9_7F4A_7C15
        var z = state
        z = (z ^ (z >> 30)) &* 0xBF58_476D_1CE4_E5B9
        z = (z ^ (z >> 27)) &* 0x94D0_49BB_1331_11EB
        return Double((z ^ (z >> 31)) % 1_000_000) / 1_000_000
    }
}

private func context(_ width: Int, _ height: Int) -> CGContext {
    CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
              space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
}

/// Six kinds of scene, drawn the same way for the same number.
private func scene(_ kind: Int, width: Int = 1200, height: Int = 900) -> CGImage {
    let c = context(width, height)
    var r = Random(state: UInt64(kind) * 977 + 5)
    let w = Double(width), h = Double(height)
    func color() -> CGColor { CGColor(red: r.next(), green: r.next(), blue: r.next(), alpha: 1) }
    let ends = [color(), color()] as CFArray
    let gradient = CGGradient(colorsSpace: CGColorSpace(name: CGColorSpace.sRGB)!, colors: ends, locations: [0, 1])!
    c.drawLinearGradient(gradient, start: .zero, end: CGPoint(x: kind % 2 == 0 ? w : 0, y: h), options: [])
    switch kind % 6 {
    case 0:
        for _ in 0..<14 {
            c.setFillColor(color())
            c.fillEllipse(in: CGRect(x: r.next() * w, y: r.next() * h, width: 60 + r.next() * 260, height: 60 + r.next() * 260))
        }
    case 1:
        for i in 0..<9 {
            c.setFillColor(color())
            c.fill(CGRect(x: Double(i) * w / 9, y: 0, width: w / 18, height: h * (0.2 + 0.8 * r.next())))
        }
    case 2:
        for _ in 0..<8 {
            c.setFillColor(color())
            c.move(to: CGPoint(x: r.next() * w, y: r.next() * h))
            c.addLine(to: CGPoint(x: r.next() * w, y: r.next() * h))
            c.addLine(to: CGPoint(x: r.next() * w, y: r.next() * h))
            c.fillPath()
        }
    case 3:
        // Rows of dark blocks, like lines of text.
        c.setFillColor(CGColor(red: 0.96, green: 0.95, blue: 0.9, alpha: 1))
        c.fill(CGRect(x: 60, y: 60, width: w - 120, height: h - 120))
        c.setFillColor(CGColor(red: 0.1, green: 0.1, blue: 0.12, alpha: 1))
        for row in 0..<22 {
            var x = 100.0
            while x < w - 160 {
                let word = 20 + r.next() * 90
                c.fill(CGRect(x: x, y: 90 + Double(row) * (h - 180) / 22, width: word, height: 16))
                x += word + 18
            }
        }
    case 4:
        // Noise in blocks.
        for x in stride(from: 0, to: width, by: 24) {
            for y in stride(from: 0, to: height, by: 24) {
                let v = r.next()
                c.setFillColor(CGColor(red: v, green: v * 0.8, blue: 1 - v, alpha: 1))
                c.fill(CGRect(x: x, y: y, width: 24, height: 24))
            }
        }
    default:
        for i in stride(from: 12, to: 0, by: -1) {
            c.setFillColor(color())
            let s = Double(i) / 12
            c.fillEllipse(in: CGRect(x: w * 0.6 - w * s / 2, y: h * 0.4 - h * s / 2, width: w * s, height: h * s))
        }
    }
    return c.makeImage()!
}

private let photoScenes = 12

/// Drawings that stand in for photos: soft light, shadows, many small things, a face, a landscape. Scenes 6 and
/// 7 have the colours of 4 and 5 arranged another way; 8 to 11 are two arrangements, each in two colourings.
private func photo(_ kind: Int, width: Int = 1200, height: Int = 900) -> CGImage {
    let c = context(width, height)
    let w = Double(width), h = Double(height)
    let space = CGColorSpace(name: CGColorSpace.sRGB)!
    func rgb(_ r: Double, _ g: Double, _ b: Double, _ a: Double = 1) -> CGColor { CGColor(red: r, green: g, blue: b, alpha: a) }
    func sky(_ top: CGColor, _ bottom: CGColor) {
        let g = CGGradient(colorsSpace: space, colors: [top, bottom] as CFArray, locations: [0, 1])!
        c.drawLinearGradient(g, start: CGPoint(x: 0, y: h), end: .zero, options: [])
    }
    func glow(_ x: Double, _ y: Double, _ radius: Double, _ color: CGColor) {
        let g = CGGradient(colorsSpace: space, colors: [color, color.copy(alpha: 0)!] as CFArray, locations: [0, 1])!
        let at = CGPoint(x: x * w, y: y * h)
        c.drawRadialGradient(g, startCenter: at, startRadius: 0, endCenter: at, endRadius: radius * h, options: [])
    }
    func oval(_ x: Double, _ y: Double, _ rx: Double, _ ry: Double, _ color: CGColor, shadow: Bool = false) {
        c.saveGState()
        if shadow { c.setShadow(offset: CGSize(width: w / 50, height: -h / 40), blur: h / 30, color: rgb(0, 0, 0, 0.6)) }
        c.setFillColor(color)
        c.fillEllipse(in: CGRect(x: (x - rx) * w, y: (y - ry) * h, width: 2 * rx * w, height: 2 * ry * h))
        c.restoreGState()
    }
    func box(_ x: Double, _ y: Double, _ bw: Double, _ bh: Double, _ color: CGColor, shadow: Bool = false) {
        c.saveGState()
        if shadow { c.setShadow(offset: CGSize(width: w / 40, height: -h / 40), blur: h / 25, color: rgb(0, 0, 0, 0.55)) }
        c.setFillColor(color)
        c.fill(CGRect(x: x * w, y: y * h, width: bw * w, height: bh * h))
        c.restoreGState()
    }
    func hill(_ points: [(Double, Double)], _ color: CGColor) {
        c.setFillColor(color)
        c.move(to: .zero)
        for p in points { c.addLine(to: CGPoint(x: p.0 * w, y: p.1 * h)) }
        c.addLine(to: CGPoint(x: w, y: 0))
        c.fillPath()
    }
    var random = Random(state: UInt64(kind) &* 7919 &+ 11)
    func many(_ count: Int, _ size: Double, _ colors: [CGColor], in area: CGRect) {
        for i in 0..<count {
            let x = area.minX + random.next() * area.width, y = area.minY + random.next() * area.height
            let r = size * (0.5 + random.next())
            oval(x, y, r, r * w / h, colors[i % colors.count], shadow: true)
        }
    }
    let warm = [rgb(0.8, 0.2, 0.15), rgb(0.95, 0.6, 0.1), rgb(0.9, 0.85, 0.3)]
    let cool = [rgb(0.15, 0.3, 0.7), rgb(0.2, 0.6, 0.55), rgb(0.6, 0.4, 0.75)]
    let whole = CGRect(x: 0, y: 0, width: 1, height: 1)

    switch kind {
    case 0:  // A sunset.
        sky(rgb(0.25, 0.2, 0.45), rgb(0.98, 0.6, 0.3))
        glow(0.7, 0.42, 0.35, rgb(1, 0.95, 0.7))
        oval(0.7, 0.42, 0.06, 0.08, rgb(1, 0.95, 0.75))
        box(0, 0, 1, 0.3, rgb(0.12, 0.1, 0.2))
        for i in 0..<14 { box(0.55 + random.next() * 0.3, 0.02 + Double(i) * 0.019, 0.04 + random.next() * 0.08, 0.006, rgb(1, 0.7, 0.4)) }
    case 1:  // A landscape with mountains, a lake and trees.
        sky(rgb(0.35, 0.6, 0.9), rgb(0.85, 0.92, 1))
        hill([(0, 0.55), (0.22, 0.82), (0.38, 0.55), (0.58, 0.9), (0.8, 0.5), (1, 0.7)], rgb(0.4, 0.45, 0.55))
        hill([(0, 0.45), (0.3, 0.55), (0.6, 0.38), (1, 0.48)], rgb(0.2, 0.45, 0.2))
        box(0, 0, 1, 0.22, rgb(0.2, 0.4, 0.6))
        many(18, 0.018, [rgb(0.05, 0.3, 0.1), rgb(0.1, 0.38, 0.12)], in: CGRect(x: 0, y: 0.24, width: 1, height: 0.1))
        oval(0.18, 0.88, 0.09, 0.04, rgb(1, 1, 1, 0.9))
    case 2:  // A face.
        sky(rgb(0.55, 0.65, 0.6), rgb(0.3, 0.38, 0.36))
        oval(0.5, 0.05, 0.3, 0.22, rgb(0.15, 0.2, 0.45), shadow: true)
        oval(0.5, 0.58, 0.19, 0.33, rgb(0.25, 0.15, 0.08), shadow: true)
        oval(0.5, 0.52, 0.16, 0.29, rgb(0.9, 0.72, 0.58))
        for x in [0.44, 0.56] {
            oval(x, 0.58, 0.028, 0.022, rgb(1, 1, 1))
            oval(x, 0.58, 0.012, 0.018, rgb(0.2, 0.15, 0.1))
            box(x - 0.035, 0.62, 0.07, 0.012, rgb(0.3, 0.18, 0.1))
        }
        oval(0.5, 0.49, 0.018, 0.05, rgb(0.8, 0.6, 0.48))
        oval(0.5, 0.38, 0.06, 0.022, rgb(0.7, 0.3, 0.3))
    case 3:  // Things on a table.
        sky(rgb(0.82, 0.8, 0.76), rgb(0.62, 0.58, 0.52))
        box(0, 0, 1, 0.34, rgb(0.45, 0.28, 0.15))
        box(0.14, 0.25, 0.16, 0.42, rgb(0.15, 0.45, 0.4), shadow: true)
        oval(0.5, 0.33, 0.13, 0.15, rgb(0.75, 0.15, 0.1), shadow: true)
        oval(0.47, 0.37, 0.03, 0.03, rgb(1, 0.6, 0.55, 0.8))
        box(0.68, 0.22, 0.2, 0.18, rgb(0.9, 0.88, 0.8), shadow: true)
        oval(0.78, 0.5, 0.06, 0.09, rgb(0.95, 0.75, 0.1), shadow: true)
    case 4:  // Many small warm things on light cloth.
        sky(rgb(0.93, 0.91, 0.86), rgb(0.8, 0.76, 0.7))
        many(90, 0.025, warm, in: whole)
    case 5:  // Many small cool things on dark cloth.
        sky(rgb(0.16, 0.17, 0.2), rgb(0.07, 0.07, 0.1))
        many(70, 0.03, cool, in: whole)
    case 6:  // The colours of 4, another way: three large things.
        sky(rgb(0.93, 0.91, 0.86), rgb(0.8, 0.76, 0.7))
        oval(0.25, 0.65, 0.17, 0.23, warm[0], shadow: true)
        box(0.5, 0.15, 0.38, 0.3, warm[1], shadow: true)
        oval(0.72, 0.72, 0.1, 0.13, warm[2], shadow: true)
    case 7:  // The colours of 5, another way: rows of blocks.
        sky(rgb(0.16, 0.17, 0.2), rgb(0.07, 0.07, 0.1))
        for i in 0..<5 {
            for j in 0..<3 { box(0.06 + Double(i) * 0.19, 0.1 + Double(j) * 0.3, 0.12, 0.2, cool[(i + j) % 3], shadow: true) }
        }
    case 8, 9:  // A house by a tree, by day and by night.
        let night = kind == 9
        sky(night ? rgb(0.03, 0.04, 0.15) : rgb(0.45, 0.7, 0.95), night ? rgb(0.12, 0.1, 0.25) : rgb(0.85, 0.93, 1))
        box(0, 0, 1, 0.25, night ? rgb(0.05, 0.12, 0.08) : rgb(0.4, 0.65, 0.25))
        box(0.15, 0.2, 0.32, 0.34, night ? rgb(0.2, 0.15, 0.2) : rgb(0.9, 0.8, 0.6), shadow: true)
        c.setFillColor(night ? rgb(0.15, 0.05, 0.05) : rgb(0.7, 0.2, 0.15))
        c.move(to: CGPoint(x: 0.12 * w, y: 0.54 * h))
        c.addLine(to: CGPoint(x: 0.31 * w, y: 0.76 * h))
        c.addLine(to: CGPoint(x: 0.5 * w, y: 0.54 * h))
        c.fillPath()
        for x in [0.2, 0.34] { box(x, 0.34, 0.08, 0.1, night ? rgb(1, 0.85, 0.3) : rgb(0.3, 0.45, 0.6)) }
        box(0.71, 0.22, 0.04, 0.26, rgb(0.3, 0.2, 0.1))
        oval(0.73, 0.56, 0.13, 0.18, night ? rgb(0.04, 0.15, 0.1) : rgb(0.2, 0.5, 0.2), shadow: true)
        oval(0.85, 0.86, 0.04, 0.055, night ? rgb(0.9, 0.9, 0.95) : rgb(1, 0.9, 0.3))
    default:  // Fruit on a plate, in two colourings.
        let other = kind == 11
        sky(other ? rgb(0.2, 0.35, 0.55) : rgb(0.75, 0.65, 0.5), other ? rgb(0.1, 0.18, 0.3) : rgb(0.55, 0.45, 0.32))
        oval(0.5, 0.45, 0.36, 0.34, other ? rgb(0.75, 0.8, 0.85) : rgb(0.96, 0.95, 0.9), shadow: true)
        for (i, at) in [(0.38, 0.5), (0.55, 0.57), (0.62, 0.4), (0.45, 0.33)].enumerated() {
            oval(at.0, at.1, 0.09, 0.12, (other ? cool : warm)[i % 3], shadow: true)
            oval(at.0 - 0.03, at.1 + 0.04, 0.02, 0.025, rgb(1, 1, 1, 0.55))
        }
    }
    // Uneven light, as in a photo.
    glow(0.3, 0.8, 0.9, rgb(1, 1, 1, 0.12))
    return c.makeImage()!
}

private func encode(_ image: CGImage, _ type: UTType = .png, quality: Double? = nil, orientation: Int? = nil,
                    frames: [CGImage] = []) -> Data {
    let data = NSMutableData()
    let d = CGImageDestinationCreateWithData(data, type.identifier as CFString, 1 + frames.count, nil)!
    var options: [CFString: Any] = [:]
    if let quality { options[kCGImageDestinationLossyCompressionQuality] = quality }
    if let orientation { options[kCGImagePropertyOrientation] = orientation }
    for frame in [image] + frames { CGImageDestinationAddImage(d, frame, options as CFDictionary) }
    precondition(CGImageDestinationFinalize(d))
    return data as Data
}

private func scaled(_ image: CGImage, _ factor: Double) -> CGImage {
    let c = context(Int(Double(image.width) * factor), Int(Double(image.height) * factor))
    c.interpolationQuality = .high
    c.draw(image, in: CGRect(x: 0, y: 0, width: c.width, height: c.height))
    return c.makeImage()!
}

private func brightness(_ image: CGImage, _ by: Double) -> CGImage {
    let c = context(image.width, image.height)
    let all = CGRect(x: 0, y: 0, width: image.width, height: image.height)
    c.draw(image, in: all)
    c.setFillColor(CGColor(red: by > 0 ? 1 : 0, green: by > 0 ? 1 : 0, blue: by > 0 ? 1 : 0, alpha: abs(by)))
    c.fill(all)
    return c.makeImage()!
}

private func shifted(_ image: CGImage, _ by: Double) -> CGImage {
    let c = context(image.width, image.height)
    c.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))
    c.draw(image, in: CGRect(x: Double(image.width) * by, y: Double(image.height) * by,
                             width: Double(image.width), height: Double(image.height)))
    return c.makeImage()!
}

/// A header that says 100000 by 100000, with almost nothing behind it.
private func hugePNG() -> Data {
    func crc(_ bytes: [UInt8]) -> UInt32 {
        var c: UInt32 = 0xFFFF_FFFF
        for b in bytes { c ^= UInt32(b); for _ in 0..<8 { c = c & 1 == 1 ? 0xEDB8_8320 ^ (c >> 1) : c >> 1 } }
        return c ^ 0xFFFF_FFFF
    }
    func big(_ v: UInt32) -> [UInt8] { [UInt8(v >> 24), UInt8(v >> 16 & 255), UInt8(v >> 8 & 255), UInt8(v & 255)] }
    func chunk(_ name: String, _ body: [UInt8]) -> [UInt8] {
        let typed = Array(name.utf8) + body
        return big(UInt32(body.count)) + typed + big(crc(typed))
    }
    var out: [UInt8] = [137, 80, 78, 71, 13, 10, 26, 10]
    out += chunk("IHDR", big(100_000) + big(100_000) + [8, 2, 0, 0, 0])
    out += chunk("IDAT", [0x78, 0x9C, 0x63, 0, 0, 0, 1, 0, 1])
    out += chunk("IEND", [])
    return Data(out)
}

// MARK: The reader

@Suite struct PictureReaderTests {
    private let folder = Folder()
    let reader = PictureReader()
    let bytes = encode(scene(0, width: 80, height: 60))

    @Test func readsTheListedFile() throws {
        let p = folder.file("a.png", bytes)
        #expect(try reader.read(path: p, identity: identity(p)) == bytes)
    }

    @Test func refusesALink() {
        let p = folder.file("a.png", bytes)
        let link = folder.path + "/l.png"
        try! FileManager.default.createSymbolicLink(atPath: link, withDestinationPath: p)
        #expect(failure { _ = try reader.read(path: link, identity: identity(p)) } == .link)
    }

    @Test func refusesALinkInAParentFolder() {
        try! FileManager.default.createDirectory(atPath: folder.path + "/real", withIntermediateDirectories: false)
        let p = folder.file("real/a.png", bytes)
        try! FileManager.default.createSymbolicLink(atPath: folder.path + "/via", withDestinationPath: folder.path + "/real")
        #expect(failure { _ = try reader.read(path: folder.path + "/via/a.png", identity: identity(p)) } == .moved)
    }

    /// A home that is a link, as made: `home` leads to `real`.
    private func linkedHome() -> (PictureReader, String) {
        let home = folder.path + "/home", real = folder.path + "/real"
        try! FileManager.default.createDirectory(atPath: real + "/other", withIntermediateDirectories: true)
        try! FileManager.default.createSymbolicLink(atPath: home, withDestinationPath: real)
        return (PictureReader(home: home), home)
    }

    @Test func readsUnderAHomeThatIsALink() throws {
        let (reader, home) = linkedHome()
        _ = folder.file("real/other/a.png", bytes)
        let p = home + "/other/a.png"
        #expect(try reader.read(path: p, identity: identity(p)) == bytes)
        // Without that home the same path is still a link on the way.
        #expect(failure { _ = try PictureReader(home: folder.path + "/nobody").read(path: p, identity: identity(p)) } == .moved)
    }

    @Test func refusesALinkBelowAHomeThatIsALink() {
        let (reader, home) = linkedHome()
        _ = folder.file("real/other/a.png", bytes)
        try! FileManager.default.createSymbolicLink(atPath: folder.path + "/real/via", withDestinationPath: folder.path + "/real/other")
        let p = home + "/via/a.png"
        #expect(failure { _ = try reader.read(path: p, identity: identity(p)) } == .moved)
    }

    @Test(.timeLimit(.minutes(1))) func refusesAPipeWithoutWaiting() {
        let p = folder.path + "/pipe.png"
        precondition(mkfifo(p, 0o600) == 0)
        #expect(failure { _ = try reader.read(path: p, identity: identity(p)) } == .notAFile)
    }

    @Test func refusesAFolder() {
        let p = folder.path + "/dir.png"
        try! FileManager.default.createDirectory(atPath: p, withIntermediateDirectories: false)
        #expect(failure { _ = try reader.read(path: p, identity: identity(p)) } == .notAFile)
    }

    @Test func refusesAFileChangedSinceTheList() {
        let p = folder.file("a.png", bytes)
        let listed = identity(p)
        let other = folder.file("b.png", bytes)
        try! FileManager.default.removeItem(atPath: p)
        try! FileManager.default.moveItem(atPath: other, toPath: p)
        #expect(failure { _ = try reader.read(path: p, identity: listed) } == .changed)
    }

    @Test func refusesEachWrongValue() {
        let p = folder.file("a.png", bytes)
        let real = identity(p)
        var wrong = [real, real, real, real]
        wrong[0].device += 1; wrong[1].inode += 1; wrong[2].size += 1; wrong[3].ctimeNs += 1
        for listed in wrong {
            #expect(failure { _ = try reader.read(path: p, identity: listed) } == .changed)
        }
    }

    @Test func refusesAFileChangedDuringTheRead() {
        let p = folder.file("a.png", bytes)
        let listed = identity(p)
        // Same size, other bytes: only the change time tells.
        let changing = PictureReader(duringRead: {
            usleep(10_000)
            let h = FileHandle(forWritingAtPath: p)!
            try! h.write(contentsOf: Data([1, 2, 3, 4]))
            try! h.close()
        })
        #expect(failure { _ = try changing.read(path: p, identity: listed) } == .changed)
    }

    @Test func refusesAFileOverTheLimit() throws {
        let p = folder.file("a.png", bytes)
        let small = PictureReader(maxBytes: Int64(bytes.count - 1))
        #expect(failure { _ = try small.read(path: p, identity: identity(p)) } == .tooLarge)
        // The real limit, with a file that takes no room.
        let big = folder.file("big.png", Data())
        let h = try FileHandle(forWritingTo: URL(fileURLWithPath: big))
        try h.truncate(atOffset: UInt64(PictureReader.maxBytes) + 1)
        try h.close()
        #expect(failure { _ = try reader.read(path: big, identity: identity(big)) } == .tooLarge)
    }

    @Test func refusesAFileThatIsOnlyInTheCloud() {
        var s = stat()
        s.st_mode = S_IFREG
        s.st_flags = 0x4000_0000
        let listed = PictureFileID(device: 0, inode: 0, size: 0, ctimeNs: 0)
        #expect(failure { try reader.check(s, listed) } == .cloudOnly)
    }

    @Test func refusesAPathThatIsNotFull() {
        let listed = PictureFileID(device: 0, inode: 0, size: 0, ctimeNs: 0)
        #expect(failure { _ = try reader.read(path: "a.png", identity: listed) } == .notOpened)
        #expect(failure { _ = try reader.read(path: "/tmp/a\u{0}b", identity: listed) } == .notOpened)
    }

    @Test func leavesOutBrokenAndEmptyPictures() {
        #expect(failure { _ = try reader.decode(Data()) } == .unreadable)
        #expect(failure { _ = try reader.decode(Data("not a picture".utf8)) } == .unreadable)
        #expect(failure { _ = try reader.decode(bytes.prefix(20)) } == .unreadable)
    }

    @Test func leavesOutAHeaderThatClaimsFarTooMuch() {
        // The system reader gives no size for so little data; either way nothing is decoded.
        let got = failure { _ = try reader.decode(hugePNG()) }
        #expect(got == .tooManyPixels || got == .unreadable)
    }

    @Test func leavesOutTooManyPixelsAndTooLongASide() {
        func grey(_ width: Int, _ height: Int) -> Data {
            encode(CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
                             space: CGColorSpaceCreateDeviceGray(), bitmapInfo: CGImageAlphaInfo.none.rawValue)!.makeImage()!)
        }
        #expect(failure { _ = try reader.decode(grey(PictureReader.maxSide + 1, 2)) } == .tooManyPixels)
        #expect(failure { _ = try reader.decode(grey(14_200, 14_200)) } == .tooManyPixels)
    }

    @Test func makesASmallPictureAndKeepsTheSizeOfTheOriginal() throws {
        let p = try reader.decode(encode(scene(1)))
        #expect(p.image.width == PictureReader.canvasSide && p.image.height == PictureReader.canvasSide * 3 / 4)
        #expect(p.pixelWidth == 1200 && p.pixelHeight == 900)
    }

    @Test func turnsARotatedPicture() throws {
        let p = try reader.decode(encode(scene(1), .jpeg, orientation: 6))
        #expect(p.pixelWidth == 900 && p.pixelHeight == 1200)
        #expect(p.image.height > p.image.width)
    }

    @Test func takesTheFirstPictureOfSeveral() throws {
        let data = encode(scene(0, width: 100, height: 80), .gif,
                          frames: [scene(1, width: 100, height: 80), scene(2, width: 100, height: 80)])
        let p = try reader.decode(data)
        #expect(p.pixelWidth == 100 && p.pixelHeight == 80)
    }
}

// MARK: Comparing

/// The first pixel as two numbers, and an optional wait that never ends on its own.
private final class FakePrint: PicturePrinting, @unchecked Sendable {
    let hangHeight: Int
    let gate = DispatchSemaphore(value: 0)
    let began = DispatchSemaphore(value: 0)
    init(hangHeight: Int = -1) { self.hangHeight = hangHeight }
    func vector(of image: CGImage) throws -> [Float] {
        if image.height == hangHeight { began.signal(); gate.wait() }
        return [Float(image.width), Float(image.height)]
    }
}

private final class Counts: @unchecked Sendable {
    private let lock = NSLock()
    private var all: [[Int]] = []
    func add(_ a: Int, _ b: Int) { lock.withLock { all.append([a, b]) } }
    var seen: [[Int]] { lock.withLock { all } }
}

private func printed(_ id: String, _ vector: [Float], shot: String = "", pixels: Int = 10, size: Int64 = 100,
                     modified: Date? = nil, digest: String? = nil) -> PicturePrinted {
    let input = PictureInput(id: id, path: "/p/\(id)", identity: PictureFileID(device: 1, inode: 1, size: size, ctimeNs: 1),
                             shot: shot, modified: modified)
    return PicturePrinted(input: input, pixelWidth: pixels, pixelHeight: 1, vector: vector, digest: Data((digest ?? id).utf8))
}

private func ids(_ groups: [PictureGroup]) -> [[String]] { groups.map { $0.members.map(\.id).sorted() } }

@Suite struct PictureGroupTests {
    @Test func aChainDoesNotJoinTwoScenes() throws {
        let chain = [printed("a", [0, 0]), printed("b", [0.8, 0]), printed("c", [1.6, 0])]
        let got = try PictureCompare.groups(chain, threshold: 1)
        #expect(ids(got) == [["a", "b"]])
    }

    @Test func theClosestPairIsJoinedFirst() throws {
        let line = [printed("a", [0, 0]), printed("b", [0.9, 0]), printed("c", [1.2, 0])]
        #expect(ids(try PictureCompare.groups(line, threshold: 1)) == [["b", "c"]])
    }

    @Test func overTheBoundOfPairsNothingWrongIsJoined() throws {
        let all = (0..<40).map { printed(String(format: "%02d", $0), [Float($0) * 0.3, 0]) }
        for most in [1, 3, 1000] {
            let got = try PictureCompare.groups(all, threshold: 1, maxPairs: most)
            #expect(!got.isEmpty)
            for group in got {
                let places = group.members.map { Int($0.id)! }
                #expect(places.max()! - places.min()! <= 3)
            }
            #expect(try PictureCompare.groups(all.reversed(), threshold: 1, maxPairs: most) == got)
        }
    }

    @Test func theOrderOfTheInputDoesNotMatter() throws {
        let all = [printed("a", [0, 0]), printed("b", [0.8, 0]), printed("c", [1.6, 0]), printed("d", [9, 0]),
                   printed("e", [9.5, 0])]
        let first = try PictureCompare.groups(all, threshold: 1)
        #expect(ids(first) == [["a", "b"], ["d", "e"]])
        for order in [[4, 3, 2, 1, 0], [2, 0, 4, 1, 3], [1, 2, 3, 4, 0]] {
            #expect(try PictureCompare.groups(order.map { all[$0] }, threshold: 1) == first)
        }
    }

    @Test func oneShotIsNeverAPair() throws {
        let pair = [printed("a.dng", [0, 0], shot: "s"), printed("a.jpg", [0, 0], shot: "s")]
        #expect(try PictureCompare.groups(pair, threshold: 1).isEmpty)
        let equal = [printed("a", [0, 0], shot: "s", digest: "x"), printed("b", [0, 0], shot: "s", digest: "x")]
        #expect(try PictureCompare.groups(equal, threshold: 1).isEmpty)
        let third = try PictureCompare.groups(pair + [printed("z", [0.1, 0])], threshold: 1)
        #expect(ids(third) == [["a.dng", "z"]])
    }

    @Test func equalFilesAreMarked() throws {
        let got = try PictureCompare.groups(
            [printed("a", [0, 0], digest: "x"), printed("b", [0.5, 0]), printed("c", [0, 0], digest: "x")], threshold: 1)
        #expect(ids(got) == [["a", "b", "c"]])
        #expect(got[0].members.filter(\.sameFile).map(\.id).sorted() == ["a", "c"])
    }

    @Test func severalSetsOfEqualFilesAreNumbered() throws {
        let got = try PictureCompare.groups(
            [printed("a", [0, 0], pixels: 40, digest: "x"), printed("b", [0, 0], pixels: 40, digest: "x"),
             printed("c", [0.2, 0], pixels: 20, digest: "y"), printed("d", [0.2, 0], pixels: 20, digest: "y"),
             printed("e", [0.1, 0], pixels: 5)], threshold: 1)
        let group = try #require(got.first)
        #expect(group.members.map { $0.sameFile ? FilesText.sameFileMark($0, in: group) : "" }
                == ["Same file 1", "Same file 1", "Same file 2", "Same file 2", ""])
        let one = try PictureCompare.groups([printed("a", [0], digest: "x"), printed("b", [0], digest: "x")], threshold: 1)[0]
        #expect(FilesText.sameFileMark(one.members[0], in: one) == "Same file")
    }

    @Test func pairsOverTheBoundAreSaid() throws {
        let all = (0..<40).map { printed(String(format: "%02d", $0), [Float($0) * 0.3, 0]) }
        #expect(try PictureCompare.join(all, threshold: 1, maxPairs: 3).capped)
        #expect(try !PictureCompare.join(all, threshold: 1, maxPairs: 1000).capped)
    }

    @Test func suggestsPixelsThenSizeThenNewestThenPath() throws {
        let old = Date(timeIntervalSince1970: 1), new = Date(timeIntervalSince1970: 2)
        func keep(_ a: PicturePrinted, _ b: PicturePrinted) throws -> String {
            try PictureCompare.groups([a, b], threshold: 1)[0].keep
        }
        #expect(try keep(printed("a", [0], pixels: 10, size: 900), printed("b", [0], pixels: 20, size: 1)) == "b")
        #expect(try keep(printed("a", [0], size: 1, modified: new), printed("b", [0], size: 2, modified: old)) == "b")
        #expect(try keep(printed("a", [0], modified: old), printed("b", [0], modified: new)) == "b")
        #expect(try keep(printed("b", [0]), printed("a", [0])) == "a")
    }

    @Test(.timeLimit(.minutes(2))) func twentyThousandPicturesInTime() throws {
        var r = Random(state: 1)
        let all = (0..<20_000).map { i -> PicturePrinted in
            var v = (0..<768).map { _ in Float(r.next() - 0.5) }
            let length = v.reduce(0) { $0 + $1 * $1 }.squareRoot()
            v = v.map { $0 / length }
            return printed(String(i), v)
        }
        let start = ContinuousClock.now
        let got = try PictureCompare.groups(all, threshold: PictureCompare.threshold)
        let took = ContinuousClock.now - start
        var usage = rusage()
        getrusage(RUSAGE_SELF, &usage)
        #expect(got.isEmpty, "20000 pictures of 768 numbers: \(took), peak memory of the test process \(usage.ru_maxrss >> 20) MB")
        #expect(took < .seconds(60))
    }
}

/// The height a picture of 100 by 60 has in the one form, which the fake waits on.
private let hangingHeight = Int((Double(PictureReader.canvasSide) * 0.6).rounded())

@Suite struct PictureCompareTests {
    private let folder = Folder()

    private func picture(_ name: String, width: Int) -> PictureInput {
        input(folder.file(name, encode(scene(0, width: width, height: 60))))
    }

    private func compare(_ print: FakePrint, limit: Duration = .seconds(10)) -> PictureCompare {
        var c = PictureCompare(printing: print)
        c.timeLimit = limit
        c.stragglers = PictureStragglers()
        c.threshold = 1
        return c
    }

    @Test func comparesAndCountsAndTellsProgress() async throws {
        let a = picture("a.png", width: 80), b = picture("b.png", width: 80), other = picture("c.png", width: 120)
        let broken = input(folder.file("d.png", Data("no".utf8)))
        var gone = picture("e.png", width: 80)
        gone.identity.ctimeNs += 1
        let before = try FileManager.default.contentsOfDirectory(atPath: folder.path).sorted()
        let marks = before.map { identity(folder.path + "/" + $0) }
        let counts = Counts()
        let grouping = Counts()
        let got = try await compare(FakePrint()).run([a, b, other, broken, gone], progress: { counts.add($0, $1) },
                                                     grouping: { grouping.add(counts.seen.count, 0) })
        #expect(grouping.seen == [[5, 0]] && !got.capped)
        #expect(ids(got.groups) == [[a.id, b.id].sorted()])
        #expect(got.groups[0].members.filter(\.sameFile).count == 2)
        #expect(got.compared == 3)
        #expect(got.failures == [.unreadable: 1, .changed: 1])
        #expect(got.notCompared == 2)
        #expect(counts.seen == [[1, 5], [2, 5], [3, 5], [4, 5], [5, 5]])
        // Nothing is written beside the pictures, and no picture is touched.
        #expect(try FileManager.default.contentsOfDirectory(atPath: folder.path).sorted() == before)
        #expect(before.map { identity(folder.path + "/" + $0) } == marks)
    }

    @Test(.timeLimit(.minutes(1))) func aFileThatHangsIsLeftOut() async throws {
        let print = FakePrint(hangHeight: hangingHeight)
        defer { print.gate.signal() }
        let c = compare(print, limit: .milliseconds(1500))
        let got = try await c.run([picture("a.png", width: 100), picture("b.png", width: 80)])
        #expect(got.failures == [.timedOut: 1])
        #expect(got.compared == 1)
        #expect(c.stragglers.left == 1)
        print.gate.signal()
        for _ in 0..<500 where c.stragglers.left != 0 { try await Task.sleep(for: .milliseconds(10)) }
        #expect(c.stragglers.left == 0)
    }

    @Test(.timeLimit(.minutes(1))) func tooManyHangingFilesEndTheRun() async throws {
        let print = FakePrint(hangHeight: hangingHeight)
        defer { for _ in 0..<8 { print.gate.signal() } }
        var c = compare(print, limit: .milliseconds(500))
        c.maxLeftBehind = 1
        let all = (0..<4).map { picture("h\($0).png", width: 100) }
        let counts = Counts()
        await #expect(throws: PictureCompareError()) { try await c.run(all) { counts.add($0, $1) } }
        #expect(counts.seen.count == 2)
    }

    @Test(.timeLimit(.minutes(1))) func cancelEndsAtOnce() async throws {
        let print = FakePrint(hangHeight: hangingHeight)
        defer { print.gate.signal() }
        let c = compare(print, limit: .seconds(120))
        let all = [picture("a.png", width: 100), picture("b.png", width: 80)]
        let task = Task { try await c.run(all) }
        await withCheckedContinuation { (c: CheckedContinuation<Void, Never>) in
            DispatchQueue.global().async {
                if print.began.wait(timeout: .now() + 60) == .timedOut { Issue.record("the read never began") }
                c.resume()
            }
        }
        let start = ContinuousClock.now
        task.cancel()
        await #expect(throws: CancellationError.self) { _ = try await task.value }
        #expect(ContinuousClock.now - start < .seconds(50))
    }
}

// MARK: The wire

@Suite struct PictureWireTests {
    @Test func readsTheFieldsOfAPictureWithoutRounding() throws {
        let json = """
        {"id":"i1","path":"/a.jpg","group":"similar-photos","shot":"s1","live":true,\
        "file_id":{"device":16777234,"inode":18446744073709551615,"size":60000,"ctime_ns":1766500000123456789}}
        """
        let item = try JSONDecoder().decode(ItemBody.self, from: Data(json.utf8))
        #expect(item.files.fileID == PictureFileID(device: 16_777_234, inode: .max, size: 60_000,
                                                   ctimeNs: 1_766_500_000_123_456_789))
        #expect(item.files.shot == "s1" && item.files.live)
        #expect(PictureInput(item)?.shot == "s1")
        #expect(PictureInput(ItemBody(id: "x")) == nil)
    }

    @Test func writesTheScanAndThePlan() throws {
        func object(_ r: EngineRequest) throws -> [String: Any] {
            try JSONSerialization.jsonObject(with: r.encoded(id: "1")) as! [String: Any]
        }
        let scan = try object(.scanImages(folder: "/f", minSize: 10_000_000, recentDays: 7))
        #expect(scan["min_size"] as? Int == 10_000_000 && scan["recent_days"] as? Int == 7)
        #expect(scan["type"] as? String == "scan" && scan["images"] as? Bool == true && scan["folder"] as? String == "/f")
        #expect(scan["modules"] as? [String] == ["files"])
        let plan = try object(.planSimilar(session: "s", groups: [SimilarGroup(keep: ["a"], remove: ["b"])],
                                           confirmed: ["b": true]))
        #expect(Set(plan.keys) == ["type", "request_id", "session", "similar", "confirmed"])
        #expect((plan["similar"] as? [[String: [String]]]) == [["keep": ["a"], "remove": ["b"]]])
    }
}

// MARK: The real feature print

private func visionWorks() -> Bool { (try? VisionPicturePrint().vector(of: scene(0, width: 64, height: 64))) != nil }

private func distance(_ a: [Float], _ b: [Float]) -> Float {
    zip(a, b).reduce(0) { $0 + ($1.0 - $1.1) * ($1.0 - $1.1) }.squareRoot()
}

private func measure(_ data: Data, _ reader: PictureReader = PictureReader(),
                     _ printing: VisionPicturePrint = VisionPicturePrint()) throws -> [Float] {
    try printing.vector(of: reader.decode(data).image)
}

/// A JPEG that carries another picture as its embedded one, as after an edit that left the old one.
private func withThumbnail(_ image: CGImage) -> Data {
    let data = NSMutableData()
    let d = CGImageDestinationCreateWithData(data, UTType.jpeg.identifier as CFString, 1, nil)!
    CGImageDestinationAddImage(d, image, [kCGImageDestinationEmbedThumbnail: true,
                                          kCGImageDestinationLossyCompressionQuality: 1.0] as CFDictionary)
    precondition(CGImageDestinationFinalize(d))
    return data as Data
}

private func sameContent(_ image: CGImage) -> [(String, Data)] {
    [("png", encode(image)), ("tiff", encode(image, .tiff)), ("heic 1", encode(image, .heic, quality: 1)),
     ("jpeg 1", encode(image, .jpeg, quality: 1)), ("jpeg 1 with a thumbnail", withThumbnail(image))]
}

private func changed(_ image: CGImage) -> [(String, Data)] {
    let w = image.width, h = image.height
    let crop = image.cropping(to: CGRect(x: w / 50, y: h / 50, width: w - w / 25, height: h - h / 25))!
    func jpeg(_ i: CGImage) -> Data { encode(i, .jpeg, quality: 0.95) }
    return [("scale 50", jpeg(scaled(image, 0.5))), ("scale 25", jpeg(scaled(image, 0.25))),
            ("quality 0.4", encode(image, .jpeg, quality: 0.4)), ("crop 4", jpeg(crop)),
            ("lighter", jpeg(brightness(image, 0.1))), ("darker", jpeg(brightness(image, -0.1))),
            ("shift 2", jpeg(shifted(image, 0.02))), ("heic", encode(image, .heic)), ("png", encode(image))]
}

// Vision counts a little differently on each kind of Mac. Measured on Apple silicon and on GitHub's Intel Mac: the same
// content is at most 0.034 and 0.050 apart, the two closest scenes 0.527 and 0.534. So one threshold, 0.35, fits both.
@Suite(.serialized, .disabled(if: SharedMac.on, "the distances depend on the Mac")) struct PictureThresholdTests {
    @Test(.enabled(if: visionWorks(), "Vision makes no feature print here"), .timeLimit(.minutes(3)))
    func equalContentIsAtAlmostNoDistance() throws {
        // Without loss the pixels are the same. JPEG and HEIC at quality 1 still change them a little (under one
        // step of 255 on average), and the print moves by up to 0.05 for that.
        var largest: [String: Float] = [:]
        defer { print("picture distances, same content: \(largest.sorted { $0.key < $1.key }.map { "\($0.key) \($0.value)" })") }
        for kind in 0..<photoScenes {
            let image = photo(kind)
            let original = try measure(encode(image))
            for (name, data) in sameContent(image) {
                let d = distance(original, try measure(data))
                largest[name] = max(largest[name] ?? 0, d)
                #expect(d < (name == "png" || name == "tiff" ? 0.001 : 0.06), "scene \(kind) \(name): \(d)")
            }
        }
    }

    @Test(.enabled(if: visionWorks(), "Vision makes no feature print here"), .timeLimit(.minutes(3)))
    func theThresholdSitsBelowTwoScenes() throws {
        var lines: [String] = []
        var base: [[Float]] = []
        var matched: [String: Int] = [:]
        var farthest: Float = 0
        var total = 0
        for kind in 0..<photoScenes {
            let image = photo(kind)
            let original = try measure(encode(image, .jpeg, quality: 0.95))
            base.append(original)
            for (name, data) in changed(image) {
                let d = distance(original, try measure(data))
                lines.append("scene \(kind) \(name): \(d)")
                total += 1
                farthest = max(farthest, d)
                matched[name, default: 0] += d <= PictureCompare.threshold ? 1 : 0
            }
        }
        var other: (Float, String) = (.infinity, "")
        for i in base.indices {
            for j in (i + 1)..<base.count {
                let d = distance(base[i], base[j])
                lines.append("scenes \(i) and \(j): \(d)")
                if d < other.0 { other = (d, "scenes \(i) and \(j)") }
            }
        }
        // Noise against noise is reported and does not set the limit: it is no photo.
        let noise = distance(try measure(encode(scene(4))), try measure(encode(scene(10))))
        // Ours is the distance Vision gives.
        let printing = VisionPicturePrint()
        let a = try printing.observation(of: photo(0)), b = try printing.observation(of: photo(1))
        var theirs: Float = 0
        try a.computeDistance(&theirs, to: b)
        #expect(abs(theirs - distance(try printing.vector(of: photo(0)), try printing.vector(of: photo(1)))) < 0.001)

        let all = matched.values.reduce(0, +)
        for (name, n) in matched.sorted(by: { $0.key < $1.key }) { lines.append("within: \(name) \(n) of \(photoScenes)") }
        lines.append("largest variant distance \(farthest)")
        lines.append("smallest distance of two scenes \(other.0) (\(other.1))")
        lines.append("two noise pictures \(noise)")
        lines.append("threshold \(PictureCompare.threshold): \(all) of \(total) variants are within it")
        print("picture distances, threshold:\n\(lines.joined(separator: "\n"))")
        #expect(PictureCompare.threshold <= other.0 * 0.75, "\(lines.joined(separator: "\n"))")
        #expect(PictureCompare.threshold <= 0.35)
        #expect(all * 10 >= total * 8)
    }

    @Test(.enabled(if: visionWorks(), "Vision makes no feature print here"))
    func aDifferenceAtTheEdgeIsSeen() throws {
        // A wide picture: a crop to a square would not see its ends.
        let wide = photo(1, width: 1600, height: 600)
        let c = context(1600, 600)
        c.draw(wide, in: CGRect(x: 0, y: 0, width: 1600, height: 600))
        c.setFillColor(CGColor(red: 0.05, green: 0.05, blue: 0.05, alpha: 1))
        c.fill(CGRect(x: 0, y: 0, width: 300, height: 600))
        #expect(distance(try measure(encode(wide)), try measure(encode(c.makeImage()!))) > 0.04)
    }
}
