import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

final class TestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Date()
    var date: Date { lock.withLock { t } }
    func advance(_ s: TimeInterval) { lock.withLock { t = t.addingTimeInterval(s) } }
}

@MainActor
private func waitUntil(_ what: String, _ cond: @MainActor () -> Bool) async throws {
    let end = ContinuousClock.now + .seconds(60)
    while !cond() {
        if ContinuousClock.now > end { throw Failure(what: what) }
        try await Task.sleep(for: .milliseconds(10))
    }
}

private struct Failure: Error, CustomStringConvertible {
    var what: String
    var description: String { "timed out waiting for \(what)" }
}

/// Renders a screen at 1100 wide and 720 high (taller when `tall`, so the whole content shows), scale 1, checks it is not empty and, when
/// PREEN_SCREENS_DIR is set, writes the PNG there.
@MainActor
private func snapshot(_ name: String, _ view: some View, tall: Bool = false) throws {
    let framed: AnyView = tall
        ? AnyView(view.environment(\.staticFullHeight, true).frame(width: 1100).fixedSize(horizontal: false, vertical: true))
        : AnyView(view.frame(width: 1100, height: 720))
    let r = ImageRenderer(content: framed.preferredColorScheme(.dark))
    r.scale = 1
    let cg = try #require(r.cgImage, "no image for \(name)")
    #expect(cg.width == 1100)
    #expect(tall ? cg.height >= 720 : cg.height == 720)
    let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
    #expect(png.count > 10_000, "\(name) looks empty (\(png.count) bytes)")
    if let dir = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !dir.isEmpty {
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }
}

/// The window around one module. The sidebar is a flat colour here, because
/// materials do not render in ImageRenderer.
@MainActor
private func window(_ app: AppModel) -> some View { RootView(app: app, autoStart: false, plainSidebar: true) }

@MainActor
private func ready(_ e: ScreenEngine, clock: TestClock = TestClock()) async -> (AppModel, ModuleModel) {
    let app = AppModel(client: e, now: { clock.date })
    await app.start()
    return (app, app.modules[0])
}

@MainActor
private func scanned(noAccess: Bool = false, clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, ModuleModel) {
    let e = ScreenEngine()
    e.script("scan", Recorded.scanSteps(noAccess: noAccess))
    let (app, m) = await ready(e, clock: clock)
    await m.scan()
    return (e, app, m)
}

@Suite(.serialized) @MainActor
struct ScreenTests {
    @Test func start() async throws {
        let (app, _) = await ready(ScreenEngine())
        try snapshot("01-start", window(app))
    }

    @Test func scanning() async throws {
        let e = ScreenEngine()
        e.script("scan", Array(Recorded.scanSteps().dropLast()) + [.hold])
        let (app, m) = await ready(e)
        let task = Task { await m.scan() }
        try await waitUntil("scanning items") { if case .scanning(let n, _) = m.state { n == Recorded.items.count } else { false } }
        try snapshot("02-scanning", window(app))
        e.finishHeld(); await task.value
    }

    @Test func results() async throws {
        let (_, app, m) = await scanned()
        #expect(m.state == .results)
        try snapshot("03-results", window(app))
    }

    @Test func resultsNoAccess() async throws {
        let (_, app, m) = await scanned(noAccess: true)
        #expect(m.groupRows.contains { $0.state == .noAccess })
        try snapshot("04-results-no-access", window(app))
    }

    @Test func review() async throws {
        let (_, app, m) = await scanned()
        m.openReview(group: "caches")
        try snapshot("05-review", window(app))
    }

    @Test func confirm() async throws {
        let (_, app, m) = await scanned()
        let big = try #require(m.items.first { $0.risk == "never-auto" })
        m.toggle(big)
        await m.clean()
        #expect(m.currentConfirmation != nil)
        try snapshot("06-confirm", window(app))
    }

