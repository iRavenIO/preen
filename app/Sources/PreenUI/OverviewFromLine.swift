import SwiftUI
import PreenKit

/// The line over a screen that shows the Overview's scan: when the scan was
/// made, and the way back. The words come from `OverviewText.fromOverview`.
struct OverviewFromLine: View {
    let text: String
    var back: (() -> Void)?
    /// Scans this screen's module alone. Nil where the screen offers no Scan Again.
    var scanAgain: (() -> Void)? = nil

    var body: some View {
        HStack(spacing: Gap.s) {
            Image(systemName: "gauge.with.dots.needle.67percent").font(Typo.icon(.m, .regular))
                .foregroundStyle(Palette.lilac).accessibilityHidden(true)
            Text(text).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
            Spacer(minLength: Gap.s)
            if let scanAgain {
                Button(OverviewText.scanAgain, action: scanAgain)
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("from-overview-scan-again")
            }
            if let back {
                Button(action: back) {
                    HStack(spacing: Gap.tight) {
                        Image(systemName: "chevron.left").font(Typo.icon(.s, .bold)).accessibilityHidden(true)
                        Text("Back to Overview")
                    }
                }
                .buttonStyle(ChipButtonStyle())
                .accessibilityLabel("Back to Overview")
                .recordFrame("back-to-overview")
            }
        }
        .padding(.horizontal, Gap.xl).padding(.vertical, Gap.s)
        .background(Palette.well)
        .overlay(alignment: .bottom) { Rectangle().fill(Palette.hairline).frame(height: 1) }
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
            self.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }
}
