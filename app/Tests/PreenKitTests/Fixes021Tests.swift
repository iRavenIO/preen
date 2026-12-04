import Foundation
import Testing
@testable import PreenKit

// The window's side of the fixes of version 0.2.1: a cancelled read, the sentence for a privacy list that cannot be
// read, a switch off that cannot be undone, an app that needs the helper, and a result that tells each fact once.

private let fixClock = Clock()

@MainActor
private func fixWait(_ what: String, _ cond: () -> Bool) async throws {
    let end = ContinuousClock.now + .seconds(20)
    while !cond() {
        if ContinuousClock.now > end { throw FixTimeout(what: what) }
        try await Task.sleep(for: .milliseconds(5))
    }
}

private struct FixTimeout: Error, CustomStringConvertible {
    var what: String
    var description: String { "timed out waiting for \(what)" }
}

private func fixRow(_ id: String, label: String, kind: String = "agent", enabled: String = "on", oneWay: Bool = false,
                    grantsState: String = "", grantsReason: String = "", by: String = "",
                    actions: [String] = []) -> StartupRowBody {
    StartupRowBody(id: id, kind: kind, scope: by.isEmpty ? "user" : "system", label: label,
                   plist: "/Users/t/Library/LaunchAgents/\(label).plist", program: "/opt/homebrew/bin/tool",
                   programState: "present", starts: ["at load"], enabled: enabled, loaded: enabled == "on" ? "yes" : "no",
                   running: "yes", change: by.isEmpty ? "you" : "administrator", by: by, actions: actions,
                   grantsState: grantsState, grantsReason: grantsReason, oneWay: oneWay)
}

private func fixList(_ rows: [StartupRowBody], snapshot: String = "snap1") -> Step {
    .event(.startup(StartupEvent(requestID: "x", snapshot: snapshot, taken: "2026-11-20T10:00:00Z", rows: rows,
                                 notes: StartupNotes())))
}

private func fixDone(_ action: String, state: String, reason: String = "", detail: String = "", label: String = "com.example.alpha") -> Step {
    .event(.startupDone(StartupDoneEvent(requestID: "x", action: action, state: state, reason: reason, detail: detail,
                                         label: label, kind: "agent", scope: "user", program: "/opt/homebrew/bin/tool")))
}

private func fixReads(_ e: ScriptedEngine) -> Int { e.requests.filter { $0 == .startup }.count }

// MARK: Rule 19: a cancelled read

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FixCancelledReadTests {
    @Test func aCancelledStartupReadSaysNothingAndTellsTheEngineToStop() async throws {
        let e = ScriptedEngine()
        e.script("startup", [.hold])
        let m = StartupModel(client: e)
        let t = Task { await m.screenAppeared() }
        try await fixWait("the read") { fixReads(e) == 1 }
        t.cancel()
        await t.value
        #expect(m.readFailure == nil && m.notice == nil && m.activity == .idle)
        #expect(e.requests.contains(.cancel(target: "c1")))
    }

    @Test func aCancelledReadClearsANoteThatWasThere() async throws {
        let e = ScriptedEngine()
        e.scriptEach("startup", [[], [.hold]])
        let m = StartupModel(client: e)
        await m.load()
        #expect(m.readFailure == StartupText.unreadList)
        let t = Task { await m.load() }
        try await fixWait("the second read") { fixReads(e) == 2 }
        // A new read starts with no old note.
        #expect(m.readFailure == nil)
        t.cancel()
        await t.value
        #expect(m.readFailure == nil)
    }

    @Test func aStreamThatReallyEndsWithoutAListSaysHowToGoOn() async {
        let e = ScriptedEngine()
        e.script("startup", [])
        let m = StartupModel(client: e)
        await m.load()
        #expect(m.readFailure == "The startup items could not be read. Try Refresh.")
        #expect(m.readFailure?.contains("helper") == false)
    }

    @Test func aChangeThatGotNoAnswerDoesNotBlameTheHelper() async {
        let e = ScriptedEngine()
        e.script("startup", [fixList([fixRow("r1", label: "com.example.alpha")])])
        e.script("startup_change", [])
        let m = StartupModel(client: e, now: { fixClock.date })
        await m.load()
        m.ask(.disable, m.snapshot!.rows[0])
        fixClock.advance(1)
        await m.confirm()
        #expect(m.notice == StartupText.noAnswer && m.notice?.contains("helper") == false)
        // The list was read again by itself.
        #expect(fixReads(e) == 2)
    }

    @Test func aCancelledPermissionsReadSaysNothingAndTellsTheEngineToStop() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.hold])
        let m = PermissionsModel(client: e)
        let t = Task { await m.loadIfNeeded() }
        try await fixWait("the read") { e.requests.contains(.permissions) }
        t.cancel()
        await t.value
        #expect(m.phase == .idle)
        #expect(e.requests.contains(.cancel(target: "c1")))
        // The next look at the screen reads again.
        e.script("permissions", [])
        await m.loadIfNeeded()
        #expect(m.phase == .failed("The permissions could not be read. Try Refresh."))
    }

    @Test func aCancelledMemoryReadTellsTheEngineToStopAndSaysNothing() async throws {
        let e = ScriptedEngine()
        e.script("memory", [.hold])
        let m = MemoryModel(client: e, now: { Date() }, ticker: MemoryClock())
        let t = Task { await m.fetch() }
        try await fixWait("the read") { e.requests.contains(.memory) }
        t.cancel()
        await t.value
        try await fixWait("the cancel") { e.requests.contains(.cancel(target: "c1")) }
        #expect(m.readFailure == nil)
    }
}

