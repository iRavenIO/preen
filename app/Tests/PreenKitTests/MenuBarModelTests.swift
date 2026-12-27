import Foundation
import Testing
@testable import PreenKit

// What the menu bar panel shows and does. The engine is a script: nothing
// here reads the real memory, the real disk or the real process list.

@MainActor private var menuKeep: [AnyObject] = []

private func menuGiB(_ v: Double) -> UInt64 { UInt64(v * 1_073_741_824) }

private func menuStats(pressure: String = "normal", used: Double = 9.1, swap: Double = 1, free: Double = 1) -> MemoryStats {
    MemoryStats(installed: menuGiB(16), app: menuGiB(5.3), wired: menuGiB(2.3), compressed: menuGiB(1.5), cached: menuGiB(3.8),
                free: menuGiB(free), used: menuGiB(used), swapUsed: menuGiB(swap), swapTotal: menuGiB(2), pressure: pressure)
}

private func menuRead(pressure: String = "normal", used: Double = 9.1, swap: Double = 1) -> Step {
    .event(.memory(MemoryEvent(requestID: "x", snapshot: "s1", taken: "2026-11-14T10:00:00Z",
                               stats: menuStats(pressure: pressure, used: used, swap: swap), rows: [], unread: 0)))
}

private func menuFreeDone(_ state: String, reason: String = "", detail: String = "") -> Step {
    let ok = state == "done"
    return .event(.freeDone(FreeDoneEvent(requestID: "x", state: state, reason: reason, detail: detail, exit: 0,
                                          before: ok ? menuStats(free: 1) : nil, after: ok ? menuStats(free: 2) : nil)))
}

@MainActor
private func menuSetup(_ e: ScriptedEngine, caps: [String] = ["memory", "overview"], clock: MemoryClock = MemoryClock(),
                       prefs: Preferences? = nil, start: Bool = true)
    async -> (AppModel, MenuBarModel) {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    e.script("memory", [menuRead()])
    let app = AppModel(client: e, now: { clock.date }, memoryTicker: clock, preferences: prefs ?? Preferences(store: MemoryPreferenceStore()))
    let menu = MenuBarModel(app: app, client: e, ticker: clock, now: { clock.date })
    menuKeep.append(app); menuKeep.append(menu)
    if start { await app.start() }
    return (app, menu)
}

/// An app whose Overview has scanned the recorded scan.
@MainActor
private func menuScanned(_ e: ScriptedEngine, clock: MemoryClock = MemoryClock()) async throws -> (AppModel, MenuBarModel) {
    let rec = try ovRecording("scan")
    e.script("scan", rec.steps("2"))
    let (app, menu) = await menuSetup(e, clock: clock)
    await app.overview?.scan()
    return (app, menu)
}

