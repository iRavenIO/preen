import Foundation
import Observation

// The Overview's Protection group (design 2026-12-03, section 6, step 2e): the threats of a Protection scan,
// ticked like the other safe groups, planned with the choice Quarantine and run after the Overview's own plan.

/// The threat plan the Overview's confirmation names. Made only from the engine's answer.
public struct OverviewThreatPlan: Equatable, Sendable {
    /// The engine's plan id. Empty when the plan could not be made.
    public var plan: String
    public var expiresIn: Int
    /// The items the plan accepted: each goes to Preen's quarantine.
    public var items: [ProtectPlanItem]
    /// The items the plan refused, each with its line.
    public var left: [ProtectPlanItem]
    /// Why no plan was made.
    public var failure: String?
    public var count: Int { items.count }
    public var bytes: Int64 { items.reduce(0) { $0 + $1.size } }

    public init(plan: String = "", expiresIn: Int = 0, items: [ProtectPlanItem] = [], left: [ProtectPlanItem] = [],
                failure: String? = nil) {
        self.plan = plan; self.expiresIn = expiresIn; self.items = items; self.left = left; self.failure = failure
    }
}

/// What the threat part of an Overview run came to.
public struct OverviewThreatReport: Equatable, Sendable {
    public var dryRun = false
    public var results: [ProtectResultEvent] = []
    /// Refused at plan time.
    public var left: [ProtectPlanItem] = []
    public var done = 0, refused = 0, failed = 0
    public var bytes: Int64 = 0
    /// Set when the threat part did not run, or did not finish, with the reason line.
    public var notRun: String?

    public init(dryRun: Bool = false, results: [ProtectResultEvent] = [], left: [ProtectPlanItem] = [], done: Int = 0,
                refused: Int = 0, failed: Int = 0, bytes: Int64 = 0, notRun: String? = nil) {
        self.dryRun = dryRun; self.results = results; self.left = left; self.done = done; self.refused = refused
        self.failed = failed; self.bytes = bytes; self.notRun = notRun
    }
}

@MainActor
@Observable
public final class OverviewThreats {
    public enum Phase: Equatable, Sendable { case none, scanning, found, failed(String) }

    public private(set) var phase: Phase = .none
    /// The findings of the last finished scan.
    public private(set) var findings: [ProtectFinding] = []
    public private(set) var ticked: Set<String> = []
    /// The engine's scan id of the findings shown. A plan is made only for this scan.
    @ObservationIgnored private(set) var scanID: String?

    @ObservationIgnored private let protection: ProtectionModel
    @ObservationIgnored private let client: any EngineService
    /// True once Stop or Skip was pressed for the scan that runs: it ends with no findings.
    @ObservationIgnored private var stopRequested = false
    /// True while the scan is this card's own, not one Protection was already running.
    @ObservationIgnored private var ownsScan = false

    init(protection: ProtectionModel, client: any EngineService) {
        self.protection = protection; self.client = client
    }

    static let wrongPlan = "Preen's helper answered with a plan this window did not ask for. The threats were left alone."
    static let stalePlan = "The threats were scanned again elsewhere. Scan again to clean them."
    static let noPlan = "The plan for the threats could not be made. Nothing was changed."
    static let wrongRun = "Preen's helper answered for another kind of run. Check the Protection screen."
    static let notHandled = "The threats could not be handled. Open Protection to see what is left."

    // MARK: Scan

    /// One Protection scan through the shared model, so the Protection screen and the alert stay current.
    func scan() async {
        phase = .scanning
        findings = []; ticked = []; scanID = nil
        stopRequested = false
        if protection.phase == .scanning {
            // Protection is already scanning: wait for that scan and take its result.
            while protection.phase == .scanning && !Task.isCancelled && !stopRequested {
                try? await Task.sleep(for: .milliseconds(50))
            }
        } else {
            ownsScan = true
            await protection.scan()
            ownsScan = false
        }
        if stopRequested {
            // Stopped: an earlier list that Protection put back is not this scan's answer.
            stopRequested = false
            findings = []; ticked = []; scanID = nil
            phase = .none
            return
        }
        switch protection.phase {
        case .results:
            findings = protection.result?.findings ?? []
            scanID = protection.result?.scan
            ticked = Set(findings.filter(canPick).map(\.id))
            phase = .found
        case .failed(let m):
            phase = .failed(m)
        default:
            // Protection busy with its own plan or run, the scan stopped, or no Protection at all.
            findings = []; ticked = []
            phase = .none
        }
    }

