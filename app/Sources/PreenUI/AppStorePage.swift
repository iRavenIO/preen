import AppKit
import Foundation

/// Opens the page Updates of the App Store. macOS lets no other app start these updates, so the person does it there.
/// app/Tools/check-sources.sh allows this one call, on this one address.
enum AppStorePage {
    static let page = "macappstore://showUpdatesPage"

    /// Tests never call this.
    static func open() {
        if let url = URL(string: page) { NSWorkspace.shared.open(url) }
    }
}
