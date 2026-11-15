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
}
