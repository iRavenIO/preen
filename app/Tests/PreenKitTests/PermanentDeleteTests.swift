import Foundation
import Testing
@testable import PreenKit

// The choice to delete permanently: decoding, the rules of the choice, the plan
// and execute requests, and the confirmation. All against the scripted engine.

private final class SpyStore: PreferenceStore, @unchecked Sendable {
    private let lock = NSLock()
    private var keys: [String] = []
    func bool(forKey key: String) -> Bool { false }
    func set(_ value: Bool, forKey key: String) { lock.withLock { keys.append(key) } }
    var written: [String] { lock.withLock { keys } }
}

private func permItem(_ id: String, remove: String = "trash", risk: String = "review", good: Bool = false,
                      size: Int64 = 100, group: String = "g1") -> ItemBody {
    var i = item(id, group: group, risk: risk, size: size, pre: true)
    i.remove = remove
    i.canDeletePermanently = good
    return i
}

private func permPlan(_ actions: [(String, String)], totals: [PlanTotal], apps: [PlanAppTotal] = [],
                      removal: String = "delete-permanently", rejected: [RejectedBody] = []) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                                     accepted: actions.map { AcceptedBody(item: $0.0, action: $0.1) },
                                     rejected: rejected, removal: removal, totals: totals, apps: apps)))
}

/// A scanned model that offers the choice. `a` and `b` can go for good, `r` goes to the Trash.
@MainActor
private func scannedPermanent(developerMode: Bool = false, supports: Bool = true,
                              clock: Clock = Clock()) async -> (ModuleModel, ScriptedEngine, Clock) {
    let e = ScriptedEngine()
    let list = [permItem("a", good: true, size: 100), permItem("b", good: true, size: 200),
                permItem("r", size: 50), permItem("c", remove: "delete", risk: "safe", size: 10)]
    e.script("scan", scanSteps(list, groups: [group("g1", items: 4, size: 360)]))
    let m = makeModel(e, clock: clock, developerMode: developerMode, supportsPermanentDelete: supports)
    await m.scan()
    return (m, e, clock)
}

private let threeTotals = [PlanTotal(action: "delete-permanently", items: 2, bytes: 300),
                           PlanTotal(action: "trash", items: 1, bytes: 50),
                           PlanTotal(action: "delete", items: 1, bytes: 10)]
private let threeActions = [("a", "delete-permanently"), ("b", "delete-permanently"), ("r", "trash"), ("c", "delete")]

