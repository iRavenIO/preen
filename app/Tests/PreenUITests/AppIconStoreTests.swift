import AppKit
import Testing
@testable import PreenUI

@Suite struct AppIconStoreTests {
    @Test func anIconIsDrawnBeforeTheWindowGetsIt() throws {
        // Like the icon of a file, this one has no pixels until somebody draws it.
        nonisolated(unsafe) var drawnTimes = 0
        let lazy = NSImage(size: NSSize(width: 32, height: 32), flipped: false) { rect in
            drawnTimes += 1
            NSColor.red.setFill()
            rect.fill()
            return true
        }
        let icon = try #require(AppIconStore.drawn(lazy))
        #expect(drawnTimes == 1)
        #expect(icon.size == NSSize(width: 64, height: 64))
        let picture = try #require(icon.cgImage(forProposedRect: nil, context: nil, hints: nil))
        #expect(picture.width == 128 && picture.height == 128)
        #expect(drawnTimes == 1)
        let middle = try #require(NSBitmapImageRep(cgImage: picture).colorAt(x: 64, y: 64)?.usingColorSpace(.sRGB))
        #expect(middle.redComponent > 0.9 && middle.greenComponent < 0.3 && middle.alphaComponent > 0.99)
    }

    @Test func aFileThatIsNotThereHasNoIcon() async {
        #expect(await AppIconStore.load("/nonexistent/Nothing.app") == nil)
        #expect(AppIconStore.cached("/nonexistent/Nothing.app") == nil)
    }
}
