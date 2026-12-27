import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

/// Why a picture was not compared. The window counts them by reason.
public enum PictureFailure: String, Error, CaseIterable, Sendable {
    /// The path could not be opened, or is not a full path.
    case notOpened
    /// The path ends in a link.
    case link
    /// A pipe, a folder or anything else that is not a plain file.
    case notAFile
    /// A folder on the way is a link, so the open file is not at the listed path.
    case moved
    /// Not the file the engine listed, or it changed while it was read.
    case changed
    /// Only in iCloud. It is not downloaded.
    case cloudOnly
    case tooLarge
    /// Broken, empty or of a kind that is not read.
    case unreadable
    case tooManyPixels
    case noPrint
    case timedOut
}

/// The picture in the one form that is measured, and the size of the original as it is shown.
public struct DecodedPicture: @unchecked Sendable {
    public var image: CGImage
    public var pixelWidth: Int
    public var pixelHeight: Int
}

/// Reads one listed picture. Nothing is read before the open file is known to be the listed one, and nothing is
/// ever written. A file that is only in iCloud stays there.
public struct PictureReader: Sendable {
    public static let maxBytes: Int64 = 200 << 20
    public static let maxSide = 30_000
    public static let maxPixels = 200_000_000
    public static let thumbnailSide = 1024
    /// The long side of the one form every picture is brought to before its print is made.
    public static let canvasSide = 299

    var maxBytes: Int64
    /// The person's home. The engine lists paths under it as it is written, also when it is a link.
    var home: String
    /// A seam for tests: runs once, after the first piece of the file was read.
    var duringRead: (@Sendable () -> Void)?

    public init(home: String = NSHomeDirectory()) { maxBytes = Self.maxBytes; self.home = home }
    init(maxBytes: Int64 = PictureReader.maxBytes, home: String = NSHomeDirectory(), duringRead: (@Sendable () -> Void)? = nil) {
        self.maxBytes = maxBytes; self.home = home; self.duringRead = duringRead
    }

