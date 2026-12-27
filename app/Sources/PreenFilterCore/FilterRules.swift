import Foundation

public enum FilterAction: String, Sendable {
    case block, allow
}

public enum FilterKind: String, Sendable {
    case app, port, ip, range
}

public enum FilterDirection: String, Sendable {
    case inbound = "in"
    case out, both
}

/// One rule that names an app, as the helper sends it. Nothing is checked until it is in a table.
public struct FilterRule: Equatable, Sendable {
    public var id: String
    public var action: FilterAction
    public var kind: FilterKind
    public var value: String
    public var direction: FilterDirection
    public var bundleID: String
    public var team: String?

    public init(
        id: String, action: FilterAction, kind: FilterKind = .app, value: String = "",
        direction: FilterDirection = .both, bundleID: String, team: String? = nil
    ) {
        self.id = id
        self.action = action
        self.kind = kind
        self.value = value
        self.direction = direction
        self.bundleID = bundleID
        self.team = team
    }
}

public let filterMaxRules = 10_000
let filterMaxBundleID = 255

func isBundleID(_ text: String) -> Bool {
    (1...filterMaxBundleID).contains(text.utf8.count)
        && text.utf8.allSatisfy {
            (48...57).contains($0) || (65...90).contains($0) || (97...122).contains($0)
                || $0 == UInt8(ascii: ".") || $0 == UInt8(ascii: "-") || $0 == UInt8(ascii: "_")
        }
}

func isTeam(_ text: String) -> Bool {
    text.utf8.count == 10 && text.utf8.allSatisfy { (48...57).contains($0) || (65...90).contains($0) }
}

private func isRuleID(_ text: String) -> Bool {
    text.utf8.count == 16 && text.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
}

/// The rules, checked and found by bundle identifier.
public struct FilterRules: Sendable {
    private enum Target: Sendable {
        case every
        case port(FlowProto, ClosedRange<Int>)
        case address([UInt8])
        case range(AddressRange)
    }

    private struct Checked: Sendable {
        var rule: FilterRule
        var target: Target
    }

    private let byApp: [String: [Checked]]
    public let count: Int

    /// Nil when any rule is wrong: leaving one out in silence could let a blocked app out.
    public init?(_ rules: [FilterRule]) {
        guard rules.count <= filterMaxRules else { return nil }
        var byApp: [String: [Checked]] = [:]
        var ids = Set<String>()
        for rule in rules {
            guard isRuleID(rule.id), ids.insert(rule.id).inserted, isBundleID(rule.bundleID),
                rule.team.map(isTeam) ?? true, let target = Self.target(rule)
            else { return nil }
            byApp[asciiLower(rule.bundleID), default: []].append(Checked(rule: rule, target: target))
        }
        self.byApp = byApp
        count = rules.count
    }

    private static func target(_ rule: FilterRule) -> Target? {
        switch rule.kind {
        case .app: return rule.value.isEmpty ? .every : nil
        case .ip: return ruleAddress(rule.value).map { .address($0) }
        case .range: return ruleRange(rule.value).map { .range($0) }
        case .port:
            let halves = rule.value.split(separator: " ", maxSplits: 1, omittingEmptySubsequences: false)
            guard halves.count == 2, let proto = FlowProto(rawValue: String(halves[0])), proto != .other
            else { return nil }
            let ends = halves[1].split(separator: "-", maxSplits: 1, omittingEmptySubsequences: false)
            let numbers = ends.compactMap { plainNumber($0, max: 65535) }
            guard numbers.count == ends.count, let low = numbers.first, let high = numbers.last, low >= 1, low <= high
            else { return nil }
            return .port(proto, low...high)
        }
    }

    /// Whether the rule is about this code.
    private static func names(_ rule: FilterRule, _ code: CodeFacts) -> Bool {
        switch rule.action {
        case .allow:
            // Anybody can write an identifier into a program, so an allow needs proof.
            if let team = rule.team { return code.validTeam == team }
            return code.validApple
        case .block:
            // A broken or missing signature must not free a blocked app.
            guard let team = rule.team, let has = code.validTeam else { return true }
            return has == team
        }
    }

    /// The first block rule that counts for the flow, else the first allow rule.
    public func match(_ flow: FlowFacts) -> (action: FilterAction, id: String)? {
        guard let code = flow.subject else { return nil }
        var keys = Set([asciiLower(code.identifier)])
        if let bundleID = code.bundleID { keys.insert(asciiLower(bundleID)) }
        var allowed: String?
        for key in keys.sorted() {
            for checked in byApp[key] ?? [] {
                let rule = checked.rule
                guard Self.covers(rule.direction, checked.target, flow), Self.names(rule, code) else { continue }
                if rule.action == .block { return (.block, rule.id) }
                if allowed == nil { allowed = rule.id }
            }
        }
        return allowed.map { (.allow, $0) }
    }

    private static func covers(_ direction: FilterDirection, _ target: Target, _ flow: FlowFacts) -> Bool {
        if direction != .both, direction.rawValue != flow.way.rawValue { return false }
        switch target {
        case .every: return true
        case .port(let proto, let ports): return flow.proto == proto && ports.contains(Int(flow.port))
        case .address(let a): return flow.address == a
        case .range(let range): return range.contains(flow.address)
        }
    }
}
