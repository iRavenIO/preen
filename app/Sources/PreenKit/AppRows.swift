import Foundation

/// Filters of the app list. Leftovers are the data of apps that are gone.
public enum AppFilter: String, CaseIterable, Identifiable, Sendable {
    case all = "All", unused = "Unused", leftovers = "Leftovers", permissions = "Permissions"
    public var id: String { rawValue }
    /// What the chip says: the words of the Apps screen.
    public var title: String {
        switch self {
        case .all: "All"
        case .unused: "Not Opened in 6 Months"
        case .leftovers: "Leftovers of Removed Apps"
        case .permissions: "Permissions"
        }
    }
}

public enum AppSort: String, CaseIterable, Identifiable, Sendable {
    case size = "Size", name = "Name", lastOpened = "Last opened"
    public var id: String { rawValue }
}

/// One installed app and its parts, made from the items of a scan. Pure: it
/// reads the items and decides nothing the engine has not said.
public struct AppRow: Identifiable, Equatable, Sendable {
    /// The engine's key for this bundle in this scan.
    public var id: String
    public var name: String
    public var bundleID: String
    /// The app itself. Nil only if the engine sent parts without a bundle.
    public var bundle: ItemBody?
    /// Every other item shown under the app: its own parts, then the parts it
    /// shares with other apps.
    public var parts: [ItemBody]
    /// The size of the app and its own parts. A shared part is not counted,
    /// as on the command line.
    public var size: Int64
    /// When the bundle was last opened, by the engine's date. Nil is unknown.
    public var lastOpened: Date?
    /// True when the engine marked the bundle unused (`item.unused`): not
    /// opened for its unused period, six months. The engine decides it.
    public var unused = false

    /// The bundle and then the parts.
    public var items: [ItemBody] { (bundle.map { [$0] } ?? []) + parts }

    /// True for a part that other apps claim too.
    public func isShared(_ item: ItemBody) -> Bool { item.appKey.isEmpty }
}

/// One line of the list: an app or a leftover.
public enum AppEntry: Identifiable, Equatable, Sendable {
    case app(AppRow)
    case leftover(ItemBody)

    public var id: String {
        switch self {
        case .app(let r): "app-" + r.id
        case .leftover(let i): "left-" + i.id
        }
    }
}

public enum AppList {
    /// The date text of the engine, as RFC 3339. The two formatters are made
    /// once, and a text already read is not read again.
    public static func date(_ iso: String?) -> Date? {
        guard let iso, !iso.isEmpty else { return nil }
        return DateParser.shared.parse(iso)
    }

    public static func isLeftover(_ item: ItemBody) -> Bool {
        item.rule == "apps.leftover" || item.group == "leftovers"
    }

    /// The installed apps, one row each, in no particular order, and the
    /// parts that belong to no app shown (their keys name no bundle).
    public static func apps(from items: [ItemBody]) -> (rows: [AppRow], unplaced: [ItemBody]) {
        var order: [String] = []
        var bundles: [String: ItemBody] = [:]
        var own: [String: [ItemBody]] = [:]
        var name: [String: String] = [:]
        var bundleID: [String: String] = [:]
        var shared: [ItemBody] = []
        for it in items where it.isAppItem && !isLeftover(it) {
            if it.appKey.isEmpty { shared.append(it); continue }
            if own[it.appKey] == nil { order.append(it.appKey) }
            if it.part == "bundle" { bundles[it.appKey] = it; own[it.appKey, default: []] += [] }
            else { own[it.appKey, default: []].append(it) }
            if name[it.appKey] == nil || it.part == "bundle", !it.appName.isEmpty { name[it.appKey] = it.appName }
            if bundleID[it.appKey] == nil || it.part == "bundle", !it.app.isEmpty { bundleID[it.appKey] = it.app }
        }
        let known = Set(order)
        var sharedFor: [String: [ItemBody]] = [:]
        var unplaced: [ItemBody] = []
        for it in shared {
            let keys = it.appKeys.filter(known.contains)
            if keys.isEmpty { unplaced.append(it) }
            for k in keys { sharedFor[k, default: []].append(it) }
        }
        let rows = order.map { key -> AppRow in
            let mine = own[key] ?? []
            let b = bundles[key]
            let parts = sortParts(mine) + sortParts(sharedFor[key] ?? [])
            let shown = AppText.visible(name[key] ?? "")
            let id = AppText.visible(bundleID[key] ?? "")
            return AppRow(id: key, name: shown.isEmpty ? (id.isEmpty ? "Unnamed app" : id) : shown, bundleID: id,
                          bundle: b, parts: parts,
                          size: (b?.sizeOnDisk ?? 0) + mine.reduce(0) { $0 + $1.sizeOnDisk },
                          lastOpened: date(b?.lastUsed), unused: b?.unused ?? false)
        }
        return (rows, sortParts(unplaced))
    }

