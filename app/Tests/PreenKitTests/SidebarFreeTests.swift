import Foundation
import Testing
@testable import PreenKit

/// The apps of these tests stay alive for the whole run: a model holds its app only weakly.
@MainActor private var sfKeep: [AppModel] = []

/// An app built from the recorded Overview stream. Its Overview has not scanned yet.
@MainActor
private func sfApp(_ e: ScriptedEngine, _ rec: OvRecording, clock: Clock = Clock()) async throws -> AppModel {
    e.helloResult = .success(try #require(rec.hello))
    ovScript(e, rec)
    let a = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
    await a.start()
    sfKeep.append(a)
    return a
}

private func sfScans(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0.type == "scan" } }

/// Owner's decision of 2026-12-04: the sidebar stays free during a scan, no scan starts by itself, and a tab
/// shows the Overview's result.
@MainActor
@Suite(.timeLimit(.minutes(2))) struct SidebarFreeTests {
    // MARK: A. The sidebar

    @Test func sidebarSwitchesWhileTheOverviewScans() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let o = try #require(a.overview)
        #expect(a.overviewSelected)
        e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
        let t = Task { await o.scan() }
        await waitUntil { o.state == .scanning }
        #expect(a.anyBusy && !a.switchBlocked && a.canSwitchScreen && a.switchBlockedReason == nil)
        #expect(a.screenIsScanning(AppModel.overviewID) && !a.screenIsScanning("cleanup"))
        #expect(a.chooseScreen("cleanup") && a.selectedModuleID == "cleanup")
        // Stop acts on the screen shown: the module has nothing to stop.
        #expect(!a.canStop)
        #expect(a.chooseScreen(AppModel.overviewID) && a.canStop)
        e.onCancel = [scanDone(state: "cancelled")]
        await a.stopCurrent()
        await finish(t)
        #expect(!a.screenIsScanning(AppModel.overviewID))
    }

    @Test func sidebarBlockedWhileACleanRuns() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let clock = Clock()
        let a = try await sfApp(e, rec, clock: clock)
        let o = try #require(a.overview)
        await o.scan()
        await o.clean()
        clock.advance(1)
        o.refreshArming()
        e.script("execute", [.hold])
        let run = Task { await o.confirmPlan() }
        await waitUntil { if case .running = o.state { true } else { false } }
        #expect(a.switchBlocked && !a.canSwitchScreen)
        #expect(a.switchBlockedReason == "A clean is running. Stop it or wait until it ends to switch screens.")
        #expect(!a.chooseScreen("cleanup") && a.overviewSelected)
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await finish(run)
        #expect(!a.switchBlocked && a.chooseScreen("cleanup"))
    }

    @Test func sidebarBlockedWhileAQuestionWaits() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let o = try #require(a.overview)
        await o.scan()
        await o.clean()
        guard case .confirm = o.state else { Issue.record("no confirmation: \(o.state)"); return }
        #expect(a.switchBlocked && !a.canSwitchScreen)
        #expect(a.switchBlockedReason == "A question is waiting. Answer it to switch screens.")
        #expect(!a.chooseScreen("cleanup"))
        o.backFromConfirm()
        #expect(!a.switchBlocked && a.switchBlockedReason == nil)
    }

    @Test func menuBarStillSeesAScanAsBusy() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        e.script("scan", [.hold])
        e.onCancel = [scanDone(state: "cancelled")]
        let t = Task { await m.scan() }
        await waitUntil { if case .scanning = m.state { true } else { false } }
        // The menu bar, the schedules and Free Up read `anyBusy`: a scan still counts there.
        #expect(a.anyBusy && a.canSwitchScreen)
        await m.cancel()
        await finish(t)
        #expect(!a.anyBusy)
    }

    @Test func aScanFinishedWhileHiddenShowsItsResult() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        #expect(a.chooseScreen("cleanup"))
        e.script("scan", [.event(.item(ItemEvent(requestID: "x", item: item("a", size: 100)))), .hold])
        let t = Task { await m.scan() }
        await waitUntil { if case .scanning = m.state { true } else { false } }
        #expect(a.chooseScreen("developer"))
        // The scan ends while another screen is shown.
        e.push(.scanDone(ScanDoneEvent(requestID: "x", session: "own", groups: [group("g1", items: 1, size: 100)])))
        e.finishHeld()
        await finish(t)
        #expect(a.selectedModuleID == "developer")
        #expect(a.chooseScreen("cleanup"))
        #expect(m.state == .results && m.items.map(\.id) == ["a"] && !m.isFromOverview && !m.scanLooksStalled)
    }

    @Test func moduleScanButtonOffWhileTheOverviewScans() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let o = try #require(a.overview)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        #expect(!m.fullScanRuns)
        e.script("scan", [.event(ovStep("cleanup", "running")), .hold])
        let t = Task { await o.scan() }
        await waitUntil { o.state == .scanning }
        #expect(a.chooseScreen("cleanup"))
        #expect(m.fullScanRuns && !a.canScanAgain)
        #expect(OverviewText.fullScanRunning == "The full scan is running. Its result will show here.")
        e.onCancel = [scanDone(state: "cancelled")]
        await o.cancel()
        await finish(t)
        #expect(!m.fullScanRuns && a.canScanAgain)
    }

    @Test func leavingStartupKeepsNothingRunning() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let s = try #require(a.startup)
        #expect(a.chooseScreen(AppModel.startupID))
        e.script("startup", [.hold])
        // The screen's task reads; leaving the screen ends the task, and with it the read.
        let t = Task { await s.screenAppeared() }
        await waitUntil { s.activity == .reading }
        #expect(a.chooseScreen("cleanup"))
        t.cancel()
        s.screenLeft()
        await t.value
        #expect(s.activity == .idle && !s.busy && !s.visible && s.readFailure == nil)
        #expect(e.requests.contains { if case .cancel = $0 { true } else { false } })
    }

    // MARK: B. No scan by itself: see FixNoScanByItselfTests.

    // MARK: C. A tab shows the Overview's result

    @Test func sidebarChoiceAdoptsTheOverviewResult() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let o = try #require(a.overview)
        await o.scan()
        let scans = sfScans(e).count
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        #expect(a.chooseScreen("cleanup"))
        #expect(m.isFromOverview && m.state == .results && m.fromOverviewLine?.hasPrefix("From the Overview scan at ") == true)
        #expect(m.items.map(\.id) == [ovItem(1), ovItem(2), ovItem(4)])
        #expect(a.overviewNotice == nil && sfScans(e).count == scans)
        // Startup takes the Overview's list, and shows it with no read.
        let s = try #require(a.startup)
        #expect(a.chooseScreen(AppModel.startupID))
        #expect(s.snapshot?.id == ovSnapshot && s.fromOverviewAt != nil)
        await s.screenAppeared()
        #expect(!e.requests.contains(.startup))
        // The module's Scan Again scans it alone; the Overview keeps its figures.
        let before = o.items.count
        e.script("scan", scanSteps([item("x")], groups: [group("g1", items: 1, size: 100)]))
        #expect(a.chooseScreen("cleanup"))
        await m.scan()
        #expect(!m.isFromOverview && m.items.map(\.id) == ["x"] && o.items.count == before && o.state == .summary)
    }

    @Test func sidebarChoiceKeepsAModulesOwnResult() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        e.script("scan", scanSteps([item("own")], groups: [group("g1", items: 1, size: 100)]))
        await m.scan()
        #expect(m.state == .results)
        ovScript(e, rec)
        await try #require(a.overview).scan()
        #expect(a.chooseScreen("cleanup"))
        #expect(!m.isFromOverview && m.items.map(\.id) == ["own"])
        // A busy module is left as it is too, and nothing is said on the Overview.
        #expect(a.overviewNotice == nil)
    }

    @Test func startPageAdoptsWhenTheOverviewScanEnds() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        let m = try #require(a.modules.first { $0.id == "cleanup" })
        let dev = try #require(a.modules.first { $0.id == "developer" })
        #expect(a.chooseScreen("cleanup"))
        #expect(m.state == .start && !m.isFromOverview)
        await try #require(a.overview).scan()
        // The screen shown takes it at once; another module waits until it is chosen.
        #expect(m.isFromOverview && m.state == .results)
        #expect(!dev.isFromOverview && dev.state == .start)
    }

    @Test func startupShownTwiceReadsOnce() async throws {
        let rec = try ovRecording("with-rows")
        let e = ScriptedEngine()
        let a = try await sfApp(e, rec)
        await try #require(a.overview).scan()
        let s = try #require(a.startup)
        func reads() -> Int { e.requests.filter { $0 == .startup }.count }
        #expect(a.chooseScreen(AppModel.startupID))
        await s.screenAppeared()
        s.screenLeft()
        #expect(a.chooseScreen("cleanup") && a.chooseScreen(AppModel.startupID))
        await s.screenAppeared()
        #expect(reads() == 0 && s.snapshot?.id == ovSnapshot)
        // Its own Refresh still reads.
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "fresh", rows: [])))])
        await s.load()
        #expect(reads() == 1 && s.snapshot?.id == "fresh" && s.fromOverviewAt == nil)
        // A list of its own is kept on the next choice.
        s.screenLeft()
        #expect(a.chooseScreen("cleanup") && a.chooseScreen(AppModel.startupID))
        #expect(s.snapshot?.id == "fresh")
    }
}
