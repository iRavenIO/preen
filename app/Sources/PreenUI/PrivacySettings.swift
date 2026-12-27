import AppKit
import Foundation

/// The one place the window opens a page of System Settings for a pane key the
/// engine sent. The engine sends words (`camera`, `screen-recording`), never an
/// address. Each word maps to a fixed address in the table below; a word the
/// table does not know opens the Privacy and Security page. An address is
/// never built from engine data.
/// app/Tools/check-sources.sh allows the one open call here and holds every
/// address in this file to the System Settings scheme.
enum PrivacySettings {
    /// The Privacy and Security page: where an unknown key goes.
    static let fallback = "x-apple.systempreferences:com.apple.preference.security?Privacy"

    /// Pane key to address. Login Items is not here: it opens through
    /// `LoginItemsSettings`, which keeps the call of Service Management.
    static let table: [String: String] = [
        "privacy": fallback,
        "camera": "x-apple.systempreferences:com.apple.preference.security?Privacy_Camera",
        "microphone": "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone",
        "screen-recording": "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
        "system-audio": "x-apple.systempreferences:com.apple.preference.security?Privacy_AudioCapture",
        "accessibility": "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
        "full-disk-access": "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles",
        "developer-tools": "x-apple.systempreferences:com.apple.preference.security?Privacy_DevTools",
        "app-data": "x-apple.systempreferences:com.apple.preference.security?Privacy_AppContainer",
        "app-management": "x-apple.systempreferences:com.apple.preference.security?Privacy_AppBundles",
        "files-and-folders": "x-apple.systempreferences:com.apple.preference.security?Privacy_FilesAndFolders",
        "automation": "x-apple.systempreferences:com.apple.preference.security?Privacy_Automation",
        "calendars": "x-apple.systempreferences:com.apple.preference.security?Privacy_Calendars",
        "photos": "x-apple.systempreferences:com.apple.preference.security?Privacy_Photos",
        "location": "x-apple.systempreferences:com.apple.preference.security?Privacy_LocationServices",
        "local-network": "x-apple.systempreferences:com.apple.preference.security?Privacy_LocalNetwork",
        "notifications": "x-apple.systempreferences:com.apple.Notifications-Settings.extension",
        "extensions": "x-apple.systempreferences:com.apple.LoginItems-Settings.extension",
        "monitor-extension": since15("x-apple.systempreferences:com.apple.ExtensionsPreferences?extensionPointIdentifier=com.apple.system_extension.endpoint_security.extension-point"),
        "filter-extension": since15("x-apple.systempreferences:com.apple.ExtensionsPreferences?extensionPointIdentifier=com.apple.system_extension.network_extension.extension-point"),
        "vpn": "x-apple.systempreferences:com.apple.NetworkExtensionSettingsUI.NESettingsUIExtension",
        "profiles": "x-apple.systempreferences:com.apple.Profiles-Settings.extension",
    ]

    /// The page that holds the switch of a system extension. macOS 14 keeps it under Privacy and Security.
    private static func since15(_ page: String) -> String {
        if #available(macOS 15, *) { page } else { fallback }
    }

    /// The address for a pane key, from the table only.
    static func address(for key: String) -> String { table[key] ?? fallback }

    /// What the button says for a pane key.
    static func buttonTitle(for key: String) -> String { "Open in System Settings" }

    /// Opens the page for a pane key. Tests never call this.
    static func open(_ key: String) {
        if key == "login-items" { LoginItemsSettings.openPage(); return }
        guard let url = URL(string: address(for: key)) else { return }
        NSWorkspace.shared.open(url)
    }
}
