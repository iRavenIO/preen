import Foundation
import Testing
@testable import PreenKit

// Remove Helper and real-time protection, joined as the app joins them. Every part is a fake.

private let hello = #"{"id":"app-1","type":"hello","protocol":1,"build":"BUILD","bundle":"/Applications/Preen.app","floor":"00000010","status":"ok","person":{"uid":501,"admin":true},"access":{"trash":"yes","tcc":"yes"}}"#
private func reply(build: String) -> Result<HelperReply, HelperFailure> {
    .success(HelperReply(events: [], reply: Data(hello.replacingOccurrences(of: "BUILD", with: build).utf8)))
}

private final class Seen: @unchecked Sendable {
    private let lock = NSLock()
    private var log: [[String]] = []
    var all: [[String]] { lock.withLock { log } }
    func add(_ calls: [String]) { lock.withLock { log.append(calls) } }
}

@MainActor
@Suite struct RemoveHelperTests {
    private let service = FakeMonitorService()
    private let owner = FakeOwnerCheck(.approved)
    private let registration = FakeHelperService(.enabled)
    private let connection = FakeHelperClient()

    private func joined() -> (HelperModel, MonitorModel) {
        let helper = HelperModel(service: registration, client: connection, appBuild: "00000042",
                                 bundlePath: "/Applications/Preen.app", sleep: { _ in })
        let monitor = MonitorModel(service: service, client: FakeMonitorClient(), ownerCheck: owner,
                                   helper: { .ready }, appBuild: "00000010", limits: MemoryClock())
        monitor.turnOffBeforeRemoving(helper)
        return (helper, monitor)
    }
    private func until(_ condition: () -> Bool) async {
        for _ in 0..<100_000 where !condition() { await Task.yield() }
        #expect(condition())
    }

    @Test func theMonitorIsTurnedOffBeforeTheHelperIsRemoved() async {
        for install in [MonitorInstall.enabled(build: "00000010"), .disabled, .waitingForApproval, .unknown] {
            let service = FakeMonitorService(), registration = FakeHelperService(.enabled), seen = Seen()
            service.install = install
            service.onDeactivate = { seen.add(registration.calls) }
            let helper = HelperModel(service: registration, client: connection, appBuild: "00000042",
                                     bundlePath: "/Applications/Preen.app")
            let monitor = MonitorModel(service: service, client: FakeMonitorClient(), ownerCheck: owner,
                                       helper: { .ready }, appBuild: "00000010", limits: MemoryClock())
            monitor.turnOffBeforeRemoving(helper)
            await helper.removeHelper()
            #expect(seen.all == [[]], "nothing was unregistered when the monitor was turned off: \(install)")
            #expect(registration.calls == ["unregister"] && helper.message == nil && !helper.busy && !monitor.busy)
        }
        #expect(owner.reasons == Array(repeating: MonitorText.turnOffReason, count: 4))
    }

    @Test func aRefusedOwnerCheckKeepsBoth() async {
        service.install = .enabled(build: "00000010")
        let (helper, monitor) = joined()
        for result in [OwnerCheckResult.refused, .cancelled, .unavailable] {
            owner.result = result
            await helper.removeHelper()
            #expect(helper.message == MonitorText.helperStays(result.line ?? "-"))
            #expect(!helper.busy && !monitor.busy)
        }
        #expect(service.count("deactivate") == 0 && registration.calls.isEmpty)
    }

    @Test func aRefusalOfMacOSKeepsTheHelper() async {
        service.install = .enabled(build: "00000010")
        service.deactivation = .failure(.forbidden)
        let (helper, _) = joined()
        await helper.removeHelper()
        #expect(helper.message == MonitorText.helperStays(MonitorText.sentence(for: .forbidden)))
        #expect(service.count("deactivate") == 1 && registration.calls.isEmpty && !helper.busy)
    }

