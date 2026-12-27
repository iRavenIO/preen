import Foundation

/// The `filter` part of the engine's firewall answer: the network filter as the helper sees it.
public struct FwFilter: Decodable, Equatable, Sendable {
    public enum Word: String, Sendable { case off, on, fault, noRules = "no-rules" }

    public var connected: Bool
    public var state: Word
    /// The filter holds the rules in force.
    public var rules: Bool

    public init(connected: Bool, state: Word = .on, rules: Bool = true) {
        self.connected = connected; self.state = state; self.rules = rules
    }

    enum CodingKeys: String, CodingKey { case connected, state, rules }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let word = Word(rawValue: (try? c.decodeIfPresent(String.self, forKey: .state)) ?? "")
        // A word this app does not know says nothing about blocking: treated as not connected.
        state = word ?? .off
        connected = word != nil && ((try? c.decodeIfPresent(Bool.self, forKey: .connected)) ?? nil) ?? false
        rules = ((try? c.decodeIfPresent(Bool.self, forKey: .rules)) ?? nil) ?? false
    }
}

/// What the helper said of the filter.
public enum FilterAnswer: Equatable, Sendable {
    case notAsked
    /// No answer of the helper.
    case lost
    /// An answer without `filter`: a helper that cannot serve the filter.
    case none
    case filter(FwFilter)
}

/// Everything the state is made from. All plain values.
public struct FilterFacts: Equatable, Sendable {
    public var bundled: Bool
    public var inApplications: Bool
    public var needsRestart: Bool
    public var turningOn: Bool
    public var install: MonitorInstall
    public var config: FilterConfig
    public var helper: HelperState
    public var answer: FilterAnswer
    public var appBuild: String

    public init(bundled: Bool = true, inApplications: Bool = true, needsRestart: Bool = false, turningOn: Bool = false,
                install: MonitorInstall = MonitorInstall.none, config: FilterConfig = .off, helper: HelperState = .ready,
                answer: FilterAnswer = .notAsked, appBuild: String = "") {
        self.bundled = bundled; self.inApplications = inApplications; self.needsRestart = needsRestart
        self.turningOn = turningOn; self.install = install; self.config = config; self.helper = helper
        self.answer = answer; self.appBuild = appBuild
    }
}

/// The states of the network filter.
public enum FilterState: Equatable, Sendable, CaseIterable {
    case notBundled, notInApplications, needsHelper, helperTooOld, notAdmin
    case off, turningOn, waitingForApproval, turnedOff, notAllowed, unknown
    case notConnected, takingRules, on, fault, noRules, older, newer, afterRestart

    public static func of(_ f: FilterFacts) -> FilterState {
        let enabled: String? = if case .enabled(let build) = f.install { build } else { nil }
        let line: FwFilter? = if case .filter(let filter) = f.answer, filter.connected { filter } else { nil }
        // When macOS does not answer, a filter that is on the line shows that it runs.
        let runs = enabled != nil || (f.install == .unknown && line != nil)
        if !f.bundled && (f.install == MonitorInstall.none || f.install == .unknown) { return .notBundled }
        if !f.inApplications { return .notInApplications }
        if f.needsRestart || f.install == .uninstalling { return .afterRestart }
        if f.helper == .notAdmin { return .notAdmin }
        if f.install == .waitingForApproval { return .waitingForApproval }
        if f.turningOn { return .turningOn }
        if f.install == .disabled { return .turnedOff }
        let helperComing = f.helper == .ready || f.helper == .starting || f.helper == .updating
        if !runs || f.config == .off {
            if !helperComing { return .needsHelper }
            if f.answer == .none { return .helperTooOld }
            return runs ? .notAllowed : .off
        }
        if f.config == .unknown && line == nil { return .unknown }
        if f.helper != .ready { return .notConnected }
        if f.answer == .none { return .helperTooOld }
        if let enabled {
            if MonitorRules.isOlder(enabled, than: f.appBuild) { return .older }
            if MonitorRules.isOlder(f.appBuild, than: enabled) { return .newer }
        }
        guard let line else { return .notConnected }
        // "On" needs macOS and the helper to agree.
        if f.config != .on { return .unknown }
        switch line.state {
        case .fault: return .fault
        case .noRules: return .noRules
        case .off: return .takingRules
        case .on: return line.rules ? .on : .takingRules
        }
    }

    /// Turn On leads somewhere from here.
    public var canTurnOn: Bool { [.off, .turnedOff, .notAllowed, .older].contains(self) }

    /// A step only the person can take, in System Settings.
    public var opensSettings: Bool { self == .waitingForApproval || self == .turnedOff }
}