@MainActor
private func menuOpen(_ menu: MenuBarModel, _ e: ScriptedEngine, reads: Int = 1) async {
    menu.panelAppeared()
    await waitUntil("the reading") { e.requests.filter { $0.type == "memory" }.count >= reads && menu.memory != nil }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MenuBarModelTests {
    // MARK: Each state of the panel

    @Test func beforeTheHelperHasAnsweredThePanelSaysPreenIsStarting() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e, start: false)
        #expect(menu.engine == .starting)
        #expect(menu.memory == nil && menu.scan == nil)
        #expect(!menu.canFreeUp && !menu.canFullScan)
        #expect(menu.statusIcon == .brand)
        #expect(MenuBarText.starting == "Preen is starting.")
    }

    @Test func aHelperThatCouldNotStartIsStoppedAndNamesTheProblem() async {
        let e = ScriptedEngine()
        e.helloResult = .failure(.launchFailed("no program"))
        let app = AppModel(client: e)
        let menu = MenuBarModel(app: app, client: e)
        menuKeep.append(app); menuKeep.append(menu)
        await app.start()
        guard case .stopped(let text) = menu.engine else { Issue.record("not stopped: \(menu.engine)"); return }
        #expect(text.contains("could not start"))
        #expect(menu.statusIcon == .warning(symbol: "exclamationmark.triangle") && !menu.canFreeUp)
    }

    @Test func aStoppedHelperOffersRestartAndRestartBringsItBack() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e)
        #expect(menu.engine == .ready)
        e.exitEngine(EngineExit(status: 7))
        await waitUntil("the panel to notice") { menu.engine != .ready }
        #expect(menu.engine == .stopped(EngineText.stopped))
        #expect(menu.statusIcon == .warning(symbol: "exclamationmark.triangle"))
        #expect(!menu.canFreeUp && !menu.canFullScan)
        #expect(MenuBarText.restart == "Restart")
        await menu.restart()
        #expect(e.restarts == 1)
        #expect(menu.engine == .ready && menu.statusIcon == .brand)
    }

    @Test func aReadingThatFindsTheHelperGoneStopsThePanelToo() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e)
        e.failOpen("memory", .engineExited(EngineExit(status: 3)))
        menu.panelAppeared()
        await waitUntil("the reading to fail") { menu.engine != .ready }
        #expect(menu.engine == .stopped(EngineText.stopped))
        menu.panelDisappeared()
    }

    @Test func memoryIsWordedForNormalWarningAndCritical() async {
        for (pressure, word) in [("normal", "Normal"), ("warning", "Raised"), ("critical", "High")] {
            let e = ScriptedEngine()
            let (_, menu) = await menuSetup(e)
            e.script("memory", [menuRead(pressure: pressure)])
            await menuOpen(menu, e)
            let m = menu.memory
            #expect(m?.pressure == pressure && m?.pressureWord == word, "\(pressure)")
            #expect(m?.usage == "9.1 GB of 16 GB used")
            #expect(m?.swap == "Swap: 1 GB")
            #expect(abs((m?.fraction ?? 0) - 9.1 / 16) < 0.001)
            menu.panelDisappeared()
        }
        #expect(MenuBarText.pressure("") == "Unknown")
    }

    @Test func swapIsLeftOutWhenItIsZero() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e)
        e.script("memory", [menuRead(swap: 0)])
        await menuOpen(menu, e)
        #expect(menu.memory?.swap == nil)
        menu.panelDisappeared()
    }

    @Test func withNoScanYetTheDiskAndTheScanLineSaySo() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e)
        #expect(menu.disk == MenuDiskLine(headline: "Free space shows after a scan.", detail: nil, known: false))
        #expect(menu.scan == MenuScanLine(title: "No scan yet", detail: "Full Scan looks at the whole Mac.", old: false))
        #expect(menu.canFullScan)
    }

    @Test func aFreshOverviewShowsWhatItFoundAndTheFreeSpace() async throws {
        let e = ScriptedEngine()
        let (app, menu) = try await menuScanned(e)
        #expect(app.overview?.state == .summary)
        let s = try #require(menu.scan)
        #expect(s.title.hasSuffix("can be cleaned") && !s.old)
        #expect(s.detail == "Just now")
        let d = menu.disk
        #expect(d.known && d.headline.hasSuffix("free"))
        #expect(d.detail?.hasSuffix("As of the last scan.") == true)
    }

    @Test func anOldOverviewResultSaysItIsOld() async throws {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let (_, menu) = try await menuScanned(e, clock: clock)
        clock.advance(10 * 60)
        #expect(menu.scan?.old == false && menu.scan?.detail == "10 minutes ago")
        clock.advance(6 * 60)
        let s = try #require(menu.scan)
        #expect(s.old)
        #expect(s.detail == "16 minutes ago. This scan is old. Scan again for current figures.")
        clock.advance(3 * 3600)
        #expect(menu.scan?.detail?.hasPrefix("3 hours ago.") == true)
    }

    @Test func aScanThatIsRunningIsSaid() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let (app, menu) = await menuSetup(e)
        let t = Task { await app.overview?.scan() }
        await waitUntil("the scan to run") { if case .scanning = app.overview?.state { true } else { false } }
        #expect(menu.scan?.title == "A scan is running")
        e.finishHeld()
        await t.value
    }

    @Test func aHelperWithoutTheOverviewLeavesTheScanLineOut() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e, caps: ["memory"])
        #expect(menu.scan == nil && !menu.canFullScan && menu.hasMemory)
    }

    @Test func aHelperWithoutMemoryLeavesTheMemoryRowOutAndReadsNothing() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e, caps: ["overview"])
        #expect(!menu.hasMemory)
        menu.panelAppeared()
        await menu.refresh()
        #expect(e.requests.filter { $0.type == "memory" }.isEmpty)
        menu.panelDisappeared()
    }

    // MARK: Reading only while the panel is open

    @Test func theHelperIsAskedOnlyWhileThePanelIsOpen() async {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let (_, menu) = await menuSetup(e, clock: clock)
        func reads() -> Int { e.requests.filter { $0.type == "memory" }.count }
        #expect(reads() == 0)
        clock.advance(60)
        await menu.refresh()
        #expect(reads() == 0, "a shut panel reads nothing")
        menu.panelAppeared()
        await waitUntil("the first reading") { reads() == 1 && clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the second reading") { reads() == 2 && clock.sleepers == 1 }
        menu.panelDisappeared()
        clock.advance(10)
        await menu.refresh()
        try? await Task.sleep(for: .milliseconds(50))
        #expect(reads() == 2, "no reading after the panel closed")
    }

    // MARK: Free Up

    @Test func freeUpSendsTheOneFreeRequestAndShowsBeforeAndAfterForTenSeconds() async {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let (_, menu) = await menuSetup(e, clock: clock)
        e.script("free", [menuFreeDone("done")])
        #expect(menu.free == .available && menu.canFreeUp)
        let base = e.requests.count
        await menu.freeUp()
        #expect(Array(e.requests.dropFirst(base)) == [.free])
        #expect(menu.free == .done("Free memory: 1 GB before, 2 GB after."))
        clock.advance(9)
        #expect(menu.free == .done("Free memory: 1 GB before, 2 GB after."))
        clock.advance(2)
        #expect(menu.free == .available)
        #expect(MenuBarText.temporary == "The effect is temporary.")
    }

    @Test func freeUpAsksNothingFirstJustLikeTheMemoryScreen() async {
        let e = ScriptedEngine()
        let (app, menu) = await menuSetup(e)
        e.script("free", [menuFreeDone("done")])
        await menu.freeUp()
        // The Memory screen's model took the call, and it has no question.
        #expect(app.memory?.dialog == nil && app.memory?.freeOutcome?.kind == .done)
    }

    @Test func withoutTheHelperFreeUpSaysSoAndNothingIsEmptied() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e)
        e.script("free", [menuFreeDone("refused", reason: "needs-root", detail: "needs root")])
        await menu.freeUp()
        #expect(menu.free == .needsHelper)
        #expect(MenuBarText.needsHelper == "Freeing memory needs Preen's helper.")
        #expect(MenuBarText.setUpHelper == "Set Up Helper")
        // The line stays until the panel opens again.
        menu.panelAppeared()
        #expect(menu.free == .available)
        menu.panelDisappeared()
    }

    @Test func aFailedFreeUpSaysItWasNotEmptied() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e)
        e.script("free", [menuFreeDone("failed", reason: "exit-status", detail: "purge ended with status 1")])
        await menu.freeUp()
        guard case .failed(let text) = menu.free else { Issue.record("not failed: \(menu.free)"); return }
        #expect(text.hasPrefix("The file cache was not emptied"))
    }

    @Test func freeUpWaitsWhileAScanRunsAndSendsNothing() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let (app, menu) = await menuSetup(e)
        let t = Task { await app.overview?.scan() }
        await waitUntil("the scan to run") { if case .scanning = app.overview?.state { true } else { false } }
        // The screen says it scans before the request is sent, so wait for the request too.
        await waitUntil("the scan to be asked") { e.requests.contains(.overviewScan(skip: [])) }
        #expect(menu.free == .waiting(MenuBarText.waits) && !menu.canFreeUp)
        let base = e.requests.count
        await menu.freeUp()
        #expect(e.requests.count == base)
        e.finishHeld()
        await t.value
        #expect(menu.free == .available)
    }

    @Test func freeUpDoesNothingWhenTheHelperIsStopped() async {
        let e = ScriptedEngine()
        let (_, menu) = await menuSetup(e)
        e.exitEngine(EngineExit(status: 1))
        await waitUntil("the panel to notice") { menu.engine != .ready }
        let base = e.requests.count
        await menu.freeUp()
        #expect(e.requests.count == base)
    }

    // MARK: Opening the window

    @Test func buttonsChooseTheScreenTheWindowWillShow() async {
        let e = ScriptedEngine()
        let (app, menu) = await menuSetup(e)
        menu.choose(.memory)
        #expect(app.selectedModuleID == AppModel.memoryID)
        menu.choose(.overview)
        #expect(app.selectedModuleID == AppModel.overviewID)
        menu.choose(.cleanup)
        #expect(app.selectedModuleID == "cleanup")
        menu.choose(.memory)
        menu.choose(.settings)
        #expect(app.selectedModuleID == AppModel.memoryID, "Settings changes no screen")
    }

    @Test func aScanningWindowStillSwitchesScreens() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let (app, menu) = await menuSetup(e)
        let t = Task { await app.overview?.scan() }
        await waitUntil("the scan to run") { if case .scanning = app.overview?.state { true } else { false } }
        // A scan never blocks a switch; it goes on behind the other screen.
        menu.choose(.memory)
        #expect(app.selectedModuleID == AppModel.memoryID)
        e.finishHeld()
        await t.value
    }

    @Test func fullScanShowsTheOverviewAndScansOnce() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        let (app, menu) = await menuSetup(e)
        menu.choose(.memory)
        let base = e.requests.count
        await menu.fullScan()
        #expect(app.selectedModuleID == AppModel.overviewID)
        #expect(Array(e.requests.dropFirst(base)) == [.overviewScan(skip: [])])
        #expect(app.overview?.state == .summary)
    }

    @Test func fullScanWhileAScanRunsOnlyShowsTheOverview() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let (app, menu) = await menuSetup(e)
        let t = Task { await app.overview?.scan() }
        await waitUntil("the scan to run") { if case .scanning = app.overview?.state { true } else { false } }
        // The screen says it scans before the request is sent, so wait for the request too.
        await waitUntil("the scan to be asked") { e.requests.contains(.overviewScan(skip: [])) }
        let base = e.requests.count
        await menu.fullScan()
        #expect(e.requests.count == base)
        e.finishHeld()
        await t.value
    }

    // MARK: The scheduled size check

    @Test func sizeCheckPutOffWhileWindowOpen() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let (_, menu) = await menuSetup(e)
        let base = e.requests.count
        #expect(await menu.scheduledSizeCheck(windowOpen: true) == false)
        #expect(e.requests.count == base)
    }

    @Test func sizeCheckPutOffWhileBusy() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let (app, menu) = await menuSetup(e)
        let t = Task { await app.overview?.scan() }
        await waitUntil("the scan to run") { if case .scanning = app.overview?.state { true } else { false } }
        // The screen says it scans before the request is sent, so wait for the request too.
        await waitUntil("the scan to be asked") { e.requests.contains(.overviewScan(skip: [])) }
        let base = e.requests.count
        #expect(await menu.scheduledSizeCheck(windowOpen: false) == false)
        #expect(e.requests.count == base)
        e.finishHeld()
        await t.value
    }

    @Test func sizeCheckScansTheOverview() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        let (app, menu) = await menuSetup(e)
        menu.choose(.memory)
        let before = app.selectedModuleID
        let base = e.requests.count
        #expect(await menu.scheduledSizeCheck(windowOpen: false) == true)
        let sent = Array(e.requests.dropFirst(base))
        #expect(sent == [.overviewScan(skip: [])])
        #expect(!sent.map(\.type).contains("plan"))
        #expect(app.overview?.state == .summary)
        #expect(app.selectedModuleID == before)
    }

    @Test func sizeCheckKeepsTheTicksOfThePerson() async throws {
        let e = ScriptedEngine()
        e.script("scan", try ovRecording("scan").steps("2"))
        let (app, menu) = await menuSetup(e)
        let o = try #require(app.overview)
        await o.scan()
        // A summary the person did not touch is scanned again.
        var base = e.requests.count
        #expect(await menu.scheduledSizeCheck(windowOpen: false))
        #expect(e.requests.count == base + 1)
        o.toggleReady()
        #expect(o.selection.changedByPerson)
        let ticks = o.selection.selected
        base = e.requests.count
        #expect(await menu.scheduledSizeCheck(windowOpen: false) == false)
        #expect(e.requests.count == base && o.selection.selected == ticks && o.selection.changedByPerson)
        #expect(o.state == .summary)
    }

    // MARK: Preen can free

    private func canFreeNow() -> Date { Date(timeIntervalSince1970: 1_800_000_000) }

    @Test func preenCanFreeIsNilWithoutACheck() {
        #expect(MenuBarText.preenCanFree(bytes: nil, checkedAt: canFreeNow(), now: canFreeNow()) == nil)
        #expect(MenuBarText.preenCanFree(bytes: 5_000_000_000, checkedAt: nil, now: canFreeNow()) == nil)
    }

    @Test func preenCanFreeIsNilUnderOneHundredMegabytes() {
        let t = canFreeNow()
        #expect(MenuBarText.preenCanFree(bytes: 100_000_000 - 1, checkedAt: t, now: t) == nil)
        #expect(MenuBarText.preenCanFree(bytes: 100_000_000, checkedAt: t, now: t) != nil)
    }

    @Test func preenCanFreeIsNilAfterEightDays() {
        let t = canFreeNow()
        #expect(MenuBarText.preenCanFree(bytes: 5_000_000_000, checkedAt: t, now: t.addingTimeInterval(8 * 86400 + 1)) == nil)
        #expect(MenuBarText.preenCanFree(bytes: 5_000_000_000, checkedAt: t, now: t.addingTimeInterval(8 * 86400)) != nil)
    }

    @Test func preenCanFreeNamesTheSize() {
        let t = canFreeNow()
        #expect(MenuBarText.preenCanFree(bytes: 5_000_000_000, checkedAt: t, now: t) == "Preen can free \(SizeText.format(5_000_000_000))")
    }

    @Test func sizeCheckStoresItsResult() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        let store = MemoryPreferenceStore()
        let clock = MemoryClock()
        let (app, menu) = await menuSetup(e, clock: clock, prefs: Preferences(store: store))
        #expect(store.string(forKey: Preferences.sizeCheckBytesKey) == nil)
        #expect(await menu.scheduledSizeCheck(windowOpen: false))
        let size = try #require(app.overview?.summary?.storage.ready.size)
        #expect(store.string(forKey: Preferences.sizeCheckBytesKey) == String(size))
        #expect(store.string(forKey: Preferences.sizeCheckAtKey) != nil)
        #expect(app.preferences.sizeCheck?.bytes == size)
        // A new run of the app reads it back.
        #expect(Preferences(store: store).sizeCheck?.bytes == size)
    }

    @Test func aFailedSizeCheckScanStoresNothing() async throws {
        let e = ScriptedEngine()
        e.script("scan", [.event(.error(ErrorEvent(code: "scan-failed", message: "no")))])
        let store = MemoryPreferenceStore()
        let (app, menu) = await menuSetup(e, prefs: Preferences(store: store))
        #expect(await menu.scheduledSizeCheck(windowOpen: false) == false)
        #expect(store.string(forKey: Preferences.sizeCheckBytesKey) == nil)
        #expect(store.string(forKey: Preferences.sizeCheckAtKey) == nil)
        #expect(app.preferences.sizeCheck == nil && menu.preenCanFreeLine == nil)
    }

    @Test func aPartScanStoresTheWholeTotal() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        let clock = MemoryClock()
        let (app, _) = await menuSetup(e, caps: ["memory", "overview", overviewOnlyCapability], clock: clock)
        let o = try #require(app.overview)
        await o.scan()
        let whole = try #require(o.summary?.storage.ready.size)
        #expect(o.supportsPartScan)
        app.preferences.clearSizeCheck()
        // The answer of the part scan is the whole Overview's result under a new session.
        var answer: [Step] = []
        for ev in rec.events["2"] ?? [] {
            if case .scanDone(var d) = ev { d.session = "feedfeedfeedfeed"; answer.append(.event(.scanDone(d))) } else { answer.append(.event(ev)) }
        }
        e.script("scan", answer)
        clock.advance(60)
        let first = try #require(o.startSteps.first { $0.id != AppModel.memoryID }).id
        await o.scanPart([first])
        #expect(e.requests.contains { if case .overviewScanPart = $0 { true } else { false } })
        #expect(o.partNotChecked.isEmpty)
        #expect(app.preferences.sizeCheck?.bytes == whole)
        #expect(app.preferences.sizeCheck?.at == clock.date)
    }

    @Test func sizeCheckMakesNoPlan() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        let (app, menu) = await menuSetup(e)
        let base = e.requests.count
        #expect(await menu.scheduledSizeCheck(windowOpen: false))
        let sent = Array(e.requests.dropFirst(base))
        #expect(sent == [.overviewScan(skip: [])])
        #expect(!sent.map(\.type).contains("execute") && !sent.map(\.type).contains("plan"))
        #expect(app.overview?.state == .summary)
    }

    @Test func sizeCheckWaitsWhileAsleepAndRunsOnceOnWake() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: ["memory", "overview"]))
        e.script("memory", [menuRead()])
        let clock = MemoryClock()
        let system = FixedSystemState(false)
        let app = AppModel(client: e, now: { clock.date }, memoryTicker: clock, preferences: Preferences(store: MemoryPreferenceStore()))
        let menu = MenuBarModel(app: app, client: e, ticker: clock, now: { clock.date }, system: system)
        menuKeep.append(app); menuKeep.append(menu)
        await app.start()
        let schedules = ScanScheduler(store: MemoryPreferenceStore(), ticker: clock, now: { clock.date })
        var s = ScanSchedules(); s.cleanupSize = ScheduleSetting(.daily, hour: 0, minute: 0)
        schedules.schedules = s
        var runs = 0
        schedules.setRunner(.cleanupSize) {
            let ran = await menu.scheduledSizeCheck(windowOpen: false)
            if ran { runs += 1 }
            return ran
        }
        // Past the slot, asleep: put off, again and again.
        clock.advance(2 * 86400)
        await schedules.check()
        await schedules.check()
        #expect(runs == 0 && schedules.lastRuns[.cleanupSize] == nil)
        // Awake: it runs once, and the next check finds nothing due.
        system.set(true)
        await schedules.check()
        await schedules.check()
        #expect(runs == 1)
    }

    @Test func aCleanClearsTheSizeCheckResult() async throws {
        let e = ScriptedEngine()
        let store = MemoryPreferenceStore()
        let clock = MemoryClock()
        let (app, menu) = await menuSetup(e, clock: clock, prefs: Preferences(store: store))
        app.preferences.storeSizeCheck(bytes: 5_000_000_000, at: clock.date)
        #expect(menu.preenCanFreeLine != nil)
        // A real clean on the Overview reaches its Done page, or a module's own real clean removes something.
        app.overview?.onCleanDone?()
        #expect(app.preferences.sizeCheck == nil && menu.preenCanFreeLine == nil)
        #expect(store.string(forKey: Preferences.sizeCheckBytesKey) == nil && store.string(forKey: Preferences.sizeCheckAtKey) == nil)
        app.preferences.storeSizeCheck(bytes: 5_000_000_000, at: clock.date)
        app.modules.first?.onCleaned?("cleanup")
        #expect(app.preferences.sizeCheck == nil)
    }

    @Test func preenCanFreeLineOpensCleanup() async {
        let e = ScriptedEngine()
        let clock = MemoryClock()
        let (app, menu) = await menuSetup(e, clock: clock)
        app.preferences.storeSizeCheck(bytes: 5_000_000_000, at: clock.date)
        #expect(menu.preenCanFreeLine == "Preen can free \(SizeText.format(5_000_000_000))")
        menu.choose(.memory)
        menu.openPreenCanFree()
        #expect(app.selectedModuleID == "cleanup")
    }

    // MARK: What the panel can send

    @Test func theOnlyRequestsThePanelCanSendAreReadingsFreeUpAndTheScan() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        e.script("free", [menuFreeDone("done")])
        let clock = MemoryClock()
        let (app, menu) = await menuSetup(e, clock: clock)
        let base = e.requests.count
        menu.panelAppeared()
        await waitUntil("a reading") { menu.memory != nil }
        for t in [MenuTarget.overview, .memory, .cleanup, .settings] { menu.choose(t) }
        await menu.fullScan()
        #expect(app.overview?.state == .summary)
        await menu.freeUp()
        e.exitEngine(EngineExit(status: 1))
        await waitUntil("the stop") { menu.engine != .ready }
        await menu.freeUp()
        menu.panelDisappeared()
        let sent = e.requests.dropFirst(base).map(\.type)
        let allowed: Set<String> = ["memory", "free", "scan"]
        #expect(Set(sent).isSubset(of: allowed), "sent \(sent)")
        for banned in ["plan", "execute", "quit", "quit_decision", "startup_change", "permissions_reset", "ignore", "roots"] {
            #expect(!sent.contains(banned), Comment(rawValue: banned))
        }
        #expect(sent.filter { $0 == "free" }.count == 1)
        #expect(sent.filter { $0 == "scan" }.count == 1)
    }

    // MARK: The setting and the window rule

    @Test func theMenuBarItemIsOnByDefaultAndTheChoiceIsRemembered() {
        let store = MemoryPreferenceStore()
        let p = Preferences(store: store)
        #expect(p.showInMenuBar)
        p.showInMenuBar = false
        #expect(store.bool(forKey: Preferences.menuBarHiddenKey))
        #expect(!Preferences(store: store).showInMenuBar, "a new start finds it off")
        p.showInMenuBar = true
        #expect(!store.bool(forKey: Preferences.menuBarHiddenKey))
        #expect(Preferences(store: store).showInMenuBar)
        #expect(Preferences().showInMenuBar)
    }

    @Test func theModelFollowsTheSetting() async {
        let e = ScriptedEngine()
        let prefs = Preferences(store: MemoryPreferenceStore())
        let (_, menu) = await menuSetup(e, prefs: prefs)
        #expect(menu.shown)
        prefs.showInMenuBar = false
        #expect(!menu.shown)
    }

    @Test func closingTheLastWindowKeepsPreenRunningOnlyWithTheMenuBarItem() async {
        let e = ScriptedEngine()
        let prefs = Preferences(store: MemoryPreferenceStore())
        let (app, _) = await menuSetup(e, prefs: prefs)
        #expect(!app.quitsWhenWindowCloses, "the item is on")
        prefs.showInMenuBar = false
        #expect(app.quitsWhenWindowCloses && app.closingLastWindowQuits, "off: as before")
        prefs.showInMenuBar = true
        app.beginQuit()
        #expect(app.quitsWhenWindowCloses, "a quit that was accepted always ends the app")
    }

    @Test func withTheItemOffARealRunStillKeepsTheAppOpenAsBefore() async throws {
        let e = ScriptedEngine()
        let prefs = Preferences(store: MemoryPreferenceStore())
        prefs.showInMenuBar = false
        let (app, _) = await menuSetup(e, caps: ["memory", "maintenance"], prefs: prefs)
        let maintenance = try #require(app.maintenance)
        e.script("maintenance_run", [.hold])
        let run = Task { await maintenance.run(.launchServices) }
        await waitUntil("the task to run") { e.requests.contains { $0.type == "maintenance_run" } }
        #expect(!app.quitsWhenWindowCloses && !app.closingLastWindowQuits)
        e.finishHeld()
        await finish(run)
    }

    @Test func theDockIconGoesOnlyWithNoWindowAndTheItemOn() {
        #expect(ActivationRule.policy(menuBarShown: true, windows: 0) == .accessory)
        #expect(ActivationRule.policy(menuBarShown: true, windows: 1) == .regular)
        #expect(ActivationRule.policy(menuBarShown: false, windows: 0) == .regular)
        #expect(ActivationRule.policy(menuBarShown: false, windows: 2) == .regular)
    }

    @Test func diskLineNamesTheTotalWhenKnown() {
        #expect(MenuBarText.diskFree(38_000_000_000, of: 494_000_000_000) == "38.0 GB free of 494 GB")
    }

    @Test func diskLineWithoutTotalNamesOnlyFree() {
        #expect(MenuBarText.diskFree(38_000_000_000, of: nil) == "38.0 GB free")
        #expect(MenuBarText.diskFree(38_000_000_000, of: 0) == "38.0 GB free")
    }

    @Test func trashLargeClickOpensCleanupOnTheTrashGroup() async {
        let (app, menu) = await menuSetup(ScriptedEngine())
        menu.chooseAlert(.trash)
        #expect(app.selectedModuleID == "cleanup")
        #expect(app.selectedModule?.focusGroup == "trash")
    }

    @Test func firewallStoppedClickOpensTheFirewallScreen() async {
        let (app, menu) = await menuSetup(ScriptedEngine(), caps: ["memory", "overview", "firewall"])
        menu.chooseAlert(.firewall)
        #expect(app.selectedModuleID == AppModel.firewallID)
    }

    @Test func trashReviewOpensCleanupOnTheTrashGroup() async {
        let (app, menu) = await menuSetup(ScriptedEngine())
        menu.choose(.trash)
        #expect(app.selectedModuleID == "cleanup")
        #expect(app.selectedModule?.focusGroup == "trash")
        menu.choose(.cleanup)
        #expect(app.selectedModule?.focusGroup == nil)
    }

    @Test func focusGroupIsClearedOnceUsed() async {
        let (app, _) = await menuSetup(ScriptedEngine())
        let m = app.modules.first { $0.id == "cleanup" }!
        m.focusGroup = "trash"
        #expect(m.focusAnswer(tiled: ["trash"]) == .wait)
        m.focusGroup = nil
        #expect(m.focusAnswer(tiled: ["trash"]) == .none)
    }

    @Test func focusAnswerWithALoadedListScrollsOrClears() async {
        let engine = ScriptedEngine()
        engine.script("scan", [.event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: [],
                                                              groups: [group("trash", title: "Trash", items: 1, size: 10)],
                                                              free: FreeBody(raw: 1, withPurgeable: 2))))])
        let (app, _) = await menuSetup(engine)
        let m = app.modules.first { $0.id == "cleanup" }!
        await m.scan()
        m.focusGroup = "trash"
        #expect(!m.groupRows.isEmpty)
        #expect(m.focusAnswer(tiled: ["trash"]) == .scroll("trash"))
        #expect(m.focusAnswer(tiled: ["other"]) == .clear)
    }

    // MARK: Words

    @Test func theWordsAndFiguresAreThePlainOnes() {
        #expect(MenuBarText.usage(used: menuGiB(11.2), installed: menuGiB(16)) == "11.2 GB of 16 GB used")
        #expect(MenuBarText.usage(used: menuGiB(3), installed: 0) == "3 GB used")
        #expect(MenuBarText.diskFree(48_200_000_000) == "48.2 GB free")
        #expect(MenuBarText.purgeable(raw: 48_200_000_000, withPurgeable: 61_000_000_000) == "macOS can free 12.8 GB more")
        #expect(MenuBarText.purgeable(raw: 5, withPurgeable: nil) == nil)
        #expect(MenuBarText.purgeable(raw: 5, withPurgeable: 5) == nil)
        #expect(MenuBarText.found(2_100_000_000, about: false) == "2.10 GB can be cleaned")
        #expect(MenuBarText.found(2_100_000_000, about: true) == "About 2.10 GB can be cleaned")
        #expect(MenuBarText.ago(30) == "Just now" && MenuBarText.ago(60) == "1 minute ago")
        #expect(MenuBarText.ago(7200) == "2 hours ago" && MenuBarText.ago(86_400 * 2) == "2 days ago")
        let buttons = [MenuBarText.fullScan, MenuBarText.openPreen, MenuBarText.settings, MenuBarText.quit, MenuBarText.freeUp,
                       MenuBarText.freeing, MenuBarText.setUpHelper, MenuBarText.restart]
        #expect(buttons == ["Full Scan", "Open Preen", "Settings", "Quit Preen", "Free Up", "Freeing", "Set Up Helper", "Restart"])
    }
}

