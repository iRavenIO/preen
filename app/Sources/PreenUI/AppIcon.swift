import AppKit
import SwiftUI
import PreenKit

/// Reads the icon of an app bundle or of a program file. It only reads: nothing
/// is written or changed. Icons are kept in memory, so a list that scrolls back shows them
/// at once. This is the one file that asks the system for an icon.
enum AppIconStore {
    nonisolated(unsafe) private static let cache = NSCache<NSString, NSImage>()

    /// The icon read earlier, if any.
    static func cached(_ path: String) -> NSImage? { cache.object(forKey: path as NSString) }

    /// Reads the icon of the bundle or file at `path`. Call it off the main
    /// thread. A path that is not there gives nil, so the caller shows a placeholder.
    static func load(_ path: String) -> NSImage? {
        if let hit = cached(path) { return hit }
        guard FileManager.default.fileExists(atPath: path) else { return nil }
        let image = NSWorkspace.shared.icon(forFile: path)
        cache.setObject(image, forKey: path as NSString)
        return image
    }
}

private struct IconBox: @unchecked Sendable {
    var image: NSImage?
    var system = false
}

/// The real icon of an installed app (design section 16, Icons): a bundle's own
/// icon; for a program inside a bundle, that bundle's icon; for a program of the
/// system, the macOS tile; for any other program, the icon macOS gives its file.
/// A row that passes a `fallback` tile keeps the bundle-only rule: any other
/// path shows that tile. While it loads, when the file is missing, and in every picture test, a
/// neutral tile with the app's first letter stands in. A picture test never
/// reads a real bundle.
struct AppIcon: View {
    @Environment(\.staticRender) private var staticRender
    let path: String
    var name: String = ""
    var size: CGFloat = Metrics.appIcon
    /// A tile for the kind of thing it is, shown instead of the letter while
    /// there is no icon.
    var fallback: CategoryStyle? = nil
    @State private var image: NSImage?
    @State private var system = false

    /// True for the path of an app bundle. Only a bundle has an icon of its own;
    /// the path of a data folder would give a generic folder.
    nonisolated static func isBundle(_ path: String) -> Bool { path.hasSuffix(".app") }

    var body: some View {
        ZStack {
            if let image {
                Image(nsImage: image).resizable().interpolation(.high).aspectRatio(contentMode: .fit)
                    .shadow(color: Palette.dialogShadow.opacity(0.5), radius: 2, y: 1)
            } else if system {
                SystemIconTile(size: size)
            } else if let fallback {
                CategoryTile(fallback, size: size)
            } else {
                AppIconPlaceholder(name: name, size: size)
            }
        }
        .frame(width: size, height: size)
        .task(id: path) { await load() }
        .accessibilityHidden(true)
    }

    private func load() async {
        image = nil
        system = false
        guard !staticRender, !path.isEmpty else { return }
        // A row with a fallback tile keeps the old rule: only an app bundle shows an icon, else the tile.
        if fallback != nil && !AppIcon.isBundle(path) { return }
        if let hit = AppIconStore.cached(path) { image = hit; return }
        let p = path
        let box = await Task.detached(priority: .utility) { () -> IconBox in
            switch AppIconSource.choose(path: p, exists: { FileManager.default.fileExists(atPath: $0) }) {
            case .bundle(let b), .file(let b): return IconBox(image: AppIconStore.load(b))
            case .system: return IconBox(image: nil, system: true)
            case .letter: return IconBox(image: nil)
            }
        }.value
        if !Task.isCancelled { image = box.image; system = box.system }
    }
}

/// The tile of a program of macOS: a quiet rounded square with the Apple logo,
/// the same size as the letter tile.
struct SystemIconTile: View {
    var size: CGFloat
    var body: some View {
        let shape = RoundedRectangle(cornerRadius: size * 0.225, style: .continuous)
        ZStack {
            shape.fill(LinearGradient(colors: [Palette.chipHover, Palette.row], startPoint: .top, endPoint: .bottom))
            shape.strokeBorder(Palette.hairline, lineWidth: 1)
            Image(systemName: "apple.logo").font(Typo.art(size * 0.46, .regular)).foregroundStyle(Palette.secondary)
        }
        .frame(width: size, height: size)
    }
}

/// The stand-in for an icon: a quiet rounded square with a letter.
struct AppIconPlaceholder: View {
    var name: String
    var size: CGFloat
    var body: some View {
        let shape = RoundedRectangle(cornerRadius: size * 0.225, style: .continuous)
        ZStack {
            shape.fill(LinearGradient(colors: [Palette.chipHover, Palette.row],
                                      startPoint: .top, endPoint: .bottom))
            shape.strokeBorder(Palette.hairline, lineWidth: 1)
            if let letter = name.trimmingCharacters(in: .whitespaces).first {
                Text(String(letter).uppercased())
                    .font(Typo.letter(size))
                    .foregroundStyle(Palette.lilac)
            } else {
                Image(systemName: "app.dashed").font(Typo.art(size * 0.42, .regular)).foregroundStyle(Palette.secondary)
            }
        }
        .frame(width: size, height: size)
    }
}
