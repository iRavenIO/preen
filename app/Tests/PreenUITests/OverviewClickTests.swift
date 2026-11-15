import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Clicks the Overview in a real (off-screen) window, the way a person does: a
/// mouse down and a mouse up at one point, through hit testing. Each point is
/// found from the frame the control reports, never from a guess. The engine is
/// a script, so nothing is scanned or removed on the Mac that runs the tests.
@Suite(.serialized) @MainActor
struct OverviewClickTests {
    private let recorder = FrameRecorder()

    /// The window is tall, so every card of the summary is built.
    private func host<V: View>(_ view: V, size: NSSize = NSSize(width: 1000, height: 1700)) async throws -> NSWindow {
        _ = NSApplication.shared
        let rec = recorder
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        let hv = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, rec).preferredColorScheme(.dark))
        w.contentView = hv
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        return w
    }

    private func frame(_ w: NSWindow, _ name: String) -> NSRect? {
        guard let f = recorder.frames[name], let h = w.contentView?.bounds.height else { return nil }
        return NSRect(x: f.minX, y: h - f.maxY, width: f.width, height: f.height)
    }

    private func click(_ w: NSWindow, at p: NSPoint) async throws {
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            let e = try #require(NSEvent.mouseEvent(with: type, location: p, modifierFlags: [],
                                                    timestamp: ProcessInfo.processInfo.systemUptime,
                                                    windowNumber: w.windowNumber, context: nil, eventNumber: 0,
                                                    clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
            w.sendEvent(e)
            try await Task.sleep(for: .milliseconds(50))
        }
    }

    private func centre(_ r: NSRect) -> NSPoint { NSPoint(x: r.midX, y: r.midY) }

    /// Clicks the middle of a named control, and waits a moment for the screen to answer.
    private func press(_ w: NSWindow, _ name: String) async throws {
        // A control that has only just come on screen needs a moment to report where it is.
        for _ in 0..<40 where frame(w, name) == nil { try await Task.sleep(for: .milliseconds(50)) }
        let f = try #require(frame(w, name), "the control \(name) was not found")
        try await click(w, at: centre(f))
        try await Task.sleep(for: .milliseconds(100))
    }

    private func view(_ app: AppModel, _ m: OverviewModel) -> some View { OverviewView(app: app, model: m) }

    // MARK: Start and scanning

    @Test func scanOnTheStartScreenRunsTheScan() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanSteps())
        let (app, m) = await overviewWindow(e)
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-scan")
        try await waitUntil("the summary") { if case .summary = m.state { true } else { false } }
        #expect(e.requestTypes.filter { $0 == "overview_scan" }.count == 1)
    }

    @Test func skipAndStopWhileScanning() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanningSteps())
        e.onCancel([.scanDone(ScanDoneEvent(requestID: "x", state: "cancelled"))])
        let (app, m) = await overviewWindow(e)
        let t = Task { await m.scan() }
        try await waitUntil("the third step runs") { m.steps.first { $0.id == "virtual-machines" }?.state == .running }
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-skip:virtual-machines")
        #expect(e.skippedSteps == ["virtual-machines"])
        // Only the running step has Skip.
        #expect(frame(w, "overview-skip:ai-models") == nil)
        try await press(w, "overview-stop")
        await t.value
        #expect(e.cancels.count == 1)
        #expect(m.state == .start)
    }

    // MARK: The summary

    @Test func theReadyCardsTickUntickAndTicksAgain() async throws {
        let (_, app, m) = await overviewScanned()
        let w = try await host(view(app, m)); defer { w.close() }
        #expect(m.readyTick == .on && m.selectedCount == 9)
        let f = try #require(frame(w, "overview-tick:ready"), "the tick was not found")
        #expect(f.width >= TickBox.target && f.height >= TickBox.target, "target \(f.size)")
        try await press(w, "overview-tick:ready")
        #expect(m.readyTick == .off && m.selectedCount == 0)
        try await press(w, "overview-tick:ready")
        #expect(m.readyTick == .on && m.selectedCount == 9)
    }

    @Test func aStartupRowsTickSwitchesItAndNeedsNoSecondClick() async throws {
        let (_, app, m) = await overviewScanned()
        let w = try await host(view(app, m)); defer { w.close() }
        #expect(m.tickedRows.map(\.id) == ["r8", "r9"])
        try await press(w, "overview-startup-tick:r8")
        #expect(m.tickedRows.map(\.id) == ["r9"])
        // The row that needs an administrator has no tick, and shows its command.
        #expect(frame(w, "overview-startup-tick:r10") == nil && frame(w, "overview-startup-row:r10") != nil)
        // A click on the blank right-hand part of the row works too: the whole row is the button.
        let row = try #require(frame(w, "overview-startup-row:r9"))
        try await click(w, at: NSPoint(x: row.maxX - 30, y: row.midY))
        try await Task.sleep(for: .milliseconds(100))
        #expect(m.tickedRows.isEmpty)
    }

    @Test func aCardsReviewButtonOpensTheScreenOnTheOverviewsScan() async throws {
        let (_, app, m) = await overviewScanned()
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-review:apps")
        #expect(app.selectedModuleID == "applications")
        #expect(app.selectedModule?.isFromOverview == true)
        #expect(m.state == .summary)
    }

    @Test func aReviewLineOpensItsGroup() async throws {
        let (_, app, m) = await overviewScanned()
        let w = try await host(view(app, m)); defer { w.close() }
        // The first line of "Ready to clean" is a module line.
        try await press(w, "overview-line:ready:0")
        #expect(app.selectedModuleID == "cleanup" && app.selectedModule?.isFromOverview == true)
    }

    @Test func aBusyModuleSaysSoInsteadOfOpening() async throws {
        let (e, app, m) = await overviewScanned()
        // Applications is scanning on its own: it refuses and keeps what it has.
        e.script("scan", [.hold])
        let apps = try #require(app.modules.first { $0.id == "applications" })
        let t = Task { await apps.scan() }
        try await waitUntil("the module scans") { apps.isBusy }
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-review:apps")
        #expect(app.selectedModuleID == AppModel.overviewID)
        #expect(app.overviewNotice != nil)
        e.finishHeld()
        await t.value
    }

    // MARK: The one confirmation

    @Test func theMainButtonRaisesTheConfirmationAndSendsOnlyThePlan() async throws {
        let (e, app, m) = await overviewScanned()
        let before = e.requestTypes
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-main")
        try await waitUntil("the confirmation") { if case .confirm = m.state { true } else { false } }
        #expect(e.requestTypes == before + ["overview_plan"])
        let ask = try #require(e.overviewPlanRequests.last)
        #expect(ask.items.count == 9 && ask.startup?.rows == ["r8", "r9"] && ask.startup?.count == 2)
    }

    @Test func cancelInTheConfirmationSendsNothing() async throws {
        let (e, app, m) = await overviewScanned()
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-main")
        try await waitUntil("the confirmation") { if case .confirm = m.state { true } else { false } }
        let sent = e.requestTypes
        try await Task.sleep(for: .milliseconds(700))
        try await press(w, "confirm-cancel")
        #expect(m.state == .summary)
        #expect(e.requestTypes == sent)
        #expect(e.overviewExecuteRequests.isEmpty)
    }

    @Test func theConfirmButtonDoesNothingUntilItIsArmedThenSendsOneExecute() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock)
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-main")
        try await waitUntil("the confirmation") { if case .confirm = m.state { true } else { false } }
        // Not armed yet: the clock has not moved.
        try await press(w, "confirm-go")
        if case .confirm = m.state {} else { Issue.record("the unarmed button answered: \(m.state)") }
        #expect(e.overviewExecuteRequests.isEmpty)
        clock.advance(1)
        try await Task.sleep(for: .milliseconds(800))
        try await press(w, "confirm-go")
        try await waitUntil("the report") { if case .done = m.state { true } else { false } }
        #expect(e.requestTypes.filter { $0 == "overview_plan" }.count == 1)
        #expect(e.requestTypes.filter { $0 == "overview_execute" }.count == 1)
        let run = try #require(e.overviewExecuteRequests.last)
        #expect(!run.dryRun && run.startupCount == 2)
    }

    @Test func returnInTheConfirmationCancelsAndNeverConfirms() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock)
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-main")
        try await waitUntil("the confirmation") { if case .confirm = m.state { true } else { false } }
        clock.advance(1)
        try await Task.sleep(for: .milliseconds(800))
        let key = try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [],
                                                timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber,
                                                context: nil, characters: "\r", charactersIgnoringModifiers: "\r",
                                                isARepeat: false, keyCode: 36))
        _ = w.performKeyEquivalent(with: key)
        try await Task.sleep(for: .milliseconds(200))
        #expect(e.overviewExecuteRequests.isEmpty, "Return ran the clean")
        if case .done = m.state { Issue.record("Return finished a clean") }
    }

    // MARK: The report

    private func finishedRun() async -> (ScreenEngine, AppModel, OverviewModel) {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock)
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        return (e, app, m)
    }

    @Test func backToSummaryTakesWhatWentOutOfTheFigures() async throws {
        let (_, app, m) = await finishedRun()
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-back-to-summary")
        #expect(m.state == .summary && m.afterCleaning)
        // The two rows that went are out of the figures; the one that needs an administrator stays.
        #expect(m.startupRows.map(\.id) == ["r10"])
    }

    @Test func scanAgainOnTheReportStartsANewScan() async throws {
        let (e, app, m) = await finishedRun()
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-scan-again")
        try await waitUntil("the second summary") { if case .summary = m.state { true } else { false } }
        #expect(e.requestTypes.filter { $0 == "overview_scan" }.count == 2)
        #expect(!m.afterCleaning)
    }

    @Test func theMessageScreenHasOneObviousButton() async throws {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock)
        clock.advance(16 * 60)
        await m.clean()
        #expect(m.state == .needsNewScan(.scanTooOld))
        let w = try await host(view(app, m)); defer { w.close() }
        try await press(w, "overview-message-again")
        try await waitUntil("the new summary") { if case .summary = m.state { true } else { false } }
        #expect(e.requestTypes.filter { $0 == "overview_scan" }.count == 2)
    }

    // MARK: A module opened from the Overview

    @Test func backToOverviewOnAModuleScreenLeadsBack() async throws {
        let (_, app, _) = await overviewScanned()
        #expect(app.openFromOverview(module: "cleanup") == .opened)
        let c = try #require(app.selectedModule)
        let w = try await host(ModuleView(model: c, backToOverview: { app.backToOverview() }), size: NSSize(width: 1000, height: 700))
        defer { w.close() }
        try await press(w, "back-to-overview")
        #expect(app.selectedModuleID == AppModel.overviewID && app.overviewSelected)
        // The module's own Clean button is not there: the Overview's button cleans.
        #expect(frame(w, "main-button") == nil)
    }

    // MARK: The Startup batch

    private func startupScene(_ clock: TestClock = TestClock()) async throws -> (ScreenEngine, StartupModel) {
        let e = ScreenEngine()
        e.script("startup", [Recorded.startupEvent(rows: Recorded.ovStartupRows)])
        e.script("startup_change", [Recorded.startupDone("remove", label: "com.example.sync.agent",
                                                         trashedTo: Recorded.home + "/.Trash/x.plist")])
        let (app, _) = await overviewWindow(e, clock: clock)
        app.selectedModuleID = AppModel.startupID
        let su = try #require(app.startup)
        await su.load()
        su.filter = .broken
        return (e, su)
    }

    @Test func theBatchButtonItsCancelAndItsConfirm() async throws {
        let clock = TestClock()
        let (e, su) = try await startupScene(clock)
        let w = try await host(StartupView(model: su), size: NSSize(width: 1000, height: 900)); defer { w.close() }
        let f = try #require(frame(w, "startup-batch"), "the batch button was not found")
        #expect(f.width > 100)
        try await press(w, "startup-batch")
        #expect(su.batchPending?.rows.count == 2)
        let changesBefore = e.requestTypes.filter { $0 == "startup_change" }.count
        // Cancel closes it and sends nothing.
        try await press(w, "startup-batch-cancel")
        #expect(su.batchPending == nil)
        #expect(e.requestTypes.filter { $0 == "startup_change" }.count == changesBefore)
        // Ask again; the confirm button waits until it is armed.
        try await press(w, "startup-batch")
        try await press(w, "startup-batch-confirm")
        #expect(su.batchPending != nil)
        #expect(e.requestTypes.filter { $0 == "startup_change" }.count == changesBefore)
        clock.advance(1)
        try await Task.sleep(for: .milliseconds(800))
        try await press(w, "startup-batch-confirm")
        try await waitUntil("the batch is over") { su.batchPending == nil && su.activity == .idle && !su.batchOutcomes.isEmpty }
        #expect(e.requestTypes.filter { $0 == "startup_change" }.count == changesBefore + 2)
    }
}
