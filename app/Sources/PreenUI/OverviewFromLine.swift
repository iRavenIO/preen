import SwiftUI
import PreenKit

/// The first line of a page that shows the Overview's scan: when the scan was made, and the way back. It stands on the
/// page's own ground, without a line. The words come from `OverviewText.fromOverview`.
struct OverviewFromLine: View {
    let text: String
    /// Nil where the way back is the filled button of the bottom bar.
    var back: (() -> Void)?
    /// Scans this screen's module alone. Nil where the screen offers no Scan Again.
    var scanAgain: (() -> Void)? = nil

    var body: some View {
        HStack(spacing: Gap.sm) {
            Text(text).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
            Spacer(minLength: Gap.s)
            if let back {
                Button("Back to Overview", action: back)
                    .buttonStyle(PillButtonStyle(prominent: false)).fixedSize()
                    .recordFrame("back-to-overview")
            }
            if let scanAgain {
                Button(OverviewText.scanAgain, action: scanAgain)
                    .buttonStyle(PillButtonStyle(prominent: false)).fixedSize()
                    .recordFrame("from-overview-scan-again")
            }
        }
        .frame(minHeight: Metrics.control)
        .padding(.horizontal, Metrics.pageEdge).pageTop()
        .accessibilityElement(children: .contain)
    }
}

extension View {
    /// Puts the "From the Overview scan" line above a screen while `text` is
    /// given and `show` is true. Without it the screen is unchanged.
    func fromOverviewLine(_ text: String?, show: Bool = true, back: (() -> Void)?,
                          scanAgain: (() -> Void)? = nil) -> some View {
        VStack(spacing: 0) {
            if let text, show { OverviewFromLine(text: text, back: back, scanAgain: scanAgain) }
            self.underLine(text != nil && show)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    /// A page under a line of its own keeps 24 to it instead of the room at the top of the window.
    func underLine(_ on: Bool) -> some View {
        transformEnvironment(\.pageTop) { if on { $0 = Metrics.pageTopNext } }
    }
}
