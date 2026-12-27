/// Why a client of macOS's security events could not be made.
public enum ClientFailure: Error, Equatable, Sendable {
    /// Full Disk Access is missing: the person can give it.
    case noAccess
    case other
}

/// What the monitor says of itself and when it tries again, from the clients it has.
public enum MonitorStartup {
    public static let retryNanoseconds: UInt64 = 30_000_000_000

    public struct Step: Equatable, Sendable {
        public var state: MonitorState
        /// Nil when nothing is left to make.
        public var retryAfter: UInt64?
    }

    /// `programs` and `holds` are nil for a client that exists. `follows` is false while the client that only
    /// listens is missing or not subscribed: it is tried again, and changes nothing else of the state.
    public static func step(programs: ClientFailure?, holds: ClientFailure?, follows: Bool = true) -> Step {
        let failures = [programs, holds].compactMap { $0 }
        if failures.isEmpty { return Step(state: .on, retryAfter: follows ? nil : retryNanoseconds) }
        return Step(state: failures.contains(.noAccess) ? .needsAccess : .fault, retryAfter: retryNanoseconds)
    }

    /// The bundle's build number, "0" when there is none.
    public static func build(_ bundleVersion: Any?) -> String {
        guard let text = bundleVersion as? String, !text.isEmpty else { return "0" }
        return text
    }
}
