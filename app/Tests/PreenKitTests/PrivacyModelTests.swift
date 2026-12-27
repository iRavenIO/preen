import Foundation
import Testing
@testable import PreenKit

private let signedOut = "You will be signed out of websites."
private let trashKeeps = "The Trash keeps it until you empty it."
private let historyNote = "Also clears the list of downloads and the suggestions in the address bar."

private func trace(_ id: String, _ group: String, _ title: String, label: String = "Profile 1", files: Int = 3,
                   blocked: String = "", by: String = "", owner: String = "") -> ItemBody {
    var i = ItemBody(id: id, path: "/Users/t/Library/\(id)", rule: "privacy.\(group)", module: "privacy", group: group,
                     title: title, risk: "never-auto", remove: "trash", sizeOnDisk: 100, nominalSize: 100,
                     blocked: blocked, blockedBy: by, label: label, note: historyNote,
                     members: (0..<files).map { "f\($0)" })
    if !owner.isEmpty { i.ownerID = owner; i.ownerQuittable = true; i.ownerKind = "app" }
    return i
}

private let history = trace("h", "browser-history", "Chrome history")
private let cookies = trace("c", "browser-cookies", "Chrome cookies")

private func privacyPlan(_ accepted: [(String, [String])], action: String = "trash", by: String = "",
                         rejected: [RejectedBody] = [], quits: [OwnerQuitBody] = []) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                                     accepted: accepted.map { AcceptedBody(item: $0.0, action: action, by: by, notes: $0.1) },
                                     rejected: rejected, ownerQuits: quits)))
}

private let bothNotes = [("h", [trashKeeps]), ("c", [signedOut, trashKeeps])]

@MainActor
private func privacyModel(_ items: [ItemBody], clock: Clock = Clock(), permanent: Bool = false,
                          notes: [NoteBody] = []) async -> (ModuleModel, ScriptedEngine) {
    let e = ScriptedEngine()
    var groups: [GroupBody] = []
    for g in ["browser-history", "browser-cookies", "recent-items"] {
        let n = items.filter { $0.group == g }.count
        groups.append(GroupBody(id: g, title: g, rules: ["privacy.\(g)"], items: n, size: Int64(n) * 100))
    }
    e.script("scan", items.map { .event(.item(ItemEvent(requestID: "x", item: $0))) }
        + [.event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: notes, groups: groups)))])
    let m = ModuleModel(id: "privacy", title: "Privacy", summary: "s", groups: [], client: e, now: { clock.date },
                        preferences: kitDevPrefs(), supportsPermanentDelete: permanent)
    m.ownerCheck = FakeOwnerCheck(.approved)
    await m.scan()
    m.setDryRun(false)
    return (m, e)
}

/// Ticks everything, answers the first question with every switch on, and stops at what comes next.
@MainActor
private func toSheet(_ m: ModuleModel, _ clock: Clock) async {
    for i in m.items { m.toggle(i) }
    await m.clean()
    for c in m.cleanPrompt?.ask ?? [] { m.setAsk(c.itemID, on: true) }
    clock.advance(1)
    await m.confirmClean()
}

