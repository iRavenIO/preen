import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

final class TestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Recorded.now
    var date: Date { lock.withLock { t } }
    func advance(_ s: TimeInterval) { lock.withLock { t = t.addingTimeInterval(s) } }
}

@MainActor
func waitUntil(_ what: String, _ cond: @MainActor () -> Bool) async throws {
    // Long, because it is only waited for in full when the thing never comes. All screen tests share the main thread, and in
    // a full run some of them wait more than a minute for their turn.
    let end = ContinuousClock.now + .seconds(240)
    while !cond() {
        if ContinuousClock.now > end { throw Failure(what: what) }
        try await Task.sleep(for: .milliseconds(10))
    }
}

private struct Failure: Error, CustomStringConvertible {
    var what: String
    var description: String { "timed out waiting for \(what)" }
}

@MainActor
private func framed(_ view: some View, tall: Bool) -> AnyView {
    let width = ScreenPictures.width(1100)
    return tall
        ? AnyView(view.environment(\.staticFullHeight, true).environment(\.windowWidth, width).frame(width: width).frame(minHeight: 720).fixedSize(horizontal: false, vertical: true))
        : AnyView(view.frame(width: width, height: 720))
}

/// Renders a screen at 1100 wide and 720 high (taller when `tall`, so the whole content shows), scale 1, checks it is not empty and, when
/// PREEN_SCREENS_DIR is set, writes the PNG there.
@MainActor
func drawOnce(_ name: String, _ view: some View, tall: Bool) throws -> Data {
    let r = ImageRenderer(content: framed(view, tall: tall).preferredColorScheme(.dark))
    r.scale = 1
    let cg = try #require(r.cgImage, "no image for \(name)")
    #expect(cg.width == Int(ScreenPictures.width(1100)))
    #expect(tall ? cg.height >= 720 : cg.height == 720)
    return try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
}

/// SwiftUI loads symbols and fonts lazily, so the first renders of a screen in
/// a process differ by a few bytes. Draw, with a short pause between draws,
/// until three in a row are identical and return that one, so the bytes do not
/// depend on what ran before.
@MainActor
func render(_ name: String, _ view: some View, tall: Bool = false) async throws -> Data {
    var last = try drawOnce(name, view, tall: tall)
    var run = 1
    for _ in 0..<30 {
        try await Task.sleep(for: .milliseconds(20))
        let next = try drawOnce(name, view, tall: tall)
        let same = next == last   // never `#expect(a == b)` on PNG data: a failure would diff the bytes, very slowly
        run = same ? run + 1 : 1
        last = next
        if run >= 3 { return last }
    }
    Issue.record("\(name) never rendered the same three times in a row")
    return last
}

@MainActor
func snapshot(_ name: String, _ view: some View, tall: Bool = false) async throws {
    let png = try await render(name, view, tall: tall)
    #expect(png.count > 10_000, "\(name) looks empty (\(png.count) bytes)")
    try ScreenPictures.keep(name, view: framed(view, tall: tall))
}

/// The window around one module. The sidebar is a flat colour here, because
/// materials do not render in ImageRenderer.
@MainActor
func window(_ app: AppModel) -> some View { RootView(app: app, autoStart: false, staticRender: true).environment(\.renderNow, Recorded.now) }

