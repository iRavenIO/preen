import Foundation
import Testing
@testable import PreenKit

/// A stand-in for macOS: no request leaves the test.
final class FakeFilterService: FilterService, @unchecked Sendable {
    private let lock = NSLock()
    private var _calls: [String] = []
    var isBundled = true
    var inApplications = true
    var install: MonitorInstall = MonitorInstall.none
    var config: FilterConfig = .off
    var activation: Result<MonitorOutcome, MonitorError> = .success(.done)
    var deactivation: Result<MonitorOutcome, MonitorError> = .success(.done)
    var enabling: FilterError?
    var disabling: FilterError?
    var asksApproval = false
    var activationGate: Gate?
    /// A read that waits here is one macOS does not answer.
    var installedGate: Gate?
    var configGate: Gate?

    var calls: [String] { lock.withLock { _calls } }
    /// The calls that change something.
    var changed: [String] { calls }
    private func note(_ name: String) { lock.withLock { _calls.append(name) } }

    func installed() async -> MonitorInstall {
        await installedGate?.wait()
        return install
    }
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome {
        note("activate")
        if asksApproval { needsApproval() }
        await activationGate?.wait()
        let outcome = try activation.get()
        if outcome == .done { install = .enabled(build: "10") }
        return outcome
    }
    func deactivate() async throws -> MonitorOutcome {
        note("deactivate")
        let outcome = try deactivation.get()
        if outcome == .done { install = MonitorInstall.none }
        return outcome
    }
    func configuration() async -> FilterConfig {
        await configGate?.wait()
        return config
    }
    func enable() async throws {
        note("enable")
        if let enabling { throw enabling }
        config = .on
    }
    func disable() async throws {
        note("disable")
        if let disabling { throw disabling }
        config = .off
    }
    func changes() -> AsyncStream<Void> { AsyncStream { $0.finish() } }
}

private final class Answer: @unchecked Sendable {
    var value: FilterAnswer = .filter(FwFilter(connected: true))
}
@MainActor private final class Helper { var state: HelperState = .ready }

@MainActor
private struct Rig {
    let service = FakeFilterService()
    let owner = FakeOwnerCheck(.approved)
    let answer = Answer()
    let helper = Helper()

    func model() async -> FilterModel {
        let answer = self.answer, helper = self.helper
        let m = FilterModel(service: service, ownerCheck: owner, helper: { helper.state },
                            answer: { answer.value }, appBuild: "10", limits: MemoryClock())
        await m.refresh()
        return m
    }

    func on() { service.install = .enabled(build: "10"); service.config = .on }
}

