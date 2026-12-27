import Foundation
import Testing
@testable import PreenKit

@MainActor private var protectKeep: [AnyObject] = []

private let pMal = ProtectFinding(id: "f1", path: "/Users/t/Library/x/evil", size: 2_000, sha256: "aa", group: .malware,
                                  family: "Evil", startedBy: "com.evil.agent", running: true)
private let pAd = ProtectFinding(id: "f2", path: "/Users/t/Library/y/ad", size: 500, group: .adware)
private let pSus = ProtectFinding(id: "f3", path: "/Users/t/z/sus", size: 10, group: .suspicious)

private func scanDone(_ findings: [ProtectFinding] = [pMal, pAd, pSus], scan: String = "p1") -> Step {
    .event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: scan, verdict: findings.isEmpty ? "clean" : "found",
                                                 findings: findings)))
}

private func planDone(deleteCount: Int = 0, deleteSize: Int64 = 0, delete: Bool = false) -> Step {
    .event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "pl1", expiresIn: 600, deletePermanently: delete,
                                                 deleteCount: deleteCount, deleteSize: deleteSize,
                                                 items: [ProtectPlanItem(findingID: "f1", choice: delete ? .deletePermanently : .quarantine)])))
}

private func runSteps() -> [Step] {
    [.event(.protectResult(ProtectResultEvent(requestID: "x", findingID: "f1", state: "done", line: "Moved"))),
     .event(.protectExecuteDone(ProtectExecuteDoneEvent(requestID: "x", dryRun: false, done: 1)))]
}

private func cancelledError() -> EngineEvent { .error(ErrorEvent(requestID: "x", code: "cancelled", message: "cancelled")) }

@MainActor
private func setup(_ e: ScriptedEngine, caps: [String] = ["protect"]) async -> ProtectionModel {
    await setupWithApp(e, caps: caps).1
}

@MainActor
private func setupWithApp(_ e: ScriptedEngine, caps: [String] = ["protect"]) async -> (AppModel, ProtectionModel) {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
    await app.start()
    let m = ProtectionModel(app: app, client: e)
    protectKeep.append(app); protectKeep.append(m)
    return (app, m)
}

/// Records what the model told about threats.
@MainActor
private final class Told {
    var keys: [Set<String>] = []
    func listen(_ m: ProtectionModel) { m.onThreats = { [self] k in keys.append(k) } }
}

private func scans(_ e: ScriptedEngine) -> Int { e.requests.filter { $0 == .protectScan }.count }

private func actsOrPlans(_ e: ScriptedEngine) -> Bool {
    e.requests.contains {
        switch $0 {
        case .protectPlan, .protectExecute: true
        default: false
        }
    }
}

/// A model with one scan done.
@MainActor
private func scanned(_ e: ScriptedEngine) async -> ProtectionModel {
    e.script("protect_scan", [scanDone()])
    let m = await setup(e)
    await m.scan()
    return m
}

