import Foundation

/// One group of the rule list: the rules of one kind, under its heading.
public struct FirewallRuleGroup: Equatable, Identifiable, Sendable {
    public var kind: String
    public var heading: String
    public var rules: [FwRule]
    public var id: String { kind }
}

/// The words of the Firewall screen and of the Block sheet.
public enum FirewallText {
    public static let title = "Firewall"
    public static let switchLabel = "Block connections by rule"
    public static let statusOff = "The firewall is off. Rules are kept and not applied."
    public static let statusOn = "On. Rules are applied by pf, the packet filter of macOS."
    public static let statusWaiting = "On. Waiting for the helper to apply the rules."
    public static func errorLine(_ error: String) -> String { "The firewall could not apply its rules: \(error)" }
    public static let loading = "Reading the firewall…"
    public static let failed = "Preen could not read the firewall."
    public static let noAnswer = "The firewall did not answer."
    public static let tryAgain = "Try again"
    public static let noHelper = "The firewall needs Preen's helper. Switch it on in Settings."
    public static let openSettings = "Open Settings"

    // The rule list.
    public static let rulesSection = "Rules"
    public static let listsSection = "Lists"
    public static let noRules = "No rules yet. Add one here, or press Block… on a connection in Network."
    public static let remove = "Remove"
    public static let block = "Block"
    public static let allow = "Allow"
    public static let cut = "Some addresses of the rules are not blocked: pf holds at most 200,000 addresses in each table."
    public static let truncated = "Not every rule is shown: the list is too long to show here in full."

    /// The kinds in the order of the list, with their headings.
    public static let kinds: [(kind: String, heading: String)] = [
        ("domain", "Domains"), ("host", "Hosts"), ("ip", "Addresses"), ("range", "Ranges"), ("port", "Ports"),
        ("country", "Countries"), ("app", "Apps"),
    ]

    /// The rules by kind, in the list's order. A kind with no rule is left out; a kind the window does not know is
    /// never hidden: it comes last under its own name.
    public static func groups(_ rules: [FwRule]) -> [FirewallRuleGroup] {
        var out: [FirewallRuleGroup] = []
        for k in kinds {
            let rs = rules.filter { $0.kind == k.kind }
            if !rs.isEmpty { out.append(FirewallRuleGroup(kind: k.kind, heading: k.heading, rules: rs)) }
        }
        let known = Set(kinds.map(\.kind))
        var other: [String] = []
        for r in rules where !known.contains(r.kind) && !other.contains(r.kind) { other.append(r.kind) }
        for k in other {
            out.append(FirewallRuleGroup(kind: k, heading: k, rules: rules.filter { $0.kind == k }))
        }
        return out
    }

    public static func action(_ a: String) -> String { a == "allow" ? allow : block }

    /// "outgoing", "incoming" or "both ways".
    public static func direction(_ d: String) -> String {
        switch d {
        case "in": "incoming"
        case "both": "both ways"
        default: "outgoing"
        }
    }

    /// The name of a country code in English, when the system knows it.
    public static func countryName(_ code: String, given: String? = nil) -> String {
        if let g = given?.trimmingCharacters(in: .whitespaces), !g.isEmpty { return g }
        return Locale(identifier: "en_US").localizedString(forRegionCode: code.uppercased()) ?? code.uppercased()
    }

    /// What a rule targets, in words: a country's name and then its code, an app's name, else the value.
    public static func value(_ r: FwRule) -> String {
        switch r.kind {
        case "country":
            let code = r.value.uppercased()
            let name = countryName(code)
            return name == code ? code : "\(name) (\(code))"
        case "app":
            if let n = r.app?.name, !n.isEmpty { return DisplayText.safe(n) }
            return DisplayText.safe(r.app?.bundleID ?? r.value)
        default:
            return DisplayText.safe(r.value)
        }
    }

