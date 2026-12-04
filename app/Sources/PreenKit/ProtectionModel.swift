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
    public var deletePermanently = false
    public private(set) var plan: ProtectPlanDoneEvent?
    public private(set) var results: [ProtectResultEvent] = []
    public private(set) var summary: ProtectExecuteDoneEvent?
    public private(set) var keepList: [ProtectKeepEntry] = []
    /// A quiet line when the keep list could not be read or changed.
    public private(set) var keepFailure: String?
    /// Told the keys of the harmful items after each finished scan, and an empty set after a clean run.
    /// The app hands them to the alerts. A cancelled or failed scan tells nothing.
    @ObservationIgnored public var onThreats: (@MainActor (Set<String>) -> Void)?

    // MARK: Removal with the helper
    /// True when Preen's helper is installed and answers. Set by the window's model.
    public internal(set) var helperReady = false
    /// The findings whose last plan item or last run result said they need the helper, in the order of the list.
    public private(set) var helperIDs: [String] = []
    /// The helper's plan the person is asked to confirm. When set, the confirmation is the helper's, not the person's.
    public private(set) var rootPlan: ProtectRootPlanDoneEvent?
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

    /// True after Stop was pressed, until the scan has ended.
    public private(set) var isStopping = false
    /// When the last finished scan ended, and its verdict line. Kept when the list is gone, for the start page.
    public private(set) var scannedAt: Date?
    public private(set) var lastVerdict: String?

    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private var scanCallID: String?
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

    public init(app: AppModel, client: any EngineService, now: @escaping @Sendable () -> Date = { Date() },
                ticker: any MemoryTicker = SystemTicker()) {
        self.app = app; self.client = client; self.now = now; self.ticker = ticker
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
        let before = (result: result, ticked: ticked, kept: kept)
        finishProgress(); result = nil; ticked = []; kept = []; plan = nil
        results = []; summary = nil; deletePermanently = false
        let helperBefore = (ids: helperIDs, order: order, notes: rootNotes, results: rootResults, summary: rootSummary)
        helperIDs = []; rootPlan = nil; rootNotes = []; rootResults = []; rootSummary = nil
        phase = .scanning
        scanFinished = false
        isStopping = false
        defer { isStopping = false }
        do {
            let call = try await client.protectScan()
            scanCallID = call.id
            defer { scanCallID = nil }
            for try await ev in call.events {
                switch ev {
                case .protectProgress(let p):
                    offer(p)
                case .protectScanDone(let d):
                    result = d
                    scannedAt = now(); lastVerdict = ProtectText.verdict(d)
                    order = d.findings.map(\.id)
                    ticked = Set(d.findings.filter { $0.group == .malware || $0.group == .adware }.map(\.id))
                    finishProgress()
                    phase = .results
                    scanFinished = true
                    onThreats?(Self.threatKeys(d.findings))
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
            phase = .failed(EngineText.stopped)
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

    /// Asks the engine to stop the running scan. The scan ends with its `cancelled` answer.
    public func stop() async {
        guard phase == .scanning, !isStopping, let id = scanCallID else { return }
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

    public var canAct: Bool { phase == .results && (!ticked.isEmpty || !kept.isEmpty) }

    // MARK: Plan and run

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
                    plan = p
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
        plan = nil; rootPlan = nil
        phase = wasRoot ? rootFrom : .results
    }

    /// Runs the plan the person confirmed. A real run: the count is sent only when the plan deletes for good.
    public func confirm() async {
        guard phase == .confirming, rootPlan == nil, let p = plan else { return }
        phase = .running
        results = []; summary = nil
        defer { deletePermanently = false }
        do {
            let call = try await client.protectExecute(plan: p.plan, dryRun: false,
                                                       confirmedCount: p.deleteCount > 0 ? p.deleteCount : nil)
            for try await ev in call.events {
                switch ev {
                case .protectResult(let r):
                    results.append(r)
                    noteHelper(r.findingID, needs: r.reason == Self.needsHelper)
                case .protectExecuteDone(let d):
                    summary = d
                    // The engine's scan is gone after a run.
                    result = nil; ticked = []; kept = []; plan = nil
                    phase = .done
                    if d.refused == 0 && d.failed == 0 { onThreats?([]) }
                    return
                case .error(let e):
                    plan = nil
                    phase = .failed(Self.message(e))
                    return
                default: break
                }
            }
            plan = nil
            phase = .failed(EngineText.stopped)
        } catch {
            plan = nil
            phase = .failed(Self.describe(error))
        }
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

    static let needsHelper = "needs-helper"

    /// Adds or takes off one finding from `helperIDs`, keeping the order of the list.
    private func noteHelper(_ id: String, needs: Bool) {
        var set = Set(helperIDs)
        if needs { set.insert(id) } else { set.remove(id) }
        var out = order.filter { set.contains($0) }
        for x in helperIDs + [id] where set.contains(x) && !out.contains(x) { out.append(x) }
        helperIDs = out
    }

    /// The window offers "Remove with the helper" only when the helper is ready, the engine takes the request,
    /// and some finding needs it.
    /// True when the helper is ready and the engine takes the helper's requests.
    public var offersHelperRemoval: Bool { helperReady && app.capabilities.contains(protectRootCapability) }

    public var canRemoveWithHelper: Bool {
        guard !helperIDs.isEmpty, offersHelperRemoval else { return false }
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
        defer { helperBusy = false }
        do {
            let call = try await client.protectRootPlan(picks: helperIDs)
            for try await ev in call.events {
                switch ev {
                case .protectProgress(let p):
                    offer(p)
                case .protectRootPlanDone(let p):
                    finishProgress()
                    if !p.plan.isEmpty && !p.runs.isEmpty {
                        rootPlan = p
                        phase = .confirming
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

    /// Runs the helper's plan the person confirmed. A real run, like `confirm()`.
    public func confirmWithHelper() async {
        guard phase == .confirming, let p = rootPlan else { return }
        helperBusy = true
        phase = .running
        defer { helperBusy = false }
        rootResults = []; rootSummary = nil
        do {
            let call = try await client.protectRootExecute(plan: p.plan, dryRun: false)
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
                    rootPlan = nil
                    phase = .failed(Self.message(e))
                    return
                default: break
                }
            }
            rootPlan = nil
            phase = .failed(EngineText.stopped)
        } catch {
            rootPlan = nil
            phase = .failed(Self.describe(error))
        }
    }

    // MARK: Keep list

    public func loadKeepList() async {
        await keepCall { try await self.client.protectKeepList() }
    }

    public func removeKeep(_ entry: ProtectKeepEntry) async {
        await keepCall { try await self.client.protectKeepRemove(entry) }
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

    private static func message(_ e: ErrorEvent) -> String {
        e.message.isEmpty ? ProtectText.reason(e.code) : DisplayText.safe(e.message)
    }

    private static func describe(_ error: Error) -> String {
        if let e = error as? EngineError {
            switch e {
            case .engine(_, let m): return DisplayText.safe(m)
            case .engineExited: return EngineText.stopped
            default: return DisplayText.safe("\(e)")
            }
        }
        return DisplayText.safe(error.localizedDescription)
    }
}
