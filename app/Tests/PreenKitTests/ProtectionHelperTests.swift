import Foundation
import Testing
@testable import PreenKit

// Removal with the helper. The engine is a script: nothing is read, moved or deleted.

@MainActor private var helperKeep: [AnyObject] = []

private let hA = ProtectFinding(id: "a", path: "/Users/t/Library/x/one", size: 100, group: .malware)
private let hB = ProtectFinding(id: "b", path: "/Applications/Two.app/Contents/MacOS/Two", size: 200, group: .malware)
private let hC = ProtectFinding(id: "c", path: "/Library/Three/three", size: 300, group: .adware)

private func scanStep() -> Step {
    .event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: "found", findings: [hA, hB, hC])))
}

/// The person's plan: `a` runs, `b` and `c` need the helper. The order of the items is not the list's order.
private func personPlan() -> Step {
    .event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "pl1", expiresIn: 600, items: [
        ProtectPlanItem(findingID: "c", choice: .quarantine, refused: "needs-helper"),
        ProtectPlanItem(findingID: "a", choice: .quarantine),
        ProtectPlanItem(findingID: "b", choice: .quarantine, refused: "needs-helper"),
    ])))
}

private func personRun() -> [Step] {
    [.event(.protectResult(ProtectResultEvent(requestID: "x", findingID: "a", state: "done", line: "Moved"))),
     .event(.protectResult(ProtectResultEvent(requestID: "x", findingID: "b", state: "refused", reason: "needs-helper"))),
     .event(.protectResult(ProtectResultEvent(requestID: "x", findingID: "c", state: "refused", reason: "needs-helper"))),
     .event(.protectExecuteDone(ProtectExecuteDoneEvent(requestID: "x", done: 1, refused: 2)))]
}

private func rootPlan(_ items: [ProtectRootPlanItem], plan: String = "rp1") -> Step {
    .event(.protectRootPlanDone(ProtectRootPlanDoneEvent(requestID: "x", plan: plan, expiresIn: 600, items: items)))
}

private let rootB = ProtectRootPlanItem(findingID: "b", path: hB.path, target: "/Applications/Two.app", size: 200, bundle: true,
                                        stops: ["/Applications/Two.app/Contents/MacOS/Two"], turnOff: "/Library/LaunchDaemons/two.plist",
                                        line: "Moved to the Trash")
private let rootC = ProtectRootPlanItem(findingID: "c", path: hC.path, target: "/Library/Three", size: 300,
                                        stops: ["/Library/Three/three"], line: "Moved to the Trash")

@MainActor
private func model(_ e: ScriptedEngine, caps: [String] = ["protect", "protect-root"], ready: Bool = true,
                   preferences: Preferences = Preferences(store: MemoryPreferenceStore())) async -> ProtectionModel {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    let app = AppModel(client: e, preferences: preferences,
                       home: "/Users/t", ownerCheck: FakeOwnerCheck(.approved))
    await app.start()
    let m = ProtectionModel(app: app, client: e)
    m.helperReady = ready
    helperKeep.append(app); helperKeep.append(m)
    return m
}

/// A model after a scan and the person's plan, with `b` and `c` needing the helper.
@MainActor
private func planned(_ e: ScriptedEngine, caps: [String] = ["protect", "protect-root"], ready: Bool = true,
                     preferences: Preferences = Preferences(store: MemoryPreferenceStore())) async -> ProtectionModel {
    e.script("protect_scan", [scanStep()])
    e.script("protect_plan", [personPlan()])
    let m = await model(e, caps: caps, ready: ready, preferences: preferences)
    await m.scan()
    await m.makePlan()
    return m
}

/// A model after the person's run, with `b` and `c` refused for the helper.
@MainActor
private func ran(_ e: ScriptedEngine, caps: [String] = ["protect", "protect-root"], ready: Bool = true) async -> ProtectionModel {
    e.script("protect_execute", personRun())
    let m = await planned(e, caps: caps, ready: ready)
    await m.confirm()
    return m
}

private func rootPlans(_ e: ScriptedEngine) -> [[String]] {
    e.requests.compactMap { if case .protectRootPlan(let p) = $0 { p } else { nil } }
}