    /// The bytes of the listed file, or the reason they were not taken.
    public func read(path: String, identity: PictureFileID) throws -> Data {
        guard path.hasPrefix("/"), !path.utf8.contains(0) else { throw PictureFailure.notOpened }
        // This thread must not make iCloud fetch a file. If that cannot be said, nothing is opened.
        let before = getiopolicy_np(IOPOL_TYPE_VFS_MATERIALIZE_DATALESS_FILES, IOPOL_SCOPE_THREAD)
        guard setiopolicy_np(IOPOL_TYPE_VFS_MATERIALIZE_DATALESS_FILES, IOPOL_SCOPE_THREAD,
                             IOPOL_MATERIALIZE_DATALESS_FILES_OFF) == 0 else { throw PictureFailure.notOpened }
        defer { if before >= 0 { _ = setiopolicy_np(IOPOL_TYPE_VFS_MATERIALIZE_DATALESS_FILES, IOPOL_SCOPE_THREAD, before) } }

        // No link at the end, no wait on a pipe, no handing on to another program.
        let fd = Foundation.open(path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
        guard fd >= 0 else { throw errno == ELOOP ? PictureFailure.link : PictureFailure.notOpened }
        defer { _ = close(fd) }

        var first = stat()
        guard fstat(fd, &first) == 0 else { throw PictureFailure.notOpened }
        try check(first, identity)
        guard let real = Self.path(of: fd), isListed(real, path) else { throw PictureFailure.moved }
        _ = fcntl(fd, F_NOCACHE, 1)

        let size = Int(first.st_size)
        var data = Data(count: size)
        var done = 0
        var told = false
        while done < size {
            let n = data.withUnsafeMutableBytes { raw in
                Foundation.read(fd, raw.baseAddress! + done, min(size - done, 4 << 20))
            }
            if n < 0 && errno == EINTR { continue }
            if n < 0 { throw PictureFailure.notOpened }
            if n == 0 { throw PictureFailure.changed }
            done += n
            if !told { told = true; duringRead?() }
        }
        var second = stat()
        guard fstat(fd, &second) == 0 else { throw PictureFailure.changed }
        try check(second, identity)
        return data
    }

    /// The open file must be a plain file, here on this Mac, with the four values of the list.
    func check(_ s: stat, _ identity: PictureFileID) throws {
        guard s.st_mode & S_IFMT == S_IFREG else { throw PictureFailure.notAFile }
        // SF_DATALESS: the content is only in iCloud.
        guard s.st_flags & 0x4000_0000 == 0 else { throw PictureFailure.cloudOnly }
        guard s.st_size <= maxBytes, identity.size <= maxBytes else { throw PictureFailure.tooLarge }
        let ctime = Int64(s.st_ctimespec.tv_sec) * 1_000_000_000 + Int64(s.st_ctimespec.tv_nsec)
        guard UInt64(UInt32(bitPattern: s.st_dev)) == identity.device, UInt64(s.st_ino) == identity.inode,
              Int64(s.st_size) == identity.size, ctime == identity.ctimeNs else { throw PictureFailure.changed }
    }

    /// The open file is at the listed path. The one difference allowed: the home is itself a link, and the real
    /// path has what the link leads to in its place. A link in any folder below is still refused.
    private func isListed(_ real: String, _ listed: String) -> Bool {
        if real.utf8.elementsEqual(listed.utf8) { return true }
        guard listed.utf8.starts(with: (home + "/").utf8) else { return false }
        var s = stat()
        guard lstat(home, &s) == 0, s.st_mode & S_IFMT == S_IFLNK, let resolved = realpath(home, nil) else { return false }
        defer { free(resolved) }
        let expected = Array(String(cString: resolved).utf8) + listed.utf8.dropFirst(home.utf8.count)
        return real.utf8.elementsEqual(expected)
    }

    private static func path(of fd: Int32) -> String? {
        var buffer = [CChar](repeating: 0, count: Int(MAXPATHLEN))
        guard fcntl(fd, F_GETPATH, &buffer) == 0 else { return nil }
        return String(decoding: buffer.prefix(while: { $0 != 0 }).map { UInt8(bitPattern: $0) }, as: UTF8.self)
    }

    // MARK: Decoding

    /// The kinds that are read, whatever the name says: the content decides which reader of the system runs.
    private static func isPicture(_ type: CFString) -> Bool {
        guard let t = UTType(type as String) else { return false }
        let known: [UTType] = [.jpeg, .png, .tiff, .gif, .bmp, .webP, .heic, .heif, .rawImage]
        return known.contains { t.conforms(to: $0) }
    }

    /// The first picture of the bytes, in one form whatever the file was: the same pixels must give the same
    /// numbers. The size in the header is checked before decoding.
    public func decode(_ data: Data) throws -> DecodedPicture {
        let noCache = [kCGImageSourceShouldCache: false] as CFDictionary
        guard !data.isEmpty, let source = CGImageSourceCreateWithData(data as CFData, noCache),
              let type = CGImageSourceGetType(source), Self.isPicture(type), CGImageSourceGetCount(source) > 0,
              let properties = CGImageSourceCopyPropertiesAtIndex(source, 0, noCache) as? [CFString: Any],
              let width = (properties[kCGImagePropertyPixelWidth] as? NSNumber)?.intValue,
              let height = (properties[kCGImagePropertyPixelHeight] as? NSNumber)?.intValue,
              width > 0, height > 0 else { throw PictureFailure.unreadable }
        guard width <= Self.maxSide, height <= Self.maxSide, width * height <= Self.maxPixels else {
            throw PictureFailure.tooManyPixels
        }
        let turned = ((properties[kCGImagePropertyOrientation] as? NSNumber)?.intValue ?? 1) >= 5
        let shownWidth = turned ? height : width, shownHeight = turned ? width : height

        // Only a RAW file uses the picture inside it, since developing one is slow. Elsewhere that picture can
        // be tiny or left over from before an edit.
        var made: CGImage?
        if UTType(type as String)?.conforms(to: .rawImage) == true, let inside = Self.thumbnail(source, always: false),
           Self.stands(inside, forWidth: shownWidth, height: shownHeight) {
            made = inside
        }
        guard let small = made ?? Self.thumbnail(source, always: true),
              let image = oneForm(small, width: shownWidth, height: shownHeight) else { throw PictureFailure.unreadable }
        return DecodedPicture(image: image, pixelWidth: shownWidth, pixelHeight: shownHeight)
    }

    private static func thumbnail(_ source: CGImageSource, always: Bool) -> CGImage? {
        let options: [CFString: Any] = [
            (always ? kCGImageSourceCreateThumbnailFromImageAlways : kCGImageSourceCreateThumbnailFromImageIfAbsent): true,
            kCGImageSourceThumbnailMaxPixelSize: thumbnailSide,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCache: false,
        ]
        return CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary)
    }

    private static func stands(_ small: CGImage, forWidth width: Int, height: Int) -> Bool {
        let long = max(small.width, small.height)
        guard long >= min(thumbnailSide, max(width, height)) else { return false }
        let a = Double(small.width) / Double(small.height), b = Double(width) / Double(height)
        return abs(a - b) <= 0.02 * b
    }

    /// sRGB, 8 bits, no transparency (see-through parts on white), the long side always `canvas`, smaller
    /// pictures drawn up to it. The short side follows the shape of the original, not of the small picture,
    /// whose own rounding differs from file to file.
    private func oneForm(_ image: CGImage, width: Int, height: Int) -> CGImage? {
        let long = Double(Self.canvasSide), most = Double(max(width, height))
        let w = max(1, Int((Double(width) * long / most).rounded()))
        let h = max(1, Int((Double(height) * long / most).rounded()))
        // Halved while at least twice the canvas, so that the last step is a small one.
        var from = image
        while max(from.width, from.height) >= 2 * Self.canvasSide {
            guard let half = Self.draw(from, width: max(1, from.width / 2), height: max(1, from.height / 2)) else { return nil }
            from = half
        }
        return Self.draw(from, width: w, height: h)
    }

    private static func draw(_ image: CGImage, width: Int, height: Int) -> CGImage? {
        guard let space = CGColorSpace(name: CGColorSpace.sRGB),
              let context = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0,
                                      space: space, bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return nil }
        let all = CGRect(x: 0, y: 0, width: width, height: height)
        context.setFillColor(CGColor(red: 1, green: 1, blue: 1, alpha: 1))
        context.fill(all)
        context.interpolationQuality = .high
        context.draw(image, in: all)
        return context.makeImage()
    }
}
