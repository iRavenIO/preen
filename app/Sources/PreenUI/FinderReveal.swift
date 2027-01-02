import AppKit
import Foundation

/// The one place the window asks the Finder to show a file: the bundle of an app that holds a system extension, so the
/// person can drag it to the Trash there, which is the way macOS supports, or a file of an AI agent or a picture of
/// Similar photos, so the person can open and look at it, an item of the folder sizes, a row of Files, or a library Photos left behind, which the person removes
/// there. It shows one file and changes nothing.
/// app/Tools/check-sources.sh allows this one call in this one file, on an address made from the path alone.
public enum FinderReveal {
    /// Shows the bundle at `path` in the Finder, selected in its folder. Tests never call this.
    public static func show(path: String) {
        let url = URL(fileURLWithPath: path)
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }
}
