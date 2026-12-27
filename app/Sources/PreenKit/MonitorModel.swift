import Foundation
import Observation

/// Real-time protection as the app sees it. Nothing here touches macOS until a
/// call: `refresh` reads, `turnOn` and `turnOff` follow the owner check, and
/// `updateIfNeeded` only replaces an extension that is on already.
@MainActor
@Observable
public final class MonitorModel {
    public private(set) var state: MonitorState {
        // A nap of the old pace would keep a new step of the person waiting.
        didSet { if Self.pause(in: oldValue) != Self.pause(in: state) { nap?.cancel() } }
    }
    /// A short sentence about the last refused or failed action. Nil when there is none.
    public private(set) var message: String?
    /// An action is running. Not true while macOS only waits for the person's approval.
    public private(set) var busy = false

    @ObservationIgnored private let service: any MonitorService
    @ObservationIgnored let client: any HelperClient
    @ObservationIgnored private let ownerCheck: any OwnerCheck
    @ObservationIgnored private let helper: @MainActor () -> HelperState
    @ObservationIgnored private let appBuild: String
    @ObservationIgnored private let now: @Sendable () -> Date

    @ObservationIgnored private var facts: MonitorFacts
    @ObservationIgnored private var disconnectedSince: Date?
    /// The unchecked count each time it changed, with the time it was read.
    @ObservationIgnored private var counts: [(at: Date, total: UInt64)] = []
    /// The last read, so that reads run one after another.
    @ObservationIgnored private var lastRead: Task<Void, Never>?
    /// The count of findings of the last status, nil when the helper gave none.
    @ObservationIgnored private(set) var foundSeq: UInt64?
    @ObservationIgnored private var lastReadAt: Date?
    @ObservationIgnored private var pendingReads = 0
    /// True once the background look runs: it and the page then share one reading.
    @ObservationIgnored private var shared = false
    /// Raised when something happens that makes a read in flight old.
    @ObservationIgnored private var epoch = 0
    @ObservationIgnored private var action = 0
    @ObservationIgnored private var runningAction: Int?
    @ObservationIgnored private var updateTried = false
    /// The look for an older monitor found no enabled one: the next waits until the background look does.
    @ObservationIgnored private var updateWaits = false
    @ObservationIgnored private var updateAskedAt: Date?
    /// What macOS last said of the extension, and when it was asked.
    @ObservationIgnored private var lastSeen: MonitorInstall = MonitorInstall.none
    @ObservationIgnored private var askedAt: Date?
    /// The longest the background look goes without asking macOS.
    static let askEvery: TimeInterval = 30
    @ObservationIgnored private var requests = 0
    @ObservationIgnored private let ticker: any MemoryTicker
    /// Times the reads of macOS.
    @ObservationIgnored private let limits: any MemoryTicker
    /// The action whose request put up the waiting line.
    @ObservationIgnored private var waitingAction: Int?
    /// The last removal of the helper asked for the owner check, and it passed.
    @ObservationIgnored private(set) var passedCheck = false
    /// The number of the newest watch loop: an older one ends.
    @ObservationIgnored private var watching = 0
    @ObservationIgnored private var nap: Task<Void, Never>?
    /// macOS answered an activation with "done", and the extension may still be off in System Settings.
    @ObservationIgnored private var activatedByPerson = false

    public init(service: any MonitorService, client: any HelperClient, ownerCheck: any OwnerCheck,
                helper: @escaping @MainActor () -> HelperState, appBuild: String,
                now: @escaping @Sendable () -> Date = { Date() }, ticker: any MemoryTicker = SystemTicker(),
                limits: any MemoryTicker = SystemTicker()) {
        self.limits = limits
        self.service = service; self.client = client; self.ownerCheck = ownerCheck; self.ticker = ticker
        self.helper = helper; self.appBuild = appBuild; self.now = now
        let facts = MonitorFacts(bundled: service.isBundled, inApplications: service.inApplications, helper: helper())
        self.facts = facts
        self.state = MonitorState.of(facts)
    }

    /// The model of the real app. `client` is the one connection to the helper.
    public static func live(client: any HelperClient, ownerCheck: any OwnerCheck, helper: HelperModel,
                            bundle: Bundle = .main) -> MonitorModel {
        let build = bundle.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? ""
        return MonitorModel(service: SystemMonitorService(), client: client, ownerCheck: ownerCheck,
                            helper: { helper.state }, appBuild: build)
    }

    /// Reads now and asks macOS too: at an action, and when the page opens or comes to the front.
    public func refresh() async { await enqueue(ask: true) }

    private func enqueue(ask: Bool) async {
        let before = lastRead
        pendingReads += 1
        let next = Task { [weak self] in
            await before?.value
            await self?.read(ask: ask)
            self?.pendingReads -= 1
        }
        lastRead = next
        await next.value
    }

