import Foundation

/// Whether the App Store updates its own apps by itself. Preen only reads the setting.
public enum AppStoreUpdates {
    static let settings = "/Library/Preferences/com.apple.commerce.plist"

    /// Nil when macOS has no such setting or does not let Preen read it.
    public static func automatic() -> Bool? { automatic(at: settings) }

    static func automatic(at path: String) -> Bool? {
        guard let data = FileManager.default.contents(atPath: path),
              let all = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any] else { return nil }
        return all["AutoUpdate"] as? Bool
    }

    public static let button = "Open App Store"

    public static func words(_ on: Bool?) -> String {
        switch on {
        case true?: "The App Store installs these updates by itself."
        case false?: "Automatic updates are off in the App Store. You can turn them on in its settings."
        case nil: "The App Store installs these updates, by itself or when you ask there."
        }
    }
}
