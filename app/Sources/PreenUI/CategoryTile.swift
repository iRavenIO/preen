import SwiftUI
import PreenKit

/// The face of one thing: a line icon. Nearly all have no colour of their own. A real kind (a kind of file) has the quiet
/// ground of its `Kind`; a state that failed or waits has its colour on 12% of itself.
struct CategoryStyle {
    let symbol: String
    var kind: Kind? = nil
    var state: Color? = nil

    init(symbol: String, kind: Kind? = nil, state: Color? = nil) {
        self.symbol = symbol; self.kind = kind; self.state = state
    }
}

/// One table of line symbols, keyed by module id and by group id. An id
/// the table does not know gets the neutral default, never nothing. Every
/// symbol is a system symbol; none imitates a product's logo.
enum CategorySymbol {
    /// What an unknown id looks like.
    static let fallback = CategoryStyle(symbol: "circle.grid.2x2")

    // The ids of the two screens that are no module of the engine
    // (`AppModel.memoryID` and `AppModel.startupID`; a test keeps them equal).
    static let memoryKey = "memory"
    static let startupKey = "startup"
    static let protectionKey = "protection"
    static let networkKey = "network"
    static let firewallKey = "firewall"

    static let modules: [String: CategoryStyle] = [
        "overview": CategoryStyle(symbol: "gauge.with.dots.needle.67percent"),
        "cleanup": CategoryStyle(symbol: "sparkles"),
        "applications": CategoryStyle(symbol: "square.grid.2x2"),
        "files": CategoryStyle(symbol: "scalemass"),
        "maintenance": CategoryStyle(symbol: "wrench.and.screwdriver"),
        "updates": CategoryStyle(symbol: "arrow.down.app"),
        memoryKey: CategoryStyle(symbol: "memorychip"),
        startupKey: CategoryStyle(symbol: "power"),
        protectionKey: CategoryStyle(symbol: "shield"),
        "agents": CategoryStyle(symbol: "person.badge.clock"),
        networkKey: CategoryStyle(symbol: "network"),
        firewallKey: CategoryStyle(symbol: "lock.shield"),
        "developer": CategoryStyle(symbol: "hammer"),
        "virtual-machines": CategoryStyle(symbol: "square.stack.3d.up"),
        "ai-models": CategoryStyle(symbol: "brain.head.profile"),
        "privacy": CategoryStyle(symbol: "hand.raised"),
        "extensions": CategoryStyle(symbol: "puzzlepiece.extension"),
        "plug-ins": CategoryStyle(symbol: "puzzlepiece.extension"),
        "account": CategoryStyle(symbol: "person.crop.circle"),
        "lock": CategoryStyle(symbol: "lock"),
        "lock-open": CategoryStyle(symbol: "lock.open"),
    ]

    static let groups: [String: CategoryStyle] = [
        // Junk files
        "user-caches": CategoryStyle(symbol: "archivebox"),
        "user-logs": CategoryStyle(symbol: "list.bullet.rectangle"),
        "crash-reports": CategoryStyle(symbol: "stethoscope"),
        "browser-caches": CategoryStyle(symbol: "globe"),
        "trash": CategoryStyle(symbol: "trash"),
        "installers": CategoryStyle(symbol: "opticaldiscdrive"),
        "mail-downloads": CategoryStyle(symbol: "envelope"),
        "ios-backups": CategoryStyle(symbol: "iphone"),
        // Code and builds
        "xcode": CategoryStyle(symbol: "hammer"),
        "simulators": CategoryStyle(symbol: "ipad.and.iphone"),
        "package-caches": CategoryStyle(symbol: "shippingbox"),
        "editor-caches": CategoryStyle(symbol: "chevron.left.forwardslash.chevron.right"),
        "project-build-folders": CategoryStyle(symbol: "folder.badge.gearshape"),
        // Virtual machines
        "docker": CategoryStyle(symbol: "cube.box"),
        "linux-vms": CategoryStyle(symbol: "server.rack"),
        "other-vms": CategoryStyle(symbol: "macwindow"),
        "android": CategoryStyle(symbol: "apps.iphone"),
        "ai-assistants": CategoryStyle(symbol: "wand.and.stars"),
        // AI models
        "ollama": CategoryStyle(symbol: "terminal"),
        "lm-studio": CategoryStyle(symbol: "desktopcomputer"),
        "hugging-face": CategoryStyle(symbol: "externaldrive"),
        "other-ai-apps": CategoryStyle(symbol: "ellipsis.circle"),
        // Privacy
        "browser-history": CategoryStyle(symbol: "clock.arrow.circlepath"),
        "browser-cookies": CategoryStyle(symbol: "circle.hexagongrid"),
        "recent-items": CategoryStyle(symbol: "clock"),
        // Apps
        "installed-apps": CategoryStyle(symbol: "macwindow"),
        "leftovers": CategoryStyle(symbol: "tray.full"),
        // Files
        "large-old": CategoryStyle(symbol: "scalemass"),
        "downloads": CategoryStyle(symbol: "arrow.down.circle"),
        "duplicates": CategoryStyle(symbol: "doc.on.doc"),
        "folder-sizes": CategoryStyle(symbol: "folder"),
    ]

