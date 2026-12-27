import Foundation
import Testing
@testable import PreenKit

// The uninstall that the administrator helper finishes, in the model: the wire shapes of the engine's recorded streams
// (core/serve/testdata/rootrelay/un-*), the app row, the one plan, the words and the result. The engine is a script:
// nothing is stopped or moved.

private func unRepoRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/rootrelay").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

private func unEvents(_ name: String) throws -> [EngineEvent] {
    let root = try #require(unRepoRoot(), "repo root not found")
    let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/rootrelay/\(name).out.jsonl"), encoding: .utf8)
    return try text.split(separator: "\n").filter { !$0.isEmpty }.map { try EngineEvent.decode(line: Data($0.utf8)) }
}

private func unItems(_ name: String) throws -> [ItemBody] {
    try unEvents(name).compactMap { if case .item(let i) = $0 { i.item } else { nil } }
}

private func unPlan(_ name: String) throws -> PlanReadyEvent? {
    try unEvents(name).compactMap { if case .planReady(let p) = $0 { p } else { nil } }.first
}

private let unClock = Clock()

private let unGroups = [GroupBody(id: "installed-apps", title: "Installed apps", items: 4, size: 12_288)]

@MainActor
private func unModel(_ e: ScriptedEngine, golden: String, root: Bool = true, developer: Bool = false) async throws -> ModuleModel {
    e.script("scan", scanSteps(try unItems(golden), groups: unGroups))
    let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                        groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps")],
                        client: e, now: { unClock.date }, preferences: developer ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore()))
    m.ownerCheck = FakeOwnerCheck(.approved)
    m.supportsQuitToUninstall = true
    m.supportsRootUninstall = root
    await m.scan()
    m.dryRun = false
    return m
}

