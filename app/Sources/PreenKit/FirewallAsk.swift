import Foundation

/// The person's Ask choices, kept in the app's settings. Ask is a matter of the window alone: the helper
/// blocks as before, and no value here allows anything.
public struct FirewallAskSettings: Codable, Equatable, Sendable {
    /// Keys `cat:<id>`, `list:<id>`, `rule:<id>` and `name:<host>`; the value is whether Ask is on.
    public var ask: [String: Bool] = [:]
    /// A name and the time, in seconds since 1970, until which Preen does not ask about it.
    public var quiet: [String: Double] = [:]

    public init(ask: [String: Bool] = [:], quiet: [String: Double] = [:]) {
        self.ask = ask; self.quiet = quiet
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ask = (try? c.decodeIfPresent([String: Bool].self, forKey: .ask)) ?? [:]
        quiet = (try? c.decodeIfPresent([String: Double].self, forKey: .quiet)) ?? [:]
    }

    enum CodingKeys: String, CodingKey { case ask, quiet }
}

/// How Ask resolves, and its words. The narrowest level the person set decides: a name, then what blocked
/// it (a list or a rule), then its category; with none set, Ask is on for Content only.
public enum FirewallAsk {
    /// How long Preen does not ask again about a name whose panel left with no answer.
    public static let quietFor: TimeInterval = 86_400

    public static func categoryKey(_ id: String) -> String { "cat:" + id }
    public static func listKey(_ id: String) -> String { "list:" + id }
    public static func ruleKey(_ id: String) -> String { "rule:" + id }
    public static func nameKey(_ host: String) -> String { "name:" + normalName(host) }

    /// A name as the keys hold it: no spaces around it, lower case, no dot at the end.
    public static func normalName(_ host: String) -> String {
        var n = host.trimmingCharacters(in: .whitespaces).lowercased()
        while n.hasSuffix(".") { n.removeLast() }
        return n
    }

    /// The name and its parent domains, narrowest first: "a.b.example.com", "b.example.com", "example.com".
    /// An address has no parents.
    static func nameAndParents(_ host: String) -> [String] {
        let n = normalName(host)
        guard !n.contains(":"), n.contains(where: \.isLetter) else { return [n] }
        var parts = n.split(separator: ".").map(String.init)
        var out: [String] = []
        while parts.count >= 2 {
            out.append(parts.joined(separator: "."))
            parts.removeFirst()
        }
        return out.isEmpty ? [n] : out
    }

    /// The names the person denied or turned Ask off for, in order of the alphabet.
    public static func deniedNames(in s: FirewallAskSettings) -> [String] {
        s.ask.compactMap { k, v in !v && k.hasPrefix("name:") ? String(k.dropFirst(5)) : nil }.sorted()
    }

    /// With nothing set, Ask is on for Content and off for every other category.
    public static func defaultOn(category: String) -> Bool { category == "content" }

    /// name, then blocker ("list:<id>" or "rule:<id>"), then category, then the default.
    public static func isOn(name: String?, blocker: String?, category: String, in s: FirewallAskSettings) -> Bool {
        if let name, !name.isEmpty {
            // A choice for a name also holds for the names under it, as a list's name blocks those too.
            for n in nameAndParents(name) { if let v = s.ask["name:" + n] { return v } }
        }
        if let blocker, !blocker.isEmpty, let v = s.ask[blocker] { return v }
        if let v = s.ask[categoryKey(category)] { return v }
        return defaultOn(category: category)
    }

    /// Turning Ask on asks first for everything but Content.
    public static func needsWarning(category: String) -> Bool { category != "content" }

    /// True while Preen does not ask about `name`.
    public static func isQuiet(name: String, now: Date, in s: FirewallAskSettings) -> Bool {
        guard let until = s.quiet[normalName(name)] else { return false }
        return until > now.timeIntervalSince1970
    }

