import Foundation
import Observation

/// The network filter as the app sees it. Nothing here touches macOS until a call:
/// `refresh` reads, `turnOn` and `turnOff` follow the owner check.
@MainActor
@Observable
public final class FilterModel {
    public private(set) var state: FilterState {
        // A nap of the old pace would keep a new step of the person waiting.
        didSet { if Self.pause(in: oldValue) != Self.pause(in: state) { nap?.cancel() } }
    }
    /// A short sentence about the last refused or failed action. Nil when there is none.
    public private(set) var message: String?
    /// The firewall this filter belongs to; nil for an engine without one.
    @ObservationIgnored weak var firewallModel: FirewallModel?
    /// An action is running. Not true while macOS only waits for the person's approval.
    public private(set) var busy = false
    /// Where the switch goes while an approved action runs.
    private var pending: Bool?
    private var facts: FilterFacts

    @ObservationIgnored private let service: any FilterService
    @ObservationIgnored private let ownerCheck: any OwnerCheck
    @ObservationIgnored private let helper: @MainActor () -> HelperState
    @ObservationIgnored private let answer: @Sendable () async -> FilterAnswer
    @ObservationIgnored private let ticker: any MemoryTicker
    /// Times the reads of macOS.
    @ObservationIgnored private let limits: any MemoryTicker
    /// The action whose request put up the waiting line.
    @ObservationIgnored private var waitingAction: Int?
    @ObservationIgnored private var updateTried = false
    @ObservationIgnored private var updating = false
    /// Called after an action, so the rules are read again.
    @ObservationIgnored public var onChange: (@MainActor () async -> Void)?
    @ObservationIgnored private var lastRead: Task<Void, Never>?
    @ObservationIgnored private var action = 0
    @ObservationIgnored private var watching = 0
    @ObservationIgnored private var nap: Task<Void, Never>?

    public init(service: any FilterService, ownerCheck: any OwnerCheck, helper: @escaping @MainActor () -> HelperState,
                answer: @escaping @Sendable () async -> FilterAnswer, appBuild: String,
                ticker: any MemoryTicker = SystemTicker(), limits: any MemoryTicker = SystemTicker()) {
        self.limits = limits
        self.service = service; self.ownerCheck = ownerCheck; self.helper = helper; self.answer = answer
        self.ticker = ticker
        let facts = FilterFacts(bundled: service.isBundled, inApplications: service.inApplications, helper: helper(),
                                appBuild: appBuild)
        self.facts = facts
        self.state = FilterState.of(facts)
    }

    /// The model of the real app. `client` is the engine, which passes on what the helper says.
    public static func live(client: any EngineService, ownerCheck: any OwnerCheck, helper: HelperModel,
                            bundle: Bundle = .main) -> FilterModel {
        let build = bundle.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? ""
        return FilterModel(service: SystemFilterService(), ownerCheck: ownerCheck, helper: { helper.state },
                           answer: { await FilterModel.answer(of: client) }, appBuild: build)
    }

    nonisolated static func answer(of client: any EngineService) async -> FilterAnswer {
        guard let s = try? await client.firewallState() else { return .lost }
        return s.filter.map(FilterAnswer.filter) ?? .none
    }

    public var line: String { FilterText.line(state) }

    /// Where the switch stands. It moves only after the owner check, or when macOS says so.
    public var switchOn: Bool {
        if let pending { return pending }
        if state == .waitingForApproval { return true }
        if case .enabled = facts.install { return facts.config == .on }
        return facts.install == .unknown && facts.config == .on
    }

    public var switchEnabled: Bool { !busy && (switchOn || state.canTurnOn) }

    /// Reads one after another, so that an older read never writes over a newer one.
    public func refresh() async {
        let before = lastRead
        let next = Task { [weak self] in
            await before?.value
            await self?.read()
        }
        lastRead = next
        await next.value
    }

    private func read() async {
        if service.isBundled {
            let service = self.service
            let seen = await answered(within: macReadLimit, on: limits) { await service.installed() } ?? .unknown
            // No answer of macOS keeps what it said last.
            if seen != .unknown || facts.install == MonitorInstall.none { facts.install = seen }
            facts.config = await answered(within: macReadLimit, on: limits) { await service.configuration() } ?? .unknown
        }
        facts.bundled = service.isBundled
        facts.inApplications = service.inApplications
        facts.helper = helper()
        facts.answer = facts.helper == .ready ? await answer() : .notAsked
        apply()
    }

    private func apply() { state = FilterState.of(facts) }