// The Disk row, and what a finished Full Scan leaves for "Preen can free".

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MenuBarDiskAndSizeTests {
    private func vitalsStep(free: Int64, purgeable: Int64) -> Step {
        .event(.vitals(VitalsEvent(requestID: "x", disk: VitalsEvent.Disk(total: 500_000_000_000, free: free,
                                                                         freePurgeable: purgeable))))
    }

    @Test func diskRowUsesTheCurrentReadingNotTheScan() async throws {
        let e = ScriptedEngine()
        e.script("vitals", [vitalsStep(free: 38_000_000_000, purgeable: 50_000_000_000)])
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        let (app, menu) = await menuSetup(e, caps: ["memory", "overview", "vitals"])
        await app.overview?.scan()
        menu.panelAppeared()
        await waitUntil("the vitals reading") { menu.vitals != nil }
        menu.panelDisappeared()
        let d = menu.disk
        #expect(d.known)
        #expect(d.headline == MenuBarText.diskFree(38_000_000_000, of: 500_000_000_000))
        #expect(d.detail == "macOS can free \(SizeText.format(12_000_000_000)) more")
        #expect(d.detail?.contains("As of the last scan") == false)
        #expect(d.bar != nil)
    }

    @Test func purgeableLineNeedsAScanOfTheLastDay() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        let clock = MemoryClock()
        let (app, menu) = await menuSetup(e, caps: ["memory", "overview"], clock: clock)
        await app.overview?.scan()
        let o = try #require(app.overview)
        let purgeable = MenuBarText.purgeable(raw: o.free.raw, withPurgeable: o.free.withPurgeable)
        try #require(purgeable != nil, "the recorded scan must carry a purgeable part")
        #expect(menu.disk.detail?.contains(try #require(purgeable)) == true)
        clock.advance(24 * 3600 + 1)
        #expect(menu.disk.detail == MenuBarText.diskAsOf)
    }

    @Test func aFinishedFullScanUpdatesPreenCanFree() async throws {
        let e = ScriptedEngine()
        let rec = try ovRecording("scan")
        e.script("scan", rec.steps("2"))
        let clock = MemoryClock()
        let prefs = Preferences(store: MemoryPreferenceStore())
        prefs.storeSizeCheck(bytes: 111, at: clock.date.addingTimeInterval(-3 * 86400))
        let (app, menu) = await menuSetup(e, clock: clock, prefs: prefs)
        await app.overview?.scan()
        let size = try #require(app.overview?.summary?.storage.ready.size)
        #expect(prefs.sizeCheck?.bytes == size)
        #expect(prefs.sizeCheck?.at == clock.date)
        #expect(menu.preenCanFreeLine == MenuBarText.preenCanFree(bytes: size, checkedAt: clock.date, now: clock.date))
    }

    @Test func aFailedOrStoppedScanKeepsTheOldValue() async {
        for stop in [false, true] {
            let e = ScriptedEngine()
            let clock = MemoryClock()
            let prefs = Preferences(store: MemoryPreferenceStore())
            let old = clock.date.addingTimeInterval(-86400)
            prefs.storeSizeCheck(bytes: 111, at: old)
            if stop {
                e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
                e.onCancel = [scanDone(state: "cancelled")]
            } else {
                e.script("scan", [.fail(.engine(code: "boom", message: "the scan failed"))])
            }
            let (app, _) = await menuSetup(e, clock: clock, prefs: prefs)
            if stop {
                let t: Task<Void, Never> = Task { await app.overview?.scan() }
                await waitUntil("the scan to run") { if case .scanning = app.overview?.state { true } else { false } }
                await app.overview?.cancel()
                await finish(t)
            } else {
                await app.overview?.scan()
            }
            #expect(prefs.sizeCheck?.bytes == 111 && prefs.sizeCheck?.at == old, "stop: \(stop)")
        }
    }
}


@Suite struct CheckWindowTests {
    @Test func theSettingsWindowDoesNotPutOffTheChecks() {
        #expect(!ActivationRule.putsOffChecks(windowIdentifier: "com_apple_SwiftUI_Settings_window"))
        #expect(ActivationRule.putsOffChecks(windowIdentifier: "main"))
        #expect(ActivationRule.putsOffChecks(windowIdentifier: nil))
    }
}
