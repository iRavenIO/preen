import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of the permissions and of the quit to uninstall. They are written
/// to the folder named by PREEN_SCREENS_DIR, as the other screen tests do.
@Suite(.serialized) @MainActor
struct UninstallScreenTests {
    private func makeWindow(_ e: ScreenEngine, caps: [String] = Recorded.uninstallCaps, clock: TestClock = TestClock(),
                        dev: Bool = false) async -> (AppModel, ModuleModel) {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello, capabilities: caps)
        let prefs = dev ? uiDevPrefs() : Preferences(store: MemoryPreferenceStore())
        let app = AppModel(client: e, now: { clock.date }, preferences: prefs, ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        return (app, app.selectedModule!)
    }

    private func scanned(caps: [String] = Recorded.uninstallCaps, clock: TestClock = TestClock(), dev: Bool = false)
        async -> (ScreenEngine, AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.script("permissions", [.event(.permissions(Recorded.permissionsList()))])
        let (app, m) = await makeWindow(e, caps: caps, clock: clock, dev: dev)
        await m.scan()
        return (e, app, m)
    }

    private func row(_ m: ModuleModel, _ key: String) throws -> AppRow { try #require(m.appRows.first { $0.id == key }) }

    // MARK: Permissions

    @Test func thePermissionsViewIsSortedByPermission() async throws {
        let (_, app, m) = await scanned()
        m.openReview(group: "installed-apps")
        m.appFilter = .permissions
        await app.permissions?.refresh()
        let p = try #require(app.permissions)
        #expect(p.sections.map(\.title) == ["Accessibility", "Automation", "Camera", "Location Services", "Microphone", "Notifications", "Screen and system audio recording"])
        #expect(p.sections.first { $0.title == "Camera" }?.appCount == 3)
        #expect(p.goneRows.count == 1 && p.untiedRows.count == 1)
        try await snapshot("permissions-permissions-by-permission", window(app), tall: true)
    }

    @Test func anOpenedAppRowListsWhatTheAppHolds() async throws {
        let (_, app, m) = await scanned()
        m.openReview(group: "installed-apps")
        await app.permissions?.refresh()
        m.expandedApps = ["k1"]
        let rows = try #require(app.permissions).rows(forBundleID: "com.example.pixelstudio")
        #expect(rows.map(\.plain) == ["Camera", "Microphone", "Screen recording", "Location Services"])
        try await snapshot("permissions-app-row-permissions", window(app), tall: true)
    }

    @Test func unreadableListsAreUnknownWithTheFullDiskAccessBanner() async throws {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.script("permissions", [.event(.permissions(Recorded.permissionsList(unreadable: true)))])
        let (app, m) = await makeWindow(e)
        await m.scan()
        m.openReview(group: "installed-apps")
        m.appFilter = .permissions
        await app.permissions?.refresh()
        #expect(app.permissions?.fullDiskAccessNeeded == true)
        try await snapshot("permissions-permissions-unreadable", window(app), tall: true)
    }

    @Test func resetPermissionsConfirmationAndResult() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        e.script("permissions_reset", [Recorded.resetDry([("kTCCServiceCamera", "Camera"), ("kTCCServiceMicrophone", "Microphone"),
                                                           ("kTCCServiceScreenCapture", "ScreenCapture")],
                                                          refused: [("kTCCServiceAccessibility", "protected")])])
        m.openReview(group: "installed-apps")
        m.expandedApps = ["k1"]
        await app.permissions?.refresh()
        let p = try #require(app.permissions)
        await p.beginReset(bundleID: "com.example.pixelstudio")
        clock.advance(1)
        guard case .confirm = p.reset else { Issue.record("no confirmation: \(String(describing: p.reset))"); return }
        try await snapshot("permissions-reset-confirm", window(app), tall: true)
        e.script("permissions_reset", [Recorded.resetReal([("kTCCServiceCamera", "Camera", "gone"), ("kTCCServiceMicrophone", "Microphone", "unknown"),
                                                            ("kTCCServiceScreenCapture", "ScreenCapture", "still-there")])])
        await p.confirmReset()
        guard case .done = p.reset else { Issue.record("not done: \(String(describing: p.reset))"); return }
        try await snapshot("permissions-reset-result", window(app), tall: true)
    }

