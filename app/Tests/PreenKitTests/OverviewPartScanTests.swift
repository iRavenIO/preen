import Foundation
import Testing
@testable import PreenKit

// MARK: Builders

private let newSession = "feedfeedfeedfeed"
private let thirdSession = "beadbeadbeadbead"

/// The recorded full scan sent as the answer to a scan of a part: a new session, some items left out, some added,
/// and steps that did not end done.
@MainActor
private func partAnswer(_ rec: OvRecording, session: String, drop: Set<String> = [], add: [ItemBody] = [],
                        notDone: [String: String] = [:]) -> [EngineEvent] {
    var out: [EngineEvent] = []
    for ev in rec.events["2"] ?? [] {
        switch ev {
        case .item(let e) where drop.contains(e.item.id):
            continue
        case .step(var e):
            if let s = notDone[e.body.step], e.body.state == "done" { e.body.state = s }
            out.append(.step(e))
        case .scanDone(var d):
            for it in add { out.append(.item(ItemEvent(requestID: d.requestID, item: it))) }
            d.session = session
            if var ov = d.overview {
                for i in ov.steps.indices { if let s = notDone[ov.steps[i].step] { ov.steps[i].state = s } }
                d.overview = ov
            }
            out.append(.scanDone(d))
        default:
            out.append(ev)
        }
    }
    return out
}

private func steps(_ evs: [EngineEvent]) -> [Step] { evs.map { Step.event($0) } }

/// An item of the recording with a new id, and other changes.
private func copied(_ rec: OvRecording, _ n: Int, id: String, preselected: Bool? = nil) throws -> ItemBody {
    var found: ItemBody?
    for ev in rec.events["2"] ?? [] { if case .item(let e) = ev, e.item.id == ovItem(n) { found = e.item } }
    var it = try #require(found)
    it.id = id
    if let preselected { it.preselected = preselected }
    return it
}

private func partRequests(_ e: ScriptedEngine) -> [(only: [String], base: String)] {
    e.requests.compactMap { if case .overviewScanPart(let only, let base) = $0 { (only, base) } else { nil } }
}

private func trashed(_ id: String) -> ItemOutcome {
    ItemOutcome(itemID: id, path: "", state: "trashed", reason: "", bytes: 1, trashedTo: "")
}

/// An Overview built directly, scanned, with the engine's `overview-only`.
@MainActor
private func scanned(_ e: ScriptedEngine, _ rec: OvRecording, first: [Step]? = nil, clock: Clock = Clock(),
                     partScan: Bool = true) async -> OverviewModel {
    ovScript(e, rec)
    if let first { e.script("scan", first) }
    let m = ovModel(e, rec: rec, clock: clock)
    m.supportsPartScan = partScan
    await m.scan()
    return m
}

/// The window's model, with the Overview scanned from the recording.
@MainActor
private func scannedApp(_ e: ScriptedEngine, _ rec: OvRecording) async throws -> AppModel {
    e.helloResult = .success(try #require(rec.hello))
    ovScript(e, rec)
    let a = AppModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) },
                     preferences: Preferences(store: MemoryPreferenceStore()))
    await a.start()
    await a.overview?.scan()
    return a
}

@MainActor
private func item(_ m: OverviewModel, _ n: Int) throws -> ItemBody {
    try #require(m.items.first { $0.id == ovItem(n) })
}

/// Starts a scan of a part on a held stream and waits until it runs.
@MainActor
private func startHeld(_ m: OverviewModel, _ e: ScriptedEngine, _ parts: Set<String>) async -> Task<Void, Never> {
    e.scriptEach("scan", [[.hold]])
    let t = Task { await m.scanPart(parts) }
    await waitUntil("the scan of a part to run") { !m.partScanning.isEmpty && !partRequests(e).isEmpty }
    return t
}

@MainActor
private func finishHeld(_ e: ScriptedEngine, _ evs: [EngineEvent]) {
    for ev in evs { e.push(ev) }
    e.finishHeld()
}

