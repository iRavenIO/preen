/// How a file came to need a check.
public enum ChangeKind: Sendable {
    case closedAfterWrite, movedIn
}

public enum CheckResult: Equatable, Sendable {
    case clean(rulesVersion: UInt64)
    case malware(family: String)
    case unknown
    /// Unknown, and already counted as missed: it is not to be sent again.
    case notSent
}

/// The side that reads files. The monitor itself never does.
public protocol FileChecker: Sendable {
    func check(path: String, file: FileIdentity, reply: @escaping @Sendable (CheckResult) -> Void)
    /// `program` is a file that was let start: it is checked wherever it lies.
    func checkLater(path: String, file: FileIdentity?, program: Bool)
    func eventsMissed(_ count: UInt64)
    func stopped(path: String, file: FileIdentity, family: String, what: StoppedWhat, rule: StopRule)
    /// This version ran before its check ended and is harmful.
    func started(path: String, file: FileIdentity)
}

public protocol MonitorClock: Sendable {
    /// Nanoseconds on the clock that deadlines use.
    func now() -> UInt64
    func after(_ nanoseconds: UInt64, _ body: @escaping @Sendable () -> Void)
}

/// Turns clock ticks into nanoseconds. A value too large stays at the largest one.
public func scaledNanoseconds(ticks: UInt64, numer: UInt32, denom: UInt32) -> UInt64 {
    guard denom != 0 else { return 0 }
    let n = UInt64(numer)
    let d = UInt64(denom)
    let (whole, over) = (ticks / d).multipliedReportingOverflow(by: n)
    if over { return .max }
    // The rest is below 2^32 and so is n, so this product fits.
    let (sum, carried) = whole.addingReportingOverflow((ticks % d) * n / d)
    return carried ? .max : sum
}
