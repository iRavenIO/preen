import Foundation
import Testing
@testable import PreenKit

// The owner check sits between the confirmation and the request, only for requests the helper acts on; and the
// reset of the background items list. The engine is a script.

private func count(_ e: ScriptedEngine, _ type: String) -> Int { e.requests.filter { $0.type == type }.count }

private let approvedLine = "Not approved. Nothing changed."
private let noPasswordLine = "This Mac has no login password, so Preen cannot confirm it is you."

// MARK: The wire of startup_reset

struct StartupResetWireTests {
    @Test func theRequestEncodesWithItsDryRunFlag() throws {
        func text(_ r: EngineRequest) throws -> String { String(decoding: try r.encoded(id: "5"), as: UTF8.self) }
        #expect(try text(.startupReset(dryRun: true)) == #"{"dry_run":true,"request_id":"5","type":"startup_reset"}"#)
        #expect(try text(.startupReset(dryRun: false)) == #"{"dry_run":false,"request_id":"5","type":"startup_reset"}"#)
        #expect(EngineRequest.startupReset(dryRun: false).type == "startup_reset")
    }

    @Test func theReplyDecodesInEveryOutcome() throws {
        for outcome in ["done", "failed", "unknown", "would_run"] {
            let line = #"{"type":"startup_reset_done","request_id":"r7","dry_run":false,"outcome":"\#(outcome)","exit_code":3,"message":"boom\nmore"}"#
            let ev = try EngineEvent.decode(line: Data(line.utf8))
            guard case .startupResetDone(let d) = ev else { Issue.record("not a reset reply: \(ev)"); return }
            #expect(d.requestID == "r7" && !d.dryRun && d.outcome == outcome && d.exitCode == 3 && d.message == "boom\nmore")
            #expect(ev.requestID == "r7" && ev.isTerminal)
        }
        let dry = try EngineEvent.decode(line: Data(#"{"type":"startup_reset_done","request_id":"r8","dry_run":true,"outcome":"would_run"}"#.utf8))
        guard case .startupResetDone(let d) = dry else { Issue.record("not a reset reply"); return }
        #expect(d.dryRun && d.outcome == "would_run" && d.exitCode == -1 && d.message.isEmpty)
    }

    @Test func theCheckResultsHaveTheirQuietLines() {
        #expect(OwnerCheckResult.approved.line == nil)
        #expect(OwnerCheckResult.refused.line == approvedLine)
        #expect(OwnerCheckResult.cancelled.line == approvedLine)
        #expect(OwnerCheckResult.unavailable.line == noPasswordLine)
    }
}

// MARK: A clean with a part the helper moves

private func adminItem(_ id: String, group: String = "system-caches") -> ItemBody {
    ItemBody(id: id, path: "/Library/Caches/com.example.\(id)", rule: "cleanup.\(group)", module: "cleanup", group: group,
             title: "System \(id)", risk: "review", remove: "trash", preselected: false, sizeOnDisk: 8192, nominalSize: 8192, by: "administrator")
}

private let facts = RestoreFacts(available: true, entries: 3, bytes: 8192, attributes: false)

private func rootPlan() -> Step {
    var accepted = [AcceptedBody(item: "a", action: "delete")]
    var dry: [RootDryLine] = []
    for id in ["r1", "r2"] {
        accepted.append(AcceptedBody(item: id, action: "trash", by: "administrator", restore: facts))
        dry.append(RootDryLine(item: id, path: "/Library/Caches/com.example.\(id)", state: "trashed", bytes: 8192,
                               trashedTo: "/Users/person/.Trash/com.example.\(id)", restore: facts))
    }
    return .event(.planReady(PlanReadyEvent(requestID: "x", plan: "P1", accepted: accepted, expiresInSeconds: 600,
        administrator: RootPlanPart(items: 2, bytes: 16384, dry: dry), person: PersonPlanPart(items: 1, bytes: 4096))))
}

private let runEnd: Step = .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 3, trashedBytes: 20480),
                                                       administrator: RootRunPart(trashed: 2, trashedBytes: 16384))))

@MainActor
private func armedRootClean(_ result: OwnerCheckResult) async -> (ModuleModel, ScriptedEngine, FakeOwnerCheck, Clock) {
    let e = ScriptedEngine(); let clock = Clock()
    e.script("scan", scanSteps([item("a", group: "user-logs", size: 4096), adminItem("r1"), adminItem("r2", group: "system-logs")], groups: [
        group("user-logs", items: 1, size: 4096), group("system-caches", items: 1, size: 8192), group("system-logs", items: 1, size: 8192),
    ]))
    let m = makeModel(e, clock: clock, developerMode: false)
    let check = FakeOwnerCheck(result, probe: { count(e, "execute") })
    m.ownerCheck = check
    await m.scan()
    m.toggle(m.items.first { $0.id == "r1" }!)
    m.toggle(m.items.first { $0.id == "r2" }!)
    e.script("plan", [rootPlan()])
    e.script("execute", [runEnd])
    await m.clean()
    clock.advance(1)
    return (m, e, check, clock)
}

