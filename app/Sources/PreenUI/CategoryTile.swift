import SwiftUI
import PreenKit

/// A symbol and a colour: the face of one category.
struct CategoryStyle {
    let symbol: String
    let tint: Color
    /// The accent gradient instead of the tint (the Overview only).
    var gradient = false
}

/// One table of symbols and tints, keyed by module id and by group id. An id
/// the table does not know gets the neutral default, never nothing. Every
/// symbol is a system symbol; none imitates a product's logo.
enum CategorySymbol {
    /// What an unknown id looks like.
    static let fallback = CategoryStyle(symbol: "circle.grid.2x2.fill", tint: Tint.slate)

    // The ids of the two screens that are no module of the engine
    // (`AppModel.memoryID` and `AppModel.startupID`; a test keeps them equal).
    static let memoryKey = "memory"
    static let startupKey = "startup"
    static let protectionKey = "protection"
    static let networkKey = "network"
    static let firewallKey = "firewall"

    static let modules: [String: CategoryStyle] = [
        "overview": CategoryStyle(symbol: "gauge.with.dots.needle.67percent", tint: Tint.violet, gradient: true),
        "cleanup": CategoryStyle(symbol: "sparkles", tint: Tint.pink),
        "applications": CategoryStyle(symbol: "square.grid.2x2.fill", tint: Tint.sky),
        "files": CategoryStyle(symbol: "scalemass.fill", tint: Tint.brown),
        memoryKey: CategoryStyle(symbol: "memorychip.fill", tint: Tint.teal),
        startupKey: CategoryStyle(symbol: "power", tint: Tint.indigo),
        protectionKey: CategoryStyle(symbol: "shield", tint: Tint.indigo),
        networkKey: CategoryStyle(symbol: "network", tint: Tint.blue),
        firewallKey: CategoryStyle(symbol: "lock.shield.fill", tint: Tint.orange),
        "developer": CategoryStyle(symbol: "hammer.fill", tint: Tint.orange),
        "virtual-machines": CategoryStyle(symbol: "square.stack.3d.up.fill", tint: Tint.blue),
        "ai-models": CategoryStyle(symbol: "brain.head.profile", tint: Tint.purple),
    ]

    static let groups: [String: CategoryStyle] = [
        // Junk files
        "user-caches": CategoryStyle(symbol: "archivebox.fill", tint: Tint.violet),
        "user-logs": CategoryStyle(symbol: "list.bullet.rectangle.fill", tint: Tint.indigo),
        "crash-reports": CategoryStyle(symbol: "stethoscope", tint: Tint.teal),
        "browser-caches": CategoryStyle(symbol: "globe", tint: Tint.sky),
        "trash": CategoryStyle(symbol: "trash.fill", tint: Tint.slate),
        "installers": CategoryStyle(symbol: "opticaldiscdrive.fill", tint: Tint.orange),
        "mail-downloads": CategoryStyle(symbol: "envelope.fill", tint: Tint.blue),
        "ios-backups": CategoryStyle(symbol: "iphone", tint: Tint.cyan),
        // Code and builds
        "xcode": CategoryStyle(symbol: "hammer.fill", tint: Tint.blue),
        "simulators": CategoryStyle(symbol: "ipad.and.iphone", tint: Tint.cyan),
        "package-caches": CategoryStyle(symbol: "shippingbox.fill", tint: Tint.brown),
        "editor-caches": CategoryStyle(symbol: "chevron.left.forwardslash.chevron.right", tint: Tint.purple),
        "project-build-folders": CategoryStyle(symbol: "folder.fill.badge.gearshape", tint: Tint.orange),
        // Virtual machines
        "docker": CategoryStyle(symbol: "cube.box.fill", tint: Tint.sky),
        "linux-vms": CategoryStyle(symbol: "server.rack", tint: Tint.indigo),
        "other-vms": CategoryStyle(symbol: "macwindow", tint: Tint.purple),
        "android": CategoryStyle(symbol: "apps.iphone", tint: Tint.teal),
        // AI models
        "ollama": CategoryStyle(symbol: "terminal.fill", tint: Tint.indigo),
        "lm-studio": CategoryStyle(symbol: "desktopcomputer", tint: Tint.sky),
        "hugging-face": CategoryStyle(symbol: "externaldrive.fill", tint: Tint.orange),
        "other-ai-apps": CategoryStyle(symbol: "ellipsis.circle.fill", tint: Tint.slate),
        // Apps
        "installed-apps": CategoryStyle(symbol: "app.fill", tint: Tint.sky),
        "leftovers": CategoryStyle(symbol: "tray.full.fill", tint: Tint.brown),
        // Files (later)
        "large-old": CategoryStyle(symbol: "scalemass.fill", tint: Tint.orange),
        "downloads": CategoryStyle(symbol: "arrow.down.circle.fill", tint: Tint.blue),
        "duplicates": CategoryStyle(symbol: "doc.on.doc.fill", tint: Tint.purple),
        "folder-sizes": CategoryStyle(symbol: "folder.fill", tint: Tint.sky),
    ]

    /// The kinds of file of Large Files, by the engine's `kind`.
    static let fileKinds: [String: CategoryStyle] = [
        "video": CategoryStyle(symbol: "film.fill", tint: Tint.purple),
        "audio": CategoryStyle(symbol: "music.note", tint: Tint.pink),
        "image": CategoryStyle(symbol: "photo.fill", tint: Tint.teal),
        "archive": CategoryStyle(symbol: "archivebox.fill", tint: Tint.brown),
        "disk-image": CategoryStyle(symbol: "opticaldiscdrive.fill", tint: Tint.orange),
        "installer": CategoryStyle(symbol: "shippingbox.fill", tint: Tint.amber),
        "document": CategoryStyle(symbol: "doc.text.fill", tint: Tint.sky),
        "app": CategoryStyle(symbol: "app.fill", tint: Tint.blue),
        "library": CategoryStyle(symbol: "books.vertical.fill", tint: Tint.indigo),
        "vm": CategoryStyle(symbol: "cube.fill", tint: Tint.violet),
        "package": CategoryStyle(symbol: "shippingbox", tint: Tint.slate),
        "other": CategoryStyle(symbol: "doc.fill", tint: Tint.slate),
    ]