    /// Drops quiet entries whose time has passed.
    public static func pruned(_ s: FirewallAskSettings, now: Date) -> FirewallAskSettings {
        var out = s
        let t = now.timeIntervalSince1970
        out.quiet = s.quiet.filter { $0.value > t }
        return out
    }

    /// True for a list whose names sheet is offered: a block list whose data is there, not a geography list.
    public static func namesOffered(_ l: FwList) -> Bool {
        l.available && !l.allows && !FirewallLists.isGeography(l)
    }

    /// True for a list that offers Ask: a block list whose data is there, not a geography list.
    public static func offersAsk(_ l: FwList) -> Bool { namesOffered(l) }

    /// True for a rule that offers Ask: a block rule (an allow rule blocks nothing).
    public static func offersAsk(_ r: FwRule) -> Bool { r.action != "allow" }

    /// True for a group with at least one row that offers Ask.
    public static func offersAsk(_ g: FwListGroup) -> Bool {
        g.lists.contains(where: offersAsk) || g.rules.contains(where: offersAsk)
    }

    /// The state of a group's Ask switch, over the rows of the group that offer Ask and are on: on when
    /// Ask resolves on for each, off when for none or when there is no such row, mixed otherwise. A choice for one
    /// name does not count.
    public static func groupAskState(_ g: FwListGroup, in s: FirewallAskSettings) -> FwSwitchState {
        // Each list resolves with its own category, as its row and the watcher do.
        var on = 0
        var total = 0
        for l in g.lists where offersAsk(l) && l.on {
            total += 1
            if isOn(name: nil, blocker: listKey(l.id), category: FirewallLists.category(of: l), in: s) { on += 1 }
        }
        for r in g.rules where offersAsk(r) && !r.off {
            total += 1
            if isOn(name: nil, blocker: ruleKey(r.id), category: "custom", in: s) { on += 1 }
        }
        return FwSwitchState(on: on, of: total)
    }

    /// Sets the category's choice to `on` and removes the own choices of its lists and rules, so that all follow
    /// it. The choices for names and the quiet names are kept.
    public static func settingGroup(_ s: FirewallAskSettings, category: String, lists: [FwList], ruleIDs: [String],
                                    on: Bool) -> FirewallAskSettings {
        var out = s
        out.ask[categoryKey(category)] = on
        // A list whose own category differs from the group's does not follow the category key: it gets its own.
        for l in lists { out.ask[listKey(l.id)] = l.category != category ? on : nil }
        for id in ruleIDs { out.ask[ruleKey(id)] = nil }
        return out
    }

    // MARK: Words

    /// The caption under a row's Ask switch, and under its block switch.
    public static let askCaption = "Ask to allow"
    public static let blockCaption = "Block"
    /// The accessibility value of a switch that is on for some of its rows.
    public static let someOn = "some on"
    public static let askColumn = "Ask"
    public static let blockColumn = "Block"
    public static let turnOn = "Turn On"
    /// The heading of the names the person denied, and the button that lets Preen ask about one again.
    public static let deniedHeading = "Sites you denied"
    public static let deniedDetail = "Preen does not ask about these."
    public static let askAgain = "Ask Again"
    /// The line of the names sheet for a search that holds something no name can hold.
    public static let badSearch = "Names hold only letters, digits, dots, hyphens and underscores."

    /// The title of the confirmation before Ask is turned on.
    public static func warningTitle(_ name: String) -> String { "Ask to allow \(name)?" }

    /// The text of the confirmation, by the category of what Ask is turned on for.
    public static func warningText(category: String) -> String {
        switch category {
        case "security":
            "These lists hold sites that can harm this Mac or steal passwords. With this on, Preen asks when one is "
                + "blocked and offers to allow it for a while. An allow still needs Touch ID or your password."
        case "ads":
            "These lists hold advertisers and trackers. One page can call many of them, so Preen may ask often. "
                + "An allow still needs Touch ID or your password."
        default:
            "With this on, Preen asks when one of these is blocked and offers to allow it for a while. "
                + "An allow still needs Touch ID or your password."
        }
    }
}