    /// "only for <app>" for a rule that is not an app rule and names an app; nil otherwise.
    public static func onlyFor(_ r: FwRule) -> String? {
        guard r.kind != "app", let n = r.app?.name, !n.isEmpty else { return nil }
        return "only for \(DisplayText.safe(n))"
    }

    /// The quiet line under a rule: its reason, as the engine sends it. Nil when there is none.
    public static func reason(_ r: FwRule) -> String? {
        guard let t = r.reason?.trimmingCharacters(in: .whitespaces), !t.isEmpty else { return nil }
        return DisplayText.safe(t)
    }

    /// The status line under the header.
    public static func status(_ s: FwState) -> String? {
        if !s.enabled { return statusOff }
        if s.active { return statusOn }
        if (s.error ?? "").isEmpty { return statusWaiting }
        return nil
    }

    // The lists.
    public static let listNames: [String: String] = [
        "trackers": "Trackers and ads",
        "malware": "Known malware hosts",
    ]
    public static func listName(_ id: String) -> String { listNames[id] ?? DisplayText.safe(id) }

    // The Add Rule sheet.
    public static let addRule = "Add Rule…"
    public static let addTitle = "Add a Rule"
    public static let actionLabel = "Action"
    public static let kindLabel = "Kind"
    public static let valueLabel = "Value"
    public static let directionLabel = "Direction"
    public static let cancel = "Cancel"
    public static let add = "Add"
    /// The kinds the sheet offers, with their names and placeholders. An app rule is made from Network.
    public static let addKinds: [(kind: String, name: String, placeholder: String)] = [
        ("domain", "Domain", "example.com"), ("host", "Host", "api.example.com"), ("ip", "Address", "203.0.113.7"),
        ("range", "Range", "203.0.113.0/24"), ("port", "Port", "tcp 443"), ("country", "Country", "DE"),
    ]
    public static func placeholder(_ kind: String) -> String { addKinds.first { $0.kind == kind }?.placeholder ?? "" }
    public static let directions: [(value: String, name: String)] = [("out", "Outgoing"), ("in", "Incoming"), ("both", "Both ways")]

    // The Block sheet.
    public static let blockButton = "Block…"
    public static let blockTitle = "Block a Connection"
    public static func choiceHost(_ h: String) -> String { "This host: \(DisplayText.safe(h))" }
    public static func choiceDomain(_ d: String) -> String { "The domain: \(DisplayText.safe(d)) and its subdomains" }
    public static func choiceAddress(_ ip: String) -> String { "This address: \(DisplayText.safe(ip))" }
    public static func choiceRange(_ r: String) -> String { "The range: \(r)" }
    public static func choiceCountry(_ name: String) -> String { "The country: \(DisplayText.safe(name))" }
    public static func choiceApp(_ app: String) -> String { "The app: keep \(DisplayText.safe(app)) offline" }
    public static let needsFilter = "Needs the network filter. Turn it on in Settings."
    public static let appliedByPf = "Applied by pf."
    public static let offSaved = "The firewall is off. The rule is saved and applies when you turn it on."
    public static let blocked = "Blocked. See Firewall for the rule."

    // MARK: Blocked requests and the row on the Protection page (design section 16)

    /// The title of the list of blocked requests.
    public static let blockedSection = "Blocked"
    /// The list of blocked requests when it is empty.
    public static let nothingBlocked = "Nothing was blocked yet."
    /// The last column of a blocked request: what blocked it.
    public static func blockedBy(_ by: String) -> String { "by \(by)" }
    /// The state on the Firewall row of the Protection page: the status line of the Firewall screen's header, the
    /// apply error line when pf is not carrying out the rules, or the line the screen shows instead of its state.
    public static func rowState(_ state: FirewallModel.State) -> String {
        switch state {
        case .ready(let s):
            if let line = status(s) { return line }
            return errorLine(DisplayText.safe((s.error ?? "").trimmingCharacters(in: .whitespaces)))
        case .noHelper: return noHelper
        case .loading: return loading
        case .failed(let words): return words
        }
    }
}
