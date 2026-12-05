import Foundation
import Testing
@testable import PreenKit

// The Overview's Protection group: the threats are ticked like the other safe groups, planned with Quarantine and run
// after the Overview's own plan, under one confirmation.

@MainActor private var threatKeep: [AppModel] = []

private let tMal = ProtectFinding(id: "f1", path: "/Users/t/Library/x/evil", size: 2_000, sha256: "aa", group: .malware,
                                  family: "Evil")
private let tAd = ProtectFinding(id: "f2", path: "/Users/t/Library/y/ad", size: 500, group: .adware, family: "Pushy")
private let tSus = ProtectFinding(id: "f3", path: "/Users/t/z/sus", size: 10, group: .suspicious)

private func tScanDone(_ findings: [ProtectFinding] = [tMal, tAd, tSus]) -> Step {
    .event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: findings.isEmpty ? "clean" : "found",
                                                 findings: findings)))
}

private func tItem(_ f: ProtectFinding, refused: String? = nil, choice: ProtectChoice = .quarantine) -> ProtectPlanItem {
    ProtectPlanItem(findingID: f.id, path: f.path, group: f.group, family: f.family, choice: choice, refused: refused,
                    size: f.size)
}

private func tPlanDone(_ items: [ProtectPlanItem] = [tItem(tMal), tItem(tAd)], delete: Bool = false,
                       deleteCount: Int = 0) -> Step {
    .event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "tp1", expiresIn: 600, deletePermanently: delete,
                                                 deleteCount: deleteCount, deleteSize: 0, items: items)))
}

private func tRun(dry: Bool = false, done: Int = 2, failed: Int = 0) -> [Step] {
    [.event(.protectResult(ProtectResultEvent(requestID: "x", findingID: "f1", state: dry ? "would" : "done", line: "Moved"))),
     .event(.protectExecuteDone(ProtectExecuteDoneEvent(requestID: "x", dryRun: dry, done: done, failed: failed,
                                                        bytes: 2_500)))]
}

/// An app with the Overview and Protection, its Overview scan finished with the threats found.
@MainActor
private func tApp(_ e: ScriptedEngine, clock: Clock = Clock(), dev: Bool = false,
                  scan: Step = tScanDone(), scanOverview: Bool = true) async throws -> (AppModel, OverviewModel) {
    let rec = try ovRecording("storage-only")
    e.helloResult = .success(try #require(rec.hello))
    ovScript(e, rec)
    e.script("protect_scan", [scan])
    let a = AppModel(client: e, now: { clock.date },
                     preferences: dev ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore()))
    await a.start()
    threatKeep.append(a)
    let m = try #require(a.overview)
    m.ownerCheck = FakeOwnerCheck(.approved)
    if scanOverview { await m.scan() }
    return (a, m)
}

@MainActor
private func tCleanReal(_ m: OverviewModel, _ clock: Clock) async {
    await m.clean()
    clock.advance(1)
    m.refreshArming()
    await m.confirmPlan()
}

/// Unticks the storage items and the startup rows, so only the threats are picked.
@MainActor
private func onlyThreats(_ m: OverviewModel) {
    m.toggleReady()
    for r in m.tickedRows { m.toggleStartupRow(r.id) }
    #expect(m.selection.selected.isEmpty && m.tickedRows.isEmpty)
}

private func sentOverviewExecute(_ e: ScriptedEngine) -> Bool {
    e.requests.contains { if case .overviewExecute = $0 { true } else { false } }
}

private func sentProtectExecute(_ e: ScriptedEngine) -> Bool {
    e.requests.contains { if case .protectExecute = $0 { true } else { false } }
}

/// Presses Yes and returns the running confirm, so the test can press Stop while it runs.
@MainActor
private func tStartReal(_ m: OverviewModel, _ clock: Clock) async -> Task<Void, Never> {
    await m.clean()
    clock.advance(1)
    m.refreshArming()
    return Task { await m.confirmPlan() }
}

private func kinds(_ e: ScriptedEngine) -> [String] {
    e.requests.compactMap {
        switch $0 {
        case .overviewPlan: "overviewPlan"
        case .overviewExecute: "overviewExecute"
        case .protectPlan: "protectPlan"
        case .protectExecute: "protectExecute"
        default: nil
        }
    }
}