    func reset() {
        phase = .none; findings = []; ticked = []; scanID = nil
    }

    /// Stops the scan that runs. A scan Protection was already running for the person is left to run; this card
    /// only stops waiting for it.
    func stop() async {
        guard phase == .scanning, !stopRequested else { return }
        stopRequested = true
        if ownsScan { await protection.stop() }
    }

    /// The progress of the scan that runs, as text: a change means the scan is moving.
    var progressMark: String {
        guard let p = protection.progress else { return "" }
        return "\(p.files)/\(p.read)/\(p.bytes)/\(p.findings)/\(p.place)"
    }

    // MARK: Picking

    public func canPick(_ f: ProtectFinding) -> Bool { f.group == .malware || f.group == .adware }

    public func toggle(_ id: String) {
        guard phase == .found, let f = findings.first(where: { $0.id == id }), canPick(f) else { return }
        if ticked.contains(id) { ticked.remove(id) } else { ticked.insert(id) }
    }

    /// The ticked findings, in list order. Empty unless a scan was found.
    public var picks: [ProtectFinding] {
        guard phase == .found else { return [] }
        return findings.filter { ticked.contains($0.id) }
    }

    public var pickedBytes: Int64 { picks.reduce(0) { $0 + $1.size } }

    // MARK: Plan and run

    /// Asks the engine for a quarantine plan of the picks. Nil when nothing is picked.
    func plan() async -> OverviewThreatPlan? {
        let picked = picks
        guard !picked.isEmpty else { return nil }
        // Protection scanned again since the list was shown: the picks may not match its scan.
        guard let scan = protection.result?.scan, scan == scanID else { return OverviewThreatPlan(failure: Self.stalePlan) }
        let asked = Set(picked.map(\.id))
        do {
            let call = try await client.protectPlan(scan: scan, picks: asked.sorted(), keeps: [], deletePermanently: false)
            for try await ev in call.events {
                switch ev {
                case .protectPlanDone(let p):
                    if p.deletePermanently || p.deleteCount > 0
                        || p.items.contains(where: { $0.choice != .quarantine || !asked.contains($0.findingID) }) {
                        return OverviewThreatPlan(failure: Self.wrongPlan)
                    }
                    let items = p.items.filter { $0.refused == nil }
                    let left = p.items.filter { $0.refused != nil }
                    return OverviewThreatPlan(plan: items.isEmpty ? "" : p.plan, expiresIn: p.expiresIn, items: items, left: left)
                case .error(let e):
                    return OverviewThreatPlan(failure: e.code == "unknown-session" ? Self.stalePlan : Self.noPlan)
                default: break
                }
            }
            return OverviewThreatPlan(failure: Self.noPlan)
        } catch {
            return OverviewThreatPlan(failure: Self.noPlan)
        }
    }

    /// Runs a threat plan. A real run that reached its end spends the engine's scan: the lists are dropped.
    /// `started` gets the id of the protect execute call, so Stop can cancel it.
    func run(_ p: OverviewThreatPlan, dry: Bool, started: (String) async -> Void = { _ in }) async -> OverviewThreatReport {
        var report = OverviewThreatReport(dryRun: dry, left: p.left)
        guard !p.plan.isEmpty, !p.items.isEmpty else {
            report.notRun = p.failure
            return report
        }
        do {
            let call = try await client.protectExecute(plan: p.plan, dryRun: dry, confirmedCount: nil)
            await started(call.id)
            for try await ev in call.events {
                switch ev {
                case .protectResult(let r):
                    report.results.append(r)
                case .protectExecuteDone(let d):
                    if d.dryRun != dry {
                        report.notRun = Self.wrongRun
                        return report
                    }
                    report.dryRun = d.dryRun
                    report.done = d.done; report.refused = d.refused; report.failed = d.failed; report.bytes = d.bytes
                    if !dry {
                        protection.scanSpent()
                        reset()
                    }
                    return report
                case .error:
                    report.notRun = Self.notHandled
                    return report
                default: break
                }
            }
            report.notRun = Self.notHandled
        } catch {
            report.notRun = Self.notHandled
        }
        return report
    }
}
