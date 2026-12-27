import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

private func answer(_ object: [String: Any]) throws -> ScreenEngine.Step {
    .event(try EngineEvent.decode(line: JSONSerialization.data(withJSONObject: object)))
}

/// Pictures with the Agents part: Settings with its group, and the panel of the menu bar with a paused agent. The agents
/// are invented, and no program is touched.
@Suite(.serialized) @MainActor
struct SettingsAgentsScreenTests {
    private func scene() async throws -> (AppModel, ScreenEngine) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                   modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out.")],
                                   capabilities: ["agentlog"])
        e.script("agentlog_state", [try answer(["type": "agentlog_state", "request_id": "s", "on": true])])
        e.script("agentlog_activity", [try answer(["type": "agentlog_activity", "request_id": "a", "agents": [Any]()])])
        e.script("agentlog_watch", [.hold])
        e.script("agentlog_held", [try answer(["type": "agentlog_held", "request_id": "h", "sessions": [
            ["agent": "Claude Code", "session": "s1", "title": "Fix the shop"]]])])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(),
                           preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/test", ownerCheck: UIOwnerCheck())
        await app.start()
        await app.agentLog?.load()
        await app.agentLog?.control.readHeld()
        return (app, e)
    }

    @Test func theGroupAgentsOfSettings() async throws {
        let (app, _) = try await scene()
        #expect(app.agentLog != nil, "Settings shows the group")
        app.agentWarnings.settings.muted = [AgentWarningMute(project: "h1", name: "shop", rule: "secret-sent"),
                                            AgentWarningMute(project: "h2", name: "site", rule: "big-delete")]
        let view = SettingsView(preferences: app.preferences, app: app).environment(\.staticRender, true)
        try ScreenPictures.keep("settings-05-agents", view: view.environment(\.staticFullHeight, true)
            .fixedSize(horizontal: false, vertical: true), scale: 2)
        // The Settings window has one width; on a short screen its groups scroll.
        try ScreenPictures.keep("settings-06-short", view: view.frame(width: SettingsView.width, height: SettingsView.shortHeight), scale: 2)
    }

    @Test func thePanelWithAPausedAgent() async throws {
        let (app, e) = try await scene()
        let menu = MenuBarModel(app: app, client: e)
        #expect(menu.agentsRow?.text == "1 paused" && menu.agentsRow?.resume != nil)
        let panel = MenuBarPanel(model: menu, actions: MenuBarActions(openWindow: {}, openSettings: {}, quit: {}))
        try ScreenPictures.keep("menu-09-agent-paused", view: panel.environment(\.staticRender, true).environment(\.staticFullHeight, true)
            .frame(width: MenuBarPanel.width).fixedSize(horizontal: false, vertical: true), scale: 2)
    }
}
