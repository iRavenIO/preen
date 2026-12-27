import SwiftUI
import Testing

@Suite @MainActor
struct LongWordsTests {
    private func width(_ view: some View) throws -> Double {
        let r = ImageRenderer(content: view)
        r.scale = 1
        return Double(try #require(r.cgImage).width)
    }

    @Test func bodyTextIsAboutHalfAsLongAgain() throws {
        let text = Text("Select an app to uninstall it. Choose Reset to remove only its data.")
            .font(.system(size: 13)).fixedSize()
        let ratio = try width(text.longWords()) / width(text)
        #expect(ratio > 1.35 && ratio < 1.65, "\(ratio)")
    }
}
