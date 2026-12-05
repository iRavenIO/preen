import Foundation

// The Overview's Network card (brief K1, part 2): what the Firewall does now, read from its state and the blocked
// requests the window holds. It has no tick and never enters the plan.

/// One quiet row of the Network card: one category of the Firewall screen, or "Other" for blocked requests whose
/// blocker is not known.
public struct OverviewNetworkRow: Equatable, Sendable {
    /// "security", "ads", "content", "geography", "custom", or "" for Other.
    public var category: String
    public var name: String
    /// Lists on in the category; for Custom, own lists on plus rules that are on. Always 0 for Other.
    public var on: Int
    /// Blocked requests whose blocker belongs to the category.
    public var blocked: Int
    public var text: String

    public init(category: String, name: String, on: Int, blocked: Int, text: String) {
        self.category = category; self.name = name; self.on = on; self.blocked = blocked; self.text = text
    }
}

public enum OverviewNetwork {
    /// The rows of the card in the Firewall screen's category order: each category with a list or rule on or a
    /// blocked request, then "Other" for blocked requests of no known blocker.
    public static func rows(state: FwState, requests: [NetRequest]) -> [OverviewNetworkRow] {
        var blockedBy: [String: Int] = [:]
        var other = 0
        for r in requests where r.blocked {
            if let c = category(of: r, state: state) { blockedBy[c, default: 0] += 1 } else { other += 1 }
        }
        var out: [OverviewNetworkRow] = []
        for c in FirewallLists.categories {
            let lists = state.lists.filter { FirewallLists.category(of: $0) == c.id }
            let on: Int
            if c.id == "custom" {
                on = lists.filter(\.on).count + state.rules.filter { !$0.off }.count
            } else {
                on = lists.filter { $0.on && $0.available }.count
            }
            let m = blockedBy[c.id] ?? 0
            guard on > 0 || m > 0 else { continue }
            out.append(OverviewNetworkRow(category: c.id, name: c.heading, on: on, blocked: m,
                                          text: OverviewText.networkRow(c.heading, on: on, blocked: m)))
        }
        if other > 0 {
            out.append(OverviewNetworkRow(category: "", name: OverviewText.networkOther, on: 0, blocked: other,
                                          text: OverviewText.networkOtherRow(blocked: other)))
        }
        return out
    }

    /// The Network card, or nil while the Firewall's state is not known.
    @MainActor public static func card(state: FwState?, requests: [NetRequest]) -> OverviewCard? {
        guard let state else { return nil }
        var c = OverviewCard(kind: .network, title: OverviewText.networkTitle)
        c.review = OverviewReview(screen: AppModel.firewallID, adopt: false)
        guard state.enabled else {
            c.headline = OverviewText.networkOff
            c.detail = OverviewText.networkOffDetail
            return c
        }
        let n = requests.filter(\.blocked).count
        c.headline = OverviewText.networkBlocked(n)
        c.detail = OverviewText.networkSince
        c.lines = rows(state: state, requests: requests).map { OverviewCardLine(text: $0.text, style: .dim) }
        return c
    }

    /// The category a blocked request counts for: its list's category, Custom for a rule, nil when the blocker is not
    /// known.
    static func category(of r: NetRequest, state: FwState) -> String? {
        guard let b = FirewallBlockedGroups.blocker(of: r) else { return nil }
        if b.hasPrefix("rule:") { return "custom" }
        let id = String(b.dropFirst(5))
        if let l = state.lists.first(where: { $0.id == id }) {
            let c = FirewallLists.category(of: l)
            return c.isEmpty ? nil : c
        }
        return FirewallLists.catalogue[id]
    }
}