    /// A reading no older than `age`: one that runs is waited for, a fresh one is enough.
    func refresh(ifOlderThan age: Duration) async {
        shared = true
        if pendingReads > 0 { await lastRead?.value; return }
        if let at = lastReadAt {
            let passed = now().timeIntervalSince(at)
            if passed >= 0 && passed < TimeInterval(age.components.seconds) { return }
        }
        // The helper is asked at this pace; macOS only when its last answer is old.
        await enqueue(ask: false)
    }

    /// Looks now and then again and again, for as long as the page that called is shown. Only the newest
    /// call loops.
    public func watch() async {
        watching += 1
        let mine = watching
        nap?.cancel()
        var opened = true
        while !Task.isCancelled && mine == watching {
            // The page has just opened, or the person has a step to take that only macOS can tell of.
            if opened || state == .waitingForApproval { await refresh() }
            else if shared { await refresh(ifOlderThan: Self.pause(in: state)) }
            else { await enqueue(ask: false) }
            opened = false
            guard !Task.isCancelled, mine == watching else { return }
            let ticker = self.ticker
            let pause = Self.pause(in: state)
            let sleeping = Task { do { try await ticker.sleep(pause) } catch {} }
            nap = sleeping
            await withTaskCancellationHandler { await sleeping.value } onCancel: { sleeping.cancel() }
        }
    }

    /// Short while the next change is the person's step or a start that takes a moment.
    private static func pause(in state: MonitorState) -> Duration {
        switch state {
        case .waitingForApproval, .needsAccess, .starting: .seconds(5)
        default: .seconds(30)
        }
    }

    public func turnOn() async {
        guard !busy else { return }
        // A new action is counted only after the owner check: a no there leaves a waiting request its answer.
        busy = true
        var counted: Int?
        defer { if let counted { end(counted) } else { busy = false } }
        message = nil
        await refresh()
        guard state == .off || state == .stopped else { message = MonitorText.line(state); return }
        if let line = await ownerCheck.confirm(reason: MonitorText.turnOnReason).line { message = line; return }
        let mine = begin()
        counted = mine
        await activate(mine, byPerson: true)
    }

    public func turnOff() async {
        guard !busy else { return }
        message = nil
        await refresh()
        guard facts.inApplications, !facts.needsRestart, facts.install != MonitorInstall.none, facts.install != .uninstalling else {
            message = MonitorText.line(state)
            return
        }
        if let line = await ownerCheck.confirm(reason: MonitorText.turnOffReason).line { message = line; return }
        // Begun only now: a no at the check leaves the answer of an activation that still waits.
        guard !busy else { return }
        let mine = begin()
        defer { end(mine) }
        await deactivate(mine)
    }

    /// Remove Helper turns real-time protection off first. Joins the two models.
    public func turnOffBeforeRemoving(_ helper: HelperModel) {
        helper.beforeRemove = { await self.turnOffForRemoval() }
        helper.noteAfterRemove = {
            self.facts.needsRestart || self.facts.install == .uninstalling ? MonitorText.restartAfterRemove : nil
        }
        helper.hasExtension = { self.extensionThere }
        helper.lookForExtension = { await self.refresh() }
    }

    /// An extension is there, as far as the last read tells.
    var extensionThere: Bool {
        // `facts` is not observed. Reading `state` draws a view again when it changes.
        _ = state
        guard facts.bundled else { return false }
        switch facts.install {
        case .enabled, .disabled, .waitingForApproval: return true
        case .unknown: if case .status(let s) = facts.answer { return s.connected } else { return false }
        case MonitorInstall.none, .uninstalling: return false
        }
    }

    /// Nil when the helper may be removed, else the sentence that says why not.
    func turnOffForRemoval() async -> String? {
        guard !busy else { return MonitorText.busyForRemove }
        let mine = begin()
        defer { end(mine) }
        message = nil
        passedCheck = false
        guard service.isBundled else { return nil }
        // Asked directly: a read can be dropped as old, and an old "none" would leave the extension behind.
        // No answer counts as there.
        switch await installed() {
        case MonitorInstall.none, .uninstalling: return nil
        case .enabled, .disabled, .waitingForApproval, .unknown: break
        }
        guard service.inApplications else { return MonitorText.helperStays(MonitorText.line(.notInApplications)) }
        if let line = await ownerCheck.confirm(reason: MonitorText.turnOffReason).line { return MonitorText.helperStays(line) }
        passedCheck = true
        return await deactivate(mine).map { MonitorText.helperStays(MonitorText.sentence(for: $0)) }
    }

    /// An update of the app replaces an extension that is on, without a question: the person approved
    /// it already. One that is off, disabled or absent is never activated. Looked at once per launch with
    /// the extension enabled, also when the person enables it later, and after the helper is ready: an older
    /// helper is replaced first, and would refuse a newer monitor.
    public func updateIfNeeded() async {
        guard !busy, !updateTried, !facts.needsRestart, service.isBundled, service.inApplications,
              helper() == .ready else { return }
        if updateWaits { guard case .enabled = lastSeen else { return } }
        // No answer of macOS is asked again later.
        if let at = updateAskedAt, now().timeIntervalSince(at) < Self.askEvery { return }
        updateAskedAt = now()
        let mine = begin()
        defer { end(mine) }
        let seen = await installed()
        guard seen != .unknown else { return }
        guard case .enabled(let build) = seen else { updateWaits = true; return }
        updateWaits = false
        updateTried = true
        guard MonitorRules.isOlder(build, than: appBuild) else { return }
        await activate(mine)
    }

