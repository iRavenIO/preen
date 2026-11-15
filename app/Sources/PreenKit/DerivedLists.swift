import Foundation

/// What a module derives from its items for the screen: the items by group,
/// the app list, and the lists sorted and filtered for the review. Each is
/// made on first use and kept until the items change; the sorted lists are
/// also keyed by the inputs that make them (search text, sort, filter). A
/// redraw that changes no input reads what is kept. Not observed: a screen
/// reads these through properties that are.
@MainActor
final class DerivedLists {
    struct ArrangeKey: Hashable { var group: String; var query: String; var sort: ReviewSort }
    struct ListingKey: Hashable { var filter: AppFilter; var sort: AppSort; var query: String }
    struct EntriesKey: Hashable { var filter: AppFilter; var sort: AppSort }

    var arranged: [ArrangeKey: [ItemBody]] = [:]
    /// How many sorts were really made, and how many times a scan changed what the screen shows.
    var arrangeRuns = 0
    var scanPublishes = 0

    private var groups: [String: [ItemBody]]?
    private var appItems: Bool?
    private var appData: (rows: [AppRow], unplaced: [ItemBody])?
    private var entries: [EntriesKey: [AppEntry]] = [:]
    private var listings: [ListingKey: AppListing] = [:]

    func itemsChanged() {
        if groups != nil { groups = nil }
        if appItems != nil { appItems = nil }
        if appData != nil { appData = nil }
        if !arranged.isEmpty { arranged.removeAll() }
        if !entries.isEmpty { entries.removeAll() }
        if !listings.isEmpty { listings.removeAll() }
    }

    func byGroup(_ items: [ItemBody]) -> [String: [ItemBody]] {
        if let groups { return groups }
        let made = Dictionary(grouping: items, by: \.group)
        groups = made
        return made
    }

    func hasAppItems(_ items: [ItemBody]) -> Bool {
        if let appItems { return appItems }
        let made = items.contains { $0.isAppItem }
        appItems = made
        return made
    }

    func apps(_ items: [ItemBody]) -> (rows: [AppRow], unplaced: [ItemBody]) {
        if let appData { return appData }
        let made = AppList.apps(from: items)
        appData = made
        return made
    }

    func entries(_ items: [ItemBody], filter: AppFilter, sort: AppSort, now: Date) -> [AppEntry] {
        let key = EntriesKey(filter: filter, sort: sort)
        if let hit = entries[key] { return hit }
        arrangeRuns += 1
        let made = AppList.entries(rows: apps(items).rows, items: items, filter: filter, sort: sort)
        entries[key] = made
        return made
    }

    func listing(_ items: [ItemBody], filter: AppFilter, sort: AppSort, query: String, now: Date) -> AppListing {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let key = ListingKey(filter: filter, sort: sort, query: q)
        if let hit = listings[key] { return hit }
        let all = entries(items, filter: filter, sort: sort, now: now)
        var l = AppListing()
        l.allApps = all.compactMap { if case .app(let r) = $0 { r } else { nil } }
        l.leftovers = all.compactMap { if case .leftover(let i) = $0 { i } else { nil } }
        l.others = apps(items).unplaced
        l.apps = q.isEmpty ? l.allApps : l.allApps.filter {
            $0.name.localizedCaseInsensitiveContains(q) || $0.bundleID.localizedCaseInsensitiveContains(q)
        }
        l.leftoverNames = AppText.leftoverNames(l.leftovers + l.others)
        l.entriesEmpty = all.isEmpty
        if listings.count > 24 { listings.removeAll() }
        listings[key] = l
        return l
    }
}