    /// Looks now and again for as long as the page that called is shown, and at each change macOS tells of.
    /// Only the newest call loops.
    public func watch() async {
        watching += 1
        let mine = watching
        nap?.cancel()
        let changes = service.changes()
        let listening = Task { [weak self] in
            for await _ in changes { await self?.refresh() }
        }
        defer { listening.cancel() }
        while !Task.isCancelled && mine == watching {
            await refresh()
            guard !Task.isCancelled, mine == watching else { return }
            let ticker = self.ticker
            let pause = Self.pause(in: state)
            let sleeping = Task { do { try await ticker.sleep(pause) } catch {} }
            nap = sleeping
            await withTaskCancellationHandler { await sleeping.value } onCancel: { sleeping.cancel() }
        }
    }

    /// The pace of the monitor's page, never faster.
    static func pause(in state: FilterState) -> Duration {
        switch state {
        case .waitingForApproval, .turningOn, .takingRules: .seconds(5)
        default: .seconds(30)
        }
    }

    /// The extension first, then the filter. A step that stops keeps what is done.
    public func turnOn() async {
        guard !busy else { return }
        // A new action is counted only after the owner check: a no there leaves a waiting request its answer.
        busy = true
        message = nil
        var counted: Int?
        defer { if let counted { end(counted) } else { busy = false } }
        await refresh()
        guard state.canTurnOn else { message = line; return }
        if let refused = await ownerCheck.confirm(reason: FilterText.turnOnReason).line { message = refused; return }
        let mine = begin()
        counted = mine
        pending = true
        facts.turningOn = true
        apply()
        await install(mine)
        // A newer action has the model now.
        guard mine == action else { return }
        facts.turningOn = false
        await refresh()
        await onChange?()
    }

    private func install(_ mine: Int) async {
        var current = false
        if case .enabled(let build) = facts.install { current = !MonitorRules.isOlder(build, than: facts.appBuild) }
        if !current {
            do {
                let service = self.service
                let outcome = try await asked(mine) { [weak self] in
                    try await service.activate(needsApproval: { Task { @MainActor in self?.approvalAsked(mine) } })
                }
                guard mine == action else { return }
                if outcome == .afterRestart { facts.needsRestart = true; return }
            } catch {
                if mine == action { message = FilterText.sentence(for: error as? MonitorError ?? .other) }
                return
            }
            facts.install = MonitorInstall.none
            await refresh()
            guard mine == action, case .enabled = facts.install else { return }
        }
        do { try await service.enable() } catch {
            if mine == action { message = FilterText.sentence(for: error as? FilterError ?? .other) }
        }
    }

    /// The filter first, then the extension. The rules are the helper's and stay saved.
    public func turnOff() async {
        guard !busy else { return }
        // A new action is counted only after the owner check: a no there leaves a waiting request its answer.
        busy = true
        message = nil
        var counted: Int?
        defer { if let counted { end(counted) } else { busy = false } }
        await refresh()
        guard switchOn else { message = line; return }
        if let refused = await ownerCheck.confirm(reason: FilterText.turnOffReason).line { message = refused; return }
        let mine = begin()
        counted = mine
        pending = false
        facts.turningOn = false
        do { try await service.disable() } catch {
            if mine == action { message = FilterText.sentence(for: error as? FilterError ?? .other) }
            await refresh()
            return
        }
        guard mine == action else { return }
        do {
            let service = self.service
            let outcome = try await asked(mine, { try await service.deactivate() })
            guard mine == action else { return }
            if outcome == .afterRestart { facts.needsRestart = true }
            else { facts.install = MonitorInstall.none }
        } catch {
            guard mine == action else { return }
            message = FilterText.sentence(for: error as? MonitorError ?? .other)
        }
        await refresh()
        await onChange?()
    }

    /// An update of Preen replaces a filter that is switched on, without a question: the person approved it, and
    /// it is the same program, newer. Without it the old filter gets no rules from the new helper. Once per launch,
    /// after the helper is ready, because an older helper would refuse a newer filter.
    public func updateIfNeeded() async {
        guard !busy, !updateTried, !facts.needsRestart, service.isBundled, service.inApplications,
              helper() == .ready else { return }
        await refresh()
        guard !busy, !updateTried, facts.config == .on, case .enabled(let build) = facts.install,
              MonitorRules.isOlder(build, than: facts.appBuild) else { return }
        updateTried = true
        updating = true
        let mine = begin()
        defer { updating = false; end(mine) }
        do {
            let service = self.service
            let outcome = try await asked(mine) { [weak self] in
                try await service.activate(needsApproval: { Task { @MainActor in self?.approvalAsked(mine) } })
            }
            guard mine == action else { return }
            if outcome == .afterRestart { facts.needsRestart = true }
            else { facts.install = MonitorInstall.none }
        } catch {
            guard mine == action else { return }
            message = FilterText.sentence(for: error as? MonitorError ?? .other)
        }
        await refresh()
        await onChange?()
    }

    /// macOS takes the extension away at the next restart.
    var restartPending: Bool { facts.needsRestart || facts.install == .uninstalling }

