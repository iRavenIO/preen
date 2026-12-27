import Foundation

/// One card of the ask panel under the menu bar item: a blocked destination of a browser that Preen offers
/// to allow for a while.
public struct FwAskCard: Equatable, Sendable, Identifiable {
    /// The group's id.
    public var id: String
    public var group: FwBlockedGroup
    /// "<destination> was blocked"
    public var title: String
    /// "Blocked by <blocker line>."
    public var by: String

    public init(id: String, group: FwBlockedGroup, title: String, by: String) {
        self.id = id; self.group = group; self.title = title; self.by = by
    }

    /// Which app asked, under the title: the icon alone does not name it.
    public var asker: String {
        group.appKey.isEmpty || group.appName == FirewallText.unknownApp
            ? "Preen does not know which app."
            : "\(StrictText.name(group.appName)) tried to open it."
    }
}

/// Which new cards of "Blocked" get an ask panel. The first reading only learns the cards already there. A new card is
/// offered once, only while the firewall is on, for a destination the timed allow can allow, made by a browser, with
/// Ask on for it and not quiet, at most once per destination in a minute, at most three per reading, newest first. A
/// card is new when its newest blocked request is newer than the one last seen for it. A new card that is not offered
/// counts as seen. Nothing here allows anything: only the owner check and the helper do.
public struct FirewallAskCards: Sendable {
    public static let perDestination: TimeInterval = 60
    public static let atMost = 3

    private let now: @Sendable () -> Date
    /// The newest request sequence seen per group id.
    private var newest: [String: Int] = [:]
    private static let mostMarkers = 2000
    private var primed = false
    private var lastByDestination: [String: Date] = [:]

    public init(now: @escaping @Sendable () -> Date = { Date() }) { self.now = now }

    /// Takes the cards the window holds now and gives the cards to offer.
    public mutating func take(_ groups: [FwBlockedGroup], state: FwState?, settings: FirewallAskSettings,
                              firewallOn: Bool) -> [FwAskCard] {
        let fresh = groups.filter { g in newest[g.id].map { g.newestSeq != $0 } ?? true }
        for g in fresh { newest[g.id] = g.newestSeq }
        if newest.count > Self.mostMarkers {
            let ids = Set(groups.map(\.id))
            newest = newest.filter { ids.contains($0.key) }
        }
        guard primed else { primed = true; return [] }
        guard firewallOn else { return [] }
        let t = now()
        lastByDestination = lastByDestination.filter { t.timeIntervalSince($0.value) < Self.perDestination }
        var out: [FwAskCard] = []
        for g in fresh.sorted(by: { $0.newestSeq > $1.newestSeq }) {
            guard out.count < Self.atMost else { break }
            let dest = FirewallAsk.normalName(g.destination)
            guard !dest.isEmpty, FirewallTimedAllow.canAllow(g, rules: state?.rules ?? []), FirewallAsk.isBrowser(g) else { continue }
            guard Self.wants(g, state: state, settings: settings, now: t) else { continue }
            if let last = lastByDestination[dest], t.timeIntervalSince(last) < Self.perDestination { continue }
            let line = FirewallBlockedGroups.blockerNames(group: g, state: state)
            out.append(FwAskCard(id: g.id, group: g, title: FirewallBlockNotices.title(g.destination),
                                 by: FirewallTimedAllow.blockedBy(line)))
            lastByDestination[dest] = t
        }
        return out
    }

    /// True when Ask is on for the group's name: the person's choice for the name decides; else at least one of the
    /// blocking lists or rules has Ask on, each with its own category. And Preen is not quiet about the name.
    static func wants(_ g: FwBlockedGroup, state: FwState?, settings: FirewallAskSettings, now: Date) -> Bool {
        let dest = FirewallAsk.normalName(g.destination)
        guard !dest.isEmpty else { return false }
        let on: Bool
        if g.blockers.isEmpty {
            on = FirewallAsk.isOn(name: dest, blocker: nil, category: "", in: settings)
        } else {
            on = g.blockers.contains {
                FirewallAsk.isOn(name: dest, blocker: $0,
                                 category: FirewallBlockNotices.category(ofBlocker: $0, state: state), in: settings)
            }
        }
        return on && !FirewallAsk.isQuiet(name: dest, now: now, in: settings)
    }

    /// True when a card that waits may still be shown: the firewall is on, and Ask is on for at least one list or
    /// rule that blocks its destination (and the name is not quiet). Checked when the card's turn comes.
    public static func stillWanted(_ card: FwAskCard, state: FwState?, settings: FirewallAskSettings,
                                   firewallOn: Bool, now: Date) -> Bool {
        firewallOn && wants(card.group, state: state, settings: settings, now: now)
    }
}