// MARK: Rule 5: the reason names the remedy

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FixPrivacyReasonTests {
    @Test func theLineOfARowFollowsTheReason() {
        func line(_ reason: String) -> String {
            StartupText.grantsLine(fixRow("r", label: "a", grantsState: "unknown", grantsReason: reason)) ?? ""
        }
        #expect(line("macos-refuses") == "What it may do: unknown. macOS keeps this list to itself on this version.")
        #expect(line("no-access") == "What it may do: unknown. Give Preen Full Disk Access to see them.")
        #expect(line("not-found") == "What it may do: unknown. macOS keeps your privacy choices in a place Preen could not find just now.")
        // An older engine sends no reason: it meant the access.
        #expect(line("") == "What it may do: unknown. Give Preen Full Disk Access to see them.")
        for r in ["macos-refuses", "not-found", "wrong-owner", "untested-version", "ambiguous", "moved"] {
            #expect(!line(r).contains("Full Disk Access"), Comment(rawValue: r))
        }
    }

    @Test func theBannerOfTheViewNamesTheAccessOnlyForNoAccess() async {
        func model(_ reason: String) async -> PermissionsModel {
            let e = ScriptedEngine()
            e.script("permissions", [.event(.permissions(PermissionsEvent(
                requestID: "x", snapshot: "s",
                sources: [PermSourceBody(name: "tcc-person", state: "unknown", reason: reason)], fullDiskAccessNeeded: true)))])
            let m = PermissionsModel(client: e)
            await m.refresh()
            return m
        }
        let noAccess = await model("no-access"), refuses = await model("macos-refuses"), notFound = await model("not-found")
        #expect(noAccess.fullDiskAccessHelps && noAccess.unknownSentence == "Give Preen Full Disk Access to see them.")
        #expect(!refuses.fullDiskAccessHelps)
        #expect(refuses.unknownSentence == "macOS keeps this list to itself on this version.")
        #expect(!notFound.fullDiskAccessHelps)
        #expect(PermissionsText.reason("macos-refuses") == "macOS keeps this list to itself on this version.")
    }
}

// MARK: Rules 15 and 17: a switch off that cannot be undone, and the list after every answer

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FixStartupChangeTests {
    @Test func theRowDecodesOneWayWithADefault() throws {
        let with = #"{"id":"r1","kind":"daemon","label":"com.cloudflare.cloudflared","one_way":true}"#
        let without = #"{"id":"r1","kind":"daemon","label":"com.example.x"}"#
        #expect(try JSONDecoder().decode(StartupRowBody.self, from: Data(with.utf8)).oneWay)
        #expect(try !JSONDecoder().decode(StartupRowBody.self, from: Data(without.utf8)).oneWay)
    }

    @Test func theSwitchOffConfirmationOfAOneWayRowSaysSo() {
        let line = "Preen cannot switch it on again: its program is not the system's own."
        for row in [fixRow("r1", label: "com.example.a", oneWay: true),
                    fixRow("r2", label: "com.example.d", kind: "daemon", oneWay: true, by: "administrator", actions: ["disable", "remove"])] {
            #expect(StartupText.confirmLines(row, .disable).contains(line), "\(row.id)")
            #expect(!StartupText.confirmLines(row, .remove).contains(line))
            #expect(!StartupText.confirmWarnings(row, .disable).contains("You can switch it on again here."))
        }
        let plain = fixRow("r3", label: "com.example.p")
        #expect(!StartupText.confirmLines(plain, .disable).contains(line))
        #expect(StartupText.confirmWarnings(plain, .disable).contains("You can switch it on again here."))
    }

    @Test func everyAnswerReadsTheListAgainAndARefusalShowsItsReasonOnce() async throws {
        for (state, reason) in [("refused", "not-offered"), ("failed", "disable-failed"), ("done", "")] {
            let e = ScriptedEngine()
            e.script("startup", [fixList([fixRow("r1", label: "com.example.alpha")])])
            // The engine's own detail line says again what the reason says, and tells the person to take a snapshot.
            e.script("startup_change", [fixDone("disable", state: state, reason: reason,
                                                detail: "This action is not offered for this item in this list.")])
            let m = StartupModel(client: e, now: { fixClock.date })
            await m.load()
            m.ask(.disable, m.snapshot!.rows[0])
            fixClock.advance(1)
            await m.confirm()
            #expect(fixReads(e) == 2, Comment(rawValue: state))
            let o = try #require(m.outcome)
            #expect(o.state == state)
            if state == "refused" {
                #expect(o.text == "com.example.alpha was not changed. This action is not offered for this item.")
                #expect(o.detail.isEmpty)
            }
            // Every sentence ends with a full stop.
            for t in [o.text, o.detail] where !t.isEmpty { #expect(t.hasSuffix("."), "\(t)") }
        }
    }

    @Test func aDetailIsShownOnlyWhenTheWindowHasNoWordsForTheReason() {
        func line(_ state: String, _ reason: String, _ detail: String) -> String {
            let d = StartupDoneEvent(requestID: "x", action: "disable", state: state, reason: reason, detail: detail,
                                     label: "a", kind: "agent", scope: "user", program: "")
            return StartupText.detailLine(d, text: StartupText.outcome(d, name: "A"))
        }
        // The engine's sentences come complete: nothing is added, changed or joined.
        let sent = "The plist is in your Trash. Put Back in Finder restores it, and Enable then loads it. The job was stopped."
        #expect(line("done", "", sent) == sent)
        #expect(line("refused", "not-offered", "This row was already acted on in this list.") == "")
        #expect(line("failed", "stop-failed", "launchd was asked to stop it and still lists it; nothing was moved.")
                == "launchd was asked to stop it and still lists it; nothing was moved.")
        #expect(line("refused", "brand-new-reason", "Something odd happened") == "Something odd happened")
    }

    @Test func aSentenceThatEndsTheSentenceBeforeTheNextOne() {
        #expect(StartupText.stopped("the engine stopped") == "the engine stopped.")
        #expect(StartupText.stopped("Done.") == "Done.")
        #expect(StartupText.stopped("What?") == "What?")
    }
}