    @Test func confirmReal() async throws {
        let (_, app, m) = await scanned()
        m.dryRun = false
        m.toggle(try #require(m.items.first { $0.risk == "never-auto" }))
        await m.clean()
        #expect(m.currentConfirmation != nil)
        try snapshot("06b-confirm-real", window(app))
    }

    @Test func running() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: ["a1", "a2", "a3", "a4", "l1", "l2", "d1"].map { AcceptedBody(item: $0, action: "delete") })))])
        e.script("execute", [Recorded.result("a1", "deleted", mb: 1_840, dry: false),
                             Recorded.result("a2", "deleted", mb: 620, dry: false),
                             Recorded.result("a3", "deleted", mb: 310, dry: false), .hold])
        let (app, m) = await ready(e)
        await m.scan()
        m.dryRun = false
        let task = Task { await m.clean() }
        try await waitUntil("three results") { if case .running(let d, _, _, _) = m.state { d == 3 } else { false } }
        try snapshot("07-running", window(app))
        e.finishHeld(); await task.value
    }

    private func finished(dry: Bool) async throws -> (AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: ["a1", "a2", "a3", "a4", "l1", "l2", "d1"].map { AcceptedBody(item: $0, action: "delete") },
            rejected: [RejectedBody(item: "a5", reason: "owner-running", detail: "Mail is running")])))])
        var steps: [ScreenEngine.Step] = [
            Recorded.result("a1", "deleted", mb: 1_840, dry: dry),
            Recorded.result("a2", "deleted", mb: 620, dry: dry),
            Recorded.result("a3", "deleted", mb: 310, dry: dry),
            Recorded.result("l1", "trashed", mb: 220, dry: dry),
            Recorded.result("l2", "skipped", reason: "Changed since the scan", dry: dry),
            Recorded.result("d1", "failed", reason: "Permission denied", dry: dry),
        ]
        steps.append(.event(.runDone(RunDoneEvent(requestID: "x",
            summary: SummaryBody(deleted: 3, trashed: 1, skipped: 1, failed: 1, freedBytes: 2_770_000_000,
                                 trashedBytes: 220_000_000, dryRun: dry),
            freeBefore: FreeBody(raw: 48_200_000_000),
            freeAfter: dry ? nil : FreeBody(raw: 50_970_000_000)))))
        e.script("execute", steps)
        let (app, m) = await ready(e)
        await m.scan()
        m.dryRun = dry
        await m.clean()
        return (app, m)
    }

    @Test func doneDryRun() async throws {
        let (app, m) = try await finished(dry: true)
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        try snapshot("08-done-dry-run", window(app), tall: true)
    }

    @Test func doneReal() async throws {
        let (app, m) = try await finished(dry: false)
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        try snapshot("09-done-real", window(app), tall: true)
    }

    @Test func failed() async throws {
        let e = ScreenEngine()
        e.script("scan", [.event(.error(ErrorEvent(requestID: "x", code: "scan-failed",
                                                    message: "The scan could not read the catalogue.")))])
        e.log = ["preen: serve started", "preen: scan requested for cleanup",
                 "preen: catalogue check failed: rule app-caches has no path"]
        let (app, m) = await ready(e)
        await m.scan()
        guard case .failed(_, let tail) = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(tail.count == 3)
        try snapshot("10-failed", window(app))
    }

    @Test func needsNewScan() async throws {
        let clock = TestClock()
        let (_, app, m) = await scanned(clock: clock)
        clock.advance(16 * 60)
        await m.clean()
        #expect(m.state == .needsNewScan)
        try snapshot("11-needs-new-scan", window(app))
    }

    @Test func launching() throws {
        let app = AppModel(client: ScreenEngine())
        #expect(app.state == .launching)
        try snapshot("12-launching", window(app))
    }

    @Test func launchFailure() throws {
        // Same view the app shows when the engine will not start.
        try snapshot("13-launch-failed", LaunchFailedView(message: "Preen could not start its engine. It exited with status 1.", retry: {})
            .background(Backdrop()))
    }
}
