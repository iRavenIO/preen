import AppKit
import SwiftUI

/// Reads the icon of an app bundle. It only reads: nothing is written or
/// changed. Icons are kept in memory, so a list that scrolls back shows them
/// at once. This is the one file that asks the system for an icon.
enum AppIconStore {
    nonisolated(unsafe) private static let cache = NSCache<NSString, NSImage>()

    /// The icon read earlier, if any.
    static func cached(_ path: String) -> NSImage? { cache.object(forKey: path as NSString) }

    /// Reads the icon of the bundle at `path`. Call it off the main thread.
    /// A path that is not there gives nil, so the caller shows a placeholder.
    static func load(_ path: String) -> NSImage? {
        if let hit = cached(path) { return hit }
        guard AppIcon.isBundle(path), FileManager.default.fileExists(atPath: path) else { return nil }
        let image = NSWorkspace.shared.icon(forFile: path)
        cache.setObject(image, forKey: path as NSString)
        return image
    }
}

private struct IconBox: @unchecked Sendable {
    var image: NSImage?
}

/// The real icon of an installed app. While it loads, when the bundle is
/// missing, and in every picture test, a neutral tile with the app's first
/// letter stands in. A picture test never reads a real bundle.
struct AppIcon: View {
    @Environment(\.staticRender) private var staticRender
    let path: String
    var name: String = ""
    var size: CGFloat = Metrics.appIcon
    /// A tile for the kind of thing it is, shown instead of the letter while
    /// there is no icon.
    var fallback: CategoryStyle? = nil
    @State private var image: NSImage?

    /// True for the path of an app bundle. Only a bundle has an icon of its own;
    /// the path of a data folder would give a generic folder.
    nonisolated static func isBundle(_ path: String) -> Bool { path.hasSuffix(".app") }

    var body: some View {
        ZStack {
            if let image {
                Image(nsImage: image).resizable().interpolation(.high).aspectRatio(contentMode: .fit)
                    .shadow(color: Color.black.opacity(0.28), radius: 2, y: 1)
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
        guard !staticRender, AppIcon.isBundle(path) else { return }
        if let hit = AppIconStore.cached(path) { image = hit; return }
        let p = path
        let box = await Task.detached(priority: .utility) { IconBox(image: AppIconStore.load(p)) }.value
        if !Task.isCancelled { image = box.image }
    }
}

/// The stand-in for an icon: a quiet rounded square with a letter.
struct AppIconPlaceholder: View {
    var name: String
    var size: CGFloat
    var body: some View {
        let shape = RoundedRectangle(cornerRadius: size * 0.225, style: .continuous)
        ZStack {
            shape.fill(LinearGradient(colors: [Color.white.opacity(0.16), Color.white.opacity(0.06)],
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
