import Foundation
import Testing
@testable import PreenKit

// What the window does with system items: decoding the recorded streams of the
// relay, the groups, the one confirmation, the Done screen. The engine is a script.

private func repoRootForRelay(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/rootrelay").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

private func ranExecute(_ e: ScriptedEngine) -> Bool {
    e.requests.contains { if case .execute = $0 { true } else { false } }
}

private func sysItem(_ id: String, group: String = "system-caches", size: Int64 = 8192, path: String? = nil) -> ItemBody {
    ItemBody(id: id, path: path ?? "/Library/Caches/com.example.\(id)", rule: "cleanup.\(group)", module: "cleanup", group: group,
             title: "System \(id)", risk: "review", remove: "trash", preselected: false, sizeOnDisk: size, nominalSize: size, by: "administrator")
}

private let sysRestore = RestoreFacts(available: true, entries: 3, bytes: 8192, attributes: false)

/// A plan of the person's item `a` and the system items `r1` and `r2`, as the engine makes it.
private func rootPlanStep(own: Int64 = 4096, rootItems: [String] = ["r1", "r2"]) -> Step {
    var accepted = [AcceptedBody(item: "a", action: "delete")]
    var dry: [RootDryLine] = []
    for id in rootItems {
        accepted.append(AcceptedBody(item: id, action: "trash", by: "administrator", restore: sysRestore))
        dry.append(RootDryLine(item: id, path: "/Library/Caches/com.example.\(id)", state: "trashed", bytes: 8192,
                               trashedTo: "/Users/person/.Trash/com.example.\(id)", restore: sysRestore))
    }
    return .event(.planReady(PlanReadyEvent(requestID: "x", plan: "P1", accepted: accepted,
        expiresInSeconds: 600,
        administrator: RootPlanPart(items: rootItems.count, bytes: Int64(rootItems.count) * 8192, dry: dry),
        person: PersonPlanPart(items: 1, bytes: own))))
}

private func rootResult(_ id: String, _ state: String, reason: String = "", detail: String = "", record: String = "") -> Step {
    .event(.result(ResultEvent(requestID: "x", item: id, path: "/Library/Caches/com.example.\(id)", state: state, reason: reason,
                               bytes: state == "trashed" ? 8192 : 0, dryRun: false,
                               trashedTo: state == "trashed" ? "/Users/person/.Trash/com.example.\(id)" : "", detail: detail,
                               by: "administrator", restore: sysRestore, record: record)))
}

@MainActor
private func systemScan(_ e: ScriptedEngine, clock: Clock = Clock(), groups: [GroupBody]? = nil) async -> ModuleModel {
    e.script("scan", scanSteps([
        item("a", group: "user-logs", size: 4096), sysItem("r1"), sysItem("r2", group: "system-logs"),
    ], groups: groups ?? [
        group("user-logs", items: 1, size: 4096),
        group("system-caches", items: 1, size: 8192),
        group("system-logs", items: 1, size: 8192),
    ]))
    let m = makeModel(e, clock: clock, developerMode: false)
    await m.scan()
    return m
}

@MainActor
struct RootModelTests {
    // MARK: Decoding

    @Test func everyRecordedLineOfTheRelayDecodes() throws {
        let root = try #require(repoRootForRelay(), "repo root not found")
        let dir = root.appendingPathComponent("core/serve/testdata/rootrelay")
        let files = try FileManager.default.contentsOfDirectory(atPath: dir.path).filter { $0.hasSuffix(".out.jsonl") }.sorted()
        #expect(files.count >= 20)
        var calls = 0, systemItems = 0, adminPlans = 0, adminRuns = 0, needsHelper = 0, tooLarge = 0, states = 0, restores = 0
        for f in files {
            let text = try String(contentsOf: dir.appendingPathComponent(f), encoding: .utf8)
            for line in text.split(separator: "\n") where !line.isEmpty && !line.hasPrefix("#") {
                let data = Data(line.replacingOccurrences(of: "$RSESSION", with: "R1").utf8)
                if let c = RootCall(line: data) { calls += 1; #expect(!c.call.isEmpty && !c.op.isEmpty); continue }
                let type = (HelperWire.head(data)?.type) ?? ""
                if type == "root_moves" || type == "root_restore_done" { continue }
                let ev = try EngineEvent.decode(line: data)
                if case .unknown(let t, _) = ev { Issue.record("\(f): unknown type \(t)") }
                switch ev {
                case .item(let i) where i.item.isSystem:
                    systemItems += 1
                    #expect(i.item.preselected == false, "a system item is never preselected")
                case .planReady(let p) where p.administrator != nil:
                    adminPlans += 1
                case .runDone(let r) where r.administrator != nil: adminRuns += 1
                case .scanDone(let s): needsHelper += s.groups.filter { $0.state == "needs-helper" }.count
                case .error(let e) where e.code == "too-large": tooLarge += 1
                case .helperState: states += 1
                case .result(let r) where r.restore != nil: restores += 1
                default: break
                }
            }
        }
        #expect(calls > 10 && systemItems >= 2 && adminPlans >= 1 && adminRuns >= 1)
        #expect(needsHelper >= 3 && tooLarge >= 1 && states >= 2 && restores >= 2)
    }

    @Test func theFieldsOfTheRootBlocksAreRead() throws {
        let plan = #"{"accepted":[{"action":"delete","item":"i1"},{"action":"trash","by":"administrator","item":"r1","restore":{"attributes":false,"available":true,"bytes":8192,"entries":3}}],"administrator":{"bytes":8192,"dry":[{"bytes":8192,"dry_run":true,"item":"r1","path":"/Library/Caches/com.example.a","restore":{"attributes":false,"available":true,"bytes":8192,"entries":3},"state":"trashed","trashed_to":"/Users/person/.Trash/com.example.a"}],"items":1},"expires_in_seconds":600,"person":{"bytes":4096,"items":1},"plan":"P1","rejected":[{"by":"administrator","item":"r9","reason":"ignored"}],"request_id":"p1","type":"plan_ready"}"#
        guard case .planReady(let p) = try EngineEvent.decode(line: Data(plan.utf8)) else { Issue.record("no plan"); return }
        #expect(p.administrator?.items == 1 && p.administrator?.bytes == 8192)
        #expect(p.administrator?.dry.first?.trashedTo == "/Users/person/.Trash/com.example.a")
        #expect(p.administrator?.dry.first?.restore == RestoreFacts(available: true, entries: 3, bytes: 8192, attributes: false))
        #expect(p.person == PersonPlanPart(items: 1, bytes: 4096))
        #expect(p.accepted[1].by == "administrator" && p.accepted[1].restore?.available == true && p.accepted[0].by == "")
        #expect(p.rejected[0].by == "administrator")
        let res = #"{"by":"administrator","bytes":8192,"dry_run":false,"item":"r1","path":"/Library/Caches/a","reason":"","record":"m-1","request_id":"x1","restore":{"attributes":true,"available":false,"bytes":1,"entries":2,"why":"w"},"state":"trashed","trashed_to":"/x","type":"result"}"#
        guard case .result(let r) = try EngineEvent.decode(line: Data(res.utf8)) else { Issue.record("no result"); return }
        #expect(r.by == "administrator" && r.record == "m-1" && r.restore == RestoreFacts(available: false, entries: 2, bytes: 1, attributes: true, why: "w"))
        let done = #"{"administrator":{"error":{"code":"no-answer","message":"m"},"failed":1,"skipped":2,"trashed":3,"trashed_bytes":9},"request_id":"x1","summary":{},"type":"run_done"}"#
        guard case .runDone(let d) = try EngineEvent.decode(line: Data(done.utf8)) else { Issue.record("no run_done"); return }
        #expect(d.administrator == RootRunPart(trashed: 3, skipped: 2, failed: 1, trashedBytes: 9, error: ErrorBody(code: "no-answer", message: "m")))
        // An old engine's lines have none of it.
        guard case .runDone(let old) = try EngineEvent.decode(line: Data(#"{"request_id":"x","summary":{},"type":"run_done"}"#.utf8)) else { return }
        #expect(old.administrator == nil)
    }

    @Test func theHelperStateAnswerIsRead() throws {
        guard case .helperState(let s) = try EngineEvent.decode(line: Data(#"{"build":"00000100","request_id":"hs","state":"ready","type":"helper_state"}"#.utf8)) else { Issue.record("no state"); return }
        #expect(s.state == "ready" && s.build == "00000100" && EngineEvent.helperState(s).isTerminal)
    }

    @Test func theRequestsTheAppWritesToTheEngine() throws {
        func parse(_ r: EngineRequest, _ id: String) throws -> NSDictionary { try JSONSerialization.jsonObject(with: r.encoded(id: id)) as! NSDictionary }
        #expect(try parse(.helperState(ready: true, build: "00000100"), "h1") == ["type": "helper_state", "request_id": "h1", "state": "ready", "build": "00000100"] as NSDictionary)
        #expect(try parse(.helperState(ready: false, build: "", questions: true), "h3") == ["type": "helper_state", "request_id": "h3", "state": "questions"] as NSDictionary)
        #expect(try parse(.helperState(ready: false, build: "x"), "h2") == ["type": "helper_state", "request_id": "h2", "state": "none"] as NSDictionary)
        let ev = Data(#"{"id":"c1","type":"item","size":8192}"#.utf8)
        #expect(try parse(.rootEvent(call: "c1", event: ev), "r1") == ["type": "root_event", "request_id": "r1", "call": "c1", "event": ["id": "c1", "type": "item", "size": 8192]] as NSDictionary)
        #expect(try parse(.rootReply(call: "c1", reply: nil, error: "no-helper"), "r2") == ["type": "root_reply", "request_id": "r2", "call": "c1", "error": "no-helper"] as NSDictionary)
        let line = try EngineRequest.rootEvent(call: "c1", event: Data("{\n \"a\": 1\n}".utf8)).encoded(id: "r3")
        #expect(!line.contains(0x0A), "a line break inside a helper message must not break the engine's line")
        var refused = false
        do { _ = try EngineRequest.rootEvent(call: "c1", event: Data("[1]".utf8)).encoded(id: "r4") } catch { refused = true }
        #expect(refused, "a helper message that is not one object is never written to the engine")
    }

    // MARK: Groups and lists

    @Test func aGroupThatNeedsTheHelperIsListedWithItsWordsAndIsNotSelectable() async {
        let e = ScriptedEngine()
        let m = await systemScan(e, groups: [
            group("user-logs", items: 1, size: 4096),
            group("system-caches", items: 0, size: 0, state: "needs-helper"),
            group("system-logs", items: 0, size: 0, state: "needs-helper"),
        ])
        let rows = m.groupRows
        #expect(rows.map(\.state) == [.ok, .needsHelper, .needsHelper])
        #expect(rows[1].stateText == "These are system files. Preen needs its helper to scan them.")
        #expect(SystemText.setUp == "Set Up")
    }

    @Test func aGroupWhoseSystemScanStoppedPartWayKeepsItsItemsAndSaysSo() async {
        let e = ScriptedEngine()
        let m = await systemScan(e, groups: [
            group("user-logs", items: 1, size: 4096),
            group("system-caches", items: 1, size: 8192, state: "incomplete"),
            group("system-logs", items: 1, size: 8192),
        ])
        let rows = m.groupRows
        #expect(rows[1].state == .ok && rows[1].itemCount == 1)
        #expect(rows[1].notes == [SystemText.incomplete] && rows[2].notes.isEmpty)
    }

    @Test func systemItemsAreNeverPreselectedAndCarryTheLabel() async {
        let m = await systemScan(ScriptedEngine())
        #expect(m.selected == ["a"])
        #expect(m.items.filter(\.isSystem).map(\.id) == ["r1", "r2"])
        #expect(SystemText.label == "System")
    }

    // MARK: The one confirmation

    @Test func theQuestionCountsBothPartsAndSaysWhatTheHelperMoves() async {
        let m = await systemScan(ScriptedEngine())
        m.toggle(m.items.first { $0.id == "r1" }!)
        m.toggle(m.items.first { $0.id == "r2" }!)
        let prompt = CleanPrompt(items: m.selectedItems)
        #expect(prompt.count == 3 && prompt.bytes == 4096 + 16384)
        #expect(prompt.system.count == 2 && prompt.deleted.count == 1)
        #expect(prompt.lines.contains("As administrator: 2 items, 16.4 KB. They go to your Trash. Preen can restore them; the Finder's Put Back cannot."))
    }

    @Test func aCleanWithSystemItemsAsksOnceFromItsPlanAndRunsOnlyAfterTheYes() async {
        let e = ScriptedEngine(); let clock = Clock()
        let m = await systemScan(e, clock: clock)
        m.toggle(m.items.first { $0.id == "r1" }!)
        m.toggle(m.items.first { $0.id == "r2" }!)
        e.script("plan", [rootPlanStep()])
        e.script("execute", [rootResult("r1", "trashed", record: "m-1"), rootResult("r2", "trashed", record: "m-2"),
                             .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 3, trashedBytes: 20480),
                                 administrator: RootRunPart(trashed: 2, trashedBytes: 16384))))])
        await m.clean()
        // No question before the plan: the plan holds the dry run, and the confirmation is made from it.
        #expect(m.cleanPrompt == nil)
        guard case .confirmRoot(let p) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(!ranExecute(e), "nothing runs before the yes")
        #expect(p.count == 3 && p.bytes == 4096 + 16384)
        #expect(p.personCount == 1 && p.rootCount == 2 && p.rootBytes == 16384)
        #expect(p.title == "Clean 20.5 KB?" && p.buttonLabel == "Clean 20.5 KB")
        #expect(p.rootText == "As administrator: 2 items, 16.4 KB. They go to your Trash. Preen can restore them; the Finder's Put Back cannot.")
        #expect(p.steps.map(\.path) == ["/Library/Caches/com.example.r1", "/Library/Caches/com.example.r2"])
        #expect(p.steps[0].to == "/Users/person/.Trash/com.example.r1")
        #expect(SystemText.disclosure == "What will happen")
        // The yes works once it is armed.
        await m.confirmPlan()
        #expect(!ranExecute(e), "an unarmed yes does nothing")
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let report) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(report.results.filter(\.isSystem).map(\.itemID) == ["r1", "r2"])
        #expect(report.results.filter(\.isSystem).map(\.record) == ["m-1", "m-2"])
        #expect(report.administrator?.trashed == 2)
        let runs = e.requests.compactMap { r -> Bool? in if case .execute(_, let dry, _, _) = r { dry } else { nil } }
        #expect(runs == [false])
    }

    @Test func backFromTheConfirmationRunsNothing() async {
        let e = ScriptedEngine()
        let m = await systemScan(e)
        m.toggle(m.items.first { $0.id == "r1" }!)
        e.script("plan", [rootPlanStep(rootItems: ["r1"])])
        await m.clean()
        guard case .confirmRoot = m.state else { Issue.record("state \(m.state)"); return }
        m.backFromPlan()
        #expect(m.state == .results)
        #expect(!ranExecute(e))
    }

    @Test func aDryRunWithSystemItemsNeedsNoConfirmationOfItsOwn() async {
        let e = ScriptedEngine()
        let m = makeModel(e, developerMode: true)
        e.script("scan", scanSteps([item("a", group: "user-logs"), sysItem("r1")], groups: [group("user-logs", items: 1, size: 100), group("system-caches", items: 1, size: 8192)]))
        await m.scan()
        m.toggle(m.items.first { $0.id == "r1" }!)
        #expect(m.dryRun)
        e.script("plan", [rootPlanStep(rootItems: ["r1"])])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(dryRun: true))))])
        await m.clean()
        if case .done = m.state {} else { Issue.record("state \(m.state)") }
    }

    @Test func tooManySystemItemsGoBackToTheListWithTheReasonAndNothingRuns() async {
        let e = ScriptedEngine()
        let m = await systemScan(e)
        m.toggle(m.items.first { $0.id == "r1" }!)
        e.script("plan", [.event(.error(ErrorEvent(requestID: "x", code: "too-large", message: "x")))])
        await m.clean()
        #expect(m.state == .results)
        #expect(m.planNotice == "Select fewer system items: one clean can move at most 300 items or 64 GB as administrator.")
        #expect(!ranExecute(e))
    }

    // MARK: The Done screen

    @Test func aSystemItemThatCouldNotBeConfirmedSaysSoAndOthersKeepTheirWords() {
        let sys = ItemOutcome(itemID: "r2", path: "/Library/x", state: "failed", reason: "no-answer", bytes: 0, trashedTo: "",
                              detail: "the run did not end well", by: "administrator")
        #expect(sys.reasonText == "Preen could not confirm this. Look in the log.")
        for reason in ["failed", "no-result"] {
            #expect(ItemOutcome(itemID: "r", path: "p", state: "failed", reason: reason, bytes: 0, trashedTo: "", by: "administrator").reasonText == SystemText.couldNotConfirm)
        }
        let own = ItemOutcome(itemID: "i", path: "/x", state: "failed", reason: "no-answer", bytes: 0, trashedTo: "")
        #expect(own.reasonText != SystemText.couldNotConfirm)
        let skipped = ItemOutcome(itemID: "r", path: "p", state: "skipped", reason: "cancelled", bytes: 0, trashedTo: "", by: "administrator")
        #expect(skipped.reasonText == ResultText.text(reason: "cancelled", detail: ""))
    }

    @Test func aRunWhoseSystemPartFailedStillReportsEveryItemInOneList() async {
        let e = ScriptedEngine(); let clock = Clock()
        let m = await systemScan(e, clock: clock)
        m.toggle(m.items.first { $0.id == "r1" }!)
        m.toggle(m.items.first { $0.id == "r2" }!)
        e.script("plan", [rootPlanStep()])
        e.script("execute", [rootResult("r1", "trashed"), rootResult("r2", "failed", reason: "no-answer"),
                             .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(failed: 1),
                                 error: ErrorBody(code: "no-answer", message: "m"),
                                 administrator: RootRunPart(trashed: 1, failed: 1, error: ErrorBody(code: "no-answer", message: "m")))))])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let report) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(report.results.map(\.itemID) == ["r1", "r2"])
        #expect(report.results[1].reasonText == SystemText.couldNotConfirm)
        #expect(report.error?.code == "no-answer")
    }

    @Test func systemItemsAreRefusedBeforeAnyPlanNextToAPermanentDeleteOrApps() async {
        let e = ScriptedEngine(); let clock = Clock()
        let m = makeModel(e, clock: clock, developerMode: false, supportsPermanentDelete: true)
        e.script("scan", scanSteps([item("a", group: "user-logs"), sysItem("r1")], groups: [group("user-logs", items: 1, size: 100), group("system-caches", items: 1, size: 8192)]))
        await m.scan()
        m.toggle(m.items.first { $0.id == "r1" }!)
        #expect(m.setRemoval(.deletePermanently))
        await m.clean()
        #expect(m.planNotice == SystemText.noMix, "the person is told what to untick, before any plan")
        #expect(m.state == .results && m.cleanPrompt == nil)
        #expect(!e.requests.contains { $0.type == "plan" } && !ranExecute(e))
        // Apps: an app item and a system item in one selection.
        let e2 = ScriptedEngine()
        let m2 = makeModel(e2, developerMode: false)
        var app = item("p1", group: "g1"); app.part = "bundle"; app.appKey = "k1"; app.rule = "apps.bundle"
        e2.script("scan", scanSteps([app, sysItem("r1")], groups: [group("g1", items: 1, size: 100), group("system-caches", items: 1, size: 8192)]))
        await m2.scan()
        m2.toggle(m2.items.first { $0.id == "r1" }!)
        await m2.clean()
        #expect(m2.planNotice == SystemText.noMix && !e2.requests.contains { $0.type == "plan" })
    }

    @Test func aSystemItemWithAPartIsNeverTakenForAnAppItem() {
        var sys = sysItem("r1"); sys.part = "caches"; sys.rule = "apps.leftovers"
        #expect(sys.isSystem && !sys.isAppItem)
        var own = item("a"); own.part = "caches"
        #expect(own.isAppItem)
    }

    // MARK: A scan that stopped part way

    @Test func aScanThatRanOutOfTimeSaysSoAndKeepsWhatItMeasuredTickable() {
        let detail = "The scan of the system places ran out of time: it did not get through everything."
        let note = NoteBody(reason: "out-of-time", detail: detail)
        #expect(NoteText.isUnread(note) && NoteText.unread(note) == detail)
        let groups = [group("system-caches", items: 1, size: 8192, state: "incomplete")]
        let cut = ModuleModel.markIncomplete([sysItem("r1")], groups: groups, notes: [note])
        #expect(cut.first?.incomplete == false)
        // Without the note the same group cannot be ticked.
        let bad = ModuleModel.markIncomplete([sysItem("r1")], groups: groups, notes: [])
        #expect(bad.first?.incomplete == true)
        var part = sysItem("r2")
        part.blocked = "unreadable"; part.blockedBy = "The scan ran out of time before this was measured to its end."
        #expect(makeModel(ScriptedEngine(), clock: Clock(), developerMode: false).unselectableReason(part) == part.blockedBy)
    }

    @Test func anIncompleteGroupCannotBeTickedAndSaysWhy() async {
        let e = ScriptedEngine()
        let m = await systemScan(e, groups: [
            group("user-logs", items: 1, size: 4096),
            group("system-caches", items: 1, size: 8192, state: "incomplete"),
            group("system-logs", items: 1, size: 8192),
        ])
        let r1 = m.items.first { $0.id == "r1" }!, r2 = m.items.first { $0.id == "r2" }!
        #expect(r1.incomplete && !r2.incomplete)
        #expect(!m.canSelect(r1) && m.canSelect(r2))
        #expect(m.unselectableReason(r1) == SystemText.incompleteItem)
        m.toggle(r1)
        #expect(!m.selected.contains("r1"))
        m.toggleGroup("system-caches")
        #expect(!m.selected.contains("r1"), "a tick on the group takes only what can be ticked")
    }

    // MARK: The Overview

    private func overviewScene(system: OverviewSystem? = OverviewSystem(items: 2, size: 16384), extraGroups: [GroupBody] = [],
                               items extra: [ItemBody]? = nil, systemState: String = "ok") throws -> (OverviewModel, ScriptedEngine, Clock, OvRecording) {
        let rec = try ovRecording("storage-only")
        let e = ScriptedEngine()
        ovScript(e, rec, plan: nil, execute: nil)
        var steps = rec.steps("2")
        guard let last = steps.indices.last, case .event(.scanDone(var d)) = steps[last] else { Issue.record("no scan_done"); return (ovModel(e, rec: rec), e, Clock(), rec) }
        d.overview?.system = system
        d.groups += [group("system-caches", items: 2, size: 16384, state: systemState)] + extraGroups
        steps[last] = .event(.scanDone(d))
        let sys = extra ?? [sysItem("r1"), sysItem("r2")]
        steps.insert(contentsOf: sys.map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) }, at: last)
        e.script("scan", steps)
        let clock = Clock()
        return (ovModel(e, rec: rec, clock: clock), e, clock, rec)
    }

    private func overviewRootPlan(_ ids: [String] = ["r1", "r2"], bytes: Int64 = 16384, withBlock: Bool = true) -> Step {
        let accepted = ids.map { AcceptedBody(item: $0, action: "trash", by: "administrator", restore: sysRestore) }
        let dry = ids.map { RootDryLine(item: $0, path: "/Library/Caches/com.example.\($0)", state: "trashed", bytes: 8192,
                                        trashedTo: "/Users/person/.Trash/com.example.\($0)", restore: sysRestore) }
        return .event(.planReady(PlanReadyEvent(requestID: "x", plan: "P1", accepted: accepted, expiresInSeconds: 600,
            administrator: withBlock ? RootPlanPart(items: ids.count, bytes: bytes, dry: dry) : nil,
            person: withBlock ? PersonPlanPart() : nil)))
    }

    /// The scan done and only the system items ticked.
    private func tickOnlySystem(_ m: OverviewModel, _ ids: [String] = ["r1", "r2"]) {
        if m.readyTick != .off { m.toggleReady(); if m.readyTick == .on { m.toggleReady() } }
        for i in ids { m.toggle(m.items.first { $0.id == i }!) }
    }

    @Test func theOverviewSummaryShowsSystemFilesAsWorthALookAndNeverTicksThem() async throws {
        let (m, _, _, _) = try overviewScene()
        await m.scan()
        guard case .summary = m.state else { Issue.record("state \(m.state)"); return }
        #expect(m.items.filter(\.isSystem).map(\.id) == ["r1", "r2"])
        #expect(m.selectedItems.allSatisfy { !$0.isSystem }, "no system item is ticked")
        #expect(!m.readyItems.contains { $0.isSystem })
        let card = m.cards.last
        #expect(card?.kind == .system && card?.title == "System files")
        #expect(card?.headline == "16.4 KB worth a look" && card?.detail == "2 items. Preen never ticks system files for you.")
        #expect(card?.needsSetUp == false && card?.review?.screen == "cleanup")
        #expect(m.cards.first { $0.kind == .ready }?.headline.contains("16.4") != true)
    }

    @Test func theOverviewSaysWhenTheHelperIsNeededAndWhenAScanStoppedPartWay() async throws {
        let (m, _, _, _) = try overviewScene(system: nil, extraGroups: [group("system-logs", items: 0, size: 0, state: "needs-helper"),
                                                                        group("system-crash-reports", items: 1, size: 5, state: "incomplete")])
        await m.scan()
        let card = m.cards.last
        #expect(card?.kind == .system && card?.needsSetUp == true && card?.headline == "Not scanned")
        #expect(card?.lines.map(\.text).contains(SystemText.needsHelper) == true)
        #expect(card?.lines.contains { $0.style == .warning && $0.text.hasSuffix(SystemText.incomplete) } == true)
    }

    @Test func anIncompleteSystemItemCannotBeTickedInTheOverview() async throws {
        let (m, _, _, _) = try overviewScene(systemState: "incomplete")
        await m.scan()
        let r1 = m.items.first { $0.id == "r1" }!
        #expect(r1.incomplete)
        m.toggle(r1)
        #expect(!m.isSelected(r1))
    }

    @Test func aTickedSystemItemReachesTheOverviewConfirmationWithItsRootPartAndOnlyTheYesRunsIt() async throws {
        let (m, e, clock, _) = try overviewScene()
        await m.scan()
        tickOnlySystem(m)
        #expect(m.selectedItems.map(\.id).sorted() == ["r1", "r2"])
        e.script("plan", [overviewRootPlan()])
        e.script("execute", [rootResult("r1", "trashed", record: "m-1"), rootResult("r2", "trashed", record: "m-2"),
                             .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, trashedBytes: 16384),
                                 administrator: RootRunPart(trashed: 2, trashedBytes: 16384))))])
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(!e.requests.contains { $0.type == "execute" }, "nothing runs before the yes")
        #expect(c.root?.rootText == "As administrator: 2 items, 16.4 KB. They go to your Trash. Preen can restore them; the Finder's Put Back cannot.")
        #expect(c.root?.steps.map(\.path) == ["/Library/Caches/com.example.r1", "/Library/Caches/com.example.r2"])
        #expect(c.root?.steps.first?.to == "/Users/person/.Trash/com.example.r1")
        #expect(c.storage?.count == 2 && c.buttonLabel.contains("16.4"), "the yes counts the system part too")
        // An unarmed yes runs nothing.
        await m.confirmPlan()
        #expect(!e.requests.contains { $0.type == "execute" })
        clock.advance(1); m.refreshArming()
        await m.confirmPlan()
        guard case .done(let report) = m.state else { Issue.record("state \(m.state)"); return }
        #expect(e.requests.filter { $0.type == "execute" }.count == 1)
        #expect(report.storage.results.filter(\.isSystem).map(\.record) == ["m-1", "m-2"])
        #expect(report.storage.administrator?.trashed == 2)
    }

    @Test func aPlanWithAcceptedSystemItemsButNoAdministratorBlockIsRefusedInTheOverview() async throws {
        let (m, e, clock, _) = try overviewScene()
        await m.scan()
        tickOnlySystem(m)
        e.script("plan", [overviewRootPlan(withBlock: false)])
        await m.clean()
        clock.advance(1); m.refreshArming()
        await m.confirmPlan()
        if case .failed = m.state {} else { Issue.record("state \(m.state)") }
        #expect(!e.requests.contains { $0.type == "execute" })
        // A block that disagrees with what the plan accepts is refused too.
        let (m2, e2, _, _) = try overviewScene()
        await m2.scan()
        tickOnlySystem(m2)
        let bad = PlanReadyEvent(requestID: "x", plan: "P1", accepted: [AcceptedBody(item: "r1", action: "trash", by: "administrator"),
                                                                       AcceptedBody(item: "r2", action: "trash", by: "administrator")],
                                 expiresInSeconds: 600, administrator: RootPlanPart(items: 1, bytes: 8192), person: PersonPlanPart())
        e2.script("plan", [.event(.planReady(bad))])
        await m2.clean()
        if case .failed = m2.state {} else { Issue.record("state \(m2.state)") }
        #expect(!e2.requests.contains { $0.type == "execute" })
    }

    @Test func theSecondPlanOfTheAskFirstSwitchesRunsOnlyWhenItsSystemPartIsTheOneShown() async throws {
        var ask = item("n1", group: "system-caches", risk: "never-auto", size: 500, pre: false)
        ask.module = "cleanup"; ask.path = "/Users/t/n1"
        for matching in [true, false] {
            let (m, e, clock, _) = try overviewScene(items: [sysItem("r1"), sysItem("r2"), ask])
            await m.scan()
            tickOnlySystem(m, ["r1", "r2", "n1"])
            let first: Step = .event(.planReady(PlanReadyEvent(requestID: "x", plan: "P1",
                accepted: ["r1", "r2"].map { AcceptedBody(item: $0, action: "trash", by: "administrator", restore: sysRestore) },
                rejected: [RejectedBody(item: "n1", reason: "needs-confirmation")], expiresInSeconds: 600,
                administrator: RootPlanPart(items: 2, bytes: 16384, dry: [RootDryLine(item: "r1", path: "/Library/a", state: "trashed", bytes: 8192),
                                                                         RootDryLine(item: "r2", path: "/Library/b", state: "trashed", bytes: 8192)]),
                person: PersonPlanPart())))
            // The second plan accepts the ask-first item too; its system part is the same, or it is not.
            let bytes: Int64 = matching ? 16384 : 99999
            let second: Step = .event(.planReady(PlanReadyEvent(requestID: "x", plan: "P2",
                accepted: ["r1", "r2"].map { AcceptedBody(item: $0, action: "trash", by: "administrator", restore: sysRestore) }
                    + [AcceptedBody(item: "n1", action: "delete")],
                expiresInSeconds: 600,
                administrator: RootPlanPart(items: 2, bytes: bytes, dry: [RootDryLine(item: "r1", path: "/Library/a", state: "trashed", bytes: 8192),
                                                                         RootDryLine(item: "r2", path: "/Library/b", state: "trashed", bytes: 8192)]),
                person: PersonPlanPart(items: 1, bytes: 500))))
            e.scriptEach("plan", [[first], [second]])
            e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 3))))])
            await m.clean()
            guard case .confirm = m.state else { Issue.record("state \(m.state)"); continue }
            m.setAsk("n1", on: true)
            clock.advance(1); m.refreshArming()
            await m.confirmPlan()
            let ran = e.requests.filter { $0.type == "execute" }.count
            if matching {
                #expect(ran == 1, "the second plan with the same system part runs")
            } else {
                #expect(ran == 0, "a second plan whose system part is not the one shown does not run")
                if case .confirm(let c) = m.state { #expect(c.changed && c.root?.rootBytes == 99999) } else { Issue.record("state \(m.state)") }
            }
        }
    }
}