    @Test func aRestartThatIsNeededIsSaidAndTheHelperGoes() async {
        service.install = .enabled(build: "00000010")
        service.deactivation = .success(.afterRestart)
        let (helper, _) = joined()
        await helper.removeHelper()
        #expect(registration.calls == ["unregister"])
        #expect(helper.message == MonitorText.restartAfterRemove)
    }

    @Test func withNoExtensionNothingIsAsked() async {
        // An extension that macOS is already removing goes with the next restart, and the line says so.
        for (bundled, install, line) in [(true, MonitorInstall.none, nil), (true, .uninstalling, MonitorText.restartAfterRemove),
                                         (false, .enabled(build: "00000010"), nil)] as [(Bool, MonitorInstall, String?)] {
            service.isBundled = bundled
            service.install = install
            let (helper, _) = joined()
            registration.set(.enabled)
            await helper.removeHelper()
            #expect(helper.message == line)
        }
        #expect(owner.asked == 0 && service.count("deactivate") == 0)
        #expect(registration.calls == ["unregister", "unregister", "unregister"])
    }

    @Test func anExtensionThatCannotBeTurnedOffFromHereKeepsTheHelper() async {
        service.install = .enabled(build: "00000010")
        service.inApplications = false
        let (helper, _) = joined()
        await helper.removeHelper()
        #expect(helper.message == MonitorText.helperStays(MonitorText.line(.notInApplications)))
        #expect(owner.asked == 0 && service.count("deactivate") == 0 && registration.calls.isEmpty)
    }

    @Test func aRunningTurnOnKeepsTheHelper() async {
        let gate = Gate()
        service.activationGate = gate
        let (helper, monitor) = joined()
        connection.answers([reply(build: "00000042")])
        let turning = Task { await monitor.turnOn() }
        await until { service.count("activate") == 1 }
        await helper.removeHelper()
        #expect(helper.message == MonitorText.busyForRemove)
        #expect(service.count("deactivate") == 0 && registration.calls.isEmpty && monitor.busy)
        gate.open()
        await turning.value
    }

    @Test func twoPressesTurnOffAndRemoveOnce() async {
        service.install = .enabled(build: "00000010")
        let gate = Gate()
        service.deactivationGate = gate
        let (helper, _) = joined()
        let first = Task { await helper.removeHelper() }
        await until { service.count("deactivate") == 1 }
        await helper.removeHelper()
        #expect(registration.calls.isEmpty)
        gate.open()
        await first.value
        #expect(service.count("deactivate") == 1 && owner.asked == 1 && registration.calls == ["unregister"])
    }

    @Test func reinstallAndUpdateLeaveTheMonitorOn() async {
        service.install = .enabled(build: "00000010")
        let (helper, _) = joined()
        connection.answers([reply(build: "00000042")])
        await helper.reinstallHelper()
        connection.answers([reply(build: "00000041"), reply(build: "00000042")])
        await helper.refresh()
        #expect(registration.calls == ["unregister", "register", "unregister", "register"])
        #expect(owner.asked == 0 && service.count("deactivate") == 0)
    }

    @Test func withoutTheHookTheHelperIsRemovedAsBefore() async {
        let helper = HelperModel(service: registration, client: connection, appBuild: "00000042",
                                 bundlePath: "/Applications/Preen.app")
        #expect(helper.removeMessage == HelperText.removeMessage)
        await helper.removeHelper()
        #expect(registration.calls == ["unregister"] && helper.message == nil)
    }

    @Test func theConfirmationNamesProtectionOnlyWhenAnExtensionIsThere() async {
        let both = HelperText.removeMessage + " Real-time protection turns off too."
        for (install, text) in [(MonitorInstall.enabled(build: "00000010"), both), (.disabled, both),
                                (.waitingForApproval, both), (.none, HelperText.removeMessage),
                                (.uninstalling, HelperText.removeMessage), (.unknown, HelperText.removeMessage)] {
            service.install = install
            let (helper, _) = joined()
            await helper.lookForExtension?()
            #expect(helper.removeMessage == text, "\(install)")
        }
        #expect(owner.asked == 0 && service.count("deactivate") == 0)
    }
}
