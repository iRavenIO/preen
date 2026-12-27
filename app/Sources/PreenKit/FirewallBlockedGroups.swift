import Foundation

/// One card of "Blocked" on the Firewall screen: the blocked requests of one app to one destination.
public struct FwBlockedGroup: Equatable, Identifiable, Sendable {
    /// The app's key and the destination, one string.
    public var id: String
    /// The app's key; "" for requests that name no app.
    public var appKey: String
    /// The app's name as shown; "Unknown app" for the requests that name no app's key, or when none names the app.
    public var appName: String
    /// The app's path for its icon; "" when it is not known.
    public var appPath: String
    /// The blocked name, else the host name, else the address.
    public var destination: String
    /// The countries of the group, newest first, each once.
    public var countries: [String]
    /// How many blocked requests the group holds.
    public var count: Int
    /// When the newest request was.
    public var newest: Date
    /// The sequence number of the newest request: the groups are ordered by it.
    public var newestSeq: Int
    /// What blocked the requests, newest first, each once: "list:<id>" or "rule:<id>".
    public var blockers: [String]
    /// The five newest requests, newest first.
    public var recent: [NetRequest]

    public init(id: String, appKey: String, appName: String, appPath: String = "", destination: String,
                countries: [String], count: Int, newest: Date, newestSeq: Int, blockers: [String], recent: [NetRequest]) {
        self.id = id; self.appKey = appKey; self.appName = appName; self.appPath = appPath
        self.destination = destination; self.countries = countries; self.count = count; self.newest = newest
        self.newestSeq = newestSeq; self.blockers = blockers; self.recent = recent
    }

    /// The `fw_log` filter that holds every row of the group and as few others as it can: the one list when a list
    /// blocked all of them, "rules" when rules did, else "" (all).
    public var logFilter: String {
        if blockers.count == 1, blockers[0].hasPrefix("list:") { return blockers[0] }
        if !blockers.isEmpty, blockers.allSatisfy({ $0.hasPrefix("rule:") }) { return "rules" }
        return ""
    }
}

/// "Blocked" as cards, decided from the blocked requests alone.
public enum FirewallBlockedGroups {
    /// How many cards the Firewall screen shows; the log has the rest.
    public static let limit = 10
    /// How many requests an open card lists.
    public static let recentCount = 5

    /// The blocked requests grouped by app and destination, newest group first. `limit` nil keeps every group.
    /// `path` gives the path of an app's icon by its key.
    public static func groups(from requests: [NetRequest], limit: Int? = FirewallBlockedGroups.limit,
                              path: (String) -> String? = { _ in nil }) -> [FwBlockedGroup] {
        var order: [String] = []
        var members: [String: [NetRequest]] = [:]
        for r in requests where r.blocked {
            let id = groupID(app: appKey(of: r), destination: destination(of: r))
            if members[id] == nil { order.append(id) }
            members[id, default: []].append(r)
        }
        var out: [FwBlockedGroup] = []
        for id in order {
            let rs = (members[id] ?? []).sorted { $0.seq > $1.seq }
            guard let first = rs.first else { continue }
            let key = appKey(of: first)
            let named = rs.lazy.compactMap { r -> String? in
                let n = DisplayText.safe(r.name ?? "").trimmingCharacters(in: .whitespaces)
                return n.isEmpty ? nil : n
            }.first
            var countries: [String] = []
            for r in rs {
                let c = NetworkText.country(r)
                if !c.isEmpty && !countries.contains(c) { countries.append(c) }
            }
            var blockers: [String] = []
            for r in rs {
                if let b = blocker(of: r), !blockers.contains(b) { blockers.append(b) }
            }
            out.append(FwBlockedGroup(id: id, appKey: key, appName: key.isEmpty ? FirewallText.unknownApp : named ?? FirewallText.unknownApp,
                                      appPath: key.isEmpty ? "" : path(key) ?? "", destination: destination(of: first),
                                      countries: countries, count: rs.count, newest: first.at, newestSeq: first.seq,
                                      blockers: blockers, recent: Array(rs.prefix(recentCount))))
        }
        out.sort { $0.newestSeq > $1.newestSeq }
        if let limit { return Array(out.prefix(limit)) }
        return out
    }

    /// The app's key of a request; "" when it names none.
    public static func appKey(of r: NetRequest) -> String {
        (r.app ?? "").trimmingCharacters(in: .whitespaces)
    }

