import Foundation
import Testing
@testable import PreenKit

// The applications module in the model: what ticking an app takes, the
// confirmation before anything runs, and the outcome per app. The items come
// from the engine's recorded stream (core/serve/testdata/apps.out.jsonl).

private func repoRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

/// The recorded line with its placeholders filled the way the golden decode
/// test fills them, and the app placeholder given a name.
private func filled(_ line: String) -> String {
    var s = line
    s = s.replacingOccurrences(of: "\"$SIZE\"", with: "4096")
    s = s.replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-13T10:00:00Z\"")
    s = s.replacingOccurrences(of: "$HOME", with: "/Users/test")
    s = s.replacingOccurrences(of: "$SYS", with: "/Users/test/sys")
    s = s.replacingOccurrences(of: "$SESSION", with: "9b8c7d6e5f4a3b21")
    s = s.replacingOccurrences(of: "$APP[0]", with: "k1")
    var out = ""
    var rest = Substring(s)
    while let r = rest.range(of: "$ITEM[") {
        out += rest[..<r.lowerBound]
        rest = rest[r.upperBound...]
        let digits = rest.prefix { $0.isNumber }
        rest = rest.dropFirst(digits.count + 1)
        out += "item\(digits)"
    }
    return out + rest
}

/// The items and the end of the recorded scan of the applications module.
private func recordedApps() throws -> (items: [ItemBody], done: ScanDoneEvent) {
    let root = try #require(repoRoot(), "repo root not found")
    let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/apps.out.jsonl"), encoding: .utf8)
    var items: [ItemBody] = []
    var done: ScanDoneEvent?
    for line in text.split(separator: "\n") where !line.isEmpty {
        switch try EngineEvent.decode(line: Data(filled(String(line)).utf8)) {
        case .item(let i): items.append(i.item)
        case .scanDone(let d): done = d
        default: break
        }
    }
    return (items, try #require(done))
}

private func appsEngine(_ items: [ItemBody], _ done: ScanDoneEvent) -> ScriptedEngine {
    let e = ScriptedEngine()
    e.script("scan", items.map { Step.event(.item(ItemEvent(requestID: "x", item: $0))) } + [.event(.scanDone(done))])
    return e
}

/// One clock for the tests of this file. It only moves forward.
private let appsClock = Clock()

/// Waits out the arming time of the confirmation, then confirms.
@MainActor
private func confirm(_ m: ModuleModel) async {
    appsClock.advance(1)
    await m.confirmPlan()
}

@MainActor
private func appsModel(_ e: ScriptedEngine, clock: Clock = Clock(), developerMode: Bool = true,
                       permanent: Bool = false) -> ModuleModel {
    ModuleModel(id: "applications", title: "Applications", summary: "s",
                groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps"),
                         HelloModuleGroup(id: "leftovers", title: "Leftovers of removed apps")],
                client: e, now: { clock.date },
                preferences: developerMode ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore()),
                supportsPermanentDelete: permanent)
}

/// The recorded scan, changed by `edit`, in a model that has finished it.
@MainActor
private func scannedApps(clock: Clock = appsClock, developerMode: Bool = true, permanent: Bool = false,
                         edit: (inout [ItemBody]) -> Void = { _ in }) async throws -> (ModuleModel, ScriptedEngine) {
    var (items, done) = try recordedApps()
    edit(&items)
    let e = appsEngine(items, done)
    let m = appsModel(e, clock: clock, developerMode: developerMode, permanent: permanent)
    await m.scan()
    // The list of apps opens at once.
    #expect(m.state == .review(group: "installed-apps"))
    return (m, e)
}