    /// An extension is there, as far as the last read tells.
    var extensionThere: Bool {
        // `facts` is not observed. Reading `state` draws a view again when it changes.
        _ = state
        guard facts.bundled else { return false }
        switch facts.install {
        case .enabled, .disabled, .waitingForApproval: return true
        case .unknown: return facts.config == .on
        case MonitorInstall.none, .uninstalling: return false
        }
    }

    /// Nil when the helper may be removed, else the sentence that says why not. A filter without its helper keeps
    /// its last rules, and nobody can see or change them. `checked`: the person just proved who they are.
    func turnOffForRemoval(checked: Bool) async -> String? {
        guard !busy else { return FilterText.busyForRemove }
        let mine = begin()
        defer { end(mine) }
        guard service.isBundled else { return nil }
        let service = self.service
        // No answer counts as there.
        switch await answered(within: macReadLimit, on: limits, { await service.installed() }) ?? .unknown {
        case MonitorInstall.none, .uninstalling: return nil
        case .enabled, .disabled, .waitingForApproval, .unknown: break
        }
        guard service.inApplications else { return FilterText.helperStays(FilterText.line(.notInApplications)) }
        if !checked, let line = await ownerCheck.confirm(reason: FilterText.turnOffReason).line {
            return FilterText.helperStays(line)
        }
        do { try await service.disable() } catch {
            return FilterText.helperStays(FilterText.sentence(for: error as? FilterError ?? .other))
        }
        do {
            let service = self.service
            let outcome = try await asked(mine, { try await service.deactivate() })
            // A newer action has the filter now: the helper stays.
            guard mine == action else { return FilterText.busyForRemove }
            if outcome == .afterRestart { facts.needsRestart = true }
            else { facts.install = MonitorInstall.none }
        } catch {
            guard mine == action else { return FilterText.busyForRemove }
            // The filter is off by now, so the switch has to say so.
            await refresh()
            return FilterText.extensionStays(FilterText.sentence(for: error as? MonitorError ?? .other))
        }
        await refresh()
        return nil
    }

    /// Remove Helper turns real-time protection off first and then the network filter. Joins the three models.
    public static func joinRemoval(helper: HelperModel, monitor: MonitorModel,
                                   filter: @escaping @MainActor () -> FilterModel?) {
        monitor.turnOffBeforeRemoving(helper)
        helper.beforeRemove = {
            if let line = await monitor.turnOffForRemoval() { return line }
            var line = await filter()?.turnOffForRemoval(checked: monitor.passedCheck)
            // The firewall's rules stay loaded after the helper is gone, so it is turned off while there is one.
            if line == nil { line = await filter()?.firewallModel?.turnOffForRemoval() }
            guard let line else { return nil }
            // The first half went through: the person has to know what is off now.
            return monitor.passedCheck ? "\(line) \(FilterText.monitorIsOff)" : line
        }
        helper.hasFirewall = { filter()?.firewallModel?.inForce ?? false }
        let note = helper.noteAfterRemove
        helper.noteAfterRemove = { note?() ?? (filter()?.restartPending == true ? FilterText.restartAfterRemove : nil) }
        helper.hasFilter = { filter()?.extensionThere ?? false }
        let look = helper.lookForExtension
        helper.lookForExtension = {
            await look?()
            await filter()?.refresh()
            await filter()?.firewallModel?.readForRemoval()
        }
    }

    private func begin() -> Int {
        action += 1
        busy = true
        message = nil
        return action
    }

    private func end(_ mine: Int) {
        guard mine == action else { return }
        busy = false
        pending = nil
    }

    /// macOS answers in its own time. After a minute the buttons are free and a line says where the answer is waited
    /// for. The request stays open: a late answer does what a quick one does, and the line goes.
    private func asked<T: Sendable>(_ mine: Int, _ work: @MainActor () async throws -> T) async throws -> T {
        let limits = self.limits
        let slow = Task { [weak self] in
            try await limits.sleep(MonitorText.answerLimit)
            if !Task.isCancelled { self?.stillWaiting(mine) }
        }
        defer {
            slow.cancel()
            // The line belongs to the request that said it, whatever began after it.
            if waitingAction == mine {
                waitingAction = nil
                if message == MonitorText.waiting { message = nil }
            }
        }
        return try await work()
    }

    private func stillWaiting(_ mine: Int) {
        guard mine == action else { return }
        busy = false
        waitingAction = mine
        message = MonitorText.waiting
    }

    /// macOS now waits for the person, which can take any time: the switch works again.
    private func approvalAsked(_ mine: Int) {
        guard mine == action, facts.turningOn || updating else { return }
        busy = false
        pending = nil
        facts.turningOn = false
        facts.install = .waitingForApproval
        apply()
    }
}