    /// Startup items by the engine's `kind`, and Memory rows without an icon.
    static let startupKinds: [String: CategoryStyle] = [
        "app-service": CategoryStyle(symbol: "person.crop.circle.fill", tint: Tint.blue),
        "login-helper": CategoryStyle(symbol: "person.crop.circle.fill", tint: Tint.blue),
        "agent": CategoryStyle(symbol: "gearshape.2.fill", tint: Tint.indigo),
        "daemon": CategoryStyle(symbol: "server.rack", tint: Tint.slate),
    ]
    static let memoryApp = CategoryStyle(symbol: "app.fill", tint: Tint.sky)
    static let memoryProcess = CategoryStyle(symbol: "gearshape.fill", tint: Tint.slate)

    /// The marks of the outcome sections of a finished run.
    static let outcomes: [String: CategoryStyle] = [
        "deleted": CategoryStyle(symbol: "trash.fill", tint: Tint.slate),
        "deleted-permanently": CategoryStyle(symbol: "trash.slash.fill", tint: Palette.warn),
        "trashed": CategoryStyle(symbol: "arrow.uturn.backward", tint: Tint.blue),
        "skipped": CategoryStyle(symbol: "forward.end.fill", tint: Palette.secondary),
        "failed": CategoryStyle(symbol: "xmark.octagon.fill", tint: Palette.bad),
        "rejected": CategoryStyle(symbol: "hand.raised.fill", tint: Tint.slate),
    ]

    /// The cards of the Overview's summary, by `OverviewCard.Kind`.
    static let overviewCards: [String: CategoryStyle] = [
        "ready": CategoryStyle(symbol: "sparkles", tint: Tint.pink),
        "look": CategoryStyle(symbol: "eye.fill", tint: Tint.sky),
        "apps": CategoryStyle(symbol: "square.grid.2x2.fill", tint: Tint.sky),
        "leftovers": CategoryStyle(symbol: "tray.full.fill", tint: Tint.brown),
        "memory": CategoryStyle(symbol: "memorychip.fill", tint: Tint.teal),
        "startup": CategoryStyle(symbol: "power", tint: Tint.indigo),
        "system": CategoryStyle(symbol: "lock.shield.fill", tint: Tint.slate),
        "network": CategoryStyle(symbol: "network", tint: Tint.blue),
    ]

    /// The marks of the message screens.
    static let needsNewScan = CategoryStyle(symbol: "clock.arrow.circlepath", tint: Tint.violet)
    static let failed = CategoryStyle(symbol: "exclamationmark.octagon.fill", tint: Tint.red)
    static let interrupted = CategoryStyle(symbol: "pause.circle.fill", tint: Tint.amber)

    static func module(_ id: String) -> CategoryStyle { modules[id] ?? fallback }
    static func group(_ id: String) -> CategoryStyle { groups[id] ?? fallback }
    static func fileKind(_ kind: String) -> CategoryStyle { fileKinds[kind] ?? fileKinds["other"] ?? fallback }
    static func startup(kind: String) -> CategoryStyle { startupKinds[kind] ?? fallback }
    static func outcome(_ state: String) -> CategoryStyle { outcomes[state] ?? fallback }
    static func overviewCard(_ kind: String) -> CategoryStyle { overviewCards[kind] ?? fallback }

    /// Every symbol the table uses, for the test that checks they exist.
    static var allSymbols: [String] {
        var s = Set<String>([fallback.symbol, memoryApp.symbol, memoryProcess.symbol,
                             needsNewScan.symbol, failed.symbol, interrupted.symbol])
        for t in [modules, groups, startupKinds, outcomes, overviewCards, fileKinds] { for v in t.values { s.insert(v.symbol) } }
        return s.sorted()
    }
}

/// A tinted rounded tile with a symbol: the picture of a module, a group or a
/// kind of item. Decorative: the words beside it carry the meaning, so it is
/// hidden from VoiceOver.
struct CategoryTile: View {
    let style: CategoryStyle
    var size: CGFloat = TileSide.group
    /// A group with nothing found: no colour, half the weight.
    var dimmed = false

    init(_ style: CategoryStyle, size: CGFloat = TileSide.group, dimmed: Bool = false) {
        self.style = style; self.size = size; self.dimmed = dimmed
    }

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: Radius.tile(side: size), style: .continuous)
        ZStack {
            if style.gradient { shape.fill(Palette.accent) } else { shape.fill(style.tint) }
            shape.fill(LinearGradient(colors: [Color.white.opacity(0.24), .clear], startPoint: .top, endPoint: .center))
            shape.strokeBorder(Color.white.opacity(0.18), lineWidth: size <= TileSide.list ? 0.5 : 1)
            Image(systemName: style.symbol)
                .font(Typo.tileSymbol(size))
                .foregroundStyle(Color.white)
        }
        .frame(width: size, height: size)
        .shadow(color: size >= TileSide.group ? style.tint.opacity(0.35) : .clear, radius: size * 0.12, y: size * 0.04)
        .saturation(dimmed ? 0 : 1)
        .opacity(dimmed ? 0.5 : 1)
        .accessibilityHidden(true)
    }
}
