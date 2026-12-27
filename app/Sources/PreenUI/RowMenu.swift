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
/// request). Show in Finder is for the rows of Files, where the person looks at
/// a file before picking it. Nothing here opens a file.
struct RowMenuItems: View {
    let path: String
    /// Nil where the row cannot be left out of a scan.
    var leaveOut: (() -> Void)? = nil
    var reveals = false

    var body: some View {
        Button("Copy Path") { Clipboard.copy(path) }
        if reveals { Button(AppRootText.showInFinder) { FinderReveal.show(path: path) } }
        if let leaveOut { Button("Leave Out of Future Scans", action: leaveOut) }
    }
}

extension View {
    /// The menu of a row of Files: Copy Path and Show in Finder.
    func fileRowMenu(path: String) -> some View {
        contextMenu { RowMenuItems(path: path, reveals: true) }
            .accessibilityAction(named: Text(AppRootText.showInFinder)) { FinderReveal.show(path: path) }
    }

    /// The row's context menu.
    func rowMenu(path: String, leaveOut: (() -> Void)? = nil) -> some View {
        contextMenu { RowMenuItems(path: path, leaveOut: leaveOut) }
    }
}
