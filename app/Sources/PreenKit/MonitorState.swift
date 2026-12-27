import Foundation

/// Everything the state is made from. All plain values.
public struct MonitorFacts: Equatable, Sendable {
    public var bundled: Bool
    public var inApplications: Bool
    /// macOS said it finishes only after a restart.
    public var needsRestart: Bool
    public var install: MonitorInstall
    public var helper: HelperState
    /// Nil while the helper was not asked.
    public var answer: MonitorAnswer?
    /// Seconds without a monitor on the line, nil when there is one.
    public var disconnectedFor: TimeInterval?
    /// How many unchecked changes the last full scan covered.
    public var coveredMissed: UInt64

    public init(bundled: Bool = true, inApplications: Bool = true, needsRestart: Bool = false,
                install: MonitorInstall = MonitorInstall.none, helper: HelperState = .ready, answer: MonitorAnswer? = nil,
                disconnectedFor: TimeInterval? = nil, coveredMissed: UInt64 = 0) {
        self.bundled = bundled; self.inApplications = inApplications; self.needsRestart = needsRestart
        self.install = install; self.helper = helper; self.answer = answer
        self.disconnectedFor = disconnectedFor; self.coveredMissed = coveredMissed
    }
}

/// The states of real-time protection.
public enum MonitorState: Equatable, Sendable, CaseIterable {
    case notBundled, notInApplications, needsHelper, off, waitingForApproval, needsAccess, starting, on, missed, stopped, afterRestart

    /// How long without the monitor's connection before it counts as stopped.
    public static let connectLimit: TimeInterval = 30

    public static func of(_ f: MonitorFacts) -> MonitorState {
        let connected: MonitorStatus? = if case .status(let s) = f.answer, s.connected { s } else { nil }
        // When macOS does not answer, a monitor that is on the line shows that it runs.
        let runs: Bool
        switch f.install {
        case .enabled: runs = true
        case .unknown: runs = connected != nil
        default: runs = false
        }
        let installed = runs || (f.install != MonitorInstall.none && f.install != .unknown)
        if !f.bundled && !installed { return .notBundled }
        if !f.inApplications { return .notInApplications }
        if f.needsRestart || f.install == .uninstalling { return .afterRestart }
        switch f.helper {
        case .ready: break
        case .starting, .updating: return runs ? .starting : .off
        default: return .needsHelper
        }
        if f.answer == .noService { return .needsHelper }
        if f.install == .waitingForApproval { return .waitingForApproval }
        guard runs else { return .off }
        guard let status = connected else { return (f.disconnectedFor ?? 0) >= connectLimit ? .stopped : .starting }
        switch status.state {
        case .none: return .starting
        case .needsAccess: return .needsAccess
        case .fault: return .stopped
        case .on: return status.unchecked > f.coveredMissed ? .missed : .on
        }
    }
}
