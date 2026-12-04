import Foundation
import Testing
@testable import PreenKit

// Removal with the helper (brief 2d-2b). The engine is a script: nothing is read, moved or deleted.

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
private func model(_ e: ScriptedEngine, caps: [String] = ["protect", "protect-root"], ready: Bool = true) async -> ProtectionModel {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
    await app.start()
    let m = ProtectionModel(app: app, client: e)
    m.helperReady = ready
    helperKeep.append(app); helperKeep.append(m)
    return m
}

/// A model after a scan and the person's plan, with `b` and `c` needing the helper.
@MainActor
private func planned(_ e: ScriptedEngine, caps: [String] = ["protect", "protect-root"], ready: Bool = true) async -> ProtectionModel {
    e.script("protect_scan", [scanStep()])
    e.script("protect_plan", [personPlan()])
    let m = await model(e, caps: caps, ready: ready)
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
        e2.script("protect_scan", [scanStep()])
        let none = await model(e2)
        await none.scan()
        #expect(none.helperIDs.isEmpty && !none.canRemoveWithHelper)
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

    @Test func rootConfirmationTextCountsOnlyItemsThatRun() {
        let refused = ProtectRootPlanItem(findingID: "z", path: "/x/z", target: "/x/z", size: 9_999, refused: "apple", line: "Part of macOS")
        let dupStop = ProtectRootPlanItem(findingID: "d", path: "/Library/D/d", target: "/Library/D", size: 100,
                                          stops: ["/Applications/Two.app/Contents/MacOS/Two"], line: "")
        let two = ProtectText.helperConfirmation(ProtectRootPlanDoneEvent(plan: "rp", items: [rootB, refused, dupStop]))
        #expect(two[0] == "Remove 2 items with the helper?")
        #expect(two[1] == "Two.app, D")
        #expect(two[2] == "Total size: " + SizeText.format(300))
        #expect(two[3] == "They are moved to the Trash. You can put them back from Preen's list of moves.")
        #expect(two[4] == "These programs will be stopped: Two")
        #expect(two[5] == "1 background item will be switched off.")
        #expect(two.count == 6)

        let one = ProtectText.helperConfirmation(ProtectRootPlanDoneEvent(plan: "rp", items: [rootC, refused]))
        #expect(one[0] == "Remove 1 item with the helper?")
        #expect(one[1] == "Three")
        #expect(one[4] == "These programs will be stopped: three")
        #expect(one.count == 5)

        let many = (1...7).map { ProtectRootPlanItem(findingID: "\($0)", target: "/a/n\($0)", turnOff: "/L/\($0).plist") }
        let lines = ProtectText.helperConfirmation(ProtectRootPlanDoneEvent(plan: "rp", items: many))
        #expect(lines[1] == "n1, n2, n3, n4, n5 and 2 more")
        #expect(lines.last == "7 background items will be switched off.")

        #expect(ProtectText.helperItems(1) == "1 item needs Preen's helper.")
        #expect(ProtectText.helperItems(3) == "3 items need Preen's helper.")
        #expect(ProtectText.helperNeeded == "Preen's helper is needed to remove these.")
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
}
