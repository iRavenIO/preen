import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// The sheet that holds the files of a session, drawn off screen with invented files. Nothing on disk is touched.

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

private func file(_ id: String, _ name: String, folder: String = "/Users/test/code/shop/scripts",
                  state: String = "made", kind: String = "script", can: Bool = true, ticked: Bool = true,
                  size: Int = 2_400, reason: String = "") -> [String: Any] {
    ["id": id, "name": name, "path": "\(folder)/\(name)", "size": size, "state": state, "kind": kind, "can": can,
     "ticked": ticked, "reason": reason]
}

private var someFiles: [[String: Any]] {
    [file("a", "deploy.sh"), file("b", "sync", kind: "program", size: 1_800_000),
     file("c", "com.example.agent.plist", folder: "/Users/test/Library/LaunchAgents", kind: "startup", size: 620),
     file("d", "helpers.py", kind: "other", ticked: false),
     file("e", "cache.bin", state: "perhaps", kind: "other", ticked: false, size: 40_000),
     file("f", "README.md", state: "before", kind: "other", can: false, ticked: false, reason: "before"),
     file("g", "evil\u{202E}txt.sh\nsecond line", state: "changed", can: false, ticked: false, reason: "other_session")]
}

private func listed(_ files: [[String: Any]], running: Bool = false) -> [ScreenEngine.Step] {
    [.event(event(["type": "agentlog_hold_list", "request_id": "l", "files": files, "more": false, "plan": "p1",
                   "running": running, "expires": ISO8601DateFormatter().string(from: Recorded.now.addingTimeInterval(600))]))]
}

private func held(moved: [String], failed: [[String: Any]] = [], loaded: Bool = false) -> [ScreenEngine.Step] {
    [.event(event(["type": "agentlog_hold", "request_id": "h", "dry_run": false, "loaded_maybe": loaded,
                   "moved": moved.map { ["id": $0] }, "failed": failed]))]
}

private let key = AgentControlKey(agent: "Claude Code", session: "s1")

@Suite(.serialized) @MainActor
struct AgentHoldScreenTests {
    private let recorder = FrameRecorder()
    private let smallest = NSSize(width: Metrics.minWidth - Metrics.railWidth,
                                  height: Metrics.minHeight - Metrics.titleBar)
    private let roomy = NSSize(width: 1180, height: 800)