@MainActor
struct ExecuteOwnerCheckTests {
    @Test func aRealRunWithASystemPartWaitsForTheCheckAndThenRuns() async {
        let (m, e, check, _) = await armedRootClean(.approved)
        guard case .confirmRoot = m.state else { Issue.record("state \(m.state)"); return }
        #expect(check.asked == 0 && count(e, "execute") == 0, "the check comes after the confirmation, on the yes")
        await m.confirmPlan()
        #expect(check.reasons == ["remove 2 items as administrator"])
        #expect(check.probes == [0], "nothing was sent when the check was asked")
        #expect(count(e, "execute") == 1)
        guard case .done = m.state else { Issue.record("state \(m.state)"); return }
    }

    @Test func aRefusalSendsNothingAndGoesBackWithAQuietLine() async {
        for (result, line) in [(OwnerCheckResult.refused, approvedLine), (.cancelled, approvedLine), (.unavailable, noPasswordLine)] {
            let (m, e, check, _) = await armedRootClean(result)
            await m.confirmPlan()
            #expect(check.asked == 1)
            #expect(count(e, "execute") == 0, "\(result): nothing is sent")
            #expect(m.state == .results && m.planNotice == line, "\(result): back to the list with the line")
        }
    }

    @Test func aRunWithNoSystemPartIsSentWithNoCheck() async {
        let e = ScriptedEngine(); let clock = Clock()
        e.script("scan", scanSteps([item("a", size: 4096)], groups: [group("g1", items: 1, size: 4096)]))
        let m = makeModel(e, clock: clock, developerMode: false)
        let check = FakeOwnerCheck(.refused)
        m.ownerCheck = check
        await m.scan()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 1, trashedBytes: 4096))))])
        await cleanReal(m, clock)
        #expect(check.asked == 0)
        #expect(count(e, "execute") == 1)
    }
}

// MARK: The Startup screen

private func srow(_ id: String, root: Bool, actions: [String], broken: Bool = false) -> StartupRowBody {
    if root {
        return StartupRowBody(id: id, kind: "daemon", scope: "system", label: "com.example.\(id)",
                              plist: "/Library/LaunchDaemons/com.example.\(id).plist", program: "/Library/PrivilegedHelperTools/\(id)",
                              programState: broken ? "missing" : "present", enabled: "on", loaded: "yes", broken: broken,
                              brokenWhy: broken ? "its program is missing" : "", change: "administrator", by: "administrator",
                              actions: actions)
    }
    return StartupRowBody(id: id, kind: "agent", scope: "user", label: "com.me.\(id)",
                          plist: "/Users/p/Library/LaunchAgents/com.me.\(id).plist", enabled: "on", loaded: "yes", change: "you")
}

@MainActor
private func startupScene(_ rows: [StartupRowBody], _ result: OwnerCheckResult, clock: Clock = Clock(), root: Bool = true)
    async -> (StartupModel, ScriptedEngine, FakeOwnerCheck) {
    let e = ScriptedEngine()
    e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "S1", taken: "2026-12-03T10:00:00Z", rows: rows)))])
    let m = StartupModel(client: e, now: { clock.date })
    let check = FakeOwnerCheck(result, probe: { count(e, "startup_change") + count(e, "startup_reset") })
    m.ownerCheck = check
    m.rootEnabled = root
    await m.screenAppeared()
    return (m, e, check)
}

private func changeDone(_ row: StartupRowBody, root: Bool) -> Step {
    .event(.startupDone(StartupDoneEvent(requestID: "x", action: "disable", state: "done", label: row.label, kind: row.kind,
                                         scope: row.scope, by: root ? "administrator" : "")))
}

@MainActor
struct StartupOwnerCheckTests {
    @Test func aChangeToARowOfTheHelperWaitsForTheCheck() async {
        let clock = Clock(); let row = srow("r1", root: true, actions: ["disable"])
        let (m, e, check) = await startupScene([row], .approved, clock: clock)
        e.script("startup_change", [changeDone(row, root: true)])
        m.ask(.disable, row)
        clock.advance(1)
        await m.confirm()
        #expect(check.reasons == ["change a startup item as administrator"] && check.probes == [0])
        #expect(count(e, "startup_change") == 1)
    }

