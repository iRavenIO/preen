import Foundation

/// How the items of one group are ordered in the review.
public enum ReviewSort: String, CaseIterable, Identifiable, Sendable {
    case size = "Size", name = "Name", date = "Last used"
    public var id: String { rawValue }
}

/// Filters and orders the items of one group for display. Pure, so it is tested.
/// Each sort key (a name, a date) is made once per item, never once per
/// comparison.
public enum ReviewList {
    public static func arrange(_ items: [ItemBody], query: String, sort: ReviewSort) -> [ItemBody] {
        let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let shown = q.isEmpty ? items : items.filter { $0.path.localizedCaseInsensitiveContains(q) || $0.label.localizedCaseInsensitiveContains(q) }
        switch sort {
        case .size:
            return shown.sorted { ($0.sizeOnDisk, $1.path) > ($1.sizeOnDisk, $0.path) }
        case .name:
            let keyed = shown.map { (name: $0.displayName, item: $0) }
            return keyed.sorted {
                let c = $0.name.localizedStandardCompare($1.name)
                return c == .orderedSame ? $0.item.path < $1.item.path : c == .orderedAscending
            }.map(\.item)
        case .date:
            // Most recently used first; items with no date last.
            let keyed = shown.map { (date: AppList.date($0.lastUsed), item: $0) }
            return keyed.sorted {
                switch ($0.date, $1.date) {
                case (nil, nil): return $0.item.path < $1.item.path
                case (nil, _): return false
                case (_, nil): return true
                case (let x?, let y?): return x == y ? $0.item.path < $1.item.path : x > y
                }
            }.map(\.item)
        }
    }
}

/// What a screen shows of the applications list under the current filter,
/// sort and search: made once for those inputs and the items, not on every redraw.
public struct AppListing: Sendable {
    /// Every installed app of the scan (before the search).
    public var allApps: [AppRow] = []
    /// The apps that match the search, in the sort.
    public var apps: [AppRow] = []
    public var leftovers: [ItemBody] = []
    /// Parts that belong to no listed app.
    public var others: [ItemBody] = []
    /// The names of the leftovers and of the others, chosen over the whole list.
    public var leftoverNames: [String: String] = [:]
    /// True when the filter shows nothing at all.
    public var entriesEmpty = true
}
