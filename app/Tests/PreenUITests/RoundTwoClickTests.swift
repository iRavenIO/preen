import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Clicks the buttons and switches that round two added, in a real (off-screen)
/// window, the way a person does: a mouse down and a mouse up at one point,
/// through hit testing, aimed with the frame the control reports. The engine is
/// a script. A button that would open System Settings, a folder panel or the
/// Finder is checked for its place and size, never clicked.
@Suite(.serialized) @MainActor
struct RoundTwoClickTests {
    private let size = NSSize(width: 1000, height: 900)
    private let recorder = FrameRecorder()

    private func host<V: View>(_ view: V) async throws -> NSWindow {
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

    private func press(_ w: NSWindow, _ name: String, at part: CGFloat = 0.5) async throws {
        let f = try #require(frame(w, name), "\(name) was not drawn")
        // A click near each edge lands too: the whole button takes it.
        try await click(w, at: NSPoint(x: f.minX + f.width * part, y: f.midY))
        try await Task.sleep(for: .milliseconds(150))
    }

    // MARK: The one question, with its switches

    private func vmModel(_ e: ScreenEngine, clock: TestClock) async -> ModuleModel {
        e.script("scan", Recorded.scan(Recorded.vmItems, Recorded.vmGroups))
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: [AcceptedBody(item: "v2", action: "trash")])))])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 1, trashedBytes: 9_100_000_000, dryRun: false))))])
        let m = ModuleModel(id: "virtual-machines", title: "Virtual Machines", summary: "s", groups: [], client: e,
                            now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
        await m.scan()
        for id in ["v1", "v2", "v3"] { m.toggle(m.items.first { $0.id == id }!) }
        return m
    }

    @Test func eachSwitchTakesAClickOnItsWholeAreaAndTheCountFollows() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await vmModel(e, clock: clock)
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await press(w, "main-button")
        #expect(m.cleanPrompt != nil && m.pendingConfirmations.count == 3 && m.askOn.isEmpty)
        let off = m.cleanPrompt?.buttonLabel
        #expect(off == "Clean", "nothing is on, so there is nothing to clean yet")
        for id in ["v1", "v2", "v3"] {
            let f = try #require(frame(w, "ask:\(id)"), "the switch of \(id) was not drawn")
            #expect(f.width >= 60 && f.height >= 20, "switch \(f.size)")
        }
        try await press(w, "ask:v2", at: 0.1)
        #expect(m.askOn == ["v2"], "one click on the left of the switch turns that one on, and only that one")
        #expect(m.cleanPrompt?.count == 1 && m.cleanPrompt?.bytes == 9_100_000_000)
        try await press(w, "ask:v3", at: 0.9)
        #expect(m.askOn == ["v2", "v3"])
        try await press(w, "ask:v3")
        #expect(m.askOn == ["v2"], "a second click turns it off again")
        #expect(m.cleanPrompt?.buttonLabel == "Clean \(SizeText.format(9_100_000_000))")
    }

    @Test func theButtonsStayWhereTheyAreWhenTheLeftOffLineAppearsAndGoes() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await vmModel(e, clock: clock)
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await press(w, "main-button")
        // Two of three on: the line says "1 item left off". The last one on takes the line away.
        for id in ["v1", "v2"] { try await press(w, "ask:\(id)") }
        #expect(m.cleanPrompt?.askedOff.count == 1)
        let go = try #require(frame(w, "clean-confirm")), cancel = try #require(frame(w, "clean-cancel"))
        try await press(w, "ask:v3")
        #expect(m.cleanPrompt?.askedOff.isEmpty == true)
        let go2 = try #require(frame(w, "clean-confirm")), cancel2 = try #require(frame(w, "clean-cancel"))
        // The label may change its width; the buttons stay on the same line, at the same height.
        #expect(go2.minY == go.minY && go2.height == go.height && cancel2 == cancel,
                "the line is reserved, so nothing moves: \(go) \(go2)")
    }

    @Test func theYesSendsOnlyTheItemsSwitchedOn() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await vmModel(e, clock: clock)
        let before = e.requestTypes
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await press(w, "main-button")
        try await press(w, "ask:v2")
        // The button does nothing until it is armed.
        try await press(w, "clean-confirm")
        #expect(m.cleanPrompt != nil && e.requestTypes == before)
        clock.advance(1)
        m.refreshArming()
        try await Task.sleep(for: .milliseconds(300))
        try await press(w, "clean-confirm")
        for _ in 0..<60 { if case .done = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        let asked = try #require(e.planRequests.last)
        #expect(asked.items.sorted() == ["v2"] && asked.confirmed == ["v2": true], "v1 and v3 stayed off: \(asked)")
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.leftByChoice.map(\.itemID).sorted() == ["v1", "v3"])
    }

    @Test func cancelDropsTheQuestionAndSendsNothing() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let m = await vmModel(e, clock: clock)
        let before = e.requestTypes
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await press(w, "main-button")
        try await press(w, "ask:v1")
        try await press(w, "clean-cancel")
        #expect(m.cleanPrompt == nil && m.askOn.isEmpty && e.requestTypes == before)
    }

    // MARK: A stopped helper: Restart

    @Test func restartOnTheMessageScreenAsksTheWindowToRestart() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e,
                            now: { Recorded.now }, preferences: Preferences(store: MemoryPreferenceStore()))
        var restarted = 0
        m.onRestart = { restarted += 1 }
        await m.scan()
        await m.engineDidExit(EngineExit(status: 3))
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let f = try #require(frame(w, "message-restart"), "Restart was not drawn")
        #expect(f.width >= 80 && f.height >= 28)
        try await press(w, "message-restart", at: 0.05)
        #expect(restarted == 1)
    }

    @Test func restartOnTheDoneScreenReplacesScanAgainAfterAStop() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a1", action: "delete")])))])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, freedBytes: 100, dryRun: false))))])
        let clock = TestClock()
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { clock.date },
                            preferences: Preferences(store: MemoryPreferenceStore()))
        var restarted = 0
        m.onRestart = { restarted += 1 }
        await m.scan()
        m.toggle(m.items.first { $0.id == "a1" }!)
        await m.clean(); clock.advance(1); await m.confirmClean()
        for _ in 0..<60 { if case .done = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        await m.engineDidExit(EngineExit(status: 1))
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        #expect(frame(w, "done-scan-again") == nil)
        try await press(w, "done-restart")
        #expect(restarted == 1)
    }

    @Test func memoryAndStartupShowRestartWhenTheHelperStopped() async throws {
        let e = ScreenEngine()
        e.helloResult = Recorded.startupHello
        e.script("startup", [Recorded.startupEvent()])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        let startup = try #require(app.startup)
        await startup.load()
        var restarted = 0
        startup.onRestart = { restarted += 1 }
        startup.engineDidExit(EngineExit(status: 1))
        let w = try await host(StartupView(model: startup)); defer { w.close() }
        let f = try #require(frame(w, "stopped-restart"), "Restart was not drawn on the Startup screen")
        #expect(f.width >= 80 && f.height >= 28)
        try await press(w, "stopped-restart", at: 0.05)
        #expect(restarted == 1)
        let memory = try #require(app.memory)
        var memoryRestarted = 0
        memory.onRestart = { memoryRestarted += 1 }
        memory.engineDidExit(EngineExit(status: 1))
        let w2 = try await host(MemoryView(model: memory)); defer { w2.close() }
        try await press(w2, "stopped-restart", at: 0.95)
        #expect(memoryRestarted == 1)
    }

    // MARK: Dead ends get their button

    @Test func showInAppsOpensTheApplicationsScreen() async throws {
        let e = ScreenEngine()
        e.helloResult = Recorded.startupHello
        e.script("startup", [Recorded.startupEvent()])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        let startup = try #require(app.startup)
        await startup.load()
        var opened = 0
        let w = try await host(StartupView(model: startup, showInApps: { opened += 1 })); defer { w.close() }
        try await press(w, "startup-show-in-apps", at: 0.1)
        #expect(opened == 1)
    }

    @Test func copyCommandPutsTheCommandOnTheClipboardAndWrapsItWhole() async throws {
        let saved = NSPasteboard.general.string(forType: .string)
        defer { NSPasteboard.general.clearContents(); if let saved { NSPasteboard.general.setString(saved, forType: .string) } }
        let command = "sudo preen root remove-system-file com.example.some.long.identifier '/Library/Application Support/com.example.some.long.identifier/helper-tool-with-a-long-name.plist'"
        let w = try await host(CopyCommandView(command: command, about: "a test").frame(width: 360).padding(40)); defer { w.close() }
        let f = try #require(frame(w, "copy-command"))
        #expect(f.width >= 80 && f.height >= 20)
        try await press(w, "copy-command", at: 0.1)
        #expect(NSPasteboard.general.string(forType: .string) == command)
    }

    @Test func theTileButtonsAreDrawnWithAFullHitArea() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scan(Recorded.developerItems, Recorded.developerGroups, notes: [NoteBody(rule: "project-build-folders", reason: "no-roots")]))
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "t", modules: Recorded.fourModules)
        let m = ModuleModel(id: "developer", title: "Developer", summary: "s",
                            groups: [HelloModuleGroup(id: "project-build-folders", title: "Project build folders")],
                            client: e, now: { Recorded.now }, preferences: Preferences(store: MemoryPreferenceStore()))
        await m.scan()
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let add = try #require(frame(w, "tile-action:project-build-folders"), "Add Folder was not drawn")
        #expect(add.width >= 60 && add.height >= 20)
        // A tile that cannot be read shows Allow Access.
        let e2 = ScreenEngine()
        e2.script("scan", Recorded.scanSteps(noAccess: true))
        let m2 = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e2,
                             now: { Recorded.now }, preferences: Preferences(store: MemoryPreferenceStore()))
        await m2.scan()
        let w2 = try await host(ModuleView(model: m2)); defer { w2.close() }
        let allow = try #require(frame(w2, "tile-action:trash"), "Allow Access was not drawn")
        #expect(allow.width >= 60 && allow.height >= 20)
    }

    // MARK: The Done screen

    @Test func scanAgainOnTheDoneScreenScansAndDoneGoesBackToTheStart() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a1", action: "delete")])))])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, freedBytes: 100, dryRun: false))))])
        let clock = TestClock()
        let m = ModuleModel(id: "cleanup", title: "Cleanup", summary: "s", groups: [], client: e, now: { clock.date },
                            preferences: Preferences(store: MemoryPreferenceStore()))
        await m.scan()
        m.toggle(m.items.first { $0.id == "a1" }!)
        await m.clean(); clock.advance(1); await m.confirmClean()
        for _ in 0..<60 { if case .done = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        for name in ["done-show-log", "done-scan-again", "done-done"] {
            let f = try #require(frame(w, name), "\(name) was not drawn")
            #expect(f.width >= 60 && f.height >= 24, "\(name) \(f.size)")
        }
        try await press(w, "done-scan-again", at: 0.05)
        for _ in 0..<60 { if case .results = m.state { break }; try await Task.sleep(for: .milliseconds(50)) }
        #expect(m.state == .results && e.requestTypes.filter { $0 == "scan" }.count == 2)
    }
}
