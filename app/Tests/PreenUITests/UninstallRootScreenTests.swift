import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of the uninstall that the administrator's helper finishes: the app row, the one confirmation, the result.
/// The engine is a script: nothing is read, stopped or moved. Pictures go to PREEN_SCREENS_DIR.
@Suite(.serialized) @MainActor
struct UninstallRootScreenTests {
    private func scene(clock: TestClock = TestClock(), notes: [NoteBody] = []) async -> (ScreenEngine, AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.rootScan(notes: notes))
        e.script("permissions", [.event(.permissions(Recorded.permissionsList()))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello, capabilities: Recorded.rootCaps)
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        let m = app.selectedModule!
        await m.scan()
        m.dryRun = false
        m.openReview(group: "installed-apps")
        return (e, app, m)
    }

    private func row(_ m: ModuleModel, _ key: String) throws -> AppRow { try #require(m.appRows.first { $0.id == key }) }

    private func toPlan(_ e: ScreenEngine, _ m: ModuleModel, _ clock: TestClock, two: Bool = false) async throws -> AppPlanPreview {
        m.toggleUninstall(try row(m, "kr"))
        if two { m.toggleUninstall(try row(m, "kq")) }
        e.script("plan", [Recorded.rootPlan(two: two)])
        await m.clean()
        guard case .confirmPlan(let p) = m.state else { Issue.record("not confirming: \(m.state)"); throw CancellationError() }
        clock.advance(1)
        return p
    }

    @Test func theAppListOffersAnAppThatGoesToTheHelperAndKeepsTheOthersBlocked() async throws {
        let (_, app, m) = await scene()
        let r = try row(m, "kr")
        #expect(r.administrator?.files == 2 && m.uninstallTick(r).enabled)
        #expect(r.signedLine == "Signed by Relay Meet Ltd")
        #expect(try row(m, "km").rootBlockedReason == "macos" && !m.uninstallTick(try row(m, "km")).enabled)
        #expect(try row(m, "ke").holdsSystemExtension)
        try await snapshot("uninstall-root-40-apps-root-app-row", window(app), tall: true)
    }

    @Test func theConfirmationOfOneApp() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        let p = try await toPlan(e, m, clock)
        let a = try #require(p.apps.first)
        #expect(a.root?.personLine == "Your files: 1 item, 210 MB, to your Trash.")
        #expect(a.root?.adminLine == "As administrator: the app (1.10 GB) and 2 files, to your Trash.")
        #expect(a.root?.stopsLine == "Stopped first, as administrator: com.example.relaymeet.daemon.")
        try await snapshot("uninstall-root-41-uninstall-confirmation-one-app", window(app), tall: true)
    }

