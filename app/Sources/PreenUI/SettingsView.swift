import SwiftUI
import PreenKit

/// The words on the Settings window.
public enum SettingsText {
    public static let developerMode = "Developer mode"
    public static let developerModeDetail = "Shows the Dry run switch. A dry run makes every check and removes nothing."
    public static let about = "About"
    /// "Engine 0.1.0": the version of the program that does the work.
    public static func engineLine(_ version: String) -> String { "Version \(version)" }
}

/// The content of the standard Settings window (Command-comma).
public struct SettingsView: View {
    @Bindable var preferences: Preferences
    let app: AppModel?

    /// `app` is only read, for the engine version.
    public init(preferences: Preferences, app: AppModel? = nil) {
        self.preferences = preferences; self.app = app
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Toggle(SettingsText.developerMode, isOn: $preferences.developerMode)
                .accessibilityLabel(SettingsText.developerMode)
            Text(SettingsText.developerModeDetail)
                .font(Typo.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if let version = app?.engineVersion, !version.isEmpty {
                Divider().padding(.vertical, Gap.xs)
                Text(SettingsText.about).font(Typo.captionStrong).foregroundStyle(.secondary)
                Text(SettingsText.engineLine(version)).font(Typo.caption).foregroundStyle(.secondary)
                    .textSelection(.enabled)
            }
        }
        .padding(Gap.l)
        .frame(width: 420, alignment: .leading)
    }
}