// MARK: Rules 7 and 8: an app that needs the helper

private func fixApp(needsHelper: Bool = true, size: Int64 = 400_000_000) -> [ItemBody] {
    [ItemBody(id: "b1", path: "/Applications/Headspace.app", rule: "apps.bundle", module: "applications", group: "installed-apps",
              title: "Headspace", risk: "review", remove: "trash", sizeOnDisk: size, nominalSize: size, appKey: "k1",
              app: "com.headspace.app", appName: "Headspace", part: "bundle", match: "bundle", appDefault: !needsHelper,
              needsHelper: needsHelper),
     ItemBody(id: "p1", path: "/Users/t/Library/Application Support/Headspace", rule: "apps.part", module: "applications",
              group: "installed-apps", title: "Headspace", risk: "review", remove: "trash", sizeOnDisk: 2_000_000, nominalSize: 2_000_000,
              appKey: "k1", app: "com.headspace.app", appName: "Headspace", part: "support", match: "id", appDefault: true)]
}

@MainActor
private func fixAppsModel(_ e: ScriptedEngine, helperReady: Bool, notes: [NoteBody] = []) -> ModuleModel {
    e.script("scan", fixApp().map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) }
             + [.event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: notes,
                                               groups: [GroupBody(id: "installed-apps", title: "Installed apps", items: 2, size: 402_000_000)])))])
    let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                        groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps")], client: e,
                        now: { fixClock.date }, preferences: kitDevPrefs())
    m.supportsRootUninstall = true
    m.helperReady = helperReady
    return m
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FixNeedsHelperTests {
    @Test func theFieldDecodesWithADefault() throws {
        let with = #"{"id":"b1","path":"/Applications/H.app","needs_helper":true}"#
        let without = #"{"id":"b1","path":"/Applications/H.app"}"#
        #expect(try JSONDecoder().decode(ItemBody.self, from: Data(with.utf8)).needsHelper)
        #expect(try !JSONDecoder().decode(ItemBody.self, from: Data(without.utf8)).needsHelper)
        let u = #"{"app_key":"k","name":"H","needs_helper":true}"#
        #expect(try JSONDecoder().decode(OverviewUnusedApp.self, from: Data(u.utf8)).needsHelper)
    }

    @Test func theRowIsListedWithItsSizeAndCannotBeTicked() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        await m.scan()
        let row = try #require(m.appRows.first)
        #expect(row.size >= 400_000_000)
        let tick = m.uninstallTick(row)
        #expect(!tick.enabled && tick.state == .off)
        #expect(tick.reason == "An administrator must remove this app. Switch on Preen's helper, then scan again.")
        m.toggleUninstall(row)
        #expect(m.selected.isEmpty)
        #expect(m.unselectableReason(row.bundle!) == tick.reason)
    }

    @Test func whenTheHelperIsReadyTheLineSaysToScanAgain() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: true)
        await m.scan()
        let tick = m.uninstallTick(try #require(m.appRows.first))
        #expect(!tick.enabled && tick.reason == "Preen's helper took no part in this scan.")
    }

    @Test func theLineSwitchesWhenTheHelperBecomesReady() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        await m.scan()
        let row = try #require(m.appRows.first)
        #expect(m.uninstallTick(row).reason?.hasPrefix("An administrator must remove") == true)
        // Something is ticked, so the module does not scan by itself.
        m.toggle(try #require(m.items.first { $0.id == "p1" }))
        await m.helperReadinessChanged(ready: true)
        #expect(m.uninstallTick(row).reason == "Preen's helper took no part in this scan.")
    }

    @Test func aHelperThatBecomesReadyWithNothingTickedScansAgainByItself() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        await m.scan()
        #expect(m.scanHadNoRootPart && !m.rootPartMissing)
        await m.helperReadinessChanged(ready: true)
        #expect(e.requests.filter { if case .scan = $0 { true } else { false } }.count == 2)
        // That scan began with the helper ready: there is nothing to say any more.
        #expect(!m.scanHadNoRootPart && !m.rootPartMissing)
    }

    @Test func withSomethingTickedTheModuleSaysSoQuietlyAndWaits() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        await m.scan()
        m.toggle(try #require(m.items.first { $0.id == "p1" }))
        await m.helperReadinessChanged(ready: true)
        #expect(e.requests.filter { if case .scan = $0 { true } else { false } }.count == 1)
        #expect(m.rootPartMissing)
        #expect(AppRootText.helperReadyLine == "Preen's helper took no part in this scan, so apps that need an administrator cannot be removed yet.")
        #expect(AppRootText.scanAgain == "Try Again")
        // Taking the tick back leaves the line; a scan removes it.
        await m.scan()
        #expect(!m.rootPartMissing)
    }

    @Test func aScanNoteAboutAMissingRootPartHasTheSameEffectAsABeginWithoutTheHelper() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: true, notes: [NoteBody(rule: "apps.bundle", reason: AppRootText.noRootPartReason)])
        await m.scan()
        #expect(m.scanHadNoRootPart && m.rootPartMissing)
        let said = AppRootText.scanNote(reason: AppRootText.noRootPartReason, detail: "")
        #expect(said == AppRootText.helperReadyLine)
    }

    @Test func theOverviewLineOfAnUnusedAppSaysAnAdministratorMustRemoveIt() {
        let a = OverviewUnusedApp(appKey: "k1", name: "Headspace", size: 400_000_000, lastOpened: "2026-01-01T00:00:00Z", needsHelper: true)
        let card = OverviewText.appsCard(OverviewSummary(apps: OverviewApps(state: "ok", installed: 1, unused: [a], unusedCount: 1, unusedSize: 400_000_000)))
        #expect(card.lines.first?.text.hasSuffix(", an administrator must remove it") == true)
    }
}

