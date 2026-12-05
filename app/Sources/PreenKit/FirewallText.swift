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
    /// The status line of the loading state on the first open.
    public static let reading = "Reading the firewall's rules…"
    public static let failed = "Preen could not read the firewall."
    public static let noAnswer = "The firewall did not answer."
    public static let tryAgain = "Try again"
    public static let noHelper = "The firewall needs Preen's helper. Switch it on in Settings."
    public static let openSettings = "Open Settings"
    /// The line and the button without the helper, when this screen can turn the helper on itself.
    public static let noHelperHere = "The firewall needs Preen's helper."
    public static let turnOnHelper = "Turn On Helper"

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
        ("country", "Countries"), ("city", "Cities"), ("app", "Apps"),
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
        case "city":
            return cityName(r.value)
        case "app":
            if let n = r.app?.name, !n.isEmpty { return DisplayText.safe(n) }
            return DisplayText.safe(r.app?.bundleID ?? r.value)
        default:
            return DisplayText.safe(r.value)
        }
    }

    /// A city rule's value "CC/Name" as "Name, Country name". A value without a slash is shown as it is.
    public static func cityName(_ value: String, countryName given: String? = nil) -> String {
        guard let slash = value.firstIndex(of: "/") else { return DisplayText.safe(value) }
        let code = String(value[..<slash]).uppercased()
        let name = DisplayText.safe(String(value[value.index(after: slash)...]))
        return "\(name), \(countryName(code, given: given))"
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
        "phishing": "Phishing",
        "cryptomining": "Cryptomining",
        "social": "Social networks",
        "gambling": "Gambling",
        "adult": "Adult sites",
        "fakenews": "Fake news",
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
    public static func placeholder(_ kind: String) -> String {
        if kind == placeKind { return placePrompt }
        return addKinds.first { $0.kind == kind }?.placeholder ?? ""
    }
    /// The kind of the sheet that stands for a country or a city picked from the search (design 18.4).
    public static let placeKind = "place"
    public static let placeName = "Place"
    public static let placePrompt = "Country or city"
    /// The quiet line when the search found nothing.
    public static let noPlace = "No place with this name."
    public static let clearPlace = "Clear the place"
    /// The kinds the sheet offers: with `geo-places` the kind "Country" becomes "Place".
    public static func addKinds(places: Bool) -> [(kind: String, name: String, placeholder: String)] {
        guard places else { return addKinds }
        return addKinds.map { $0.kind == "country" ? (placeKind, placeName, placePrompt) : $0 }
    }
    /// One match of the search: a country as its name, a city as "Name, Country name".
    public static func placeTitle(_ p: GeoPlace) -> String {
        let name = DisplayText.safe(p.name)
        guard p.isCity else { return name.isEmpty ? countryName(p.value) : name }
        let country = p.countryName.isEmpty ? countryName(p.country) : DisplayText.safe(p.countryName)
        return "\(name), \(country)"
    }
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
    /// Under the ten newest blocked requests when there are more.
    public static let logHasRest = "The log has the rest."
    /// The switch of one rule, for VoiceOver.
    public static func ruleSwitch(_ r: FwRule) -> String { "\(action(r.action)) \(value(r))" }
    /// The last column of a blocked request: what blocked it.
    public static func blockedBy(_ by: String) -> String { "by \(by)" }

    // MARK: Lists by category, own lists and the log (design section 17)

    public static let categorySecurity = "Security"
    public static let categoryAds = "Ads and trackers"
    public static let categoryContent = "Content"
    public static let categoryGeography = "Geography"
    public static let categoryCustom = "Custom"
    /// The heading of lists the window cannot place in a category.
    public static let categoryOther = "Other lists"
    /// The count next to a category's heading.
    public static func ofOn(_ on: Int, _ of: Int) -> String { "\(on) of \(of) on" }
    /// The quiet line of a built-in list whose data is not there.
    public static let noData = "No data yet."
    public static func names(_ n: Int) -> String { count(n, "name", "names") }
    public static let blocks = "Blocks"
    public static let allows = "Allows"
    /// The menu of a list.
    public static let export = "Export…"
    public static let removeList = "Remove…"
    public static func listMenu(_ name: String) -> String { "More for \(name)" }
    /// The quiet line of a section with no own list yet.
    public static let noOwnLists = "No lists or rules of your own yet."
    /// The quiet line of a geography list.
    public static let geoDetail = "Blocks this country both ways."
    /// The accessibility words of a category row's arrow.
    public static let opened = "Open"
    public static let closed = "Closed"

    // The Add List sheet.
    public static let addList = "Add List…"
    public static let addListTitle = "Add a List"
    public static let listNameLabel = "Name"
    public static let listNamePrompt = "My list"
    public static let blockThese = "Block these names"
    public static let allowThese = "Allow these names"
    public static let fileLabel = "File"
    public static let chooseFile = "Choose File…"
    public static let noFile = "No file chosen."
    public static let formats = "A hosts file, a list of names, or an ad-block list. Up to 100,000 names."
    /// The quiet line after a list was added.
    public static func added(kept: Int, skipped: Int) -> String {
        let first = "Added \(names(kept))."
        guard skipped > 0 else { return first }
        return first + " " + (skipped == 1 ? "1 line was skipped." : "\(skipped.formatted()) lines were skipped.")
    }
    /// The quiet line after an export.
    public static func saved(_ n: Int) -> String { "Saved \(names(n))." }

    // Removing an own list.
    public static func removeTitle(_ name: String) -> String { "Remove the list \u{201C}\(name)\u{201D}?" }
    public static func removeText(count: Int, allows: Bool) -> String {
        "Its \(names(count)) stop being \(allows ? "allowed" : "blocked")."
    }
    public static let removeButton = "Remove"

    // The log.
    public static let openLog = "Open Log…"
    public static let logTitle = "Firewall Log"
    public static let filterLabel = "Show"
    public static let filterAll = "All"
    public static let filterRules = "Your rules"
    public static let showMore = "Show more"
    public static let done = "Done"
    public static let readingLog = "Reading the log…"
    /// The column headings above the log's rows, in the rows' order.
    public static let logColumns = ["Time", "Address", "Country", "App", "Blocked by"]
    /// The log with nothing in it, without and with a filter.
    public static func logEmpty(filtered: Bool) -> String { filtered ? "Nothing was blocked by this." : nothingBlocked }
    /// What blocked a request, when a list that is gone did.
    public static let removedList = "a removed list"
    public static func byRule(_ id: String) -> String { "rule \(id)" }

    // The cards of "Blocked".
    /// The name of a card whose requests name no app.
    public static let unknownApp = "Unknown app"
    /// What blocked a card, when its requests do not say.
    public static let blockedByFirewall = "Blocked by the firewall."
    /// The count at the right of a card.
    public static func blockedCount(_ n: Int) -> String { "\(n) blocked" }
    /// One blocker and how many more there are: "<line>, and n more".
    public static func andMore(_ line: String, _ n: Int) -> String { "\(line), and \(n) more" }
    /// The countries of a card: at most three names, then "and n more".
    public static func countries(_ names: [String]) -> String {
        let shown = names.prefix(3).joined(separator: ", ")
        return names.count > 3 ? "\(shown) and \(names.count - 3) more" : shown
    }
    /// The port and protocol of a request in an open card.
    public static func portProto(_ port: Int, _ proto: String) -> String {
        let p = DisplayText.safe(proto.trimmingCharacters(in: .whitespaces))
        return p.isEmpty ? "\(port)" : "\(port) \(p)"
    }
    /// The direction of a request in an open card.
    public static func requestDirection(_ d: String) -> String { d == "incoming" ? "incoming" : "outgoing" }
    /// The log narrowed to one card: "<app name> to <destination>".
    public static func logFor(app: String, destination: String) -> String { "\(app) to \(destination)" }
    /// The button that takes the narrowed log back to every row.
    public static let showAll = "Show All"

    // MARK: The names of a list (design 22)

    /// The menu item and the row click that open a list's names.
    public static let showNames = "Show Names…"
    public static let searchNames = "Search names"
    public static let nameColumn = "Name"
    /// The note of the allow rule that "Block" off adds.
    public static func allowedFromList(_ list: String) -> String { "Allowed from the list \(list)" }
    /// The line under the search field. Nil when there is nothing to say.
    public static func namesResult(query: String, count: Int, matched: Int) -> String? {
        if query.isEmpty { return nil }
        if matched == 0 { return "No name matches." }
        return matched == 1 ? "1 match." : "\(matched.formatted()) matches."
    }
    /// The first read of a list's names, in the rows' place.
    public static let readingNames = "Reading the names…"
    /// A next page of a long list, under its last row.
    public static let loadingMore = "Loading more…"
    /// Under the names when the sheet holds as many as it keeps (`PagedNames.cap`).
    public static let namesCap = "Showing the first 2,000. Search to find a name."

    private static func count(_ n: Int, _ one: String, _ many: String) -> String {
        n == 1 ? "1 \(one)" : "\(n.formatted()) \(many)"
    }
}