@Suite(.timeLimit(.minutes(2))) struct UninstallRootWireTests {
    @Test func theAppRowCarriesWhatGoesToTheHelper() throws {
        let items = try unItems("un-dry")
        let b = try #require(items.first { $0.id == "b1" })
        let a = try #require(b.administrator)
        #expect(a.files == 2 && a.bytes == 12_288 && a.bundleBytes == 1_100_000 && a.stops == ["us.zoom.ZoomDaemon"])
        #expect(a.signature == "developer-id" && a.signedBy == "Zoom Video Communications, Inc." && a.text.hasPrefix("The app and 2 files"))
        let r = try #require(items.first { $0.id == "r2" })
        #expect(r.by == "administrator" && r.appKey == "k1" && r.part == "system" && r.appPath == "/Applications/zoom.us.app" && r.isAppItem)
        let p = try #require(items.first { $0.id == "p1" })
        #expect(p.by == "" && p.administrator == nil && p.appPath == "")
    }

    @Test func thePlanNamesTheAppsTheStopsAndTheRestoreOfEachItem() throws {
        let plan = try #require(try unPlan("un-dry"))
        let admin = try #require(plan.administrator)
        #expect(admin.apps == [RootPlanAppBody(appKey: "k1", name: "zoom.us", bundleID: "us.zoom.xos", item: "b1", parts: ["r2", "r3"])])
        #expect(admin.stops == [RootStopBody(appKey: "k1", name: "zoom.us", labels: ["us.zoom.ZoomDaemon"])])
        #expect(admin.items == 3 && admin.dry.count == 3)
        let b = try #require(plan.accepted.first { $0.item == "b1" })
        #expect(b.by == "administrator" && b.restore?.available == false)
        #expect(plan.accepted.first { $0.item == "r2" }?.restore?.available == true)
    }

    @Test func theResultsAreTheHelpersAndAppDoneEndsEachApp() throws {
        let events = try unEvents("un-run")
        let results = events.compactMap { if case .result(let r) = $0 { r } else { nil } }
        #expect(results.filter { $0.by == "administrator" }.map(\.item) == ["b1", "r2", "r3"])
        let done = try #require(events.compactMap { if case .appDone(let a) = $0 { a } else { nil } }.first)
        #expect(done.appKey == "k1" && done.state == "uninstalled" && done.item == "b1" && !done.dryRun)
        let run = try #require(events.compactMap { if case .runDone(let r) = $0 { r } else { nil } }.first)
        #expect(run.rescan && run.administrator?.trashed == 3)
        let dry = try unEvents("un-dry").compactMap { if case .appDone(let a) = $0 { a } else { nil } }
        #expect(dry.first?.state == "would-uninstall" && dry.first?.dryRun == true)
        let dryRun = try #require(try unEvents("un-dry").compactMap { if case .runDone(let r) = $0 { r } else { nil } }.first)
        #expect(!dryRun.rescan)
    }

    @Test func aSkippedPartAndAnUninstallThatDidNotHappenCarryTheEnginesWords() throws {
        let events = try unEvents("un-not-ready")
        let skipped = events.compactMap { if case .result(let r) = $0 { r } else { nil } }.filter { $0.by == "administrator" }
        #expect(skipped.count == 3 && skipped.allSatisfy { $0.state == "skipped" && $0.reason == "app-incomplete" && $0.detail.contains("nothing was moved") })
        let done = try #require(events.compactMap { if case .appDone(let a) = $0 { a } else { nil } }.first)
        #expect(done.state == "not-uninstalled" && done.reason == "app-incomplete" && done.note.hasPrefix("not uninstalled"))
    }

    @Test func theBlockedRowsKeepTheRootReasonAndNoAdministratorBlock() throws {
        let mac = try #require(try unItems("un-blocked").first { $0.id == "b1" })
        #expect(mac.blocked == "macos" && mac.administrator == nil && mac.blockedBy == "macOS keeps this app, so it cannot be uninstalled.")
        let ext = try #require(try unItems("un-blocked-ext").first { $0.id == "b1" })
        #expect(ext.blocked == "system-extension" && ext.administrator == nil)
    }

    @Test func theRefusalByTheHelperIsAnEntryOfItsOwn() throws {
        let plan = try #require(try unPlan("un-root-refuses"))
        let mine = plan.rejected.filter { $0.item == "b1" }
        // The person's own needs-admin entry is cut: the helper's reason is the one word for the app.
        #expect(mine.map(\.by) == ["administrator"] && mine.map(\.reason) == ["owner-running"])
        let refused = try #require(try unPlan("un-refused-by-person"))
        #expect(refused.rejected.contains { $0.by == "administrator" && $0.reason == "bundle-refused" })
    }

    @Test func aPlanThatDidNotAgreeIsAnErrorWithItsOwnCode() throws {
        let e = try unEvents("un-mismatch").compactMap { if case .error(let x) = $0 { x } else { nil } }
        #expect(e.first?.code == "root-plan-mismatch" && e.first?.message.hasPrefix("The jobs to stop") == true)
        let words = SystemText.planMismatch(detail: try #require(e.first).message)
        #expect(words.hasPrefix("Nothing was removed.") && words.contains("The jobs to stop for zoom.us") && !words.contains("root-plan-mismatch"))
    }

    @Test func theScanNotesOfTheRootPartAreSentencesNeverCodes() throws {
        let notes = try unEvents("un-identity").compactMap { if case .scanDone(let s) = $0 { s.notes } else { nil } }.flatMap { $0 }
        #expect(notes.map(\.reason) == ["app-identity", "no-app-link"])
        for n in notes {
            let line = NoteText.line(n, size: { SizeText.format($0) })
            #expect(!line.contains(n.reason) && line.contains(" "))
        }
        for code in ["app-identity", "no-app-row", "no-app-link", "app-known", "app-unsure", "app-groups"] {
            let said = try #require(AppRootText.scanNote(reason: code, detail: ""))
            #expect(said.contains(" ") && !said.contains(code), Comment(rawValue: code))
        }
        #expect(AppRootText.scanNote(reason: "something-else", detail: "") == nil)
    }

    @Test func everyRecordedStreamOfTheRootUninstallDecodes() throws {
        let root = try #require(unRepoRoot())
        let names = try FileManager.default.contentsOfDirectory(atPath: root.appendingPathComponent("core/serve/testdata/rootrelay").path)
            .filter { $0.hasPrefix("un-") && $0.hasSuffix(".out.jsonl") }.sorted()
        #expect(names.count >= 14)
        for n in names {
            for ev in try unEvents(String(n.dropLast(".out.jsonl".count))) {
                if case .unknown(let t, _) = ev, t != "root_call" { Issue.record("\(n): unknown type \(t)") }
            }
        }
    }

    @Test func anOlderEngineWithNoneOfTheNewFieldsStillDecodes() throws {
        let line = #"{"item":{"id":"b1","path":"/Applications/x.app","app_key":"k","part":"bundle","blocked":"needs-admin"},"request_id":"1","type":"item"}"#
        guard case .item(let i) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("no item"); return }
        #expect(i.item.administrator == nil && i.item.stops.isEmpty && i.item.appPath == "" && i.item.signature == "")
        let done = try EngineEvent.decode(line: Data(#"{"summary":{},"type":"run_done"}"#.utf8))
        guard case .runDone(let r) = done else { Issue.record("no run_done"); return }
        #expect(!r.rescan)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct UninstallRootRowTests {
    @Test func anAppThatGoesToTheHelperIsChosenLikeAnyOtherWithItsRootParts() async throws {
        let m = try await unModel(ScriptedEngine(), golden: "un-dry")
        let row = try #require(m.appRows.first)
        #expect(row.administrator != nil && row.parts.contains { $0.id == "r2" } && row.parts.contains { $0.id == "r3" })
        #expect(m.uninstallTick(row).enabled && m.uninstallTick(row).reason == nil)
        m.toggleUninstall(row)
        #expect(m.selected.isSuperset(of: ["b1", "r2", "r3"]))
        // A reset takes the person's own parts, never the helper's.
        m.toggleUninstall(row)
        #expect(m.selected.isDisjoint(with: ["b1", "r2", "r3"]))
        #expect(m.resetParts(of: row).allSatisfy { !$0.isSystem })
    }

    @Test func theRowSaysQuietlyWhatTheHelperRemovesAndWhoSignedIt() async throws {
        let m = try await unModel(ScriptedEngine(), golden: "un-dry")
        let row = try #require(m.appRows.first)
        #expect(AppRootText.adminLine(try #require(row.administrator)) == "The app and 2 files are removed as administrator.")
        #expect(row.signedLine == "Signed by Zoom Video Communications, Inc.")
        var a = try #require(row.administrator)
        a.text = ""
        #expect(AppRootText.adminLine(a) == "The app and 2 files are removed as administrator.")
        a.files = 0
        #expect(AppRootText.adminLine(a) == "The app is removed as administrator.")
        #expect(AppRootText.signedLine(signature: "unsigned", signedBy: "") == "Not signed")
        #expect(AppRootText.signedLine(signature: "developer-id", signedBy: "") == nil)
    }

    @Test func anAppMacOSKeepsHasNoButtonAndSaysWhy() async throws {
        let m = try await unModel(ScriptedEngine(), golden: "un-blocked")
        let row = try #require(m.appRows.first)
        #expect(row.rootBlockedReason == "macos" && !m.uninstallTick(row).enabled)
        #expect(m.uninstallTick(row).reason == "macOS keeps this app. It cannot be removed.")
        #expect(!row.holdsSystemExtension)
    }

    @Test func anAppWithASystemExtensionSaysWhyAndHasTwoWays() async throws {
        let m = try await unModel(ScriptedEngine(), golden: "un-blocked-ext")
        let row = try #require(m.appRows.first)
        #expect(row.holdsSystemExtension && !m.uninstallTick(row).enabled)
        #expect(m.uninstallTick(row).reason == "zoom.us holds a system extension. macOS removes it only when you drag zoom.us to the Trash in the Finder. Then check Login Items and Extensions in System Settings.")
        #expect(AppRootText.showInFinder == "Show in Finder" && AppRootText.openExtensions == "Open Login Items and Extensions")
        #expect(AppRootText.backgroundItemsPane == "extensions")
    }

    @Test func withoutTheRootCapabilityTheRowKeepsNeedsAdminAndNothingIsSelectedForTheHelper() async throws {
        let m = try await unModel(ScriptedEngine(), golden: "un-none", root: false)
        let row = try #require(m.appRows.first)
        #expect(row.administrator == nil && !m.uninstallTick(row).enabled)
        #expect(m.uninstallTick(row).reason == "An administrator must remove this app. Switch on Preen's helper, then scan again.")
    }

    @Test func everyBlockedReasonOfTheHelperHasASentence() {
        for code in ["macos", "system-extension", "startup-locked", "unreadable", "other-person"] {
            let said = AppRootText.blocked(code, appName: "Foo", by: "")
            #expect(said != nil && !said!.contains(code), Comment(rawValue: code))
        }
        #expect(AppRootText.blocked("startup-locked", appName: "Foo", by: "a launch daemon holds it")?.hasSuffix("A launch daemon holds it.") == true)
        #expect(AppRootText.blocked("needs-admin", appName: "Foo", by: "") == nil)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct UninstallRootPlanTests {
    private func confirmed(_ e: ScriptedEngine, _ m: ModuleModel, plan golden: String = "un-dry") async throws -> AppPlanPreview {
        let plan = try #require(try unPlan(golden))
        e.script("plan", [.event(.planReady(plan))])
        m.toggleUninstall(try #require(m.appRows.first))
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); throw CancellationError() }
        return p
    }

    @Test func theOnePlanHoldsBothSidesAndTheConfirmationSaysWhoMovesWhat() async throws {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: "un-dry")
        let p = try await confirmed(e, m)
        let a = try #require(p.apps.first)
        #expect(a.mode == .uninstall && a.itemCount == 4)
        let root = try #require(a.root)
        #expect(root.personLine == "Your files: 1 item, 200 bytes, to your Trash.")
        #expect(root.adminLine == "As administrator: the app (1.10 MB) and 2 files, to your Trash.")
        #expect(root.stopsLine == "Stopped first, as administrator: us.zoom.ZoomDaemon.")
        #expect(root.files.map(\.name).sorted() == ["us.zoom.ZoomDaemon", "us.zoom.ZoomDaemon.plist"])
        #expect(root.steps.count == 3 && root.steps[0].line.contains("zoom.us.app") && root.steps[0].line.contains(".Trash"))
    }

    @Test func restoreIsSaidForEachItem() async throws {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: "un-dry")
        let root = try #require(try await confirmed(e, m).apps.first?.root)
        let lines = root.restoreLines
        #expect(lines.count == 3)
        #expect(lines[0] == "zoom.us.app: Preen cannot put it back for you. You can drag it out of the Trash.")
        #expect(lines.dropFirst().allSatisfy { $0.hasSuffix("Preen can put it back.") })
        #expect(AppRootText.restoreLine(name: "x", facts: RestoreFacts(available: false, why: "it holds 300 MB of files"))
                == "x: Preen cannot put it back for you (it holds 300 MB of files). You can drag it out of the Trash.")
        #expect(AppRootText.restoreLine(name: "x", facts: nil) == "x: Restore is not known.")
    }

    @Test func extendedAttributesAreSaidWhenTheEngineSentNoRemarkOfItsOwn() throws {
        var plan = try #require(try unPlan("un-dry"))
        plan.accepted = plan.accepted.map { var a = $0; if a.item == "b1" { a.restore = RestoreFacts(available: false, entries: 3, bytes: 8192, attributes: true) }; return a }
        let byID = Dictionary(try unItems("un-dry").map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let part = try #require(AppRootPart.make(key: "k1", plan: plan, byID: byID, acceptedIDs: plan.accepted.map(\.item)))
        #expect(part.notes == [SystemText.restoreAttributes])
        // The engine's own remark of its dry run is shown as sent.
        if var admin = plan.administrator {
            admin.dry = admin.dry.map { var d = $0; if d.item == "b1" { d.detail = "Restore would not be available: it holds 300 MB of files" }; return d }
            plan.administrator = admin
        }
        let said = try #require(AppRootPart.make(key: "k1", plan: plan, byID: byID, acceptedIDs: plan.accepted.map(\.item)))
        #expect(said.notes == ["Restore would not be available: it holds 300 MB of files"])
    }

    @Test func aPermanentRunSaysThatTheAdministratorsItemsStillGoToTheTrash() async throws {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: "un-dry")
        let p = try await confirmed(e, m)
        #expect(!p.introLines.contains(AppRootText.permanentNote), "a Trash plan does not say it")
        var permanent = p
        permanent.permanent = PermanentFacts(plan: try #require(try unPlan("un-dry")))
        #expect(permanent.introLines.contains(AppRootText.permanentNote))
        #expect(AppRootText.permanentNote == "Everything the administrator moves still goes to the Trash.")
    }

    @Test func aPlanWithItemsOfTheHelperIsRefusedWithoutTheCapability() async throws {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: "un-dry", root: false)
        e.script("plan", [.event(.planReady(try #require(try unPlan("un-dry"))))])
        // Without the capability the rows keep needs-admin: choose the bundle by hand, as an older window could.
        m.selected = ["b1"]
        await m.clean()
        if case .failed(let message, _) = m.state { #expect(message.contains("System items cannot be cleaned together with apps")) }
        else { Issue.record("a plan with system items next to apps ran without the capability: \(m.state)") }
    }

    @Test func theTwoPlansDisagreeingIsAnErrorAndNothingRuns() async throws {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: "un-mismatch")
        _ = try await confirmed(e, m, plan: "un-mismatch")
        e.script("execute", [.event(.error(ErrorEvent(requestID: "x", code: "root-plan-mismatch", message: "The jobs to stop for zoom.us are not the same in both parts of the plan.")))])
        unClock.advance(1)
        await m.confirmPlan()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message.hasPrefix("Nothing was removed.") && message.contains("The jobs to stop for zoom.us"))
    }

    @Test func theRunEndsEachAppWithTheEnginesStateAndTheListIsReadAgainWhenThePersonLeaves() async throws {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: "un-run")
        _ = try await confirmed(e, m, plan: "un-run")
        e.script("execute", try unEvents("un-run").filter {
            switch $0 { case .result, .appDone, .runDone: true; default: false }
        }.map { Step.event($0) })
        e.script("scan", scanSteps([], groups: unGroups))
        unClock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        let a = try #require(r.apps.first)
        #expect(a.done && a.engineState == "uninstalled" && a.byAdministrator && a.paneKey == nil)
        #expect(r.rescan && r.administrator?.trashed == 3)
        let scans = { e.requests.filter { if case .scan = $0 { true } else { false } }.count }
        let before = scans()
        m.leaveResult()
        await waitUntil("the second scan") { scans() == before + 1 }
        #expect(scans() == before + 1, "leaving a real result of apps reads the list again")
    }

    @Test func aDryRunDoesNotReadTheListAgain() async throws {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: "un-dry", developer: true)
        m.dryRun = true
        _ = try await confirmed(e, m, plan: "un-dry")
        e.script("execute", try unEvents("un-dry").filter {
            switch $0 { case .result, .appDone, .runDone: true; default: false }
        }.map { Step.event($0) })
        unClock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!r.rescan && r.apps.first?.engineState == "would-uninstall")
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct UninstallRootResultTests {
    private func outcome(reason: String, detail: String, by: String = "administrator") throws -> AppOutcome {
        let items = try unItems("un-dry")
        let plan = try #require(try unPlan("un-dry"))
        let results = [
            ItemOutcome(itemID: "p1", path: "/fake/home/Library/Application Support/zoom.us", state: "trashed", reason: "", bytes: 200, trashedTo: ""),
            ItemOutcome(itemID: "b1", path: "/Applications/zoom.us.app", state: "failed", reason: reason, bytes: 0, trashedTo: "", detail: detail, by: by),
        ]
        return try #require(AppPlan.outcomes(items: items, requested: ["b1", "p1", "r2", "r3"], accepted: plan.accepted.map(\.item),
                                             rejected: [], results: results, dryRun: false, plan: plan).first)
    }

    @Test func appManagementHasItsSentenceAndAButtonToItsPane() throws {
        let o = try outcome(reason: "app-management", detail: "")
        #expect(!o.done && o.paneKey == "app-management" && o.paneTitle == "Open App Management")
        #expect(o.reasonText.contains("App Management") && !o.reasonText.contains("app-management"))
    }

    @Test func aBackgroundItemThatStillRunsGetsTheEnginesSentenceAndTheExtensionsPane() throws {
        let said = "Its background item still runs. Switch the app off in Login Items and Extensions, then try again."
        let o = try outcome(reason: "owner-running", detail: said)
        #expect(o.paneKey == "extensions" && o.reasonText == said)
        // The plain form of an app that is open keeps its own words and no button.
        let plain = try outcome(reason: "owner-running", detail: "quit zoom.us to clean (zoom.us is running)")
        #expect(plain.paneKey == nil && plain.reasonText.contains("zoom.us is open"))
        // The person's own engine saying the same reason sends no button.
        let own = try outcome(reason: "owner-running", detail: said, by: "")
        #expect(own.paneKey == nil)
    }

    @Test func theEnginesNoteOfAnAppThatDidNotEndIsShownAsSent() throws {
        let items = try unItems("un-not-ready")
        let plan = try #require(try unPlan("un-not-ready"))
        let done = try unEvents("un-not-ready").compactMap { if case .appDone(let a) = $0 { a } else { nil } }
        let results = try unEvents("un-not-ready").compactMap { if case .result(let r) = $0 { r } else { nil } }.map {
            ItemOutcome(itemID: $0.item, path: $0.path, state: $0.state, reason: $0.reason, bytes: $0.bytes, trashedTo: $0.trashedTo,
                        detail: $0.detail, by: $0.by, record: $0.record, restore: $0.restore)
        }
        let o = try #require(AppPlan.outcomes(items: items, requested: ["b1", "p1", "r2", "r3"], accepted: plan.accepted.map(\.item),
                                              rejected: [], results: results, dryRun: false, plan: plan, appDone: done).first)
        #expect(!o.done && o.engineState == "not-uninstalled")
        #expect(o.engineNote.hasPrefix("Not uninstalled; zoom.us is running") && o.engineNote.hasSuffix("."))
        #expect(o.stays.contains { $0.reason == "app-incomplete" && $0.text.contains("nothing was moved") })
    }

    @Test func everyResultReasonOfThePartHasASentenceAndNoCode() {
        let codes = ["app-management", "macos", "stop-failed", "still-loaded", "bundle-not-moved", "owner-running", "app-incomplete",
                     "other-person", "bundle-refused", "startup-locked", "unreadable", "bad-reply"]
        for c in codes {
            let said = ResultText.text(reason: c, detail: "")
            #expect(ResultText.sentence(c) != nil && said != ResultText.unknownReason && !said.contains(c), Comment(rawValue: c))
        }
        #expect(AppRootText.note("not uninstalled; its files are in the Trash") == "Not uninstalled; its files are in the Trash.")
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct UninstallRootFollowUpTests {
    private func run(_ golden: String, planGolden: String? = nil) async throws -> (ModuleModel, DoneReport) {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: golden)
        let plan = try #require(try unPlan(planGolden ?? golden))
        e.script("plan", [.event(.planReady(plan))])
        m.toggleUninstall(try #require(m.appRows.first { $0.id == "k1" }))
        await m.clean()
        guard case .confirmPlan = m.state else { Issue.record("not confirming: \(m.state)"); throw CancellationError() }
        e.script("execute", try unEvents(golden).filter {
            switch $0 { case .result, .appDone, .runDone: true; default: false }
        }.map { Step.event($0) })
        unClock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); throw CancellationError() }
        return (m, r)
    }

    @Test func anAppTheHelperGaveNoAnswerForIsNeitherUninstalledNorNotUninstalled() async throws {
        let (_, r) = try await run("un-no-answer")
        let a = try #require(r.apps.first)
        #expect(a.isUnknown && !a.done && r.hasUnknownApp)
        #expect(a.headline == "It is not known whether zoom.us was uninstalled")
        #expect(a.engineNote == "Preen got no answer from the administrator helper. Part of zoom.us may have been moved: look in your Trash, then scan again.")
        #expect(a.reasonText.isEmpty && a.stays.isEmpty)
    }

    @Test func filesOfAnUninstalledAppThatStayedUnderLibraryAreSaidUnderTheAppLine() async throws {
        let (_, r) = try await run("un-part-stays")
        let a = try #require(r.apps.first)
        #expect(a.done && !a.isUnknown)
        #expect(a.engineNote == "zoom.us is uninstalled, but 1 of its files under /Library stayed: /Library/LaunchDaemons/us.zoom.ZoomDaemon.plist.")
        #expect(a.stays.first { $0.id == "r2" }?.text == "It is in use, so it was left alone. Close what uses it and clean again.")
    }

    @Test func everyPartTheHelperListsWithTheAppIsShown() async throws {
        for golden in ["un-held-rows", "un-part-stays", "un-dry"] {
            let plan = try #require(try unPlan(golden))
            let listed = plan.administrator?.apps.flatMap(\.parts) ?? []
            #expect(listed == ["r2", "r3"], Comment(rawValue: golden))
            let byID = Dictionary(try unItems(golden).map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
            let part = try #require(AppRootPart.make(key: "k1", plan: plan, byID: byID, acceptedIDs: plan.accepted.map(\.item)))
            let shown = Set(part.items.map(\.id))
            for id in listed { #expect(shown.contains(id), "\(golden): \(id) is listed and not shown") }
        }
    }

    @Test func anAppTheHelperBlocksIsBlockedInTheListEvenWhenTheOwnEngineDidNot() async throws {
        let m = try await unModel(ScriptedEngine(), golden: "un-root-blocked-row")
        let row = try #require(m.appRows.first)
        #expect(row.rootBlockedReason == "macos" && !m.uninstallTick(row).enabled)
        #expect(m.uninstallTick(row).reason == AppRootText.macos)
    }

    @Test func aRefusedFileGivesItsReasonOnTheAppAndItsFilesSayTheAppStays() throws {
        let plan = try #require(try unPlan("un-part-refused"))
        let items = try unItems("un-part-refused")
        let pv = AppPlan.preview(items: items, requested: ["p1", "b1", "r2", "r3"], accepted: plan.accepted.map(\.item),
                                 rejected: plan.rejected, dryRun: false, plan: plan)
        let app = try #require(pv.apps.first)
        let said = (app.refused + [app.bundleRefusal].compactMap { $0 }).map(\.text)
        #expect(said.contains("It is on the ignore list, so it was left alone."), "\(said)")
        #expect(said.contains("The app is not uninstalled, so this file stays."), "\(said)")
        #expect(said.allSatisfy { !$0.contains("(") && !$0.contains("refused as administrator") }, "\(said)")
    }

    @Test func aPlanThatDoesNotAgreeSaysSoWhereAPlanErrorIsShown() async throws {
        let e = ScriptedEngine()
        let m = try await unModel(e, golden: "un-mismatch")
        let err = try unEvents("un-mismatch").compactMap { if case .error(let x) = $0 { x } else { nil } }.first
        e.script("plan", [.event(.error(try #require(err)))])
        m.toggleUninstall(try #require(m.appRows.first))
        await m.clean()
        guard case .failed(let message, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(message.hasPrefix("Nothing was removed.") && !message.contains("root-plan-mismatch"))
    }
}
