import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Overview summary lays its cards out in columns. SwiftUI asks for the ideal size too, with no width or a width
/// without end; the layout must give a finite size then and never trap.
@MainActor
struct MasonryLayoutTests {
    private func cards() -> some View {
        MasonryLayout(minColumn: 380, spacing: 12) {
            ForEach(0..<5, id: \.self) { i in
                Text("Card \(i)").frame(maxWidth: .infinity, minHeight: 60 + CGFloat(i) * 10).background(Color.gray)
            }
        }
    }

    private func finite(_ s: CGSize) -> Bool { s.width.isFinite && s.height.isFinite && s.width >= 0 && s.height >= 0 }

    @Test func theIdealSizeInAStackIsFinite() {
        let host = NSHostingView(rootView: VStack(alignment: .leading) { cards() })
        #expect(finite(host.fittingSize))
    }

    @Test func theIdealSizeInAScrollViewWithAFixedFrameIsFinite() {
        let host = NSHostingView(rootView: ScrollView { cards() }.frame(width: 900, height: 600))
        #expect(finite(host.fittingSize))
        host.frame = NSRect(x: 0, y: 0, width: 900, height: 600)
        host.layoutSubtreeIfNeeded()
        #expect(finite(host.fittingSize))
    }

    @Test func aNarrowAndAZeroWidthAreFinite() {
        for w: CGFloat in [0, 1, 200, 5000] {
            let host = NSHostingView(rootView: cards().frame(width: w))
            #expect(finite(host.fittingSize), "width \(w)")
        }
    }
}
