import PreenKit
import SwiftUI

/// The quiet line that says Preen's helper became ready after a scan that had no root part, with a Try Again button.
struct RootPartLine: View {
    var scanAgain: () -> Void
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            Banner(kind: .note, text: AppRootText.helperReadyLine)
            Button(AppRootText.scanAgain, action: scanAgain)
                .buttonStyle(ChipButtonStyle())
                .accessibilityLabel("Try again, with the helper taking part, to include apps that need an administrator")
                .recordFrame("root-part-scan-again")
        }
    }
}
