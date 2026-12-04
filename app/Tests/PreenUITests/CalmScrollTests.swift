import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures at the window's smallest size, and checks that no page needs to scroll sideways there. The engine is a
/// script: nothing is read or changed. Pictures go to PREEN_SCREENS_DIR.
private final class Probes: @unchecked Sendable {
    private let lock = NSLock()
    private var items: [(CGFloat, CGFloat)] = []
    func add(_ viewport: CGFloat, _ content: CGFloat) { lock.withLock { items.append((viewport, content)) } }
    var all: [(CGFloat, CGFloat)] { lock.withLock { items } }
}

@MainActor
private func minDrawOnce(_ view: some View) throws -> Data {
    let framed = view.frame(width: Metrics.minWidth, height: Metrics.minHeight)
    let r = ImageRenderer(content: framed.preferredColorScheme(.dark))
    r.scale = 1
    let cg = try #require(r.cgImage, "no image at the smallest size")
    #expect(cg.width == Int(Metrics.minWidth) && cg.height == Int(Metrics.minHeight))
    return try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
}

@MainActor
private func minSnapshot(_ name: String, _ view: some View) async throws {
    var last = try minDrawOnce(view)
    var run = 1
    for _ in 0..<30 where run < 3 {
        try await Task.sleep(for: .milliseconds(20))
        let next = try minDrawOnce(view)
        run = next == last ? run + 1 : 1
        last = next
    }
    #expect(last.count > 10_000, "\(name) looks empty")
    if let dir = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !dir.isEmpty {
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try last.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }
}

/// Hosts a screen in a real (not static) window of the smallest size and returns what every scroll page told about
/// its width: the width it shows in, and the width its content takes.
@MainActor
private func probeWidths(_ app: AppModel) async -> [(CGFloat, CGFloat)] {
    let probes = Probes()
    let root = RootView(app: app, autoStart: false, plainSidebar: false)
        .environment(\.scrollProbe) { v, c in probes.add(v, c) }
    let host = NSHostingView(rootView: root)
    host.frame = NSRect(x: 0, y: 0, width: Metrics.minWidth, height: Metrics.minHeight)
    host.layoutSubtreeIfNeeded()
    for _ in 0..<10 {
        try? await Task.sleep(for: .milliseconds(40))
        host.layoutSubtreeIfNeeded()
    }
    return probes.all
}

private func startupRoot(_ id: String, kind: String = "daemon", label: String, app: String = "", running: String = "yes") -> StartupRowBody {
    StartupRowBody(id: id, kind: kind, scope: "system", label: label, plist: "/Library/LaunchDaemons/\(label).plist",
                   app: app, appName: app.isEmpty ? "" : "Example", program: "/Library/PrivilegedHelperTools/\(label)",
                   starts: ["at load"], enabled: "on", loaded: "yes", running: running, change: "administrator", by: "administrator",
                   signature: "developer-id", signedBy: "Example Ltd", actions: ["disable"],
                   grants: [StartupGrant(from: "program", name: "Full Disk Access"), StartupGrant(from: "app", name: "Accessibility")],
                   grantsState: "ok")
}