    @Test func theConfirmationOfTwoApps() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        let p = try await toPlan(e, m, clock, two: true)
        #expect(p.apps.count == 2 && p.totalsLine != nil)
        try await snapshot("uninstall-root-42-uninstall-confirmation-two-apps", window(app), tall: true)
    }

    @Test func whatWillHappenOpen() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        _ = try await toPlan(e, m, clock)
        try await snapshot("uninstall-root-43-what-will-happen-open", window(app).environment(\.rootStepsOpen, true), tall: true)
    }

    @Test func theResultWithRestore() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        _ = try await toPlan(e, m, clock)
        app.restores.helperReady = true
        e.script("execute", [
            Recorded.appResult("kr-support", "trashed"),
            Recorded.rootResult("kr-bundle", path: "/Applications/Relay Meet.app", bytes: 1_100_000_000, restore: Recorded.bigRestore, record: "m-1"),
            Recorded.rootResult("kr-daemon", path: "/Library/LaunchDaemons/com.example.relaymeet.daemon.plist", bytes: 4_096, restore: Recorded.smallRestore, record: "m-2"),
            Recorded.rootResult("kr-helper", path: "/Library/PrivilegedHelperTools/com.example.relaymeet.daemon", bytes: 8_192, restore: Recorded.smallRestore, record: "m-3"),
            .event(.appDone(AppDoneEvent(appKey: "kr", bundleID: "com.example.relaymeet.app", name: "Relay Meet", item: "kr-bundle", state: "uninstalled"))),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 4, trashedBytes: 1_310_012_288),
                                         administrator: RootRunPart(trashed: 3, trashedBytes: 1_100_012_288), rescan: true))),
        ])
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.rescan && r.apps.first?.engineState == "uninstalled" && r.apps.first?.byAdministrator == true)
        try await snapshot("uninstall-root-44-uninstall-result-with-restore", window(app), tall: true)
    }

    @Test func theResultOfAnAppTheHelperGaveNoAnswerFor() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        _ = try await toPlan(e, m, clock)
        e.script("execute", [
            Recorded.appResult("kr-support", "trashed"),
            Recorded.rootResult("kr-bundle", path: "/Applications/Relay Meet.app", bytes: 0, state: "failed", reason: "failed",
                                detail: "the run did not end well (the helper said: x); the item may have been moved, look in the log", restore: nil, record: ""),
            .event(.appDone(AppDoneEvent(appKey: "kr", bundleID: "com.example.relaymeet.app", name: "Relay Meet", item: "kr-bundle", state: "unknown", reason: "failed",
                                         note: "Preen got no answer from the administrator helper. Part of Relay Meet may have been moved: look in your Trash, then scan again."))),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 1, failed: 1, trashedBytes: 210_000_000), rescan: false))),
        ])
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.hasUnknownApp)
        try await snapshot("uninstall-root-50-uninstall-no-answer", window(app), tall: true)
    }

    @Test func theResultOfAnAppWithFilesThatStayedUnderLibrary() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        _ = try await toPlan(e, m, clock)
        e.script("execute", [
            Recorded.appResult("kr-support", "trashed"),
            Recorded.rootResult("kr-bundle", path: "/Applications/Relay Meet.app", bytes: 1_100_000_000, restore: Recorded.bigRestore, record: "m-1"),
            Recorded.rootResult("kr-daemon", path: "/Library/LaunchDaemons/com.example.relaymeet.daemon.plist", bytes: 0, state: "failed", reason: "busy",
                                detail: "the file is in use", restore: nil, record: ""),
            Recorded.rootResult("kr-helper", path: "/Library/PrivilegedHelperTools/com.example.relaymeet.daemon", bytes: 8_192, restore: Recorded.smallRestore, record: "m-3"),
            .event(.appDone(AppDoneEvent(appKey: "kr", bundleID: "com.example.relaymeet.app", name: "Relay Meet", item: "kr-bundle", state: "uninstalled",
                                         note: "Relay Meet is uninstalled, but 1 of its files under /Library stayed: /Library/LaunchDaemons/com.example.relaymeet.daemon.plist."))),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 3, failed: 1, trashedBytes: 1_310_012_288),
                                         administrator: RootRunPart(trashed: 2, trashedBytes: 1_100_008_192), rescan: true))),
        ])
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.apps.first?.done == true && r.apps.first?.engineNote.contains("stayed") == true)
        try await snapshot("uninstall-root-51-uninstall-files-stayed", window(app), tall: true)
    }

    @Test func theSystemExtensionRow() async throws {
        let (_, app, m) = await scene()
        let r = try row(m, "ke")
        #expect(m.uninstallTick(r).reason == AppRootText.systemExtension("Net Filter"))
        m.appQuery = "Net"
        try await snapshot("uninstall-root-45-system-extension-row", window(app), tall: true)
    }

    @Test func appManagementAsksForItsPane() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        _ = try await toPlan(e, m, clock)
        e.script("execute", [
            Recorded.appResult("kr-support", "trashed"),
            Recorded.rootResult("kr-bundle", path: "/Applications/Relay Meet.app", bytes: 0, state: "failed", reason: "app-management",
                                restore: nil, record: ""),
            Recorded.rootResult("kr-daemon", path: "/Library/LaunchDaemons/com.example.relaymeet.daemon.plist", bytes: 0, state: "skipped",
                                reason: "app-incomplete", detail: "the app was not moved, so its files under /Library stay", restore: nil, record: ""),
            .event(.appDone(AppDoneEvent(appKey: "kr", bundleID: "com.example.relaymeet.app", name: "Relay Meet", item: "kr-bundle",
                                         state: "not-uninstalled", reason: "app-management",
                                         note: "not uninstalled; macOS did not let Preen remove apps; its files are in the Trash and its permissions were reset (Camera)"))),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 1, skipped: 1, failed: 1, trashedBytes: 210_000_000),
                                         rescan: true))),
        ])
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.apps.first?.paneKey == "app-management")
        try await snapshot("uninstall-root-46-app-management", window(app), tall: true)
    }

    @Test func aFailureIsPlainTextWithOneSmallSign() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        _ = try await toPlan(e, m, clock)
        e.script("execute", [
            Recorded.appResult("kr-support", "trashed"),
            Recorded.rootResult("kr-bundle", path: "/Applications/Relay Meet.app", bytes: 0, state: "failed", reason: "stop-failed",
                                restore: nil, record: ""),
            .event(.appDone(AppDoneEvent(appKey: "kr", bundleID: "com.example.relaymeet.app", name: "Relay Meet", item: "kr-bundle",
                                         state: "not-uninstalled", reason: "stop-failed",
                                         note: "not uninstalled; a job of the app could not be stopped; its files are in the Trash"))),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 1, failed: 1, trashedBytes: 210_000_000)))),
        ])
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.results.contains { $0.state == "failed" && $0.reason == "stop-failed" })
        try await snapshot("uninstall-root-47-failure-calm", window(app), tall: true)
    }

    @Test func theConfirmationAtTheSmallestWindow() async throws {
        let clock = TestClock()
        let (e, app, m) = await scene(clock: clock)
        _ = try await toPlan(e, m, clock, two: true)
        let framed = window(app).frame(width: Metrics.minWidth, height: Metrics.minHeight).preferredColorScheme(.dark)
        let r = ImageRenderer(content: framed)
        r.scale = 1
        let cg = try #require(r.cgImage, "no image")
        let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
        #expect(cg.width == Int(Metrics.minWidth) && cg.height == Int(Metrics.minHeight) && png.count > 10_000)
        try ScreenPictures.keep("uninstall-root-48-sheet-at-min-size",
                                view: window(app).frame(width: Metrics.minWidth, height: Metrics.minHeight))
    }
}