    /// The kinds of file of Large Files, by the engine's `kind`. These alone have a colour.
    static let fileKinds: [String: CategoryStyle] = [
        "video": CategoryStyle(symbol: "film", kind: .violet),
        "audio": CategoryStyle(symbol: "music.note", kind: .rose),
        "image": CategoryStyle(symbol: "photo", kind: .green),
        "archive": CategoryStyle(symbol: "archivebox", kind: .sand),
        "disk-image": CategoryStyle(symbol: "opticaldiscdrive", kind: .slate),
        "installer": CategoryStyle(symbol: "shippingbox", kind: .sand),
        "document": CategoryStyle(symbol: "doc.text", kind: .sea),
        "app": CategoryStyle(symbol: "macwindow", kind: .sea),
        "library": CategoryStyle(symbol: "books.vertical", kind: .violet),
        "vm": CategoryStyle(symbol: "cube", kind: .slate),
        "package": CategoryStyle(symbol: "shippingbox", kind: .slate),
        "other": CategoryStyle(symbol: "doc", kind: .slate),
    ]

    /// Startup items by the engine's `kind`, and Memory rows without an icon.
    static let startupKinds: [String: CategoryStyle] = [
        "app-service": CategoryStyle(symbol: "person.crop.circle"),
        "login-helper": CategoryStyle(symbol: "person.crop.circle"),
        "agent": CategoryStyle(symbol: "gearshape.2"),
        "daemon": CategoryStyle(symbol: "server.rack"),
    ]
    // Not the plain square "app": at the start of a row it reads as an empty tick box.
    static let memoryApp = CategoryStyle(symbol: "macwindow")
    static let memoryProcess = CategoryStyle(symbol: "gearshape")

    /// The marks of the outcome sections of a finished run.
    static let outcomes: [String: CategoryStyle] = [
        "deleted": CategoryStyle(symbol: "trash"),
        "deleted-permanently": CategoryStyle(symbol: "trash.slash"),
        "trashed": CategoryStyle(symbol: "arrow.uturn.backward"),
        "skipped": CategoryStyle(symbol: "forward.end"),
        "failed": CategoryStyle(symbol: "xmark.octagon", state: Palette.bad),
        "rejected": CategoryStyle(symbol: "hand.raised"),
    ]

    /// The cards of the Overview's summary, by `OverviewCard.Kind`.
    static let overviewCards: [String: CategoryStyle] = [
        "threats": CategoryStyle(symbol: "shield"),
        "ready": CategoryStyle(symbol: "sparkles"),
        "look": CategoryStyle(symbol: "eye"),
        "apps": CategoryStyle(symbol: "square.grid.2x2"),
        "leftovers": CategoryStyle(symbol: "tray.full"),
        "memory": CategoryStyle(symbol: "memorychip"),
        "startup": CategoryStyle(symbol: "power"),
        "system": CategoryStyle(symbol: "lock.shield"),
        "network": CategoryStyle(symbol: "network"),
    ]

    /// The marks of the message screens.
    static let needsNewScan = CategoryStyle(symbol: "clock.arrow.circlepath", state: Palette.info)
    static let failed = CategoryStyle(symbol: "exclamationmark.octagon", state: Palette.bad)
    static let interrupted = CategoryStyle(symbol: "pause.circle", state: Palette.warn)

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

/// The line icon of a module, a group or a kind, in a square of a fixed side, so that the names beside it stay in one
/// column. Only a kind and a state have a ground. Decorative: the words beside it carry the meaning, so it is hidden from
/// VoiceOver.
struct CategoryTile: View {
    let style: CategoryStyle
    var size: CGFloat = TileSide.group
    /// A group with nothing found: half the strength.
    var dimmed = false
    /// The colour of an icon without a ground. The chosen place of the sidebar has `mark`.
    var tone = Palette.tertiary
    /// In the middle of its square, as in the sidebar. Otherwise the icon begins at the left edge, in the column of the text.
    var centred = false
    /// No tile under the icon: a head of a list and a message stand on the page itself.
    var flat = false

    init(_ style: CategoryStyle, size: CGFloat = TileSide.group, dimmed: Bool = false, tone: Color = Palette.tertiary, centred: Bool = false,
         flat: Bool = false) {
        self.style = style; self.size = size; self.dimmed = dimmed; self.tone = tone; self.centred = centred; self.flat = flat
    }

    /// An icon alone in the column of the text: its square is as narrow as the icon.
    private var column: Bool { ground == nil && !centred }
    private var ground: Color? { flat ? nil : style.state?.opacity(Palette.stateGround) ?? style.kind?.ground }

    var body: some View {
        Image(systemName: style.symbol)
            .font(Typo.tileSymbol(size, grounded: ground != nil))
            .foregroundStyle(style.state ?? style.kind?.word ?? tone)
            .frame(minWidth: column ? TileSide.column(size) : size, maxWidth: column ? nil : size, minHeight: size, maxHeight: size,
                   alignment: column ? .leading : .center)
            .background {
                if let ground { RoundedRectangle(cornerRadius: Radius.tile(side: size), style: .continuous).fill(ground) }
            }
            .opacity(dimmed ? 0.5 : 1)
            .accessibilityHidden(true)
    }
}
