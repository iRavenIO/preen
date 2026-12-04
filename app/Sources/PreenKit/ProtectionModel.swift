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

    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private var scanCallID: String?
    /// True when the last scan ended with the engine's answer (not cancelled, not failed).
    @ObservationIgnored private var scanFinished = false

    public init(app: AppModel, client: any EngineService) {
        self.app = app; self.client = client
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
        progress = nil; result = nil; ticked = []; kept = []; plan = nil
        results = []; summary = nil; deletePermanently = false
        phase = .scanning
        scanFinished = false
        do {
            let call = try await client.protectScan()
            scanCallID = call.id
            defer { scanCallID = nil }
            for try await ev in call.events {
                switch ev {
                case .protectProgress(let p):
                    progress = p
                case .protectScanDone(let d):
                    result = d
                    ticked = Set(d.findings.filter { $0.group == .malware || $0.group == .adware }.map(\.id))
                    progress = nil
                    phase = .results
                    scanFinished = true
                    onThreats?(Self.threatKeys(d.findings))
                    return
                case .error(let e):
                    progress = nil
                    if e.code == "cancelled" {
                        if let r = before.result {
                            result = r; ticked = before.ticked; kept = before.kept; phase = .results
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
            progress = nil
            phase = .failed(EngineText.stopped)
        } catch {
            progress = nil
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
        await scan()
        // A cancelled scan puts the earlier list back: that is not this scan's answer.
        return scanFinished && phase == .results
    }

    /// Asks the engine to stop the running scan. The scan ends with its `cancelled` answer.
    public func stop() async {
        guard phase == .scanning, let id = scanCallID else { return }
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
        plan = nil
        phase = .results
    }

    /// Runs the plan the person confirmed. A real run: the count is sent only when the plan deletes for good.
    public func confirm() async {
        guard phase == .confirming, let p = plan else { return }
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
