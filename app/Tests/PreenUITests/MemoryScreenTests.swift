import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// A ticker that never fires: the screens drawn here are shown as they are,
/// and nothing refreshes behind a picture.
struct StillTicker: MemoryTicker {
    func sleep(_ duration: Duration) async throws { try await Task.sleep(for: .seconds(100_000)) }
}

/// Made-up memory figures for the pictures, shaped like the engine's recorded
/// stream (core/serve/testdata/memory/read.out.jsonl).
extension Recorded {
    static let memoryHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches.")],
                                        capabilities: ["memory"])

    private static func gib(_ v: Double) -> UInt64 { UInt64(v * 1_073_741_824) }

    static func memStats(pressure: String, free: Double, swap: Double = 1.0, app: Double = 5.4, cached: Double = 4.2) -> MemoryStats {
        MemoryStats(installed: gib(16), app: gib(app), wired: gib(2.3), compressed: gib(1.5), cached: gib(cached), free: gib(free),
                    used: gib(app + 3.8), swapUsed: gib(swap), swapTotal: gib(4), pressure: pressure)
    }

    static func memRow(_ id: String, _ name: String, bundle: String = "", gib g: Double, quittable: Bool = true,
                       why: String = "") -> MemoryRow {
        MemoryRow(id: id, name: name, bundleID: bundle, footprint: gib(g), share: g / 16, quittable: quittable, whyNot: why)
    }

    static let browser = memRow("/Applications/Browser.app", "Browser", bundle: "org.example.browser", gib: 2.4)
    static let heavyBrowser = memRow("/Applications/Browser.app", "Browser", bundle: "org.example.browser", gib: 3.7)
    static let editor = memRow("/Applications/Editor.app", "Editor", bundle: "org.example.editor", gib: 1.1)
    static let notes = memRow("/Applications/Notes.app", "Notes", bundle: "org.example.notes", gib: 0.4)
    static let finder = memRow("/System/Library/CoreServices/Finder.app", "Finder", bundle: "com.apple.finder", gib: 0.2,
                               quittable: false, why: "system")
    static let widget = memRow("/Applications/Weather.app", "Weather", bundle: "org.example.weather", gib: 0.1,
                               quittable: false, why: "unknown")
    static let engineRow = memRow("pid:180", "preen-engine", gib: 0.05, quittable: false, why: "preen")
    static let lone = memRow("pid:140", "lone", gib: 0.03, quittable: false, why: "not-an-app")

    static func memEvent(_ snapshot: String = "snap1", pressure: String = "normal", heavy: Bool = false, unread: Int = 3)
        -> ScreenEngine.Step {
        let stats = heavy ? memStats(pressure: pressure, free: 0.1, swap: 3.2, app: 8.6, cached: 3.2) : memStats(pressure: pressure, free: 0.9)
        return .event(.memory(MemoryEvent(requestID: "x", snapshot: snapshot, taken: "2026-11-14T10:00:00Z", stats: stats,
                                          rows: [heavy ? heavyBrowser : browser, editor, notes, finder, widget, engineRow, lone],
                                          unread: unread)))
    }

    static func quitDone(_ state: String, reason: String = "", detail: String = "", row: MemoryRow = notes,
                         force: Bool = false, figures: Bool = true) -> ScreenEngine.Step {
        .event(.quitDone(QuitDoneEvent(requestID: "x", state: state, reason: reason, detail: detail, name: row.name,
                                       bundleID: row.bundleID, force: force,
                                       before: figures ? memStats(pressure: "warning", free: 0.2) : nil,
                                       after: figures ? memStats(pressure: "normal", free: 0.9) : nil)))
    }

    static func freeDone(_ state: String, reason: String = "", detail: String = "", exit: Int = 0) -> ScreenEngine.Step {
        let figures = state == "done"
        return .event(.freeDone(FreeDoneEvent(requestID: "x", state: state, reason: reason, detail: detail, exit: exit,
                                              before: figures ? memStats(pressure: "normal", free: 0.9) : nil,
                                              after: figures ? memStats(pressure: "normal", free: 2.6) : nil)))
    }
}

