import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// The part "Agents" of Settings and the row "Agents" of the menu bar panel, with invented agents. No program is
// touched.

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

private func stamp(_ ago: TimeInterval) -> String {
    ISO8601DateFormatter().string(from: Recorded.now.addingTimeInterval(-ago))
}

private func dangerous(_ id: String, session: String, rule: String, project: String) -> [String: Any] {
    ["id": id, "agent": "Claude Code", "session": session, "project": project, "kind": "command", "tool": "Bash",
     "target": "rm -rf ~/demo", "result": "done", "start": stamp(20),
     "look": [["rule": rule, "high": true, "why": "Deletes a home folder."]]]
}

private func arrived(_ list: [[String: Any]]) -> [AgentLogAction] {
    guard case .agentlogChanges(let c) = event(["type": "agentlog_changes", "request_id": "w", "actions": list])
    else { Issue.record("the event is not changes"); return [] }
    return c.actions
}

private func working(_ agents: [String]) -> ScreenEngine.Step {
    .event(event(["type": "agentlog_activity", "request_id": "a", "agents": agents.map { name in
        let action: [String: Any] = ["id": name, "agent": name, "session": "s1", "kind": "command", "tool": "Bash",
                                     "target": "make", "result": "done", "start": stamp(10)]
        return ["agent": name, "last": action, "today": 1, "open": [action]] as [String: Any]
    }]))
}

private func held(_ ids: [String]) -> ScreenEngine.Step {
    .event(event(["type": "agentlog_held", "request_id": "h", "sessions": ids.map {
        ["agent": "Claude Code", "session": $0, "title": "Fix the shop"] as [String: Any]
    }]))
}

@Suite(.serialized) @MainActor
struct AgentWarningScreenTests {
    private let recorder = FrameRecorder()