private func preview(_ m: ModuleModel) async -> PrivacyPreview? {
    await MainActor.run { if case .confirmPrivacy(let p) = m.state { p } else { nil } }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct PrivacyModelTests {
    @Test func aChangeOfDeveloperModeClosesTheSheet() async {
        let clock = Clock()
        let (m, e) = await privacyModel([trace("h", "browser-history", "History")], clock: clock)
        e.script("plan", [privacyPlan([("h", [])])])
        await toSheet(m, clock)
        guard case .confirmPrivacy = m.state else { Issue.record("\(m.state)"); return }
        m.preferences.developerMode = false
        await waitUntil("the sheet closes") { if case .confirmPrivacy = m.state { false } else { true } }
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    @Test func aRealPlanIsDroppedWhenDryRunWasTurnedOnMeanwhile() async {
        let clock = Clock()
        let (m, e) = await privacyModel([trace("h", "browser-history", "History")], clock: clock)
        // Developer mode off: the clean is real, and the switch behind the mode still says dry run.
        m.setDryRun(true)
        m.preferences.developerMode = false
        e.script("plan", [.hold])
        let t = Task { await toSheet(m, clock) }
        await waitUntil("the plan request") { e.requests.contains { $0.type == "plan" } }
        m.preferences.developerMode = true
        if case .event(let ready) = privacyPlan([("h", [])]) { e.push(ready) }
        e.finishHeld()
        await finish(t)
        #expect(m.planNotice == OverviewText.settingChanged)
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    @Test func theEngineFieldsAreReadWithLimits() throws {
        let many = (0..<3000).map { "\"f\($0)\"" }.joined(separator: ",")
        let item = try JSONDecoder().decode(ItemBody.self, from: Data("{\"id\":\"a\",\"members\":[\(many)]}".utf8))
        #expect(item.members.count == ItemBody.maxMembers)
        let notes = (0..<20).map { _ in "\"\(String(repeating: "x", count: 5000))\"" }.joined(separator: ",")
        let a = try JSONDecoder().decode(AcceptedBody.self, from: Data("{\"item\":\"a\",\"notes\":[\(notes)]}".utf8))
        #expect(a.notes.count == ItemBody.maxNotes && a.notes.allSatisfy { $0.count == ItemBody.maxNoteLength })
        let s = try JSONDecoder().decode(SummaryBody.self, from: Data("{\"note\":\"\(String(repeating: "n", count: 5000))\"}".utf8))
        #expect(s.note.count == ItemBody.maxNoteLength)
    }

    @Test func nothingIsSelectedAndAGroupTickStillAsksForEach() async {
        let (m, _) = await privacyModel([history, cookies])
        #expect(m.selected.isEmpty)
        #expect(m.canSelect(m.items[0]))
        m.toggleGroup("browser-history")
        #expect(m.selected == ["h"])
        await m.clean()
        #expect(m.cleanPrompt?.ask.map(\.label) == ["Chrome history, Profile 1"])
        #expect(m.cleanPrompt?.askedOn.isEmpty == true, "every switch starts off")
    }

    @Test func linesWithoutATickSayTheEnginesWords() async {
        let firefox = "Firefox keeps history and bookmarks in one file. Clear the history in Firefox."
        let journal = "Open Google Chrome once and quit it, then scan again."
        let (m, _) = await privacyModel([trace("f", "browser-history", "Firefox history", files: 0, blocked: "firefox-history", by: firefox),
                                         trace("j", "browser-cookies", "Chrome cookies", blocked: "hot-journal", by: journal)])
        for (i, words) in zip(m.items, [firefox, journal]) {
            #expect(!m.canSelect(i))
            #expect(m.unselectableReason(i) == words)
        }
        #expect(PrivacyText.rowDetail(m.items[0]) == "Profile 1")
        #expect(PrivacyText.rowDetail(m.items[1]) == "Profile 1, 3 files")
    }

    @Test func aBrowserMacOSDidNotLetPreenReadIsNamedForItsGroup() async {
        let note = NoteBody(rule: "privacy.browser-history", path: "/Users/t/Library/Safari", reason: "no-access")
        let (m, _) = await privacyModel([history], notes: [note])
        #expect(m.accessNotes == [note])
        #expect(m.accessRules(group: "browser-history").contains(note.rule))
        #expect(!m.accessRules(group: "browser-cookies").contains(note.rule))
    }

    @Test func theSheetSaysEachSentenceOfThePlanOnceForItsItems() async {
        let clock = Clock()
        var h = history, c = cookies
        for i in [0, 1] {
            var x = i == 0 ? h : c
            x.blocked = "owner-running"; x.blockedBy = "Google Chrome"
            x.ownerID = "com.google.Chrome"; x.ownerQuittable = true; x.ownerKind = "app"
            if i == 0 { h = x } else { c = x }
        }
        let (m, e) = await privacyModel([h, c], clock: clock)
        e.script("plan", [privacyPlan(bothNotes, quits: [OwnerQuitBody(bundleID: "com.google.Chrome", name: "Google Chrome", items: 2, bytes: 200)])])
        await toSheet(m, clock)
        let p = await preview(m)
        #expect(p?.notes.map(\.text) == [trashKeeps, signedOut])
        #expect(p?.notes.first?.names == ["Chrome history, Profile 1", "Chrome cookies, Profile 1"])
        #expect(p?.notes.last?.names == ["Chrome cookies, Profile 1"])
        #expect(p?.ownerLines.first == "Google Chrome is open. Preen will quit it, clean, and open it again.")
        #expect(p?.trashLine == PrivacyText.goesToTrash)
        #expect(e.requests.contains { $0.type == "execute" } == false, "nothing runs before the sheet's button")
    }

    @Test func aPermanentChoiceStillMovesTracesToTheTrash() async {
        let clock = Clock()
        let (m, e) = await privacyModel([history], clock: clock, permanent: true)
        #expect(m.setRemoval(.deletePermanently))
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                                                          accepted: [AcceptedBody(item: "h", action: "trash", notes: [trashKeeps])],
                                                          removal: Removal.deletePermanently.rawValue)))])
        m.toggle(m.items[0])
        await m.clean()
        #expect(m.cleanPrompt?.lines == [PrivacyText.nextStep])
        m.setAsk("h", on: true); clock.advance(1); await m.confirmClean()
        #expect(await preview(m)?.trashLine == "These items go to the Trash all the same.")
    }

    @Test(arguments: [("delete", ""), ("delete-permanently", ""), ("trash", "administrator")])
    func aPlanThatDoesNotOnlyMoveTracesToTheTrashIsNotRun(action: String, by: String) async {
        let clock = Clock()
        let (m, e) = await privacyModel([history], clock: clock)
        e.script("plan", [privacyPlan([("h", [])], action: action, by: by)])
        await toSheet(m, clock)
        guard case .failed = m.state else { Issue.record("state: \(m.state)"); return }
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    private func report(_ results: [(String, String, String, String)], trashed: Int, failed: Int, note: String = "",
                        rejected: [RejectedBody] = []) async -> DoneReport? {
        let clock = Clock()
        let (m, e) = await privacyModel([history, cookies], clock: clock)
        e.script("plan", [privacyPlan(bothNotes, rejected: rejected)])
        e.script("execute", results.map { r in
            Step.event(.result(ResultEvent(requestID: "x", item: r.0, state: r.1, reason: r.2, dryRun: false, detail: r.3)))
        } + [runDone(SummaryBody(trashed: trashed, failed: failed, note: note))])
        await toSheet(m, clock)
        clock.advance(1)
        await m.confirmPlan()
        if case .done(let r) = m.state { return r }
        return nil
    }

    @Test func aWholeRunIsCleanedAndItsNoteIsAQuietLine() async {
        let r = await report([("h", "trashed", "", "3 files moved to the Trash")], trashed: 1, failed: 0,
                             note: "Log out and in again to see the change.")
        #expect(r?.title == "Cleaned")
        #expect(r?.runNote == "Log out and in again to see the change.")
        #expect(r?.results.first?.label == "Chrome history, Profile 1")
    }

    @Test func aPartlyMovedSetNeverLooksDone() async {
        let detail = "only 1 of 3 files moved to the Trash: History-shm; not moved: History-wal, History"
        let r = await report([("h", "failed", "trash-failed", detail)], trashed: 0, failed: 1)
        #expect(r?.title == "Partly cleaned, 1 item failed")
        #expect(r?.wentWell == false)
        #expect(r?.costsSomething == true)
        #expect(r?.nothingLine == nil)
        let said = r?.results.first?.reasonText ?? ""
        #expect(said == "Only part of it was moved. Only 1 of 3 files moved to the Trash: History-shm; not moved: History-wal, History.")
    }

    /// The words the engine writes after a changed file, read from its source, so that both sides stay one.
    @Test func theChangedFileWordsAreTheEngines() throws {
        var core = URL(fileURLWithPath: #filePath)
        for _ in 0..<4 { core.deleteLastPathComponent() }
        core.appendPathComponent("core/executor/browser.go")
        let source = try String(contentsOf: core, encoding: .utf8)
        #expect(source.contains("TextChangedOnTheWay = \"\(PrivacyText.changedOnTheWay)\""))
    }

    @Test func aChangedFileAloneIsNeverSaidToBeInPlace() async {
        let detail = "cookies.sqlite changed on the way and is in the Trash"
        #expect(PrivacyText.partlyMoved(detail: detail))
        let r = await report([("h", "failed", "changed-during-trash", detail)], trashed: 0, failed: 1)
        #expect(r?.wentWell == false)
        #expect(r?.costsSomething == true)
        #expect(r?.nothingLine == nil)
        let said = r?.results.first?.reasonText ?? ""
        #expect(said.hasSuffix(" cookies.sqlite changed on the way and is in the Trash."))
    }

    @Test func anUncheckedMoveCountsAsMovedAndSaysSo() async {
        let r = await report([("h", "trashed", "unverified", "3 files moved to the Trash")], trashed: 1, failed: 0)
        #expect(r?.trashed == 1)
        #expect(r?.removedAnything == true)
        let said = r?.results.first?.reasonText ?? ""
        #expect(said.contains("Preen was not allowed to look at it there to check it."))
    }

    @Test func theSheetNeverSaysThatPreenNeverDeletes() {
        #expect(!PrivacyText.goesToTrash.contains("never deletes"))
    }

    @Test func skippedAndRefusedItemsSayTheEnginesWords() async {
        let r = await report([("h", "skipped", "file-open", "Safari still uses these files.")], trashed: 0, failed: 0,
                             rejected: [RejectedBody(item: "c", reason: "owner-running", detail: "Google Chrome is running")])
        let texts = r?.leftAlone.map(\.text) ?? []
        #expect(texts == ["A program still has one of these files open, so nothing was moved. Safari still uses these files.",
                          "Its browser is open, so nothing was moved. Quit it and clean again. Google Chrome is running."])
        #expect(r?.leftAlone.last?.name == "Chrome cookies, Profile 1")
    }

    /// The reason codes the Go code of a set names, read from its source, so that a new one without words fails here.
    @Test func everyReasonASetCanEndWithHasItsWords() throws {
        var core = URL(fileURLWithPath: #filePath)
        for _ in 0..<4 { core.deleteLastPathComponent() }
        core.appendPathComponent("core")
        func text(_ p: String) throws -> String { try String(contentsOf: core.appendingPathComponent(p), encoding: .utf8) }
        var values = ["ReasonHotJournal": "hot-journal"]
        for f in ["executor/executor.go", "executor/files.go", "plan/plan.go", "plan/rootplan.go"] {
            for m in try text(f).matches(of: /(Reason\w+)\s+(?:Reason\s+)?=\s+"([a-z-]+)"/) { values[String(m.1)] = String(m.2) }
        }
        let used = try (text("executor/browser.go") + text("plan/browser.go")).matches(of: /\bReason[A-Z]\w+/).map { String($0.output) }
        #expect(used.count > 10, "the source was not read as expected")
        for name in Set(used).subtracting(["ReasonBlocked"]).sorted() + ["ReasonBlocked"] {
            guard let code = values[name] else { Issue.record("no value found for \(name)"); continue }
            #expect(PrivacyText.reasons[code] != nil, "no words for \(code)")
        }
        #expect(PrivacyText.reasons["unverified"] != nil)
    }

    @Test func theOverviewNeverHasAStepForPrivacy() {
        let o = OverviewModel(client: ScriptedEngine(), modules: [HelloModule(id: "cleanup", title: "Cleanup"),
                                                                  HelloModule(id: "privacy", title: "Privacy")])
        #expect(!o.startSteps.contains { $0.id == "privacy" })
        #expect(!o.startChips.contains { $0.id == "privacy" })
    }

    private func app(capabilities: [String]) async -> (AppModel, ScriptedEngine) {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t", modules: [
            HelloModule(id: "cleanup", title: "Cleanup"), HelloModule(id: "applications", title: "Applications"),
            HelloModule(id: "privacy", title: "Privacy")], capabilities: capabilities))
        e.script("scan", scanSteps([], groups: []))
        let a = AppModel(client: e, preferences: kitDevPrefs(), home: "/Users/t")
        await a.start()
        return (a, e)
    }

    @Test func thePageOpensThePermissionsInApplications() async {
        let (a, _) = await app(capabilities: ["permissions", "overview"])
        #expect(ModuleNames.layout(available: a.sidebarOrder).first { $0.title == "Protection" }?.ids == ["privacy"])
        #expect(a.overview?.startSteps.contains { $0.id == "privacy" } == false)
        a.chooseScreen("privacy")
        let apps = a.modules.first { $0.isApplications }!
        a.modules.first { $0.isPrivacy }?.onShowPermissions?()
        for _ in 0..<200 where apps.appFilter != .permissions { try? await Task.sleep(for: .milliseconds(10)) }
        #expect(a.selectedModuleID == "applications")
        #expect(apps.appFilter == .permissions)
    }

    @Test func withoutPermissionsThePageOffersNoLink() async {
        let (a, _) = await app(capabilities: [])
        #expect(a.modules.first { $0.isPrivacy }?.onShowPermissions == nil)
    }

    @Test func theFirefoxLineIsInNoFigure() throws {
        let row = #"{"id":"f","module":"privacy","group":"browser-history","size_on_disk":4096,"blocked":"firefox-history"}"#
        let plain = #"{"id":"c","module":"privacy","group":"browser-history","size_on_disk":4096}"#
        #expect(try JSONDecoder().decode(ItemBody.self, from: Data(row.utf8)).countedSize == 0)
        #expect(try JSONDecoder().decode(ItemBody.self, from: Data(plain.utf8)).countedSize == 4096)
    }
}