    /// A full Protection scan that began at `startedAt` has ended. It covers what was missed before it began.
    public func scanEnded(startedAt: Date) {
        guard let seen = counts.last(where: { $0.at <= startedAt }) else { return }
        facts.coveredMissed = max(facts.coveredMissed, seen.total)
        state = MonitorState.of(facts)
    }

    // MARK: Steps

    private func installed() async -> MonitorInstall {
        let service = self.service
        return await answered(within: macReadLimit, on: limits) { await service.installed() } ?? .unknown
    }

    private func begin() -> Int {
        action += 1
        busy = true
        return action
    }

    /// A newer action may have begun while this one waited for approval: its `busy` stays.
    private func end(_ mine: Int) {
        if mine == action { busy = false }
    }

    @discardableResult
    private func deactivate(_ mine: Int) async -> MonitorError? {
        let service = self.service
        return await run(mine) { [weak self] in
            let outcome = try await service.deactivate()
            self?.activatedByPerson = false
            return outcome
        }
    }

    private func activate(_ mine: Int, byPerson: Bool = false) async {
        let service = self.service
        await run(mine) { [weak self] in
            let outcome = try await service.activate(needsApproval: { Task { @MainActor in self?.approvalAsked(mine) } })
            if byPerson && outcome == .done && mine == self?.action { self?.activatedByPerson = true }
            return outcome
        }
    }

    /// Returns why macOS did not do it, nil when it did.
    @discardableResult
    private func run(_ mine: Int, _ work: @MainActor () async throws -> MonitorOutcome) async -> MonitorError? {
        runningAction = mine
        var outcome: MonitorOutcome?
        var failure: MonitorError?
        do { outcome = try await asked(mine, work) } catch { failure = error as? MonitorError ?? .other }
        if runningAction == mine { runningAction = nil }
        // The answer of an action that a newer one replaced says nothing any more.
        if mine == action {
            if let outcome { facts.needsRestart = outcome == .afterRestart }
            if let failure { message = MonitorText.sentence(for: failure) }
        }
        epoch += 1
        await refresh()
        return failure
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

    /// macOS now waits for the person, which can take any time: the other buttons work again.
    private func approvalAsked(_ mine: Int) {
        guard mine == action, runningAction == mine else { return }
        busy = false
        epoch += 1
        lastSeen = .waitingForApproval
        facts.install = .waitingForApproval
        state = MonitorState.of(facts)
    }

    private func read(ask: Bool) async {
        let began = epoch
        let asks = service.isBundled && (ask || askedAt.map { now().timeIntervalSince($0) >= Self.askEvery } ?? true)
        // An app without the monitor never asks macOS.
        let seen = asks ? await installed() : (service.isBundled ? lastSeen : MonitorInstall.none)
        var install = seen
        // No answer of macOS keeps what it said last.
        if install == .unknown { install = facts.install == MonitorInstall.none ? .unknown : facts.install }
        let helperState = helper()
        var answer: MonitorAnswer?
        if helperState == .ready {
            requests += 1
            answer = await MonitorWire.status(client, id: "monitor-\(requests)", timeout: .seconds(10))
        }
        guard began == epoch else { return }
        if asks { lastSeen = seen; askedAt = now() }
        // Only the person can switch it on in System Settings, until macOS says something else.
        if seen != .disabled && seen != .unknown { activatedByPerson = false }
        if activatedByPerson && install == .disabled { install = .waitingForApproval }
        facts.bundled = service.isBundled
        facts.inApplications = service.inApplications
        facts.install = install
        facts.helper = helperState
        facts.answer = answer
        note(answer, at: now())
        lastReadAt = now()
        if case .status(let s) = answer { foundSeq = s.foundSeq } else { foundSeq = nil }
        state = MonitorState.of(facts)
    }

    private func note(_ answer: MonitorAnswer?, at time: Date) {
        var status: MonitorStatus?
        if case .status(let s) = answer, s.connected { status = s }
        if let status {
            disconnectedSince = nil
            // A lower count is a new connection, whose counts start again.
            if let last = counts.last, status.unchecked < last.total { counts = []; facts.coveredMissed = 0 }
            if counts.last?.total != status.unchecked {
                counts.append((time, status.unchecked))
                if counts.count > 64 { counts.removeFirst() }
            }
        } else {
            if answer != nil { counts = []; facts.coveredMissed = 0 }
            var expected = false
            if case .enabled = facts.install { expected = facts.helper == .ready }
            disconnectedSince = expected ? (disconnectedSince ?? time) : nil
        }
        facts.disconnectedFor = disconnectedSince.map { time.timeIntervalSince($0) }
    }
}
