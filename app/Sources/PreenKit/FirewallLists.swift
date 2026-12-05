import Foundation

/// One category of the Lists section: its heading and its lists, in the order the engine sent them. The custom
/// group also holds the person's rules (design 18.4).
public struct FwListGroup: Equatable, Identifiable, Sendable {
    /// "security", "ads", "content", "geography", "custom", or "" for lists of no known category.
    public var category: String
    public var heading: String
    public var lists: [FwList]
    /// The person's rules; only in the custom group.
    public var rules: [FwRule]
    public var id: String { category }

    public init(category: String, heading: String, lists: [FwList], rules: [FwRule] = []) {
        self.category = category; self.heading = heading; self.lists = lists; self.rules = rules
    }

    /// True for the custom group with no list and no rule.
    public var isEmpty: Bool { lists.isEmpty && rules.isEmpty }
}

/// One choice of the log's filter: the `fw_log` filter it sends and the words of the menu.
public struct FwLogFilter: Equatable, Identifiable, Hashable, Sendable {
    /// "", "rules", "cat:<category>" or "list:<id>".
    public var id: String
    public var title: String

    public init(id: String, title: String) { self.id = id; self.title = title }
}

/// The Lists section and the log, decided from the lists alone.
public enum FirewallLists {
    /// The categories in the order of the section, with their headings.
    public static let categories: [(id: String, heading: String)] = [
        ("security", FirewallText.categorySecurity), ("ads", FirewallText.categoryAds),
        ("content", FirewallText.categoryContent), ("geography", FirewallText.categoryGeography),
        ("custom", FirewallText.categoryCustom),
    ]

    /// The categories the log can be filtered by. Geography is not one: its lists are filtered one by one.
    public static let logCategories = categories.filter { $0.id != "geography" }

    /// The category of each built-in list, for an engine that does not send it (design 17.2).
    public static let catalogue: [String: String] = [
        "malware": "security", "phishing": "security", "cryptomining": "security", "trackers": "ads",
        "social": "content", "gambling": "content", "adult": "content", "fakenews": "content",
    ]

    /// The category a list is shown under: its own when known, else the catalogue's for a built-in id, else
    /// "custom" for an own list, else "".
    public static func category(of l: FwList) -> String {
        if categories.contains(where: { $0.id == l.category }) { return l.category }
        if let c = catalogue[l.id] { return c }
        if l.builtin && (l.id.hasPrefix("geo-") || l.country != nil) { return "geography" }
        return l.builtin ? "" : "custom"
    }

    /// The lists by category in the section's order, and the person's rules under Custom in the order of their
    /// kinds. A built-in category with no list is left out, Geography too; Custom is always there. A list of no
    /// known category is never hidden: it comes last, under "Other lists".
    public static func groups(of lists: [FwList], rules: [FwRule] = []) -> [FwListGroup] {
        var out: [FwListGroup] = []
        for c in categories {
            let ls = lists.filter { category(of: $0) == c.id }
            if c.id == "custom" {
                let rs = FirewallText.groups(rules).flatMap(\.rules)
                out.append(FwListGroup(category: c.id, heading: c.heading, lists: ls, rules: rs))
            } else if !ls.isEmpty {
                out.append(FwListGroup(category: c.id, heading: c.heading, lists: ls))
            }
        }
        let other = lists.filter { category(of: $0).isEmpty }
        if !other.isEmpty { out.append(FwListGroup(category: "", heading: FirewallText.categoryOther, lists: other)) }
        return out
    }

    /// True when every list of the group that is there is on. A group with no list that is there is off.
    public static func categoryOn(_ g: FwListGroup) -> Bool {
        let there = g.lists.filter(\.available)
        return !there.isEmpty && there.allSatisfy(\.on)
    }

    /// "<n> of <m> on", counting only the lists that are there.
    public static func categoryCount(_ g: FwListGroup) -> String {
        let there = g.lists.filter(\.available)
        return FirewallText.ofOn(there.filter(\.on).count, there.count)
    }

    /// "<n> of <m> on" for Custom: the person's lists and rules together.
    public static func customCount(_ g: FwListGroup) -> String {
        let on = g.lists.filter(\.on).count + g.rules.filter { !$0.off }.count
        return FirewallText.ofOn(on, g.lists.count + g.rules.count)
    }