@Suite(.serialized) @MainActor
struct CalmScrollTests {
    private func startupScene(rows: Int = 14, outcome: StartupDoneEvent? = nil, clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, StartupModel) {
        let e = ScreenEngine()
        var hello = Recorded.startupHello
        hello.capabilities.append(StartupText.rootCapability)
        e.helloResult = hello
        let list = (1...rows).map { startupRoot("rt\($0)", label: "com.example.tool\($0).helper", app: "com.example.app") }
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "RS1", taken: "2026-11-17T10:00:00Z", rows: list,
                                                         notes: StartupNotes(lines: ["The administrator's rows are not complete."]))))])
        if let outcome { e.script("startup_change", [.event(.startupDone(outcome))]) }
        let app = AppModel(client: e, now: { clock.date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.startupID
        await app.startup!.load()
        return (e, app, app.startup!)
    }

    @Test func theScanThatTakesAWhileIsOneQuietLine() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanningSteps())
        let clock = TestClock()
        let (app, m) = await overviewWindow(e, clock: clock)
        let t = Task { await m.scan() }
        try await waitUntil("the third step runs") {
            m.steps.first { $0.id == "virtual-machines" }?.state == .running && m.scanItems >= 12
        }
        clock.advance(25)
        m.refreshStall()
        #expect(m.scanLooksStalled)
        #expect(OverviewText.stalled == "Still scanning. If macOS asks whether Preen may read a folder, choose Allow.")
        try await snapshot("part8-20-overview-scanning-quiet-line", window(app))
        e.finishHeld()
        await t.value
    }

    @Test func theOverviewSummaryAtTheSmallestSize() async throws {
        let (_, app, m) = await overviewScanned()
        guard case .summary = m.state else { Issue.record("not at the summary: \(m.state)"); return }
        try await minSnapshot("part8-21-overview-summary-min-size", window(app))
    }

    @Test func theStartupScreenAtTheSmallestSize() async throws {
        let (_, app, m) = await startupScene(rows: 6)
        #expect(m.snapshot?.rows.count == 6)
        try await minSnapshot("part8-22-startup-min-size", window(app))
    }

    @Test func thePermissionsListAtTheSmallestSize() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.script("permissions", [.event(.permissions(Recorded.leftoverPermissionsList(.full)))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello,
                                   capabilities: Recorded.uninstallCaps + [permissionsLeftoversCapability])
        let app = AppModel(client: e, now: { TestClock().date }, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        let m = app.selectedModule!
        await m.scan()
        m.openReview(group: "installed-apps")
        m.appFilter = .permissions
        await app.permissions?.refresh()
        try await minSnapshot("part8-23-apps-permissions-min-size", window(app))
    }

    @Test func aPageWithMoreBelowFadesAtItsBottomEdge() async throws {
        let (_, app, _) = await startupScene(rows: 14)
        let view = window(app).environment(\.scrollFadeForce, ScrollFadeForce(top: false, bottom: true))
        try await minSnapshot("part8-24-scroll-fade", view)
    }

    @Test func aFailureIsOneClearLineInPlainWords() async throws {
        let failed = StartupDoneEvent(requestID: "x", action: "disable", state: "failed", reason: "no-answer",
                                      detail: "The change did not end well.", label: "com.example.tool1.helper", kind: "daemon",
                                      scope: "system", by: "administrator", refresh: false)
        let clock = TestClock()
        let (_, app, m) = await startupScene(rows: 4, outcome: failed, clock: clock)
        m.ask(.disable, m.snapshot!.rows[0])
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome?.state == "failed")
        try await snapshot("part8-25-failure-calm", window(app))
    }

    // MARK: The other main screens at the smallest size (looked at, not named in the brief)

    @Test func memoryAtTheSmallestSize() async throws {
        let e = ScreenEngine()
        e.helloResult = Recorded.memoryHello
        e.script("memory", [Recorded.memEvent()])
        let app = AppModel(client: e, now: { TestClock().date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.memoryID
        await app.memory!.fetch()
        try await minSnapshot("part8-26-memory-min-size", window(app))
    }

    @Test func junkFilesResultsAtTheSmallestSize() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let app = AppModel(client: e, now: { TestClock().date }, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        let m = app.modules[0]
        await m.scan()
        try await minSnapshot("part8-27-junk-results-min-size", window(app))
    }

    @Test func theOverviewStartAtTheSmallestSize() async throws {
        let (app, _) = await overviewWindow(ScreenEngine())
        try await minSnapshot("part8-28-overview-start-min-size", window(app))
    }

    @Test func theAppsListAtTheSmallestSize() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello, capabilities: Recorded.uninstallCaps)
        let app = AppModel(client: e, now: { TestClock().date }, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        let m = app.selectedModule!
        await m.scan()
        m.openReview(group: "installed-apps")
        try await minSnapshot("part8-29-apps-list-min-size", window(app))
    }

    @Test func largeFilesAtTheSmallestSize() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.filesScan(Recorded.filesMix()))
        e.helloResult = Recorded.filesHello
        let app = AppModel(client: e, now: { TestClock().date }, preferences: Preferences(store: MemoryPreferenceStore()), home: Recorded.home, ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("files")
        let m = app.files!
        m.chooseFolder("\(Recorded.home)/Movies")
        await m.scan()
        try await minSnapshot("part8-30-large-files-min-size", window(app))
    }

    // MARK: Never sideways

    @Test func noMainScreenNeedsToScrollSideways() async throws {
        var screens: [(String, AppModel)] = []
        let (_, startupApp, _) = await startupScene(rows: 8)
        screens.append(("startup", startupApp))
        let (_, ovApp, ovModel) = await overviewScanned()
        guard case .summary = ovModel.state else { Issue.record("not at the summary"); return }
        screens.append(("overview summary", ovApp))
        let (_, filesApp, _) = await startupScene(rows: 1)
        filesApp.selectedModuleID = AppModel.startupID
        screens.append(("startup, short", filesApp))
        let memoryEngine = ScreenEngine()
        memoryEngine.helloResult = Recorded.memoryHello
        memoryEngine.script("memory", [Recorded.memEvent()])
        let memoryApp = AppModel(client: memoryEngine, now: { TestClock().date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await memoryApp.start()
        memoryApp.selectedModuleID = AppModel.memoryID
        await memoryApp.memory!.fetch()
        screens.append(("memory", memoryApp))
        let junkEngine = ScreenEngine()
        junkEngine.script("scan", Recorded.scanSteps())
        let junkApp = AppModel(client: junkEngine, now: { TestClock().date }, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await junkApp.start()
        await junkApp.modules[0].scan()
        screens.append(("junk results", junkApp))
        let appsEngine = ScreenEngine()
        appsEngine.script("scan", Recorded.appsScan())
        appsEngine.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello, capabilities: Recorded.uninstallCaps)
        let appsApp = AppModel(client: appsEngine, now: { TestClock().date }, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await appsApp.start()
        appsApp.selectedModuleID = "applications"
        let appsModule = appsApp.selectedModule!
        await appsModule.scan()
        appsModule.openReview(group: "installed-apps")
        screens.append(("apps list", appsApp))
        var seen = 0
        for (name, app) in screens {
            let widths = await probeWidths(app)
            seen += widths.count
            for (viewport, content) in widths {
                #expect(content <= viewport + 0.5, "\(name): the content is \(content) wide in a page \(viewport) wide")
            }
        }
        #expect(seen > 0, "the pages told nothing about their width")
    }
}
