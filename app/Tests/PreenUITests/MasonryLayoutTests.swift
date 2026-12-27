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

    /// A figure that grows by a line must not move a card to the other side, and neither must a card that arrives.
    @Test func aCardThatGrowsByALineStaysInItsColumn() async throws {
        let sides = [0, 1, 1, 0]
        func frames(_ heights: [CGFloat], sides: [Int]) async throws -> [CGRect] {
            let seen = Seen()
            let view = MasonryLayout(minColumn: 270, spacing: 16, maxColumns: 2) {
                ForEach(heights.indices, id: \.self) { i in
                    Color.gray.frame(height: heights[i])
                        .onGeometryChange(for: CGRect.self) { $0.frame(in: .global) } action: { seen.frames[i] = $0 }
                        .masonryColumn(sides[i])
                }
            }
            let host = NSHostingView(rootView: view.frame(width: 800))
            let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 800, height: 900), styleMask: .borderless, backing: .buffered, defer: false)
            window.isReleasedWhenClosed = false
            window.contentView = host
            defer { window.close() }
            for _ in 0..<100 where seen.frames.count < heights.count {
                host.layoutSubtreeIfNeeded()
                try await Task.sleep(for: .milliseconds(10))
            }
            return try heights.indices.map { try #require(seen.frames[$0]) }
        }
        let before = try await frames([100, 90, 60, 80], sides: sides)
        // Under the shortest column the last card would change sides here.
        let after = try await frames([180, 90, 60, 80], sides: sides)
        #expect(before.map(\.minX) == after.map(\.minX))
        #expect(Set(before.map(\.minX)).count == 2)
        #expect(after[3].minX == after[0].minX && after[2].minX == after[1].minX)
        // The card grew: what stands under it moves down with it, and the other side does not move.
        #expect(abs(after[3].minY - before[3].minY) == 80 && after[2].minY == before[2].minY)
    }

    @Test func everyKindOfCardHasASideOfItsOwnAndBothSidesAreUsed() {
        let kinds: [OverviewCard.Kind] = [.ready, .threats, .network, .look, .apps, .leftovers, .memory, .startup, .system]
        let sides = kinds.map(OverviewCardStyle.column)
        #expect(sides.filter { $0 == 0 }.count == 4 && sides.filter { $0 == 1 }.count == 5)
        #expect(OverviewCardStyle.largeFilesColumn == 0)
    }

    @MainActor private final class Seen { var frames: [Int: CGRect] = [:] }

    @Test func aNarrowAndAZeroWidthAreFinite() {
        for w: CGFloat in [0, 1, 200, 5000] {
            let host = NSHostingView(rootView: cards().frame(width: w))
            #expect(finite(host.fittingSize), "width \(w)")
        }
    }
}