    @Test func aRefusedChangeSendsNothingAndKeepsTheConfirmation() async {
        let clock = Clock(); let row = srow("r1", root: true, actions: ["disable"])
        for (result, line) in [(OwnerCheckResult.refused, approvedLine), (.cancelled, approvedLine), (.unavailable, noPasswordLine)] {
            let (m, e, check) = await startupScene([row], result, clock: clock)
            m.ask(.disable, row)
            clock.advance(1)
            await m.confirm()
            #expect(check.asked == 1 && count(e, "startup_change") == 0)
            #expect(m.notice == line && m.pending != nil && m.activity == .idle)
        }
    }

    @Test func aChangeToARowOfThePersonIsSentWithNoCheck() async {
        let clock = Clock(); let row = srow("p1", root: false, actions: [])
        let (m, e, check) = await startupScene([row], .refused, clock: clock)
        e.script("startup_change", [changeDone(row, root: false)])
        m.ask(.disable, row)
        clock.advance(1)
        await m.confirm()
        #expect(check.asked == 0 && count(e, "startup_change") == 1)
    }
}

@MainActor
struct StartupResetTests {
    private let broken = srow("b1", root: true, actions: ["disable"], broken: true)

    private func armed(_ result: OwnerCheckResult, _ reply: [Step] = []) async -> (StartupModel, ScriptedEngine, FakeOwnerCheck) {
        let clock = Clock()
        let (m, e, check) = await startupScene([broken], result, clock: clock)
        e.script("startup_reset", reply)
        m.askReset()
        clock.advance(1)
        return (m, e, check)
    }

    private func reply(_ outcome: String, exit: Int = 0, message: String = "") -> [Step] {
        [.event(.startupResetDone(StartupResetDoneEvent(requestID: "x", dryRun: false, outcome: outcome, exitCode: exit, message: message)))]
    }

    @Test func theResetIsOfferedOnlyForABrokenRowWithNoWayToRemoveItAlone() async {
        let (m, _, _) = await startupScene([broken], .approved)
        #expect(m.offersReset)
        let (none, _, _) = await startupScene([srow("ok", root: true, actions: ["disable"])], .approved)
        #expect(!none.offersReset, "nothing is broken")
        let (removable, _, _) = await startupScene([srow("b2", root: true, actions: ["disable", "remove"], broken: true)], .approved)
        #expect(!removable.offersReset, "macOS offers a way to remove it")
        let (off, _, _) = await startupScene([broken], .approved, root: false)
        #expect(!off.offersReset, "the engine does not offer the helper's rows")
    }

    @Test func theConfirmationSendsNothingAndCancelIsQuiet() async {
        let (m, e, check) = await armed(.approved)
        #expect(m.resetPending)
        m.cancelReset()
        await m.confirmReset()
        #expect(!m.resetPending && check.asked == 0 && count(e, "startup_reset") == 0)
    }

    @Test func aYesAsksTheCheckFirstAndThenSendsARealRequest() async {
        let (m, e, check) = await armed(.approved, reply("done"))
        await m.confirmReset()
        #expect(check.reasons == ["reset the background items list"] && check.probes == [0])
        #expect(e.requests.contains(.startupReset(dryRun: false)) && count(e, "startup_reset") == 1)
        #expect(m.resetOutcome == StartupModel.ResetOutcome(text: "The background items list was reset. Restart the Mac to finish. Nothing can be put back.", warning: false))
        #expect(!m.resetPending && m.activity == .idle)
    }

    @Test func aRefusalSendsNothingAndKeepsTheConfirmation() async {
        for (result, line) in [(OwnerCheckResult.refused, approvedLine), (.cancelled, approvedLine), (.unavailable, noPasswordLine)] {
            let (m, e, check) = await armed(result, reply("done"))
            await m.confirmReset()
            #expect(check.asked == 1 && count(e, "startup_reset") == 0)
            #expect(m.notice == line && m.resetPending && m.resetOutcome == nil && m.activity == .idle)
        }
    }

    @Test func aFailureIsAQuietLineAndOnlyUnknownIsAWarning() async {
        let (f, _, _) = await armed(.approved, reply("failed", exit: 2, message: "sfltool: not allowed\nsecond line"))
        await f.confirmReset()
        #expect(f.resetOutcome == StartupModel.ResetOutcome(text: "The list was not reset. The tool stopped with status 2. sfltool: not allowed", warning: false))
        let (u, _, _) = await armed(.approved, reply("unknown", exit: 1))
        await u.confirmReset()
        #expect(u.resetOutcome == StartupModel.ResetOutcome(text: "The reset may be partly done. Restart the Mac and look at Login Items.", warning: true))
    }

