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
        VStack(spacing: Gap.l) {
            Spacer(minLength: 0)
            Illustration()
            Text("Let Preen see everything").font(.system(size: 30, weight: .semibold, design: .rounded))
                .foregroundStyle(Palette.text)
            VStack(spacing: Gap.m) {
                Text(intro)
                if !unreadable.isEmpty {
                    Text(unreadable.joined(separator: ", ")).font(.system(size: 16, weight: .semibold, design: .rounded))
                        .foregroundStyle(Palette.warn)
                }
                Text("Preen only reads these folders to measure them. Without access it shows those groups as not readable instead of guessing, and it removes nothing without your say.")
                Text("To allow it, turn Preen on in System Settings, under Privacy and Security, Full Disk Access. Without it, macOS may also ask about single folders such as Downloads while Preen scans.")
            }
            .font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
            .multilineTextAlignment(.center).frame(maxWidth: 520)
            HStack(spacing: Gap.m) {
                Button("Continue without it", action: skip).buttonStyle(PillButtonStyle(prominent: false))
                Button("Open System Settings", action: openSettings).buttonStyle(PillButtonStyle())
                    .keyboardShortcut(.defaultAction)
            }
            Spacer(minLength: 0)
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var intro: String {
        unreadable.isEmpty
            ? "Some folders cannot be read without Full Disk Access, so a scan would miss what is in them."
            : "These folders cannot be read without Full Disk Access, so a scan would miss what is in them:"
    }
}
