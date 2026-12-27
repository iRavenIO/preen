import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// Cutting the network of a session, drawn off screen with invented sessions. Nothing is cut.

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

private func cuts(_ ids: [String], available: Bool = true) -> [ScreenEngine.Step] {
    [.event(event(["type": "agentlog_cuts", "request_id": "n", "available": available, "cuts": ids.map {
        ["agent": "Claude Code", "session": $0, "title": "Fix the login form",
         "since": ISO8601DateFormatter().string(from: Recorded.now.addingTimeInterval(-600)), "programs": 12]
            as [String: Any]
    }]))]
}

private func info(cut: Bool, isCut: Bool = false) -> [ScreenEngine.Step] {
    [.event(event(["type": "agentlog_session", "request_id": "i", "agent": "Claude Code", "session": "s1",
                   "title": "Fix the login form", "project": "/work/notes-web", "state": "working",
                   "first": ISO8601DateFormatter().string(from: Recorded.now.addingTimeInterval(-900)),
                   "control": ["pause": true, "cut": cut, "is_cut": isCut]]))]
}

@Suite(.serialized) @MainActor
struct AgentCutScreenTests {
    private let recorder = FrameRecorder()
    private let roomy = NSSize(width: 1180, height: 800)

    private func setup(session: [ScreenEngine.Step], list: [ScreenEngine.Step], page: AgentsPage = .sessions)
        async throws -> (AppModel, ScreenEngine) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                   modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out.")],
                                   capabilities: ["agentlog", "agents", firewallCapability])
        e.script("agentlog_state", [.event(event(["type": "agentlog_state", "request_id": "s", "on": true]))])
        e.script("agentlog_activity", [.event(event(["type": "agentlog_activity", "request_id": "a", "agents": []]))])
        e.script("agentlog_watch", [.hold])
        e.script("agentlog_held", [.event(event(["type": "agentlog_held", "request_id": "h", "sessions": []]))])
        e.script("agentlog_session", session)
        e.script("agentlog_cuts", list)
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(),
                           preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/test",
                           ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.agentsID
        app.agentsPage = page
        await app.agentLog?.load()
        await app.agentLog?.control.readCuts()
        // The app reads the cuts too. A read that was overtaken returns before the later one has answered.
        try await waitUntil("the cuts") { app.agentLog?.control.cutsKnown == true }
        return (app, e)
    }

    private func host(_ app: AppModel, look: NSAppearance.Name = .darkAqua) async throws -> NSWindow {
        _ = NSApplication.shared
        recorder.frames = [:]
        recorder.marks = [:]
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: roomy),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.appearance = NSAppearance(named: look)
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); AgentsScreen(app: app) }
            .frame(width: roomy.width, height: roomy.height)
            .environment(\.renderNow, Recorded.now)
            .environment(\.agentSaveChooser, { _ in nil })
            .recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    private func page(_ app: AppModel, look: NSAppearance.Name = .darkAqua) async throws -> NSWindow {
        app.agentsRunShown = AgentLogSessionRef(agent: "Claude Code", session: "s1")
        let w = try await host(app, look: look)
        try await waitUntil("the head") { recorder.marks["session-title"] != nil }
        try await Task.sleep(for: .milliseconds(150))
        try await settle(w, recorder)
        return w
    }

    @Test func theHeaderOffersTheCutInMore() async throws {
        let (app, _) = try await setup(session: info(cut: true), list: cuts([]))
        let w = try await page(app); defer { w.close() }
        #expect(recorder.marks["agent-more-menu"] == "Cut Its Network")
        #expect(recorder.frames["agent-stop"] != nil && recorder.marks["agent-cut-chip"] == nil)
    }

    @Test func noChoiceWithoutTheFilter() async throws {
        let (app, _) = try await setup(session: info(cut: false), list: cuts([], available: false))
        let w = try await page(app); defer { w.close() }
        #expect(recorder.marks["agent-more-menu"] == nil && recorder.frames["agent-more-menu"] == nil)
        #expect(recorder.frames["agent-stop"] != nil)
    }

    @Test func aCutSessionSaysSoAndOffersItBack() async throws {
        let (app, _) = try await setup(session: info(cut: false, isCut: true), list: cuts(["s1"]))
        let w = try await page(app); defer { w.close() }
        #expect(recorder.marks["agent-cut-chip"] == "Network cut")
        #expect(recorder.marks["agent-more-menu"] == "Give Its Network Back")
        #expect(recorder.marks["agent-cut-note"] == app.agentLog?.session.cutNote)
    }

    @Test func theStripListsTheCutsAndGivesThemBack() async throws {
        let (app, e) = try await setup(session: info(cut: false), list: cuts(["s1"]), page: .activity)
        e.script("agentlog_uncut", [.event(event(["type": "agentlog_control", "request_id": "c",
                                                  "action": "uncut", "state": "uncut"]))])
        let w = try await host(app); defer { w.close() }
        #expect(recorder.marks["agent-cut-title"] == "1 session has its network cut")
        #expect(recorder.marks["agent-cut-line:s1"]?.hasPrefix("Fix the login form, since ") == true)
        e.script("agentlog_cuts", cuts([]))
        let button = try #require(recorder.frames["agent-cut-give-back:s1"])
        let height = try #require(w.contentView?.bounds.height)
        try await Mouse.click(w, at: NSPoint(x: button.midX, y: height - button.midY), recorder: recorder)
        try await waitUntil("given back") { app.agentLog?.control.cuts.isEmpty == true }
        #expect(e.requestTypes.filter { $0 == "agentlog_uncut" }.count == 1)
    }

    @Test func theHistoryOfTheFirewallNamesTheAgent() async throws {
        let (app, _) = try await setup(session: info(cut: false), list: cuts(["s1"]))
        let request = NetRequest(seq: 1, at: Recorded.now, ip: "192.0.2.1", blocked: true,
                                 blockedBy: "the network of an agent was cut")
        let log = try #require(app.firewall?.makeLog())
        #expect(log.blockedBy(request) == "Network cut for Claude Code")
    }

    @Test func theMessageHasTheCutInMoreOnlyWhileItAsksOrIsPaused() async throws {
        let (app, e) = try await setup(session: info(cut: true), list: cuts([]))
        e.script("agentlog_programs", [.event(event(["type": "agentlog_programs", "request_id": "p",
                                                     "programs": []]))])
        e.script("agentlog_stop", [.event(event(["type": "agentlog_control", "request_id": "c",
                                                 "action": "stop", "state": "stopped"]))])
        app.agentWarnings.canDraw = true
        guard case .agentlogChanges(let c) = event(["type": "agentlog_changes", "request_id": "w", "actions": [[
            "id": "a1", "agent": "Claude Code", "session": "s1", "kind": "command", "result": "done",
            "start": ISO8601DateFormatter().string(from: Recorded.now.addingTimeInterval(-20)),
            "look": [["rule": "secret-sent", "high": true, "why": "Sends a file."]]]]]) else { Issue.record("not agentlog_changes"); return }
        await app.agentWarnings.receive(c.actions)
        let surface = AgentWarningSurface(warnings: app.agentWarnings, now: { Recorded.now }, opened: {})
        func menu() async throws -> String? {
            let r = FrameRecorder()
            let window = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 500, height: 560),
                                  styleMask: [.borderless], backing: .buffered, defer: false)
            window.isReleasedWhenClosed = false
            window.contentView = NSHostingView(rootView: AgentWarningPanel(surface: surface).recordingStill(r))
            window.orderFrontRegardless()
            defer { window.close() }
            window.contentView?.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(300))
            try await settle(window, r)
            return r.marks["aw-more-cut"].flatMap { $0.isEmpty ? nil : $0 }
        }
        #expect(try await menu() == "Cut Its Network")
        app.agentWarnings.stop()
        await app.agentWarnings.confirmStop()
        #expect(app.agentWarnings.current?.phase != .ask)
        #expect(try await menu() == nil)
    }

    /// Pictures, only when `AgentShots.folder` is set.
    @Test(.enabled(if: AgentShots.folder != nil))
    func pictures() async throws {
        let dir = try #require(AgentShots.folder)
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        for (suffix, look) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            for name in ["cut-session", "cut-strip"] {
                let strip = name == "cut-strip"
                let (app, _) = try await setup(session: info(cut: false, isCut: true), list: cuts(["s1"]),
                                           page: strip ? .activity : .sessions)
                let w = try await strip ? host(app, look: look) : page(app, look: look)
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
