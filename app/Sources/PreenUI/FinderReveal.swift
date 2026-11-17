import AppKit
import Foundation

/// The one place the window asks the Finder to show a file: the bundle of an app that holds a system extension, so the
/// person can drag it to the Trash there, which is the way macOS supports. It shows one file and changes nothing.
/// app/Tools/check-sources.sh allows this one call in this one file, on an address made from the path alone.
enum FinderReveal {
    /// Shows the bundle at `path` in the Finder, selected in its folder. Tests never call this.
    static func show(path: String) {
        let url = URL(fileURLWithPath: path)
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }
}
