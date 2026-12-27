import AppKit
import SwiftUI
import PreenKit

/// Shown when Full Disk Access is off. The decision is `AccessGate`; this view
/// only draws it and offers the two ways on.
struct FirstLaunchView: View {
    let unreadable: [String]
    var openSettings: () -> Void
    var skip: () -> Void

    static let settingsURL = "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"

    /// The one outward call: opens the Full Disk Access page in System Settings.
    static func openSettings() {
        if let url = URL(string: settingsURL) { NSWorkspace.shared.open(url) }
    }

    var body: some View {
        Scroller(centered: true) {
            VStack(spacing: Gap.l) {
                BrandMark(side: 80, breathes: false)
                VStack(spacing: Gap.sm) {
                    Text(FirstLaunchText.title).font(Typo.display).foregroundStyle(Palette.text)
                        .multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityAddTraits(.isHeader)
                    line(FirstLaunchText.readLine(unreadable: unreadable))
                }
                if !unreadable.isEmpty {
                    FlowLayout(spacing: Gap.s, lineSpacing: Gap.s) {
                        ForEach(unreadable, id: \.self) { name in
                            Text(name).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                                .lineLimit(1).truncationMode(.middle).help(name)
                                .padding(.horizontal, Gap.sm).padding(.vertical, Gap.xs)
                                .background(Capsule().fill(Palette.chip))
                        }
                    }
                    .frame(maxWidth: Metrics.readable)
                }
                line(FirstLaunchText.withoutLine)
                HStack(spacing: Gap.sm) {
                    Button(FirstLaunchText.continueButton, action: skip).buttonStyle(PillButtonStyle(prominent: false))
                        .recordFrame("first-continue")
                    Button(FirstLaunchText.openSettingsButton, action: openSettings).buttonStyle(PillButtonStyle())
                        .keyboardShortcut(.defaultAction)
                        .recordFrame("first-open-settings")
                }
                Text(SetupText.accessLater).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
    }

    private func line(_ text: String) -> some View {
        Text(text).font(Typo.lead).foregroundStyle(Palette.secondary)
            .multilineTextAlignment(.center)
            .fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: Metrics.readable)
    }
}
