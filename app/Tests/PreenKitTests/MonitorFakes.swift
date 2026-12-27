import Foundation
@testable import PreenKit

/// Holds a call of a fake until the test lets it go.
final class Gate: @unchecked Sendable {
    private let lock = NSLock()
    private var opened = false
    private var waiting: [CheckedContinuation<Void, Never>] = []
    func wait() async {
        await withCheckedContinuation { (c: CheckedContinuation<Void, Never>) in
            let now = lock.withLock {
                if opened { return true }
                waiting.append(c)
                return false
            }
            if now { c.resume() }
        }
    }
    func open() {
        let all = lock.withLock {
            opened = true
            defer { waiting = [] }
            return waiting
        }
        all.forEach { $0.resume() }
    }
}

/// A stand-in for macOS: no request leaves the test.
final class FakeMonitorService: MonitorService, @unchecked Sendable {
    private let lock = NSLock()
    private var _install: MonitorInstall = MonitorInstall.none
    private var _calls: [String] = []
    var isBundled = true
    var inApplications = true
    var activation: Result<MonitorOutcome, MonitorError> = .success(.done)
    var deactivation: Result<MonitorOutcome, MonitorError> = .success(.done)
    var asksApproval = false
    /// What macOS says of the extension after an activation that ended with done.
    var afterActivation: MonitorInstall = .enabled(build: "00000010")
    var activationGate: Gate?
    var deactivationGate: Gate?
    var onDeactivate: (@Sendable () -> Void)?
    /// Holds the next read only.
    var readGate: Gate?

    var install: MonitorInstall {
        get { lock.withLock { _install } }
        set { lock.withLock { _install = newValue } }
    }
    var calls: [String] { lock.withLock { _calls } }
    func count(_ name: String) -> Int { calls.filter { $0 == name }.count }
    private func note(_ name: String) { lock.withLock { _calls.append(name) } }

    func installed() async -> MonitorInstall {
        let seen = install
        note("installed")
        if let gate = readGate { readGate = nil; await gate.wait() }
        return seen
    }
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome {
        note("activate")
        if asksApproval { needsApproval() }
        await activationGate?.wait()
        let outcome = try activation.get()
        if outcome == .done { install = afterActivation }
        return outcome
    }
    func deactivate() async throws -> MonitorOutcome {
        note("deactivate")
        onDeactivate?()
        await deactivationGate?.wait()
        let outcome = try deactivation.get()
        if outcome == .done { install = MonitorInstall.none }
        return outcome
    }
}

/// A helper that answers `monitor_status` with what the test set.
final class FakeMonitorClient: HelperClient, @unchecked Sendable {
    private let lock = NSLock()
    private var _fields: [String: Any] = FakeMonitorClient.fields()
    private var _asked = 0
    var fields: [String: Any] {
        get { lock.withLock { _fields } }
        set { lock.withLock { _fields = newValue } }
    }
    var asked: Int { lock.withLock { _asked } }

    static func fields(connected: Bool = false, state: String = "", gaps: Int = 0, missed: Int = 0) -> [String: Any] {
        ["type": "monitor_status", "connected": connected, "build": connected ? "00000010" : "", "state": state,
         "gaps": gaps, "missed": missed, "found_seq": 0]
    }

    func ownTeam() -> String? { "ABCDE12345" }
    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> {
        var object = lock.withLock { _asked += 1; return _fields }
        object["id"] = request.id
        let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
        return .success(HelperReply(events: [], reply: data))
    }
}

/// A clock the test moves.
final class FakeClock: @unchecked Sendable {
    private let lock = NSLock()
    private var time = Date(timeIntervalSince1970: 1000)
    var now: Date { lock.withLock { time } }
    func move(_ seconds: TimeInterval) { lock.withLock { time += seconds } }
}
