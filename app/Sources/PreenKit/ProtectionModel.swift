import Foundation
import Observation

/// The Protection screen: scan, list the findings by group, pick, plan,
/// confirm, run. Nothing is acted on without `confirm()`, and the model never
/// builds a path: a plan names the engine's scan and finding ids only.
@MainActor
@Observable
public final class ProtectionModel {
    public enum Phase: Equatable {
        case idle, scanning, results, planning, confirming, running, done
        case failed(String)
    }

    public private(set) var phase: Phase = .idle
    /// Real-time protection and the helper it needs, for the row on this page.
    public var monitor: MonitorModel? { app.monitor }
    public var helper: HelperModel? { app.helper }
    /// True while the scan that runs was asked for by the schedule, not by the person. Such a scan only
    /// looks, so it does not hold the sidebar or the other screens back.
    public private(set) var inBackground = false
    public private(set) var progress: ProtectProgressEvent?
    public private(set) var result: ProtectScanDoneEvent?
    /// The finding ids the person picked to act on.
    public private(set) var ticked: Set<String> = []
    /// The finding ids the person keeps (put on the keep list). A kept id is never ticked.
    public private(set) var kept: Set<String> = []
    /// Delete for good instead of quarantine, for this run only. Every scan and every run sets it back.
    public private(set) var deletePermanently = false
    /// When the confirmation of a plan appeared, or when Delete permanently was last switched on: the arming
    /// delay of the confirmation button counts from the later of the two.
    public private(set) var armedFrom: Date?
    /// Touched by `refreshArming()` so a view reading `canConfirmDelete` redraws.
    public private(set) var armingTick = 0
    public private(set) var plan: ProtectPlanDoneEvent?
    public private(set) var results: [ProtectResultEvent] = []
    public private(set) var summary: ProtectExecuteDoneEvent?
    /// True when a real run ended before its end, and the figures were counted from the results that came.
    public private(set) var stoppedEarly = false
    public private(set) var keepList: [ProtectKeepEntry] = []
    /// A quiet line when the keep list could not be read or changed.
    public private(set) var keepFailure: String?
    /// Set after a file left the keep list here: the list on screen does not change by itself.
    public private(set) var keptLine: String?
    /// True while the list of kept files is open, where there is no monitor list to share it with.
    public var showsKept = false
    /// Told the keys of the harmful items after each finished scan, and an empty set after a clean run.
    /// The app hands them to the alerts. A cancelled or failed scan tells nothing.
    @ObservationIgnored public var onThreats: (@MainActor (Set<String>) -> Void)?

    // MARK: Removal with the helper
    /// True when Preen's helper is installed and answers. Set by the window's model.
    public internal(set) var helperReady = false {
        didSet { quarantine.helperReady = helperReady; check?.helperReady = helperReady }
    }
    /// The Quarantine list and putting an item back.
    public let quarantine: QuarantineModel
    /// The findings whose last plan item or last run result said they need the helper, in the order of the list.
    public private(set) var helperIDs: [String] = []
    /// The helper's plan the person is asked to confirm. When set, the confirmation is the helper's, not the person's.
    public private(set) var rootPlan: ProtectRootPlanDoneEvent? {
        didSet { if rootPlan != oldValue { ownerLine = nil } }
    }
    /// True while the owner check of the helper's plan is open.
    public private(set) var askingOwner = false
    /// Why the owner check stopped the helper's plan. Nil until it did.
    public private(set) var ownerLine: String?
    /// Asked before anything is sent to the helper to run.
    @ObservationIgnored var ownerCheck: any OwnerCheck
    /// The helper's plan items shown as lines when nothing of the plan can run.
    public private(set) var rootNotes: [ProtectRootPlanItem] = []
    public private(set) var rootResults: [ProtectRootResultEvent] = []
    public private(set) var rootSummary: ProtectRootExecuteDoneEvent?
    /// True while the helper's plan is made or run.
    public private(set) var helperBusy = false
    /// The phase the helper's plan started from (`.results` or `.done`), to go back to.
    public private(set) var rootFrom: Phase = .results
    /// The finding ids of the last finished scan, in the order of the list. Kept after a run, when the list is gone.
    @ObservationIgnored private var order: [String] = []

    // MARK: A check of one file, folder or app
    /// The check the person asked for. A model of its own holds it, so the last full scan, its date and its ticks stay.
    public private(set) var check: ProtectionModel?
    /// The name of what a check looks at. Empty in the model of the full scan.
    public private(set) var checkedName = ""
    /// Why the last drop or choice started no check.
    public private(set) var checkLine: String?
    /// True when the engine holds a newer answer than this list: it keeps one, and refuses a plan of an older one.
    public private(set) var isOutdated = false
    /// True while a full scan waits for the check that runs.
    @ObservationIgnored private var waitsForCheck = false
    @ObservationIgnored private var stopsWaiting = false