    @Test func aResetTheEngineRefusedIsShownAsFailedNotAsReset() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        e.scriptEach("permissions_reset", [
            [Recorded.resetDry([("kTCCServiceCamera", "Camera")])],
            [.event(.permissionsResetDone(PermissionsResetDoneEvent(state: "refused", reason: "stale", app: "Pixel Studio", appKey: "a1", items: [])))],
        ])
        m.openReview(group: "installed-apps")
        m.expandedApps = ["k1"]
        await app.permissions?.refresh()
        let p = try #require(app.permissions)
        await p.beginReset(bundleID: "com.example.pixelstudio", path: "/Applications/Pixel Studio.app")
        clock.advance(1)
        await p.confirmReset()
        guard case .failed(_, let text) = p.reset else { Issue.record("not failed: \(String(describing: p.reset))"); return }
        #expect(text == "The list is out of date. Refresh it.")
        try await snapshot("permissions-reset-refused", window(app), tall: true)
    }

    // MARK: Quit and uninstall

    private func toPlan(_ m: ModuleModel, _ e: ScreenEngine, settings: Bool = true) async throws {
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try row(m, "k3"))
        e.script("plan", [Recorded.quitPlanStep(settings: settings)])
        await m.clean()
    }

    @Test func theConfirmationOfARunningApp() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        try await toPlan(m, e)
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); return }
        #expect(p.actionLabel == "Quit and Uninstall" && p.sheetTitle == "Quit and uninstall Mail Plus?")
        clock.advance(1)
        try await snapshot("uninstall-plan-quit-and-uninstall", window(app), tall: true)
    }

    @Test func theCardOfAnAppThatStayedOpenAndTheForceConfirmation() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        try await toPlan(m, e)
        clock.advance(1)
        e.script("execute", [Recorded.stillOpen(), .hold])
        let t = Task { await m.confirmPlan() }
        try await waitUntil("the card") { m.uninstallRun.card != nil }
        try await snapshot("uninstall-still-open-card", window(app))
        m.askToForceQuit()
        clock.advance(1)
        try await snapshot("uninstall-force-confirm", window(app))
        m.cancelForceQuit()
        e.finishHeld(); await t.value
    }

    @Test func theDoneScreenOfAnUninstallWithQuitAndReset() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        m.dryRun = false
        try await toPlan(m, e)
        clock.advance(1)
        e.script("execute", [
            .event(.appQuit(UninstallQuitEvent(appKey: "k3", name: "Mail Plus", state: "quit", asked: ["Mail Plus"],
                jobs: [JobReportBody(label: "com.example.mailplus.helper", state: "done", ran: true)]))),
            Recorded.appResult("k3-support", "trashed"),
            .event(.settingsDone(SettingsDoneEvent(appKey: "k3", name: "Mail Plus",
                resets: [ResetReportBody(key: "kTCCServiceCamera", service: "Camera", plain: "Camera", state: "gone", pane: "camera"),
                         ResetReportBody(key: "kTCCServiceScreenCapture", service: "ScreenCapture", plain: "Screen recording", state: "unknown", pane: "screen-recording"),
                         ResetReportBody(key: "kTCCServiceAccessibility", service: "Accessibility", plain: "Accessibility", state: "still-there", pane: "accessibility")],
                left: [SettingsLeftBody(plain: "Location Services", pane: "location"), SettingsLeftBody(plain: "Notifications", pane: "notifications")]))),
            Recorded.appResult("k3-bundle", "trashed"),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, trashedBytes: 1_190_000_000, quits: 1, settings: 1),
                                         freeBefore: FreeBody(raw: 48_200_000_000), freeAfter: FreeBody(raw: 48_200_000_000)))),
        ])
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.apps.first?.lines.count == 7)
        try await snapshot("uninstall-done-uninstall", window(app), tall: true)
    }
}