@Suite(.timeLimit(.minutes(2))) @MainActor struct FilterTests {
    @Test func showGoesToThePartOnce() {
        let m = FirewallModel(client: ScriptedEngine())
        var opened = 0
        m.onShowFilter = { opened += 1 }
        #expect(!m.takeFilterAsked())
        m.showFilter()
        #expect(opened == 1 && m.takeFilterAsked())
        // Later visits of the page start at its top.
        #expect(!m.takeFilterAsked())
    }

    private static let line = FilterAnswer.filter(FwFilter(connected: true))

    private func of(_ change: (inout FilterFacts) -> Void) -> FilterState {
        var f = FilterFacts(install: .enabled(build: "10"), config: .on, answer: Self.line, appBuild: "10")
        change(&f)
        return FilterState.of(f)
    }

    @Test func everyStateFromItsInputs() {
        let got: [(FilterState, FilterState)] = [
            (.on, of { _ in }),
            (.notBundled, of { $0.bundled = false; $0.install = MonitorInstall.none }),
            (.notInApplications, of { $0.inApplications = false }),
            (.afterRestart, of { $0.needsRestart = true }),
            (.afterRestart, of { $0.install = .uninstalling }),
            (.notAdmin, of { $0.helper = .notAdmin }),
            (.waitingForApproval, of { $0.install = .waitingForApproval }),
            (.turningOn, of { $0.turningOn = true }),
            (.turnedOff, of { $0.install = .disabled }),
            (.needsHelper, of { $0.install = MonitorInstall.none; $0.helper = .notInstalled }),
            (.helperTooOld, of { $0.install = MonitorInstall.none; $0.answer = .none }),
            (.helperTooOld, of { $0.answer = .none }),
            (.off, of { $0.install = MonitorInstall.none }),
            (.notAllowed, of { $0.config = .off }),
            (.unknown, of { $0.config = .unknown; $0.answer = .lost }),
            (.unknown, of { $0.config = .unknown }),
            (.notConnected, of { $0.helper = .noAnswer }),
            (.notConnected, of { $0.answer = .lost }),
            (.notConnected, of { $0.answer = .filter(FwFilter(connected: false)) }),
            (.takingRules, of { $0.answer = .filter(FwFilter(connected: true, rules: false)) }),
            (.takingRules, of { $0.answer = .filter(FwFilter(connected: true, state: .off)) }),
            (.fault, of { $0.answer = .filter(FwFilter(connected: true, state: .fault)) }),
            (.noRules, of { $0.answer = .filter(FwFilter(connected: true, state: .noRules)) }),
            (.older, of { $0.install = .enabled(build: "9") }),
            (.newer, of { $0.install = .enabled(build: "11") }),
        ]
        for (index, pair) in got.enumerated() { #expect(pair.0 == pair.1, "case \(index)") }
        #expect(Set(got.map(\.0)) == Set(FilterState.allCases))
        #expect(FilterText.line(.takingRules) == "The filter is on. Preen is waiting for it to take the rules.")
        #expect(FilterText.line(.off).hasPrefix("Blocks single apps from the network."))
    }

    /// "On" needs both: macOS says it is on, and the helper says it has the filter and the rules.
    @Test func onIsNeverSaidWithoutTheHelpersConnection() {
        #expect(of { $0.answer = .filter(FwFilter(connected: false, state: .on, rules: true)) } != .on)
    }

    @Test func turnsOnExtensionThenFilterAndOffInTheOtherOrder() async {
        let rig = Rig()
        let m = await rig.model()
        #expect(m.state == .off && !m.switchOn)
        await m.turnOn()
        #expect(rig.service.calls == ["activate", "enable"])
        #expect(m.state == .on && m.switchOn && !m.busy)
        await m.turnOff()
        #expect(rig.service.calls == ["activate", "enable", "disable", "deactivate"])
        #expect(rig.service.config == .off)
        #expect(m.state == .off && !m.switchOn)
        #expect(rig.owner.reasons == [FilterText.turnOnReason, FilterText.turnOffReason])
    }

    @Test(arguments: [OwnerCheckResult.cancelled, .refused])
    func refusedProofChangesNothingAndTheSwitchStays(_ result: OwnerCheckResult) async {
        let rig = Rig()
        rig.owner.result = result
        let m = await rig.model()
        await m.turnOn()
        #expect(rig.service.calls.isEmpty)
        #expect(!m.switchOn && m.state == .off && !m.busy)
        rig.on()
        await m.refresh()
        await m.turnOff()
        #expect(rig.service.calls.isEmpty)
        #expect(m.switchOn && m.state == .on)
    }

    @Test(arguments: MonitorError.allCases)
    func aFailedActivationStopsBeforeTheFilter(_ error: MonitorError) async {
        let rig = Rig()
        rig.service.activation = .failure(error)
        let m = await rig.model()
        await m.turnOn()
        #expect(rig.service.calls == ["activate"])
        #expect(m.message == FilterText.sentence(for: error))
        #expect(!m.switchOn && !m.busy)
    }

    @Test(arguments: FilterError.allCases)
    func aFailedFilterStepKeepsWhatIsDone(_ error: FilterError) async {
        let rig = Rig()
        rig.service.enabling = error
        let m = await rig.model()
        await m.turnOn()
        #expect(m.message == FilterText.sentence(for: error))
        #expect(m.state == .notAllowed && !m.switchOn)
        // The extension stays; the next try only asks for the filter.
        rig.service.enabling = nil
        await m.turnOn()
        #expect(rig.service.calls == ["activate", "enable", "enable"])
        // A filter that cannot be turned off keeps its extension.
        rig.service.disabling = error
        await m.turnOff()
        #expect(rig.service.calls.last == "disable")
        #expect(m.message == FilterText.sentence(for: error) && m.switchOn)
    }

    @Test func theApprovalComesLater() async throws {
        let rig = Rig()
        let gate = Gate()
        rig.service.asksApproval = true
        rig.service.activationGate = gate
        let m = await rig.model()
        let turning = Task { await m.turnOn() }
        await waitUntil("the wait for the approval") { m.state == .waitingForApproval }
        #expect(m.state == .waitingForApproval && !m.busy && m.switchOn)
        #expect(!rig.service.calls.contains("enable"))
        gate.open()
        await finish(turning)
        #expect(rig.service.calls == ["activate", "enable"])
        #expect(m.state == .on)
    }

    @Test func aHelperThatIsMissingOldOrLost() async {
        let rig = Rig()
        rig.helper.state = .notInstalled
        let m = await rig.model()
        await m.turnOn()
        #expect(m.message == FilterText.line(.needsHelper))
        rig.helper.state = .ready
        rig.answer.value = .none
        await m.turnOn()
        #expect(m.message == FilterText.line(.helperTooOld))
        #expect(rig.service.calls.isEmpty && rig.owner.reasons.isEmpty)
        rig.on()
        rig.answer.value = .lost
        await m.refresh()
        #expect(m.state == .notConnected && m.switchOn)
    }

    @Test func turnedOffElsewhereIsSaidAtTheNextLook() async {
        let rig = Rig()
        rig.on()
        let m = await rig.model()
        #expect(m.state == .on)
        rig.service.config = .off
        await m.refresh()
        #expect(m.state == .notAllowed && !m.switchOn)
        rig.service.install = .disabled
        await m.refresh()
        #expect(m.state == .turnedOff && m.state.opensSettings)
    }

    @Test func decodesTheFilterAndItsAbsence() throws {
        func decode(_ json: String) throws -> FwFilter? {
            try JSONDecoder().decode(FwState.self, from: Data(json.utf8)).filter
        }
        #expect(try decode(#"{"enabled":true}"#) == nil)
        #expect(try decode(#"{"filter":{"connected":true,"state":"no-rules","rules":false}}"#)
                == FwFilter(connected: true, state: .noRules, rules: false))
        #expect(try decode(#"{"filter":{"connected":true,"state":"new-word","rules":true}}"#)?.connected == false)
    }

    private let appRule = FwRule(id: "aaaa", kind: "app", value: "", app: FwApp(bundleID: "com.example.app", teamID: "", name: "Example"),
                                 enforced: false, reason: "Needs the network filter. Turn it on in Settings.")

    @Test func textsOfRulesThatNeedTheFilter() {
        #expect(FirewallText.reason(appRule) == "Needs the network filter.")
        var other = appRule; other.reason = "The network filter cannot do this kind of rule."
        #expect(FirewallText.reason(other) == other.reason)
    }

    @Test func aBlockByAnAppRuleNamesTheApp() {
        var r = NetRequest(seq: 1, at: Date(), ip: "192.0.2.1", blocked: true, blockedRule: "aaaa")
        #expect(FirewallLists.blockedByText(r, lists: [], rules: [appRule]) == "by the rule for Example")
        #expect(FirewallLists.blockedByText(r, lists: [], rules: []) == "by a rule that is gone")
        r.blockedRule = "bbbb"
        #expect(FirewallLists.blockedByText(r, lists: [], rules: [appRule]) == "by a rule that is gone")
    }

    @Test func noTimedAllowForABlockByTheFilter() {
        func group(by: String? = nil, rule: String? = nil) -> FwBlockedGroup {
            let r = NetRequest(seq: 1, at: Date(), ip: "192.0.2.1", blocked: true, blockedBy: by, blockedRule: rule)
            return FwBlockedGroup(id: "g", appKey: "a", appName: "A", destination: "example.org", countries: [], count: 1,
                                  newest: Date(), newestSeq: 1, blockers: [], recent: [r])
        }
        #expect(FirewallTimedAllow.canAllow(group(), rules: [appRule]))
        #expect(!FirewallTimedAllow.canAllow(group(rule: "aaaa"), rules: [appRule]))
        #expect(!FirewallTimedAllow.canAllow(group(by: "your answer"), rules: []))
        #expect(!FirewallTimedAllow.canAllow(group(by: "strict mode, not answered"), rules: []))
    }
}

