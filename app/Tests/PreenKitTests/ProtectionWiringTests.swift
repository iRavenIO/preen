import Foundation
import Testing
@testable import PreenKit

@MainActor
private func protectionApp(_ e: ScriptedEngine, caps: [String]) async -> AppModel {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
    await app.start()
    return app
}

/// How the window's model makes the Protection screen and lists it in the sidebar.
@MainActor
@Suite(.timeLimit(.minutes(2))) struct ProtectionWiringTests {
    @Test func protectionAppearsOnlyWithTheCapability() async {
        let without = ScriptedEngine()
        let a = await protectionApp(without, caps: ["startup"])
        #expect(a.protection == nil && !a.hasProtection)
        #expect(!a.sidebarOrder.contains(AppModel.protectionID))
        a.selectedModuleID = AppModel.protectionID
        #expect(!a.protectionSelected)

        let with = ScriptedEngine()
        let b = await protectionApp(with, caps: ["startup", "protect"])
        #expect(b.protection != nil && b.hasProtection)
        #expect(b.chooseScreen(AppModel.protectionID))
        #expect(b.protectionSelected && !b.startupSelected && b.selectedModule == nil)
        #expect(b.screenName(AppModel.protectionID) == "Protection")
        // Choosing the screen asks nothing of the engine by itself.
        #expect(!with.requests.contains(.protectScan))
    }

    @Test func protectionIsInTheSidebarAfterStartup() async throws {
        let e = ScriptedEngine()
        let app = await protectionApp(e, caps: ["memory", "startup", "protect"])
        let order = app.sidebarOrder
        let s = try #require(order.firstIndex(of: AppModel.startupID))
        let p = try #require(order.firstIndex(of: AppModel.protectionID))
        #expect(p == s + 1)
    }

    @Test func busyWhileProtectionScans() async throws {
        let e = ScriptedEngine()
        e.script("protect_scan", [.event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "Apps"))), .hold])
        e.onCancel = [.error(ErrorEvent(requestID: "x", code: "cancelled", message: "cancelled"))]
        let app = await protectionApp(e, caps: ["startup", "protect"])
        #expect(app.chooseScreen(AppModel.protectionID))
        let m = try #require(app.protection)
        #expect(!app.anyBusy)
        let t = Task { await m.scan() }
        await waitUntil("the progress") { m.progress != nil }
        // Busy for the menu bar, but a scan never blocks the sidebar.
        #expect(app.anyBusy && app.canSwitchScreen && app.switchBlockedReason == nil)
        #expect(app.screenIsScanning(AppModel.protectionID))
        // The Stop command stops the Protection scan.
        #expect(app.canStop)
        await app.stopCurrent()
        await t.value
        #expect(m.phase == .idle && !app.anyBusy)
        #expect(e.requests.contains { if case .cancel = $0 { true } else { false } })
    }
}