    /// True when every own list and every rule is on. An empty Custom is off.
    public static func customOn(_ g: FwListGroup) -> Bool {
        !g.isEmpty && g.lists.allSatisfy(\.on) && g.rules.allSatisfy { !$0.off }
    }

    /// The count next to any category: Custom counts lists and rules, the others their lists that are there.
    public static func count(_ g: FwListGroup) -> String {
        g.category == "custom" ? customCount(g) : categoryCount(g)
    }

    /// True for a list of the geography category.
    public static func isGeography(_ l: FwList) -> Bool { category(of: l) == "geography" }

    /// The name of a list as shown: its own name, else the window's name for a built-in id.
    public static func name(_ l: FwList) -> String {
        let n = l.name.trimmingCharacters(in: .whitespaces)
        if n.isEmpty, let cc = l.country { return FirewallText.countryName(cc) }
        return n.isEmpty ? FirewallText.listName(l.id) : DisplayText.safe(n)
    }

    /// The quiet line under a list: "No data yet." for a built-in list that is not there, else the count and the
    /// source with its licence for a built-in list, the count and what it does for an own list.
    public static func detail(_ l: FwList) -> String {
        if l.builtin && !l.available { return FirewallText.noData }
        if isGeography(l) { return FirewallText.geoDetail }
        var parts = [FirewallText.names(l.domains)]
        if l.builtin {
            let source = DisplayText.safe(l.source.trimmingCharacters(in: .whitespaces))
            let licence = DisplayText.safe(l.licence.trimmingCharacters(in: .whitespaces))
            if !source.isEmpty { parts.append(licence.isEmpty ? source : "\(source) (\(licence))") }
        } else {
            parts.append(l.allows ? FirewallText.allows : FirewallText.blocks)
        }
        return parts.joined(separator: " · ")
    }

    /// The choices of the log's filter: "All", "Your rules", each category, then each list: built-in first in the
    /// engine's order, then own lists by name.
    public static func logFilters(for lists: [FwList]) -> [FwLogFilter] {
        var out = [FwLogFilter(id: "", title: FirewallText.filterAll), FwLogFilter(id: "rules", title: FirewallText.filterRules)]
        for c in logCategories { out.append(FwLogFilter(id: "cat:\(c.id)", title: c.heading)) }
        let own = lists.filter { !$0.builtin }
            .sorted { name($0).localizedStandardCompare(name($1)) == .orderedAscending }
        for l in lists.filter(\.builtin) + own { out.append(FwLogFilter(id: "list:\(l.id)", title: name(l))) }
        return out
    }

    /// What blocked a request of the log, with "by": the list's name when a list did, "a removed list" when that
    /// list is no longer there, the rule's id when a rule did, else the engine's own words. Nil when nothing says.
    public static func blockedByText(_ r: NetRequest, lists: [FwList]) -> String? {
        if let id = r.blockedList?.trimmingCharacters(in: .whitespaces), !id.isEmpty {
            guard let l = lists.first(where: { $0.id == id }) else { return FirewallText.blockedBy(FirewallText.removedList) }
            return FirewallText.blockedBy(name(l))
        }
        if let rule = r.blockedRule?.trimmingCharacters(in: .whitespaces), !rule.isEmpty {
            return FirewallText.blockedBy(FirewallText.byRule(DisplayText.safe(rule)))
        }
        return NetworkPlaces.blockedBy(r).map(FirewallText.blockedBy)
    }

    /// The default file name of an export: "<list name>.hosts.txt", without a slash or a colon.
    public static func exportName(_ l: FwList) -> String {
        let base = name(l).replacingOccurrences(of: "/", with: "-").replacingOccurrences(of: ":", with: "-")
        return "\(base).hosts.txt"
    }

    /// The name a new list gets from its file: the file's name without its ending, at most 60 characters.
    public static func defaultName(forFile path: String) -> String {
        let url = URL(fileURLWithPath: path)
        let base = url.deletingPathExtension().lastPathComponent.trimmingCharacters(in: .whitespacesAndNewlines)
        return String(base.prefix(maxName))
    }

    /// The longest name of an own list.
    public static let maxName = 60

    /// True when a name can be sent: 1 to 60 characters on one line.
    public static func nameOK(_ name: String) -> Bool {
        let t = name.trimmingCharacters(in: .whitespaces)
        return !t.isEmpty && t.count <= maxName && !t.contains(where: \.isNewline)
    }
}