/// The filter at launch, without an answer of macOS, and when the helper is removed.
@Suite(.timeLimit(.minutes(2))) @MainActor struct FilterUpdateAndRemovalTests {
    private let service = FakeFilterService()
    private let owner = FakeOwnerCheck(.approved)

    private final class Helper { var state = HelperState.ready }

    private func model(_ helper: Helper = Helper(), limits: any MemoryTicker = MemoryClock()) -> FilterModel {
        FilterModel(service: service, ownerCheck: owner, helper: { helper.state },
                    answer: { .filter(FwFilter(connected: true)) }, appBuild: "10", limits: limits)
    }

    private func on(build: String = "9") { service.install = .enabled(build: build); service.config = .on }

    @Test func anOlderFilterThatIsOnIsReplacedOnceWithoutAQuestion() async {
        on()
        let m = model()
        await m.updateIfNeeded()
        #expect(service.calls == ["activate"] && owner.asked == 0 && m.state == .on && !m.busy)
        service.install = .enabled(build: "9")
        await m.updateIfNeeded()
        #expect(service.calls == ["activate"])
    }

    @Test func nothingIsReplacedThatNeedsNoUpdate() async {
        on(build: "10")
        await model().updateIfNeeded()
        on()
        service.config = .off
        await model().updateIfNeeded()
        on()
        service.inApplications = false
        await model().updateIfNeeded()
        #expect(service.calls.isEmpty)
    }

    @Test func theReplacementWaitsForTheHelper() async {
        on()
        let helper = Helper()
        helper.state = .updating
        let m = model(helper)
        await m.updateIfNeeded()
        #expect(service.calls.isEmpty)
        helper.state = .ready
        await m.updateIfNeeded()
        #expect(service.calls == ["activate"])
    }

    @Test func anApprovalIsSaid() async {
        on()
        service.asksApproval = true
        let gate = Gate()
        service.activationGate = gate
        let m = model()
        let updating = Task { await m.updateIfNeeded() }
        await waitUntil("the approval") { m.state == .waitingForApproval }
        #expect(!m.busy)
        gate.open()
        await finish(updating)
    }

    @Test func aReadWithoutAnAnswerIsNotKnownAndALateOneIsDropped() async {
        on(build: "10")
        let clock = MemoryClock()
        let installed = Gate(), config = Gate()
        service.installedGate = installed
        service.configGate = config
        let m = model(limits: clock)
        let reading = Task { await m.refresh() }
        await waitUntil("the limit of the first read") { clock.sleepers == 1 }
        clock.advance(10)
        await waitUntil("the limit of the second read") { clock.sleepers == 1 }
        clock.advance(10)
        await finish(reading)
        #expect(m.state != .on)
        let said = m.state
        installed.open()
        config.open()
        for _ in 0..<50 { await Task.yield() }
        #expect(m.state == said)
        // The next read goes through.
        await m.refresh()
        #expect(m.state == .on)
    }

    private func rig(monitorThere: Bool) -> (HelperModel, FakeHelperService, FakeMonitorService, FilterModel) {
        let registration = FakeHelperService(.enabled)
        let helper = HelperModel(service: registration, client: FakeHelperClient(), appBuild: "10",
                                 bundlePath: "/Applications/Preen.app", helloTimeout: .seconds(1), settle: .zero,
                                 sleep: { _ in }, now: { ContinuousClock.now })
        let monitorService = FakeMonitorService()
        if monitorThere { monitorService.install = .enabled(build: "10") }
        let monitor = MonitorModel(service: monitorService, client: FakeMonitorClient(), ownerCheck: owner,
                                   helper: { .ready }, appBuild: "10", limits: MemoryClock())
        let filter = model()
        FilterModel.joinRemoval(helper: helper, monitor: monitor, filter: { filter })
        return (helper, registration, monitorService, filter)
    }

    @Test(arguments: [true, false]) func theFilterIsTurnedOffBeforeTheHelperGoes(_ monitorThere: Bool) async {
        on(build: "10")
        let (helper, registration, monitor, filter) = rig(monitorThere: monitorThere)
        await filter.refresh()
        #expect(helper.removeMessage.hasSuffix("The network filter turns off too."))
        await helper.removeHelper()
        #expect(service.calls == ["disable", "deactivate"])
        #expect(registration.calls.contains("unregister"))
        #expect(monitor.count("deactivate") == (monitorThere ? 1 : 0))
        #expect(owner.asked == 1, "one proof for both")
    }

    @Test func aFilterThatStaysOnSaysThatRealTimeProtectionIsOff() async {
        on(build: "10")
        service.disabling = .notAllowed
        let (helper, registration, _, _) = rig(monitorThere: true)
        await helper.removeHelper()
        #expect(!registration.calls.contains("unregister"))
        #expect(helper.message == FilterText.helperStays(FilterText.sentence(for: FilterError.notAllowed))
            + " " + FilterText.monitorIsOff)
    }

    @Test(arguments: [true, false]) func anExtensionThatStaysIsNotAFilterThatStays(_ monitorThere: Bool) async {
        on(build: "10")
        service.deactivation = .failure(MonitorError.other)
        let (helper, registration, _, filter) = rig(monitorThere: monitorThere)
        await filter.refresh()
        await helper.removeHelper()
        #expect(!registration.calls.contains("unregister"))
        #expect(!filter.switchOn, "the state is read again")
        let line = FilterText.extensionStays(FilterText.sentence(for: MonitorError.other))
        #expect(line.hasPrefix("The helper stays. The network filter is off, but its extension could not be removed. "))
        #expect(helper.message == (monitorThere ? "\(line) \(FilterText.monitorIsOff)" : line))
    }

    @Test func aFilterThatCannotBeTurnedOffKeepsTheHelper() async {
        on(build: "10")
        service.disabling = .notAllowed
        let (helper, registration, _, _) = rig(monitorThere: false)
        await helper.removeHelper()
        #expect(!registration.calls.contains("unregister"))
        #expect(helper.message == FilterText.helperStays(FilterText.sentence(for: FilterError.notAllowed)))
        service.disabling = nil
        owner.result = .cancelled
        await helper.removeHelper()
        #expect(!registration.calls.contains("unregister"))
    }

    @Test func withoutAFilterNothingIsAsked() async {
        let (helper, registration, _, _) = rig(monitorThere: false)
        await helper.removeHelper()
        #expect(registration.calls.contains("unregister") && service.calls.isEmpty && owner.asked == 0)
        #expect(!helper.removeMessage.contains("network filter"))
    }
}