@MainActor
private func ready(_ e: ScreenEngine, clock: TestClock = TestClock(), developerMode: Bool = true) async -> (AppModel, ModuleModel) {
    let app = AppModel(client: e, now: { clock.date },
                       preferences: developerMode ? uiDevPrefs() : Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
    await app.start()
    return (app, app.modules[0])
}

@MainActor
private func scanned(noAccess: Bool = false, clock: TestClock = TestClock(), developerMode: Bool = true) async -> (ScreenEngine, AppModel, ModuleModel) {
    let e = ScreenEngine()
    e.script("scan", Recorded.scanSteps(noAccess: noAccess))
    let (app, m) = await ready(e, clock: clock, developerMode: developerMode)
    await m.scan()
    return (e, app, m)
}

@Suite(.serialized) @MainActor
struct ScreenTests {
    @Test func start() async throws {
        let (app, _) = await ready(ScreenEngine())
        try await snapshot("01-start", window(app))
    }

    @Test func scanning() async throws {
        let e = ScreenEngine()
        e.script("scan", Array(Recorded.scanSteps().dropLast()) + [.hold])
        let (app, m) = await ready(e)
        let task = Task { await m.scan() }
        try await waitUntil("scanning items") { if case .scanning(let n, _) = m.state { n == Recorded.items.count } else { false } }
        try await snapshot("02-scanning", window(app))
        e.finishHeld(); await task.value
    }

    @Test func scanningWaiting() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        e.script("scan", Array(Recorded.scanSteps().dropLast()) + [.hold])
        let (app, m) = await ready(e, clock: clock)
        let task = Task { await m.scan() }
        try await waitUntil("scanning items") { if case .scanning(let n, _) = m.state { n == Recorded.items.count } else { false } }
        clock.advance(21)
        m.refreshStall()
        #expect(m.scanLooksStalled)
        try await snapshot("02b-scanning-waiting", window(app))
        e.finishHeld(); await task.value
    }

    @Test func scanningRendersAreRepeatable() async throws {
        // The spinner is the time-based part of this screen.
        let e = ScreenEngine()
        e.script("scan", Array(Recorded.scanSteps().dropLast()) + [.hold])
        let (app, m) = await ready(e)
        let task = Task { await m.scan() }
        try await waitUntil("scanning items") { if case .scanning(let n, _) = m.state { n == Recorded.items.count } else { false } }
        let a = try await render("a", window(app)), b = try await render("b", window(app))
        let same = a == b   // not `#expect(a == b)`: a failure would diff the PNG bytes, which is very slow
        #expect(same)
        e.finishHeld(); await task.value
    }

    @Test func reviewRendersAreRepeatable() async throws {
        // Relative dates are the time-based part of this screen.
        let (_, app, m) = await scanned()
        m.openReview(group: "user-caches")
        let a = try await render("a", window(app)), b = try await render("b", window(app))
        let same = a == b   // not `#expect(a == b)`: a failure would diff the PNG bytes, which is very slow
        #expect(same)
    }

    @Test func results() async throws {
        let (_, app, m) = await scanned()
        #expect(m.state == .results)
        try await snapshot("03-results", window(app))
    }

    @Test func resultsNoAccess() async throws {
        let (_, app, m) = await scanned(noAccess: true)
        #expect(m.groupRows.contains { $0.state == .noAccess })
        try await snapshot("04-results-no-access", window(app))
    }

    @Test func review() async throws {
        let (_, app, m) = await scanned()
        m.openReview(group: "user-caches")
        try await snapshot("05-review", window(app))
    }

    @Test func confirm() async throws {
        let clock = TestClock()
        let (_, app, m) = await scanned(clock: clock)
        let big = try #require(m.items.first { $0.risk == "never-auto" })
        m.toggle(big)
        await m.clean()
        #expect(!m.pendingConfirmations.isEmpty)
        clock.advance(1)
        #expect(m.promptIsArmed)
        try await snapshot("06-confirm", window(app))
    }

    // MARK: Developer mode off and on

    @Test func startDeveloperModeOff() async throws {
        let (app, m) = await ready(ScreenEngine(), developerMode: false)
        #expect(!m.showsDryRunSwitch && !m.dryRun)
        try await snapshot("01b-start-developer-off", window(app))
    }

    @Test func resultsDeveloperModeOff() async throws {
        let (_, app, m) = await scanned(developerMode: false)
        #expect(!m.showsDryRunSwitch && !m.dryRun)
        try await snapshot("03b-results-developer-off", window(app))
    }

    @Test func reviewDeveloperModeOff() async throws {
        let (_, app, m) = await scanned(developerMode: false)
        m.openReview(group: "user-caches")
        try await snapshot("05b-review-developer-off", window(app))
    }

    @Test func cleanQuestionDeveloperModeOff() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock, developerMode: false)
        await m.clean()
        let prompt = try #require(m.cleanPrompt)
        #expect(prompt.title == "Clean 6.23 GB?" && prompt.summary == "7 items.")
        #expect(!e.requestTypes.contains("plan") && !e.requestTypes.contains("execute"))
        clock.advance(1)
        try await snapshot("06d-clean-question", window(app))
    }

    @Test func cleanQuestionNotArmed() async throws {
        let (_, app, m) = await scanned(developerMode: false)
        await m.clean()
        #expect(m.cleanPrompt != nil && !m.canConfirmClean)
        try await snapshot("06e-clean-question-not-armed", window(app))
    }

    @Test func confirmNotArmed() async throws {
        let (_, app, m) = await scanned()
        m.toggle(try #require(m.items.first { $0.risk == "never-auto" }))
        await m.clean()
        #expect(!m.pendingConfirmations.isEmpty)
        #expect(!m.promptIsArmed)
        try await snapshot("06c-confirm-not-armed", window(app))
    }

    @Test func confirmReal() async throws {
        let clock = TestClock()
        let (_, app, m) = await scanned(clock: clock)
        m.dryRun = false
        m.toggle(try #require(m.items.first { $0.risk == "never-auto" }))
        await m.clean()
        // A real clean asks once: the whole clean, and the item that asks first with its switch (off).
        #expect(m.cleanPrompt != nil && !m.pendingConfirmations.isEmpty && m.askOn.isEmpty)
        clock.advance(1)
        m.refreshArming()
        try await snapshot("06b-confirm-real", window(app))
    }

    @Test func running() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: ["a1", "a2", "a3", "a4", "l1", "l2", "d1"].map { AcceptedBody(item: $0, action: "delete") })))])
        e.script("execute", [Recorded.result("a1", "deleted", mb: 1_840, dry: false),
                             Recorded.result("a2", "deleted", mb: 620, dry: false),
                             Recorded.result("a3", "deleted", mb: 310, dry: false), .hold])
        let clock = TestClock()
        let (app, m) = await ready(e, clock: clock)
        await m.scan()
        m.dryRun = false
        let task = Task { @MainActor in
            await m.clean()
            clock.advance(1)
            await m.confirmClean()
        }
        try await waitUntil("three results") { if case .running(let d, _, _, _) = m.state { d == 3 } else { false } }
        try await snapshot("07-running", window(app))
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
        let clock = TestClock()
        let (app, m) = await ready(e, clock: clock)
        await m.scan()
        m.dryRun = dry
        await m.clean()
        if !dry {
            clock.advance(1)
            await m.confirmClean()
        }
        return (app, m)
    }

    @Test func doneDryRun() async throws {
        let (app, m) = try await finished(dry: true)
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        try await snapshot("08-done-dry-run", window(app), tall: true)
    }

    @Test func doneReal() async throws {
        let (app, m) = try await finished(dry: false)
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        try await snapshot("09-done-real", window(app), tall: true)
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
        try await snapshot("10-failed", window(app))
    }

    @Test func interruptedDryRun() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: ["a1", "a2", "a3"].map { AcceptedBody(item: $0, action: "delete") })))])
        e.script("execute", [Recorded.result("a1", "deleted", mb: 1_840, dry: true),
                             Recorded.result("a2", "trashed", mb: 620, dry: true)])
        e.log = ["preen: serve started", "preen: dry run of 3 items"]
        let (app, m) = await ready(e)
        await m.scan()
        await m.clean()
        guard case .interrupted(_, _, let outcomes, let dry) = m.state else { Issue.record("not interrupted: \(m.state)"); return }
        #expect(dry && outcomes.count == 2)
        try await snapshot("10b-interrupted-dry-run", window(app))
    }

    @Test func needsNewScan() async throws {
        let clock = TestClock()
        let (_, app, m) = await scanned(clock: clock)
        clock.advance(16 * 60)
        await m.clean()
        #expect(m.state == .needsNewScan)
        try await snapshot("11-needs-new-scan", window(app))
    }

    @Test func launching() async throws {
        let app = AppModel(client: ScreenEngine(), preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        #expect(app.state == .launching)
        try await snapshot("12-launching", window(app))
    }

    @Test func launchFailure() async throws {
        // Same view the app shows when the engine will not start.
        try await snapshot("13-launch-failed", LaunchFailedView(message: "Preen could not start its engine. It exited with status 1.", retry: {}).environment(\.staticRender, true)
            .background(Backdrop()))
    }

    @Test func firstLaunch() async throws {
        let e = ScreenEngine()
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "denied", locations: [
            StatusLocation(id: "trash", title: "Trash", state: "not readable"),
            StatusLocation(id: "mail-downloads", title: "Mail downloads", state: "not readable"),
            StatusLocation(id: "ios-backups", title: "iOS device backups", state: "readable"),
        ])))])
        let (app, _) = await ready(e)
        #expect(app.accessScreen == .firstLaunch(unreadable: ["Trash", "Mail downloads"]))
        try await snapshot("14-first-launch", window(app))
    }

    // MARK: Developer, Virtual Machines and AI Models

    /// The window on one of the three newer modules, with the four-module sidebar.
    private func moduleWindow(_ id: String, _ e: ScreenEngine, clock: TestClock = TestClock()) async -> (AppModel, ModuleModel) {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules)
        let app = AppModel(client: e, now: { clock.date }, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = id
        return (app, app.selectedModule!)
    }

    private func scannedModule(_ id: String, _ steps: [ScreenEngine.Step], clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", steps)
        let (app, m) = await moduleWindow(id, e, clock: clock)
        await m.scan()
        return (e, app, m)
    }

    @Test func developerStart() async throws {
        let e = ScreenEngine()
        e.script("roots", [.event(.roots(RootsEvent(requestID: "x", module: "developer", paths: Recorded.searchFolders)))])
        let (app, m) = await moduleWindow("developer", e)
        await m.loadSearchFolders()
        #expect(m.searchFolders == Recorded.searchFolders)
        try await snapshot("15-developer-start", window(app))
    }

    @Test func developerResults() async throws {
        let (_, app, m) = await scannedModule("developer",
            Recorded.scan(Recorded.developerItems, Recorded.developerGroups, notes: Recorded.developerNotes))
        #expect(m.state == .results)
        let rows = Dictionary(uniqueKeysWithValues: m.groupRows.map { ($0.id, $0) })
        #expect(rows["package-caches"]?.notes == ["The tool go is not installed"])
        #expect(rows["project-build-folders"]?.notes.count == 1)
        try await snapshot("16-developer-results", window(app))
    }

    @Test func reviewSimulators() async throws {
        let (_, app, m) = await scannedModule("developer", Recorded.scan(Recorded.simulatorItems, Recorded.simulatorGroups))
        m.openReview(group: "simulators")
        try await snapshot("17-review-simulators", window(app))
    }

    @Test func reviewModels() async throws {
        let (_, app, m) = await scannedModule("ai-models", Recorded.scan(Recorded.modelItems, Recorded.modelGroups))
        m.openReview(group: "ollama")
        try await snapshot("18-review-models", window(app))
    }

    @Test func confirmCommand() async throws {
        let clock = TestClock()
        let (_, app, m) = await scannedModule("ai-models", Recorded.scan(Recorded.modelItems, Recorded.modelGroups), clock: clock)
        m.dryRun = false
        m.toggle(try #require(m.items.first { $0.id == "o1" }))
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        #expect(m.pendingConfirmations.first?.commandLine == "ollama rm llama3:8b")
        #expect(m.promptIsArmed)
        try await snapshot("19-confirm-command", window(app))
    }

    @Test func vmsResults() async throws {
        let (_, app, m) = await scannedModule("virtual-machines", Recorded.scan(Recorded.vmItems, Recorded.vmGroups))
        #expect(m.state == .results)
        #expect(m.selectedCount == 0)
        try await snapshot("20-vms-results", window(app))
    }

    @Test func simulatorRendersAreRepeatable() async throws {
        let (_, app, m) = await scannedModule("developer", Recorded.scan(Recorded.simulatorItems, Recorded.simulatorGroups))
        m.openReview(group: "simulators")
        let a = try await render("a", window(app)), b = try await render("b", window(app))
        let same = a == b
        #expect(same)
    }
}