private func protectRuns(_ e: ScriptedEngine) -> [(String, Bool, Int?)] {
    e.requests.compactMap { if case .protectExecute(let p, let d, let c) = $0 { (p, d, c) } else { nil } }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewThreatsTests {
    @Test func scanTicksMalwareAndAdwareNotSuspicious() async throws {
        let (_, m) = try await tApp(ScriptedEngine())
        let t = try #require(m.threats)
        #expect(t.phase == .found)
        #expect(t.findings.map(\.id) == ["f1", "f2", "f3"])
        #expect(t.ticked == ["f1", "f2"])
        t.toggle("f3")
        #expect(t.ticked == ["f1", "f2"])
        #expect(t.pickedBytes == 2_500)
        #expect(m.cards.contains { $0.kind == .threats })
    }

    @Test func protectionBusyLeavesNoThreats() async throws {
        // A scan that ends without an answer leaves Protection without results: nothing is picked.
        let e = ScriptedEngine()
        let (_, m) = try await tApp(e, scan: .event(.error(ErrorEvent(requestID: "x", code: "busy", message: "busy"))))
        let t = try #require(m.threats)
        #expect(t.picks.isEmpty && m.threatCount == 0)
        if case .found = t.phase { Issue.record("a failed scan shows findings") }
    }

    @Test func planRefusesADeleteAnswer() async throws {
        let e = ScriptedEngine()
        let (_, m) = try await tApp(e)
        e.script("protect_plan", [tPlanDone([tItem(tMal, choice: .deletePermanently)], delete: true, deleteCount: 1)])
        let p = try #require(await m.threats?.plan())
        #expect(p.failure == OverviewThreats.wrongPlan && p.plan.isEmpty && p.items.isEmpty)
    }

    @Test func planRefusesAnItemThatWasNotPicked() async throws {
        let e = ScriptedEngine()
        let (_, m) = try await tApp(e)
        e.script("protect_plan", [tPlanDone([tItem(tMal), tItem(tSus)])])
        let p = try #require(await m.threats?.plan())
        #expect(p.failure == OverviewThreats.wrongPlan && p.items.isEmpty)
    }

    @Test func staleScanSaysScanAgain() async throws {
        let e = ScriptedEngine()
        let (_, m) = try await tApp(e)
        e.script("protect_plan", [.event(.error(ErrorEvent(requestID: "x", code: "unknown-session", message: "gone")))])
        let p = try #require(await m.threats?.plan())
        #expect(p.failure == OverviewThreats.stalePlan)
    }

    @Test func cleanWithStorageAndThreatsMakesTwoPlansAndRunsOverviewFirst() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (_, m) = try await tApp(e, clock: clock)
        e.script("protect_plan", [tPlanDone()])
        e.script("protect_execute", tRun())
        await tCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(kinds(e) == ["overviewPlan", "protectPlan", "overviewExecute", "protectExecute"])
        let runs = protectRuns(e)
        #expect(runs.count == 1 && runs.first?.0 == "tp1" && runs.first?.1 == false && runs.first?.2 == nil)
        #expect(r.threats?.done == 2)
    }

    @Test func threatsOnlyCleanSendsNoOverviewPlan() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (_, m) = try await tApp(e, clock: clock)
        onlyThreats(m)
        e.script("protect_plan", [tPlanDone()])
        e.script("protect_execute", tRun())
        await tCleanReal(m, clock)
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(kinds(e) == ["protectPlan", "protectExecute"])
    }

    @Test func confirmationNamesThreatsWithCountAndSize() async throws {
        let e = ScriptedEngine()
        let (_, m) = try await tApp(e)
        onlyThreats(m)
        e.script("protect_plan", [tPlanDone()])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        let t = try #require(c.threats)
        #expect(t.count == 2 && t.bytes == 2_500)
        #expect(c.runCount == 2)
        let parts = OverviewText.confirmParts(c)
        #expect(parts.threats.count == 3)
        #expect(parts.threats.contains { $0.contains("evil") && $0.contains("Evil") })
        #expect(parts.threats.contains { $0.contains("ad") && $0.contains("Pushy") })
        #expect(!parts.threats.contains { $0.contains("sus") })
    }

    @Test func cancelledRunLeavesThreatsUntouched() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (a, m) = try await tApp(e, clock: clock)
        e.script("protect_plan", [tPlanDone()])
        e.script("execute", [.event(.error(ErrorEvent(requestID: "x", code: "cancelled", message: "cancelled")))])
        await tCleanReal(m, clock)
        #expect(!kinds(e).contains("protectExecute"))
        #expect(a.protection?.result?.findings.count == 3)
    }

    @Test func dryRunSendsDryRunAndKeepsTheFindings() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (a, m) = try await tApp(e, clock: clock, dev: true)
        #expect(m.dryRun)
        onlyThreats(m)
        e.script("protect_plan", [tPlanDone()])
        e.script("protect_execute", tRun(dry: true))
        await tCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(protectRuns(e).first?.1 == true)
        #expect(r.threats?.dryRun == true && r.threats?.notRun == nil)
        #expect(a.protection?.result?.findings.count == 3)
    }

    @Test func realRunClearsTheProtectionList() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (a, m) = try await tApp(e, clock: clock)
        onlyThreats(m)
        e.script("protect_plan", [tPlanDone()])
        e.script("protect_execute", tRun())
        await tCleanReal(m, clock)
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        let p = try #require(a.protection)
        #expect(p.result == nil && p.phase == .idle)
        #expect(m.threats?.phase == OverviewThreats.Phase.none)
    }

    @Test func reportCountsFailedThreats() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (_, m) = try await tApp(e, clock: clock)
        onlyThreats(m)
        e.script("protect_plan", [tPlanDone()])
        e.script("protect_execute", tRun(done: 1, failed: 1))
        await tCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.threats?.failed == 1)
        #expect(r.failedCount >= 1 && r.problemCount >= 1 && r.costsSomething)
    }

    @Test func mainButtonAndSelectionLineNameThreats() async throws {
        let (_, m) = try await tApp(ScriptedEngine())
        #expect(m.threatCount == 2)
        #expect(m.mainButtonLabel.contains("Quarantine 2 Threats"))
        #expect(m.selectionLine.contains("2 threats"))
        onlyThreats(m)
        #expect(m.mainButtonLabel == "Quarantine 2 Threats")
        #expect(OverviewText.mainButton(storageCount: 0, storageBytes: 0, startupRows: 0, threats: 1, dryRun: false)
                == "Quarantine 1 Threat")
    }

    @Test func testStopBeforeThreatRunLeavesThreats() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (a, m) = try await tApp(e, clock: clock)
        let rec = try ovRecording("storage-only")
        e.script("protect_plan", [tPlanDone()])
        e.script("protect_execute", tRun())
        e.script("execute", [.hold])
        e.onCancel = rec.events["4"] ?? []
        let run = await tStartReal(m, clock)
        await waitUntil("the Overview's execute is sent") { sentOverviewExecute(e) }
        await m.cancel()
        await run.value
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!sentProtectExecute(e))
        #expect(r.threats?.notRun == OverviewText.threatsStopped)
        #expect(a.protection?.result?.findings.count == 3)
    }

    @Test func testStopDuringThreatRunCancelsTheCall() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (a, m) = try await tApp(e, clock: clock)
        onlyThreats(m)
        e.script("protect_plan", [tPlanDone()])
        e.script("protect_execute", [.hold])
        e.onCancel = [.error(ErrorEvent(requestID: "x", code: "cancelled", message: "cancelled"))]
        let run = await tStartReal(m, clock)
        await waitUntil("the threat run is sent") { sentProtectExecute(e) }
        await m.cancel()
        await run.value
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(e.requests.contains { if case .cancel = $0 { true } else { false } })
        #expect(r.threats?.notRun == OverviewText.threatsStopped)
        #expect(a.protection?.result?.findings.count == 3)
    }

    @Test func testInterruptedRunReportsThreatsUntouched() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (_, m) = try await tApp(e, clock: clock)
        let rec = try ovRecording("storage-only")
        e.script("protect_plan", [tPlanDone()])
        e.script("execute", rec.steps("4").dropLast())
        await tCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.interrupted != nil)
        #expect(r.threats?.notRun == OverviewText.threatsStopped && r.threats?.left.isEmpty == true)
        #expect(!sentProtectExecute(e))
    }

    @Test func testThreatsNotRunIsQuiet() async throws {
        let e = ScriptedEngine()
        let clock = Clock()
        let (_, m) = try await tApp(e, clock: clock)
        onlyThreats(m)
        e.script("protect_plan", [.event(.error(ErrorEvent(requestID: "x", code: "boom", message: "boom")))])
        await tCleanReal(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.threats?.notRun == OverviewThreats.noPlan)
        #expect(!r.costsSomething)
        #expect(!sentProtectExecute(e))
        let quiet = OverviewReport(storage: r.storage, threats: OverviewThreatReport(notRun: OverviewText.threatsStopped))
        #expect(!quiet.costsSomething && quiet.problemCount == r.storage.problemCount)
        let failed = OverviewReport(storage: r.storage, threats: OverviewThreatReport(done: 1, failed: 1))
        #expect(failed.costsSomething)
    }

    @Test func testPlanRefusedWhenProtectionRescanned() async throws {
        let e = ScriptedEngine()
        let (a, m) = try await tApp(e)
        e.script("protect_scan", [.event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p2", verdict: "found",
                                                                              findings: [tMal, tAd, tSus])))])
        await a.protection?.scan()
        #expect(a.protection?.result?.scan == "p2")
        let p = try #require(await m.threats?.plan())
        #expect(p.failure == OverviewThreats.stalePlan && p.plan.isEmpty)
        #expect(!e.requests.contains { if case .protectPlan = $0 { true } else { false } })
    }

    @Test func protectionAlreadyScanningIsTakenNotScannedAgain() async throws {
        let e = ScriptedEngine()
        let (a, m) = try await tApp(e, scan: .hold, scanOverview: false)
        let p = try #require(a.protection)
        let first = Task { await p.scan() }
        await waitUntil("Protection scans") { p.phase == .scanning }
        let ov = Task { await m.scan() }
        await waitUntil("the card checks") { m.threats?.phase == .scanning }
        e.push(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: "found", findings: [tMal, tAd, tSus])))
        e.finishHeld()
        await first.value
        await ov.value
        #expect(m.threats?.phase == .found && m.threats?.findings.count == 3)
        #expect(e.requests.filter { $0 == .protectScan }.count == 1)
    }

    @Test func testOverviewScanRowsIncludeMalwareAndLargeFiles() async throws {
        let e = ScriptedEngine()
        let (a, m) = try await tApp(e, scan: .hold, scanOverview: false)
        let ov = Task { await m.scan() }
        await waitUntil("Malware runs") { m.threats?.phase == .scanning }
        let engine = m.steps.map(\.id)
        var rows = m.scanRows
        let extra = (a.files != nil) ? ["protection", "files"] : ["protection"]
        #expect(rows.map(\.id) == engine + extra, "the window's steps come after the engine's")
        #expect(rows.map(\.index) == Array(1...rows.count))
        let mal = try #require(rows.first { $0.id == "protection" })
        #expect(mal.state == .running && mal.windowStep && mal.canSkip, "a running window step is skipped with its own stop")
        #expect(m.line(for: mal) == "Looking")
        if let files = rows.first(where: { $0.id == "files" }) {
            #expect(files.state == .waiting && m.line(for: files) == "Waiting")
        }
        e.push(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: "found", findings: [tMal, tAd, tSus])))
        e.finishHeld()
        await ov.value
        rows = m.scanRows
        let done = try #require(rows.first { $0.id == "protection" })
        #expect(done.state == .done && m.line(for: done) == "Found 3 threats")
        if let files = rows.first(where: { $0.id == "files" }) { #expect(files.state.isEnded) }
        #expect(rows.filter { $0.state.isEnded }.count == rows.count, "every step counts as finished")
        // A new scan: the window's rows wait again, whatever the last scan left.
        e.script("protect_scan", [.hold])
        let again = Task { await m.scan() }
        await waitUntil("the new scan") { m.state == .scanning || m.threats?.phase == .scanning }
        // The scan stays on screen while Malware runs: the row waits until then, and runs, never "done" from before.
        let st = m.scanRows.first { $0.id == "protection" }?.state
        if m.threats?.phase == .scanning { #expect(st == .running) } else if m.state == .scanning { #expect(st == .waiting) }
        await m.cancel()
        e.finishHeld()
        await again.value
    }
}