    static func groupID(app: String, destination: String) -> String { "\(app)\u{1F}\(destination)" }

    /// Where a blocked request went, as the card names it: the blocked name when the request carries one, else the
    /// host name, else the address.
    public static func destination(of r: NetRequest) -> String {
        if let n = blockedName(r) { return n }
        return NetworkPlaces.blockedWhat(r)
    }

    /// The domain the list or rule matched, when `blocked_by` names one: "<name> (<list>)" or "<name>". An address,
    /// a range or a country code is no name.
    public static func blockedName(_ r: NetRequest) -> String? {
        guard var t = r.blockedBy?.trimmingCharacters(in: .whitespaces), !t.isEmpty else { return nil }
        if t.hasSuffix(")"), let open = t.range(of: " (", options: .backwards) {
            t = String(t[..<open.lowerBound]).trimmingCharacters(in: .whitespaces)
        }
        guard t.contains("."), t.contains(where: \.isLetter),
              !t.contains(where: { $0 == "/" || $0 == ":" || $0.isWhitespace }) else { return nil }
        return DisplayText.safe(t)
    }

    /// What blocked one request: "list:<id>", "rule:<id>", or nil when the request does not say.
    public static func blocker(of r: NetRequest) -> String? {
        if let id = r.blockedList?.trimmingCharacters(in: .whitespaces), !id.isEmpty { return "list:\(id)" }
        if let id = r.blockedRule?.trimmingCharacters(in: .whitespaces), !id.isEmpty { return "rule:\(id)" }
        return nil
    }

    /// True when a request of the log belongs to the group: a blocked request of the same app to the same destination.
    public static func matches(_ request: NetRequest, group: FwBlockedGroup) -> Bool {
        request.blocked && appKey(of: request) == group.appKey && destination(of: request) == group.destination
    }

    /// The card's first quiet line: the destination, the countries, and when the newest was.
    public static func summary(_ g: FwBlockedGroup, now: Date) -> String {
        [Punycode.shown(g.destination), FirewallText.countries(g.countries), NetworkText.ago(g.newest, now: now)]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// The card's second quiet line: what blocked the group, the newest blocker first, ", and n more" for the others.
    public static func blockerLine(group: FwBlockedGroup, state: FwState?) -> String {
        guard let first = group.blockers.first else { return FirewallText.blockedByFirewall }
        let line = blockerWords(first, state: state)
        let more = group.blockers.count - 1
        return more > 0 ? FirewallText.andMore(line, more) : line
    }

    /// What blocked the group, every blocker named: at most three names, then "and <n> more". For the ask card, which
    /// must say each list that blocks the name.
    public static func blockerNames(group: FwBlockedGroup, state: FwState?) -> String {
        guard !group.blockers.isEmpty else { return FirewallText.blockedByFirewall }
        let names = group.blockers.map { blockerWords($0, state: state) }
        let shown = names.prefix(3).joined(separator: ", ")
        return names.count > 3 ? "\(shown) and \(names.count - 3) more" : shown
    }

    /// One blocker in words: "<Category>: <list>", "Custom: <list>", "Custom: rule <words>", "Geography: <list>".
    static func blockerWords(_ key: String, state: FwState?) -> String {
        if key.hasPrefix("list:") {
            let id = String(key.dropFirst(5))
            if let l = state?.lists.first(where: { $0.id == id }) {
                let heading: String
                if !l.builtin {
                    heading = FirewallText.categoryCustom
                } else {
                    let c = FirewallLists.category(of: l)
                    heading = FirewallLists.categories.first { $0.id == c }?.heading ?? FirewallText.categoryOther
                }
                return "\(heading): \(FirewallLists.name(l))"
            }
            if let c = FirewallLists.catalogue[id], let heading = FirewallLists.categories.first(where: { $0.id == c })?.heading {
                return "\(heading): \(FirewallText.listName(id))"
            }
            return FirewallText.blockedByFirewall
        }
        if key.hasPrefix("rule:") {
            let id = String(key.dropFirst(5))
            let rule = state?.rules.first { $0.id == id }
            if let name = rule.flatMap(FirewallLists.appName) { return "\(FirewallText.categoryCustom): \(FirewallText.ruleFor(name))" }
            let words = rule.map(FirewallText.value) ?? DisplayText.safe(id)
            return "\(FirewallText.categoryCustom): \(FirewallText.byRule(words))"
        }
        return FirewallText.blockedByFirewall
    }
}
