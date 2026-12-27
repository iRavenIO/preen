import SwiftUI

/// The bar at the bottom of a page: a line above it on the page's own ground, the words at the left and the buttons at
/// the right, the main one last. It is 64 high, and higher only where its buttons need a line of their own. A button is never cut and no word breaks onto another
/// line: `BottomBar(first:second:)` leaves the second line out where it does not fit.
struct BottomBar<Sentence: View, Actions: View>: View {
    /// The least width the words need beside the buttons.
    var room: CGFloat = 120
    @ViewBuilder var sentence: Sentence
    @ViewBuilder var actions: Actions

    private var words: some View {
        VStack(alignment: .leading, spacing: Gap.xxs) { sentence }.lineLimit(1)
    }

    private var buttons: some View { HStack(spacing: Gap.sm) { actions }.fixedSize() }

    var body: some View {
        // Where the words would have no room beside the buttons, the buttons stand on a line of their own.
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Gap.m) {
                words.frame(minWidth: room, idealWidth: room, maxWidth: .infinity, alignment: .leading)
                buttons
            }
            // 64, and higher only where the words need a third line, as the caption under the choice.
            .padding(.vertical, Gap.s)
            .frame(minHeight: Metrics.bottomBar)
            VStack(spacing: Gap.s) {
                words.frame(maxWidth: .infinity, alignment: .leading)
                buttons.frame(maxWidth: .infinity, alignment: .trailing)
            }
            .padding(.vertical, Gap.m)
        }
        .padding(.horizontal, Metrics.pageEdge)
        .background(Palette.base)
        .overlay(alignment: .top) { Rectangle().fill(Palette.hairline).frame(height: 1) }
        .accessibilityElement(children: .contain)
        .recordFrame("bottom-bar")
    }
}

extension BottomBar where Sentence == BarLines {
    /// `help` says more under the pointer and to the screen reader, as the purgeable space beside the free space. `short`
    /// says the first line in fewer words where the whole of it does not fit.
    init(first: String, second: String? = nil, short: String? = nil, help: String? = nil, @ViewBuilder actions: () -> Actions) {
        self.init(sentence: { BarLines(first, second: second, short: short, help: help) }, actions: actions)
    }
}

/// The words of the bar: a strong line, and a small one under it where both fit.
struct BarLines: View {
    let first: String
    let second: String?
    let short: String?
    let help: String?

    init(_ first: String, second: String? = nil, short: String? = nil, help: String? = nil) {
        self.first = first; self.second = second; self.short = short; self.help = help
    }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            if let second {
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    strong(first)
                    Text(second).font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit().lineLimit(1)
                }
            }
            strong(first)
            if let short { strong(short) }
        }
        .help(help ?? "")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([first, second, help].compactMap { $0 }.joined(separator: ". "))
    }

    private func strong(_ words: String) -> some View {
        Text(words).font(Typo.rowTitle).foregroundStyle(Palette.text).monospacedDigit().lineLimit(1)
    }
}
