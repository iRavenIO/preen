import Foundation
import Testing
@testable import PreenKit

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MonitorModelTests {
    private let service = FakeMonitorService()
    private let client = FakeMonitorClient()
    private let owner = FakeOwnerCheck(.approved)
    private let clock = FakeClock()

    private func model(helper: HelperState = .ready) -> MonitorModel {
        let clock = self.clock
        return MonitorModel(service: service, client: client, ownerCheck: owner, helper: { helper },
                            appBuild: "00000010", now: { clock.now }, limits: MemoryClock())
    }
    private func running(missed: Int = 0) {
        service.install = .enabled(build: "00000010")
        client.fields = FakeMonitorClient.fields(connected: true, state: "on", missed: missed)
    }
    /// Lets the main actor run until the condition holds, without a sleep.
    private func until(_ condition: () -> Bool) async {
        for _ in 0..<100_000 where !condition() { await Task.yield() }
        #expect(condition())
    }

    @Test func aReadOfMacOSWithoutAnAnswerEnds() async {
        running()
        let limits = MemoryClock(), gate = Gate()
        service.readGate = gate
        let m = MonitorModel(service: service, client: client, ownerCheck: owner, helper: { .ready },
                             appBuild: "00000010", limits: limits)
        let reading = Task { await m.refresh() }
        await waitUntil("the limit runs") { limits.sleepers == 1 }
        limits.advance(10)
        await finish(reading)
        gate.open()
        await m.refresh()
        #expect(m.state == .on)
    }

    @Test func initTouchesNothing() {
        _ = model()
        #expect(service.calls.isEmpty && client.asked == 0 && owner.asked == 0)
    }

    @Test func aRefusalTurnsNothingOnOrOff() async {
        for result in [OwnerCheckResult.refused, .cancelled, .unavailable] {
            owner.result = result
            let m = model()
            service.install = MonitorInstall.none
            await m.turnOn()
            #expect(m.message == result.line)
            running()
            await m.turnOff()
            #expect(m.message == result.line && !m.busy)
        }
        #expect(owner.asked == 6)
        #expect(service.count("activate") == 0 && service.count("deactivate") == 0)
    }

    @Test func turnOnIsRefusedBeforeTheQuestion() async {
        service.inApplications = false
        var m = model()
        await m.turnOn()
        #expect(m.message == MonitorText.line(.notInApplications))
        service.inApplications = true
        service.isBundled = false
        m = model()
        await m.turnOn()
        #expect(m.message == MonitorText.line(.notBundled))
        service.isBundled = true
        m = model(helper: .notInstalled)
        await m.turnOn()
        #expect(m.message == MonitorText.line(.needsHelper))
        client.fields = ["type": "error", "code": "unsupported", "message": "x"]
        m = model()
        await m.turnOn()
        #expect(m.state == .needsHelper)
        #expect(owner.asked == 0 && service.count("activate") == 0)
    }

    @Test func needsApprovalThenDone() async {
        service.asksApproval = true
        let gate = Gate()
        service.activationGate = gate
        let m = model()
        let turning = Task { await m.turnOn() }
        await until { m.state == .waitingForApproval && !m.busy }
        client.fields = FakeMonitorClient.fields(connected: true, state: "on")
        gate.open()
        await finish(turning)
        #expect(m.state == .on && m.message == nil && !m.busy)
        #expect(owner.reasons == [MonitorText.turnOnReason])
    }

    @Test func anOldActivationSaysNothingAfterATurnOff() async {
        service.asksApproval = true
        let gate = Gate()
        service.activationGate = gate
        service.activation = .failure(.superseded)
        let m = model()
        let turning = Task { await m.turnOn() }
        await until { m.state == .waitingForApproval && !m.busy }
        service.install = .waitingForApproval
        await m.turnOff()
        gate.open()
        await finish(turning)
        #expect(m.state == .off && m.message == nil && !m.busy)
    }

    @Test func afterRestart() async {
        running()
        service.deactivation = .success(.afterRestart)
        let m = model()
        await m.turnOff()
        #expect(m.state == .afterRestart)
    }

    @Test func aFailureShowsItsSentence() async {
        service.activation = .failure(.forbidden)
        let m = model()
        await m.turnOn()
        #expect(m.message == MonitorText.sentence(for: .forbidden) && m.state == .off && !m.busy)
    }

    @Test func stoppedAfterThirtySecondsWithoutAConnection() async {
        service.install = .enabled(build: "00000010")
        let m = model()
        await m.refresh()
        #expect(m.state == .starting)
        clock.move(29)
        await m.refresh()
        #expect(m.state == .starting)
        clock.move(1)
        await m.refresh()
        #expect(m.state == .stopped)
    }

    @Test func missedThenScanThenMissedAgain() async {
        running(missed: 2)
        let m = model()
        await m.refresh()
        #expect(m.state == .missed)
        clock.move(5)
        m.scanEnded(startedAt: clock.now)
        #expect(m.state == .on)
        running(missed: 3)
        await m.refresh()
        #expect(m.state == .missed)
    }

    @Test func aMissDuringTheScanStays() async {
        running(missed: 2)
        let m = model()
        await m.refresh()
        clock.move(5)
        let started = clock.now
        clock.move(5)
        running(missed: 3)
        await m.refresh()
        m.scanEnded(startedAt: started)
        #expect(m.state == .missed)
    }

    @Test func aNewConnectionCountsAfresh() async {
        running(missed: 5)
        let m = model()
        await m.refresh()
        m.scanEnded(startedAt: clock.now)
        running(missed: 1)
        await m.refresh()
        #expect(m.state == .missed)
    }

    @Test func updateOnlyAnEnabledOlderExtension() async {
        for install in [MonitorInstall.none, .disabled, .waitingForApproval, .uninstalling, .unknown,
                        .enabled(build: "00000010"), .enabled(build: "00000011")] {
            service.install = install
            await model().updateIfNeeded()
            #expect(service.count("activate") == 0, "\(install)")
        }
        service.install = .enabled(build: "00000009")
        await model().updateIfNeeded()
        #expect(service.count("activate") == 1 && owner.asked == 0)
    }

    @Test func anExtensionSwitchedOnLaterIsUpdated() async {
        service.install = .disabled
        let m = model()
        await m.updateIfNeeded()
        // Off, it is not asked again by this look.
        clock.move(60)
        await m.updateIfNeeded()
        #expect(service.count("installed") == 1 && service.count("activate") == 0)
        service.install = .enabled(build: "00000009")
        clock.move(60)
        await m.refresh()
        await m.updateIfNeeded()
        #expect(service.count("activate") == 1)
    }

    @Test func aFailedUpdateIsNotRepeated() async {
        service.install = .enabled(build: "00000009")
        service.activation = .failure(.invalid)
        let m = model()
        await m.updateIfNeeded()
        await m.updateIfNeeded()
        #expect(service.count("activate") == 1)
    }

    @Test func overlappingRefreshesKeepTheNewestAnswer() async {
        let gate = Gate()
        service.readGate = gate
        let m = model()
        let first = Task { await m.refresh() }
        await until { service.count("installed") == 1 }
        running()
        let second = Task { await m.refresh() }
        for _ in 0..<100 { await Task.yield() }
        #expect(service.count("installed") == 1)
        gate.open()
        await finish(first)
        await finish(second)
        #expect(m.state == .on && service.count("installed") == 2)
    }

    @Test func doneWhileDisabledWaitsForThePerson() async {
        service.afterActivation = .disabled
        let m = model()
        await m.turnOn()
        #expect(m.state == .waitingForApproval && !m.busy)
        service.install = .unknown
        await m.refresh()
        #expect(m.state == .waitingForApproval)
        service.install = .disabled
        await m.refresh()
        #expect(m.state == .waitingForApproval)
        running()
        await m.refresh()
        #expect(m.state == .on)
        service.install = .disabled
        await m.refresh()
        #expect(m.state == .off)
    }

    @Test func turnOffEndsTheWaitForADisabledExtension() async {
        service.afterActivation = .disabled
        service.deactivation = .success(.done)
        let m = model()
        await m.turnOn()
        await m.turnOff()
        service.install = .disabled
        await m.refresh()
        #expect(m.state == .off)
    }

    // MARK: The watch of the page

    private func watched(_ ticker: PaceTicker) -> MonitorModel {
        let clock = self.clock
        return MonitorModel(service: service, client: client, ownerCheck: owner, helper: { .ready },
                            appBuild: "00000010", now: { clock.now }, ticker: ticker, limits: MemoryClock())
    }

    /// Waits for the loop, which sleeps outside the main actor.
    private func soon(_ condition: () -> Bool) async throws {
        for _ in 0..<5_000 where !condition() { try await Task.sleep(for: .milliseconds(1)) }
        #expect(condition())
    }

    @Test func watchLooksAtThePaceOfTheState() async throws {
        let cases: [(Int, () -> Void)] = [
            (30, { service.install = MonitorInstall.none }),
            (5, { service.install = .waitingForApproval }),
            (5, { running(); client.fields = FakeMonitorClient.fields(connected: true, state: "needs-access") }),
            (5, { service.install = .enabled(build: "00000010"); client.fields = FakeMonitorClient.fields() }),
            (30, { running() }),
            (30, { running(missed: 2) }),
        ]
        for (seconds, arrange) in cases {
            arrange()
            let ticker = PaceTicker()
            let m = watched(ticker)
            let loop = Task { await m.watch() }
            try await soon { ticker.clock.sleepers == 1 }
            #expect(ticker.asked == [.seconds(seconds)], "\(m.state)")
            let reads = service.count("installed"), asked = client.asked
            // macOS is asked again after 30 seconds, and sooner only while the person has to allow the monitor.
            let asks = seconds == 30 || m.state == .waitingForApproval ? 1 : 0
            clock.move(Double(seconds))
            ticker.clock.advance(Double(seconds))
            try await soon { client.asked == asked + 1 && ticker.clock.sleepers == 1 }
            #expect(service.count("installed") == reads + asks, "\(m.state)")
            loop.cancel()
            await finish(loop)
            #expect(ticker.clock.sleepers == 0)
        }
    }

    @Test func aNewStepOfThePersonEndsTheLongNap() async throws {
        let ticker = PaceTicker()
        let m = watched(ticker)
        let loop = Task { await m.watch() }
        try await soon { ticker.clock.sleepers == 1 }
        service.install = .waitingForApproval
        await m.refresh()
        try await soon { ticker.asked.last == .seconds(5) && ticker.clock.sleepers == 1 }
        loop.cancel()
        await finish(loop)
    }

    @Test func twoCallsMakeOneLoop() async throws {
        let ticker = PaceTicker()
        let m = watched(ticker)
        let first = Task { await m.watch() }
        try await soon { ticker.clock.sleepers == 1 }
        let second = Task { await m.watch() }
        await finish(first)
        try await soon { ticker.clock.sleepers == 1 }
        let reads = service.count("installed")
        clock.move(30)
        ticker.clock.advance(30)
        try await soon { service.count("installed") == reads + 1 && ticker.clock.sleepers == 1 }
        second.cancel()
        await finish(second)
        #expect(ticker.clock.sleepers == 0 && service.count("installed") == reads + 1)
    }
}

/// The clock of the memory tests, with the pauses it was asked for.
final class PaceTicker: MemoryTicker, @unchecked Sendable {
    let clock = MemoryClock()
    private let lock = NSLock()
    private var durations: [Duration] = []
    var asked: [Duration] { lock.withLock { durations } }
    func sleep(_ duration: Duration) async throws {
        lock.withLock { durations.append(duration) }
        try await clock.sleep(duration)
    }
}