    @Test func testRefusedResetCalmLine() async {
        let (m, _, _) = await armed(.approved, reply("refused", exit: 1, message: "macOS did not allow the reset"))
        await m.confirmReset()
        #expect(m.resetOutcome == StartupModel.ResetOutcome(text: "macOS did not allow the reset, so nothing changed. You can turn these items off in System Settings, Login Items.", warning: false))
    }

    @Test func testRefusedResetHidesBar() async {
        let (m, _, _) = await armed(.approved, reply("refused", exit: 1))
        #expect(m.offersReset)
        await m.confirmReset()
        #expect(m.resetRefused && !m.offersReset, "a refused reset is not offered again")
        m.askReset()
        #expect(!m.resetPending)
        #expect(m.resetOutcome?.text.hasPrefix("macOS did not allow the reset") == true, "the line stays after the list is read again")
    }

    @Test func testUnknownResetKeepsWarning() async {
        let (u, _, _) = await armed(.approved, reply("unknown", exit: 1))
        await u.confirmReset()
        #expect(u.resetOutcome?.warning == true && !u.resetRefused && u.offersReset)
    }

    @Test func aReplyThatDoesNotFitIsNotTakenAsDone() async {
        let (m, _, _) = await armed(.approved, reply("would_run"))
        await m.confirmReset()
        #expect(m.resetOutcome?.warning == false && m.resetOutcome?.text.hasPrefix("The reset did not get an answer") == true)
    }
}

// MARK: Restore and free

@MainActor
struct RestoreAndFreeOwnerCheckTests {
    private func moved() -> ItemOutcome {
        ItemOutcome(itemID: "r1", path: "/Library/Caches/com.example.r1", state: "trashed", reason: "", bytes: 8192,
                    trashedTo: "/Users/p/.Trash/com.example.r1", by: "administrator", record: "m-1", restore: facts)
    }

    private func restoreScene(_ result: OwnerCheckResult) async -> (RootRestoreModel, ScriptedEngine, FakeOwnerCheck) {
        let e = ScriptedEngine()
        e.scriptEach("root_restore", [
            [.event(.rootRestoreDone(RootRestoreDoneEvent(record: "m-1", dryRun: true, state: "would", steps: ["Move it back"])))],
            [.event(.rootRestoreDone(RootRestoreDoneEvent(record: "m-1", dryRun: false, state: "done")))],
        ])
        let m = RootRestoreModel(client: e)
        let check = FakeOwnerCheck(result, probe: { e.requests.filter { $0 == .rootRestore(record: "m-1", dryRun: false) }.count })
        m.ownerCheck = check
        m.helperReady = true
        await m.begin(moved())
        return (m, e, check)
    }

    @Test func theRealRestoreWaitsForTheCheck() async {
        let (m, e, check) = await restoreScene(.approved)
        await m.confirm()
        #expect(check.reasons == ["put a file back as administrator"] && check.probes == [0])
        #expect(e.requests.contains(.rootRestore(record: "m-1", dryRun: false)) && m.outcome(for: "m-1") == .putBack)
    }

    @Test func aRefusedRestoreSendsNothingAndKeepsTheQuestion() async {
        let (m, e, check) = await restoreScene(.cancelled)
        await m.confirm()
        #expect(check.asked == 1 && !e.requests.contains(.rootRestore(record: "m-1", dryRun: false)))
        #expect(m.question != nil && m.notice == approvedLine && m.working == nil && m.outcome(for: "m-1") == nil)
    }

    private func freeScene(helper: Bool, _ result: OwnerCheckResult) -> (MemoryModel, ScriptedEngine, FakeOwnerCheck) {
        let e = ScriptedEngine()
        e.script("free", [.event(.freeDone(FreeDoneEvent(requestID: "x", state: "done")))])
        let m = MemoryModel(client: e, now: { Date() }, ticker: MemoryClock())
        let check = FakeOwnerCheck(result, probe: { count(e, "free") })
        m.ownerCheck = check
        if helper {
            let r = RootRestoreModel(client: e)
            r.helperReady = true
            m.restores = r
        }
        return (m, e, check)
    }

    @Test func freeingWithTheHelperWaitsForTheCheck() async {
        let (m, e, check) = freeScene(helper: true, .approved)
        await m.freeUp()
        #expect(check.reasons == ["free memory as administrator"] && check.probes == [0] && count(e, "free") == 1)
    }

    @Test func aRefusedFreeSendsNothing() async {
        let (m, e, check) = freeScene(helper: true, .refused)
        await m.freeUp()
        #expect(check.asked == 1 && count(e, "free") == 0 && m.notice == approvedLine)
    }

    @Test func freeingWithNoHelperIsSentWithNoCheck() async {
        let (m, e, check) = freeScene(helper: false, .refused)
        await m.freeUp()
        #expect(check.asked == 0 && count(e, "free") == 1)
    }
}