// MARK: Rule 20: each fact once

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FixResultTests {
    static let said = "an administrator must remove this app; switch on Preen's helper, then scan again"

    private func failedUninstall(note: String = "") -> (AppOutcome, [ItemOutcome]) {
        let items = fixApp(needsHelper: false)
        let results = [
            ItemOutcome(itemID: "b1", path: "/Applications/Headspace.app", state: "failed", reason: "needs-helper", bytes: 0,
                        trashedTo: "", detail: Self.said),
            ItemOutcome(itemID: "p1", path: "/Users/t/Library/Application Support/Headspace", state: "skipped", reason: "app-stays",
                        bytes: 0, trashedTo: "", detail: "the app could not be removed, so its files were left alone"),
        ]
        let done = note.isEmpty ? [] : [AppDoneEvent(appKey: "k1", name: "Headspace", item: "b1", state: "not-uninstalled", note: note)]
        let a = AppPlan.outcomes(items: items, requested: ["b1", "p1"], accepted: ["b1", "p1"], rejected: [], results: results,
                                 dryRun: false, appDone: done)
        return (a[0], results)
    }

    @Test func theNewReasonsHaveTheirSentences() {
        #expect(ResultText.sentence("needs-helper") == "An administrator must remove this app. Switch on Preen's helper, then scan again.")
        #expect(ResultText.sentence("app-stays") == "The app could not be removed, so its files were left alone.")
        // The engine's remark says again what the sentence says: it is not added in brackets.
        #expect(ResultText.text(reason: "needs-helper", detail: Self.said) == ResultText.sentence("needs-helper"))
        #expect(ResultText.text(reason: "app-stays", detail: "x y") == "X y.")
        #expect(ResultText.text(reason: "app-stays", detail: "") == ResultText.sentence("app-stays"))
    }

    @Test func theCauseIsSaidOnceOnTheCard() {
        let (a, _) = failedUninstall()
        #expect(!a.done && a.quiet)
        #expect(a.cause == "An administrator must remove this app. Switch on Preen's helper, then scan again.")
        #expect(!a.headline.contains("administrator"))
        // The engine's note, when there is one, is the cause: the two are never both shown.
        let (b, _) = failedUninstall(note: "not uninstalled; the app needs an administrator")
        #expect(b.cause == b.reasonText && b.engineCause == "the app needs an administrator")
    }

    @Test func aListUnderTheCardGivesTheItemItsShortReason() {
        let (a, results) = failedUninstall()
        let fail = results[0]
        #expect(fail.reasonText == ResultText.sentence("needs-helper"))
        // A reason with an engine remark: the card has the remark, the list only the sentence.
        let withRemark = ItemOutcome(itemID: "b1", path: "/p", state: "failed", reason: "command-failed", bytes: 0, trashedTo: "", detail: "exit status 1")
        #expect(withRemark.reasonText.contains("(exit status 1)"))
        #expect(withRemark.shortReasonText == ResultText.sentence("command-failed"))
        // A part left alone because the app stayed is not listed under the card: the card's second line says it once.
        #expect(a.stays.isEmpty)
        // The engine says why the files stayed: its words, once.
        #expect(a.afterLine == "The app could not be removed, so its files were left alone.")
        #expect(a.headline == "Headspace was not uninstalled")
    }

    @Test func theSecondLineHasTheStoppedJobsAndTheStateOfTheFiles() throws {
        let items = fixApp(needsHelper: false)
        let text = "Preen stopped its jobs: com.acme.agent. They start again at the next login."
        // The bundle's result comes first, then its parts, as the engine orders a run.
        let results = [
            ItemOutcome(itemID: "b1", path: "/Applications/Headspace.app", state: "failed", reason: "remove-failed", bytes: 0,
                        trashedTo: "", stoppedText: text),
            ItemOutcome(itemID: "p1", path: "/p", state: "skipped", reason: "app-stays", bytes: 0, trashedTo: ""),
        ]
        let done = [AppDoneEvent(appKey: "k1", name: "Headspace", item: "b1", state: "not-uninstalled", note: "not uninstalled; it could not be removed",
                                 stoppedJobs: ["com.acme.agent"], stoppedText: text)]
        let a = try #require(AppPlan.outcomes(items: items, requested: ["b1", "p1"], accepted: ["b1", "p1"], rejected: [], results: results,
                                              dryRun: false, appDone: done).first)
        #expect(a.afterLine == "None of its files were moved. \(text)")
        // Parts that stayed with the engine's own detail: that detail is the line, not a sentence of the window's.
        let results2 = [results[0],
                        ItemOutcome(itemID: "p1", path: "/p", state: "skipped", reason: "app-stays", bytes: 0, trashedTo: "",
                                    detail: "the app was already gone, so its files were left alone")]
        let c = try #require(AppPlan.outcomes(items: items, requested: ["b1", "p1"], accepted: ["b1", "p1"], rejected: [], results: results2,
                                              dryRun: false, appDone: done).first)
        #expect(c.afterLine.hasPrefix("The app was already gone, so its files were left alone."))
        #expect(a.stoppedText == text)
        // The cause is the sentence of the reason, once; the note's cause is not added.
        #expect(a.cause == ResultText.sentence("remove-failed"))
        // A plain "not uninstalled" note has no cause of its own.
        let plain = [AppDoneEvent(appKey: "k1", name: "Headspace", item: "b1", state: "not-uninstalled", note: "not uninstalled")]
        let b = try #require(AppPlan.outcomes(items: items, requested: ["b1", "p1"], accepted: ["b1", "p1"], rejected: [], results: results,
                                              dryRun: false, appDone: plain).first)
        #expect(b.engineCause.isEmpty && b.cause == ResultText.sentence("remove-failed"))
    }

    @Test func theFilesThatStayedOnTheMacAreListedOnceUnderTheApp() throws {
        let line = #"{"type":"app_done","request_id":"1","app_key":"k1","state":"uninstalled","left":["/Library/PrivilegedHelperTools/x","/Users/p/Library/Caches/x"]}"#
        guard case .appDone(let ev) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("not app_done"); return }
        #expect(ev.left == ["/Library/PrivilegedHelperTools/x", "/Users/p/Library/Caches/x"])
        #expect(try JSONDecoder().decode(AppDoneEvent.self, from: Data(#"{"app_key":"k"}"#.utf8)).left.isEmpty)
        let items = fixApp(needsHelper: false)
        let results = [ItemOutcome(itemID: "b1", path: "/Applications/Headspace.app", state: "trashed", reason: "", bytes: 5, trashedTo: "/t"),
                       ItemOutcome(itemID: "p1", path: "/p", state: "failed", reason: "remove-failed", bytes: 0, trashedTo: "")]
        let a = try #require(AppPlan.outcomes(items: items, requested: ["b1", "p1"], accepted: ["b1", "p1"], rejected: [], results: results,
                                              dryRun: false, appDone: [ev]).first)
        #expect(a.done && a.leftOnMac == ev.left)
        let none = try #require(AppPlan.outcomes(items: items, requested: ["b1", "p1"], accepted: ["b1", "p1"], rejected: [], results: results,
                                                 dryRun: false).first)
        #expect(none.leftOnMac.isEmpty)
    }

    @Test func theNewFieldsDecodeWithDefaults() throws {
        let r = #"{"type":"result","request_id":"1","item":"b1","state":"failed","reason":"x","stopped_jobs":["a"],"stopped_text":"Preen stopped its jobs: a."}"#
        guard case .result(let ev) = try EngineEvent.decode(line: Data(r.utf8)) else { Issue.record("not a result"); return }
        #expect(ev.stoppedJobs == ["a"] && ev.stoppedText == "Preen stopped its jobs: a.")
        let old = #"{"type":"result","request_id":"1","item":"b1","state":"failed","reason":"x"}"#
        guard case .result(let o) = try EngineEvent.decode(line: Data(old.utf8)) else { return }
        #expect(o.stoppedJobs.isEmpty && o.stoppedText.isEmpty)
        #expect(try JSONDecoder().decode(AppDoneEvent.self, from: Data(#"{"app_key":"k","stopped_text":"t"}"#.utf8)).stoppedText == "t")
    }

    @Test func theSettingsStepThatDidNotRunIsSaidOnce() {
        let s = SettingsDoneEvent(appKey: "k1", name: "Headspace", resets: [],
                                  detail: "the app could not be removed, so its permissions were left alone")
        #expect(UninstallText.lines(s).map(\.text) == ["The app could not be removed, so its permissions were left alone."])
    }

    @Test func theNoRootPartNoteIsNotListedBecauseTheQuietLineSaysIt() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: true, notes: [NoteBody(rule: "", reason: "no-root-part", detail: "The helper was not part of this scan.")])
        await m.scan()
        #expect(AppRootText.noRootPartReason == "no-root-part")
        #expect(m.scanHadNoRootPart && m.listedNotes.isEmpty && m.infoNotes.isEmpty)
    }

    @Test func aReportKnowsWhichItemsTheCardsCover() {
        let (a, results) = failedUninstall()
        var r = DoneReport(deleted: 0, trashed: 0, skipped: 1, failed: 1, freedBytes: 0, trashedBytes: 0, dryRun: false,
                           results: results, rejections: [], freeBefore: nil, freeAfter: nil)
        r.apps = [a]
        #expect(r.appItemIDs == ["b1", "p1"])
    }

    @Test func aRefusalThatChangedNothingIsQuietAndOnlyDamageIsAWarning() {
        let (a, results) = failedUninstall()
        var r = DoneReport(deleted: 0, trashed: 0, skipped: 1, failed: 1, freedBytes: 0, trashedBytes: 0, dryRun: false,
                           results: results, rejections: [], freeBefore: nil, freeAfter: nil)
        r.apps = [a]
        #expect(r.problemCount == 2 && !r.costsSomething)
        // The same run, but part of the app's files went to the Trash while the app stayed: that changed the Mac.
        var moved = a
        moved.inTrash = 2
        #expect(!moved.quiet)
        var r2 = r
        r2.apps = [moved]
        #expect(r2.costsSomething)
        // An item that was partly deleted costs data.
        var r3 = r
        r3.results = [ItemOutcome(itemID: "x", path: "/p", state: "failed", reason: "incomplete", bytes: 10, trashedTo: "")]
        #expect(r3.costsSomething)
        // A failure with a run that did something before it stopped.
        var r4 = DoneReport(deleted: 0, trashed: 1, skipped: 0, failed: 0, freedBytes: 0, trashedBytes: 5, dryRun: false,
                            results: [], rejections: [], freeBefore: nil, freeAfter: nil)
        r4.error = ErrorBody(code: "x", message: "stopped")
        #expect(r4.costsSomething)
    }

    @Test func theResetThatCouldNotBeCheckedIsWordedAsSpecified() {
        let s = SettingsDoneEvent(appKey: "k1", name: "Headspace", resets: [ResetReportBody(key: "kTCCServiceCamera", service: "kTCCServiceCamera", plain: "Camera", state: "unknown")])
        let lines = UninstallText.lines(s).map(\.text)
        #expect(lines == ["Camera: macOS took the reset; Preen could not check it."])
    }
}

