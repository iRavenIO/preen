import SwiftUI
import PreenKit

/// The words on the Settings window.
public enum SettingsText {
    public static let developerMode = "Developer mode"
    public static let developerModeDetail = "Shows the Dry run switch. A dry run makes every check and removes nothing."
}

/// The content of the standard Settings window (Command-comma).
public struct SettingsView: View {
    @Bindable var preferences: Preferences

    public init(preferences: Preferences) { self.preferences = preferences }

    public var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Toggle(SettingsText.developerMode, isOn: $preferences.developerMode)
                .accessibilityLabel(SettingsText.developerMode)
            Text(SettingsText.developerModeDetail)
                .font(Typo.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(Gap.l)
        .frame(width: 420, alignment: .leading)
    }
}