/// Pictures of the Memory screen. They are written to the folder named by
/// PREEN_SCREENS_DIR, as the other screen tests do. Nothing here reads the
/// real process list or asks any app to quit: the engine is a script.
@Suite(.serialized) @MainActor
struct MemoryScreenTests {
    private func memoryWindow(_ e: ScreenEngine, clock: TestClock = TestClock(), first: ScreenEngine.Step = Recorded.memEvent())
        async -> (AppModel, MemoryModel) {
        e.helloResult = Recorded.memoryHello
        e.script("memory", [first])
        let app = AppModel(client: e, now: { clock.date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.memoryID
        let m = app.memory!
        await m.fetch()
        return (app, m)
    }

    @Test func theEntryIsInTheSidebarOnlyWhenTheEngineOffersMemory() async throws {
        let (app, m) = await memoryWindow(ScreenEngine())
        #expect(app.hasMemory && app.memorySelected && m.snapshot?.rows.count == 7)
        let plain = AppModel(client: ScreenEngine(), ownerCheck: UIOwnerCheck())
        await plain.start()
        #expect(!plain.hasMemory)
        try await snapshot("60-memory-normal", window(app), tall: true)
    }

    @Test func criticalPressureWithAHeavyRow() async throws {
        let (app, m) = await memoryWindow(ScreenEngine(), first: Recorded.memEvent(pressure: "critical", heavy: true))
        let rows = try #require(m.snapshot?.rows)
        #expect(rows.filter(MemoryText.isHeavy).map(\.name) == ["Browser"])
        #expect(m.snapshot?.stats.pressure == "critical")
        try await snapshot("61-memory-critical-heavy-row", window(app), tall: true)
    }

    @Test func theQuitConfirmation() async throws {
        let clock = TestClock()
        let (app, m) = await memoryWindow(ScreenEngine(), clock: clock)
        m.askToQuit(Recorded.notes)
        #expect(m.dialog == .quit(Recorded.notes))
        clock.advance(1)
        #expect(m.canConfirm)
        try await snapshot("62-memory-quit-confirm", window(app), tall: true)
        #expect(m.dialog != nil, "the picture shows the question")
    }

    @Test func theQuitConfirmationBeforeItIsArmed() async throws {
        let (app, m) = await memoryWindow(ScreenEngine())
        m.askToQuit(Recorded.notes)
        #expect(!m.canConfirm)
        try await snapshot("62b-memory-quit-confirm-not-armed", window(app), tall: true)
        #expect(m.dialog != nil, "the picture shows the question")
    }

    @Test func waitingForTheApp() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await memoryWindow(e, clock: clock)
        e.script("quit", [.hold])
        m.askToQuit(Recorded.editor)
        clock.advance(1)
        let task = Task { await m.confirmDialog() }
        try await waitUntil("the wait") { m.activity == .quitting(name: "Editor", force: false) }
        try await snapshot("63-memory-waiting", window(app), tall: true)
        e.finishHeld(); await task.value
    }

    @Test func theAppQuit() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await memoryWindow(e, clock: clock)
        e.script("quit", [Recorded.quitDone("quit")])
        m.askToQuit(Recorded.notes)
        clock.advance(1)
        await m.confirmDialog()
        #expect(m.outcome?.state == "quit" && m.outcome?.before != nil)
        try await snapshot("64-memory-quit-done", window(app), tall: true)
    }

    @Test func stillRunningWithForceQuitOffered() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await memoryWindow(e, clock: clock)
        e.script("quit", [Recorded.quitDone("still-running", detail: "the app is still running; it may be asking to save", row: Recorded.editor)])
        m.askToQuit(Recorded.editor)
        clock.advance(1)
        await m.confirmDialog()
        #expect(m.availableForce?.rowID == Recorded.editor.id)
        try await snapshot("65-memory-still-running-force-offered", window(app), tall: true)
    }

    @Test func theForceConfirmation() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await memoryWindow(e, clock: clock)
        e.script("quit", [Recorded.quitDone("still-running", detail: "the app is still running; it may be asking to save", row: Recorded.editor)])
        m.askToQuit(Recorded.editor)
        clock.advance(1)
        await m.confirmDialog()
        m.askToForce()
        #expect(m.dialog == .force(Recorded.editor))
        clock.advance(1)
        #expect(m.canConfirm)
        try await snapshot("66-memory-force-confirm", window(app), tall: true)
        #expect(m.dialog != nil, "the picture shows the question")
    }

    @Test func theListWasOutOfDate() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await memoryWindow(e, clock: clock)
        e.script("quit", [.event(.error(ErrorEvent(requestID: "x", code: "unknown-snapshot", message: "memory: no such snapshot, look again")))])
        e.script("memory", [Recorded.memEvent("snap2", unread: 3)])
        m.askToQuit(Recorded.notes)
        clock.advance(1)
        await m.confirmDialog()
        #expect(m.notice == MemoryText.outOfDate)
        await m.fetch()
        #expect(m.snapshot?.id == "snap2")
        try await snapshot("67-memory-out-of-date", window(app), tall: true)
    }

    @Test func freeUpNeedsAnAdministrator() async throws {
        let e = ScreenEngine()
        let (app, m) = await memoryWindow(e)
        e.script("free", [Recorded.freeDone("refused", reason: "needs-root",
                                            detail: "emptying the file cache needs the engine to run as root", exit: -1)])
        await m.freeUp()
        #expect(m.freeOutcome?.kind == .needsAdmin && m.notice == nil)
        try await snapshot("68-memory-free-needs-administrator", window(app), tall: true)
    }

    @Test func freeUpDone() async throws {
        let e = ScreenEngine()
        let (app, m) = await memoryWindow(e)
        e.script("free", [Recorded.freeDone("done")])
        await m.freeUp()
        #expect(m.freeOutcome?.kind == .done)
        try await snapshot("69-memory-free-done", window(app), tall: true)
    }

    @Test func theRecordedStreamRendersAsTheScreen() async throws {
        var dir = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        while !FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/memory").path), dir.path != "/" {
            dir.deleteLastPathComponent()
        }
        let text = try String(contentsOf: dir.appendingPathComponent("core/serve/testdata/memory/read.out.jsonl"), encoding: .utf8)
        var steps: [ScreenEngine.Step] = []
        for line in text.split(separator: "\n") where !line.isEmpty {
            let s = String(line).replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-14T10:00:00Z\"")
                .replacingOccurrences(of: "$HOME", with: Recorded.home)
            if case .memory = try EngineEvent.decode(line: Data(s.utf8)) { steps.append(.event(try EngineEvent.decode(line: Data(s.utf8)))) }
        }
        let (app, m) = await memoryWindow(ScreenEngine(), first: try #require(steps.first))
        #expect(m.snapshot?.rows.count == 7 && m.snapshot?.unread == 3)
        try await snapshot("70-memory-recorded-stream", window(app), tall: true)
    }

    @Test func memoryRendersAreRepeatable() async throws {
        let (app, _) = await memoryWindow(ScreenEngine(), first: Recorded.memEvent(pressure: "critical", heavy: true))
        let a = try await render("a", window(app), tall: true), b = try await render("b", window(app), tall: true)
        let same = a == b
        #expect(same)
    }
}
