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
                ModuleArt(moduleID: "cleanup", mainSymbol: "lock.shield.fill")
                Text("Let Preen see everything").font(Typo.display)
                    .foregroundStyle(Palette.text)
                VStack(alignment: .leading, spacing: Gap.m) {
                    point("eye") {
                        Text(intro)
                        if !unreadable.isEmpty {
                            FlowLayout(spacing: Gap.s, lineSpacing: Gap.s) {
                                ForEach(unreadable, id: \.self) { name in
                                    Text(name).font(Typo.rowTitle).foregroundStyle(Palette.warn)
                                        .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
                                        .background(Capsule().fill(Palette.warn.opacity(0.14)))
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        Text("Preen only reads these folders to measure them.")
                    }
                    Divider().overlay(Palette.hairline)
                    point("hand.raised.fill") {
                        Text("Without access it shows those groups as not readable instead of guessing, and it removes nothing without your say.")
                    }
                    Divider().overlay(Palette.hairline)
                    point("gearshape.fill") {
                        Text("To allow it, turn Preen on in System Settings, under Privacy and Security, Full Disk Access. Without it, macOS may also ask about single folders such as Downloads while Preen scans.")
                    }
                }
                .padding(Gap.ml)
                .frame(width: Metrics.readable, alignment: .leading)
                .tile()
                HStack(spacing: Gap.m) {
                    Button("Continue Without It", action: skip).buttonStyle(PillButtonStyle(prominent: false))
                    Button("Open System Settings", action: openSettings).buttonStyle(PillButtonStyle())
                        .keyboardShortcut(.defaultAction)
                }
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
    }

    /// One row of the card: a symbol and one or two lines.
    private func point<Content: View>(_ symbol: String, @ViewBuilder _ lines: () -> Content) -> some View {
        HStack(alignment: .top, spacing: Gap.sm) {
            Image(systemName: symbol).font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.lilac)
                .frame(width: TileSide.sidebar, height: TileSide.sidebar)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Gap.s) { lines() }
                .font(Typo.lead).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
    }

    private var intro: String {
        unreadable.isEmpty
            ? "Some folders cannot be read without Full Disk Access, so a scan would miss what is in them."
            : "These folders cannot be read without Full Disk Access, so a scan would miss what is in them:"
    }
}
