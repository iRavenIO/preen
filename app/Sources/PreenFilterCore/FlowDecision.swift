import Foundation

/// Preen's own code, as the helper names it.
public struct OwnCode: Equatable, Sendable {
    public var team: String
    public var identifiers: Set<String>

    public init(team: String, identifiers: Set<String>) {
        self.team = team
        self.identifiers = identifiers
    }

    /// Before the helper said who Preen is.
    public static let nobody = OwnCode(team: "", identifiers: [])

    func holds(_ code: CodeFacts) -> Bool {
        !team.isEmpty && code.validTeam == team && identifiers.contains(code.identifier)
    }
}

public enum AllowWhy: Equatable, Sendable {
    case own, loopback
    case rule(String)
    case notStrict, local, apple
}

public enum FlowAnswer: Equatable, Sendable {
    case allow(AllowWhy)
    case block(String)
    case ask
}

/// What a record says of a flow that was blocked for a cut.
public let cutRuleName = "cut"

/// Preen's own code and what stays inside the Mac are never blocked.
func isExempt(_ flow: FlowFacts, own: OwnCode) -> Bool {
    // Never blocked: many apps talk to their own parts there.
    flow.subject.map(own.holds) == true || flow.isLoopback
}

/// The answer for a new flow. The first line that fits wins.
public func decide(
    _ flow: FlowFacts, rules: FilterRules, strict: Bool, own: OwnCode, cut: Bool = false
) -> FlowAnswer {
    if isExempt(flow, own: own) { return .allow(flow.subject.map(own.holds) == true ? .own : .loopback) }
    // Before every rule: the person cut these processes from the network.
    if cut { return .block(cutRuleName) }
    if let match = rules.match(flow) { return match.action == .block ? .block(match.id) : .allow(.rule(match.id)) }
    if !strict { return .allow(.notStrict) }
    if flow.isLocal { return .allow(.local) }
    if flow.subject?.validApple == true { return .allow(.apple) }
    return .ask
}