@MainActor
private func idOf(_ m: ModuleModel, part: String, match: String? = nil, group: String = "installed-apps") -> String {
    m.items.first { $0.part == part && $0.group == group && (match == nil || $0.match == match) }?.id ?? "missing"
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsDecodeTests {
    @Test func recordedItemsCarryTheAppFields() throws {
        let (items, done) = try recordedApps()
        #expect(items.count == 6)
        let bundle = try #require(items.first { $0.part == "bundle" })
        #expect(bundle.appKey == "k1" && bundle.app == "com.acme.foo" && bundle.appName == "Acme Foo")
        #expect(bundle.match == "bundle" && bundle.appDefault && bundle.risk == "review" && !bundle.preselected)
        let name = try #require(items.first { $0.match == "name" })
        #expect(!name.appDefault && name.part == "support")
        let left = items.filter { $0.group == "leftovers" }
        #expect(left.count == 2 && left.allSatisfy { $0.appKey.isEmpty && !$0.appDefault })
        #expect(done.groups.map(\.id) == ["installed-apps", "leftovers"])
    }

    @Test func progressStageAndCapabilitiesDecode() throws {
        let p = #"{"type":"progress","request_id":"2","items":0,"bytes":0,"stage":"app-index"}"#
        guard case .progress(let ev) = try EngineEvent.decode(line: Data(p.utf8)) else { Issue.record("not progress"); return }
        #expect(ev.stage == "app-index")
        let plain = #"{"type":"progress","request_id":"2","items":3,"bytes":9}"#
        guard case .progress(let ev2) = try EngineEvent.decode(line: Data(plain.utf8)) else { return }
        #expect(ev2.stage == "")
        let h = #"{"type":"hello","request_id":"1","protocol":1,"version":"x","capabilities":["memory"]}"#
        guard case .hello(let hello) = try EngineEvent.decode(line: Data(h.utf8)) else { Issue.record("not hello"); return }
        #expect(hello.capabilities == ["memory"])
        let old = #"{"type":"hello","request_id":"1","protocol":1,"version":"x"}"#
        guard case .hello(let o) = try EngineEvent.decode(line: Data(old.utf8)) else { return }
        #expect(o.capabilities.isEmpty)
    }

    @Test func aStageIsWordedAsOnTheCommandLine() {
        #expect(AppText.stage("app-index") == "Reading the installed apps...")
        #expect(AppText.stage("matching") == "Matching their files...")
        #expect(AppText.stage("measuring") == "Measuring what was found...")
        #expect(AppText.stage("later-stage") == nil)
    }

    @Test func theScanStageIsKeptWhileScanning() async throws {
        let e = ScriptedEngine()
        e.script("scan", [.event(.progress(ProgressEvent(requestID: "x", items: 0, bytes: 0, stage: "app-index"))), .hold])
        let m = appsModel(e)
        let t = Task { await m.scan() }
        await waitUntil { m.scanStage == "app-index" }
        #expect(m.scanStage == "app-index")
        e.push(.progress(ProgressEvent(requestID: "x", items: 2, bytes: 8)))
        e.push(.progress(ProgressEvent(requestID: "x", items: 2, bytes: 8, stage: "matching")))
        await waitUntil { m.scanStage == "matching" }
        #expect(m.scanStage == "matching")
        e.push(scanDone(state: "finished"))
        e.finishHeld()
        await finish(t)
    }

    @Test func scanNotesUseTheCommandLinesSentences() {
        let note = NoteBody(rule: "apps.bundle", path: "", reason: "bundle-refused", detail: "2 apps (1 needs-admin)")
        #expect(NoteText.line(note, size: SizeText.format)
            == "some apps were left out of the list: 2 apps (1 needs-admin). Move them to the Trash in Finder if you want them gone")
        let noEv = NoteBody(rule: "apps.leftover", path: "/Users/t/Library/Application Support", reason: "no-evidence",
                            detail: "3 folders have no sign of an app")
        #expect(NoteText.info(noEv, size: SizeText.format)
            == "/Users/t/Library/Application Support: 3 folders have no sign of an app. Preen does not call it a leftover without that proof")
        let unread = NoteBody(rule: "apps.part", path: "/x", reason: "unreadable", detail: "denied")
        #expect(NoteText.line(unread, size: SizeText.format) == "/x: could not be read, so it is not offered: denied")
        // The sentences the command line has for the three notes of held-back data.
        let idx = NoteBody(rule: "apps.leftover", path: "", reason: "index-incomplete", detail: "no app index is available")
        #expect(NoteText.line(idx, size: SizeText.format)
            == "no leftovers are offered, because the list of installed apps could not be trusted: no app index is available")
        let els = NoteBody(rule: "apps.part", path: "/h/Library/Caches/x", reason: "offered-elsewhere",
                           detail: "/h/Library/Caches/x belongs to X and is offered by module cleanup")
        #expect(NoteText.line(els, size: SizeText.format)
            == "/h/Library/Caches/x belongs to X and is offered by module cleanup, so it is not offered a second time here")
        let rec = NoteBody(rule: "apps.leftover", path: "/h/Library/Caches", reason: "too-recent",
                           detail: "2 held back: something inside changed in the last 30 days, or could not be read in full")
        #expect(NoteText.line(rec, size: SizeText.format)
            == "/h/Library/Caches: 2 held back: something inside changed in the last 30 days, or could not be read in full. Preen offers them once nothing in them has changed for that long")
        // A note of another module keeps its own words.
        let other = NoteBody(rule: "cleanup.user-logs", path: "/x", reason: "unreadable")
        #expect(NoteText.line(other, size: SizeText.format) == "/x: could not be read")
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsSelectionTests {
    @Test func tickingAnAppTakesItsDefaultPartsAndItsBundleOnly() async throws {
        let (m, _) = try await scannedApps()
        let row = try #require(m.appRows.first)
        #expect(m.selected.isEmpty)
        #expect(m.uninstallTick(row) == ModuleModel.UninstallTick(state: .off, enabled: true, reason: nil))
        m.toggleUninstall(row)
        let want: Set<String> = [idOf(m, part: "bundle"), idOf(m, part: "caches"), idOf(m, part: "support", match: "id")]
        #expect(m.selected == want)
        // The name match is not ticked with the app.
        #expect(!m.selected.contains(idOf(m, part: "support", match: "name")))
        #expect(m.uninstallTick(row).state == .on)
        m.toggleUninstall(row)
        #expect(m.selected.isEmpty)
    }

    @Test func resetTakesTheDefaultPartsWithoutTheBundle() async throws {
        let (m, _) = try await scannedApps()
        let row = try #require(m.appRows.first)
        m.toggleReset(row)
        #expect(m.selected == [idOf(m, part: "caches"), idOf(m, part: "support", match: "id")])
        #expect(m.isReset(row))
        #expect(m.uninstallTick(row).state == .off)
        m.toggleReset(row)
        #expect(m.selected.isEmpty && !m.isReset(row))
    }

    @Test func aPartThatIsNotADefaultIsTickedOnItsOwn() async throws {
        let (m, _) = try await scannedApps()
        let row = try #require(m.appRows.first)
        let name = try #require(m.items.first { $0.match == "name" })
        m.toggle(name)
        #expect(m.selected == [name.id])
        #expect(m.isReset(row))   // parts without the bundle are a reset
    }

    @Test func aBlockedBundleCannotBeTickedButCanBeReset() async throws {
        let (m, _) = try await scannedApps { items in
            for i in items.indices where items[i].part == "bundle" { items[i].blocked = "needs-admin"; items[i].appDefault = false }
        }
        let row = try #require(m.appRows.first)
        let tick = m.uninstallTick(row)
        #expect(!tick.enabled)
        #expect(tick.reason == "Preen cannot move this app by itself. Move it to the Trash in Finder.")
        m.toggleUninstall(row)
        #expect(m.selected.isEmpty)
        #expect(m.canReset(row))
        m.toggleReset(row)
        #expect(!m.selected.contains(idOf(m, part: "bundle")) && m.selected.count == 2)
    }

    @Test func aRunningAppIsNamedAndNothingOfItIsTicked() async throws {
        let (m, _) = try await scannedApps { items in
            for i in items.indices where items[i].appKey == "k1" {
                items[i].blocked = "owner-running"; items[i].blockedBy = "Acme Foo"
                if items[i].part == "bundle" { items[i].appDefault = false }
            }
        }
        let row = try #require(m.appRows.first)
        #expect(m.uninstallTick(row).reason == "Acme Foo is open. Quit it to uninstall.")
        m.toggleUninstall(row)
        #expect(m.selected.isEmpty)
        #expect(!m.canReset(row))
    }

    @Test func aPartialBundleCannotBeTicked() async throws {
        let (m, _) = try await scannedApps { items in
            for i in items.indices where items[i].part == "bundle" { items[i].partial = true; items[i].appDefault = false }
        }
        let row = try #require(m.appRows.first)
        #expect(!m.uninstallTick(row).enabled)
        #expect(m.uninstallTick(row).reason == "Part of the app could not be read, so Preen cannot uninstall it")
    }

    @Test func aRunningPartHoldsTheUninstallBack() async throws {
        let (m, _) = try await scannedApps { items in
            for i in items.indices where items[i].part == "caches" { items[i].blocked = "owner-running"; items[i].blockedBy = "Updater" }
        }
        let row = try #require(m.appRows.first)
        let tick = m.uninstallTick(row)
        #expect(!tick.enabled)
        #expect(tick.reason?.hasPrefix("Caches: Updater is open. Quit it to clean this.") == true)
        m.toggleUninstall(row)
        #expect(m.selected.isEmpty)
        // A reset still takes the parts that can be ticked.
        m.toggleReset(row)
        #expect(m.selected == [idOf(m, part: "support", match: "id")])
    }

    @Test func aProtectedKindOfAppNeedsItsOwnTickAndItsOwnYes() async throws {
        let (m, e) = try await scannedApps { items in
            for i in items.indices where items[i].part == "bundle" { items[i].risk = "never-auto"; items[i].appDefault = false }
        }
        let row = try #require(m.appRows.first)
        let tick = m.uninstallTick(row)
        #expect(!tick.enabled && tick.reason?.hasPrefix("A security app") == true)
        let bundle = try #require(row.bundle)
        m.toggle(bundle)
        #expect(m.selected == [bundle.id])
        e.script("plan", [planReady(accepted: [bundle.id])])
        await m.clean()
        #expect(m.currentConfirmation?.itemID == bundle.id)
        #expect(e.requests.allSatisfy { if case .plan = $0 { false } else { true } })
    }

    @Test func thereIsNoTickForTheInstalledAppsAsAWhole() async throws {
        let (m, _) = try await scannedApps()
        let rows = Dictionary(uniqueKeysWithValues: m.groupRows.map { ($0.id, $0) })
        #expect(rows["installed-apps"]?.tickable == false)
        #expect(rows["leftovers"]?.tickable == true)
        m.toggleGroup("installed-apps")
        #expect(m.selected.isEmpty)
        #expect(m.tick(forGroup: "installed-apps") == .off)
    }

    @Test func theLeftoversTickTakesTheReviewOnesOnly() async throws {
        let (m, _) = try await scannedApps { items in
            for i in items.indices where items[i].part == "scripts" { items[i].risk = "never-auto" }
        }
        let support = try #require(m.items.first { $0.group == "leftovers" && $0.part == "support" })
        m.toggleGroup("leftovers")
        #expect(m.selected == [support.id])
        #expect(m.tick(forGroup: "leftovers") == .on)
        m.toggleGroup("leftovers")
        #expect(m.selected.isEmpty)
    }

    @Test func aSharedPartIsShownUnderEachAppAndNeverTickedWithOne() async throws {
        let (m, _) = try await scannedApps { items in
            var b2 = items.first { $0.part == "bundle" }!
            b2.id = "bundle2"; b2.appKey = "k2"; b2.appName = "Acme Bar"; b2.path = "/Users/test/sys/Applications/Acme Bar.app"
            let shared = ItemBody(id: "shared1", path: "/Users/test/Library/Application Support/com.acme.shared",
                                  rule: "apps.part", module: "applications", group: "installed-apps", risk: "review",
                                  remove: "trash", sizeOnDisk: 500, appKeys: ["k1", "k2"], app: "com.acme.foo",
                                  appName: "Acme Foo", part: "support", match: "id")
            items += [b2, shared]
        }
        let rows = m.appRows
        #expect(rows.count == 2)
        for r in rows { #expect(r.parts.contains { $0.id == "shared1" }) }
        let foo = try #require(rows.first { $0.id == "k1" })
        m.toggleUninstall(foo)
        #expect(!m.selected.contains("shared1"))
        #expect(AppText.remarks(try #require(m.items.first { $0.id == "shared1" })) == ["Used by 2 apps. Kept unless both go"])
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsListTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)
    private func iso(_ days: Double) -> String { ISO8601DateFormatter().string(from: now.addingTimeInterval(-days * 86_400)) }

    private func two() -> [ItemBody] {
        func bundle(_ key: String, _ name: String, _ size: Int64, days: Double?) -> ItemBody {
            ItemBody(id: "b-\(key)", path: "/Applications/\(name).app", rule: "apps.bundle", module: "applications",
                     group: "installed-apps", risk: "review", remove: "trash", sizeOnDisk: size,
                     lastUsed: days.map(iso), appKey: key, app: "com.x.\(key)", appName: name, part: "bundle",
                     match: "bundle", appDefault: true, unused: (days ?? 0) > 183)
        }
        let left = ItemBody(id: "l1", path: "/Users/t/Library/Application Support/com.gone.a", rule: "apps.leftover",
                            module: "applications", group: "leftovers", risk: "review", remove: "trash", sizeOnDisk: 40,
                            lastUsed: iso(90), app: "com.gone.a", appName: "com.gone.a", part: "support")
        return [bundle("a", "Zeta", 500, days: 10), bundle("b", "alpha", 900, days: 400), bundle("c", "Mid", 100, days: nil), left]
    }

    @Test func allListsAppsThenLeftoversAndSortsThree() {
        let items = two()
        func names(_ s: AppSort) -> [String] {
            AppList.entries(items: items, filter: .all, sort: s, now: now).map {
                switch $0 { case .app(let r): r.name; case .leftover(let i): i.appName }
            }
        }
        #expect(names(.size) == ["alpha", "Zeta", "Mid", "com.gone.a"])
        #expect(names(.name) == ["alpha", "Mid", "Zeta", "com.gone.a"])
        #expect(names(.lastOpened) == ["Zeta", "alpha", "Mid", "com.gone.a"])   // unknown date last
    }

    @Test func theUnusedFilterListsTheBundlesTheEngineMarkedUnused() {
        let items = two()
        let unused = AppList.entries(items: items, filter: .unused, sort: .name, now: now)
        #expect(unused.count == 1)
        if case .app(let r) = unused[0] { #expect(r.name == "alpha" && r.unused) } else { Issue.record("not an app") }
        let rows = AppList.apps(from: items).rows
        // An unknown last-opened date is never marked, so it is never listed.
        let mid = rows.first { $0.name == "Mid" }!
        #expect(mid.lastOpened == nil && !mid.unused)
        // The filter reads the engine's field, not the date: an old date the engine did not mark is not listed,
        // and a recent date the engine did mark is.
        var marked = items
        let ia = marked.firstIndex { $0.appKey == "a" }!, ib = marked.firstIndex { $0.appKey == "b" }!
        marked[ia].unused = true
        marked[ib].unused = false
        let names = AppList.entries(items: marked, filter: .unused, sort: .name, now: now).map { e -> String in
            if case .app(let r) = e { r.name } else { "" }
        }
        #expect(names == ["Zeta"])
    }

    @Test func leftoversAreTheirOwnRowsUnderTheirFilter() {
        let only = AppList.entries(items: two(), filter: .leftovers, sort: .size, now: now)
        #expect(only.count == 1)
        if case .leftover(let i) = only[0] { #expect(i.id == "l1") } else { Issue.record("not a leftover") }
    }

    @Test func openingTheLeftoversTileShowsTheLeftoversFilter() async throws {
        let (m, _) = try await scannedApps()
        m.openReview(group: "leftovers")
        #expect(m.appFilter == .leftovers)
        m.closeReview()
        m.openReview(group: "installed-apps")
        #expect(m.appFilter == .all)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsPlanTests {
    @Test func nothingRunsUntilThePersonConfirmsEachAppByName() async throws {
        let (m, e) = try await scannedApps()
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        let ids = m.selectedItems.map(\.id)
        e.script("plan", [planReady(accepted: ids)])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.canRun && p.apps.count == 1)
        #expect(p.apps[0].headline == "Uninstall Acme Foo: 3 items, 12.3 KB")
        // One item of the app is not selected: the name match.
        #expect(p.apps[0].notSelectedCount == 1 && p.apps[0].notSelectedBytes == 4096)
        #expect(p.apps[0].refused.isEmpty)
        #expect(e.requests.contains { if case .plan = $0 { true } else { false } })
        #expect(!e.requests.contains { if case .execute = $0 { true } else { false } })
        #expect(m.isBusy)
        e.script("execute", [
            result(idOf(m, part: "caches"), "trashed", dry: true), result(idOf(m, part: "support", match: "id"), "trashed", dry: true),
            result(idOf(m, part: "bundle"), "trashed", dry: true),
            runDone(SummaryBody(trashed: 3, trashedBytes: 12_288, dryRun: true)),
        ])
        await confirm(m)
        #expect(e.requests.contains { if case .execute(_, let dry, _, _) = $0 { dry } else { false } })
        guard case .done(let report) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(report.apps.count == 1 && report.apps[0].done && report.apps[0].dryRun)
        #expect(report.apps[0].headline == "Acme Foo would be uninstalled and go to the Trash")
    }

    @Test func backFromTheConfirmationRunsNothingAndKeepsTheTicks() async throws {
        let (m, e) = try await scannedApps()
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        let before = m.selected
        e.script("plan", [planReady(accepted: Array(before))])
        m.openReview(group: "installed-apps")
        await m.clean()
        #expect({ if case .confirmPlan = m.state { true } else { false } }())
        m.backFromPlan()
        #expect(m.state == .review(group: "installed-apps"))
        #expect(m.selected == before)
        #expect(!e.requests.contains { if case .execute = $0 { true } else { false } })
        // With no plan shown, confirming does nothing.
        await confirm(m)
        #expect(!e.requests.contains { if case .execute = $0 { true } else { false } })
    }

    @Test func aRefusedBundleMeansTheAppStaysInstalledAndNothingRuns() async throws {
        let (m, e) = try await scannedApps()
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        let bundle = idOf(m, part: "bundle")
        let parts = m.selected.subtracting([bundle])
        e.script("plan", [planReady(accepted: Array(parts), rejected: [RejectedBody(item: bundle, reason: "needs-admin")])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(!p.canRun)
        let app = try #require(p.apps.first)
        #expect(app.mode == .staysInstalled && app.headline == "Acme Foo cannot be uninstalled")
        #expect(app.bundleRefusal?.text == "Preen cannot move this app by itself. Move it to the Trash in Finder.")
        await confirm(m)   // must not run the parts as an uninstall
        #expect({ if case .confirmPlan = m.state { true } else { false } }())
        #expect(!e.requests.contains { if case .execute = $0 { true } else { false } })
    }

    @Test func resettingAnAppThePlanWouldLeaveInstalledMakesANewPlanWithoutTheBundle() async throws {
        let (m, e) = try await scannedApps()
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        let bundle = idOf(m, part: "bundle")
        let parts = m.selected.subtracting([bundle])
        e.scriptEach("plan", [
            [planReady(accepted: Array(parts), rejected: [RejectedBody(item: bundle, reason: "system-extension")])],
            [planReady(accepted: Array(parts))],
        ])
        m.openReview(group: "installed-apps")
        await m.clean()
        await m.chooseResetAfterPlan(appKey: "k1")
        let plans = e.requests.compactMap { r -> [String]? in if case .plan(_, let items, _, _) = r { items.sorted() } else { nil } }
        #expect(plans.count == 2)
        #expect(plans[0].contains(bundle) && !plans[1].contains(bundle) && Set(plans[1]) == parts)
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.canRun && p.apps[0].mode == .reset)
        #expect(p.apps[0].headline == "Reset Acme Foo: 2 items, 8.19 KB")
    }

    @Test func partsThePlanRefusedAreNamedWithTheirReasons() async throws {
        let (m, e) = try await scannedApps()
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        let caches = idOf(m, part: "caches")
        let rest = m.selected.subtracting([caches])
        e.script("plan", [planReady(accepted: Array(rest), rejected: [RejectedBody(item: caches, reason: "shared")])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        let app = try #require(p.apps.first)
        #expect(app.mode == .uninstall && app.refused.count == 1)
        #expect(app.refused[0].reason == "shared")
        #expect(app.refused[0].text == "Other apps use this folder. It stays unless you uninstall all of them now.")
        #expect(app.itemCount == 2)
    }

    @Test func aNeverAutoItemIsAskedAboutBeforeTheConfirmation() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock) { items in
            for i in items.indices where items[i].match == "name" { items[i].risk = "never-auto" }
        }
        let name = try #require(m.items.first { $0.match == "name" })
        m.toggle(name)
        e.script("plan", [planReady(accepted: [name.id])])
        await m.clean()
        #expect(m.currentConfirmation?.itemID == name.id)
        clock.advance(1)
        await m.answerConfirmation(itemID: name.id, yes: true)
        #expect({ if case .confirmPlan = m.state { true } else { false } }())
        #expect(e.requests.contains { if case .plan(_, _, let c, _) = $0 { c == [name.id: true] } else { false } })
    }

    @Test func aModuleWithoutAppsGoesStraightToTheRun() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", bytes: 100), runDone(SummaryBody(deleted: 1, freedBytes: 100, dryRun: true))])
        await m.clean()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.apps.isEmpty)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsOutcomeTests {
    private func run(dry: Bool, results: (ModuleModel) -> [Step], rejected: (ModuleModel) -> [RejectedBody] = { _ in [] },
                     select: (ModuleModel, AppRow) -> Void = { m, r in m.toggleUninstall(r) }) async throws -> DoneReport {
        let (m, e) = try await scannedApps()
        m.dryRun = dry
        let row = try #require(m.appRows.first)
        select(m, row)
        let rej = rejected(m)
        let gone = Set(rej.map(\.item))
        e.script("plan", [planReady(accepted: m.selected.filter { !gone.contains($0) }.sorted(), rejected: rej)])
        e.script("execute", results(m))
        await m.clean()
        await confirm(m)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); throw CancellationError() }
        return r
    }

    @Test func aRealUninstallIsReportedPerApp() async throws {
        let r = try await run(dry: false, results: { m in [
            result(idOf(m, part: "caches"), "trashed", dry: false), result(idOf(m, part: "support", match: "id"), "trashed", dry: false),
            result(idOf(m, part: "bundle"), "trashed", dry: false),
            runDone(SummaryBody(trashed: 3, trashedBytes: 12_288)),
        ] })
        let a = try #require(r.apps.first)
        #expect(a.done && a.mode == .uninstall && a.inTrash == 3)
        #expect(a.headline == "Acme Foo was uninstalled and is in the Trash")
        #expect(a.notSelectedCount == 1)
    }

    @Test func aBundleSkippedAfterAFailedPartIsNotUninstalledButItsFilesAreInTheTrash() async throws {
        let r = try await run(dry: false, results: { m in [
            result(idOf(m, part: "caches"), "trashed", dry: false),
            result(idOf(m, part: "support", match: "id"), "failed", reason: "trash-failed", dry: false),
            result(idOf(m, part: "bundle"), "skipped", reason: "app-incomplete", dry: false),
            runDone(SummaryBody(trashed: 1, skipped: 1, failed: 1)),
        ] })
        let a = try #require(r.apps.first)
        #expect(!a.done && a.reason == "app-incomplete" && a.inTrash == 1)
        #expect(a.headline == "Acme Foo was not uninstalled; its files are in the Trash")
        #expect(a.reasonText.hasPrefix("Part of this app's data was not moved, so the app itself was left in place"))
        #expect(a.stays.map(\.reason) == ["trash-failed"])
    }

    @Test func nothingMovedIsSaidPlainly() async throws {
        let r = try await run(dry: false, results: { m in [
            result(idOf(m, part: "caches"), "failed", reason: "trash-failed", dry: false),
            result(idOf(m, part: "support", match: "id"), "failed", reason: "trash-failed", dry: false),
            result(idOf(m, part: "bundle"), "skipped", reason: "app-incomplete", dry: false),
            runDone(SummaryBody(skipped: 1, failed: 2)),
        ] })
        #expect(r.apps[0].headline == "Acme Foo was not uninstalled; none of its files were moved")
    }

    @Test func aResetIsReportedAsAReset() async throws {
        let r = try await run(dry: false, results: { m in [
            result(idOf(m, part: "caches"), "trashed", dry: false),
            result(idOf(m, part: "support", match: "id"), "trashed", dry: false),
            runDone(SummaryBody(trashed: 2)),
        ] }, select: { m, row in m.toggleReset(row) })
        let a = try #require(r.apps.first)
        #expect(a.mode == .reset && a.done)
        #expect(a.headline == "Acme Foo was reset: its data is in the Trash")
    }

    @Test func leftoversAreNotAnApp() async throws {
        let (m, e) = try await scannedApps()
        m.toggleGroup("leftovers")
        let ids = m.selected.sorted()
        e.script("plan", [planReady(accepted: ids)])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps.isEmpty && p.leftoverCount == 2 && p.leftoverBytes == 8192)
    }
}

// MARK: Findings of the review

/// A second app, Acme Bar, with a cache of its own, and one part that Acme Foo
/// and Acme Bar share.
private func withBar(_ items: inout [ItemBody], sharedAppDefault: Bool = false) {
    var b2 = items.first { $0.part == "bundle" }!
    b2.id = "bundle2"; b2.appKey = "k2"; b2.appName = "Acme Bar"; b2.app = "com.acme.bar"
    b2.path = "/Users/test/sys/Applications/Acme Bar.app"
    let cache = ItemBody(id: "bar-cache", path: "/Users/test/Library/Caches/com.acme.bar", rule: "apps.part",
                         module: "applications", group: "installed-apps", risk: "review", remove: "trash",
                         sizeOnDisk: 700, appKey: "k2", app: "com.acme.bar", appName: "Acme Bar", part: "caches",
                         match: "id", appDefault: true)
    let shared = ItemBody(id: "shared1", path: "/Users/test/Library/Application Support/com.acme.shared",
                          rule: "apps.part", module: "applications", group: "installed-apps", risk: "review",
                          remove: "trash", sizeOnDisk: 500, appKeys: ["k1", "k2"], app: "com.acme.foo",
                          appName: "Acme Foo", part: "support", match: "id", appDefault: sharedAppDefault)
    items += [b2, cache, shared]
}

private func has(_ e: ScriptedEngine, _ test: (EngineRequest) -> Bool) -> Bool { e.requests.contains(where: test) }
private func executeCount(_ e: ScriptedEngine) -> Int {
    e.requests.filter { if case .execute = $0 { true } else { false } }.count
}
private func planRequests(_ e: ScriptedEngine) -> [(items: [String], confirmed: [String: Bool])] {
    e.requests.compactMap { if case .plan(_, let i, let c, _) = $0 { (i.sorted(), c) } else { nil } }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsSharedPartTests {
    /// Foo is ticked for uninstall and the shared part is ticked under it.
    private func sharedRun(refuseShared: Bool, dry: Bool = true) async throws -> (ModuleModel, ScriptedEngine) {
        let (m, e) = try await scannedApps { withBar(&$0) }
        m.dryRun = dry
        let foo = try #require(m.appRows.first { $0.id == "k1" })
        m.toggleUninstall(foo)
        m.toggle(try #require(m.items.first { $0.id == "shared1" }))
        let ids = m.selected.sorted()
        let rejected = refuseShared ? [RejectedBody(item: "shared1", reason: "shared")] : []
        e.script("plan", [planReady(accepted: ids.filter { !refuseShared || $0 != "shared1" }, rejected: rejected)])
        await m.clean()
        return (m, e)
    }

    @Test func aTickedSharedPartIsNeverAnotherAppsReset() async throws {
        let (m, e) = try await sharedRun(refuseShared: true)
        let bar = try #require(m.appRows.first { $0.id == "k2" })
        #expect(!m.isReset(bar))
        #expect(m.selectedCount(of: bar) == 0)
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps.map(\.name) == ["Acme Foo"])
        #expect(p.shared.count == 1)
        #expect(p.shared[0].label == "Shared by Acme Bar and Acme Foo")
        #expect(p.shared[0].refusal?.reason == "shared" && !p.shared[0].accepted)
        #expect(executeCount(e) == 0)
    }

    @Test func nothingIsSaidOfAnAppOfWhichNothingMoved() async throws {
        let (m, e) = try await sharedRun(refuseShared: true, dry: false)
        var ok = m.selected.subtracting(["shared1"]).sorted()
        ok = ok.filter { $0 != "shared1" }
        e.script("execute", ok.map { result($0, "trashed", dry: false) } + [runDone(SummaryBody(trashed: ok.count))])
        await confirm(m)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.apps.map(\.name) == ["Acme Foo"])
        #expect(!r.apps.contains { $0.headline.contains("Acme Bar") })
    }

    @Test func anAcceptedSharedPartIsCountedOnItsOwnLine() async throws {
        let (m, _) = try await sharedRun(refuseShared: false)
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.shared.count == 1 && p.shared[0].accepted)
        #expect(p.apps.count == 1 && p.apps[0].itemCount == 3)     // bundle, support id, caches
        #expect(p.totalCount == 4 && p.totalBytes == p.apps[0].bytes + 500)
    }

    @Test func aSharedPartIsNeverADefaultPartEvenWhenTheEngineMarksIt() async throws {
        let (m, _) = try await scannedApps { withBar(&$0, sharedAppDefault: true) }
        let foo = try #require(m.appRows.first { $0.id == "k1" })
        #expect(!m.defaultParts(of: foo).contains { $0.id == "shared1" })
        m.toggleUninstall(foo)
        #expect(!m.selected.contains("shared1"))
        m.toggleReset(try #require(m.appRows.first { $0.id == "k2" }))
        #expect(!m.selected.contains("shared1") && m.selected.contains("bar-cache"))
    }

    @Test func aSharedPartOfNoListedAppIsShownAndCounted() async throws {
        let (m, e) = try await scannedApps { items in
            items.append(ItemBody(id: "orphan", path: "/Users/test/Library/Caches/com.zzz.orphan", rule: "apps.part",
                                  module: "applications", group: "installed-apps", risk: "review", remove: "trash",
                                  sizeOnDisk: 321, appKeys: ["gone1", "gone2"], app: "com.zzz", appName: "Zzz",
                                  part: "caches", match: "id"))
        }
        #expect(m.unplacedParts.map(\.id) == ["orphan"])
        m.toggle(m.unplacedParts[0])
        e.script("plan", [planReady(accepted: ["orphan"])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps.isEmpty && p.shared.isEmpty && p.leftoverCount == 1 && p.leftoverBytes == 321)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsOutcomeTruthTests {
    private func outcome(dry: Bool, select: (ModuleModel, AppRow) -> Void, accepted: (ModuleModel) -> [String],
                         rejected: [RejectedBody] = [], results: (ModuleModel) -> [Step]) async throws -> (ModuleModel, DoneReport?) {
        let (m, e) = try await scannedApps()
        m.dryRun = dry
        select(m, try #require(m.appRows.first))
        e.script("plan", [planReady(accepted: accepted(m), rejected: rejected)])
        e.script("execute", results(m))
        await m.clean()
        await confirm(m)
        if case .done(let r) = m.state { return (m, r) }
        return (m, nil)
    }

    @Test func aResetWithNothingAcceptedIsNotReportedAsDone() async throws {
        let (m, e) = try await scannedApps()
        m.dryRun = false
        m.toggleReset(try #require(m.appRows.first))
        let parts = m.selected
        m.toggleGroup("leftovers")
        let rest = m.selected.subtracting(parts).sorted()
        e.script("plan", [planReady(accepted: rest, rejected: parts.sorted().map { RejectedBody(item: $0, reason: "changed") })])
        e.script("execute", rest.map { result($0, "trashed", dry: false) } + [runDone(SummaryBody(trashed: rest.count))])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].headline == "Nothing of Acme Foo goes to the Trash" && !p.apps[0].resetPossible)
        await confirm(m)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.apps[0].headline == "Acme Foo was not reset; nothing of it was moved" && !r.apps[0].done)
    }

    @Test func aResetWithOneMovedAndOneFailedIsNotFullyReset() async throws {
        let (_, r) = try await outcome(dry: false, select: { m, row in m.toggleReset(row) },
            accepted: { $0.selected.sorted() },
            results: { m in [result(idOf(m, part: "caches"), "trashed", dry: false),
                             result(idOf(m, part: "support", match: "id"), "failed", reason: "trash-failed", dry: false),
                             runDone(SummaryBody(trashed: 1, failed: 1))] })
        let a = try #require(r?.apps.first)
        #expect(!a.done && a.headline == "Acme Foo was not fully reset; its files are in the Trash")
        #expect(a.stays.map(\.reason) == ["trash-failed"])
    }

    @Test func aBundleThatWasSkippedIsNeverUninstalled() async throws {
        for (state, reason, words) in [("skipped", "ignored", "It is on the ignore list, so it was left alone."),
                                       ("skipped", "gone", "It was already gone, so nothing was moved."),
                                       ("failed", "trash-failed", "It could not go to the Trash, so it is still in place. Preen never deletes an item instead.")] {
            let (_, r) = try await outcome(dry: false, select: { m, row in m.toggleUninstall(row) },
                accepted: { $0.selected.sorted() },
                results: { m in [result(idOf(m, part: "caches"), "trashed", dry: false),
                                 result(idOf(m, part: "support", match: "id"), "trashed", dry: false),
                                 result(idOf(m, part: "bundle"), state, reason: reason, dry: false),
                                 runDone(SummaryBody(trashed: 2))] })
            let a = try #require(r?.apps.first)
            #expect(!a.done, "\(reason)")
            #expect(a.headline == "Acme Foo was not uninstalled; its files are in the Trash", "\(reason)")
            #expect(a.reasonText == words, "\(reason)")
        }
    }

    @Test func aPartThatWasAlreadyGoneDoesNotStopAnUninstallAndIsNotListedAsStaying() async throws {
        let (_, r) = try await outcome(dry: false, select: { m, row in m.toggleUninstall(row) },
            accepted: { $0.selected.sorted() },
            results: { m in [result(idOf(m, part: "caches"), "skipped", reason: "gone", dry: false),
                             result(idOf(m, part: "support", match: "id"), "skipped", reason: "ignored", dry: false),
                             result(idOf(m, part: "bundle"), "trashed", dry: false),
                             runDone(SummaryBody(trashed: 1, skipped: 2))] })
        let a = try #require(r?.apps.first)
        #expect(a.done && a.stays.isEmpty)
    }

    @Test func aDryRunIsWordedFromItsResultsNotFromThePlan() async throws {
        let (_, r) = try await outcome(dry: true, select: { m, row in m.toggleUninstall(row) },
            accepted: { $0.selected.sorted() },
            results: { m in [result(idOf(m, part: "caches"), "skipped", reason: "changed", dry: true),
                             result(idOf(m, part: "support", match: "id"), "trashed", dry: true),
                             result(idOf(m, part: "bundle"), "skipped", reason: "app-incomplete", dry: true),
                             runDone(SummaryBody(trashed: 1, skipped: 2, dryRun: true))] })
        let a = try #require(r?.apps.first)
        #expect(!a.done)
        #expect(a.headline == "Acme Foo would not be uninstalled; some of its files would go to the Trash")
        #expect(a.reasonText.hasPrefix("Part of this app's data was not moved"))
    }

    @Test func aDryRunThatWouldWorkSaysSo() async throws {
        let (_, r) = try await outcome(dry: true, select: { m, row in m.toggleUninstall(row) },
            accepted: { $0.selected.sorted() },
            results: { dryResults($0) })
        #expect(r?.apps.first?.headline == "Acme Foo would be uninstalled and go to the Trash")
    }

    @Test func anInterruptedDryRunClaimsNothingPerApp() async throws {
        let (m, e) = try await scannedApps()
        m.dryRun = true
        m.toggleUninstall(try #require(m.appRows.first))
        e.script("plan", [planReady(accepted: m.selected.sorted())])
        e.script("execute", [result(idOf(m, part: "caches"), "trashed", dry: true)])   // no run_done
        await m.clean()
        await confirm(m)
        guard case .interrupted(_, _, _, let dry) = m.state else { Issue.record("not interrupted: \(m.state)"); return }
        #expect(dry && m.interruptedApps.isEmpty)
    }

    @Test func anInterruptedRealRunSaysWhatItDoesNotKnow() async throws {
        let (m, e) = try await scannedApps()
        m.dryRun = false
        m.toggleUninstall(try #require(m.appRows.first))
        let ids = m.selected.sorted()
        e.script("plan", [planReady(accepted: ids)])
        e.script("execute", [result(idOf(m, part: "caches"), "trashed", dry: false)])   // the engine stops here
        await m.clean()
        await confirm(m)
        guard case .interrupted = m.state else { Issue.record("not interrupted: \(m.state)"); return }
        let a = try #require(m.interruptedApps.first)
        #expect(a.bundleUnreported && a.unreported == 2)
        #expect(a.headline == "Acme Foo may not be uninstalled; no result was received for the app. Preen's log has what was done")
        #expect(!a.headline.contains("none of its files were moved"))
        #expect(a.stays.count == 1 && a.stays[0].text == "No result came back for this item. Preen's log shows what was done.")
    }

    @Test func noFilesMovedIsSaidOnlyWhenEveryItemHasAResultSayingSo() async throws {
        let (_, r) = try await outcome(dry: false, select: { m, row in m.toggleUninstall(row) },
            accepted: { $0.selected.sorted() },
            results: { m in [result(idOf(m, part: "caches"), "failed", reason: "trash-failed", dry: false),
                             result(idOf(m, part: "support", match: "id"), "failed", reason: "trash-failed", dry: false),
                             result(idOf(m, part: "bundle"), "skipped", reason: "app-incomplete", dry: false),
                             runDone(SummaryBody(skipped: 1, failed: 2))] })
        #expect(r?.apps.first?.headline == "Acme Foo was not uninstalled; none of its files were moved")
    }
}

@MainActor
private func dryResults(_ m: ModuleModel) -> [Step] {
    [result(idOf(m, part: "caches"), "trashed", dry: true), result(idOf(m, part: "support", match: "id"), "trashed", dry: true),
     result(idOf(m, part: "bundle"), "trashed", dry: true), runDone(SummaryBody(trashed: 3, dryRun: true))]
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsConfirmationGuardTests {
    @Test func runWaitsOutTheArmingTimeAndTheSwitchIsLocked() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock)
        m.toggleUninstall(try #require(m.appRows.first))
        e.script("plan", [planReady(accepted: m.selected.sorted())])
        e.script("execute", dryResults(m))
        await m.clean()
        #expect(!m.canConfirmPlan)
        await m.confirmPlan()                        // a click that comes too early
        #expect(executeCount(e) == 0)
        #expect({ if case .confirmPlan = m.state { true } else { false } }())
        // The dry-run switch cannot change under the confirmation.
        #expect(!m.canChangeDryRun && !m.setDryRun(false) && m.dryRun)
        clock.advance(ModuleModel.armAfter + 0.1)
        #expect(m.canConfirmPlan)
        await m.confirmPlan()
        #expect(executeCount(e) == 1)
    }

    @Test func confirmingTwiceRunsOnce() async throws {
        let (m, e) = try await scannedApps()
        m.toggleUninstall(try #require(m.appRows.first))
        e.script("plan", [planReady(accepted: m.selected.sorted())])
        e.script("execute", dryResults(m))
        await m.clean()
        appsClock.advance(1)
        await m.confirmPlan()
        await m.confirmPlan()
        #expect(executeCount(e) == 1)
    }

    @Test func theModuleDecidesThatItAsks() async throws {
        let e = ScriptedEngine()
        e.script("scan", scanSteps([item("a", group: "installed-apps", risk: "review", pre: false)],
                                   groups: [group("installed-apps", items: 1, size: 100)]))
        let m = appsModel(e)
        await m.scan()
        m.toggle(try #require(m.items.first))
        e.script("plan", [planReady(accepted: ["a"])])
        await m.clean()
        #expect({ if case .confirmPlan = m.state { true } else { false } }())
        #expect(executeCount(e) == 0)
    }

    @Test func aPlanThatIsTooOldReturnsToTheReviewWithTheTicksKept() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock)
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try #require(m.appRows.first))
        let ticks = m.selected
        e.script("plan", [planReady(accepted: ticks.sorted())])
        await m.clean()
        clock.advance(16 * 60)
        await m.confirmPlan()
        #expect(m.state == .review(group: "installed-apps") && m.selected == ticks)
        #expect(m.planNotice?.hasPrefix("Nothing was removed. Too much time passed") == true)
        #expect(executeCount(e) == 0)
    }

    @Test func anEngineThatRefusesTheOldPlanReturnsToTheReviewToo() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock)
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try #require(m.appRows.first))
        let ticks = m.selected
        e.script("plan", [planReady(accepted: ticks.sorted())])
        e.script("execute", [.event(.error(ErrorEvent(requestID: "x", code: "plan-expired", message: "the plan is too old")))])
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        #expect(m.state == .review(group: "installed-apps") && m.selected == ticks)
        #expect(m.planNotice != nil)
        // A new clean makes a new plan and clears the line.
        e.script("plan", [planReady(accepted: ticks.sorted())])
        await m.clean()
        #expect(m.planNotice == nil)
    }

    @Test func ticksHiddenByAFilterStillReachThePlanAndTheConfirmation() async throws {
        let (m, e) = try await scannedApps()
        m.toggleUninstall(try #require(m.appRows.first))
        let ticks = m.selected
        m.appFilter = .leftovers
        #expect(m.appEntries.allSatisfy { if case .leftover = $0 { true } else { false } })
        e.script("plan", [planReady(accepted: ticks.sorted())])
        await m.clean()
        #expect(planRequests(e).first?.items == ticks.sorted())
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps.map(\.name) == ["Acme Foo"])
    }

    @Test func twoAppsWithOneNameAreToldApartByIdAndPath() async throws {
        let (m, e) = try await scannedApps { items in
            var b2 = items.first { $0.part == "bundle" }!
            b2.id = "bundle-copy"; b2.appKey = "k9"; b2.path = "/Users/test/Applications/Acme Foo.app"
            items.append(b2)
        }
        for row in m.appRows { m.toggleUninstall(row) }
        e.script("plan", [planReady(accepted: m.selected.sorted())])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps.count == 2 && p.apps.allSatisfy(\.showsIdentity))
        #expect(Set(p.apps.map(\.path)).count == 2)
    }

    @Test func resetInsteadIsOfferedWhenAPartWouldBeAccepted() async throws {
        let (m, e) = try await scannedApps()
        m.toggleUninstall(try #require(m.appRows.first))
        let bundle = idOf(m, part: "bundle")
        let rest = m.selected.subtracting([bundle]).sorted()
        e.scriptEach("plan", [
            [planReady(accepted: rest, rejected: [RejectedBody(item: bundle, reason: "needs-admin")])],
            [planReady(accepted: rest)],
        ])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].mode == .staysInstalled && p.apps[0].resetPossible)
        await m.chooseResetAfterPlan(appKey: "k1")
        guard case .confirmPlan(let q) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(q.apps[0].mode == .reset && q.canRun && planRequests(e).count == 2)
        #expect(!planRequests(e)[1].items.contains(bundle))
    }

    @Test func noResetIsOfferedForAnAppWithNothingAcceptedAndNothingHappensOnTheCall() async throws {
        let (m, e) = try await scannedApps()
        m.toggleUninstall(try #require(m.appRows.first))
        let bundle = idOf(m, part: "bundle")
        let parts = m.selected.subtracting([bundle]).sorted()
        // The plan refuses the bundle and every part but one that is not this app's.
        m.toggleGroup("leftovers")
        let left = m.selected.subtracting(parts).subtracting([bundle]).sorted()
        e.script("plan", [planReady(accepted: left, rejected: ([bundle] + parts).map { RejectedBody(item: $0, reason: "changed") })])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].mode == .staysInstalled && !p.apps[0].resetPossible)
        await m.chooseResetAfterPlan(appKey: "k1")
        #expect({ if case .confirmPlan = m.state { true } else { false } }())
        #expect(planRequests(e).count == 1)
    }

    @Test func aBundleOutsideThePlanIsNotAnUninstall() async throws {
        let (m, e) = try await scannedApps()
        m.toggleUninstall(try #require(m.appRows.first))
        let bundle = idOf(m, part: "bundle")
        e.script("plan", [planReady(accepted: m.selected.subtracting([bundle]).sorted())])   // not accepted, not rejected
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].mode == .staysInstalled && p.apps[0].bundleRefusal?.reason == "not-in-plan" && !p.canRun)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsNeverAutoTests {
    private func protectedBundle(_ items: inout [ItemBody]) {
        for i in items.indices where items[i].part == "bundle" { items[i].risk = "never-auto"; items[i].appDefault = false }
    }

    @Test func aNeverAutoBundleReachesThePlanOnlyAfterItsYes() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock, edit: protectedBundle)
        let bundle = try #require(m.appRows.first?.bundle)
        m.toggle(bundle)
        e.script("plan", [planReady(accepted: [bundle.id])])
        await m.clean()
        #expect(planRequests(e).isEmpty)
        clock.advance(1)
        await m.answerConfirmation(itemID: bundle.id, yes: true)
        #expect(planRequests(e).count == 1 && planRequests(e)[0].confirmed == [bundle.id: true])
    }

    @Test func aNoDropsTheBundleAndSendsNothing() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock, edit: protectedBundle)
        let bundle = try #require(m.appRows.first?.bundle)
        m.toggle(bundle)
        await m.clean()
        clock.advance(1)
        await m.answerConfirmation(itemID: bundle.id, yes: false)
        #expect(m.selected.isEmpty && planRequests(e).isEmpty)
    }

    @Test func aNoToTheBundleLeavesAResetAndTheConfirmationSaysSo() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock, edit: protectedBundle)
        let row = try #require(m.appRows.first)
        let bundle = try #require(row.bundle)
        m.toggleReset(row)
        m.toggle(bundle)
        e.script("plan", [planReady(accepted: m.selected.subtracting([bundle.id]).sorted())])
        await m.clean()
        clock.advance(1)
        await m.answerConfirmation(itemID: bundle.id, yes: false)
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].mode == .reset && p.apps[0].bundleDeclined)
        #expect(planRequests(e)[0].items.contains(bundle.id) == false)
    }

    @Test func neverAutoItemsAreAskedAgainAfterResetInstead() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock) { items in
            for i in items.indices where items[i].match == "name" { items[i].risk = "never-auto" }
        }
        let row = try #require(m.appRows.first)
        let name = try #require(m.items.first { $0.match == "name" })
        m.toggleUninstall(row)
        m.toggle(name)
        let bundle = idOf(m, part: "bundle")
        let rest = m.selected.subtracting([bundle]).sorted()
        e.scriptEach("plan", [
            [planReady(accepted: rest, rejected: [RejectedBody(item: bundle, reason: "needs-admin")])],
            [planReady(accepted: rest)],
        ])
        await m.clean()
        clock.advance(1)
        await m.answerConfirmation(itemID: name.id, yes: true)
        guard case .confirmPlan = m.state else { Issue.record("not confirming: \(m.state)"); return }
        clock.advance(1)
        await m.chooseResetAfterPlan(appKey: "k1")
        // The question comes again; the old yes is not carried into the new plan.
        #expect(m.currentConfirmation?.itemID == name.id)
        #expect(planRequests(e).count == 1 && m.confirmed.isEmpty)
        clock.advance(1)
        await m.answerConfirmation(itemID: name.id, yes: true)
        #expect(planRequests(e).count == 2 && planRequests(e)[1].confirmed == [name.id: true])
        #expect(!planRequests(e)[1].items.contains(bundle))
    }
}

