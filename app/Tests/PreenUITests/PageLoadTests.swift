import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// A clock for `PageLoad` that the test moves by hand. Its sleep returns only once the test opens it.
private final class HandClock: @unchecked Sendable {
    private let lock = NSLock()
    private var date: Date
    private var isOpen: Bool
    private var asked: [TimeInterval] = []
    init(_ date: Date, open: Bool) { self.date = date; isOpen = open }
    func set(_ d: Date) { lock.withLock { date = d } }
    func open() { lock.withLock { isOpen = true } }
    var sleeps: [TimeInterval] { lock.withLock { asked } }
    var pageClock: PageClock {
        PageClock(now: { [self] in lock.withLock { date } }, sleep: { [self] d in
            lock.withLock { asked.append(d) }
            while !lock.withLock({ isOpen }) { try? await Task.sleep(for: .milliseconds(10)) }
        })
    }
}

@MainActor @Observable
private final class Answer { var came = false }

private struct Probe: View {
    let answer: Answer
    var body: some View {
        PageLoad(moduleID: "probe", status: "Reading the probe…", answered: answer.came) { Text("Probe content") }
    }
}

/// How every page opens (design 2026-12-05, sections 2 and 3). Scripted engines only: nothing here reads or
/// removes anything on the Mac that runs the tests.
@Suite(.serialized) @MainActor
struct PageLoadTests {
    private let recorder = FrameRecorder()
    private let t0 = Recorded.now