    private static func sortParts(_ items: [ItemBody]) -> [ItemBody] {
        items.sorted {
            if $0.sizeOnDisk != $1.sizeOnDisk { return $0.sizeOnDisk > $1.sizeOnDisk }
            return $0.path < $1.path
        }
    }

    /// The leftovers: items of apps that are gone, one row each.
    public static func leftovers(from items: [ItemBody]) -> [ItemBody] { items.filter(isLeftover) }

    /// The lines of the list for a filter and a sort. Installed apps come
    /// first, leftovers at the end of All, and alone under Leftovers. The
    /// Unused filter lists the bundles the engine marked `unused`. `now` is no
    /// longer read: the six-month rule lives in the engine, in one place.
    public static func entries(items: [ItemBody], filter: AppFilter, sort: AppSort, now: Date = Date()) -> [AppEntry] {
        entries(rows: apps(from: items).rows, items: items, filter: filter, sort: sort)
    }

    /// The same, from the rows already made from the items.
    static func entries(rows: [AppRow], items: [ItemBody], filter: AppFilter, sort: AppSort) -> [AppEntry] {
        var out: [AppEntry] = []
        if filter != .leftovers {
            let shown = filter == .unused ? rows.filter(\.unused) : rows
            out += sorted(shown, by: sort).map(AppEntry.app)
        }
        if filter != .unused {
            out += sorted(leftovers(from: items), by: sort).map(AppEntry.leftover)
        }
        return out
    }

    private static func compareNames(_ a: String, _ b: String) -> Bool {
        let c = a.localizedStandardCompare(b)
        return c == .orderedAscending
    }

    private static func sorted(_ rows: [AppRow], by sort: AppSort) -> [AppRow] {
        rows.sorted { a, b in
            switch sort {
            case .size:
                if a.size != b.size { return a.size > b.size }
            case .name:
                break
            case .lastOpened:
                switch (a.lastOpened, b.lastOpened) {
                case (let x?, let y?): if x != y { return x > y }
                case (nil, _?): return false
                case (_?, nil): return true
                case (nil, nil): break
                }
            }
            if a.name.localizedStandardCompare(b.name) != .orderedSame { return compareNames(a.name, b.name) }
            return a.id < b.id
        }
    }

    private static func sorted(_ items: [ItemBody], by sort: AppSort) -> [ItemBody] {
        items.sorted { a, b in
            switch sort {
            case .size:
                if a.sizeOnDisk != b.sizeOnDisk { return a.sizeOnDisk > b.sizeOnDisk }
            case .name:
                break
            case .lastOpened:
                switch (date(a.lastUsed), date(b.lastUsed)) {
                case (let x?, let y?): if x != y { return x > y }
                case (nil, _?): return false
                case (_?, nil): return true
                case (nil, nil): break
                }
            }
            let an = a.appName.isEmpty ? a.displayName : a.appName
            let bn = b.appName.isEmpty ? b.displayName : b.appName
            if an.localizedStandardCompare(bn) != .orderedSame { return compareNames(an, bn) }
            return a.path < b.path
        }
    }
}

/// Reads the engine's dates. One pair of formatters for the whole app, behind a
/// lock, and a bounded cache of the texts already read.
final class DateParser: @unchecked Sendable {
    static let shared = DateParser()
    private let lock = NSLock()
    private let fractional: ISO8601DateFormatter
    private let plain: ISO8601DateFormatter
    private var cache: [String: Date] = [:]
    private var misses: Set<String> = []
    /// How many times a text was really read (not found in the cache). For tests.
    private(set) var reads = 0

    private init() {
        fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
    }

    func parse(_ iso: String) -> Date? {
        lock.lock(); defer { lock.unlock() }
        if let d = cache[iso] { return d }
        if misses.contains(iso) { return nil }
        reads += 1
        if cache.count > 100_000 { cache.removeAll(); misses.removeAll() }
        if let d = fractional.date(from: iso) ?? plain.date(from: iso) { cache[iso] = d; return d }
        misses.insert(iso)
        return nil
    }
}