private func rootRuns(_ e: ScriptedEngine) -> [String] {
    e.requests.compactMap { if case .protectRootExecute(let p, _) = $0 { p } else { nil } }
}

private func personRuns(_ e: ScriptedEngine) -> [String] {
    e.requests.compactMap { if case .protectExecute(let p, _, _) = $0 { p } else { nil } }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ProtectionHelperTests {
    @Test func helperIDsComeFromNeedsHelperReasons() async {
        let e = ScriptedEngine()
        let m = await planned(e)
        // The plan's items, in the order of the list, not of the plan.
        #expect(m.helperIDs == ["b", "c"])
        m.cancelPlan()
        #expect(m.helperIDs == ["b", "c"])
        e.script("protect_plan", [personPlan()])
        e.script("protect_execute", personRun())
        await m.makePlan()
        await m.confirm()
        #expect(m.phase == .done && m.helperIDs == ["b", "c"])
        // A new scan clears them.
        e.script("protect_scan", [scanStep()])
        await m.scan()
        #expect(m.helperIDs.isEmpty)
    }

    @Test func cannotRemoveWithHelperWithoutHelperOrCapability() async {
        let ok = await ran(ScriptedEngine())
        #expect(ok.canRemoveWithHelper && ok.offersHelperRemoval)

        let noHelper = await ran(ScriptedEngine(), ready: false)
        #expect(!noHelper.helperIDs.isEmpty && !noHelper.canRemoveWithHelper && !noHelper.offersHelperRemoval)

        let e = ScriptedEngine()
        let noCap = await ran(e, caps: ["protect"])
        #expect(!noCap.helperIDs.isEmpty && !noCap.canRemoveWithHelper)
        await noCap.planWithHelper()
        #expect(rootPlans(e).isEmpty && noCap.phase == .done)

        // Not while the person's plan is open.
        let open = await planned(ScriptedEngine())
        #expect(open.phase == .confirming && !open.canRemoveWithHelper)

        // Not with nothing that needs it.
        let e2 = ScriptedEngine()
        e2.script("protect_scan", [.event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: "found",
                                                                                findings: [hA])))])
        let none = await model(e2)
        await none.scan()
        #expect(none.helperIDs.isEmpty && !none.canRemoveWithHelper)
    }

    /// The button is there after the scan alone; what the person keeps is not sent to the helper.
    @Test func theHelperIsOfferedStraightAfterAScan() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [scanStep()])
        let m = await model(e)
        await m.scan()
        #expect(m.helperPicks == ["b", "c"] && m.canRemoveWithHelper)
    }

    /// Three findings outside the home folder: one ticked, one Suspicious, one unticked by the person. One is sent.
    @Test func theHelperGetsOnlyWhatIsTicked() async {
        let e = ScriptedEngine()
        let hS = ProtectFinding(id: "s", path: "/Library/Four/four", size: 1, group: .suspicious)
        e.script("protect_scan", [.event(.protectScanDone(ProtectScanDoneEvent(
            requestID: "x", scan: "p1", verdict: "found", findings: [hB, hC, hS])))])
        let m = await model(e)
        await m.scan()
        m.toggle("c")
        #expect(m.helperPicks == ["b"])
        e.script("protect_root_plan", [rootPlan([rootB])])
        await m.planWithHelper()
        #expect(rootPlans(e) == [["b"]])
    }

    @Test func withNothingTickedTheHelperIsNotAsked() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [scanStep()])
        let m = await model(e)
        await m.scan()
        m.toggle("b"); m.toggle("c")
        #expect(!m.canRemoveWithHelper)
        await m.planWithHelper()
        #expect(rootPlans(e).isEmpty)
    }

    /// What an earlier plan noted is not sent once the person took the tick off and ran another plan.
    @Test func afterARunTheHelperGetsOnlyWhatTheRunPlanned() async {
        let e = ScriptedEngine()
        let m = await planned(e)
        m.cancelPlan()
        m.toggle("c")
        e.script("protect_plan", [.event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "pl2", expiresIn: 600, items: [
            ProtectPlanItem(findingID: "a", choice: .quarantine),
            ProtectPlanItem(findingID: "b", choice: .quarantine, refused: "needs-helper"),
        ])))])
        e.script("protect_execute", personRun())
        await m.makePlan()
        await m.confirm()
        e.script("protect_root_plan", [rootPlan([rootB])])
        await m.planWithHelper()
        #expect(rootPlans(e) == [["b"]])
    }

    @Test func aHelperPlanWithAnItemThatWasNotAskedIsNotRun() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [scanStep()])
        let m = await model(e)
        await m.scan()
        m.toggle("c")
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        await m.planWithHelper()
        #expect(m.rootPlan == nil && m.phase == .failed(ProtectText.helperOtherItems))
        await m.confirmWithHelper()
        #expect(!e.requests.contains { if case .protectRootExecute = $0 { true } else { false } })
    }

    @Test func aCheckOfOneItemOffersTheHelper() async {
        let e = ScriptedEngine()
        e.script("protect_check", [scanStep()])
        let m = await model(e, caps: ["protect", "protect-root", "protect-check","self-update"])
        await m.checkItems(["/Library/Three/three"])
        #expect(m.check?.helperPicks == ["b", "c"] && m.check?.canRemoveWithHelper == true)
    }

    /// The question was asked as a dry run. The setting changes while it is open: the question closes, nothing is sent.
    @Test func aDryRunQuestionIsNeverAnsweredByARealRun() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [scanStep()])
        e.script("protect_plan", [personPlan()])
        let preferences = Preferences(store: MemoryPreferenceStore())
        preferences.developerMode = true
        let m = await model(e, preferences: preferences)
        m.hasDryRunSwitch = true
        await m.scan()
        await m.makePlan()
        #expect(m.planDry && m.phase == .confirming)
        preferences.developerMode = false
        await m.confirm()
        #expect(m.phase == .results && m.plan == nil)
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        preferences.developerMode = true
        await m.planWithHelper()
        #expect(m.planDry && m.phase == .confirming)
        preferences.developerMode = false
        await m.confirmWithHelper()
        #expect(m.rootPlan == nil)
        #expect(!e.requests.contains { r in
            switch r { case .protectExecute, .protectRootExecute: true; default: false }
        })
    }

    @Test func aDryRunWithTheHelperSaysWhatItWouldDo() async {
        let e = ScriptedEngine()
        e.script("protect_scan", [scanStep()])
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        e.script("protect_root_execute", [
            .event(.protectRootResult(ProtectRootResultEvent(requestID: "x", findingID: "b", state: "dry-run"))),
            .event(.protectRootExecuteDone(ProtectRootExecuteDoneEvent(requestID: "x", dryRun: true, done: 1)))])
        let preferences = Preferences(store: MemoryPreferenceStore())
        preferences.developerMode = true
        let m = await model(e, preferences: preferences)
        m.hasDryRunSwitch = true
        await m.scan()
        await m.planWithHelper()
        await m.confirmWithHelper()
        #expect(e.requests.contains(.protectRootExecute(plan: "rp1", dryRun: true)))
        #expect(m.rootSummary?.dryRun == true)
        #expect(ProtectText.dryLine(m.rootResults.map { (.quarantine, $0.state) }, done: 1)
            == "Would quarantine 1 item. Nothing was changed.")
        #expect(ProtectText.dryLine([(.quarantine, "done"), (.keep, "dry-run"), (.quarantine, "refused")], done: 2)
            == "Would quarantine 1 item and keep 1. 1 would be left where it is. Nothing was changed.")
    }

    /// The switch counts only on the page, in developer mode: everywhere else a confirmed run is real.
    @Test(arguments: [(true, true, true), (true, false, false), (false, true, false)])
    func theDryRunSwitchCountsOnlyInDeveloperMode(page: Bool, developer: Bool, dry: Bool) async {
        let e = ScriptedEngine()
        e.script("protect_execute", personRun())
        let preferences = Preferences(store: MemoryPreferenceStore())
        e.script("protect_scan", [scanStep()])
        e.script("protect_plan", [personPlan()])
        let m = await model(e, preferences: preferences)
        m.hasDryRunSwitch = page
        preferences.developerMode = developer
        #expect(m.showsDryRunSwitch == dry && m.dryRun == dry)
        await m.scan()
        await m.makePlan()
        await m.confirm()
        #expect(e.requests.compactMap { if case .protectExecute(_, let d, _) = $0 { d } else { nil } } == [dry])
    }

    @Test func planWithHelperSendsOnlyHelperIDs() async throws {
        let e = ScriptedEngine()
        let m = await ran(e)
        e.script("protect_root_plan", [.event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps"))),
                                        rootPlan([rootB, rootC])])
        await m.planWithHelper()
        #expect(rootPlans(e) == [["b", "c"]])
        #expect(m.phase == .confirming && m.rootPlan?.plan == "rp1" && m.plan == nil)
        #expect(m.progress == nil && !m.helperBusy)
        #expect(try String(decoding: EngineRequest.protectRootPlan(picks: ["b", "c"]).encoded(id: "7"), as: UTF8.self)
            == #"{"picks":["b","c"],"request_id":"7","type":"protect_root_plan"}"#)
        #expect(try String(decoding: EngineRequest.protectRootExecute(plan: "rp1", dryRun: false).encoded(id: "7"), as: UTF8.self)
            == #"{"dry_run":false,"plan":"rp1","request_id":"7","type":"protect_root_execute"}"#)
    }

    @Test func planWithHelperWithNothingToRunStaysOutOfConfirming() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        let refusedB = ProtectRootPlanItem(findingID: "b", path: hB.path, refused: "something-new", line: "In use by another user")
        e.scriptEach("protect_root_plan", [[rootPlan([refusedB], plan: "rp1")], [rootPlan([rootB], plan: "")]])
        await m.planWithHelper()
        #expect(m.phase == .done && m.rootPlan == nil && m.rootNotes == [refusedB])
        await m.planWithHelper()
        #expect(m.phase == .done && m.rootPlan == nil && m.rootNotes == [rootB])
        #expect(rootRuns(e).isEmpty)

        // An error keeps the makePlan wording.
        e.script("protect_root_plan", [.event(.error(ErrorEvent(requestID: "x", code: "unknown-session", message: "gone")))])
        await m.planWithHelper()
        #expect(m.phase == .failed(ProtectText.stale))
    }

    @Test func confirmWithHelperRunsTheRootPlanNotThePersonsPlan() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        e.script("protect_root_execute", [
            .event(.protectRootResult(ProtectRootResultEvent(requestID: "x", findingID: "b", state: "done", line: "Moved"))),
            .event(.protectRootExecuteDone(ProtectRootExecuteDoneEvent(requestID: "x", done: 1)))])
        await m.planWithHelper()
        let runsBefore = personRuns(e)
        // The person's confirm does not run the helper's plan.
        await m.confirm()
        #expect(m.phase == .confirming && personRuns(e) == runsBefore && rootRuns(e).isEmpty)
        await m.confirmWithHelper()
        #expect(rootRuns(e) == ["rp1"] && personRuns(e) == runsBefore)
        #expect(e.requests.contains(.protectRootExecute(plan: "rp1", dryRun: false)))
        #expect(m.phase == .done && m.rootSummary?.done == 1 && m.rootResults.count == 1 && m.rootPlan == nil)

        // The helper's confirm does not run the person's plan.
        let e2 = ScriptedEngine()
        let p = await planned(e2)
        await p.confirmWithHelper()
        #expect(p.phase == .confirming && rootRuns(e2).isEmpty && personRuns(e2).isEmpty)
    }

    @Test func aHelperRunThatStopsEarlyShowsWhatItDid() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        e.script("protect_root_execute", [
            .event(.protectRootResult(ProtectRootResultEvent(requestID: "x", findingID: "b", state: "done", line: "Moved"))),
            .event(.error(ErrorEvent(requestID: "x", code: "protect-failed", message: "no")))])
        await m.planWithHelper()
        await m.confirmWithHelper()
        #expect(m.phase == .done && m.stoppedEarly && m.rootSummary?.done == 1 && m.rootPlan == nil)
    }

    @Test func rootResultDoneLeavesHelperIDs() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        e.script("protect_root_execute", [
            .event(.protectRootResult(ProtectRootResultEvent(requestID: "x", findingID: "b", state: "done", line: "Moved",
                                                             record: "r1"))),
            .event(.protectRootResult(ProtectRootResultEvent(requestID: "x", findingID: "c", state: "failed",
                                                             reason: "move-failed", line: "Could not be moved"))),
            .event(.protectRootExecuteDone(ProtectRootExecuteDoneEvent(requestID: "x", done: 1, failed: 1)))])
        await m.planWithHelper()
        await m.confirmWithHelper()
        #expect(m.helperIDs == ["c"])
        #expect(m.canRemoveWithHelper)
    }

    @Test func rootConfirmationNeverSaysTrash() {
        let lines = ProtectText.helperConfirmation(ProtectRootPlanDoneEvent(plan: "rp", items: [rootB]))
        for l in lines {
            #expect(!l.contains("Trash"))
            #expect(!l.contains("list of moves"))
        }
        #expect(lines.contains { $0.contains("It is moved to Preen's quarantine, not deleted. You can put it back.") })
    }

    @Test func rootConfirmationTextCountsOnlyItemsThatRun() {
        let refused = ProtectRootPlanItem(findingID: "z", path: "/x/z", target: "/x/z", size: 9_999, refused: "apple", line: "Part of macOS")
        let dupStop = ProtectRootPlanItem(findingID: "d", path: "/Library/D/d", target: "/Library/D", size: 100,
                                          stops: ["/Applications/Two.app/Contents/MacOS/Two"], line: "")
        let two = ProtectText.helperConfirmation(ProtectRootPlanDoneEvent(plan: "rp", items: [rootB, refused, dupStop]))
        #expect(two[0] == "Quarantine 2 items with the helper?")
        #expect(two[1] == "Two.app, D")
        #expect(two[2] == SizeText.format(300) + " in total. They are moved to Preen's quarantine, not deleted. You can put them back.")
        #expect(two[3] == "Preen stops Two and switches off 1 background item.")
        #expect(two.count == 4)

        let one = ProtectText.helperConfirmation(ProtectRootPlanDoneEvent(plan: "rp", items: [rootC, refused]))
        #expect(one[0] == "Quarantine Three with the helper?")
        #expect(one[1] == SizeText.format(rootC.size) + ". It is moved to Preen's quarantine, not deleted. You can put it back.")
        #expect(one[2] == "Preen stops three.")
        #expect(one.count == 3)

        let many = (1...7).map { ProtectRootPlanItem(findingID: "\($0)", target: "/a/n\($0)", turnOff: "/L/\($0).plist") }
        let lines = ProtectText.helperConfirmation(ProtectRootPlanDoneEvent(plan: "rp", items: many))
        #expect(lines[1] == "n1, n2, n3, n4, n5 and 2 more")
        #expect(lines.last == "Preen switches off 7 background items.")

        #expect(ProtectText.helperItems(1) == "1 item needs Preen's helper.")
        #expect(ProtectText.helperItems(3) == "3 items need Preen's helper.")
        #expect(ProtectText.helperNeeded(1) == "Preen's helper is needed to quarantine it.")
        #expect(ProtectText.helperNeeded(2) == "Preen's helper is needed to quarantine these.")
    }

    /// A confirmation of the helper's plan on screen, with the given owner check.
    private func asking(_ e: ScriptedEngine, _ check: any OwnerCheck) async -> ProtectionModel {
        let m = await ran(e)
        m.ownerCheck = check
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        e.script("protect_root_execute", [.event(.protectRootExecuteDone(ProtectRootExecuteDoneEvent(requestID: "x", done: 2)))])
        await m.planWithHelper()
        return m
    }

    @Test(arguments: [OwnerCheckResult.refused, .cancelled, .unavailable])
    func noRootRunWithoutTheOwnerCheck(result: OwnerCheckResult) async {
        let e = ScriptedEngine()
        let check = FakeOwnerCheck(result)
        let m = await asking(e, check)
        await m.confirmWithHelper()
        #expect(rootRuns(e).isEmpty && m.phase == .confirming && m.rootPlan?.plan == "rp1")
        #expect(m.ownerLine == result.line && !m.askingOwner && !m.helperBusy)
        #expect(check.reasons == [OwnerText.removalOf(2)])
        check.result = .approved
        await m.confirmWithHelper()
        #expect(rootRuns(e) == ["rp1"] && m.phase == .done && m.ownerLine == nil)
    }

    @Test func nothingIsSentBeforeTheAnswerAndASecondPressDoesNothing() async {
        let e = ScriptedEngine()
        let check = HeldOwnerCheck()
        let m = await asking(e, check)
        let first = Task { await m.confirmWithHelper() }
        await check.asked()
        await m.confirmWithHelper()
        #expect(rootRuns(e).isEmpty && m.phase == .confirming && m.askingOwner && check.count == 1)
        check.gate.open()
        await first.value
        #expect(rootRuns(e) == ["rp1"] && check.count == 1 && !m.askingOwner)
    }

    @Test(arguments: [false, true]) func aPlanGoneWhileTheQuestionIsOpenDoesNotRun(replaced: Bool) async {
        let e = ScriptedEngine()
        let check = HeldOwnerCheck()
        let m = await asking(e, check)
        let first = Task { await m.confirmWithHelper() }
        await check.asked()
        m.cancelPlan()
        if replaced {
            e.script("protect_root_plan", [rootPlan([rootB], plan: "rp2")])
            await m.planWithHelper()
        }
        check.gate.open()
        await first.value
        #expect(rootRuns(e).isEmpty && m.ownerLine == nil)
        #expect(replaced ? m.phase == .confirming && m.rootPlan?.plan == "rp2" : m.phase == .done)
    }

    @Test func cancelPlanClearsTheRootPlan() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        e.script("protect_root_plan", [rootPlan([rootB])])
        await m.planWithHelper()
        #expect(m.phase == .confirming && m.rootPlan != nil)
        m.cancelPlan()
        #expect(m.phase == .done && m.rootPlan == nil && m.plan == nil)
        await m.confirmWithHelper()
        #expect(rootRuns(e).isEmpty)
    }

    @Test func decodesRootEventsLeniently() throws {
        let plan = #"""
        {"type":"protect_root_plan_done","request_id":"1","plan":"rp","expires_in":60,"items":[{"finding_id":"b","path":"/p","target":"/t","size":5,"bundle":true,"stops":["/s"],"turn_off":"/l.plist","line":"ok"},{"finding_id":"c","path":"/q","refused":"brand-new-code","line":"no","extra":1}]}
        """#
        guard case .protectRootPlanDone(let p) = try EngineEvent.decode(line: Data(plan.utf8)) else {
            Issue.record("not a root plan"); return
        }
        #expect(p.items.count == 2 && p.items[0].bundle && p.items[0].turnOff == "/l.plist" && p.items[0].refused == nil)
        #expect(p.items[1].refused == "brand-new-code" && p.items[1].stops.isEmpty && p.runs.count == 1)
        let result = #"{"type":"protect_root_result","request_id":"1","finding_id":"b","path":"/p","state":"brand-new-state","line":"x"}"#
        let r = try EngineEvent.decode(line: Data(result.utf8))
        #expect(!r.isTerminal)
        guard case .protectRootResult(let rr) = r else { Issue.record("not a root result"); return }
        #expect(rr.state == "brand-new-state" && rr.steps.isEmpty && rr.record == nil)
        let done = #"{"type":"protect_root_execute_done","request_id":"1","dry_run":false,"done":1,"refused":0,"failed":2}"#
        let d = try EngineEvent.decode(line: Data(done.utf8))
        #expect(d.isTerminal && d == .protectRootExecuteDone(ProtectRootExecuteDoneEvent(requestID: "1", done: 1, failed: 2)))
    }

    // MARK: Stop the helper's plan, and the stale plan line

    private func cancels(_ e: ScriptedEngine) -> [String] {
        e.requests.compactMap { if case .cancel(let t) = $0 { t } else { nil } }
    }

    /// Stops as soon as the model holds the call id: a stop before that does nothing.
    private func stopWhenReady(_ m: ProtectionModel, _ e: ScriptedEngine) async {
        let end = ContinuousClock.now + testWaitLimit
        while ContinuousClock.now < end {
            await m.stop()
            if !cancels(e).isEmpty { return }
            try? await Task.sleep(for: .milliseconds(2))
        }
        Issue.record("timed out waiting for the run to be stopped")
    }

    private func cancelledEvent() -> EngineEvent {
        .error(ErrorEvent(requestID: "x", code: "cancelled", message: "cancelled"))
    }

    @Test func stopCancelsTheHelperPlan() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        let ticked = m.ticked, kept = m.kept, ids = m.helperIDs
        e.script("protect_root_plan", [.hold])
        e.onCancel = [cancelledEvent()]
        let t = Task { await m.planWithHelper() }
        await waitUntil("the helper plan") { m.phase == .planning && !rootPlans(e).isEmpty }
        await stopWhenReady(m, e)
        await t.value
        let planIndex = e.requests.firstIndex { if case .protectRootPlan = $0 { true } else { false } }
        #expect(cancels(e) == ["c\((planIndex ?? -1) + 1)"])
        #expect(m.phase == .done && m.rootPlan == nil && !m.helperBusy && !m.isStopping)
        #expect(m.ticked == ticked && m.kept == kept && m.helperIDs == ids)
    }

    @Test func stopDuringTheHelperPlanShowsNoError() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        e.script("protect_root_plan", [.hold])
        e.onCancel = [cancelledEvent()]
        let t = Task { await m.planWithHelper() }
        await waitUntil("the helper plan") { m.phase == .planning && !rootPlans(e).isEmpty }
        await stopWhenReady(m, e)
        await t.value
        if case .failed = m.phase { Issue.record("the stop showed an error") }
        #expect(m.phase == .done)
        // The helper's plan can be asked for again.
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        await m.planWithHelper()
        #expect(m.phase == .confirming)
    }

    @Test func stopTwiceSendsOneCancel() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        e.script("protect_root_plan", [.hold])
        let t = Task { await m.planWithHelper() }
        await waitUntil("the helper plan") { m.phase == .planning && !rootPlans(e).isEmpty }
        await stopWhenReady(m, e)
        await m.stop()
        #expect(cancels(e).count == 1 && m.isStopping)
        e.push(cancelledEvent())
        e.finishHeld()
        await t.value
        #expect(m.phase == .done && !m.isStopping)
    }

    @Test func anExpiredRootPlanShowsTheStaleLine() async {
        for code in ["unknown-session", "unknown-plan", "plan-expired", "plan-used"] {
            let e = ScriptedEngine()
            let m = await ran(e)
            e.script("protect_root_plan", [rootPlan([rootB, rootC])])
            e.script("protect_root_execute", [.event(.error(ErrorEvent(requestID: "x", code: code, message: "engine words")))])
            await m.planWithHelper()
            await m.confirmWithHelper()
            #expect(m.phase == .failed(ProtectText.stale), "\(code)")
            #expect(m.rootPlan == nil)
        }
    }

    @Test func aPersonPlanThatExpiredShowsTheStaleLine() async {
        for code in ["unknown-session", "plan-expired", "plan-used", "unknown-plan"] {
            let e = ScriptedEngine()
            e.script("protect_execute", [.event(.error(ErrorEvent(requestID: "x", code: code, message: "engine words")))])
            let m = await planned(e)
            await m.confirm()
            #expect(m.phase == .failed(ProtectText.stale), "\(code)")
        }
    }

    @Test func anotherRootExecuteErrorShowsItsOwnLine() async {
        let e = ScriptedEngine()
        let m = await ran(e)
        e.script("protect_root_plan", [rootPlan([rootB, rootC])])
        e.script("protect_root_execute", [.event(.error(ErrorEvent(requestID: "x", code: "busy", message: "The helper is busy.")))])
        await m.planWithHelper()
        await m.confirmWithHelper()
        #expect(m.phase == .failed("The helper is busy."))
    }
}

/// An owner check that answers yes only when the test opens its gate.
private final class HeldOwnerCheck: OwnerCheck, @unchecked Sendable {
    let gate = Gate()
    private let lock = NSLock()
    private var _count = 0
    var count: Int { lock.withLock { _count } }
    @MainActor func asked() async { await waitUntil("the first request") { self.count > 0 } }
    func confirm(reason: String) async -> OwnerCheckResult {
        lock.withLock { _count += 1 }
        await gate.wait()
        return .approved
    }
}