/// A bundle that only the Finder can move: the engine lists it with a note and
/// not blocked, and the window asks about it on its own before the plan.
@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsViaFinderTests {
    private func viaFinder(_ items: inout [ItemBody]) {
        for i in items.indices where items[i].part == "bundle" {
            items[i].viaFinder = true
            items[i].note = "moving it asks for an administrator password"
            items[i].appDefault = false
        }
    }

    @Test func theTickWorksAndSaysThatAPasswordIsAsked() async throws {
        let (m, _) = try await scannedApps(edit: viaFinder)
        let row = try #require(m.appRows.first)
        let tick = m.uninstallTick(row)
        #expect(tick.enabled)
        #expect(tick.reason == "Asks for an administrator password")
        m.toggleUninstall(row)
        let bundle = try #require(row.bundle)
        #expect(m.selected.contains(bundle.id) && m.selected.count == 3)
        #expect(AppText.remarks(bundle).contains(AppText.viaFinderNote))
    }

    @Test func aBundleOfAnotherKindKeepsTheOldTick() async throws {
        let (m, _) = try await scannedApps()
        let tick = m.uninstallTick(try #require(m.appRows.first))
        #expect(tick.enabled && tick.reason == nil)
    }

    @Test func theBundleIsAskedAboutOnItsOwnAndItsYesReachesThePlan() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock, edit: viaFinder)
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        let bundle = try #require(row.bundle)
        e.script("plan", [planReady(accepted: m.selected.sorted())])
        await m.clean()
        // Only the bundle is asked about; the parts are not.
        #expect(m.pendingConfirmations.map(\.itemID) == [bundle.id])
        #expect(m.currentConfirmation?.viaFinder == true)
        #expect(planRequests(e).isEmpty)
        clock.advance(1)
        await m.answerConfirmation(itemID: bundle.id, yes: true)
        #expect(planRequests(e).count == 1 && planRequests(e)[0].confirmed == [bundle.id: true])
    }

    @Test func aNoDropsTheBundleAndTheAppStays() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock, edit: viaFinder)
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        let bundle = try #require(row.bundle)
        e.script("plan", [planReady(accepted: m.selected.subtracting([bundle.id]).sorted())])
        await m.clean()
        clock.advance(1)
        await m.answerConfirmation(itemID: bundle.id, yes: false)
        #expect(!m.selected.contains(bundle.id))
        #expect(planRequests(e).count == 1 && !planRequests(e)[0].items.contains(bundle.id))
    }

    @Test func theWordsAreTheCommandLinesAndTheFailureNamesTheMessage() {
        #expect(AppText.viaFinderConfirm == "macOS should ask for an administrator password. The app should go to your Trash.")
        #expect(ResultText.text(reason: "recycle-failed", detail: "The operation was cancelled.")
            == "macOS did not move it to the Trash: The operation was cancelled.")
        #expect(ResultText.text(reason: "recycle-failed", detail: "") == "macOS did not move it to the Trash, so it is still in place.")
        #expect(ResultText.text(reason: "", detail: "would be moved by macOS, which asks for an administrator password")
            == "would be moved by macOS, which asks for an administrator password")
    }

    @Test func theFieldsDecodeFromTheEnginesWords() throws {
        let json = #"{"id":"a","via_finder":true,"note":"moving it asks for an administrator password"}"#
        let item = try JSONDecoder().decode(ItemBody.self, from: Data(json.utf8))
        #expect(item.viaFinder && item.note == "moving it asks for an administrator password")
        let plain = try JSONDecoder().decode(ItemBody.self, from: Data(#"{"id":"b"}"#.utf8))
        #expect(!plain.viaFinder && plain.note.isEmpty)
    }
}

/// Applications with developer mode off: a real run, behind the plan sheet.
@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsDeveloperModeOffTests {
    private func sent(_ e: ScriptedEngine, _ type: String) -> Bool { e.requests.contains { $0.type == type } }

    @Test func uninstallLeadsToARealPlanSheetAndSendsNothingBeforeTheAnswer() async throws {
        let (m, e) = try await scannedApps(developerMode: false)
        #expect(!m.dryRun && !m.showsDryRunSwitch)
        m.toggleUninstall(try #require(m.appRows.first))
        e.script("plan", [planReady(accepted: m.selectedItems.map(\.id))])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(!p.dryRun && m.cleanPrompt == nil)
        #expect(!sent(e, "execute"))
        // Pressed at once, the button is not armed and nothing runs.
        await m.confirmPlan()
        #expect(!sent(e, "execute"))
        e.script("execute", [runDone(SummaryBody(trashed: 1, dryRun: false))])
        await confirm(m)
        #expect(e.requests.contains { if case .execute(_, let dry, _, _) = $0 { !dry } else { false } })
    }

    @Test func resetLeadsToARealPlanSheetAndSendsNothingBeforeTheAnswer() async throws {
        let (m, e) = try await scannedApps(developerMode: false)
        let row = try #require(m.appRows.first { m.canReset($0) })
        m.toggleReset(row)
        e.script("plan", [planReady(accepted: m.selectedItems.map(\.id))])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(!p.dryRun && m.cleanPrompt == nil)
        #expect(!sent(e, "execute"))
    }

    @Test func turningDeveloperModeOnClosesThePlanSheetAndSendsNothing() async throws {
        let (m, e) = try await scannedApps(developerMode: false)
        m.toggleUninstall(try #require(m.appRows.first))
        e.script("plan", [planReady(accepted: m.selectedItems.map(\.id))])
        await m.clean()
        #expect({ if case .confirmPlan = m.state { true } else { false } }())
        m.preferences.developerMode = true
        #expect(m.state == .review(group: "installed-apps"))
        #expect(!sent(e, "execute"))
        await m.confirmPlan()
        #expect(!sent(e, "execute"))
    }
}

/// Applications with the choice to delete permanently.
@MainActor
@Suite(.timeLimit(.minutes(2))) struct AppsPermanentTests {
    private func plan(_ m: ModuleModel, deleteBundle: Bool, apps: [PlanAppTotal], shared: PlanAppTotal? = nil) -> Step {
        let acts = m.selectedItems.map { it in
            AcceptedBody(item: it.id, action: (it.part == "bundle" && !deleteBundle) ? "trash" : "delete-permanently")
        }
        let good = acts.filter { $0.action == "delete-permanently" }.count
        let bytes = m.selectedItems.filter { i in acts.first { $0.item == i.id }?.action == "delete-permanently" }.reduce(Int64(0)) { $0 + $1.sizeOnDisk }
        return .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: acts, removal: "delete-permanently",
            totals: [PlanTotal(action: "delete-permanently", items: good, bytes: bytes),
                     PlanTotal(action: "trash", items: acts.count - good, bytes: 0)],
            apps: apps + (shared.map { [$0] } ?? []))))
    }

    @Test func anUninstallShowsTheEnginesNumbersPerAppAndSendsTheEnginesCount() async throws {
        let (m, e) = try await scannedApps(developerMode: false, permanent: true)
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        m.setRemoval(.deletePermanently)
        let key = m.selectedItems.first { !$0.appKey.isEmpty }!.appKey
        e.script("plan", [plan(m, deleteBundle: true, apps: [PlanAppTotal(key: key, name: "Acme Foo", deleteItems: 3, deleteBytes: 12_288, trashCount: 0, trashBytes: 0)])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.isPermanentRun && !p.dryRun && m.cleanPrompt == nil)
        #expect(p.apps[0].headline == "Uninstall Acme Foo: 3 items, 12.3 KB")
        #expect(p.apps[0].permanentLines == ["Deleted permanently: 3 items, 12.3 KB."])
        #expect(p.sheetTitle == "Delete 3 items (12.3 KB) permanently?")
        #expect(p.introLines.first == "This cannot be undone. The Trash keeps no copy.")
        #expect(p.actionLabel == "Delete 12.3 KB Permanently")
        #expect(!e.requests.contains { $0.type == "execute" })
        // Not armed: nothing runs.
        await m.confirmPlan()
        #expect(!e.requests.contains { $0.type == "execute" })
        e.script("execute", [runDone(SummaryBody(deleted: 3, freedBytes: 12_288, deletedPermanently: 3, deletedPermanentlyBytes: 12_288))])
        await confirm(m)
        #expect(e.requests.contains(.execute(plan: "p1", dryRun: false, removal: .deletePermanently, confirmedPermanent: 3)))
    }

    @Test func anAppWhoseBundleDoesNotGoForGoodGoesToTheTrashWithAllItsData() async throws {
        let (m, e) = try await scannedApps(developerMode: false, permanent: true)
        m.toggleUninstall(try #require(m.appRows.first))
        m.setRemoval(.deletePermanently)
        let key = m.selectedItems.first { !$0.appKey.isEmpty }!.appKey
        e.script("plan", [plan(m, deleteBundle: false, apps: [PlanAppTotal(key: key, name: "Acme Foo", deleteItems: 0, deleteBytes: 0, trashCount: 3, trashBytes: 12_288)])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].bundleGoesToTrash)
        #expect(p.apps[0].bundleAction == "trash")
        #expect(p.apps[0].permanentLines.contains("The app goes to the Trash. It is not deleted permanently."))
        #expect(p.apps[0].permanentLines.contains("Its data goes with it to the Trash: 3 items, 12.3 KB."))
        #expect(!p.apps[0].permanentLines.contains { $0.contains("never deleted") || $0.contains("does not go for good") })
    }

    @Test func aDryRunOfAPermanentUninstallSaysWhatItWouldDo() async throws {
        let (m, e) = try await scannedApps(developerMode: true, permanent: true)
        m.toggleUninstall(try #require(m.appRows.first))
        m.setRemoval(.deletePermanently)
        let key = m.selectedItems.first { !$0.appKey.isEmpty }!.appKey
        e.script("plan", [plan(m, deleteBundle: true, apps: [PlanAppTotal(key: key, name: "Acme Foo", deleteItems: 3, deleteBytes: 12_288)])])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.dryRun && !p.isPermanentRun && p.sheetTitle == "What a permanent clean would do")
        #expect(p.introLines.first == "Dry run: nothing will be removed. This is what a real permanent clean would do.")
        e.script("execute", [runDone(SummaryBody(deleted: 3, dryRun: true))])
        await confirm(m)
        #expect(e.requests.contains(.execute(plan: "p1", dryRun: true, removal: .deletePermanently, confirmedPermanent: nil)))
    }

    @Test func theResultsOfAPermanentUninstallAreWordedPerApp() async throws {
        let (m, e) = try await scannedApps(developerMode: false, permanent: true)
        m.toggleUninstall(try #require(m.appRows.first))
        m.setRemoval(.deletePermanently)
        let key = m.selectedItems.first { !$0.appKey.isEmpty }!.appKey
        let ids = m.selectedItems.map(\.id)
        e.script("plan", [plan(m, deleteBundle: true, apps: [PlanAppTotal(key: key, name: "Acme Foo", deleteItems: ids.count, deleteBytes: 1)])])
        e.script("execute", ids.map { id in
            Step.event(.result(ResultEvent(requestID: "x", item: id, path: "/p/\(id)", state: "deleted", dryRun: false, action: "delete-permanently")))
        } + [runDone(SummaryBody(deleted: ids.count, deletedPermanently: ids.count))])
        await m.clean()
        await confirm(m)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.apps.count == 1 && r.apps[0].done && r.apps[0].deletedPermanently == ids.count)
        #expect(r.apps[0].headline == "Acme Foo was uninstalled and deleted permanently")
    }

    @Test func aBundleThroughTheFinderSaysSoFromThePlansAction() async throws {
        let (m, e) = try await scannedApps(developerMode: false, permanent: true)
        m.toggleUninstall(try #require(m.appRows.first))
        m.setRemoval(.deletePermanently)
        let key = m.selectedItems.first { !$0.appKey.isEmpty }!.appKey
        let acts = m.selectedItems.map { AcceptedBody(item: $0.id, action: $0.part == "bundle" ? "recycle" : "trash") }
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: acts, removal: "delete-permanently",
            totals: [PlanTotal(action: "trash", items: acts.count - 1, bytes: 1), PlanTotal(action: "recycle", items: 1, bytes: 1)],
            apps: [PlanAppTotal(key: key, name: "Acme Foo", trashCount: acts.count, trashBytes: 2)])))])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].permanentLines.first == "The app goes through the Finder, so it goes to the Trash. It is not deleted permanently.")
        #expect(p.permanent?.trashCount == acts.count)
    }

    @Test func aPermanentPlanWithNoRowForAnAppIsNotShownAndNothingRuns() async throws {
        let (m, e) = try await scannedApps(developerMode: false, permanent: true)
        m.toggleUninstall(try #require(m.appRows.first))
        m.setRemoval(.deletePermanently)
        e.script("plan", [plan(m, deleteBundle: true, apps: [])])
        await m.clean()
        guard case .failed(let msg, _) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(msg == "The plan could not be read, so nothing was run.")
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    @Test func theFinderQuestionIsAskedBeforeAPermanentPlanAndANoMakesAResetThatSaysWhatItDoes() async throws {
        let clock = Clock()
        let (m, e) = try await scannedApps(clock: clock, developerMode: false, permanent: true) { items in
            for i in items.indices where items[i].part == "bundle" { items[i].viaFinder = true; items[i].appDefault = false }
        }
        let row = try #require(m.appRows.first)
        m.toggleUninstall(row)
        m.setRemoval(.deletePermanently)
        let bundle = try #require(row.bundle)
        await m.clean()
        // The question comes first; no plan, no run.
        #expect(m.pendingConfirmations.map(\.itemID) == [bundle.id])
        #expect(!e.requests.contains { $0.type == "plan" || $0.type == "execute" })
        // A No leaves a reset: the plan has no bundle, and its parts are deleted for good.
        let parts = m.selectedItems.filter { $0.id != bundle.id }
        let key = parts.first { !$0.appKey.isEmpty }!.appKey
        let bytes = parts.reduce(Int64(0)) { $0 + $1.sizeOnDisk }
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: parts.map { AcceptedBody(item: $0.id, action: "delete-permanently") }, removal: "delete-permanently",
            totals: [PlanTotal(action: "delete-permanently", items: parts.count, bytes: bytes)],
            apps: [PlanAppTotal(key: key, name: "Acme Foo", deleteItems: parts.count, deleteBytes: bytes)])))])
        clock.advance(1)
        await m.answerConfirmation(itemID: bundle.id, yes: false)
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.apps[0].mode == .reset && p.apps[0].bundleDeclined)
        let t = try #require(p.apps[0].declinedPermanentText)
        #expect(t == "You said no to removing the app itself, so it stays installed. This is a reset: the parts listed are deleted permanently and cannot be put back.")
        #expect(!t.contains("go to the Trash"))
        #expect(!e.requests.contains { $0.type == "execute" })
    }

    struct NotDone: Error { var what: String }
    struct BundleResult { var state: String; var reason: String; var bytes: Int64; var detail: String }

    // The sequence the engine really sends (ruling 1): the bundle goes first.
    private func run(bundleResult: BundleResult, partDetail: String, deleted: Int) async throws -> AppOutcome {
        let (m, e) = try await scannedApps(developerMode: false, permanent: true)
        m.toggleUninstall(try #require(m.appRows.first))
        m.setRemoval(.deletePermanently)
        let key = m.selectedItems.first { !$0.appKey.isEmpty }!.appKey
        let sel = m.selectedItems.sorted { ($0.part == "bundle" ? 0 : 1, $0.id) < ($1.part == "bundle" ? 0 : 1, $1.id) }
        e.script("plan", [plan(m, deleteBundle: true, apps: [PlanAppTotal(key: key, name: "Acme Foo", deleteItems: sel.count, deleteBytes: 1)])])
        var steps: [Step] = []
        for it in sel {
            if it.part == "bundle" {
                steps.append(.event(.result(ResultEvent(requestID: "x", item: it.id, path: it.path, state: bundleResult.state,
                    reason: bundleResult.reason, bytes: bundleResult.bytes, dryRun: false, detail: bundleResult.detail,
                    action: "delete-permanently"))))
            } else {
                steps.append(.event(.result(ResultEvent(requestID: "x", item: it.id, path: it.path, state: "skipped",
                    reason: "app-incomplete", dryRun: false, detail: partDetail))))
            }
        }
        e.script("execute", steps + [runDone(SummaryBody(skipped: sel.count - 1, failed: 1))])
        await m.clean()
        await confirm(m)
        guard case .done(let r) = m.state else { throw NotDone(what: "\(m.state)") }
        return r.apps[0]
    }

    @Test func aBundleThatFailedPartWayMakesADamagedAppWithTheEnginesWords() async throws {
        let detail = "part of it was deleted and cannot be put back; 2 entries are left at the path; the first cause: permission denied; the app is damaged; remove the rest in Finder"
        let a = try await run(bundleResult: .init(state: "failed", reason: "incomplete", bytes: 5_000, detail: detail),
                              partDetail: "the app was not uninstalled, so none of its data was removed", deleted: 0)
        #expect(a.damaged && !a.done)
        #expect(a.headline == "Acme Foo is damaged: \(detail)")
        #expect(!a.headline.contains("none of its files were moved") && !a.headline.contains("still starts"))
        #expect(a.stays.allSatisfy { $0.text == "The app was not uninstalled, so none of its data was removed." })
        #expect(!a.stays.isEmpty && !a.stays.contains { $0.text.contains("still starts") })
    }

    @Test func aBundleThatWasNotRemovableLeavesEverythingAndSaysNothingWasRemoved() async throws {
        let a = try await run(bundleResult: .init(state: "skipped", reason: "not-removable", bytes: 0, detail: ""),
                              partDetail: "the app was not uninstalled, so none of its data was removed", deleted: 0)
        #expect(!a.damaged && !a.done)
        #expect(a.headline == "Acme Foo was not uninstalled; none of its files were removed")
        #expect(!a.stays.contains { $0.text.contains("still starts") })
    }
}
