import Foundation

// A rule for one app: which app, what such a rule can be about, and when it can be made.

extension FwState {
    /// True when a rule for one app is carried out: the firewall is on and the network filter runs.
    public var canLimitToApp: Bool { enabled && filter?.state == .on }
}

extension FirewallText {
    public static let scopeLabel = "For"
    public static let everyApp = "Every app"
    public static let chooseApp = "Choose App…"
    public static func onlyApp(_ name: String) -> String { "Only \(DisplayText.safe(name))" }
    /// The kind "app" of the Add Rule sheet: the rule is about all connections of the app.
    public static let everything = "Everything"
    public static let everythingNote = "All connections of this app."
    /// What a name means in a rule for one app.
    public static let appNameNote = "A name counts for the addresses Preen has seen for it, so a first connection can get through."
    /// The choice "Only <app>" while the filter does not run any more: nothing is sent.
    public static let onlyAppGone = "The network filter is not on now, so Preen cannot block this for one app only."
    /// Said after a rule for one app: whether it counts already stands beside the rule.
    public static let appRuleAdded = "Rule added. Firewall shows whether it is in force."
    public static let notAnApp = "Preen cannot read which app this is."
    public static let allowNeedsTeam = "Here Preen can allow only apps by Apple. Any other app is allowed when strict mode asks about it."

    /// The kinds a rule for one app can have: the network filter cannot do countries and cities.
    public static let appKinds: Set<String> = ["domain", "host", "ip", "range", "port", "app"]
    /// The kinds the Add Rule sheet offers for one app.
    public static var addKindsForApp: [(kind: String, name: String, placeholder: String)] {
        [("app", everything, "")] + addKinds.filter { appKinds.contains($0.kind) }
    }
}

extension FirewallMath {
    /// The app of a group as a rule names it; nil for one without a bundle id the firewall takes.
    public static func app(of group: NetGroup) -> FwApp? {
        guard let id = group.bundleID, isBundleID(id) else { return nil }
        return FwApp(bundleID: id, name: group.name.isEmpty ? id : group.name)
    }

    /// The choices for one app only: without those the network filter cannot do.
    public static func choices(_ all: [FirewallChoice], only app: FwApp) -> [FirewallChoice] {
        all.filter { FirewallText.appKinds.contains($0.rule.kind) }.map { c in
            var c = c
            c.rule.app = app
            return c
        }
    }

    /// The letters the firewall takes in a bundle id.
    static func isBundleID(_ id: String) -> Bool {
        (1...255).contains(id.utf8.count) && id.utf8.allSatisfy {
            (48...57).contains($0) || (65...90).contains($0) || (97...122).contains($0) || $0 == 45 || $0 == 46 || $0 == 95
        }
    }
}

extension FwApp {
    /// True for an app whose allow rule counts: one with a team, or one of Apple.
    public var canBeAllowed: Bool { teamID?.isEmpty == false || bundleID.lowercased().hasPrefix("com.apple.") }

    /// The app in a bundle the person picked; nil when it names no bundle id the firewall takes. The team is
    /// not read here: a block needs none, and an allow is made where strict mode asks, with the team of the running code.
    public static func read(bundle path: String) -> FwApp? {
        let url = URL(fileURLWithPath: path)
        guard let data = try? Data(contentsOf: url.appendingPathComponent("Contents/Info.plist")),
              let info = (try? PropertyListSerialization.propertyList(from: data, format: nil)) as? [String: Any],
              let id = info["CFBundleIdentifier"] as? String, FirewallMath.isBundleID(id) else { return nil }
        let name = [info["CFBundleDisplayName"], info["CFBundleName"]].compactMap { $0 as? String }.first { !$0.isEmpty }
            ?? url.deletingPathExtension().lastPathComponent
        return FwApp(bundleID: id, name: String(name.prefix(60)))
    }
}
