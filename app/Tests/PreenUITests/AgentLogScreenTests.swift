import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// The Agents section and its Activity page. The engine is a script with invented data; no log is read and no
// Touch ID is asked.

/// Where the agent suites write their pictures: PREEN_AGENT_SHOTS, else the folder of all scenes, PREEN_SCREENS_DIR.
enum AgentShots {
    static var folder: String? {
        let e = ProcessInfo.processInfo.environment
        return [e["PREEN_AGENT_SHOTS"], e["PREEN_SCREENS_DIR"]].compactMap { $0 }.first { !$0.isEmpty }
    }
}

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

private func stamp(_ secondsAgo: TimeInterval) -> String {
    ISO8601DateFormatter().string(from: Recorded.now.addingTimeInterval(-secondsAgo))
}

private func state(on: Bool, noRoom: Bool = false) -> ScreenEngine.Step {
    .event(event(["type": "agentlog_state", "request_id": "s", "on": on, "keep": "everything", "since": stamp(7 * 86_400),
                  "size": on ? 202 << 20 : 0, "limit": 1 << 30, "no_room": noRoom, "full": false, "gaps": [],
                  "agents": [["name": "Codex", "unreadable": 0, "error": on ? "its files could not be opened" : ""]],
                  "readable": ["Claude Code", "Codex", "Copilot CLI", "Gemini CLI", "opencode"]]))
}

private func action(_ agent: String, ago: TimeInterval, kind: String, tool: String, target: String,
                    project: String) -> [String: Any] {
    ["id": "\(agent)\(ago)", "agent": agent, "session": "s", "project": project, "kind": kind, "tool": tool,
     "target": target, "result": "done", "start": stamp(ago)]
}

private var threeAgents: ScreenEngine.Step {
    let claude = action("Claude Code", ago: 30, kind: "command", tool: "Bash", target: "make lint\ngo test ./...",
                        project: "/Users/test/code/preen-demo")
    let codex = action("Codex", ago: 5 * 3600, kind: "file_change", tool: "apply_patch",
                       target: "/Users/test/code/site/index.html", project: "/Users/test/code/site")
    let open = action("opencode", ago: 3 * 86_400, kind: "web", tool: "fetch",
                      target: "[docs](https://example.invalid) **bold**", project: "/Users/test/code/notes")
    return .event(event(["type": "agentlog_activity", "request_id": "a", "agents": [
        ["agent": "Claude Code", "last": claude, "today": 42, "marked": 2, "high": 1, "open": [claude]],
        ["agent": "Codex", "last": codex, "today": 7, "marked": 1, "high": 0, "open": []],
        ["agent": "opencode", "last": open, "today": 0, "marked": 0, "high": 0, "open": []]]]))
}

@Suite(.serialized) @MainActor
struct AgentLogScreenTests {
    private let recorder = FrameRecorder()

