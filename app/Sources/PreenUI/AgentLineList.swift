import SwiftUI
import PreenKit

/// A list of lines that all have one height, so the place of a line is a multiplication and only the lines near
/// the visible part are built. A lazy stack would lay out every line between here and a far one.
struct AgentLineList<Rows: View, Foot: View, Over: View>: View {
    let total: Int
    /// The line to go to. `place` says where the line of its id stands.
    let jump: AgentRunPage.Jump
    /// Nil scrolls only as far as needed, which is what moving with the keys wants.
    var anchor: UnitPoint? = .center
    let place: (String) -> Int?
    var onTop: (Bool) -> Void = { _ in }
    @ViewBuilder let rows: (Range<Int>) -> Rows
    @ViewBuilder let foot: () -> Foot
    /// Lies over the top of the list; it gets what scrolls back to the top.
    @ViewBuilder let over: (_ toTop: @escaping () -> Void) -> Over

    /// The first line that is drawn, in steps of `step`, so that scrolling does not draw the list again at every point.
    @State private var first = 0
    @State private var target = 0

    private var line: CGFloat { AgentStepRowView.height }
    private let step = 4

    private func start(_ at: Int) -> Int { max(0, at / step * step - step) }

    var body: some View {
        GeometryReader { g in
            let shown = Int((g.size.height / line).rounded(.up)) + 3 * step
            let from = min(first, max(0, total - shown))
            ScrollViewReader { proxy in
                Scroller {
                    VStack(spacing: 0) {
                        Color.clear.frame(height: 1).id("top")
                            .background(GeometryReader { top in
                                let y = top.frame(in: .named("scroller")).minY
                                Color.clear
                                    .onChange(of: y > -8) { _, top in onTop(top) }
                                    .onChange(of: start(Int(max(0, -y) / line))) { _, new in first = new }
                            })
                        VStack(alignment: .leading, spacing: 0) {
                            Color.clear.frame(height: CGFloat(from) * line)
                            rows(from..<min(total, from + shown))
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .frame(height: CGFloat(total) * line, alignment: .top)
                        .background(alignment: .top) {
                            VStack(spacing: 0) {
                                Color.clear.frame(height: CGFloat(target) * line)
                                Color.clear.frame(height: line).id("target")
                            }
                        }
                        foot()
                    }
                    .padding(.horizontal, Gap.sm).padding(.vertical, Gap.xs)
                }
                .onChange(of: jump) { _, to in
                    guard let at = place(to.id) else { return }
                    target = at
                    if anchor != nil { first = start(max(0, at - Int(g.size.height / line / 2))) }
                    // The mark moves first, then the list goes to it.
                    Task { proxy.scrollTo("target", anchor: anchor) }
                }
                .overlay(alignment: .top) { over { proxy.scrollTo("top", anchor: .top) } }
            }
        }
    }
}

extension View {
    /// The card of the pages of a session. With `lines` it ends below its last line, and scrolls when there is less room.
    func agentCard(lines: Int? = nil) -> some View {
        frame(maxHeight: lines.map { max(90, CGFloat($0) * AgentStepRowView.height + 2 * Gap.xs + 1) } ?? nil)
            .environment(\.onCard, true)
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.tile))
            .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).strokeBorder(Palette.hairline))
    }
}