// MARK: Rules 22 to 25: scanning again by itself, one decision, and commands that name the engine

private func scanCount(_ e: ScriptedEngine) -> Int { e.requests.filter { if case .scan = $0 { true } else { false } }.count }

private func fixScanSteps(notes: [NoteBody] = []) -> [Step] {
    fixApp().map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) }
        + [.event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: notes,
                                          groups: [GroupBody(id: "installed-apps", title: "Installed apps", items: 2, size: 402_000_000)])))]
}

private let noRootNote = NoteBody(rule: "apps.bundle", reason: AppRootText.noRootPartReason)

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FixScanAgainByItselfTests {
    @Test func aHelperThatBecomesReadyBeforeTheScanEndsMakesOneMoreScanAtItsEnd() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        e.scriptEach("scan", [fixScanSteps().dropLast() + [.hold], fixScanSteps()])
        let first = Task { await m.scan() }
        try await fixWait("the first scan") { scanCount(e) == 1 }
        // The helper is ready while the scan runs: nothing happens yet.
        await m.helperReadinessChanged(ready: true)
        #expect(scanCount(e) == 1)
        e.push(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: [],
                                       groups: [GroupBody(id: "installed-apps", title: "Installed apps", items: 2, size: 402_000_000)])))
        e.finishHeld()
        await first.value
        #expect(scanCount(e) == 2)
        #expect(!m.scanHadNoRootPart && !m.rootPartMissing)
    }

    @Test func aHelperThatBecomesReadyAfterTheScanMakesOneMoreScan() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        await m.scan()
        await m.helperReadinessChanged(ready: true)
        #expect(scanCount(e) == 2)
    }

    @Test func aTickThePersonChangedHoldsTheScanBackAndTheLineShows() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        await m.scan()
        let p1 = try #require(m.items.first { $0.id == "p1" })
        m.toggle(p1)
        m.toggle(p1)   // Back to nothing ticked, but the person changed it.
        #expect(m.selected.isEmpty)
        await m.helperReadinessChanged(ready: true)
        #expect(scanCount(e) == 1 && m.rootPartMissing)
    }

    @Test func theTicksTheScanSetItselfAreNoChange() async throws {
        let e = ScriptedEngine()
        var part = fixApp()[1]
        part.preselected = true
        e.script("scan", [.event(.item(ItemEvent(requestID: "x", item: fixApp()[0]))),
                          .event(.item(ItemEvent(requestID: "x", item: part))),
                          .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: [],
                                                         groups: [GroupBody(id: "installed-apps", title: "Installed apps", items: 2, size: 402_000_000)])))])
        let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                            groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps")], client: e,
                            now: { fixClock.date }, preferences: kitDevPrefs())
        m.supportsRootUninstall = true
        await m.scan()
        #expect(!m.selected.isEmpty)
        await m.helperReadinessChanged(ready: true)
        #expect(scanCount(e) == 2)
    }

    @Test func aScanThatStillHasNoRootPartIsNotRepeatedUntilTheHelperChangesAgain() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        e.script("scan", fixScanSteps(notes: [noRootNote]))
        await m.scan()
        await m.helperReadinessChanged(ready: true)
        #expect(scanCount(e) == 2)
        // The scan made by itself still has no root part: the line shows and no third scan comes.
        #expect(m.rootPartMissing)
        await m.helperReadinessChanged(ready: true)
        #expect(scanCount(e) == 3)   // The state was reported again: a new moment, one more scan.
        #expect(m.rootPartMissing)
        // Without a change of state, a scan that ends with the line showing does not start another.
        await m.scan()
        #expect(scanCount(e) == 4 && m.rootPartMissing)
    }

    @Test func aModuleThatShowsTheOverviewsScanNeverScansByItself() async throws {
        let e = ScriptedEngine()
        let m = fixAppsModel(e, helperReady: false)
        let session = OverviewSession(id: "ov1", items: fixApp(), groups: [GroupBody(id: "installed-apps", title: "Installed apps", items: 2, size: 402_000_000)],
                                      scannedAt: Date(), scanHadNoRootPart: true)
        #expect(m.adopt(session, selection: nil))
        #expect(m.isFromOverview && m.scanHadNoRootPart && !m.rootPartMissing)
        await m.helperReadinessChanged(ready: true)
        #expect(scanCount(e) == 0)
        #expect(m.rootPartMissing)
        // The line's Scan Again does what it did: a scan of its own.
        await m.scan()
        #expect(scanCount(e) == 1 && !m.isFromOverview)
    }

    @Test func theOverviewsScanCarriesWhetherItHadARootPart() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        ovScript(e, rec)
        let o = ovModel(e, rec: rec)
        o.supportsRootUninstall = true
        await o.scan()
        #expect(o.moduleSession?.scanHadNoRootPart == true)
        o.helperReady = true
        await o.scan()
        #expect(o.moduleSession?.scanHadNoRootPart == false)
    }

    @Test func theOverviewScansAgainByItselfOnlyWhileItsSummaryIsShown() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        ovScript(e, rec)
        let o = ovModel(e, rec: rec)
        o.supportsRootUninstall = true
        await o.scan()
        #expect(!o.selection.selected.isEmpty)   // The scan set default ticks: they are no change.
        func scans() -> Int { e.requests.filter { $0.type == "scan" }.count }
        #expect(scans() == 1)
        // Another screen is shown: the line waits.
        await o.helperReadinessChanged(ready: true)
        #expect(scans() == 1 && o.rootPartMissing)
        // Its own summary is shown, and the helper's state is reported again.
        o.summaryIsShown = { true }
        await o.helperReadinessChanged(ready: false)
        await o.helperReadinessChanged(ready: true)
        #expect(scans() == 2 && !o.scanHadNoRootPart)
    }

    @Test func aTickOfThePersonHoldsTheOverviewBack() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        ovScript(e, rec)
        let o = ovModel(e, rec: rec)
        o.supportsRootUninstall = true
        o.summaryIsShown = { true }
        await o.scan()
        o.toggleReady()
        await o.helperReadinessChanged(ready: true)
        #expect(e.requests.filter { $0.type == "scan" }.count == 1 && o.rootPartMissing)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FixSystemFileLineTests {
    private func gone() -> ItemBody {
        ItemBody(id: "s", path: "/Library/PrivilegedHelperTools/com.gone.tool", rule: "apps.leftover", module: "applications",
                 group: "leftovers", title: "com.gone.tool", risk: "never-auto", remove: "trash", sizeOnDisk: 4096, nominalSize: 4096,
                 blocked: "needs-admin", blockedBy: "a helper tool", appKey: "", app: "com.gone.tool", appName: "com.gone.tool", part: "system")
    }

    @Test func withAReadyHelperAndAScanWithoutARootPartTheLineSaysToScanAgainAndShowsNoCommand() {
        let n = AppText.systemNote(gone(), rootPartMissing: true)
        #expect(n.text == "Preen's helper took no part in this scan." && n.commands.isEmpty)
        let plain = AppText.systemNote(gone())
        #expect(plain.text == "Needs an administrator. Run this in Terminal:" && !plain.commands.isEmpty)
    }
}