/// Whether the pointer rests inside a panel's frame. The panel reads the pointer when it shows, because no enter
/// event comes when the pointer is already there.
public enum AskPointer {
    /// True when `point` is inside `frame`, both in screen coordinates.
    public static func isOver(_ point: CGPoint, frame: CGRect) -> Bool { frame.contains(point) }
}

/// The time an ask panel stays: it leaves after `length` seconds in which the person was at the Mac, the pointer was
/// not over the panel and no owner check was open. Pure, so that it is tested without a panel.
public struct AskCountdown: Equatable, Sendable {
    /// How long a panel stays while the person is there.
    public static let length: TimeInterval = 10
    /// The person is there when a key or pointer event came in the last this many seconds.
    public static let presentWithin: TimeInterval = 5
    /// How often the panel counts.
    public static let tickEvery: TimeInterval = 0.25

    public let length: TimeInterval
    public private(set) var elapsed: TimeInterval = 0

    public init(length: TimeInterval = AskCountdown.length) { self.length = length }

    /// Adds `dt` when the person is there and nothing holds the panel. True when the time is up.
    public mutating func tick(dt: TimeInterval, present: Bool, held: Bool) -> Bool {
        if present && !held && dt > 0 { elapsed = min(length, elapsed + dt) }
        return done
    }

    public var done: Bool { elapsed >= length }

    /// The part of the time left, from 1 to 0.
    public var fraction: Double { length > 0 ? max(0, min(1, 1 - elapsed / length)) : 0 }
}

extension FirewallAsk {
    /// Bundle ids of web browsers. A key that equals one or starts with it and a dot (a helper) is a browser.
    public static let browserIDs: [String] = [
        "com.apple.Safari", "com.apple.SafariTechnologyPreview", "com.apple.WebKit.Networking",
        "com.google.Chrome", "com.google.Chrome.beta", "com.google.Chrome.canary",
        "org.mozilla.firefox", "org.mozilla.firefoxdeveloperedition", "org.mozilla.nightly",
        "com.microsoft.edgemac", "com.brave.Browser", "company.thebrowser.Browser", "com.operasoftware.Opera",
        "com.vivaldi.Vivaldi", "com.duckduckgo.macos.browser", "com.kagi.kagimacOS", "app.zen-browser.zen",
        "org.chromium.Chromium",
    ]

    /// The app folder names of the same browsers, for a key that is a path.
    public static let browserFolders: Set<String> = [
        "safari", "safari technology preview",
        "google chrome", "google chrome beta", "google chrome canary", "google chrome dev",
        "firefox", "firefox developer edition", "firefox nightly",
        "microsoft edge", "microsoft edge beta", "microsoft edge dev", "microsoft edge canary",
        "brave browser", "arc", "opera", "vivaldi", "duckduckgo", "orion", "zen", "zen browser", "chromium",
    ]

    /// True when the group's app is a web browser or a helper process inside one. The engine's app key is the bundle
    /// id, else "path:<executable>", else "name:<name>"; the app's path, when known, is checked as well.
    public static func isBrowser(_ g: FwBlockedGroup) -> Bool {
        let key = g.appKey.trimmingCharacters(in: .whitespaces)
        if key.hasPrefix("path:") {
            if inBrowserFolder(String(key.dropFirst(5))) { return true }
        } else if !key.hasPrefix("name:"), isBrowserID(key) {
            return true
        }
        return inBrowserFolder(g.appPath)
    }

    static func isBrowserID(_ id: String) -> Bool {
        let k = id.lowercased()
        guard !k.isEmpty else { return false }
        return browserIDs.contains { b in
            let b = b.lowercased()
            return k == b || k.hasPrefix(b + ".")
        }
    }

    /// True when a part of the path is "<browser>.app".
    static func inBrowserFolder(_ path: String) -> Bool {
        guard path.hasPrefix("/") else { return false }
        for part in path.split(separator: "/") {
            let p = part.lowercased()
            guard p.hasSuffix(".app") else { continue }
            if browserFolders.contains(String(p.dropLast(4))) { return true }
        }
        return false
    }

    // MARK: The panel's words

    public static let panelAllowFor = "Allow for"
    public static let panelReload = "After Allow, load the page again."
    public static let panelNoAnswer = "If you do nothing, it stays blocked."
    public static let panelDeny = "Keep Blocked"
    public static let panelAllow = "Allow"
    /// Shown when another change of the firewall was still running.
    public static let panelBusy = "Another change is still running. Try again in a moment."
}