private func text(_ r: EngineRequest) throws -> String { String(decoding: try r.encoded(id: "7"), as: UTF8.self) }

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ProtectionModelTests {
    @Test func decodesScanDoneWithMissingOptionalFields() throws {
        let line = #"""
        {"type":"protect_scan_done","request_id":"1","scan":"p1","verdict":"found","summary":"s","findings":[{"id":"f1","path":"/a","size":3,"group":"Malware","running":false},{"id":"f2","path":"","size":0,"group":"Something new","running":true,"no_file":true,"pids":[4,5],"reasons":["r"]}],"counts":{"files":2,"read":1,"bytes":9,"processes":3,"launch_items":4,"extensions":5,"login_items":6,"too_large":7},"ignored":1,"preen_rules":2,"xprotect_rules":3}
        """#
        guard case .protectScanDone(let d) = try EngineEvent.decode(line: Data(line.utf8)) else {
            Issue.record("not a scan done"); return
        }
        #expect(d.scan == "p1" && d.verdict == "found" && d.findings.count == 2)
        #expect(d.notes.isEmpty && d.notRead.isEmpty && d.incomplete.isEmpty)
        #expect(d.counts == ProtectCounts(files: 2, read: 1, bytes: 9, processes: 3, launchItems: 4, extensions: 5, loginItems: 6))
        #expect(d.ignored == 1 && d.preenRules == 2 && d.xprotectRules == 3)
        let f = d.findings[0]
        #expect(f.group == .malware && f.sha256 == nil && f.family == nil && f.pids.isEmpty && f.reasons.isEmpty && !f.noFile)
        #expect(d.findings[1].group == .unknown && d.findings[1].noFile && d.findings[1].pids == [4, 5])
        #expect(EngineEvent.protectScanDone(d).isTerminal)
        let progress = #"{"type":"protect_progress","request_id":"1","place":"Apps","files":3,"read":2,"bytes":5,"findings":0}"#
        let p = try EngineEvent.decode(line: Data(progress.utf8))
        #expect(!p.isTerminal)
        #expect(p == .protectProgress(ProtectProgressEvent(requestID: "1", place: "Apps", files: 3, read: 2, bytes: 5)))
    }

    @Test func encodesPlanRequest() throws {
        #expect(try text(.protectScan) == #"{"request_id":"7","type":"protect_scan"}"#)
        #expect(try text(.protectPlan(scan: "p1", picks: ["a", "b"], keeps: ["c"], deletePermanently: false))
            == #"{"delete_permanently":false,"keeps":["c"],"picks":["a","b"],"request_id":"7","scan":"p1","type":"protect_plan"}"#)
        #expect(try text(.protectIgnoreList) == #"{"op":"list","request_id":"7","type":"protect_ignore"}"#)
        #expect(try text(.protectIgnoreRemove(entry: ProtectKeepEntry(key: "k1")))
            == #"{"entry":{"key":"k1"},"op":"remove","request_id":"7","type":"protect_ignore"}"#)
    }

    @Test func encodesExecuteWithAndWithoutCount() throws {
        #expect(try text(.protectExecute(plan: "pl", dryRun: false, confirmedCount: 2))
            == #"{"confirmed_count":2,"dry_run":false,"plan":"pl","request_id":"7","type":"protect_execute"}"#)
        #expect(try text(.protectExecute(plan: "pl", dryRun: true, confirmedCount: nil))
            == #"{"dry_run":true,"plan":"pl","request_id":"7","type":"protect_execute"}"#)
    }

    @Test func scanTicksMalwareAndAdwareOnly() async {
        let m = await scanned(ScriptedEngine())
        #expect(m.phase == .results)
        #expect(m.ticked == ["f1", "f2"])
        #expect(m.groups.map(\.0) == [.malware, .adware, .suspicious])
        #expect(m.pickedCount == 2 && m.canAct)
    }

    @Test func scanNeedsTheCapability() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [scanDone()])
        let m = await setup(e, caps: ["memory"])
        await m.scan()
        #expect(m.phase == .idle)
        #expect(!e.requests.contains(.protectScan))
    }

    @Test func cancelledScanGoesBackToIdle() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [.event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps"))), .hold])
        e.onCancel = [cancelledError()]
        let m = await setup(e)
        let t = Task { await m.scan() }
        await waitUntil("the progress") { m.progress != nil }
        #expect(m.phase == .scanning)
        await m.stop()
        await t.value
        #expect(m.phase == .idle && m.progress == nil && m.result == nil)
        #expect(e.requests.contains { if case .cancel = $0 { true } else { false } })

        // A cancel after an earlier scan keeps that scan's list.
        let e2 = ScriptedEngine()
        e2.scriptEach("protect_scan", [[scanDone()], [.hold]])
        e2.onCancel = [cancelledError()]
        let m2 = await setup(e2)
        await m2.scan()
        m2.toggle("f2")
        let t2 = Task { await m2.scan() }
        await waitUntil("the second scan") { m2.phase == .scanning }
        e2.push(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps")))
        await waitUntil("the second progress") { m2.progress != nil }
        await m2.stop()
        await t2.value
        #expect(m2.phase == .results && m2.result?.scan == "p1" && m2.ticked == ["f1"])
    }

    @Test func scanFailureShowsTheMessage() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [.event(.error(ErrorEvent(requestID: "x", code: "protect-failed",
                                                          message: "The scan failed\u{202E}.")))])
        let m = await setup(e)
        await m.scan()
        #expect(m.phase == .failed("The scan failed?."))
    }

    @Test func keepUnticks() async {
        let m = await scanned(ScriptedEngine())
        m.setKeep("f1", true)
        #expect(m.kept == ["f1"] && m.ticked == ["f2"])
        m.toggle("f1")
        #expect(m.ticked.contains("f1") && !m.kept.contains("f1"))
        m.setKeep("nope", true)
        #expect(!m.kept.contains("nope"))
    }

    @Test func planSendsSortedIds() async {
        let e = ScriptedEngine()
        e.script("protect_plan", [planDone()])
        let m = await scanned(e)
        m.toggle("f3")
        m.setKeep("f2", true)
        await m.makePlan()
        #expect(e.requests.contains(.protectPlan(scan: "p1", picks: ["f1", "f3"], keeps: ["f2"], deletePermanently: false)))
        #expect(m.phase == .confirming && m.plan?.plan == "pl1")
        m.cancelPlan()
        #expect(m.phase == .results && m.plan == nil)
    }

    @Test func staleScanSaysScanAgain() async {
        let e = ScriptedEngine()
        e.script("protect_plan", [.event(.error(ErrorEvent(requestID: "x", code: "unknown-session", message: "gone")))])
        let m = await scanned(e)
        await m.makePlan()
        #expect(m.phase == .failed(ProtectText.stale))
        #expect(ProtectText.stale == "The list is out of date. Scan again.")
    }

    @Test func confirmSendsCountOnlyForDelete() async {
        let e = ScriptedEngine()
        e.scriptEach("protect_plan", [[planDone()], [planDone(deleteCount: 2, deleteSize: 9, delete: true)]])
        e.script("protect_execute", runSteps())
        e.script("protect_scan", [scanDone()])
        let m = await scanned(e)
        await m.makePlan()
        await m.confirm()
        #expect(e.requests.contains(.protectExecute(plan: "pl1", dryRun: false, confirmedCount: nil)))

        await m.scan()
        m.setDeletePermanently(true)
        await m.makePlan()
        #expect(e.requests.contains(.protectPlan(scan: "p1", picks: ["f1", "f2"], keeps: [], deletePermanently: true)))
        await m.confirm()
        #expect(e.requests.contains(.protectExecute(plan: "pl1", dryRun: false, confirmedCount: 2)))
    }

    @Test func confirmIsARealRun() async {
        let e = ScriptedEngine()
        e.script("protect_plan", [planDone()])
        e.script("protect_execute", runSteps())
        let m = await scanned(e)
        // Nothing runs before the confirmation.
        await m.confirm()
        #expect(!e.requests.contains { if case .protectExecute = $0 { true } else { false } })
        await m.makePlan()
        #expect(!e.requests.contains { if case .protectExecute = $0 { true } else { false } })
        await m.confirm()
        let runs = e.requests.compactMap { r -> Bool? in if case .protectExecute(_, let dry, _) = r { dry } else { nil } }
        #expect(runs == [false])
        #expect(m.phase == .done && m.results.count == 1 && m.summary?.done == 1)
        #expect(ProtectText.resultLine(m.summary!) == "1 done.")
    }

    @Test func deleteChoiceIsForgottenAfterARun() async {
        let e = ScriptedEngine()
        e.script("protect_plan", [planDone(deleteCount: 1, deleteSize: 5, delete: true)])
        e.script("protect_execute", runSteps())
        let m = await scanned(e)
        m.setDeletePermanently(true)
        await m.makePlan()
        await m.confirm()
        #expect(m.phase == .done && !m.deletePermanently)

        // A failed run forgets it too.
        let e2 = ScriptedEngine()
        e2.script("protect_plan", [planDone(deleteCount: 1, deleteSize: 5, delete: true)])
        e2.script("protect_execute", [.event(.error(ErrorEvent(requestID: "x", code: "plan-expired", message: "expired")))])
        let m2 = await scanned(e2)
        m2.setDeletePermanently(true)
        await m2.makePlan()
        await m2.confirm()
        #expect(m2.phase == .failed(ProtectText.stale) && !m2.deletePermanently)
    }

    @Test func deleteChoiceIsForgottenByANewScan() async {
        let e = ScriptedEngine()
        let m = await scanned(e)
        m.setDeletePermanently(true)
        await m.scan()
        #expect(m.phase == .results && !m.deletePermanently)
    }

    @Test func runClearsTheScan() async {
        let e = ScriptedEngine()
        e.script("protect_plan", [planDone()])
        e.script("protect_execute", runSteps())
        let m = await scanned(e)
        await m.makePlan()
        await m.confirm()
        #expect(m.result == nil && m.groups.isEmpty && m.ticked.isEmpty && m.plan == nil && !m.canAct)
    }

    @Test func keepListLoadsAndRemoves() async {
        let e = ScriptedEngine()
        let a = ProtectKeepEntry(sha256: String(repeating: "a", count: 64), path: "/Users/t/a")
        let b = ProtectKeepEntry(key: "rule:ext")
        e.scriptEach("protect_ignore", [[.event(.protectIgnoreDone(ProtectIgnoreDoneEvent(requestID: "x", entries: [a, b])))],
                                        [.event(.protectIgnoreDone(ProtectIgnoreDoneEvent(requestID: "x", removed: true,
                                                                                         entries: [a])))]])
        let m = await setup(e)
        await m.loadKeepList()
        #expect(m.keepList == [a, b])
        await m.removeKeep(b)
        #expect(m.keepList == [a] && m.keepFailure == nil)
        #expect(e.requests.contains(.protectIgnoreList) && e.requests.contains(.protectIgnoreRemove(entry: b)))
    }

    @Test func threatKeysLeaveSuspiciousOut() {
        let keys = ProtectionModel.threatKeys([pMal, pAd, pSus])
        #expect(keys == ["aa", "/Users/t/Library/y/ad"])
        #expect(ProtectionModel.threatKeys([pSus]).isEmpty)
    }

    @Test func threatKeysFallBackToHashThenPath() {
        let withKey = ProtectFinding(id: "a", path: "/p/a", sha256: "ha", group: .malware, key: "rule:a")
        let emptyKey = ProtectFinding(id: "b", path: "/p/b", sha256: "hb", group: .adware, key: "")
        let emptyHash = ProtectFinding(id: "c", path: "/p/c", sha256: "", group: .malware)
        let bare = ProtectFinding(id: "d", path: "/p/d", group: .adware)
        #expect(ProtectionModel.threatKeys([withKey, emptyKey, emptyHash, bare]) == ["rule:a", "hb", "/p/c", "/p/d"])
    }

    @Test func scanDoneTellsTheThreats() async {
        let e = ScriptedEngine()
        e.scriptEach("protect_scan", [[scanDone()], [scanDone([pSus])], [scanDone([])]])
        let m = await setup(e)
        let told = Told(); told.listen(m)
        await m.scan()
        await m.scan()
        await m.scan()
        // Every finished scan tells, whatever its verdict; a scan with only suspicious items tells an empty set.
        #expect(told.keys == [["aa", "/Users/t/Library/y/ad"], [], []])
    }

    @Test func cancelledScanTellsNothing() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [.event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps"))), .hold])
        e.onCancel = [cancelledError()]
        let m = await setup(e)
        let told = Told(); told.listen(m)
        let t = Task { await m.scan() }
        await waitUntil("the progress") { m.progress != nil }
        await m.stop()
        await t.value
        #expect(m.phase == .idle && told.keys.isEmpty)

        // A failed scan tells nothing either.
        let e2 = ScriptedEngine()
        e2.script("protect_scan", [.event(.error(ErrorEvent(requestID: "x", code: "protect-failed", message: "no")))])
        let m2 = await setup(e2)
        let told2 = Told(); told2.listen(m2)
        await m2.scan()
        #expect(m2.phase == .failed("no") && told2.keys.isEmpty)
    }

    @Test func cleanRunClearsTheThreats() async {
        let e = ScriptedEngine()
        e.script("protect_plan", [planDone()])
        e.script("protect_execute", runSteps())
        let m = await scanned(e)
        let told = Told(); told.listen(m)
        await m.makePlan()
        #expect(told.keys.isEmpty, "a plan tells nothing")
        // Only f1 is in the run: the alerts keep the others.
        let others = ProtectionModel.threatKeys((m.result?.findings ?? []).filter { $0.id != "f1" })
        await m.confirm()
        #expect(m.phase == .done && told.keys == [others])
    }

    @Test func aRunThatStopsEarlyShowsWhatItDid() async {
        let e = ScriptedEngine()
        e.script("protect_plan", [planDone()])
        e.script("protect_execute", [.event(.protectResult(ProtectResultEvent(requestID: "x", findingID: "f1", state: "done", line: "Moved"))),
                                     .event(.error(ErrorEvent(requestID: "x", code: "protect-failed", message: "no")))])
        let m = await scanned(e)
        await m.makePlan()
        await m.confirm()
        #expect(m.phase == .done && m.stoppedEarly && m.summary?.done == 1)
        #expect(m.result == nil && m.ticked.isEmpty)
    }

    @Test func runWithARefusalKeepsTheThreats() async {
        for done in [ProtectExecuteDoneEvent(requestID: "x", done: 1, refused: 1),
                     ProtectExecuteDoneEvent(requestID: "x", done: 1, failed: 1)] {
            let e = ScriptedEngine()
            e.script("protect_plan", [planDone()])
            e.script("protect_execute", [.event(.protectExecuteDone(done))])
            let m = await scanned(e)
            let told = Told(); told.listen(m)
            await m.makePlan()
            let all = ProtectionModel.threatKeys(m.result?.findings ?? [])
            await m.confirm()
            #expect(m.phase == .done && told.keys == [all])
        }
        // A run that ends in an error tells nothing either.
        let e = ScriptedEngine()
        e.script("protect_plan", [planDone()])
        e.script("protect_execute", [.event(.error(ErrorEvent(requestID: "x", code: "plan-expired", message: "expired")))])
        let m = await scanned(e)
        let told = Told(); told.listen(m)
        await m.makePlan()
        await m.confirm()
        #expect(m.phase == .failed(ProtectText.stale) && told.keys.isEmpty)
    }

    @Test func scheduledScanLeavesTheSidebarFree() async {
        // The schedule's scan only looks: the person can still change screens while it runs.
        let e = ScriptedEngine()
        e.scriptEach("protect_scan", [[.hold], [.hold]])
        e.onCancel = [cancelledError()]
        let (app, _) = await setupWithApp(e)
        guard let m = app.protection else { Issue.record("no Protection model"); return }
        let t = Task { await m.scheduledScan(windowOpen: true) }
        await waitUntil("the scheduled scan") { m.phase == .scanning }
        #expect(m.inBackground && !app.anyBusy && app.canSwitchScreen)
        e.push(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps")))
        await waitUntil("the scheduled progress") { m.progress != nil }
        await m.stop()
        #expect(await t.value == false)
        #expect(!m.inBackground)

        // A scan the person started counts as busy; it does not block the sidebar.
        let own = Task { await m.scan() }
        await waitUntil("the person's scan") { m.phase == .scanning }
        #expect(!m.inBackground && app.anyBusy && app.canSwitchScreen)
        e.onCancel = [cancelledError()]
        e.push(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps")))
        await waitUntil("the person's progress") { m.progress != nil }
        await m.stop()
        await own.value
    }

    @Test func scheduledScanIsPutOffWhileBusy() async {
        // No Protection: put off, nothing asked.
        let e0 = ScriptedEngine()
        e0.script("protect_scan", [scanDone()])
        let m0 = await setup(e0, caps: ["memory"])
        #expect(await m0.scheduledScan(windowOpen: false) == false)
        #expect(scans(e0) == 0)

        // Another screen busy (the app's own Protection screen scanning): put off.
        let e = ScriptedEngine()
        e.scriptEach("protect_scan", [[.event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps"))), .hold]])
        e.onCancel = [cancelledError()]
        let (app, m) = await setupWithApp(e)
        guard let busy = app.protection else { Issue.record("no protection"); return }
        let t = Task { await busy.scan() }
        await waitUntil("the other scan") { busy.progress != nil }
        #expect(app.anyBusy)
        #expect(await m.scheduledScan(windowOpen: false) == false)
        #expect(scans(e) == 1)
        await busy.stop()
        await t.value

        // A plan waiting for its confirmation: put off, and the plan stays.
        let e2 = ScriptedEngine()
        e2.script("protect_plan", [planDone()])
        let m2 = await scanned(e2)
        await m2.makePlan()
        #expect(await m2.scheduledScan(windowOpen: false) == false)
        #expect(m2.phase == .confirming && m2.plan != nil && scans(e2) == 1)
    }

    @Test func scheduledScanIsPutOffWhileTheListShows() async {
        let e = ScriptedEngine()
        e.scriptEach("protect_scan", [[scanDone()], [scanDone([pAd], scan: "p2")]])
        let m = await setup(e)
        await m.scan()
        m.toggle("f2")
        #expect(await m.scheduledScan(windowOpen: true) == false)
        #expect(scans(e) == 1 && m.result?.scan == "p1" && m.ticked == ["f1"])
        // With no window the list is not in front of anyone: the scan runs.
        #expect(await m.scheduledScan(windowOpen: false) == true)
        #expect(scans(e) == 2 && m.result?.scan == "p2")
    }

    @Test func scheduledScanRunsAndReports() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [scanDone()])
        let m = await setup(e)
        let told = Told(); told.listen(m)
        #expect(await m.scheduledScan(windowOpen: true) == true)
        #expect(m.phase == .results && scans(e) == 1)
        #expect(told.keys == [["aa", "/Users/t/Library/y/ad"]])
        // It only looks: no plan, no run.
        #expect(!actsOrPlans(e) && m.plan == nil)
    }

    @Test func failedScheduledScanTriesAgain() async {
        let e = ScriptedEngine()
        e.scriptEach("protect_scan", [[.event(.error(ErrorEvent(requestID: "x", code: "protect-failed", message: "no")))],
                                      [scanDone()]])
        let m = await setup(e)
        #expect(await m.scheduledScan(windowOpen: false) == false)
        #expect(m.phase == .failed("no"))
        #expect(await m.scheduledScan(windowOpen: false) == true)
        #expect(m.phase == .results && scans(e) == 2)

        // A cancelled scan puts the earlier list back, and still counts as not run.
        let e2 = ScriptedEngine()
        e2.scriptEach("protect_scan", [[scanDone()], [.hold]])
        e2.onCancel = [cancelledError()]
        let m2 = await setup(e2)
        await m2.scan()
        let t = Task { await m2.scheduledScan(windowOpen: false) }
        await waitUntil("the second scan") { m2.phase == .scanning }
        e2.push(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps")))
        await waitUntil("the second progress") { m2.progress != nil }
        await m2.stop()
        #expect(await t.value == false)
        #expect(m2.phase == .results && m2.result?.scan == "p1")
        #expect(!actsOrPlans(e) && !actsOrPlans(e2))
    }

    @Test func textsForCountsAndReasons() {
        #expect(ProtectText.found(1) == "1 threat found." && ProtectText.found(3) == "3 threats found.")
        let inc = ProtectScanDoneEvent(verdict: "incomplete", notRead: ["a", "b"], incomplete: ["c"])
        #expect(ProtectText.verdict(inc) == "No threats in what was checked. 3 places or files were not checked in full.")
        #expect(ProtectText.verdict(ProtectScanDoneEvent(verdict: "clean")) == "No threats found.")
        #expect(ProtectText.checking("Apps\u{202E}") == "Checking Apps?")
        #expect(ProtectText.filesChecked(12) == "12 files checked")
        #expect(ProtectText.groupTitle(.adware) == "Adware and unwanted apps")
        #expect(ProtectText.detail(pMal) == "2.00 KB · started by com.evil.agent")
        #expect(ProtectText.why(pMal) == "Known malware (Evil)")
        #expect(ProtectText.why(ProtectFinding(id: "s", group: .adware, family: "Adload", source: "Apple XProtect"))
                == "Known unwanted software (Adload), by a rule of Apple XProtect")
        #expect(ProtectText.why(ProtectFinding(id: "s", group: .suspicious, reasons: ["unsigned", "hidden folder"])) == "Not certain: unsigned, hidden folder")
        #expect(ProtectText.lookedAt(ProtectScanDoneEvent()) == nil, "no counts, no claim")
        #expect(ProtectText.lookedAt(ProtectScanDoneEvent(counts: ProtectCounts(files: 92_500, processes: 310, launchItems: 40, loginItems: 1),
                                                          preenRules: 1204, xprotectRules: 372))
                == "Preen looked at 92,500 files, 310 running programs, and 41 startup items, with 1,204 rules of Preen and 372 rules of Apple XProtect.")
        #expect(ProtectText.detail(ProtectFinding(id: "n", size: 99, group: .adware, noFile: true)) == "")
        #expect(ProtectText.action(picked: 2, kept: 0, deletePermanently: false) == "Quarantine 2 Items")
        #expect(ProtectText.action(picked: 2, kept: 0, deletePermanently: true) == "Delete 2 Items Permanently")
        #expect(ProtectText.action(picked: 0, kept: 3, deletePermanently: false) == "Keep 3 Items")
        #expect(ProtectText.action(picked: 1, kept: 1, deletePermanently: false) == "Quarantine 1 Item and Keep 1")
        #expect(ProtectText.action(deleted: 2, quarantined: 1, kept: 1) == "Delete 2 Items Permanently, Quarantine 1 and Keep 1")
        #expect(ProtectText.quarantineTitle(1) == "Quarantine 1 item?" && ProtectText.quarantineTitle(2) == "Quarantine 2 items?")
        #expect(ProtectText.deleteTitle(1) == "Delete 1 item permanently?")
        #expect(ProtectText.deleteTitle(4) == "Delete 4 items permanently?")
        #expect(ProtectText.deleteBody(1, size: 500) == "1 item, 500 bytes. This cannot be undone. The Trash keeps no copy.")
        #expect(ProtectText.deleteBody(2, size: 500) == "2 items, 500 bytes. This cannot be undone. The Trash keeps no copy.")
        #expect(ProtectText.reason("needs-helper") == "Needs the Preen helper")
        #expect(ProtectText.reason("changed") == "Changed since the scan. Scan again")
        #expect(ProtectText.reason("other-volume") == "On another disk")
        #expect(ProtectText.reason("whatever") == "Could not be done")
        #expect(ProtectText.resultLine(done: 2, refused: 0, failed: 1) == "2 done, 1 failed.")
        #expect(ProtectText.resultLine(done: 0, refused: 0, failed: 0) == "Nothing was changed.")
        #expect(ProtectText.doneLine([(.quarantine, "done"), (.quarantine, "refused")], done: 1, refused: 1, failed: 0)
            == "1 item is in quarantine, 1 was left where it is.")
        #expect(ProtectText.doneLine([(.deletePermanently, "done"), (.deletePermanently, "done"), (.keep, "done")], done: 3, refused: 0,
                                     failed: 1) == "2 items were deleted permanently, 1 is kept, 1 failed.")
        // Results that do not agree with the count are not put into words.
        #expect(ProtectText.doneLine([], done: 2, refused: 0, failed: 0) == "2 done.")
    }
}

// MARK: Progress, at most five times a second

/// A clock that moves on by `step` seconds each time it is read.
private final class StepClock: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Date(timeIntervalSince1970: 1_800_000_000)
    private let step: TimeInterval
    init(step: TimeInterval) { self.step = step }
    func next() -> Date { lock.withLock { t = t.addingTimeInterval(step); return t } }
}

/// What the model set `progress` to, in order.
@MainActor
private final class ProgressLog {
    var sets = 0
    var shown: [Int] = []
    func listen(_ m: ProtectionModel) { m.onProgressSet = { [self] p in sets += 1; if let p { shown.append(p.files) } } }
}

private func progress(_ n: Int) -> Step {
    .event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "/Users/t/Library/Caches/\(n)", files: n)))
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ProtectionProgressTests {
    @Test func tenThousandEventsAreShownAtMostFiveTimesASecond() async {
        let e = ScriptedEngine()
        e.script("protect_scan", (1...10_000).map(progress) + [scanDone()])
        let (app, _) = await setupWithApp(e)
        // One millisecond between events: the 10,000 events span ten seconds of the fake clock. The ticker is
        // never moved on, so only the clock of the events decides what is shown.
        let clock = StepClock(step: 0.001)
        let m = ProtectionModel(app: app, client: e, now: { clock.next() }, ticker: MemoryClock())
        protectKeep.append(m)
        let log = ProgressLog()
        log.listen(m)
        await m.scan()
        #expect(m.phase == .results && m.progress == nil)
        // At most five a second over ten seconds, and the last event before the end.
        #expect(log.shown.count <= 52, "shown \(log.shown.count) times")
        #expect(log.shown.count >= 40, "shown \(log.shown.count) times")
        #expect(log.shown.first == 1 && log.shown.last == 10_000)
        // Every set is a shown event, plus the one that clears the progress at the end.
        #expect(log.sets == log.shown.count + 1)
    }

    @Test func theNewestWaitingEventIsShownWhenTheIntervalIsOver() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [progress(1), progress(2), progress(3), .hold])
        e.onCancel = [cancelledError()]
        let (app, _) = await setupWithApp(e)
        let clock = MemoryClock()
        let m = ProtectionModel(app: app, client: e, now: { clock.date }, ticker: clock)
        protectKeep.append(m)
        let t = Task { await m.scan() }
        await waitUntil("the first event and the wait") { m.progress?.files == 1 && clock.sleepers == 1 }
        clock.advance(0.2)
        await waitUntil("the newest event") { m.progress?.files == 3 }
        await m.stop()
        await t.value
        #expect(m.phase == .idle && m.progress == nil && !m.isStopping)
    }

    @Test func aFinishedScanKeepsItsTimeAndVerdict() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [scanDone([])])
        let (app, _) = await setupWithApp(e)
        let clock = MemoryClock()
        let m = ProtectionModel(app: app, client: e, now: { clock.date }, ticker: clock)
        protectKeep.append(m)
        await m.scan()
        #expect(m.scannedAt == clock.date && m.lastVerdict == "No threats found.")
        m.scanSpent()
        #expect(m.phase == .idle && m.scannedAt == clock.date && m.lastVerdict == "No threats found.")
    }

    @Test func scanningWords() {
        #expect(ProtectText.filesChecked(92_500) == "92,500 files checked")
        #expect(ProtectText.filesChecked(1) == "1 file checked")
        let big = ProtectText.filesFigure(92_500)
        #expect(big.digits == "92,500" && big.unit == "files checked")
        let one = ProtectText.filesFigure(1)
        #expect(one.digits == "1" && one.unit == "file checked")
        #expect(ProtectText.checkingPlace("/Users/t/Library/Application Support/Cache", home: "/Users/t")
            == "Checking ~/Library/Application Support/Cache")
        #expect(ProtectText.checkingPlace("/Users/t2/x", home: "/Users/t") == "Checking /Users/t2/x")
        #expect(ProtectText.checkingPlace("Apps", home: "/Users/t") == "Checking Apps")
        #expect(ProtectText.scanningTitle == "Checking your Mac")
        #expect(ProtectText.scanChangesNothing == "Nothing is changed by a scan.")
        #expect(ProtectText.startLine == "Preen looks for malware, adware and suspicious programs.")
    }

    @Test func timeWords() throws {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = .current
        let d = try #require(c.date(from: DateComponents(year: 2026, month: 12, day: 4, hour: 22, minute: 29)))
        #expect(ProtectText.scannedAt(d) == "Scanned on \(NetworkText.date(d)) at 22:29.")
        #expect(ProtectText.lastScan("No threats found.", at: d) == "Last scan on \(NetworkText.date(d)) at 22:29: No threats found.")
    }
}

// MARK: Safety of the confirmation and of the choice to delete for good

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ProtectionSafetyTests {
    private func model(_ e: ScriptedEngine, _ clock: MemoryClock) async -> ProtectionModel {
        let (app, _) = await setupWithApp(e)
        let m = ProtectionModel(app: app, client: e, now: { clock.date }, ticker: clock)
        protectKeep.append(m)
        return m
    }

    private func confirming(_ e: ScriptedEngine, _ clock: MemoryClock) async -> ProtectionModel {
        e.script("protect_scan", [scanDone()])
        e.script("protect_plan", [planDone(deleteCount: 1, deleteSize: 5, delete: true)])
        let m = await model(e, clock)
        await m.scan()
        m.setDeletePermanently(true)
        await m.makePlan()
        return m
    }

    @Test func permanentDeleteButtonIsArmedAfterTheDelay() async {
        let clock = MemoryClock()
        let m = await confirming(ScriptedEngine(), clock)
        #expect(m.phase == .confirming)
        #expect(!m.canConfirmDelete)
        clock.advance(ModuleModel.armAfter - 0.1)
        #expect(!m.canConfirmDelete)
        clock.advance(0.2)
        #expect(m.canConfirmDelete)
    }

    @Test func switchingDeletePermanentlyOnRestartsTheDelay() async {
        let clock = MemoryClock()
        let m = await confirming(ScriptedEngine(), clock)
        clock.advance(ModuleModel.armAfter + 0.1)
        #expect(m.canConfirmDelete)
        m.setDeletePermanently(false)
        #expect(m.canConfirmDelete)
        m.setDeletePermanently(true)
        #expect(!m.canConfirmDelete)
        clock.advance(ModuleModel.armAfter + 0.1)
        #expect(m.canConfirmDelete)
    }

    @Test func cancelTurnsDeletePermanentlyOff() async {
        let m = await confirming(ScriptedEngine(), MemoryClock())
        #expect(m.deletePermanently)
        m.cancelPlan()
        #expect(!m.deletePermanently && m.phase == .results)
    }

    @Test func aFinishedRunTurnsDeletePermanentlyOff() async {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let m = await confirming(e, clock)
        e.script("protect_execute", runSteps())
        await m.confirm()
        #expect(m.phase == .done && !m.deletePermanently)

        let f = ScriptedEngine()
        let m2 = await confirming(f, clock)
        f.script("protect_execute", [.event(.error(ErrorEvent(requestID: "x", code: "failed", message: "no")))])
        await m2.confirm()
        #expect(!m2.deletePermanently)

        let g = ScriptedEngine()
        let m3 = await confirming(g, clock)
        g.script("protect_execute", [])
        await m3.confirm()
        #expect(!m3.deletePermanently)
    }

    @Test func aNewScanTurnsDeletePermanentlyOff() async {
        let e = ScriptedEngine()
        let m = await confirming(e, MemoryClock())
        m.cancelPlan()
        m.setDeletePermanently(true)
        await m.scan()
        #expect(!m.deletePermanently)
    }

    @Test func aPlanWithAnUnknownChoiceIsRefused() async throws {
        let json = #"{"finding_id":"f1","path":"/x","group":"malware","choice":"shred","offers":["shred","quarantine"]}"#
        let item = try JSONDecoder().decode(ProtectPlanItem.self, from: Data(json.utf8))
        #expect(item.choice == .unknown && item.offers == [.quarantine])
        let e = ScriptedEngine()
        e.script("protect_scan", [scanDone()])
        e.script("protect_plan", [.event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "pl1", expiresIn: 600,
                                                                               items: [item])))])
        let m = await model(e, MemoryClock())
        await m.scan()
        await m.makePlan()
        #expect(m.phase == .failed(ProtectText.unknownChoice) && m.plan == nil)
        #expect(ProtectText.unknownChoice == "This plan has a choice this version of Preen does not know. Scan again.")
        await m.confirm()
        #expect(!e.requests.contains { if case .protectExecute = $0 { true } else { false } })
    }

    @Test func anEmptyStreamIsNotCalledAStoppedHelper() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [])
        let m = await model(e, MemoryClock())
        await m.scan()
        #expect(m.phase == .failed("The scan ended without an answer. Scan again."))
        #expect(ProtectText.noAnswer != EngineText.stopped)
    }

    @Test func unreadPlacesAreCounted() {
        let r = ProtectScanDoneEvent(verdict: "found", findings: [pMal], notRead: ["/a"], incomplete: ["/b", "/c"])
        #expect(ProtectText.unreadCount(r) == 3)
        #expect(ProtectText.couldNotRead(3) == "Preen did not check 3 places or files in full.")
        #expect(ProtectText.couldNotRead(1) == "Preen did not check 1 place or file in full.")
    }

    @Test func helperReadyReachesTheQuarantineModel() async {
        let m = await setup(ScriptedEngine())
        #expect(!m.quarantine.helperReady)
        m.helperReady = true
        #expect(m.quarantine.helperReady)
        m.helperReady = false
        #expect(!m.quarantine.helperReady)
    }
}

/// A full scan makes "Some changes were not checked" untrue, but only a complete one that began after them.
@MainActor
@Suite struct ProtectionScanCoversMonitorTests {
    /// A model with real-time protection that saw two missed changes at 1000 seconds.
    private func missed(_ step: Step, started: TimeInterval = 2000) async -> MonitorState {
        let e = ScriptedEngine()
        e.script("protect_scan", [step])
        let (app, _) = await setupWithApp(e)
        let service = FakeMonitorService()
        service.install = .enabled(build: "00000010")
        let client = FakeMonitorClient()
        client.fields = FakeMonitorClient.fields(connected: true, state: "on", missed: 2)
        let clock = FakeClock()
        let monitor = MonitorModel(service: service, client: client, ownerCheck: FakeOwnerCheck(.approved),
                                   helper: { .ready }, appBuild: "00000010", now: { clock.now }, limits: MemoryClock())
        app.monitor = monitor
        await monitor.refresh()
        #expect(monitor.state == .missed)
        // The first time the scan asks for is its start; its end is later.
        let times = Times([started, 3000])
        let m = ProtectionModel(app: app, client: e, now: { times.next() })
        await m.scan()
        return monitor.state
    }

    private func done(_ verdict: String) -> Step {
        .event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: verdict, findings: [])))
    }

    @Test func onlyACompleteScanCounts() async {
        #expect(await missed(done("clean")) == .on)
        #expect(await missed(done("incomplete")) == .missed)
        #expect(await missed(.event(cancelledError())) == .missed)
        #expect(await missed(.event(.error(ErrorEvent(requestID: "x", code: "x", message: "no")))) == .missed)
    }

    @Test func theTimeTheScanBeganCounts() async {
        #expect(await missed(done("clean"), started: 999) == .missed)
    }
}

/// The given times in turn, then the last one again.
private final class Times: @unchecked Sendable {
    private let lock = NSLock()
    private var left: [TimeInterval]
    init(_ times: [TimeInterval]) { left = times }
    func next() -> Date {
        lock.withLock { Date(timeIntervalSince1970: left.count > 1 ? left.removeFirst() : left[0]) }
    }
}
