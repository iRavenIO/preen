import Foundation
@testable import PreenKit

/// A stand-in for the owner check: answers what the test says and records what it was asked.
/// `probe` is read at the moment of each ask, so a test can show what had been sent by then.
final class FakeOwnerCheck: OwnerCheck, @unchecked Sendable {
    private let lock = NSLock()
    private var _reasons: [String] = []
    private var _probes: [Int] = []
    private var _result: OwnerCheckResult
    private let probe: (@Sendable () -> Int)?

    init(_ result: OwnerCheckResult, probe: (@Sendable () -> Int)? = nil) {
        _result = result
        self.probe = probe
    }

    var result: OwnerCheckResult {
        get { lock.withLock { _result } }
        set { lock.withLock { _result = newValue } }
    }
    var reasons: [String] { lock.withLock { _reasons } }
    var probes: [Int] { lock.withLock { _probes } }
    var asked: Int { reasons.count }

    func confirm(reason: String) async -> OwnerCheckResult {
        let seen = probe?() ?? -1
        return lock.withLock {
            _reasons.append(reason)
            _probes.append(seen)
            return _result
        }
    }
}