    private func setup(on: Bool, noRoom: Bool = false, caps: [String] = ["agentlog", "agents", "protect"],
                       check: any OwnerCheck = UIOwnerCheck()) async -> (AppModel, ScreenEngine) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                   modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out.")],
                                   capabilities: caps)
        e.script("agentlog_state", [state(on: on, noRoom: noRoom)])
        e.script("agentlog_activity", [threeAgents])
        e.script("agentlog_watch", [.hold])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(),
                           preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/test",
                           ownerCheck: check)
        await app.start()
        app.selectedModuleID = AppModel.agentsID
        if app.agentLog != nil { await app.agentLog?.load() }
        return (app, e)
    }

    /// The smallest content size: the window less its sidebar.
    private let smallest = NSSize(width: Metrics.minWidth - Metrics.railWidth, height: Metrics.minHeight)

    private func host(_ view: some View, size: NSSize, look: NSAppearance.Name = .darkAqua) async throws -> NSWindow {
        _ = NSApplication.shared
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

    private func picture(_ name: String, _ view: @autoclosure () -> some View, size: NSSize) async throws {
        let size = ScreenPictures.page(size)
        for (suffix, look) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            let w = try await host(view(), size: size, look: look)
            defer { w.close() }
            try await Task.sleep(for: .milliseconds(700))
            let content = try #require(w.contentView)
            let rep = try #require(content.bitmapImageRepForCachingDisplay(in: content.bounds))
            content.cacheDisplay(in: content.bounds, to: rep)
            let png = try #require(rep.representation(using: .png, properties: [:]))
            #expect(png.count > 5_000, "\(name) looks empty")
            try ScreenPictures.write(name, suffix == "dark" ? .dark : .light, png)
        }
    }

    @Test func turnOnFromTheStartPageSendsTheChoice() async throws {
        let (app, e) = await setup(on: false)
        let w = try await host(AgentsScreen(app: app), size: smallest); defer { w.close() }
        #expect(recorder.marks["agentlog-title"] == AgentLogText.startTitle)
        #expect(recorder.marks["agentlog-choice"] == "everything")
        #expect(recorder.marks["agentlog-readable"]?.contains("Gemini CLI") == true)
        try await click(w, "agentlog-actions")
        try await waitUntil("chosen") { app.agentLog?.choice == .actions }
        e.script("agentlog_set", [state(on: true)])
        try await click(w, "agentlog-turn-on")
        try await waitUntil("on") { app.agentLog?.isOn == true }
        #expect(e.requestTypes.contains("agentlog_set"))
    }

    @Test func theCardsSayWhatTheyShould() async throws {
        let (app, _) = await setup(on: true, noRoom: true)
        let w = try await host(AgentsScreen(app: app), size: NSSize(width: 800, height: 1200)); defer { w.close() }
        #expect(recorder.marks["agentlog-card:Claude Code"]
                == "Working now|preen-demo|Bash  make lint go test ./...")
        #expect(recorder.marks["agentlog-look:Claude Code"] == "2 need a look")
        #expect(recorder.marks["agentlog-high:Claude Code"] == "1 high risk")
        #expect(recorder.marks["agentlog-high:Codex"] == nil)
        #expect(recorder.marks["agentlog-problem:Codex"] == "its files could not be opened")
        #expect(recorder.marks["agentlog-card:Gemini CLI"]?.hasPrefix(AgentLogText.unused) == true)
        #expect(recorder.marks["agentlog-state"] == "On since \(AgentLogText.day(Recorded.now.addingTimeInterval(-7 * 86_400))). 202 MB of 1 GB.")
        #expect(recorder.marks["agentlog-disk"] == AgentLogText.diskFull)
        #expect(recorder.marks["agentlog-footnote"] == AgentLogText.footnote)
        #expect(recorder.frames["agents-tab-files"] != nil)
    }

    /// A tall card, so that Open is on the screen: it opens the session of the last action, and Show Log the log of the agent.
    @Test func openAndShowLogGoToTheAgent() async throws {
        let (app, _) = await setup(on: true)
        let w = try await host(AgentsScreen(app: app), size: NSSize(width: 800, height: 1200)); defer { w.close() }
        let open = try #require(recorder.frames["agentlog-open:Claude Code"])
        let log = try #require(recorder.frames["agentlog-showlog:Claude Code"])
        #expect(open.height == Metrics.control && log.height == Metrics.control && open.maxX < log.minX)
        try await click(w, "agentlog-open:Claude Code")
        try await waitUntil("the session") { app.agentsPage == .sessions && app.agentsRunShown?.session == "s" }
        app.agentsRunShown = nil
        app.agentsPage = .activity
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        try await click(w, "agentlog-showlog:Claude Code")
        try await waitUntil("the log") { app.agentsPage == .log && app.agentLog?.allActions.agent == "Claude Code" }
    }

    @Test func clearAsksAndTheButtonClearsOnce() async throws {
        let (app, e) = await setup(on: true)
        e.script("agentlog_clear", [state(on: true)])
        let w = try await host(AgentsScreen(app: app), size: smallest); defer { w.close() }
        app.agentLog?.askClear()
        #expect(app.switchBlocked)
        try await waitUntil("the question") { recorder.marks["agentlog-question"] != nil }
        #expect(!e.requestTypes.contains("agentlog_clear"))
        try await click(w, "agentlog-confirm")
        try await waitUntil("cleared") { e.requestTypes.contains("agentlog_clear") }
    }

    @Test func thePagesChangeAndAnAlertOpensTheFiles() async throws {
        let (app, _) = await setup(on: true)
        let w = try await host(AgentsScreen(app: app), size: smallest); defer { w.close() }
        #expect(recorder.marks["agents-page"] == "activity")
        try await click(w, "agents-tab-files")
        try await waitUntil("files") { recorder.marks["agents-title"] == AgentsText.title }
        try await click(w, "agents-tab-activity")
        try await waitUntil("activity") { recorder.marks["agents-page"] == "activity" }
        let menu = MenuBarModel(app: app, client: ScreenEngine(), ticker: StillTicker(), now: { Recorded.now })
        app.selectedModuleID = "cleanup"
        menu.chooseAlert(.agentCheck)
        #expect(app.agentsSelected)
        let again = try await host(AgentsScreen(app: app), size: smallest); defer { again.close() }
        try await waitUntil("the files page") { app.shownAgentsPage == .files }
    }

    @Test func theSidebarRowOpensTheSection() async throws {
        let (app, _) = await setup(on: true)
        app.selectedModuleID = "cleanup"
        let w = try await host(RootView(app: app, autoStart: false, staticRender: true),
                               size: NSSize(width: Metrics.minWidth, height: Metrics.minHeight))
        defer { w.close() }
        try await click(w, "sidebar:agents")
        try await waitUntil("chosen") { app.agentsSelected }
    }

    @Test(arguments: [["agents"], ["agentlog"]]) func oneCapabilityShowsOnlyItsPages(caps: [String]) async throws {
        let (app, _) = await setup(on: true, caps: caps)
        // Tall enough for the note at the end of the list, which is made only when it is near the screen.
        let w = try await host(AgentsScreen(app: app), size: NSSize(width: smallest.width, height: 900)); defer { w.close() }
        // The record alone has its two pages; the files alone have no choice.
        #expect(recorder.frames["agents-tab-files"] == nil)
        #expect((recorder.frames["agents-tab-activity"] != nil) == (caps == ["agentlog"]))
        #expect((recorder.marks["agents-title"] != nil) == (caps == ["agents"]))
        #expect((recorder.marks["agentlog-footnote"] != nil) == (caps == ["agentlog"]))
    }

    @Test func theMalwarePageHasNoRowForTheFiles() async throws {
        let (app, _) = await setup(on: true)
        let w = try await host(ProtectionView(model: app.protection!), size: NSSize(width: 800, height: 1200))
        defer { w.close() }
        #expect(recorder.frames["agents-open"] == nil && recorder.frames["protection-scan"] != nil)
    }

    @Test func textOfAnAgentIsNeverMarkdown() {
        for s in ["[a](https://example.invalid)", "**bold** `x`", "%lld"] {
            #expect(AgentLogCardView.agentText(s) == Text(verbatim: s))
        }
    }

    @Test func nothingIsWiderThanTheSmallestPage() async throws {
        let (app, _) = await setup(on: true)
        let w = try await host(AgentsScreen(app: app), size: smallest); defer { w.close() }
        #expect(!recorder.frames.isEmpty)
        for (name, f) in recorder.frames { #expect(f.minX >= 0 && f.maxX <= smallest.width + 0.5, "\(name) \(f)") }
    }

    @Test func pictures() async throws {
        let (off, _) = await setup(on: false)
        try await picture("agentlog-off", AgentsScreen(app: off), size: smallest)
        let (on, e) = await setup(on: true)
        try await picture("agentlog-on", AgentsScreen(app: on), size: NSSize(width: 880, height: 900))
        try await picture("agentlog-on-smallest", AgentsScreen(app: on), size: smallest)
        on.agentLog?.askClear()
        try await picture("agentlog-clear", AgentsScreen(app: on), size: smallest)
        on.agentLog?.cancelQuestion()
        e.pushHeld(event(["type": "agentlog_progress", "request_id": "w", "agent": "Claude Code", "files_done": 12,
                          "files_total": 30, "bytes_done": 40, "bytes_total": 100]))
        try await waitUntil("progress") { on.agentLog?.progress != nil }
        try await picture("agentlog-first-read", AgentsScreen(app: on), size: NSSize(width: 880, height: 900))
    }
}