    private func host(_ view: some View, now: Date? = nil, clock: PageClock = PageClock(),
                      size: NSSize = NSSize(width: 1100, height: 760)) async throws -> NSWindow {
        _ = NSApplication.shared
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, now).environment(\.pageClock, clock)
            .environment(\.frameRecorder, recorder).preferredColorScheme(.dark))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        return w
    }

    private func mark(_ id: String) -> String? { recorder.marks["page-load:\(id)"] }

    private func pageApp(_ e: ScreenEngine, capabilities: [String]) async -> AppModel {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules,
                                   capabilities: capabilities)
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(),
                           preferences: Preferences(store: MemoryPreferenceStore()), home: Recorded.home,
                           ownerCheck: UIOwnerCheck())
        await app.start()
        return app
    }

    private func push(_ e: ScreenEngine, _ step: ScreenEngine.Step) { if case .event(let ev) = step { e.pushHeld(ev) } }

    /// The window as the app shows it: a plain sidebar would make it a still picture, which reads nothing.
    private func rootView(_ app: AppModel) -> some View { RootView(app: app, autoStart: false, plainSidebar: false) }

    // MARK: The wrapper

    @Test func testShowsLoadingUntilFirstAnswer() async throws {
        let clock = HandClock(t0, open: true), answer = Answer()
        let w = try await host(Probe(answer: answer), clock: clock.pageClock); defer { w.close() }
        #expect(mark("probe") == "loading")
        clock.set(t0.addingTimeInterval(5))
        try await Task.sleep(for: .milliseconds(300))
        #expect(mark("probe") == "loading", "no answer, no content, however long it takes")
        answer.came = true
        try await waitUntil("the content") { mark("probe") == "content" }
    }

    @Test func testLoadingShowsAtLeastMinimum() async throws {
        let clock = HandClock(t0, open: false), answer = Answer()
        let w = try await host(Probe(answer: answer), clock: clock.pageClock); defer { w.close() }
        clock.set(t0.addingTimeInterval(0.1))
        answer.came = true
        try await Task.sleep(for: .milliseconds(300))
        #expect(mark("probe") == "loading", "a fast answer waits for the rest of the minimum")
        let asked = try #require(clock.sleeps.first)
        #expect(abs(asked - (PageLoadRule.minimum - 0.1)) < 0.001)
        clock.set(t0.addingTimeInterval(PageLoadRule.minimum))
        clock.open()
        try await waitUntil("the content") { mark("probe") == "content" }
    }

    @Test func testStillPictureSkipsTheWait() async throws {
        let clock = HandClock(t0, open: false), answer = Answer()
        let w = try await host(Probe(answer: answer), now: Recorded.now, clock: clock.pageClock); defer { w.close() }
        #expect(mark("probe") == "loading")
        clock.set(t0.addingTimeInterval(0.1))
        answer.came = true
        try await waitUntil("the content") { mark("probe") == "content" }
        #expect(clock.sleeps.isEmpty, "a fixed clock does not wait")
        #expect(PageLoadRule.showsContent(answered: true, answeredAtOpen: false, openedAt: t0,
                                          now: t0.addingTimeInterval(0.01), still: true))
        #expect(!PageLoadRule.showsContent(answered: false, answeredAtOpen: false, openedAt: t0, now: t0, still: true))
    }

    @Test func testFailedReadEndsInContent() async throws {
        let e = ScreenEngine()
        e.script("memory", [.hold])
        let app = await pageApp(e, capabilities: ["memory"])
        app.selectedModuleID = AppModel.memoryID
        let w = try await host(rootView(app)); defer { w.close() }
        try await waitUntil("the read") { e.requestTypes.contains("memory") }
        #expect(mark(AppModel.memoryID) == "loading")
        e.pushHeld(.error(ErrorEvent(requestID: "x", code: "internal", message: "memory: the list could not be read")))
        e.finishHeld()
        let m = try #require(app.memory)
        try await waitUntil("the content") { mark(AppModel.memoryID) == "content" }
        #expect(m.firstAnswerCame && m.snapshot == nil && m.readFailure != nil, "a failed read is an answer too")
    }

    // MARK: The pages

    @Test func testStartupOpensOnLoading() async throws {
        let e = ScreenEngine()
        e.script("startup", [.hold])
        let app = await pageApp(e, capabilities: ["startup"])
        app.selectedModuleID = AppModel.startupID
        let w = try await host(rootView(app)); defer { w.close() }
        try await waitUntil("the read") { e.requestTypes.contains("startup") }
        #expect(mark(AppModel.startupID) == "loading")
        push(e, Recorded.startupEvent("snap1"))
        e.finishHeld()
        try await waitUntil("the list") { mark(AppModel.startupID) == "content" }
        let m = try #require(app.startup)
        #expect(m.snapshot != nil)
    }

    @Test func testFirewallOpensOnLoading() async throws {
        let e = ScreenEngine()
        e.script("fw_list", [.hold])
        let app = await FirewallScenes.app(e)
        app.selectedModuleID = AppModel.firewallID
        let w = try await host(rootView(app)); defer { w.close() }
        try await waitUntil("the read") { e.requestTypes.contains("fw_list") }
        #expect(mark(AppModel.firewallID) == "loading")
        e.pushHeld(.fwState(FirewallScenes.state()))
        e.finishHeld()
        try await waitUntil("the rules") { mark(AppModel.firewallID) == "content" }
    }

    @Test func testNetworkOpensOnLoading() async throws {
        let e = ScreenEngine()
        e.script("net_snapshot", [.hold])
        let app = await pageApp(e, capabilities: ["network"])
        app.selectedModuleID = AppModel.networkID
        let w = try await host(rootView(app)); defer { w.close() }
        try await waitUntil("the read") { e.requestTypes.contains("net_snapshot") }
        #expect(mark(AppModel.networkID) == "loading")
        e.pushHeld(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: NetworkScenes.rows, geoData: false, notes: [])))
        e.finishHeld()
        try await waitUntil("the connections") { mark(AppModel.networkID) == "content" }
    }

    @Test func testMemoryOpensOnLoading() async throws {
        let e = ScreenEngine()
        e.script("memory", [.hold])
        let app = await pageApp(e, capabilities: ["memory"])
        app.selectedModuleID = AppModel.memoryID
        let w = try await host(rootView(app)); defer { w.close() }
        try await waitUntil("the read") { e.requestTypes.contains("memory") }
        #expect(mark(AppModel.memoryID) == "loading")
        push(e, Recorded.memEvent())
        e.finishHeld()
        try await waitUntil("the figures") { mark(AppModel.memoryID) == "content" }
    }

    @Test func testCodeAndBuildsBlockIsCentred() async throws {
        let app = await pageApp(ScreenEngine(), capabilities: [])
        let size = NSSize(width: 1100, height: 760)
        app.selectedModuleID = "cleanup"
        let w = try await host(rootView(app), now: Recorded.now, size: size); defer { w.close() }
        let junk = try #require(recorder.frames["start-block"])
        recorder.frames = [:]
        app.selectedModuleID = "developer"
        try await waitUntil("the Code and Builds start") { recorder.frames["start-block"] != nil }
        try await Task.sleep(for: .milliseconds(300))
        let code = try #require(recorder.frames["start-block"])
        #expect(abs(code.midY - junk.midY) < 2, "Code and Builds \(code) sits where Junk Files \(junk) sits")
        #expect(abs(code.midY - size.height / 2) < 40, "the block is in the middle of the window")
    }

    // MARK: The Overview

    private static let filesModule = HelloModule(id: "files", title: "Files")

    /// The Overview with Malware and Large Files: the window runs both after the Overview's own scan.
    private func overviewApp(_ e: ScreenEngine) async -> (AppModel, OverviewModel) {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                   modules: Recorded.overviewModules + [Self.filesModule],
                                   capabilities: ["overview", "memory", "startup", "protect"])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(),
                           preferences: Preferences(store: MemoryPreferenceStore()), home: Recorded.home,
                           ownerCheck: UIOwnerCheck())
        await app.start()
        return (app, app.overview!)
    }

    private func scannedOverview() async throws -> (ScreenEngine, AppModel, OverviewModel) {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanSteps())
        e.script("overview_plan", Recorded.ovPlanSteps())
        e.script("protect_scan", Recorded.ovThreatScanSteps())
        e.script("protect_plan", Recorded.ovThreatPlanSteps())
        e.script("scan", Recorded.filesScan(Recorded.filesMix()))
        let (app, m) = await overviewApp(e)
        await m.scan()
        return (e, app, m)
    }

    @Test func testOverviewStartUsesStartView() async throws {
        let (app, m) = await overviewApp(ScreenEngine())
        #expect(m.state == .start)
        let w = try await host(rootView(app), now: Recorded.now); defer { w.close() }
        let block = try #require(recorder.frames["start-block"], "the Overview's start is the shared start")
        let button = try #require(recorder.frames["overview-scan"])
        #expect(block.contains(CGPoint(x: button.midX, y: button.midY)))
        #expect(abs(block.midY - 380) < 40, "the block is in the middle of the window")
    }

    @Test func testOverviewChipsNameMalwareAndLargeFiles() async throws {
        let (app, m) = await overviewApp(ScreenEngine())
        let names = m.startChips.map(\.name)
        #expect(Array(names.suffix(2)) == ["Malware", "Large Files"], "the two last steps run last: \(names)")
        let w = try await host(rootView(app), now: Recorded.now); defer { w.close() }
        let shown = try #require(recorder.marks["overview-chips"])
        #expect(shown == names.joined(separator: "|"))
    }

    @Test func testOverviewLargeFilesNeverInPlan() async throws {
        let (e, _, m) = try await scannedOverview()
        let large = try #require(m.largeFiles)
        let files = Recorded.filesMix()
        #expect(large.phase == .found(count: files.count, bytes: files.reduce(0) { $0 + $1.sizeOnDisk }))
        let ids = Set(files.map(\.id))
        #expect(m.selectedItems.allSatisfy { !ids.contains($0.id) }, "nothing of Large Files is ticked")
        await m.clean()
        let ask = try #require(e.overviewPlanRequests.last)
        #expect(ask.items.allSatisfy { !ids.contains($0) }, "nothing of Large Files is in the Overview's plan")
        #expect(e.filesPlanRequests.isEmpty, "the Overview never asks for a Large Files plan")
    }

    @Test func testOverviewLargeFilesReviewOpensFiles() async throws {
        let (_, app, m) = try await scannedOverview()
        let w = try await host(rootView(app), now: Recorded.now, size: NSSize(width: 1100, height: 1600))
        defer { w.close() }
        try await waitUntil("the card") { recorder.frames["overview-review:large-files"] != nil }
        let f = try #require(recorder.frames["overview-review:large-files"])
        let h = try #require(w.contentView?.bounds.height)
        let p = NSPoint(x: f.midX, y: h - f.midY)
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            let ev = try #require(NSEvent.mouseEvent(with: type, location: p, modifierFlags: [],
                                                     timestamp: ProcessInfo.processInfo.systemUptime,
                                                     windowNumber: w.windowNumber, context: nil, eventNumber: 0,
                                                     clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
            w.sendEvent(ev)
            try await Task.sleep(for: .milliseconds(50))
        }
        try await waitUntil("the Large Files screen") { app.selectedModuleID == AppModel.filesID }
        let files = try #require(app.files)
        #expect(files.state == .list && files.items.count == Recorded.filesMix().count, "it holds the Overview's scan")
        _ = m
    }
}