@MainActor
@Suite(.timeLimit(.minutes(2))) struct PermanentDecodeTests {
    private func decode<T: Decodable>(_ json: String, as: T.Type = T.self) throws -> T {
        try JSONDecoder().decode(T.self, from: Data(json.utf8))
    }

    @Test func aPermanentPlanReadyDecodesWithItsTotalsAndApps() throws {
        let p: PlanReadyEvent = try decode("""
        {"type":"plan_ready","request_id":"p","plan":"P","accepted":[{"item":"a","action":"delete-permanently"},{"item":"b","action":"trash"}],
         "rejected":[],"removal":"delete-permanently",
         "totals":[{"action":"delete-permanently","items":2,"bytes":130},{"action":"trash","items":2,"bytes":60}],
         "apps":[{"key":"k1","name":"Foo","delete_items":1,"delete_bytes":10,"trash_items":1,"trash_bytes":20},
                 {"key":"","name":"","shared":true,"delete_items":0,"delete_bytes":0,"trash_items":1,"trash_bytes":40}]}
        """)
        #expect(p.removal == "delete-permanently")
        #expect(p.permanentItems == 2 && p.permanentBytes == 130)
        #expect(p.trashCount == 2 && p.trashBytes == 60)
        #expect(p.apps.count == 2 && p.apps[0].name == "Foo" && p.apps[0].deleteItems == 1 && p.apps[0].trashBytes == 20)
        #expect(p.apps[1].shared && p.apps[1].trashCount == 1 && p.apps[1].trashBytes == 40)
        #expect(PermanentFacts(plan: p).shared?.trashBytes == 40)
    }

    @Test func aTrashPlanReadyHasNoRemovalTotalsOrApps() throws {
        let p: PlanReadyEvent = try decode(#"{"type":"plan_ready","request_id":"p","plan":"P","accepted":[{"item":"a","action":"trash"}],"rejected":[]}"#)
        #expect(p.removal == "" && p.totals.isEmpty && p.apps.isEmpty && p.permanentItems == 0)
    }

    @Test func theCountIsTheEnginesTotalAndNotTheRows() throws {
        // Three rows say delete-permanently, the engine counted 2: the count is 2.
        let p = PlanReadyEvent(requestID: "x", plan: "p", accepted: ["a", "b", "c"].map { AcceptedBody(item: $0, action: "delete-permanently") },
                               removal: "delete-permanently", totals: [PlanTotal(action: "delete-permanently", items: 2, bytes: 5)])
        #expect(p.permanentItems == 2)
    }

    @Test func anItemResultAndSummaryAndHelloCarryTheNewFields() throws {
        let i: ItemBody = try decode(#"{"id":"a","path":"/p","risk":"review","remove":"trash","can_delete_permanently":true}"#)
        #expect(i.canDeletePermanently)
        let old: ItemBody = try decode(#"{"id":"a","path":"/p","risk":"review","remove":"trash"}"#)
        #expect(!old.canDeletePermanently)
        let r: ResultEvent = try decode(#"{"type":"result","request_id":"x","item":"a","path":"/p","state":"deleted","action":"delete-permanently","detail":"would delete permanently","dry_run":true}"#)
        #expect(r.action == "delete-permanently" && r.detail == "would delete permanently")
        let plain: ResultEvent = try decode(#"{"type":"result","request_id":"x","item":"a","path":"/p","state":"deleted"}"#)
        #expect(plain.action == "")
        let s: SummaryBody = try decode(#"{"deleted":3,"freed_bytes":300,"deleted_permanently":2,"deleted_permanently_bytes":250}"#)
        #expect(s.deletedPermanently == 2 && s.deletedPermanentlyBytes == 250)
        let h: HelloEvent = try decode(#"{"type":"hello","request_id":"h","protocol":1,"version":"1","capabilities":["memory","delete-permanently"]}"#)
        #expect(h.capabilities.contains("delete-permanently"))
    }

    @Test func theRequestsCarryTheRemovalOnlyWhenItIsPermanent() throws {
        func json(_ r: EngineRequest) throws -> [String: Any] {
            try JSONSerialization.jsonObject(with: r.encoded(id: "1")) as! [String: Any]
        }
        let trashPlan = try json(.plan(session: "s", items: ["a"], confirmed: [:]))
        #expect(trashPlan["removal"] == nil)
        let permPlan = try json(.plan(session: "s", items: ["a"], confirmed: [:], removal: .deletePermanently))
        #expect(permPlan["removal"] as? String == "delete-permanently")
        let trashRun = try json(.execute(plan: "p", dryRun: false))
        #expect(trashRun["removal"] == nil && trashRun["confirmed_permanent"] == nil && trashRun["dry_run"] as? Bool == false)
        let permRun = try json(.execute(plan: "p", dryRun: false, removal: .deletePermanently, confirmedPermanent: 2))
        #expect(permRun["removal"] as? String == "delete-permanently" && permRun["confirmed_permanent"] as? Int == 2)
        let zero = try json(.execute(plan: "p", dryRun: false, removal: .deletePermanently, confirmedPermanent: 0))
        #expect(zero["confirmed_permanent"] as? Int == 0)
    }

    @Test func theReasonOfAPermanentDeleteHasItsWords() {
        #expect(ResultText.sentence("not-removable") != nil)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct PermanentChoiceTests {
    @Test func theChoiceStartsAtTheTrashAndIsHiddenWithoutTheCapability() async {
        let (m, _, _) = await scannedPermanent()
        #expect(m.removal == .trash && !m.choosesPermanent && m.canChangeRemoval)
        let (old, _, _) = await scannedPermanent(supports: false)
        #expect(!old.supportsPermanentDelete && !old.canChangeRemoval)
        #expect(!old.setRemoval(.deletePermanently) && old.removal == .trash && !old.choosesPermanent)
    }

    @Test func theCapabilityComesFromTheHello() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: ["delete-permanently"]))
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        let app = AppModel(client: e)
        await app.start()
        #expect(app.modules[0].supportsPermanentDelete)
        let e2 = ScriptedEngine()
        e2.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: ["memory"]))
        e2.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        let app2 = AppModel(client: e2)
        await app2.start()
        #expect(!app2.modules[0].supportsPermanentDelete)
    }

    @Test func theChoiceIsTheSameInEveryMode() async {
        let (off, _, _) = await scannedPermanent(developerMode: false)
        let (on, _, _) = await scannedPermanent(developerMode: true)
        #expect(off.setRemoval(.deletePermanently) && off.choosesPermanent)
        #expect(on.setRemoval(.deletePermanently) && on.choosesPermanent)
    }

    @Test func aNewScanAndAStartOverPutItBackToTheTrash() async {
        let (m, e, _) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("scan", scanSteps([permItem("a")], groups: [group("g1", items: 1, size: 100)]))
        await m.scan()
        #expect(m.removal == .trash)
        m.setRemoval(.deletePermanently)
        m.startOver()
        #expect(m.removal == .trash)
    }

    @Test func aChangeOfModuleResetsIt() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            modules: [HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "developer", title: "Developer")],
            capabilities: ["delete-permanently"]))
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        e.script("scan", scanSteps([permItem("a")], groups: [group("g1", items: 1, size: 100)]))
        let app = AppModel(client: e)
        await app.start()
        let m = app.modules[0]
        await m.scan()
        #expect(m.setRemoval(.deletePermanently))
        app.selectedModuleID = "developer"
        #expect(m.removal == .trash)
        app.selectedModuleID = "cleanup"
        #expect(m.removal == .trash)
    }

    @Test func aDryRunKeepsItAndARealRunResetsIt() async {
        // Dry run (developer mode): the choice survives it.
        let (m, e, _) = await scannedPermanent(developerMode: true)
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        e.script("execute", [runDone(SummaryBody(deleted: 4, dryRun: true))])
        await m.clean()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.dryRun && m.removal == .deletePermanently)
        // A real run: it ends back at the Trash.
        let (m2, e2, clock) = await scannedPermanent()
        m2.setRemoval(.deletePermanently)
        e2.script("plan", [permPlan(threeActions, totals: threeTotals)])
        e2.script("execute", [runDone(SummaryBody(deleted: 4))])
        await m2.clean()
        clock.advance(1)
        await m2.confirmPlan()
        guard case .done = m2.state else { Issue.record("not done: \(m2.state)"); return }
        #expect(m2.removal == .trash)
    }

    @Test func aFailedOrInterruptedRealRunResetsIt() async {
        let (m, e, clock) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        e.script("execute", [errorStep("no")])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(m.removal == .trash)
        let (m2, e2, clock2) = await scannedPermanent()
        m2.setRemoval(.deletePermanently)
        e2.script("plan", [permPlan(threeActions, totals: threeTotals)])
        e2.script("execute", [result("a", "deleted", dry: false), .fail(.badEvent("x"))])
        await m2.clean()
        clock2.advance(1)
        await m2.confirmPlan()
        guard case .interrupted = m2.state else { Issue.record("not interrupted: \(m2.state)"); return }
        #expect(m2.removal == .trash)
    }

    @Test func theChoiceIsNeverWrittenAnywhere() async {
        let spy = SpyStore()
        let e = ScriptedEngine()
        e.script("scan", scanSteps([permItem("a", good: true)], groups: [group("g1", items: 1, size: 100)]))
        let m = ModuleModel(id: "cleanup", title: "C", client: e, preferences: Preferences(store: spy), supportsPermanentDelete: true)
        await m.scan()
        m.setRemoval(.deletePermanently)
        m.setRemoval(.trash)
        m.setRemoval(.deletePermanently)
        m.startOver()
        #expect(spy.written.isEmpty)
        m.preferences.developerMode = true
        #expect(spy.written == [Preferences.developerModeKey])
    }

    @Test func theChoiceIsLockedWhileAQuestionIsOpenOrARunGoes() async {
        let (m, e, clock) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        await m.clean()
        guard case .confirmPermanent = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(!m.canChangeRemoval && !m.setRemoval(.trash) && m.removal == .deletePermanently)
        e.script("execute", [.hold])
        clock.advance(1)
        let t = Task { await m.confirmPlan() }
        await waitUntil("the execute request") { e.requests.contains { $0.type == "execute" } }
        #expect(!m.canChangeRemoval && !m.setRemoval(.trash))
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 4))))
        e.finishHeld()
        await finish(t)
    }

    @Test func aChangeOfDeveloperModeClosesTheQuestion() async {
        // The question of a Trash run is closed by a change of developer mode, as before.
        let (m, e, _) = await scannedPermanent()
        await m.clean()
        #expect(m.cleanPrompt != nil)
        m.preferences.developerMode = true
        #expect(m.cleanPrompt == nil)
        #expect(!e.requests.contains { $0.type == "plan" || $0.type == "execute" })
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct PermanentRunTests {
    private func executes(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0.type == "execute" } }
    private func plans(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0.type == "plan" } }

    @Test func aRealPermanentRunPlansWithTheRemovalAndShowsItsOwnConfirmation() async {
        let (m, e, _) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        await m.clean()
        // No question before the plan, and the plan asked for the permanent removal.
        #expect(m.cleanPrompt == nil)
        #expect(plans(e) == [.plan(session: "s1", items: ["a", "b", "r", "c"], confirmed: [:], removal: .deletePermanently)])
        guard case .confirmPermanent(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(executes(e).isEmpty)
        #expect(m.isBusy)
        #expect(p.count == 2 && p.bytes == 300 && p.trashCount == 1 && p.trashBytes == 50 && p.plainCount == 1)
        #expect(p.title == "Delete 3 items (310 bytes) permanently?")
        #expect(p.warning == "This cannot be undone. The Trash keeps no copy.")
        #expect(p.lines.contains("These still go to the Trash: 1 item, 50 bytes."))
        #expect(p.lines.contains("1 item (10 bytes) is deleted. It does not go to the Trash and cannot be put back."))
        #expect(!p.lines.contains { $0.contains("never deleted directly") })
        #expect(p.rows.map(\.kind) == [.forGood, .forGood, .trash, .deleted])
        #expect(p.buttonLabel == "Delete 310 bytes Permanently")
    }

    @Test func nothingIsSentBeforeTheArmedAnswerAndTheCountIsTheEngines() async {
        let (m, e, clock) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        // The engine counts 2 for good, whatever the rows say.
        e.script("plan", [permPlan([("a", "delete-permanently"), ("b", "delete-permanently"), ("r", "delete-permanently")],
                                   totals: [PlanTotal(action: "delete-permanently", items: 2, bytes: 300)])])
        e.script("execute", [runDone(SummaryBody(deleted: 2, freedBytes: 300, deletedPermanently: 2, deletedPermanentlyBytes: 300))])
        await m.clean()
        await m.confirmPlan()
        #expect(executes(e).isEmpty && !m.canConfirmPlan)
        clock.advance(1)
        #expect(m.canConfirmPlan)
        await m.confirmPlan()
        #expect(executes(e) == [.execute(plan: "p1", dryRun: false, removal: .deletePermanently, confirmedPermanent: 2)])
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!r.dryRun && r.deletedPermanently == 2 && r.deletedPermanentlyBytes == 300 && r.deletedPlain == 0)
    }

    @Test func backDropsThePlanAndSendsNothingAndANewChoiceMakesANewPlan() async {
        let (m, e, clock) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        await m.clean()
        m.backFromPlan()
        #expect(m.state == .results && executes(e).isEmpty)
        clock.advance(1)
        await m.confirmPlan()
        #expect(executes(e).isEmpty)
        // The choice can change again, and the next plan is a Trash plan.
        #expect(m.setRemoval(.trash))
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p2", accepted: [AcceptedBody(item: "a", action: "trash")])))])
        e.script("execute", [runDone(SummaryBody(trashed: 1))])
        await m.clean()
        clock.advance(1)
        await m.confirmClean()
        #expect(plans(e).count == 2)
        if case .plan(_, _, _, let removal) = plans(e)[1] { #expect(removal == .trash) } else { Issue.record("no plan") }
    }

    @Test func aTrashRunSendsNoRemovalAndNoCount() async {
        let (m, e, clock) = await scannedPermanent()
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "trash")])))])
        e.script("execute", [runDone(SummaryBody(trashed: 1))])
        await m.clean()
        clock.advance(1)
        await m.confirmClean()
        #expect(executes(e) == [.execute(plan: "p1", dryRun: false, removal: .trash, confirmedPermanent: nil)])
        #expect(plans(e) == [.plan(session: "s1", items: ["a", "b", "r", "c"], confirmed: [:], removal: .trash)])
    }

    @Test func aDryRunOfAPermanentPlanAsksNothingAndSendsNoCount() async {
        let (m, e, _) = await scannedPermanent(developerMode: true)
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        e.script("execute", [result("a", "deleted", dry: true), runDone(SummaryBody(deleted: 4, dryRun: true))])
        await m.clean()
        #expect(plans(e).count == 1)
        #expect(executes(e) == [.execute(plan: "p1", dryRun: true, removal: .deletePermanently, confirmedPermanent: nil)])
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.dryRun)
    }

    @Test func aPlanOfTheOtherKindIsNeverShownOrRun() async {
        let (m, e, _) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        // The engine answers a permanent request with a Trash plan.
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "trash")])))])
        await m.clean()
        guard case .failed(let msg, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(msg.contains("Nothing was removed") && executes(e).isEmpty)
        // And a permanent plan for a Trash request.
        let (m2, e2, _) = await scannedPermanent()
        e2.script("plan", [permPlan(threeActions, totals: threeTotals)])
        await m2.clean()
        // A Trash run asks its question first; the plan is requested after it.
        #expect(m2.cleanPrompt != nil)
        #expect(e2.requests.filter { $0.type == "plan" }.isEmpty)
    }

    @Test func developerModeAndTheChoiceCloseTheOpenConfirmationAndSendNothing() async {
        let (m, e, _) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        await m.clean()
        m.preferences.developerMode = true
        #expect(m.state == .results && executes(e).isEmpty)
        // A reset of the choice (a module change) closes it too.
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        m.dryRun = false
        await m.clean()
        guard case .confirmPermanent = m.state else { Issue.record("not confirming: \(m.state)"); return }
        m.resetRemoval()
        #expect(m.state == .results && m.removal == .trash && executes(e).isEmpty)
    }

    @Test func theEnginesRefusalsAreShownAndNothingStaysOnTop() async {
        let (m, e, clock) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        e.script("execute", [.event(.error(ErrorEvent(requestID: "x", code: "confirm-mismatch", message: "The count does not match this plan. Nothing was run.")))])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .failed(let msg, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(msg.contains("count does not match") && m.cleanPrompt == nil && m.removal == .trash)
    }

    @Test func aPlanThatExpiredReturnsToTheListWithNoRun() async {
        let (m, e, clock) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        e.script("execute", [.event(.error(ErrorEvent(requestID: "x", code: "plan-expired", message: "old")))])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        #expect(m.state == .results && m.planNotice != nil)
    }

    @Test func leftOutItemsAreListedWithTheirReason() async {
        let (m, e, _) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan([("a", "delete-permanently")], totals: [PlanTotal(action: "delete-permanently", items: 1, bytes: 100)],
                                   rejected: [RejectedBody(item: "r", reason: "owner-running", detail: "quit Mail (running)")])])
        await m.clean()
        guard case .confirmPermanent(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.left.count == 1 && p.left[0].reason == "owner-running" && !p.left[0].text.isEmpty)
        #expect(p.title == "Delete 1 item (100 bytes) permanently?")
    }

    @Test func aPlanThatDeletesNothingForGoodSaysSo() async {
        let (m, e, clock) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan([("r", "trash")], totals: [PlanTotal(action: "trash", items: 1, bytes: 50)])])
        await m.clean()
        guard case .confirmPermanent(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.count == 0 && p.title == "Nothing here is deleted permanently" && p.warning.isEmpty && p.buttonLabel == "Clean")
        // The engine's count is none: zero is sent, which the engine accepts for a plan with no permanent item.
        e.script("execute", [runDone(SummaryBody(trashed: 1))])
        clock.advance(1)
        await m.confirmPlan()
        #expect(executes(e) == [.execute(plan: "p1", dryRun: false, removal: .deletePermanently, confirmedPermanent: 0)])
    }

    @Test func aSheetThatDeletesNothingForGoodStillWarnsAboutCachesTheTrashAndTools() async {
        let e = ScriptedEngine()
        var cache = permItem("c", remove: "delete", risk: "safe", size: 10); cache.group = "g1"
        var trashGroup = permItem("t", remove: "delete", risk: "review", size: 20); trashGroup.group = "trash"
        let cmd = permItem("m", remove: "command", risk: "review", size: 30)
        let list = [cache, trashGroup, cmd, permItem("r", size: 50)]
        e.script("scan", scanSteps(list, groups: [group("g1", items: 4, size: 110)]))
        let m = makeModel(e, developerMode: false, supportsPermanentDelete: true)
        await m.scan()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan([("c", "delete"), ("t", "delete"), ("m", "command"), ("r", "trash")],
                                   totals: [PlanTotal(action: "delete", items: 2, bytes: 30), PlanTotal(action: "command", items: 1, bytes: 30),
                                            PlanTotal(action: "trash", items: 1, bytes: 50)])])
        await m.clean()
        guard case .confirmPermanent(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.count == 0)
        #expect(p.lines.contains("1 item (10 bytes) is deleted. It does not go to the Trash and cannot be put back."))
        #expect(p.lines.contains("The Trash is emptied: 1 item (20 bytes). This cannot be undone."))
        #expect(p.lines.contains("1 item (30 bytes) is removed by its own tool. It does not go to the Trash and cannot be put back."))
        #expect(p.lines.contains("These still go to the Trash: 1 item, 50 bytes."))
    }

    @Test func aTrashRequestAnsweredWithAPermanentPlanOrPermanentActionsRunsNothing() async {
        // A permanent plan for a Trash request.
        let (m, e, clock) = await scannedPermanent()
        await m.clean()
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        clock.advance(1)
        await m.confirmClean()
        guard case .failed(let msg, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(msg.contains("Nothing was removed") && executes(e).isEmpty)
        // A Trash plan that carries a delete for good.
        let (m2, e2, clock2) = await scannedPermanent()
        await m2.clean()
        e2.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "delete-permanently")])))])
        clock2.advance(1)
        await m2.confirmClean()
        guard case .failed = m2.state else { Issue.record("not failed: \(m2.state)"); return }
        #expect(e2.requests.filter { $0.type == "execute" }.isEmpty)
    }

    @Test func theNeverAutoQuestionIsStillAskedBeforeAPermanentPlan() async {
        let e = ScriptedEngine()
        let clock = Clock()
        var never = permItem("n", risk: "never-auto", size: 1000); never.remove = "trash"
        e.script("scan", scanSteps([permItem("a", good: true), never], groups: [group("g1", items: 2, size: 1100)]))
        let m = makeModel(e, clock: clock, developerMode: false, supportsPermanentDelete: true)
        await m.scan()
        m.setRemoval(.deletePermanently)
        await m.clean()
        #expect(m.currentConfirmation?.itemID == "n" && m.cleanPrompt?.mode == .permanent)
        #expect(plans(e).isEmpty && executes(e).isEmpty)
        e.script("plan", [permPlan([("a", "delete-permanently"), ("n", "trash")],
                                   totals: [PlanTotal(action: "delete-permanently", items: 1, bytes: 100), PlanTotal(action: "trash", items: 1, bytes: 1000)])])
        clock.advance(1)
        await m.answerConfirmation(itemID: "n", yes: true)
        #expect(plans(e).count == 1)
        guard case .confirmPermanent = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(executes(e).isEmpty)
    }

    @Test func theEngineExitingWhileTheConfirmationIsOpenFailsAndRunsNothing() async {
        let (m, e, _) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        await m.clean()
        guard case .confirmPermanent = m.state else { Issue.record("not confirming: \(m.state)"); return }
        await m.engineDidExit(EngineExit(status: 3))
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        await m.confirmPlan()
        #expect(executes(e).isEmpty)
    }

    @Test func aModuleChangeWithTheConfirmationOpenClosesItAndSendsNothing() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            modules: [HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "developer", title: "Developer")],
            capabilities: ["delete-permanently"]))
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        e.script("scan", scanSteps([permItem("a", good: true)], groups: [group("g1", items: 1, size: 100)]))
        e.script("plan", [permPlan([("a", "delete-permanently")], totals: [PlanTotal(action: "delete-permanently", items: 1, bytes: 100)])])
        let app = AppModel(client: e)
        await app.start()
        let m = app.modules[0]
        await m.scan()
        m.setRemoval(.deletePermanently)
        await m.clean()
        guard case .confirmPermanent = m.state else { Issue.record("not confirming: \(m.state)"); return }
        app.selectedModuleID = "developer"
        #expect(m.state == .results && m.removal == .trash)
        #expect(!e.requests.contains { $0.type == "execute" })
    }

}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct PermanentReportTests {
    @Test func rowsSayWhatAPermanentCleanDoes() async {
        let (m, _, _) = await scannedPermanent()
        let a = m.items.first { $0.id == "a" }!, r = m.items.first { $0.id == "r" }!, c = m.items.first { $0.id == "c" }!
        #expect(m.permanentNote(for: a) == nil)
        m.setRemoval(.deletePermanently)
        #expect(m.permanentNote(for: a) == "Deleted permanently")
        #expect(m.permanentNote(for: r) == "Goes to the Trash")
        #expect(m.permanentNote(for: c) == nil)
    }

    @Test func theDoneReportSeparatesWhatWasDeletedForGood() {
        let rs = [ItemOutcome(itemID: "a", path: "/a", state: "deleted", reason: "", bytes: 100, trashedTo: "", action: "delete-permanently"),
                  ItemOutcome(itemID: "c", path: "/c", state: "deleted", reason: "", bytes: 10, trashedTo: ""),
                  ItemOutcome(itemID: "r", path: "/r", state: "trashed", reason: "", bytes: 50, trashedTo: "/t"),
                  ItemOutcome(itemID: "p", path: "/p", state: "failed", reason: "incomplete", bytes: 30, trashedTo: "",
                              detail: "part of it was deleted and cannot be put back; 2 entries are left", action: "delete-permanently")]
        var r = DoneReport(deleted: 2, trashed: 1, skipped: 0, failed: 1, freedBytes: 140, trashedBytes: 50, dryRun: false,
                           results: rs, rejections: [], freeBefore: nil, freeAfter: nil)
        r.deletedPermanently = 1; r.deletedPermanentlyBytes = 100
        #expect(r.resultsByState.map(\.state) == ["deleted", "deleted-permanently", "trashed", "failed"])
        #expect(r.deletedPlain == 1 && r.deletedPlainBytes == 40)
        #expect(r.partlyDeleted.map(\.itemID) == ["p"])
        #expect(r.partlyDeleted[0].reasonText.contains("cannot be put back"))
        // An incomplete result with nothing freed is "not deleted", not "partly deleted".
        var none = r
        none.results.append(ItemOutcome(itemID: "q", path: "/q", state: "failed", reason: "incomplete", bytes: 0, trashedTo: ""))
        #expect(none.partlyDeleted.map(\.itemID) == ["p"] && none.notDeleted.map(\.itemID) == ["q"])
    }

    @Test func theResultsOfARunKeepTheirAction() async {
        let (m, e, clock) = await scannedPermanent()
        m.setRemoval(.deletePermanently)
        e.script("plan", [permPlan(threeActions, totals: threeTotals)])
        e.script("execute", [.event(.result(ResultEvent(requestID: "x", item: "a", path: "/Users/t/a", state: "deleted", bytes: 100,
                                                         dryRun: false, action: "delete-permanently"))),
                             runDone(SummaryBody(deleted: 1, freedBytes: 100, deletedPermanently: 1, deletedPermanentlyBytes: 100))])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.results.first?.isPermanent == true && r.deletedPermanently == 1)
    }

    @Test func theWordsAreTheDesignsWords() {
        #expect(RemovalText.cannotBeUndone == "This cannot be undone. The Trash keeps no copy.")
        #expect(RemovalText.neverAutoStillTrash == "It goes to the Trash even though you chose Delete Permanently.")
        #expect(RemovalText.explanation.count < 120, "one line")
        let t = RemovalText.explanationDetail
        for word in ["Caches and logs are always deleted", "documents", "shared", "name-matched", "Finder", "administrator", "system files", "startup items", "Trash"] {
            #expect(t.contains(word), "missing: \(word)")
        }
    }
}
