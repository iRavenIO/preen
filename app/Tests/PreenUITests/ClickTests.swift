import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Clicks real views in a real (off-screen) window, the way a person does: a
/// mouse down and a mouse up at one point, through hit testing. The point is
/// found from the accessibility frame of the element, never from a guess.
/// A plain button hits only where its label draws, so an unticked box (a clear
/// fill and a thin ring) used to take a click only on the ring.
@Suite(.serialized) @MainActor
struct ClickTests {
    private let size = NSSize(width: 1000, height: 700)

    private func host<V: View>(_ view: V, size: NSSize? = nil) async throws -> NSWindow {
        _ = NSApplication.shared
        let s = size ?? self.size
        let rec = recorder
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: s),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        let hv = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: s.width, height: s.height)
            .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, rec).preferredColorScheme(.dark))
        w.contentView = hv
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        return w
    }

    private let recorder = FrameRecorder()

    /// Where a control is, from the recorder, in window coordinates with the
    /// origin at the bottom left. nil when it was not drawn.
    private func frame(_ w: NSWindow, _ name: String) -> NSRect? {
        guard let f = recorder.frames[name], let h = w.contentView?.bounds.height else { return nil }
        return NSRect(x: f.minX, y: h - f.maxY, width: f.width, height: f.height)
    }

    /// A click at `p`, in window coordinates with the origin at the bottom left.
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

    // MARK: Applications list

    private func appsModel() async -> ModuleModel {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                            groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps"),
                                     HelloModuleGroup(id: "leftovers", title: "Leftovers of removed apps")],
                            client: e, now: { Recorded.now }, preferences: uiDevPrefs())
        await m.scan()
        return m
    }

    @Test func aScanOfApplicationsOpensTheListAndBackLeadsToTheTiles() async {
        let m = await appsModel()
        #expect(m.state == .review(group: "installed-apps"))
        m.closeReview()
        #expect(m.state == .results)
    }

    @Test func theCentreOfAnUntickedBoxTicksTheApp() async throws {
        let m = await appsModel()
        let row = try #require(m.appRows.first { m.uninstallTick($0).enabled })
        #expect(m.uninstallTick(row).state == .off)
        let w = try await host(AppsReviewView(model: m)); defer { w.close() }
        let f = try #require(frame(w, "uninstall:\(row.name)"), "the tick was not found")
        #expect(f.width >= TickBox.target && f.height >= TickBox.target, "target \(f.size)")
        try await click(w, at: centre(f))
        #expect(m.uninstallTick(row).state != .off)
        #expect(!m.expandedApps.contains(row.id))
    }

    @Test func aClickOnTheRowBodyOpensAndClosesTheParts() async throws {
        let m = await appsModel()
        let row = try #require(m.appRows.first { m.uninstallTick($0).enabled })
        let w = try await host(AppsReviewView(model: m)); defer { w.close() }
        let chevron = try #require(frame(w, "chevron:\(row.name)"), "the chevron was not found")
        // Blank space of the row, well left of the size, Reset and the chevron.
        let body = NSPoint(x: chevron.minX - 220, y: chevron.midY)
        try await click(w, at: body)
        #expect(m.expandedApps.contains(row.id))
        try await click(w, at: body)
        #expect(!m.expandedApps.contains(row.id))
        // The chevron still works, and a click on it does not toggle twice.
        let c2 = try #require(frame(w, "chevron:\(row.name)"))
        try await click(w, at: centre(c2))
        #expect(m.expandedApps.contains(row.id))
        #expect(m.uninstallTick(row).state == .off)
    }

    @Test func resetKeepsItsOwnClick() async throws {
        let m = await appsModel()
        let row = try #require(m.appRows.first { m.canReset($0) })
        let w = try await host(AppsReviewView(model: m)); defer { w.close() }
        let f = try #require(frame(w, "reset:\(row.name)"))
        try await click(w, at: centre(f))
        #expect(m.isReset(row))
        #expect(!m.expandedApps.contains(row.id))
    }

    // MARK: Group tiles

    private func cleanupModel() async -> ModuleModel {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { Recorded.now }, preferences: uiDevPrefs())
        await m.scan()
        return m
    }

    @Test func cleanupKeepsItsTilesAfterAScan() async {
        let m = await cleanupModel()
        #expect(m.state == .results)
    }

    @Test func aClickOnTheBodyOfATileOpensTheReview() async throws {
        let m = await cleanupModel()
        let row = try #require(m.groupRows.first { $0.state == .ok && $0.tickable })
        let tile = NSSize(width: 320, height: 200)
        let w = try await host(GroupTile(model: m, row: row).frame(width: tile.width), size: tile); defer { w.close() }
        // The right edge, below the tick and above the Review button.
        let body = NSPoint(x: tile.width - 40, y: tile.height / 2 - 20)
        try await click(w, at: body)
        #expect(m.state == .review(group: row.id))
    }

    @Test func theCentreOfAnUntickedTileBoxTicksTheGroupAndDoesNotOpenIt() async throws {
        let m = await cleanupModel()
        let row = try #require(m.groupRows.first { $0.state == .ok && $0.tickable })
        m.toggleGroup(row.id)   // starts ticked by the scan; make it unticked
        let before = m.tick(forGroup: row.id)
        let tile = NSSize(width: 320, height: 200)
        let w = try await host(GroupTile(model: m, row: m.groupRows.first { $0.id == row.id }!).frame(width: tile.width), size: tile)
        defer { w.close() }
        let f = try #require(frame(w, "tile-tick:\(row.id)"), "the tick was not found")
        try await click(w, at: centre(f))
        #expect(m.tick(forGroup: row.id) != before)
        #expect(m.state == .results)
    }

    // MARK: Developer mode off: the main button asks first

    /// A cleanup module with developer mode off, the way the app starts.
    private func realCleanupModel(_ e: ScreenEngine, clock: TestClock) async -> ModuleModel {
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: ["a1", "a2", "a3", "a4", "l1", "l2", "d1"].map { AcceptedBody(item: $0, action: "delete") })))])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x",
            summary: SummaryBody(deleted: 7, freedBytes: 6_234_000_000, dryRun: false))))])
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e,
                            now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
        await m.scan()
        return m
    }

    @Test func theMainButtonOpensTheQuestionAndSendsNothingUntilItIsAnswered() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await realCleanupModel(e, clock: clock)
        #expect(!m.dryRun && !m.showsDryRunSwitch)
        let sentBefore = e.requestTypes
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let main = try #require(frame(w, "main-button"), "the main button was not found")
        try await click(w, at: centre(main))
        try await Task.sleep(for: .milliseconds(100))
        #expect(m.cleanPrompt != nil)
        #expect(e.requestTypes == sentBefore)
        // The button of the question does nothing until it is armed.
        let go = try #require(frame(w, "clean-confirm"), "the button of the question was not found")
        try await click(w, at: centre(go))
        #expect(m.cleanPrompt != nil)
        #expect(e.requestTypes == sentBefore)
        clock.advance(1)
        try await Task.sleep(for: .milliseconds(800))
        let go2 = try #require(frame(w, "clean-confirm"))
        try await click(w, at: centre(go2))
        for _ in 0..<60 { if case .done = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!r.dryRun)
        #expect(e.requestTypes == sentBefore + ["plan", "execute"])
    }

    @Test func cancellingTheQuestionSendsNothing() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await realCleanupModel(e, clock: clock)
        let sentBefore = e.requestTypes
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await click(w, at: centre(try #require(frame(w, "main-button"))))
        try await Task.sleep(for: .milliseconds(100))
        #expect(m.cleanPrompt != nil)
        try await click(w, at: centre(try #require(frame(w, "clean-cancel"))))
        #expect(m.cleanPrompt == nil && m.state == .results)
        #expect(e.requestTypes == sentBefore)
    }

    // MARK: Delete permanently: nothing permanent is sent before the armed answer

    private func permanentModel(_ e: ScreenEngine, clock: TestClock) async -> ModuleModel {
        e.script("scan", Recorded.permScanSteps())
        e.script("plan", [Recorded.permPlanStep()])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x",
            summary: SummaryBody(deleted: 3, trashed: 2, freedBytes: 2_866_000_000, trashedBytes: 1_420_000_000,
                                 deletedPermanently: 3, deletedPermanentlyBytes: 1_026_000_000))))])
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { clock.date },
                            preferences: Preferences(store: MemoryPreferenceStore()), supportsPermanentDelete: true)
        await m.scan()
        return m
    }

    /// A Return key, as the window gets it: first as a key equivalent, then as a key event.
    private func pressReturn(_ w: NSWindow) {
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            guard let e = NSEvent.keyEvent(with: type, location: .zero, modifierFlags: [],
                                           timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber,
                                           context: nil, characters: "\r", charactersIgnoringModifiers: "\r",
                                           isARepeat: false, keyCode: 36) else { continue }
            if type == .keyDown, w.performKeyEquivalent(with: e) { continue }
            w.sendEvent(e)
        }
    }

    @Test func theChoiceIsClickedAndTheButtonReadsDeletePermanently() async throws {
        let e = ScreenEngine()
        let m = await permanentModel(e, clock: TestClock())
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        #expect(m.removal == .trash)
        try await click(w, at: centre(try #require(frame(w, "removal-permanent"), "the choice was not found")))
        #expect(m.removal == .deletePermanently)
        try await click(w, at: centre(try #require(frame(w, "removal-trash"))))
        #expect(m.removal == .trash)
    }

    @Test func returnDoesAnswerADefaultButtonHere() async throws {
        // Control for the next test: the Scan button of the start screen is the default button.
        let e = ScreenEngine()
        e.script("scan", Recorded.permScanSteps())
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { Recorded.now })
        let w = try await host(StartView(model: m)); defer { w.close() }
        pressReturn(w)
        for _ in 0..<40 { if m.state != .start { break }; try await Task.sleep(for: .milliseconds(50)) }
        #expect(m.state != .start)
    }

    @Test func nothingPermanentIsSentBeforeTheArmedConfirmationAndReturnCannotAnswerIt() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await permanentModel(e, clock: clock)
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await click(w, at: centre(try #require(frame(w, "removal-permanent"))))
        #expect(m.choosesPermanent)
        // The main button asks for the plan, with the removal, and shows the confirmation.
        try await click(w, at: centre(try #require(frame(w, "main-button"))))
        for _ in 0..<60 { if case .confirmPermanent = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        guard case .confirmPermanent = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(e.planRemovals == [.deletePermanently])
        #expect(e.executed.isEmpty)
        // Return answers nothing, armed or not.
        pressReturn(w)
        try await Task.sleep(for: .milliseconds(150))
        #expect(e.executed.isEmpty)
        // Clicked before it is armed, the button does nothing.
        try await click(w, at: centre(try #require(frame(w, "permanent-confirm"), "the button was not found")))
        #expect(e.executed.isEmpty)
        clock.advance(1)
        try await Task.sleep(for: .milliseconds(800))
        pressReturn(w)
        try await Task.sleep(for: .milliseconds(150))
        #expect(e.executed.isEmpty, "Return must not answer the confirmation")
        // Clicked once armed, it sends the engine's count.
        try await click(w, at: centre(try #require(frame(w, "permanent-confirm"))))
        for _ in 0..<60 { if case .done = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        #expect(e.executed == [.init(dryRun: false, removal: .deletePermanently, confirmedPermanent: 3)])
        #expect(m.removal == .trash)
    }

    @Test func backFromTheConfirmationSendsNothing() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await permanentModel(e, clock: clock)
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        m.setRemoval(.deletePermanently)
        try await click(w, at: centre(try #require(frame(w, "main-button"))))
        for _ in 0..<60 { if case .confirmPermanent = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        try await click(w, at: centre(try #require(frame(w, "permanent-back"))))
        try await Task.sleep(for: .milliseconds(100))
        #expect(m.state == .results && e.executed.isEmpty)
    }

    @Test func returnCannotAnswerTheApplicationsConfirmationOfAPermanentRun() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                            groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps"),
                                     HelloModuleGroup(id: "leftovers", title: "Leftovers of removed apps")],
                            client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()),
                            supportsPermanentDelete: true)
        await m.scan()
        m.toggleUninstall(try #require(m.appRows.first { $0.id == "k2" }))
        m.setRemoval(.deletePermanently)
        let sel = m.selectedItems
        let acts = sel.map { AcceptedBody(item: $0.id, action: "delete-permanently") }
        let bytes = sel.reduce(Int64(0)) { $0 + $1.sizeOnDisk }
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: acts, removal: "delete-permanently",
            totals: [PlanTotal(action: "delete-permanently", items: acts.count, bytes: bytes)],
            apps: [PlanAppTotal(key: "k2", name: "Old Notes", deleteItems: acts.count, deleteBytes: bytes)])))])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: acts.count, freedBytes: bytes,
            deletedPermanently: acts.count, deletedPermanentlyBytes: bytes))))])
        await m.clean()
        guard case .confirmPlan = m.state else { Issue.record("not confirming: \(m.state)"); return }
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        // Not armed yet: Return and a click do nothing.
        pressReturn(w)
        #expect(e.executed.isEmpty)
        // Armed: the sheet is redrawn once its delay is over.
        clock.advance(1)
        m.refreshArming()
        try await Task.sleep(for: .milliseconds(800))
        #expect(m.canConfirmPlan)
        pressReturn(w)
        try await Task.sleep(for: .milliseconds(150))
        #expect(e.executed.isEmpty, "Return must not answer the confirmation")
        try await click(w, at: centre(try #require(frame(w, "plan-confirm"))))
        for _ in 0..<60 { if case .done = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        #expect(e.executed == [.init(dryRun: false, removal: .deletePermanently, confirmedPermanent: acts.count)])
    }

    // MARK: The Review footer and the result tiles

    @Test func theReviewFooterCleanButtonAsksTheSameQuestionAsTheResultsButton() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await realCleanupModel(e, clock: clock)
        let sentBefore = e.requestTypes
        let group = try #require(m.groupRows.first { $0.state == .ok }).id
        m.openReview(group: group)
        #expect(m.state == .review(group: group))
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let main = try #require(frame(w, "review-clean"), "the Clean button of the Review footer was not found")
        #expect(main.width >= 90 && main.height >= 30, "button \(main.size)")
        // The button is drawn in the footer, below the item list.
        try await click(w, at: centre(main))
        try await Task.sleep(for: .milliseconds(150))
        let fromReview = try #require(m.cleanPrompt, "the Review button did not ask the question")
        #expect(e.requestTypes == sentBefore)
        try await click(w, at: centre(try #require(frame(w, "clean-cancel"))))
        #expect(m.cleanPrompt == nil && m.state == .review(group: group))
        // The same question comes from the Results bar.
        m.closeReview()
        try await Task.sleep(for: .milliseconds(500))
        try await click(w, at: centre(try #require(frame(w, "main-button"))))
        try await Task.sleep(for: .milliseconds(150))
        #expect(m.cleanPrompt == fromReview)
        #expect(e.requestTypes == sentBefore)
    }

    @Test func theReviewFooterBackButtonGoesBackToTheTiles() async throws {
        let m = await cleanupModel()
        let group = try #require(m.groupRows.first { $0.state == .ok }).id
        m.openReview(group: group)
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await click(w, at: centre(try #require(frame(w, "review-back"))))
        try await Task.sleep(for: .milliseconds(100))
        #expect(m.state == .results)
    }

    @Test func aClickOnAResultTileOpensItsReview() async throws {
        let m = await cleanupModel()
        let row = try #require(m.groupRows.first { $0.state == .ok })
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        // The tiles rise in one after another; wait until the last has landed.
        try await Task.sleep(for: .milliseconds(900))
        let tile = try #require(frame(w, "tile:\(row.id)"), "the tile was not found")
        // Right of the title, below the tick: nothing but the tile itself is there.
        try await click(w, at: NSPoint(x: tile.maxX - 30, y: tile.midY))
        #expect(m.state == .review(group: row.id))
    }

    @Test func aGroupWithNothingFoundIsAQuietLineAndNotATile() async throws {
        let m = await cleanupModel()
        let rows = m.groupRows
        let quiet = rows.filter(ResultsView.isQuiet).map(\.id)
        #expect(quiet == ["installers"])
        let tiles = ResultsView.tileRows(rows).map(\.id)
        #expect(!tiles.contains("installers"))
        // Every group is still on the screen: a tile or a place in the quiet line.
        #expect(Set(tiles + quiet) == Set(rows.map(\.id)))
        // The tiles with findings come largest first.
        let sizes = ResultsView.tileRows(rows).filter { $0.state == .ok }.map(\.size)
        #expect(sizes == sizes.sorted(by: >))
    }

    @Test func aGroupThatCannotBeReadKeepsItsTile() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps(noAccess: true))
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { Recorded.now }, preferences: uiDevPrefs())
        await m.scan()
        let tiles = ResultsView.tileRows(m.groupRows)
        #expect(tiles.last?.state == .noAccess)
        #expect(tiles.contains { $0.id == "trash" })
    }
}
