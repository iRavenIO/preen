import Foundation
import SystemExtensions
import Testing
@testable import PreenKit

/// Keeps the requests that would go to macOS, so that a test answers them when it likes.
private final class Held: @unchecked Sendable {
    private let lock = NSLock()
    private var requests: [OSSystemExtensionRequest] = []
    var send: MonitorRequest.Send { { [self] r in lock.withLock { requests.append(r) } } }
    var last: OSSystemExtensionRequest? { lock.withLock { requests.last } }

    func finish(_ result: OSSystemExtensionRequest.Result) {
        guard let r = last else { Issue.record("no request"); return }
        r.delegate?.request(r, didFinishWithResult: result)
    }

    func fail() {
        guard let r = last else { Issue.record("no request"); return }
        r.delegate?.request(r, didFailWithError: NSError(domain: OSSystemExtensionErrorDomain, code: 1))
    }
}

/// The real requests of the monitor service, everything else made up.
private final class SlowMonitor: MonitorService, @unchecked Sendable {
    let fake = FakeMonitorService()
    var real = SystemMonitorService()
    var isBundled: Bool { true }
    var inApplications: Bool { true }
    func installed() async -> MonitorInstall { await fake.installed() }
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome {
        try await real.activate(needsApproval: needsApproval)
    }
    func deactivate() async throws -> MonitorOutcome { try await real.deactivate() }
}

private final class SlowFilter: FilterService, @unchecked Sendable {
    let fake = FakeFilterService()
    var real = SystemFilterService()
    var isBundled: Bool { fake.isBundled }
    var inApplications: Bool { fake.inApplications }
    func installed() async -> MonitorInstall { await fake.installed() }
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome {
        try await real.activate(needsApproval: needsApproval)
    }
    func deactivate() async throws -> MonitorOutcome { try await real.deactivate() }
    func configuration() async -> FilterConfig { await fake.configuration() }
    func enable() async throws { try await fake.enable() }
    func disable() async throws { try await fake.disable() }
    func changes() -> AsyncStream<Void> { fake.changes() }
}

@Suite(.timeLimit(.minutes(2))) @MainActor struct MonitorRequestTests {
    private func until(_ what: () -> Bool) async {
        for _ in 0..<2000 where !what() { try? await Task.sleep(for: .milliseconds(5)) }
        #expect(what())
    }

    /// The person allows the filter after 70 s: the buttons were free at 60 s, and the filter is still turned on.
    @Test(arguments: [true, false])
    func anAnswerAfterTheLimitStillCounts(yes: Bool) async {
        let held = Held(), service = SlowFilter(), clock = MemoryClock()
        service.real.send = held.send
        let m = FilterModel(service: service, ownerCheck: FakeOwnerCheck(.approved), helper: { .ready },
                            answer: { .filter(FwFilter(connected: true)) }, appBuild: "10", limits: clock)
        await m.refresh()
        let turning = Task { await m.turnOn() }
        await until { held.last != nil && clock.sleepers > 0 }
        clock.advance(70)
        await until { m.message == MonitorText.waiting }
        #expect(!m.busy)
        service.fake.install = .enabled(build: "10")
        if yes { held.finish(.completed) } else { held.fail() }
        await turning.value
        #expect(m.message != MonitorText.waiting)
        #expect(service.fake.calls.contains("enable") == yes)
        #expect((m.message == nil) == yes)
    }

    /// A second press whose owner check is declined starts nothing: the request still waiting keeps its answer.
    @Test func aDeclinedPressLeavesTheWaitingRequestItsAnswer() async {
        let held = Held(), service = SlowFilter(), clock = MemoryClock(), owner = FakeOwnerCheck(.approved)
        service.real.send = held.send
        let m = FilterModel(service: service, ownerCheck: owner, helper: { .ready },
                            answer: { .filter(FwFilter(connected: true)) }, appBuild: "10", limits: clock)
        await m.refresh()
        let turning = Task { await m.turnOn() }
        await until { held.last != nil && clock.sleepers > 0 }
        clock.advance(70)
        await until { m.message == MonitorText.waiting }
        owner.result = .cancelled
        await m.turnOn()
        #expect(!m.busy)
        service.fake.install = .enabled(build: "10")
        held.finish(.completed)
        await turning.value
        #expect(service.fake.calls.contains("enable"))
    }

    @Test func aDryRunWithNothingToDoStartsWithoutASpace() {
        #expect(ProtectText.dryLine([], done: 0) == "Nothing was changed.")
        #expect(ProtectText.dryLine([(.quarantine, "refused")], done: 0)
            == "1 would be left where it is. Nothing was changed.")
    }

    @Test func theMonitorTakesALateAnswerToo() async {
        let held = Held(), service = SlowMonitor(), clock = MemoryClock()
        service.real.send = held.send
        let m = MonitorModel(service: service, client: FakeMonitorClient(), ownerCheck: FakeOwnerCheck(.approved),
                             helper: { .ready }, appBuild: "00000010", ticker: MemoryClock(), limits: clock)
        await m.refresh()
        let turning = Task { await m.turnOn() }
        await until { held.last != nil && clock.sleepers > 0 }
        clock.advance(70)
        await until { m.message == MonitorText.waiting }
        #expect(!m.busy)
        held.finish(.willCompleteAfterReboot)
        await turning.value
        #expect(m.message == nil && m.state == .afterRestart)
    }

    /// Remove Helper frees its button while macOS is waited for, and the late answer is still shown.
    @Test func removeHelperFreesItsButtonWhileMacOSIsWaitedFor() async {
        let helper = HelperModel(service: FakeHelperService(.enabled), client: FakeHelperClient(), appBuild: "1", bundlePath: "/Applications/Preen.app")
        let clock = MemoryClock(), gate = Gate()
        helper.limits = clock
        helper.beforeRemove = { await gate.wait(); return "kept" }
        let removing = Task { await helper.removeHelper() }
        await until { clock.sleepers > 0 }
        clock.advance(70)
        await until { helper.message == MonitorText.waiting }
        #expect(!helper.busy)
        gate.open()
        await removing.value
        #expect(helper.message == "kept" && !helper.busy)
    }
}
