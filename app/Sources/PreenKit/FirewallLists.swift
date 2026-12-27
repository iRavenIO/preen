import Foundation

/// One category of the Lists section: its heading and its lists, in the order the engine sent them. The custom
/// group also holds the person's rules.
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

/// The state of a group's switch: on when every row is on, off when none is, mixed when some are.
public enum FwSwitchState: Equatable, Sendable {
    case off, mixed, on

    /// The state of `on` rows out of `total`; no row at all is off.
    public init(on: Int, of total: Int) {
        if on <= 0 || total <= 0 { self = .off } else if on >= total { self = .on } else { self = .mixed }
    }

    /// The test mark and the word of each state: "on", "mixed" or "off".
    public var mark: String {
        switch self {
        case .off: "off"
        case .mixed: "mixed"
        case .on: "on"
        }
    }

    /// What a click asks for: off and mixed turn everything on, on turns everything off.
    public var clickTurnsOn: Bool { self != .on }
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

    /// "Added <date>" for an own list with a time, else nil.
    public static func added(_ l: FwList, locale: Locale = .current, timeZone: TimeZone = .current) -> String? {
        guard !l.builtin, l.version > 0 else { return nil }
        var style = Date.FormatStyle(date: .abbreviated, time: .omitted, locale: locale)
        style.timeZone = timeZone
        return FirewallText.addedOn(Date(timeIntervalSince1970: TimeInterval(l.version)).formatted(style))
    }

    /// The categories the log can be filtered by.
    public static let logCategories = categories

    /// The category of each built-in list, for an engine that does not send it.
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

    /// On when every list of the group that is there is on, off when none is (or none is there), mixed otherwise.
    public static func categoryState(_ g: FwListGroup) -> FwSwitchState {
        // A list that waits shows its switch's choice.
        let there = g.lists.filter { $0.available || waits($0) != nil }
        return FwSwitchState(on: there.filter(\.on).count, of: there.count)
    }

    /// "<n> of <m> on", counting only the lists that are there.
    public static func categoryCount(_ g: FwListGroup) -> String {
        let there = g.lists.filter(\.available)
        if there.isEmpty, !g.lists.isEmpty {
            return g.lists.contains { waits($0) != nil } ? FirewallText.waitingShort : FirewallText.notAvailable
        }
        return FirewallText.ofOn(there.filter(\.on).count, there.count)
    }

    /// "<n> of <m> on" for Custom: the person's lists and rules together.
    public static func customCount(_ g: FwListGroup) -> String {
        let lists = g.lists.filter { waits($0) == nil }, rules = g.rules.filter { !waits($0) }
        let on = lists.filter(\.on).count + rules.filter { !$0.off }.count
        if lists.isEmpty, rules.isEmpty, !g.lists.isEmpty || !g.rules.isEmpty { return FirewallText.waitingShort }
        return FirewallText.ofOn(on, lists.count + rules.count)
    }

    /// The same three states over the person's lists and rules together: a rule is on when it is not off. An empty
    /// Custom is off.
    public static func customState(_ g: FwListGroup) -> FwSwitchState {
        FwSwitchState(on: g.lists.filter(\.on).count + g.rules.filter { !$0.off }.count, of: g.lists.count + g.rules.count)
    }

    /// The state of any group's block switch: Custom counts lists and rules, the others their lists that are there.
    public static func state(_ g: FwListGroup) -> FwSwitchState {
        g.category == "custom" ? customState(g) : categoryState(g)
    }

    /// The count next to any category: Custom counts lists and rules, the others their lists that are there.
    public static func count(_ g: FwListGroup) -> String {
        g.category == "custom" ? customCount(g) : categoryCount(g)
    }

    /// The engine's reason a list does nothing yet; nil from an older engine and for a list that works.
    public static func waits(_ l: FwList) -> String? {
        guard let t = l.reason?.trimmingCharacters(in: .whitespaces), !t.isEmpty else { return nil }
        return DisplayText.safe(t)
    }

    /// True for a rule that is on and waits for its data.
    public static func waits(_ r: FwRule) -> Bool { !r.off && r.reason == FirewallText.waitingData }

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
    public static func detail(_ l: FwList, signedIn: Bool = false) -> String {
        if let why = waits(l) { return FirewallText.waiting(why, signedIn: signedIn) }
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

    /// The app a rule is for, by its name; nil for a rule without one.
    public static func appName(_ rule: FwRule) -> String? {
        guard let app = rule.app else { return nil }
        let name = app.name.trimmingCharacters(in: .whitespaces)
        return DisplayText.safe(name.isEmpty ? app.bundleID : name)
    }

    /// What the helper writes as `blocked_by` for a flow that a cut blocked.
    static let cutBlockedBy = "the network of an agent was cut"

    /// What blocked a request of the log, with "by": the list's name when a list did, "a removed list" when that
    /// list is no longer there, the rule's app or value when a rule did, else the engine's own words. Nil when nothing says.
    public static func blockedByText(_ r: NetRequest, lists: [FwList], rules: [FwRule]? = nil,
                                     cutAgent: String? = nil) -> String? {
        if r.blockedBy == cutBlockedBy { return AgentControlText.historyCut(agent: r.blockedAgent ?? cutAgent) }
        if let id = r.blockedList?.trimmingCharacters(in: .whitespaces), !id.isEmpty {
            guard let l = lists.first(where: { $0.id == id }) else { return FirewallText.blockedBy(FirewallText.removedList) }
            return FirewallText.blockedBy(name(l))
        }
        if let rule = r.blockedRule?.trimmingCharacters(in: .whitespaces), !rule.isEmpty {
            let found = rules?.first { $0.id == rule }
            if let name = found.flatMap(appName) { return FirewallText.blockedBy(FirewallText.ruleFor(name)) }
            if let found { return FirewallText.blockedBy(FirewallText.byRule(FirewallText.value(found))) }
            // Never the id. Without the rules it is not known whether the rule is gone: the engine's words then.
            if rules != nil { return FirewallText.blockedBy(FirewallText.ruleGone) }
        }
        return NetworkPlaces.blockedBy(r).map(FirewallText.blockedBy)
    }

    /// The same without "by" and with a capital, for a column that is headed "Blocked by".
    public static func blockedByColumn(_ text: String) -> String {
        let bare = text.hasPrefix("by ") ? String(text.dropFirst(3)) : text
        // A name or an address keeps its own letters; only Preen's own words get the capital.
        let own = ["rule ", "a ", "the "].contains { bare.hasPrefix($0) }
        return own ? bare.prefix(1).uppercased() + bare.dropFirst() : bare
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