    private func setup(_ files: [[String: Any]] = someFiles, running: Bool = false,
                       caps: [String] = ["agentlog", "agents"]) async -> (AppModel, ScreenEngine, AgentHoldModel) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                   modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out.")],
                                   capabilities: caps)
        e.script("agentlog_state", [.event(event(["type": "agentlog_state", "request_id": "s", "on": true]))])
        e.script("agentlog_watch", [.hold])
        e.script("agentlog_held", [.event(event(["type": "agentlog_held", "request_id": "h", "sessions": []]))])
        e.script("agentlog_runs", [.event(event(["type": "agentlog_sessions", "request_id": "r", "sessions": [], "more": false]))])
        e.script("agentlog_session", [.event(event(["type": "agentlog_session", "request_id": "i", "agent": "Claude Code",
                                                    "session": "s1", "title": "Fix the shop",
                                                    "project": "/Users/test/code/shop"]))])
        e.script("agentlog_files", [.event(event(["type": "agentlog_files", "request_id": "f", "more": false, "files": [
            ["path": "scripts/deploy.sh", "changes": 1]]]))])
        e.script("agentlog_hold_list", listed(files, running: running))
        e.script("agentlog_hold", held(moved: ["a", "b", "c"], loaded: true))
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(),
                           preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/test",
                           ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.agentsID
        app.agentsPage = .sessions
        await app.agentLog?.load()
        return (app, e, app.agentLog!.hold)
    }

    private func host(_ view: some View, size: NSSize, look: NSAppearance.Name = .darkAqua) async throws -> NSWindow {
        _ = NSApplication.shared
        recorder.frames = [:]; recorder.marks = [:]
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.appearance = NSAppearance(named: look)
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    private func click(_ w: NSWindow, _ name: String) async throws {
        try await waitUntil("\(name) drawn") { recorder.frames[name] != nil }
        let r = try #require(recorder.frames[name])
        let h = try #require(w.contentView?.bounds.height)
        try await Mouse.click(w, at: NSPoint(x: r.midX, y: h - r.midY), recorder: recorder)
        try await Task.sleep(for: .milliseconds(150))
    }

    private func press(_ w: NSWindow, _ code: UInt16, _ characters: String) async throws {
        let event = try #require(NSEvent.keyEvent(
            with: .keyDown, location: .zero, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
            windowNumber: w.windowNumber, context: nil, characters: characters,
            charactersIgnoringModifiers: characters, isARepeat: false, keyCode: code))
        if !w.performKeyEquivalent(with: event) { w.sendEvent(event) }
        try await Task.sleep(for: .milliseconds(250))
    }

    private var builtRows: Int { recorder.frames.keys.count { $0.hasPrefix("agent-hold-file:") } }

    @Test func theFilesPageOpensTheSheet() async throws {
        let (app, _, hold) = await setup()
        let session = try #require(app.agentLog).session
        await session.open(AgentLogSessionRef(agent: "Claude Code", session: "s1"))
        let w = try await host(AgentFilesPage(model: session, searchFocused: .constant(false)), size: roomy)
        defer { w.close() }
        try await click(w, "agent-hold-open")
        try await waitUntil("the list") { hold.loaded }
        #expect(hold.shown && hold.key == key)
    }

    @Test func theListWithItsGroupsAndTicks() async throws {
        let (app, e, hold) = await setup()
        await hold.open(key)
        let w = try await host(AgentsScreen(app: app), size: roomy); defer { w.close() }
        try await waitUntil("the rows") { recorder.frames["agent-hold-file:a"] != nil }
        #expect(recorder.marks["agent-hold-title"] == "Hold files of this session")
        #expect(recorder.marks["agent-hold-count"] == "3 of 5 ticked")
        #expect(recorder.marks["agent-hold-file:a"] == "deploy.sh, ~/code/shop/scripts, Script, 2.40 KB, ticked")
        #expect(recorder.marks["agent-hold-file:c"]?.contains("Startup item") == true)
        #expect(recorder.frames["agent-hold-file:f"] == nil, "the third group is closed")
        try await click(w, "agent-hold-group-notHeld")
        try await waitUntil("the others") { recorder.frames["agent-hold-file:g"] != nil }
        let hostile = try #require(recorder.marks["agent-hold-file:g"])
        #expect(!hostile.contains("\n") && !hostile.contains("\u{202E}"))
        #expect(hostile.contains("Another session wrote it too"))
        // What cannot be held takes no tick, by a click either.
        try await click(w, "agent-hold-file:f")
        #expect(hold.ticks == ["a", "b", "c"])
        try await click(w, "agent-hold-file:d")
        #expect(hold.ticks == ["a", "b", "c", "d"])
        try await click(w, "agent-hold-file:a")
        #expect(hold.ticks == ["b", "c", "d"])
        try await click(w, "agent-hold-all")
        #expect(hold.ticks == ["a", "b", "c", "d"] && e.holdAsks.isEmpty)
    }

    @Test func returnAndCancelSendNothing() async throws {
        let (_, e, hold) = await setup()
        await hold.open(key)
        let w = try await host(AgentHoldDialog(model: hold), size: roomy); defer { w.close() }
        try await press(w, 36, "\r")
        #expect(!hold.confirming && e.holdAsks.isEmpty)
        try await click(w, "agent-hold-hold")
        try await waitUntil("the question") { recorder.frames["agent-hold-confirm"] != nil }
        #expect(recorder.marks["agent-hold-question"]?.hasSuffix("You can put each back.") == true)
        try await press(w, 36, "\r")
        #expect(e.holdAsks.isEmpty, "Return moved files")
        hold.ask()
        try await Task.sleep(for: .milliseconds(300))
        try await press(w, 53, "\u{1b}")
        #expect(!hold.confirming && hold.shown && e.holdAsks.isEmpty)
    }

    @Test func holdSendsOnceWithTheTickedIds() async throws {
        let (_, e, hold) = await setup()
        await hold.open(key)
        hold.toggle("b"); hold.toggle("e")
        let w = try await host(AgentHoldDialog(model: hold), size: roomy); defer { w.close() }
        try await click(w, "agent-hold-hold")
        try await click(w, "agent-hold-confirm")
        try await waitUntil("the result") { recorder.marks["agent-hold-result"] != nil }
        // In the order of the engine's list.
        #expect(e.holdAsks == [.init(plan: "p1", ids: ["a", "c", "e"], apply: true)])
        #expect(recorder.marks["agent-hold-result"] == "3 files are held. They cannot start there.")
        #expect(recorder.marks["agent-hold-loaded"] == AgentHoldText.loaded)
        try await click(w, "agent-hold-done")
        #expect(!hold.shown)
    }

    @Test func theOtherStatesSayWhatTheyAre() async throws {
        let (_, _, hold) = await setup([file("f", "README.md", state: "before", can: false, ticked: false)])
        await hold.open(key)
        let none = try await host(AgentHoldDialog(model: hold), size: roomy); defer { none.close() }
        #expect(recorder.marks["agent-hold-nothing"] == "This session made no file that can be held.")
        #expect(recorder.frames["agent-hold-hold"] == nil)
        hold.close()

        let (_, e, failing) = await setup()
        e.script("agentlog_hold_list", [.event(event(["type": "error", "request_id": "l", "code": "failed",
                                                      "message": "The log could not be read."]))])
        await failing.open(key)
        let failed = try await host(AgentHoldDialog(model: failing), size: roomy); defer { failed.close() }
        #expect(recorder.marks["agent-hold-failure"] == "The log could not be read.")
        #expect(recorder.frames["agent-hold-retry"] != nil && recorder.frames["agent-hold-hold"] == nil)
        failing.close()

        let (_, slow, waiting) = await setup()
        slow.script("agentlog_hold_list", [.hold])
        let asked = Task { await waiting.open(key) }
        try await waitUntil("asked") { waiting.reading }
        let loading = try await host(AgentHoldDialog(model: waiting), size: roomy); defer { loading.close() }
        #expect(recorder.marks["agent-hold-wait"] == "Reading the files")
        slow.finishHeld()
        await asked.value
    }

    @Test func aRunningAgentIsSaidWithPauseFirst() async throws {
        let (_, e, hold) = await setup(running: true)
        e.script("agentlog_pause", [.event(event(["type": "agentlog_control", "request_id": "c", "state": "paused",
                                                  "counts": ["paused": 2]]))])
        await hold.open(key)
        let w = try await host(AgentHoldDialog(model: hold), size: roomy); defer { w.close() }
        #expect(recorder.marks["agent-hold-running"] == "The agent is still at work and can make these files again.")
        e.script("agentlog_held", [.event(event(["type": "agentlog_held", "request_id": "h", "sessions": [
            ["agent": "Claude Code", "session": "s1"]]]))])
        try await click(w, "agent-hold-pause")
        try await waitUntil("paused") { !hold.offersPause }
        #expect(e.requestTypes.count { $0 == "agentlog_pause" } == 1 && e.holdAsks.isEmpty)
    }

    @Test func thousandsOfFilesBuildOnlyTheNearRows() async throws {
        let (app, _, hold) = await setup((0..<5_000).map { file("n\($0)", "file\($0).sh") })
        await hold.open(key)
        #expect(hold.ticks.count == 500, "no more than the engine takes")
        let w = try await host(AgentsScreen(app: app), size: roomy); defer { w.close() }
        try await waitUntil("the rows") { builtRows > 0 }
        #expect(builtRows < 120, "\(builtRows) rows built")
    }

    @Test func everythingIsInTheSmallestWindow() async throws {
        let (app, _, hold) = await setup(running: true)
        await hold.open(key)
        let w = try await host(AgentsScreen(app: app), size: smallest); defer { w.close() }
        try await waitUntil("the list") { recorder.frames["agent-hold-list"] != nil }
        let inside = CGRect(origin: .zero, size: smallest)
        for name in ["agent-hold-list", "agent-hold-close", "agent-hold-hold", "agent-hold-pause", "agent-hold-search"] {
            let frame = try #require(recorder.frames[name], "\(name) is not drawn")
            #expect(inside.contains(frame), "\(name) is cut off: \(frame)")
        }
        #expect(recorder.frames["agent-hold-list"]!.height >= 90)
    }

    private func quarantined(_ e: ScreenEngine, _ app: AppModel) async throws -> QuarantineModel {
        let ours = ProtectQuarantineEntry(id: "aaaaaaaaaaaaaaaa", time: "2026-12-20T10:20:30Z",
                                          path: "/Users/test/code/shop/scripts/deploy.sh", size: 2_400,
                                          origin: AgentQuarantineOrigin(agent: "Claude Code", session: "s1"))
        e.quarantined([ours])
        let model = try #require(app.protection).quarantine
        await model.load()
        return model
    }

    @Test func theQuarantineSaysWhereAHeldFileCameFrom() async throws {
        let (app, e, _) = await setup(caps: ["agentlog", "agents", "protect"])
        let model = try await quarantined(e, app)
        let w = try await host(QuarantineDialog(model: model) {}, size: roomy); defer { w.close() }
        try await waitUntil("the row") { recorder.marks["quarantine-put-back"] != nil }
        let detail = try #require(recorder.marks["quarantine-detail:aaaaaaaaaaaaaaaa"])
        #expect(detail.hasPrefix("From Claude Code \u{00B7} Fix the shop \u{00B7} "))
        #expect(!detail.contains("Delete"))
        // Without an answer of the dry run the question may not promise that the file goes back.
        await model.begin(model.entries[0])
        #expect(model.question?.canPutBack == false)
        #expect(model.question?.body == "It stays in quarantine. It came from /Users/test/code/shop/scripts.")
        model.cancel()
        e.canGoBack("aaaaaaaaaaaaaaaa", to: "/Users/test/code/shop/scripts/deploy.sh")
        await model.begin(model.entries[0])
        #expect(model.question?.canPutBack == true)
        #expect(model.question?.body == "It goes back to /Users/test/code/shop/scripts. Once it is back, it may run again.")
    }

    // MARK: Pictures

    private func shoot(_ name: String, _ w: NSWindow, into dir: String) async throws {
        try await Task.sleep(for: .milliseconds(700))
        let content = try #require(w.contentView)
        let rep = try #require(content.bitmapImageRepForCachingDisplay(in: content.bounds))
        content.cacheDisplay(in: content.bounds, to: rep)
        let png = try #require(rep.representation(using: .png, properties: [:]))
        #expect(png.count > 5_000, "\(name) looks empty")
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name).png"))
    }

    /// Pictures, only when `AgentShots.folder` is set.
    @Test(.enabled(if: AgentShots.folder != nil))
    func pictures() async throws {
        let dir = try #require(AgentShots.folder)
        for (suffix, look) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            for (where_, size) in [("", roomy), ("-smallest", smallest)] {
                let (app, _, hold) = await setup(running: true)
                await hold.open(key)
                hold.toggleNotHeld()
                let w = try await host(AgentsScreen(app: app), size: ScreenPictures.page(size), look: look); defer { w.close() }
                try await shoot("hold-list\(where_)-\(suffix)", w, into: dir)
                hold.ask()
                try await shoot("hold-confirm\(where_)-\(suffix)", w, into: dir)
                hold.cancel()
            }
            let (app, e, hold) = await setup(running: true)
            e.script("agentlog_hold", held(moved: ["a", "b", "c"],
                                           failed: [["id": "d", "reason": "changed"]], loaded: true))
            await hold.open(key)
            hold.ask()
            await hold.hold()
            let w = try await host(AgentsScreen(app: app), size: roomy, look: look); defer { w.close() }
            try await shoot("hold-done-\(suffix)", w, into: dir)
            let (other, engine, _) = await setup(caps: ["agentlog", "agents", "protect"])
            let model = try await quarantined(engine, other)
            let q = try await host(QuarantineDialog(model: model) {}, size: roomy, look: look); defer { q.close() }
            try await shoot("quarantine-agent-\(suffix)", q, into: dir)
        }
    }
}