@Suite(.timeLimit(.minutes(2))) struct FixEngineCommandTests {
    private let app = "/Applications/Preen.app/Contents/Helpers/preen"

    @Test func aPathOfPlainCharactersIsNotQuoted() {
        #expect(EngineCommand.quoted(app) == app)
        #expect(EngineCommand.sudo("root x", enginePath: app) == "sudo \(app) root x")
    }

    @Test func aPathThatNeedsQuotingIsQuoted() {
        #expect(EngineCommand.quoted("/Users/a b/Preen.app/preen") == "'/Users/a b/Preen.app/preen'")
        #expect(EngineCommand.quoted("/Users/a'b/preen") == "'/Users/a'\\''b/preen'")
        #expect(EngineCommand.quoted("/x/y+z/preen") == "'/x/y+z/preen'")
        #expect(EngineCommand.sudo("memory free", enginePath: "/My Apps/preen") == "sudo '/My Apps/preen' memory free")
    }

    @Test func theDefaultPathIsTheEngineInsideTheApp() {
        #expect(EngineCommand.path == PreenKit.engineURL().path)
        #expect(EngineCommand.sudo("memory free").hasPrefix("sudo "))
        #expect(!EngineCommand.sudo("memory free").contains("sudo preen"))
    }

    @Test func everyCommandTheWindowShowsStartsWithTheEnginePath() {
        let p = "/Applications/Preen.app/Contents/Helpers/preen"
        let daemon = ItemBody(id: "d", path: "/Library/LaunchDaemons/com.gone.tool.plist", rule: "apps.leftover", module: "applications",
                              group: "leftovers", title: "t", risk: "never-auto", remove: "trash", sizeOnDisk: 1, nominalSize: 1,
                              blocked: "needs-admin", blockedBy: "a launch daemon", appKey: "", app: "com.gone.tool", appName: "com.gone.tool", part: "system")
        let cmds = AppText.systemCommands(daemon, enginePath: p)
        #expect(cmds.count == 2 && cmds.allSatisfy { $0.hasPrefix("sudo \(p) root ") })
        let row = StartupRowBody(id: "r", kind: "daemon", scope: "system", label: "com.example.d", plist: "/Library/LaunchDaemons/com.example.d.plist",
                                 app: "", appName: "", program: "/usr/local/bin/t", programState: "present", starts: ["at load"],
                                 enabled: "on", loaded: "yes", running: "no", broken: false, brokenWhy: "", change: "administrator",
                                 whyNot: "", locks: [])
        #expect(StartupText.sudoCommand(row, .disable, enginePath: p) == "sudo \(p) root disable-daemon com.example.d")
        #expect(StartupText.sudoCommand(row, .enable, enginePath: "/A B/preen") == "sudo '/A B/preen' root enable-daemon com.example.d")
        #expect(MemoryText.freeCommand(enginePath: p) == "sudo \(p) memory free")
    }

    @Test func aCommandTheEngineSentIsChangedOnlyAtItsStart() {
        let p = "/Applications/Preen.app/Contents/Helpers/preen"
        #expect(EngineCommand.fromEngine("sudo preen root remove-system-file a /b", enginePath: p) == "sudo \(p) root remove-system-file a /b")
        #expect(EngineCommand.fromEngine("preen root remove-system-file a /b", enginePath: p) == "sudo \(p) root remove-system-file a /b")
        #expect(EngineCommand.fromEngine("sudo launchctl bootout system/com.x.preen ", enginePath: p) == "sudo launchctl bootout system/com.x.preen ")
        #expect(EngineCommand.fromEngine("sudo preen", enginePath: p) == "sudo preen")
        #expect(EngineCommand.fromEngine("echo sudo preen x", enginePath: p) == "echo sudo preen x")
    }
}