    private func setup(working names: [String] = [], paused: [String] = []) async -> (AppModel, ScreenEngine) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                   modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out.")],
                                   capabilities: ["agentlog"])
        e.script("agentlog_state", [.event(event(["type": "agentlog_state", "request_id": "s", "on": true]))])
        e.script("agentlog_activity", [working(names)])
        e.script("agentlog_watch", [.hold])
        e.script("agentlog_held", [held(paused)])
        e.script("agentlog_continue", [.event(event(["type": "agentlog_control", "request_id": "c",
                                                      "action": "continue", "state": "continued"]))])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(),
                           preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/test",
                           ownerCheck: UIOwnerCheck())
        await app.start()
        await app.agentLog?.load()
        await app.agentLog?.control.readHeld()
        return (app, e)
    }

    private func host(_ view: some View, size: NSSize, look: NSAppearance.Name = .darkAqua) async throws -> NSWindow {
        _ = NSApplication.shared
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.appearance = NSAppearance(named: look)
        w.contentView = NSHostingView(rootView: ZStack(alignment: .top) { Backdrop(); view }
            .frame(width: size.width, height: size.height, alignment: .top)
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

    private func panel(_ app: AppModel, _ e: ScreenEngine, opened: @escaping @MainActor () -> Void = {})
        -> MenuBarPanel {
        MenuBarPanel(model: MenuBarModel(app: app, client: e),
                     actions: MenuBarActions(openWindow: opened, openSettings: {}, quit: {}))
    }

    private let panelSize = NSSize(width: MenuBarPanel.width, height: 760)

    @Test func theSettingsListWhatIsNotAskedAbout() async throws {
        let (app, _) = await setup()
        app.agentWarnings.settings.muted = [AgentWarningMute(project: "h1", name: "shop", rule: "secret-sent"),
                                            AgentWarningMute(project: "h2", name: "site", rule: "big-delete")]
        let w = try await host(AgentWarningSettingsView(warnings: app.agentWarnings).frame(width: 372),
                               size: NSSize(width: 420, height: 520))
        defer { w.close() }
        #expect(recorder.marks["settings:agents-muted"] == "shop,site")
        try await click(w, "settings:ask-again-shop")
        try await waitUntil("one asked again") { app.agentWarnings.settings.muted.map(\.name) == ["site"] }
        try await click(w, "settings:ask-again-all")
        try await waitUntil("all asked again") { app.agentWarnings.settings.muted.isEmpty }
    }

    @Test func theRowCountsWhatWorks() async throws {
        let (app, e) = await setup(working: ["Claude Code", "Codex"])
        var opened = 0
        let w = try await host(panel(app, e) { opened += 1 }, size: panelSize); defer { w.close() }
        #expect(recorder.marks["menu:agents-text"] == "2 at work")
        #expect(recorder.frames["menu:agents-continue"] == nil)
        try await click(w, "menu:agents")
        try await waitUntil("opened") { opened == 1 }
        #expect(app.agentsSelected && app.agentsPage == .activity && app.agentsRunShown == nil)
    }

    @Test func aPausedSessionOffersContinue() async throws {
        let (app, e) = await setup(paused: ["s1"])
        let w = try await host(panel(app, e), size: panelSize); defer { w.close() }
        #expect(recorder.marks["menu:agents-text"] == "1 paused")
        try await click(w, "menu:agents-continue")
        try await waitUntil("continued") { e.requestTypes.contains("agentlog_continue") }
        try await click(w, "menu:agents")
        try await waitUntil("the session") { app.agentsRunShown?.session == "s1" }
    }

    @Test func actionsThatNeedALookComeFirstAndMarkTheItem() async throws {
        let (app, e) = await setup(working: ["Claude Code"])
        app.agentWarnings.settings.ask = false
        await app.agentWarnings.receive(arrived((1...3).map {
            dangerous("a\($0)", session: "s\($0)", rule: "big-delete", project: "/Users/test/code/shop")
        }))
        let model = MenuBarModel(app: app, client: e)
        #expect(model.agentsRow?.text == "3 actions need a look" && model.agentsRow?.target == nil)
        #expect(model.hasAlert && model.statusIcon == .brand)
        app.agentWarnings.activityOpened()
        #expect(model.agentsRow?.text == "1 at work" && !model.hasAlert)
    }

    @Test func noRowWhenNothingHappens() async throws {
        let (app, e) = await setup()
        #expect(MenuBarModel(app: app, client: e).agentsRow == nil)
    }

    /// Pictures, only when `AgentShots.folder` is set.
    @Test(.enabled(if: AgentShots.folder != nil))
    func pictures() async throws {
        let dir = try #require(AgentShots.folder)
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let (app, e) = await setup(working: ["Claude Code"], paused: ["s1"])
        app.agentWarnings.settings.muted = [AgentWarningMute(project: "h1", name: "shop", rule: "secret-sent")]
        for (suffix, look) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            let shots: [(String, AnyView, NSSize)] = [
                ("agent-settings", AnyView(AgentWarningSettingsView(warnings: app.agentWarnings)
                    .padding(Gap.l).frame(width: 420, alignment: .leading)), NSSize(width: 420, height: 380)),
                ("menubar-agents", AnyView(panel(app, e)), panelSize),
            ]
            for (name, view, size) in shots {
                let w = try await host(view, size: ScreenPictures.page(size), look: look)
                defer { w.close() }
                try await Task.sleep(for: .milliseconds(600))
                let content = try #require(w.contentView)
                let rep = try #require(content.bitmapImageRepForCachingDisplay(in: content.bounds))
                content.cacheDisplay(in: content.bounds, to: rep)
                let png = try #require(rep.representation(using: .png, properties: [:]))
                #expect(png.count > 5_000, "\(name) looks empty")
                try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("\(name)-\(suffix).png"))
            }
        }
    }
}

extension AgentWarningScreenTests {
    @Test func noContinueInARowThatSpeaksOfOtherActions() async throws {
        let (app, e) = await setup(paused: ["s9"])
        app.agentWarnings.settings.ask = false
        await app.agentWarnings.receive(arrived([
            dangerous("a1", session: "s1", rule: "big-delete", project: "/Users/test/code/shop")]))
        let row = MenuBarModel(app: app, client: e).agentsRow
        #expect(row?.text == "1 action needs a look" && row?.resume == nil)
    }
}
