import AppKit
import SwiftUI
import PreenKit

/// Where a copied path goes. The pasteboard of the system; a test swaps it for a private one.
enum Clipboard {
    nonisolated(unsafe) static var board: NSPasteboard = .general

    /// Puts `text` on the board, exactly as given: a copied path is the raw path, never the shown one.
    @MainActor static func copy(_ text: String) {
        board.clearContents()
        board.setString(text, forType: .string)
    }
}

/// The menu on a row: Copy Path, and Leave Out of Future Scans (the ignore
/// request). Reveal in Finder and Quick Look are not here: the app's checks
/// allow the Finder call for the operations log only.
struct RowMenuItems: View {
    let path: String
    /// Nil where the row cannot be left out of a scan.
    var leaveOut: (() -> Void)? = nil

    var body: some View {
        Button("Copy Path") { Clipboard.copy(path) }
        if let leaveOut { Button("Leave Out of Future Scans", action: leaveOut) }
    }
}

extension View {
    /// The row's context menu.
    func rowMenu(path: String, leaveOut: (() -> Void)? = nil) -> some View {
        contextMenu { RowMenuItems(path: path, leaveOut: leaveOut) }
    }
}