// MARK: Tests

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewPartScanTests {
    @Test func sendsOnlyAndBase() async throws {
        let enc = ovEncoded(.overviewScanPart(only: ["caches"], base: "s1"), id: "7")
        #expect(ovSame(enc, ["type": "scan", "request_id": "7", "overview": true, "only": ["caches"], "base": "s1"]))
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        await m.scanPart(["startup", "cleanup"])
        let sent = partRequests(e)
        #expect(sent.count == 1)
        #expect(sent.first?.only == ["cleanup", "startup"] && sent.first?.base == ovSession)
        // An empty request does not go out.
        await m.scanPart([])
        #expect(partRequests(e).count == 1)
    }

    @Test func withoutTheCapabilityNoPartIsScanned() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec, partScan: false)
        let scans = e.requests.filter { $0.type == "scan" }.count
        m.applyModuleResults([trashed(ovItem(1))], dryRun: false, module: "cleanup")
        await m.scanPart(["cleanup"])
        #expect(e.requests.filter { $0.type == "scan" }.count == scans)
        #expect(m.partScanning.isEmpty && m.afterCleaning && !m.items.contains { $0.id == ovItem(1) })
        #expect(m.moduleSession?.id == ovSession)
    }

    @Test func summaryStaysDuringPartScan() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        let t = await startHeld(m, e, ["cleanup"])
        #expect(m.state == .summary && m.partScanning == ["cleanup"])
        #expect(m.items.count == 6 && !m.cards.isEmpty)
        // The summary stays usable: a tick works.
        m.toggle(try item(m, 2))
        #expect(!m.isSelected(try item(m, 2)))
        let ready = try #require(m.cards.first { $0.kind == .ready })
        let apps = try #require(m.cards.first { $0.kind == .apps })
        #expect(m.cardIsChecking(ready) && !m.cardIsChecking(apps))
        finishHeld(e, partAnswer(rec, session: newSession))
        await t.value
        #expect(m.partScanning.isEmpty && !m.cardIsChecking(ready))
    }

    @Test func cleanButtonOffDuringPartScan() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        #expect(m.canRun)
        let t = await startHeld(m, e, ["developer"])
        #expect(!m.canRun)
        #expect(OverviewText.checkingAgain == "Checking what was cleaned…")
        finishHeld(e, partAnswer(rec, session: newSession))
        await t.value
        #expect(m.canRun)
    }

    @Test func swapsResultAtScanDone() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let clock = Clock()
        let m = await scanned(e, rec, clock: clock)
        e.scriptEach("scan", [[.hold]])
        m.applyModuleResults([trashed(ovItem(2))], dryRun: false)
        #expect(m.partScanning == ["cleanup"])
        await waitUntil("the scan of a part to run") { !partRequests(e).isEmpty }
        let answer = partAnswer(rec, session: newSession, drop: [ovItem(2)])
        for ev in answer.dropLast() { e.push(ev) }
        // Until scan_done the old result stays.
        try? await Task.sleep(for: .milliseconds(20))
        #expect(m.moduleSession?.id == ovSession && m.afterCleaning)
        e.push(try #require(answer.last))
        e.finishHeld()
        await waitUntil("the new session") { m.moduleSession?.id == newSession }
        #expect(!m.items.contains { $0.id == ovItem(2) } && m.items.count == 5)
        #expect(m.steps.count == 7 && m.steps.allSatisfy { $0.state == .done })
        #expect(!m.afterCleaning && m.partNotChecked.isEmpty && m.state == .summary)
        #expect(m.startupList != nil && m.summary != nil)
    }

    /// The events with the flag of one app set on item 1 of the cleanup step (the engine carries it as the base had it).
    private func flagged(_ evs: [EngineEvent], blocked: String, by: String) -> [EngineEvent] {
        evs.map { ev in
            if case .item(var e) = ev, e.item.id == ovItem(1) {
                e.item.app = "com.example.flag"; e.item.blocked = blocked; e.item.blockedBy = by
                return .item(e)
            }
            return ev
        }
    }

    @Test func aCarriedItemTakesTheNewestRunningFlag() async throws {
        let rec = try ovRecording("with-rows")
        // The base says the app is open; the developer part, scanned again, finds the same app closed.
        let e = ScriptedEngine()
        let m = await scanned(e, rec, first: steps(flagged(rec.events["2"] ?? [], blocked: "owner-running", by: "Flag")))
        #expect(try item(m, 1).blocked == "owner-running")
        var seen = try copied(rec, 3, id: "a1b2c3d4e5f6ffff")
        seen.app = "com.example.flag"; seen.blocked = ""; seen.blockedBy = ""
        let answer = flagged(partAnswer(rec, session: newSession, add: [seen]), blocked: "owner-running", by: "Flag")
        e.scriptEach("scan", [steps(answer)])
        await m.scanPart(["developer"])
        #expect(m.moduleSession?.id == newSession)
        #expect(try item(m, 1).blocked == "")
        // The other way: the base had it closed, the new reading says it is open.
        let e2 = ScriptedEngine()
        let m2 = await scanned(e2, rec, first: steps(flagged(rec.events["2"] ?? [], blocked: "", by: "")))
        var open = try copied(rec, 3, id: "a1b2c3d4e5f6eeee")
        open.app = "com.example.flag"; open.blocked = "owner-running"; open.blockedBy = "Flag"
        e2.scriptEach("scan", [steps(flagged(partAnswer(rec, session: newSession, add: [open]), blocked: "", by: ""))])
        await m2.scanPart(["developer"])
        let carried = try item(m2, 1)
        #expect(carried.blocked == "owner-running" && carried.blockedBy == "Flag")
    }

    @Test func aCarriedItemKeepsItsFlagWithoutANewerReading() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec, first: steps(flagged(rec.events["2"] ?? [], blocked: "owner-running", by: "Flag")))
        e.scriptEach("scan", [steps(flagged(partAnswer(rec, session: newSession), blocked: "owner-running", by: "Flag"))])
        await m.scanPart(["developer"])
        #expect(m.moduleSession?.id == newSession)
        let carried = try item(m, 1)
        #expect(carried.blocked == "owner-running" && carried.blockedBy == "Flag")
    }

    @Test func theScanTimeIsTheOldestStepTime() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let clock = Clock()
        let m = await scanned(e, rec, clock: clock)
        let first = try #require(m.scanFinishedAt)
        clock.advance(100)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        await m.scanPart(["developer"])
        #expect(m.moduleSession?.id == newSession && m.scanFinishedAt == first)
        // A step that did not end done keeps its old time too.
        clock.advance(100)
        e.scriptEach("scan", [steps(partAnswer(rec, session: thirdSession, notDone: ["cleanup": "failed"]))])
        await m.scanPart(Set(m.startSteps.map(\.id)))
        #expect(m.scanFinishedAt == first)
    }

    @Test func theScanTimeIsNewWhenEveryStepWasRescanned() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let clock = Clock()
        let m = await scanned(e, rec, clock: clock)
        let first = try #require(m.scanFinishedAt)
        clock.advance(100)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        await m.scanPart(["developer"])
        clock.advance(100)
        e.scriptEach("scan", [steps(partAnswer(rec, session: thirdSession))])
        await m.scanPart(Set(m.startSteps.map(\.id)).subtracting(["developer"]))
        // Every step now has a time after the first scan, so the line moves on.
        #expect(try #require(m.scanFinishedAt) > first)
        #expect(m.scanFinishedAt == clock.date.addingTimeInterval(-100))
        clock.advance(100)
        e.scriptEach("scan", [steps(partAnswer(rec, session: "cafecafecafecafe"))])
        await m.scanPart(Set(m.startSteps.map(\.id)))
        #expect(m.scanFinishedAt == clock.date)
    }

    @Test func itemsOfAStepThatDidNotEndDoneAreNeverSent() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        // The failed step sent an item before it ended: the window drops it and keeps its own part.
        let early = try copied(rec, 1, id: "a1b2c3d4e5f6dddd")
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession, add: [early], notDone: ["cleanup": "failed"]))])
        await m.scanPart(["cleanup"])
        #expect(m.moduleSession?.id == newSession)
        #expect(!m.items.contains { $0.id == "a1b2c3d4e5f6dddd" })
        #expect(m.items.contains { $0.id == ovItem(1) } && m.items.contains { $0.id == ovItem(2) })
    }

    @Test func carriedItemsKeepTheirTicks() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        m.toggle(try item(m, 1))
        let before = m.selection.selected
        #expect(!before.contains(ovItem(1)) && before.contains(ovItem(2)))
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        await m.scanPart(["cleanup"])
        #expect(m.moduleSession?.id == newSession)
        #expect(m.selection.selected == before && m.selection.changedByPerson)
    }

    @Test func newItemsGetThePreselectedTick() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        let fresh = try copied(rec, 2, id: "a1b2c3d4e5f60099", preselected: true)
        let plain = try copied(rec, 2, id: "a1b2c3d4e5f60098", preselected: false)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession, add: [fresh, plain]))])
        await m.scanPart(["cleanup"])
        #expect(m.selection.selected.contains(fresh.id) && !m.selection.selected.contains(plain.id))
    }

    @Test func newItemsStayUntickedAfterAPersonsChange() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        // Off and on again: the ticks look the same, but the person changed a tick in user-caches.
        m.toggle(try item(m, 1))
        m.toggle(try item(m, 1))
        #expect(m.selection.changedGroups.contains("user-caches"))
        let inChanged = try copied(rec, 2, id: "a1b2c3d4e5f60099")
        let inOther = try copied(rec, 3, id: "a1b2c3d4e5f60097")
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession, add: [inChanged, inOther]))])
        await m.scanPart(["cleanup", "developer"])
        #expect(!m.selection.selected.contains(inChanged.id))
        #expect(m.selection.selected.contains(inOther.id))
        #expect(m.selection.selected.contains(ovItem(1)))
    }

    @Test func failedStepKeepsOldPartAndSaysSo() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        let oldCleanup = try #require(m.steps.first { $0.id == "cleanup" })
        // The stream sends no items for the failed step; the old ones stay. Developer ended done and changed.
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession, drop: [ovItem(1), ovItem(3)],
                                               notDone: ["cleanup": "failed"]))])
        await m.scanPart(["cleanup", "developer"])
        #expect(m.moduleSession?.id == newSession)
        #expect(m.items.contains { $0.id == ovItem(1) } && m.items.contains { $0.id == ovItem(2) })
        #expect(!m.items.contains { $0.id == ovItem(3) })
        #expect(m.steps.first { $0.id == "cleanup" } == oldCleanup)
        #expect(m.partNotChecked == ["cleanup"])
        let ready = try #require(m.cards.first { $0.kind == .ready })
        let apps = try #require(m.cards.first { $0.kind == .apps })
        #expect(m.cardNotChecked(ready) && !m.cardNotChecked(apps))
        #expect(OverviewText.partNotChecked == "Could not check this part again.")
        // A later scan of that part that ends well takes the line away.
        e.scriptEach("scan", [steps(partAnswer(rec, session: thirdSession))])
        await m.scanPart(["cleanup"])
        #expect(m.partNotChecked.isEmpty && !m.cardNotChecked(ready))
    }

    @Test func oldRootItemsAreDropped() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let oldRoot = try copied(rec, 2, id: "r0000000000000001")
        let m = await scanned(e, rec, first: steps(partAnswer(rec, session: ovSession, add: [oldRoot])))
        #expect(m.items.contains { $0.id == oldRoot.id })
        m.toggle(try #require(m.items.first { $0.id == oldRoot.id }))
        let newRoot = try copied(rec, 2, id: "r0000000000000002", preselected: true)
        // Even for a step that kept its old part, the old root items go and the stream's come in.
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession, add: [newRoot], notDone: ["cleanup": "failed"]))])
        await m.scanPart(["cleanup"])
        #expect(!m.items.contains { $0.id == oldRoot.id })
        #expect(m.items.contains { $0.id == newRoot.id } && m.selection.selected.contains(newRoot.id))
    }

    @Test func failedPartScanKeepsOldResultAndLine() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        let failures: [[Step]] = [
            [.event(.error(ErrorEvent(requestID: "x", code: "unknown-session", message: "gone")))],
            [.event(.error(ErrorEvent(requestID: "x", code: "scan-expired", message: "old")))],
            [.fail(.protocolMismatch(app: 1, engine: 2))],
            [],
        ]
        e.scriptEach("scan", failures)
        m.applyModuleResults([trashed(ovItem(1))], dryRun: false, module: "cleanup")
        #expect(m.partScanning == ["cleanup"])
        await waitUntil("the first scan of a part to end") { m.partScanning.isEmpty }
        for _ in 1..<failures.count { await m.scanPart(["cleanup"]) }
        #expect(partRequests(e).count == failures.count)
        #expect(m.moduleSession?.id == ovSession && m.state == .summary && m.notice == nil)
        #expect(m.afterCleaning && !m.items.contains { $0.id == ovItem(1) } && m.partScanning.isEmpty)
        #expect(m.partNotChecked.isEmpty)
    }

    @Test func moduleCleanOnOverviewResultScansThatPart() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        #expect(o.supportsPartScan)
        #expect(a.openFromOverview(module: "applications", group: "unused") == .opened)
        let m = try #require(a.modules.first { $0.id == "applications" })
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession, drop: [ovItem(5)]))])
        m.adoption?.onRunResults?([trashed(ovItem(5))], false)
        #expect(!o.items.contains { $0.id == ovItem(5) } && o.afterCleaning)
        await waitUntil("the new session") { o.moduleSession?.id == newSession }
        #expect(partRequests(e).map(\.only) == [["applications"]])
        #expect(!o.afterCleaning)
    }

    @Test func moduleCleanOnOwnScanScansThatPart() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        let m = try #require(a.modules.first { $0.id == "developer" })
        #expect(!m.isFromOverview)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        // A run that removed nothing scans nothing.
        m.runEnded([ItemOutcome(itemID: "x", path: "", state: "skipped", reason: "", bytes: 0, trashedTo: "")], dry: false)
        #expect(partRequests(e).isEmpty)
        m.runEnded([trashed("own-item")], dry: false)
        await waitUntil("the new session") { o.moduleSession?.id == newSession }
        #expect(partRequests(e).map(\.only) == [["developer"]])
    }

    @Test func testAModulesScanAgainMarksItsOverviewPartOutOfDate() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        #expect(a.openFromOverview(module: "applications", group: "unused") == .opened)
        let m = try #require(a.modules.first { $0.id == "applications" })
        e.scriptEach("scan", [scanSteps([], groups: []), steps(partAnswer(rec, session: newSession))])
        await a.scanAgain()
        await waitUntil("the new session") { o.moduleSession?.id == newSession }
        #expect(partRequests(e).map(\.only) == [["applications"]])
        // The module keeps its own new result: it did not take the Overview's again.
        #expect(!m.isFromOverview, "state \(m.state)")
        #expect(m.state != .start)
    }

    @Test func testAModulesScanAgainWithoutPartScanSupportAsksNoPart() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        o.supportsPartScan = false
        let m = try #require(a.modules.first { $0.id == "developer" })
        a.selectedModuleID = "developer"
        e.scriptEach("scan", [scanSteps([], groups: [])])
        await a.scanAgain()
        #expect(partRequests(e).isEmpty && m.state == .results && o.partScanning.isEmpty)
        #expect(o.moduleSession?.id != newSession)
    }

    @Test func testAModulesScanAgainWithoutAnOverviewResultAsksNothing() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        e.helloResult = .success(try #require(rec.hello))
        ovScript(e, rec)
        let a = AppModel(client: e, now: { Date(timeIntervalSince1970: 1_000_000) },
                         preferences: Preferences(store: MemoryPreferenceStore()))
        await a.start()
        let m = try #require(a.modules.first { $0.id == "developer" })
        a.selectedModuleID = "developer"
        e.scriptEach("scan", [scanSteps([], groups: [])])
        await a.scanAgain()
        #expect(partRequests(e).isEmpty && m.state == .results)
    }

    @Test func testScanAgainOnTheOverviewScansEverything() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        func fulls() -> Int { e.requests.filter { if case .overviewScan = $0 { true } else { false } }.count }
        let before = fulls()
        a.selectedModuleID = AppModel.overviewID
        await a.scanAgain()
        #expect(fulls() == before + 1)
        #expect(partRequests(e).isEmpty)
    }

    @Test func startupRemovalScansStartup() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        let su = try #require(a.startup)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        su.onRemoved?()
        await waitUntil("the new session") { o.moduleSession?.id == newSession }
        #expect(partRequests(e).map(\.only) == [["startup"]])
    }

    @Test func overviewCleanScansItsPartsOnBackToSummary() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let clock = Clock()
        let m = await scanned(e, rec, clock: clock)
        for n in [2, 3, 4] { m.toggle(try item(m, n)) }
        m.toggleStartupRow("r7")
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        // Nothing is scanned while the Done page shows.
        #expect(partRequests(e).isEmpty)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession, drop: [ovItem(1)]))])
        m.backToSummary()
        #expect(m.state == .summary && m.afterCleaning)
        await waitUntil("the new session") { m.moduleSession?.id == newSession }
        #expect(partRequests(e).map(\.only) == [["cleanup", "startup"]])
        #expect(partRequests(e).first?.base == ovSession)
    }

    @Test func dryRunScansNothing() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        o.applyModuleResults([trashed(ovItem(1))], dryRun: true, module: "cleanup")
        let m = try #require(a.modules.first { $0.id == "developer" })
        m.runEnded([trashed("own-item")], dry: true)
        try? await Task.sleep(for: .milliseconds(20))
        #expect(partRequests(e).isEmpty && o.partScanning.isEmpty && !o.afterCleaning)
    }

    @Test func requestsDuringPartScanAreJoined() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        e.scriptEach("scan", [[.hold], steps(partAnswer(rec, session: thirdSession))])
        let t = Task { await m.scanPart(["cleanup"]) }
        await waitUntil("the scan of a part to run") { !partRequests(e).isEmpty }
        m.wantPartScan(["developer"])
        m.wantPartScan(["startup"])
        #expect(partRequests(e).count == 1 && m.partScanning == ["cleanup"])
        finishHeld(e, partAnswer(rec, session: newSession))
        await t.value
        let sent = partRequests(e)
        #expect(sent.count == 2)
        #expect(sent.last?.only == ["developer", "startup"] && sent.last?.base == newSession)
        #expect(m.moduleSession?.id == thirdSession && m.partScanning.isEmpty)
    }

    @Test func fullScanCancelsPartScan() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let m = await scanned(e, rec)
        let t = await startHeld(m, e, ["cleanup"])
        await m.scan()
        #expect(m.partScanning.isEmpty && m.state == .summary && m.moduleSession?.id == ovSession)
        await waitUntil("the cancel") { e.requests.contains { if case .cancel = $0 { true } else { false } } }
        // What the stopped scan still sends is not used.
        finishHeld(e, partAnswer(rec, session: newSession))
        await t.value
        #expect(m.moduleSession?.id == ovSession && m.partScanning.isEmpty)
        // Start Over stops one too.
        let t2 = await startHeld(m, e, ["developer"])
        m.startOver()
        #expect(m.partScanning.isEmpty)
        finishHeld(e, partAnswer(rec, session: newSession))
        await t2.value
        #expect(m.moduleSession == nil || m.moduleSession?.id != newSession)
    }

    // MARK: A run is never refused because of a part scan

    /// The window's model with module `id` holding a scan of its own (one item, `own1`), and a part scan of the
    /// Overview running on a held stream.
    private func ownScanWithPartScanRunning(_ id: String, rec: OvRecording, _ e: ScriptedEngine,
                                            prefs: Preferences = Preferences(store: MemoryPreferenceStore())) async throws
        -> (AppModel, OverviewModel, ModuleModel, Task<Void, Never>) {
        e.helloResult = .success(try #require(rec.hello))
        ovScript(e, rec)
        let a = AppModel(client: e, now: { ownClock.date }, preferences: prefs)
        await a.start()
        await a.overview?.scan()
        let o = try #require(a.overview)
        let m = try #require(a.modules.first { $0.id == id })
        e.scriptEach("scan", [scanSteps([item("own1")], groups: [group("g1", items: 1, size: 100)])])
        await m.scan()
        #expect(m.state == .results && !m.isFromOverview)
        e.script("plan", [planReady(accepted: ["own1"])])
        e.script("execute", [
            result("own1", "trashed", bytes: 100, dry: false),
            runDone(SummaryBody(deleted: 0, trashed: 1, skipped: 0, failed: 0, freedBytes: 100, dryRun: false)),
        ])
        e.onCancel = [scanDone()]
        let t = await startHeld(o, e, ["cleanup"])
        return (a, o, m, t)
    }

    private let ownClock = Clock()

    /// Presses Clean for a real run and answers its question once it is armed.
    private func cleanNow(_ m: ModuleModel) async {
        await m.clean()
        ownClock.advance(1)
        await m.confirmClean()
    }

    private func order(_ e: ScriptedEngine) -> [String] {
        e.requests.compactMap {
            switch $0 {
            case .cancel: "cancel"
            case .plan: "plan"
            case .execute: "execute"
            case .overviewScanPart: "part"
            default: nil
            }
        }
    }

    @Test func testARunOfAModuleWithItsOwnScanStopsThePartScanFirst() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let (_, o, m, t) = try await ownScanWithPartScanRunning("cleanup", rec: rec, e)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        await cleanNow(m)
        await t.value
        let seq = order(e)
        #expect(Array(seq.prefix(4)) == ["part", "cancel", "plan", "execute"], "\(seq)")
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
    }

    @Test func testARunOfAnotherModuleStopsThePartScanFirst() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let (_, _, m, t) = try await ownScanWithPartScanRunning("developer", rec: rec, e)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        await cleanNow(m)
        await t.value
        let seq = order(e)
        #expect(Array(seq.prefix(4)) == ["part", "cancel", "plan", "execute"], "\(seq)")
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
    }

    @Test func testThePartScanIsAskedAgainAfterTheRun() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let (_, o, m, t) = try await ownScanWithPartScanRunning("developer", rec: rec, e)
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        await cleanNow(m)
        await t.value
        await waitUntil("the new session") { o.moduleSession?.id == newSession }
        // The stopped scan of Cleanup is asked for again together with the module that was cleaned.
        let sent = partRequests(e)
        #expect(sent.count == 2 && Set(sent.last?.only ?? []) == ["cleanup", "developer"], "\(sent)")
        #expect(order(e).last == "part")
    }

    @Test func testARunDoesNotStopAFullOverviewScan() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        let m = try #require(a.modules.first { $0.id == "developer" })
        e.scriptEach("scan", [scanSteps([item("own1")], groups: [group("g1", items: 1, size: 100)])])
        await m.scan()
        // A full scan of the Overview runs, held.
        e.scriptEach("scan", [[.hold]])
        let full = Task { await o.scan() }
        await waitUntil("the full scan") { if case .scanning = o.state { return e.requests.contains { if case .overviewScan = $0 { true } else { false } } }; return false }
        await o.overviewRunStarts()
        #expect(!e.requests.contains { if case .cancel = $0 { true } else { false } })
        if case .scanning = o.state {} else { Issue.record("the full scan was stopped: \(o.state)") }
        e.finishHeld()
        await full.value
    }

    @Test func modulesReadoptTheNewSession() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        #expect(a.openFromOverview(module: "cleanup") == .opened)
        let c = try #require(a.modules.first { $0.id == "cleanup" })
        #expect(c.adoption?.sessionID == ovSession && c.items.contains { $0.id == ovItem(2) })
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession, drop: [ovItem(2)]))])
        await o.scanPart(["cleanup"])
        #expect(o.moduleSession?.id == newSession)
        #expect(c.adoption?.sessionID == newSession && c.isFromOverview)
        #expect(!c.items.contains { $0.id == ovItem(2) })
        #expect(c.adoption?.selection === o.selection)
    }

    @Test func partScanDoesNotBlockSidebar() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await scannedApp(e, rec)
        let o = try #require(a.overview)
        let m = try #require(a.modules.first { $0.id == "developer" })
        #expect(!a.screenIsScanning(AppModel.overviewID))
        let t = await startHeld(o, e, ["developer"])
        #expect(a.screenIsScanning(AppModel.overviewID))
        #expect(a.canSwitchScreen && !a.switchBlocked)
        // Only a full scan turns a module's own Scan off.
        #expect(!m.fullScanRuns)
        finishHeld(e, partAnswer(rec, session: newSession))
        await t.value
        #expect(!a.screenIsScanning(AppModel.overviewID))
    }

    // MARK: The wait for the engine's end of the part scan, and the scan again after a run

    private func kinds(_ e: ScriptedEngine) -> [String] { order(e) }

    @Test func testARunWaitsForTheEnginesEndOfThePartScan() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let (_, o, m, t) = try await ownScanWithPartScanRunning("developer", rec: rec, e)
        // The engine does not answer the cancel at once.
        e.onCancel = []
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        let run = Task { await cleanNow(m) }
        await waitUntil("the cancel") { order(e).contains("cancel") }
        // Other events come, and more than two seconds pass: the plan is not asked for.
        for _ in 0..<5 { e.push(.step(StepEvent(requestID: "x", body: StepBody(step: "cleanup", state: "running")))) }
        try? await Task.sleep(for: .milliseconds(2300))
        #expect(!order(e).contains("plan"), "\(order(e))")
        #expect(!o.partScanning.contains("cleanup"))
        // The engine ends the scan: only now the plan is asked for.
        e.push(scanDone())
        e.finishHeld()
        await run.value
        await t.value
        let seq = order(e)
        #expect(Array(seq.prefix(4)) == ["part", "cancel", "plan", "execute"], "\(seq)")
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
    }

    @Test func testAStopBeforeTheCallHasAnIdStillEndsTheScan() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let o = await scanned(e, rec)
        e.scriptEach("scan", [[.hold]])
        // The scan is wanted, but its task has not begun: nothing was sent yet.
        o.wantPartScan(["cleanup"])
        #expect(o.partScanning == ["cleanup"])
        // A run holds the session, as in the window.
        o.sessionInUse = { true }
        await o.overviewRunStarts()
        try? await Task.sleep(for: .milliseconds(50))
        // Either no request went out, or the one that did was cancelled and read to its end.
        let sent = partRequests(e).count
        let cancels = e.requests.filter { if case .cancel = $0 { true } else { false } }.count
        #expect(sent == 0 || cancels == sent, "sent \(sent), cancelled \(cancels)")
        #expect(o.partScanning.isEmpty)
        // The Overview is not stuck: when the run has ended, the stopped step is asked for again.
        o.sessionInUse = { false }
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        o.overviewRunEnded()
        await waitUntil("the new session") { o.moduleSession?.id == newSession }
    }

    @Test func testEventsOfAStoppedPartScanChangeNothing() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let o = await scanned(e, rec)
        let before = o.moduleSession?.id
        let itemsBefore = o.items.map(\.id)
        e.onCancel = []
        let t = await startHeld(o, e, ["cleanup"])
        let stop = Task { await o.overviewRunStarts() }
        await waitUntil("the cancel") { order(e).contains("cancel") }
        // The stopped scan still sends its result: it is read and dropped.
        var extra = try copied(rec, 1, id: "late-item")
        extra.module = "cleanup"
        finishHeld(e, partAnswer(rec, session: newSession, drop: [ovItem(1)], add: [extra]))
        await stop.value
        await t.value
        #expect(o.moduleSession?.id == before && o.items.map(\.id) == itemsBefore && !o.afterCleaning)
        #expect(o.partScanning.isEmpty && o.partNotChecked.isEmpty)
    }

    @Test func testAGoneEngineEndsTheWait() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let o = await scanned(e, rec)
        e.onCancel = []
        let t = await startHeld(o, e, ["cleanup"])
        let stop = Task { await o.overviewRunStarts() }
        await waitUntil("the cancel") { order(e).contains("cancel") }
        e.exitEngine(EngineExit(status: 7))
        await stop.value
        await t.value
        #expect(o.partScanning.isEmpty)
    }

    /// A run of `developer` that stopped the scan of `cleanup`, then ended as `ending` says. The stopped steps are
    /// asked for again exactly once, and the answer is taken.
    private func askedAgainAfter(dry: Bool = false, steps asked: Set<String> = ["cleanup"], _ drive: (ModuleModel, ScriptedEngine) async -> Void) async throws -> ScriptedEngine {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let (_, o, m, t) = try await ownScanWithPartScanRunning("developer", rec: rec, e,
                                                                prefs: dry ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore()))
        e.scriptEach("scan", [steps(partAnswer(rec, session: newSession))])
        await drive(m, e)
        await t.value
        await waitUntil("the part scan again") { o.moduleSession?.id == newSession }
        try? await Task.sleep(for: .milliseconds(60))
        let sent = partRequests(e)
        #expect(sent.count == 2 && Set(sent.last?.only ?? []) == asked, "\(sent)")
        return e
    }

    @Test func testAStoppedPartScanIsAskedAgainAfterADryRun() async throws {
        _ = try await askedAgainAfter(dry: true) { m, e in
            e.script("execute", [
                result("own1", "trashed", bytes: 100, dry: true),
                runDone(SummaryBody(deleted: 0, trashed: 1, skipped: 0, failed: 0, freedBytes: 100, dryRun: true)),
            ])
            #expect(m.dryRun)
            await cleanNow(m)
            guard case .done(let r) = m.state, r.dryRun else { Issue.record("not a dry run: \(m.state)"); return }
        }
    }

    @Test func testAStoppedPartScanIsAskedAgainAfterACancelledConfirmation() async throws {
        _ = try await askedAgainAfter { m, e in
            m.supportsPermanentDelete = true
            _ = m.setRemoval(.deletePermanently)
            e.script("plan", [.event(.planReady(PlanReadyEvent(
                requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "own1", action: "delete-permanently")],
                rejected: [], removal: "delete-permanently",
                totals: [PlanTotal(action: "delete-permanently", items: 1, bytes: 100)], apps: [])))])
            await m.clean()
            guard case .confirmPermanent = m.state else { Issue.record("no confirmation: \(m.state)"); return }
            m.backFromPlan()
        }
    }

    @Test func testAStoppedPartScanIsAskedAgainAfterAFailedRun() async throws {
        _ = try await askedAgainAfter { m, e in
            e.script("plan", [.event(.error(ErrorEvent(requestID: "x", code: "engine-error", message: "No answer.")))])
            await cleanNow(m)
            guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        }
    }

    @Test func testARealCleanAsksThePartScanOnceNotTwice() async throws {
        _ = try await askedAgainAfter(steps: ["cleanup", "developer"]) { m, _ in
            await cleanNow(m)
            guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        }
    }
}