    public var isCheck: Bool { !checkedName.isEmpty }
    /// What the page shows and the window is busy with: the check while there is one, else the full scan.
    public var active: ProtectionModel { check ?? self }
    /// The button and the drop show only for an engine that takes the request.
    public var offersCheck: Bool { app.hasProtect && app.capabilities.contains(protectCheckCapability) }

    private var isBusy: Bool {
        switch phase {
        case .scanning, .planning, .confirming, .running: true
        case .idle, .results, .done, .failed: false
        }
    }

    /// Checks the one item the person chose or dropped. Only its path is used: nothing is opened, copied or run here.
    public func checkItems(_ paths: [String]) async {
        guard offersCheck, !isCheck, check?.isBusy != true else { return }
        guard paths.count == 1, let path = paths.first, path.hasPrefix("/") else {
            checkLine = paths.count > 1 ? ProtectText.checkOne : ProtectText.checkNoFile
            return
        }
        guard !isBusy else { checkLine = ProtectText.fileBusy; return }
        checkLine = nil
        let name = DisplayText.safe((path as NSString).lastPathComponent)
        let c = ProtectionModel(app: app, client: client, now: now, ticker: ticker)
        c.checkedName = name.isEmpty ? path : name
        c.ownerCheck = ownerCheck
        c.helperReady = helperReady
        c.hasDryRunSwitch = hasDryRunSwitch
        c.dryRunSetting = dryRunSetting
        let before = check
        check = c
        let answered = await c.look(at: path)
        if answered { isOutdated = result != nil }
        // Stopped: what was shown before comes back.
        if c.phase == .idle, check === c { check = before }
    }

    /// Back to the page of the full scan.
    public func closeCheck() {
        guard check?.isBusy == false else { return }
        check = nil
    }

    /// The request of a check. True when the engine answered with a result; `.idle` afterwards means stopped.
    private func look(at path: String) async -> Bool {
        phase = .scanning
        defer { isStopping = false }
        do {
            let call = try await client.protectCheck(path: path)
            scanCallID = call.id
            defer { scanCallID = nil }
            for try await ev in call.events {
                switch ev {
                case .protectProgress(let p): offer(p)
                case .protectScanDone(let d):
                    finishProgress()
                    result = d; scannedAt = now(); order = d.findings.map(\.id)
                    ticked = Self.harmful(d.findings)
                    phase = .results
                    return true
                case .error(let e):
                    finishProgress()
                    phase = e.code == "cancelled" ? .idle : .failed(Self.message(e))
                    return false
                default: break
                }
            }
            finishProgress()
            phase = .failed(ProtectText.noAnswer)
        } catch {
            finishProgress()
            phase = .failed(Self.describe(error))
        }
        return false
    }

