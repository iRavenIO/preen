import Foundation

/// Where the icon of a path comes from. Pure: whether a path exists is handed in.
public enum AppIconSource: Equatable, Sendable {
    /// The icon of the app bundle at this path.
    case bundle(String)
    /// The macOS tile: a program of the system.
    case system
    /// The icon macOS gives the file at this path.
    case file(String)
    /// The tile with the first letter of the name.
    case letter

    /// The folders whose programs show the macOS tile.
    public static let systemFolders = ["/System/", "/usr/", "/sbin/"]

    /// A path that ends in `.app`: its own icon when it exists. Else, a path inside a `.app` bundle: the outermost
    /// bundle's icon. Else, a file that exists: the macOS tile below `/System/`, `/usr/` or `/sbin/`, its own icon
    /// anywhere else. Else the letter.
    public static func choose(path: String, exists: (String) -> Bool) -> AppIconSource {
        var p = path.trimmingCharacters(in: .whitespaces)
        while p.count > 1 && p.hasSuffix("/") { p.removeLast() }
        guard p.hasPrefix("/") else { return .letter }
        if p.hasSuffix(".app") { return exists(p) ? .bundle(p) : .letter }
        let parts = p.split(separator: "/", omittingEmptySubsequences: false)
        if let i = parts.firstIndex(where: { $0.count > 4 && $0.hasSuffix(".app") }) {
            let bundle = parts[...i].joined(separator: "/")
            if exists(bundle) { return .bundle(bundle) }
        }
        guard exists(p) else { return .letter }
        // `/usr/local` holds programs of other makers.
        if systemFolders.contains(where: { p.hasPrefix($0) }), !p.hasPrefix("/usr/local/") { return .system }
        return .file(p)
    }
}
