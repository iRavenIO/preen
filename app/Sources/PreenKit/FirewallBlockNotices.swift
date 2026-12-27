import Foundation

/// One notification about a destination the firewall blocked.
public struct FwBlockNotice: Equatable, Sendable {
    /// The id of the card of "Blocked" the click opens.
    public var groupID: String
    public var destination: String
    public var title: String
    public var body: String
}

/// Which new cards of "Blocked" to announce. The first reading that holds the firewall's data (a state, and the
/// blocked requests read once) only learns the cards already there. A new card is
/// announced once, unless its blocker is in Ads and trackers, the setting is off or the Firewall screen is in front;
/// at most one per destination in an hour and one in a minute in all. A card that is not announced counts as seen.
public struct FirewallBlockNotices: Sendable {
    public static let perDestination: TimeInterval = 3600
    public static let perMinute: TimeInterval = 60

    private let now: @Sendable () -> Date
    private var seen: Set<String> = []
    private var primed = false
    /// How many ids are remembered. Only for tests.
    var seenCount: Int { seen.count }
    private var lastByDestination: [String: Date] = [:]
    private var lastAny: Date?

    public init(now: @escaping @Sendable () -> Date = { Date() }) { self.now = now }

    /// Takes the cards the window holds now and gives the notices to post. The ids in `skip` got an ask panel: they
    /// count as seen and get no notice. A call without a state, or with `loaded` false (the blocked requests were not
    /// read yet), does not prime and announces nothing. After each call `seen` keeps only the ids still listed, so it
    /// cannot grow without limit; an id that leaves and comes back is a new block and is announced again.
    public mutating func take(_ groups: [FwBlockedGroup], state: FwState?, enabled: Bool, firewallInFront: Bool,
                              skip: Set<String> = [], loaded: Bool = true) -> [FwBlockNotice] {
        guard primed || (state != nil && loaded) else { return [] }
        let fresh = groups.filter { !seen.contains($0.id) }
        seen = Set(groups.map(\.id))
        guard primed else { primed = true; return [] }
        guard enabled, !firewallInFront else { return [] }
        let t = now()
        lastByDestination = lastByDestination.filter { t.timeIntervalSince($0.value) < Self.perDestination }
        var out: [FwBlockNotice] = []
        // Newest first: when the minute's limit leaves cards out, the notice is for the newest one.
        for g in fresh.sorted(by: { $0.newestSeq > $1.newestSeq }) {
            guard !skip.contains(g.id), Self.category(of: g, state: state) != "ads" else { continue }
            if let last = lastAny, t.timeIntervalSince(last) < Self.perMinute { break }
            if let last = lastByDestination[g.destination], t.timeIntervalSince(last) < Self.perDestination { continue }
            let line = FirewallBlockedGroups.blockerLine(group: g, state: state)
            out.append(FwBlockNotice(groupID: g.id, destination: g.destination, title: Self.title(g.destination),
                                     body: Self.body(line, canAllow: FirewallTimedAllow.canAllow(g, rules: state?.rules ?? []))))
            lastAny = t
            lastByDestination[g.destination] = t
        }
        return out
    }

    /// The category of the card's newest blocker: a list's category, "custom" for a rule, "" when not known.
    public static func category(of g: FwBlockedGroup, state: FwState?) -> String {
        guard let first = g.blockers.first else { return "" }
        return category(ofBlocker: first, state: state)
    }

    /// The category of one blocker ("list:<id>" or "rule:<id>"): a list's category, "custom" for a rule, "" when not known.
    public static func category(ofBlocker blocker: String, state: FwState?) -> String {
        if blocker.hasPrefix("rule:") { return "custom" }
        let id = String(blocker.dropFirst(5))
        if let l = state?.lists.first(where: { $0.id == id }) { return FirewallLists.category(of: l) }
        return FirewallLists.catalogue[id] ?? ""
    }

    /// "<destination> was blocked"
    public static func title(_ destination: String) -> String { "\(DisplayText.safe(Punycode.shown(destination))) was blocked" }

    /// "<blocker line>. Open Preen to allow it for a while." The second sentence only for a card the window can allow.
    public static func body(_ blockerLine: String, canAllow: Bool = true) -> String {
        var t = blockerLine.trimmingCharacters(in: .whitespaces)
        if t.hasSuffix(".") { t.removeLast() }
        return canAllow ? "\(t). Open Preen to allow it for a while." : "\(t)."
    }
}