    /// A full scan does not cut a check off: it waits for it. False when Stop was pressed meanwhile.
    private func waitForCheck() async -> Bool {
        guard check?.isBusy == true else { return true }
        waitsForCheck = true; stopsWaiting = false
        defer { waitsForCheck = false }
        while check?.isBusy == true && !stopsWaiting && !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(50))
        }
        return !stopsWaiting && !Task.isCancelled
    }

    private static func harmful(_ findings: [ProtectFinding]) -> Set<String> {
        Set(findings.filter { $0.group == .malware || $0.group == .adware }.map(\.id))
    }

    /// True after Stop was pressed, until the scan has ended.
    public private(set) var isStopping = false
    /// When the last finished scan ended, and its verdict line. Kept when the list is gone, for the start page.
    public private(set) var scannedAt: Date?
    public private(set) var lastVerdict: String?

    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private var scanCallID: String?
    /// The call of the helper's plan while it is made, so the person can stop it.
    @ObservationIgnored private var rootPlanCallID: String?
    /// True when the last scan ended with the engine's answer (not cancelled, not failed).
    @ObservationIgnored private var scanFinished = false

    // MARK: Progress, at most five times a second
    /// The shortest time between two shown progress events. The engine may send one for every few files; showing
    /// each made the window redraw thousands of times a second and stop answering.
    static let progressInterval: TimeInterval = 0.2
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private var lastShownAt: Date?
    /// The newest event that came too soon. It is shown when the interval is over, or when the stream ends.
    @ObservationIgnored private var pendingProgress: ProtectProgressEvent?
    @ObservationIgnored private var flushTask: Task<Void, Never>?
    /// Told each value `progress` is set to. For tests.
    @ObservationIgnored var onProgressSet: ((ProtectProgressEvent?) -> Void)?

    /// The one place that sets the choice. Switching it on starts the arming delay again.
    public func setDeletePermanently(_ on: Bool) {
        if on && !deletePermanently { armedFrom = now() }
        deletePermanently = on
    }

    /// The view calls this when the arming time is over.
    public func refreshArming() { armingTick += 1 }

    /// True once the confirmation of a plan has been on screen, and the choice on, for the usual arming time.
    public var canConfirmDelete: Bool {
        _ = armingTick
        guard phase == .confirming, let t = armedFrom else { return false }
        return now().timeIntervalSince(t) >= ModuleModel.armAfter
    }

    public init(app: AppModel, client: any EngineService, now: @escaping @Sendable () -> Date = { Date() },
                ticker: any MemoryTicker = SystemTicker()) {
        self.app = app; self.client = client; self.now = now; self.ticker = ticker
        self.ownerCheck = app.ownerCheck
        self.quarantine = QuarantineModel(app: app, client: client)
        app.preferences.addObserver { [weak self] in self?.dryRunSettingChanged() }
    }

    /// A question asked as a dry run is never answered by a real one, or the other way round.
    private func dryRunSettingChanged() {
        if phase == .confirming && dryRun != planDry { cancelPlan() }
    }

    private func setProgress(_ p: ProtectProgressEvent?) {
        progress = p
        onProgressSet?(p)
    }

    /// Takes one progress event: shown at once when the last one was shown at least `progressInterval` ago,
    /// else kept as the newest and shown when the interval is over.
    private func offer(_ p: ProtectProgressEvent) {
        let t = now()
        if let last = lastShownAt {
            let gap = t.timeIntervalSince(last)
            if gap >= 0 && gap < Self.progressInterval {
                pendingProgress = p
                scheduleFlush(after: Self.progressInterval - gap)
                return
            }
        }
        show(p, at: t)
    }

    private func show(_ p: ProtectProgressEvent, at t: Date) {
        pendingProgress = nil
        lastShownAt = t
        setProgress(p)
    }

    private func scheduleFlush(after seconds: TimeInterval) {
        guard flushTask == nil else { return }
        let ticker = self.ticker
        let ms = max(1, Int((seconds * 1000).rounded(.up)))
        flushTask = Task { [weak self] in
            do { try await ticker.sleep(.milliseconds(ms)) } catch { return }
            guard let self, !Task.isCancelled else { return }
            self.flushTask = nil
            if let p = self.pendingProgress { self.show(p, at: self.now()) }
        }
    }

    /// The stream ended: the newest event that waited is shown, then the progress is cleared.
    private func finishProgress() {
        flushTask?.cancel(); flushTask = nil
        if let p = pendingProgress { setProgress(p) }
        pendingProgress = nil; lastShownAt = nil
        if progress != nil { setProgress(nil) }
    }

    // MARK: Scan

    /// One Protection scan. Only when the engine offers it and nothing else is going on.
    public func scan() async {
        guard app.hasProtect else { return }
        switch phase {
        case .idle, .results, .done, .failed: break
        default: return
        }
        let phaseBefore = phase
        if check?.isBusy == true {
            phase = .scanning
            guard await waitForCheck() else { phase = phaseBefore; return }
        }
        checkLine = nil
        let before = (result: result, ticked: ticked, kept: kept, outdated: isOutdated)
        finishProgress(); result = nil; ticked = []; kept = []; plan = nil
        keptLine = nil
        results = []; summary = nil; stoppedEarly = false; deletePermanently = false; armedFrom = nil
        let helperBefore = (ids: helperIDs, order: order, notes: rootNotes, results: rootResults, summary: rootSummary)
        helperIDs = []; rootPlan = nil; rootNotes = []; rootResults = []; rootSummary = nil
        phase = .scanning
        scanFinished = false
        isStopping = false
        defer { isStopping = false }
        let began = now()
        do {
            let call = try await client.protectScan()
            scanCallID = call.id
            defer { scanCallID = nil }
            for try await ev in call.events {
                switch ev {
                case .protectProgress(let p):
                    offer(p)
                case .protectScanDone(let d):
                    result = d; isOutdated = false
                    // The list of a check that is still shown is older than this scan now.
                    check?.isOutdated = true
                    scannedAt = now(); lastVerdict = ProtectText.verdict(d)
                    order = d.findings.map(\.id)
                    ticked = Self.harmful(d.findings)
                    // The place alone says which need the helper, so its button shows at once. Its plan has the last word.
                    finishProgress()
                    phase = .results
                    scanFinished = true
                    onThreats?(Self.threatKeys(d.findings))
                    // Only a complete scan covers what real-time protection missed before it began.
                    if d.verdict != "incomplete" { app.monitor?.scanEnded(startedAt: began) }
                    return
                case .error(let e):
                    finishProgress()
                    if e.code == "cancelled" {
                        if let r = before.result {
                            result = r; ticked = before.ticked; kept = before.kept; phase = .results
                            helperIDs = helperBefore.ids; order = helperBefore.order; rootNotes = helperBefore.notes
                            rootResults = helperBefore.results; rootSummary = helperBefore.summary
                        } else {
                            phase = .idle
                        }
                    } else {
                        phase = .failed(Self.message(e))
                    }
                    return
                default: break
                }
            }
            finishProgress()
            phase = .failed(ProtectText.noAnswer)
        } catch {
            finishProgress()
            phase = .failed(Self.describe(error))
        }
    }

    /// The keys of the harmful findings (Malware and Adware, never Suspicious): the finding's key when it has
    /// one, else its hash, else its path.
    static func threatKeys(_ findings: [ProtectFinding]) -> Set<String> {
        Set(findings.filter { $0.group == .malware || $0.group == .adware }.map { f in
            if let k = f.key, !k.isEmpty { return k }
            if let h = f.sha256, !h.isEmpty { return h }
            return f.path
        })
    }

    /// A scan the schedule asks for. It only looks: it never plans and never acts. False when it was put off
    /// (no Protection, something busy, a plan or run open, or the list showing in an open window) or did not
    /// finish, so the next check tries again.
    public func scheduledScan(windowOpen: Bool) async -> Bool {
        guard app.hasProtect, !app.anyBusy else { return false }
        if let check, windowOpen || check.isBusy { return false }
        switch phase {
        case .scanning, .planning, .confirming, .running: return false
        case .results where windowOpen: return false
        default: break
        }
        inBackground = true
        defer { inBackground = false }
        await scan()
        // A cancelled scan puts the earlier list back: that is not this scan's answer.
        return scanFinished && phase == .results
    }

    /// Asks the engine to stop the running scan, or the helper's plan while it is made. The call ends with its
    /// `cancelled` answer.
    public func stop() async {
        guard !isStopping else { return }
        if waitsForCheck { stopsWaiting = true; return }
        let id: String?
        switch phase {
        case .scanning: id = scanCallID
        case .planning: id = rootPlanCallID
        default: id = nil
        }
        guard let id else { return }
        isStopping = true
        try? await client.cancel(id)
    }

    // MARK: Picking

    public func toggle(_ id: String) {
        guard phase == .results, contains(id) else { return }
        if ticked.contains(id) { ticked.remove(id) } else { ticked.insert(id); kept.remove(id) }
    }

    /// Keeps a finding (or stops keeping it). A kept finding is not ticked.
    public func setKeep(_ id: String, _ on: Bool) {
        guard phase == .results, contains(id) else { return }
        if on { kept.insert(id); ticked.remove(id) } else { kept.remove(id) }
    }

    private func contains(_ id: String) -> Bool { result?.findings.contains { $0.id == id } == true }

    /// The findings by group, Malware first, then Adware, then Suspicious. Empty groups are left out. A group this
    /// app does not know comes last, so no finding is hidden.
    public var groups: [(ProtectGroup, [ProtectFinding])] {
        guard let r = result else { return [] }
        return [ProtectGroup.malware, .adware, .suspicious, .unknown].compactMap { g in
            let f = r.findings.filter { $0.group == g }
            return f.isEmpty ? nil : (g, f)
        }
    }

    public var pickedCount: Int { ticked.count }

    /// The engine's code for a finding that a run by the person leaves alone, as far as it is known before the plan: it is
    /// no file, it is outside the home folder, or the last plan said that it needs the helper. The plan has the last word.
    public func leftAlone(_ f: ProtectFinding) -> String? {
        if f.noFile || f.path.isEmpty { return "no-file" }
        if helperIDs.contains(f.id) { return Self.needsHelper }
        if f.path.hasPrefix(app.home.hasSuffix("/") ? app.home : app.home + "/") { return nil }
        return Self.sealed.contains { f.path.hasPrefix($0 + "/") } ? "protected" : Self.needsHelper
    }

    /// The places the engine never acts in, as its own list has them.
    private static let sealed = ["/System", "/usr", "/bin", "/sbin", "/Library/Apple", "/private/var/db", "/cores"]

    /// How many of the picked findings the run acts on.
    public var runCount: Int { result?.findings.filter { ticked.contains($0.id) && leftAlone($0) == nil }.count ?? 0 }

    /// The words of the action button, with the numbers of the run.
    public var actionTitle: String {
        if runCount == 0, kept.isEmpty, !ticked.isEmpty { return ProtectText.review(ticked.count) }
        return ProtectText.action(picked: runCount, kept: kept.count, deletePermanently: deletePermanently)
    }

    public var canAct: Bool { phase == .results && !isOutdated && (!ticked.isEmpty || !kept.isEmpty) }

    // MARK: Plan and run

    /// Set on the page's model alone: a choice on a file real-time protection found has no switch and is always real.
    public var hasDryRunSwitch = false
    /// What the open question says: a dry run or a real one. The run sends this, never the switch.
    public private(set) var planDry = false
    private var dryRunSetting = true
    public var showsDryRunSwitch: Bool { hasDryRunSwitch && app.preferences.developerMode }
    public var canChangeDryRun: Bool { phase == .idle || phase == .results }
    /// True only in developer mode, where it starts on, as in the other modules.
    public var dryRun: Bool {
        get { showsDryRunSwitch && dryRunSetting }
        set { if canChangeDryRun { dryRunSetting = newValue } }
    }

    /// Asks the engine for a plan of the picks and keeps. Nothing changes until `confirm()`.
    public func makePlan() async {
        guard canAct, let r = result else { return }
        phase = .planning
        do {
            let call = try await client.protectPlan(scan: r.scan, picks: ticked.sorted(), keeps: kept.sorted(),
                                                    deletePermanently: deletePermanently)
            for try await ev in call.events {
                switch ev {
                case .protectPlanDone(let p):
                    // A plan with a choice this version does not know is never shown and never run.
                    if p.items.contains(where: { $0.choice == .unknown }) {
                        deletePermanently = false
                        phase = .failed(ProtectText.unknownChoice)
                        return
                    }
                    plan = p
                    planDry = dryRun
                    armedFrom = now()
                    for item in p.items { noteHelper(item.findingID, needs: item.refused == Self.needsHelper) }
                    phase = .confirming
                    return
                case .error(let e):
                    switch e.code {
                    case "unknown-session": phase = .failed(ProtectText.stale)
                    case "cancelled": phase = .results
                    default: phase = .failed(Self.message(e))
                    }
                    return
                default: break
                }
            }
            phase = .failed(EngineText.stopped)
        } catch {
            phase = .failed(Self.describe(error))
        }
    }

    /// The confirmation was closed: back to the list, no plan.
    public func cancelPlan() {
        guard phase == .confirming else { return }
        let wasRoot = rootPlan != nil
        plan = nil; rootPlan = nil; deletePermanently = false
        phase = wasRoot ? rootFrom : .results
    }

    /// Runs the plan the person confirmed, as a dry run when the switch is on. The count is sent only when the plan
    /// deletes for good.
    public func confirm() async {
        guard phase == .confirming, rootPlan == nil, let p = plan else { return }
        guard dryRun == planDry else { cancelPlan(); return }
        phase = .running
        results = []; summary = nil; stoppedEarly = false
        defer { deletePermanently = false }
        do {
            let call = try await client.protectExecute(plan: p.plan, dryRun: planDry,
                                                       confirmedCount: p.deleteCount > 0 ? p.deleteCount : nil)
            for try await ev in call.events {
                switch ev {
                case .protectResult(let r):
                    results.append(r)
                    noteHelper(r.findingID, needs: r.reason == Self.needsHelper)
                case .protectExecuteDone(let d):
                    summary = d
                    // The engine's scan is gone after a run.
                    spendScan(p, dry: d.dryRun)
                    return
                case .error(let e):
                    runFailed(p, Self.isStalePlan(e.code) ? ProtectText.stale : Self.message(e))
                    return
                default: break
                }
            }
            runFailed(p, EngineText.stopped)
        } catch {
            runFailed(p, Self.describe(error))
        }
    }

    /// The engine's scan is gone after a run. The alerts hear what is still on the Mac.
    private func spendScan(_ p: ProtectPlanDoneEvent, dry: Bool) {
        let planned = Set(p.items.map(\.findingID))
        helperIDs = helperIDs.filter { planned.contains($0) && !kept.contains($0) }
        if !dry, let r = result {
            let gone = Set(results.filter { $0.state == "done" }.map(\.findingID))
            onThreats?(Self.threatKeys(r.findings.filter { !gone.contains($0.id) && !kept.contains($0.id) }))
        }
        result = nil; ticked = []; kept = []; plan = nil
        phase = .done
    }

    /// A real run that said what it did before it failed shows that. Anything else is the error alone.
    private func runFailed(_ p: ProtectPlanDoneEvent, _ line: String) {
        guard !planDry, !results.isEmpty else {
            plan = nil
            phase = .failed(line)
            return
        }
        func n(_ state: String) -> Int { results.filter { $0.state == state }.count }
        summary = ProtectExecuteDoneEvent(dryRun: false, done: n("done"), refused: n("refused"), failed: n("failed"))
        stoppedEarly = true
        spendScan(p, dry: false)
    }

    /// The same for a run of the helper.
    private func rootRunFailed(_ line: String) {
        rootPlan = nil
        guard !planDry, !rootResults.isEmpty else {
            phase = .failed(line)
            return
        }
        func n(_ state: String) -> Int { rootResults.filter { $0.state == state }.count }
        rootSummary = ProtectRootExecuteDoneEvent(dryRun: false, done: n("done"), refused: n("refused"), failed: n("failed"))
        stoppedEarly = true
        result = nil; ticked = []; kept = []
        phase = .done
    }

    /// The Overview ran a plan of this scan: the engine's scan is gone, so the list is dropped. The alerts are not
    /// told: the Overview's own run says what happened.
    func scanSpent() {
        switch phase {
        case .results, .idle, .failed: break
        default: return
        }
        result = nil; ticked = []; kept = []; plan = nil
        phase = .idle
    }

    // MARK: Removal with the helper

    public static let needsHelper = "needs-helper"

    /// Adds or takes off one finding from `helperIDs`, keeping the order of the list.
    private func noteHelper(_ id: String, needs: Bool) {
        var set = Set(helperIDs)
        if needs { set.insert(id) } else { set.remove(id) }
        var out = order.filter { set.contains($0) }
        for x in helperIDs + [id] where set.contains(x) && !out.contains(x) { out.append(x) }
        helperIDs = out
    }

    /// True when the helper is ready and the engine takes the helper's requests.
    public var offersHelperRemoval: Bool { helperReady && app.capabilities.contains(protectRootCapability) }

    /// What the helper is asked about: what needs it, but for what the person keeps.
    public var helperPicks: [String] {
        // While the list is there, only what is ticked in it. After a run, only what the run's plan held.
        guard let r = result else { return helperIDs.filter { !kept.contains($0) } }
        return r.findings.filter { ticked.contains($0.id) && !kept.contains($0.id) && leftAlone($0) == Self.needsHelper }
            .map(\.id)
    }

    /// The window offers "Remove with the helper" only when the helper is ready, the engine takes the request,
    /// and some finding needs it.
    public var canRemoveWithHelper: Bool {
        guard !helperPicks.isEmpty, offersHelperRemoval else { return false }
        return phase == .results || phase == .done
    }

    /// Asks the engine for the helper's plan of the findings that need it. Nothing changes until `confirmWithHelper()`.
    public func planWithHelper() async {
        guard canRemoveWithHelper else { return }
        let from = phase
        rootFrom = from
        rootPlan = nil; rootNotes = []
        helperBusy = true
        phase = .planning
        isStopping = false
        defer { helperBusy = false; isStopping = false }
        do {
            let asked = helperPicks
            let call = try await client.protectRootPlan(picks: asked)
            rootPlanCallID = call.id
            defer { rootPlanCallID = nil }
            for try await ev in call.events {
                switch ev {
                case .protectProgress(let p):
                    offer(p)
                case .protectRootPlanDone(let p):
                    finishProgress()
                    if !p.plan.isEmpty && !p.runs.isEmpty {
                        offer(p, asked: asked)
                    } else {
                        rootNotes = p.items
                        phase = from
                    }
                    return
                case .error(let e):
                    finishProgress()
                    switch e.code {
                    case "unknown-session": phase = .failed(ProtectText.stale)
                    case "cancelled": phase = from
                    default: phase = .failed(Self.message(e))
                    }
                    return
                default: break
                }
            }
            finishProgress()
            phase = .failed(EngineText.stopped)
        } catch {
            finishProgress()
            phase = .failed(Self.describe(error))
        }
    }

    /// Shows the helper's question, unless the plan would act on something that was not asked for. A plan runs as a
    /// whole, so such a plan is not shown at all.
    private func offer(_ p: ProtectRootPlanDoneEvent, asked: [String]) {
        guard p.runs.allSatisfy({ asked.contains($0.findingID) }) else {
            phase = .failed(ProtectText.helperOtherItems)
            return
        }
        rootPlan = p
        planDry = dryRun
        phase = .confirming
    }

    /// Runs the helper's plan the person confirmed. A real run, like `confirm()`. The owner check is here, so
    /// that no caller can leave it out: nothing is sent before it passed.
    public func confirmWithHelper() async {
        guard phase == .confirming, !askingOwner, let p = rootPlan else { return }
        guard dryRun == planDry else { cancelPlan(); return }
        askingOwner = true
        ownerLine = nil
        let line = await ownerCheck.confirm(reason: OwnerText.removalOf(p.runs.count)).line
        askingOwner = false
        // The answer is for the plan that was on screen, and only while it still is.
        guard phase == .confirming, rootPlan == p else { return }
        if let line { ownerLine = line; return }
        helperBusy = true
        phase = .running
        defer { helperBusy = false; deletePermanently = false }
        rootResults = []; rootSummary = nil; stoppedEarly = false
        do {
            let call = try await client.protectRootExecute(plan: p.plan, dryRun: planDry)
            for try await ev in call.events {
                switch ev {
                case .protectRootResult(let r):
                    rootResults.append(r)
                    if r.state == "done" { noteHelper(r.findingID, needs: false) }
                case .protectRootExecuteDone(let d):
                    rootSummary = d
                    rootPlan = nil
                    phase = .done
                    return
                case .error(let e):
                    rootRunFailed(Self.isStalePlan(e.code) ? ProtectText.stale : Self.message(e))
                    return
                default: break
                }
            }
            rootRunFailed(EngineText.stopped)
        } catch {
            rootRunFailed(Self.describe(error))
        }
    }

    // MARK: One file real-time protection found

    /// The file of an action on one file. A model of its own holds it, so the person's last scan and its ticks stay.
    @ObservationIgnored private var filePath = ""
    @ObservationIgnored private var fileFinding = ""

    /// Set when an action on one file ended because the listed file is not at its path any more.
    private(set) var lostFile: LostFile?
    /// True when a hash is missing, so nothing here can say that the file is still the listed one.
    public private(set) var sameFileUnknown = false

    private enum FileJudgement {
        case found(ProtectScanDoneEvent, ProtectFinding)
        /// The person's engine cannot read or judge it, or their keep list hides it.
        case unjudged
        /// The listed file is not what stands at the path now.
        case lost(LostFile)
        case failed(String)
    }

    /// `sha256` is the content of the listed file, empty when it is not known.
    private func judge(_ path: String, sha256: String) async -> FileJudgement {
        do {
            let call = try await client.protectFile(path: path)
            for try await ev in call.events {
                switch ev {
                case .protectScanDone(let d):
                    if let f = d.findings.first(where: { $0.path == path && !$0.noFile }) {
                        let now = f.sha256 ?? ""
                        sameFileUnknown = sha256.isEmpty || now.isEmpty
                        if !sameFileUnknown, now.lowercased() != sha256.lowercased() { return .lost(.replaced) }
                        return .found(d, f)
                    }
                    // The request names one file, so a single line is about that file.
                    if d.incomplete.count == 1, d.incomplete[0].hasSuffix(" (gone)") { return .lost(.gone) }
                    return d.incomplete.isEmpty && d.ignored == 0 ? .lost(.noMatch) : .unjudged
                case .error(let e): return .failed(Self.message(e))
                default: break
                }
            }
            return .failed(EngineText.stopped)
        } catch {
            return .failed(Self.describe(error))
        }
    }

    /// Ends an action with a sentence: nothing is left to confirm.
    private func refuseFile(_ sentence: String, lost: LostFile? = nil) {
        lostFile = lost
        plan = nil; rootPlan = nil; deletePermanently = false; helperIDs = []
        phase = .failed(sentence)
    }

    /// Plans one file up to the confirmation. `finding` is the helper's id of it.
    /// `sha256` is the content the person was shown: another file at the path is never planned.
    func act(onFile path: String, finding: String, sha256: String, delete: Bool) async {
        guard phase == .idle else { return }
        filePath = path; fileFinding = finding
        guard app.hasProtect, app.capabilities.contains(protectFileCapability) else {
            refuseFile(ProtectText.fileUnsupported)
            return
        }
        phase = .scanning
        switch await judge(path, sha256: sha256) {
        case .found(let d, let f):
            result = d; order = d.findings.map(\.id); ticked = [f.id]
            phase = .results
            setDeletePermanently(delete)
            await makePlan()
            guard phase == .confirming, let p = plan else { return }
            // Only a plan of exactly this file is shown.
            if p.items.isEmpty || p.items.contains(where: { $0.path != path }) {
                refuseFile(ProtectText.filePlanOtherPath)
            } else if p.items.contains(where: { $0.refused == Self.needsHelper }) {
                plan = nil
                await planFileWithHelper(delete: delete)
            } else if p.items.contains(where: { $0.refused == "changed" }) {
                refuseFile(ProtectText.lost(.changed, path: path), lost: .changed)
            } else if delete && p.items.contains(where: { $0.refused == nil && $0.choice != .deletePermanently }) {
                // A request to delete never turns into a quarantine by itself.
                refuseFile(ProtectText.fileNoDelete)
            }
        case .unjudged: await planFileWithHelper(delete: delete)
        case .lost(let how): refuseFile(ProtectText.lost(how, path: path), lost: how)
        case .failed(let sentence): refuseFile(sentence)
        }
    }

    /// The helper's plan of the one file. It has no permanent delete.
    func planFileWithHelper(delete: Bool) async {
        if delete { refuseFile(ProtectText.fileNoDelete); return }
        guard offersHelperRemoval, app.capabilities.contains(protectRootFileCapability) else {
            refuseFile(ProtectText.fileNeedsHelper)
            return
        }
        helperIDs = []; plan = nil; rootPlan = nil; rootNotes = []
        helperBusy = true
        phase = .planning
        defer { helperBusy = false }
        do {
            let call = try await client.protectRootPlan(finding: fileFinding)
            for try await ev in call.events {
                switch ev {
                case .protectRootPlanDone(let p):
                    // The ids are those of the helper's new check, so only the path says which file this is.
                    if p.items.contains(where: { $0.refused == "not-reached" }) {
                        refuseFile(ProtectText.helperNotReached)
                    } else if p.items.isEmpty || p.items.contains(where: { $0.refused == "changed" }) {
                        refuseFile(ProtectText.lost(.changed, path: filePath), lost: .changed)
                    } else if p.items.contains(where: { $0.path != filePath }) {
                        refuseFile(ProtectText.filePlanOtherPath)
                    } else if p.plan.isEmpty || p.runs.isEmpty {
                        refuseFile(ProtectText.reason(p.items.first?.refused ?? ""))
                    } else {
                        rootPlan = p; rootFrom = .idle
                        planDry = dryRun
                        phase = .confirming
                    }
                    return
                case .error(let e):
                    refuseFile(Self.message(e))
                    return
                default: break
                }
            }
            refuseFile(EngineText.stopped)
        } catch {
            refuseFile(Self.describe(error))
        }
    }

    /// Puts one file on the person's keep list, as the Keep choice of a plan does. True when it is on the list.
    /// Another file than the one shown does not come on the list.
    func keepOnly(file path: String, sha256: String) async -> Bool {
        guard phase == .idle, app.hasProtect, app.capabilities.contains(protectFileCapability) else { return false }
        phase = .scanning
        guard case .found(let d, let f) = await judge(path, sha256: sha256) else { phase = .idle; return false }
        result = d; order = d.findings.map(\.id); kept = [f.id]
        phase = .results
        await makePlan()
        guard phase == .confirming, let p = plan, !p.items.isEmpty,
              p.items.allSatisfy({ $0.path == path && $0.choice == .keep && $0.refused == nil }) else { return false }
        await confirm()
        return phase == .done && summary?.refused == 0 && summary?.failed == 0
    }

    // MARK: Keep list

    public func loadKeepList() async {
        await keepCall { try await self.client.protectKeepList() }
    }

    public func removeKeep(_ entry: ProtectKeepEntry) async {
        keptLine = nil
        await keepCall { try await self.client.protectKeepRemove(entry) }
        if keepFailure == nil, !keepList.contains(entry) { keptLine = ProtectText.stoppedKeeping }
    }

    private func keepCall(_ request: () async throws -> EngineCall) async {
        guard app.hasProtect else { return }
        keepFailure = nil
        do {
            let call = try await request()
            for try await ev in call.events {
                switch ev {
                case .protectIgnoreDone(let d):
                    keepList = d.entries
                    return
                case .error(let e):
                    keepFailure = Self.message(e)
                    return
                default: break
                }
            }
            keepFailure = EngineText.stopped
        } catch {
            keepFailure = Self.describe(error)
        }
    }

    // MARK: Messages

    /// The engine's codes for a plan that expired, was used already, or is not known (any more).
    static func isStalePlan(_ code: String) -> Bool {
        ["unknown-session", "unknown-plan", "plan-expired", "plan-used"].contains(code)
    }

    private static func message(_ e: ErrorEvent) -> String {
        e.message.isEmpty ? ProtectText.reason(e.code) : DisplayText.safe(e.message)
    }

    private static func describe(_ error: Error) -> String {
        if let e = error as? EngineError {
            switch e {
            case .engine(_, let m): return DisplayText.safe(m)
            case .engineExited: return EngineText.stopped
            default: break
            }
        }
        return EngineText.helperUnreachable
    }
}
