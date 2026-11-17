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
                BrandMark(side: 96, breathes: false).padding(.vertical, Gap.m)
                Text(FirstLaunchText.title).font(Typo.display)
                    .foregroundStyle(Palette.text)
                VStack(spacing: Gap.m) {
                    Text(FirstLaunchText.readLine(unreadable: unreadable))
                    if !unreadable.isEmpty {
                        FlowLayout(spacing: Gap.s, lineSpacing: Gap.s) {
                            ForEach(unreadable, id: \.self) { name in
                                Text(name).font(Typo.rowTitle).foregroundStyle(Palette.text)
                                    .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
                                    .background(Capsule().fill(Palette.secondary.opacity(0.14)))
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .center)
                    }
                    Text(FirstLaunchText.withoutLine)
                }
                .font(Typo.lead).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: Metrics.readable)
                HStack(spacing: Gap.m) {
                    Button(FirstLaunchText.continueButton, action: skip).buttonStyle(PillButtonStyle(prominent: false))
                    Button(FirstLaunchText.openSettingsButton, action: openSettings).buttonStyle(PillButtonStyle())
                        .keyboardShortcut(.defaultAction)
                }
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
    }
}
