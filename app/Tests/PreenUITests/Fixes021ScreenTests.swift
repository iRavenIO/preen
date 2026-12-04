import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of the fixes of version 0.2.1: the Startup screen with a privacy list that macOS keeps to itself, a switch
/// off that cannot be undone, a refusal, the Apps screen with an app that needs the helper, and the result of a failed
/// uninstall. Each is drawn at 900 by 600 and at the default window size, in the dark and the light look. The folder
/// is named by PREEN_FIXES_DIR; without it the pictures are only checked.
@MainActor
private func fixShot(_ name: String, _ view: some View) async throws {
    for (w, h) in [(900.0, 600.0), (1100.0, 720.0)] {
        for dark in [true, false] {
            func draw() throws -> Data {
                let r = ImageRenderer(content: view.frame(width: w, height: h).preferredColorScheme(dark ? .dark : .light))
                r.scale = 1
                let cg = try #require(r.cgImage, "no image for \(name)")
                #expect(cg.width == Int(w) && cg.height == Int(h))
                return try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
            }
            // The first draws of a process differ by a few bytes: draw until three in a row are the same.
            var last = try draw()
            var run = 1
            for _ in 0..<30 where run < 3 {
                try await Task.sleep(for: .milliseconds(20))
                let next = try draw()
                let same = next == last
                run = same ? run + 1 : 1
                last = next
            }
            #expect(last.count > 10_000, "\(name) looks empty")
            if let dir = ProcessInfo.processInfo.environment["PREEN_FIXES_DIR"], !dir.isEmpty {
                try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
                let file = "\(name)-\(Int(w))x\(Int(h))-\(dark ? "dark" : "light").png"
                try last.write(to: URL(fileURLWithPath: dir).appendingPathComponent(file))
            }
        }
    }
}

extension Recorded {
    /// A launch agent that macOS cannot switch on again for Preen, and rows whose privacy lists are unknown for two reasons.
    static let fixRows: [StartupRowBody] = [
        StartupRowBody(id: "f1", kind: "agent", scope: "user", label: "com.example.sync", plist: home + "/Library/LaunchAgents/com.example.sync.plist",
                       program: "/opt/homebrew/bin/syncd", programState: "present", starts: ["at load"], enabled: "on", loaded: "yes",
                       running: "yes", change: "you", grantsState: "unknown", grantsReason: "macos-refuses", oneWay: true),
        StartupRowBody(id: "f2", kind: "agent", scope: "user", label: "com.example.backup", plist: home + "/Library/LaunchAgents/com.example.backup.plist",
                       program: "/usr/local/bin/backup", programState: "present", starts: ["at load"], enabled: "on", loaded: "yes",
                       running: "no", change: "you", grantsState: "unknown", grantsReason: "no-access"),
        StartupRowBody(id: "f3", kind: "agent", scope: "user", label: "com.example.notes", plist: home + "/Library/LaunchAgents/com.example.notes.plist",
                       app: "com.example.notes", appName: "Notes Helper", program: "/Applications/Notes Helper.app/Contents/MacOS/helper",
                       programState: "present", starts: ["at load"], enabled: "off", loaded: "no", running: "no", change: "you",
                       grantsState: "unknown", grantsReason: "macos-refuses"),
    ]

    static func fixedAppItems() -> [ItemBody] {
        let size: Int64 = 410_000_000
        let hs = ItemBody(id: "k9-bundle", path: "/Applications/Headspace.app", rule: "apps.bundle", module: "applications",
                          group: "installed-apps", title: "Headspace.app", risk: "review", remove: "trash", sizeOnDisk: size,
                          nominalSize: size, lastUsed: ago(40), appKey: "k9", app: "com.headspace.app", appName: "Headspace",
                          part: "bundle", match: "bundle", appDefault: false, needsHelper: true)
        let hsData = ItemBody(id: "k9-support", path: home + "/Library/Application Support/Headspace", rule: "apps.part",
                              module: "applications", group: "installed-apps", title: "Headspace", risk: "review", remove: "trash",
                              sizeOnDisk: 38_000_000, nominalSize: 38_000_000, lastUsed: ago(40), appKey: "k9", app: "com.headspace.app",
                              appName: "Headspace", part: "support", match: "id", appDefault: true)
        return appItems + [hs, hsData]
    }
}

@Suite(.serialized) @MainActor
struct Fixes021ScreenTests {
    private func startupWindow(_ e: ScreenEngine, clock: TestClock = TestClock()) async -> (AppModel, StartupModel) {
        e.helloResult = Recorded.startupHello
        e.script("startup", [Recorded.startupEvent(rows: Recorded.fixRows)])
        let app = AppModel(client: e, now: { clock.date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.startupID
        let m = app.startup!
        await m.load()
        return (app, m)
    }

    @Test func theStartupListSaysWhyAPrivacyListIsUnknown() async throws {
        let (app, m) = await startupWindow(ScreenEngine())
        let lines = m.snapshot!.rows.compactMap(StartupText.grantsLine)
        #expect(lines.contains("What it may do: unknown. macOS keeps this list to itself on this version."))
        #expect(lines.contains("What it may do: unknown. Give Preen Full Disk Access to see them."))
        #expect(m.readFailure == nil)
        try await fixShot("startup-list", window(app))
    }

    @Test func theSwitchOffOfARowThatCannotBeSwitchedOnAgain() async throws {
        let clock = TestClock()
        let (app, m) = await startupWindow(ScreenEngine(), clock: clock)
        m.ask(.disable, m.snapshot!.rows[0])
        let lines = StartupText.confirmLines(m.snapshot!.rows[0], .disable)
        #expect(lines.contains("Preen cannot switch it on again: its program is not the system's own."))
        try await fixShot("startup-switch-off-one-way", window(app))
    }

    @Test func aRefusalShowsItsReasonOnceAndTheListIsReadAgain() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await startupWindow(e, clock: clock)
        e.script("startup_change", [Recorded.startupDone("disable", state: "refused", reason: "not-offered",
                                                         detail: "this action is not offered for this item; take a new snapshot",
                                                         label: "com.example.sync")])
        m.ask(.disable, m.snapshot!.rows[0])
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome?.state == "refused" && m.outcome?.detail.isEmpty == true)
        try await fixShot("startup-refused", window(app))
    }

    private func appsWindow(_ e: ScreenEngine, clock: TestClock = TestClock()) async -> (AppModel, ModuleModel) {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello,
                                   capabilities: ["uninstall-root", "quit-to-uninstall", "permissions"])
        let app = AppModel(client: e, now: { clock.date }, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        return (app, app.selectedModule!)
    }

    @Test func theAppsScreenListsAnAppThatNeedsTheHelper() async throws {
        let e = ScreenEngine()
        let items = Recorded.fixedAppItems()
        e.script("scan", Recorded.appsScan(items: items, groups: [
            GroupBody(id: "installed-apps", title: "Installed apps", rules: ["apps.bundle", "apps.part"],
                      items: items.filter { $0.group == "installed-apps" }.count,
                      size: items.filter { $0.group == "installed-apps" }.reduce(0) { $0 + $1.sizeOnDisk }),
            GroupBody(id: "leftovers", title: "Leftovers of removed apps", rules: ["apps.leftover"],
                      items: items.filter { $0.group == "leftovers" }.count,
                      size: items.filter { $0.group == "leftovers" }.reduce(0) { $0 + $1.sizeOnDisk }),
        ]))
        let (app, m) = await appsWindow(e)
        await m.scan()
        m.openReview(group: "installed-apps")
        let row = try #require(m.appRows.first { $0.id == "k9" })
        #expect(row.size >= 410_000_000 && !m.uninstallTick(row).enabled)
        #expect(m.uninstallTick(row).reason == "An administrator must remove this app. Switch on Preen's helper, then scan again.")
        try await fixShot("apps-needs-helper", window(app))

        // The helper is ready now, but this scan had no root part, and something is ticked.
        m.toggle(try #require(m.items.first { $0.id == "k1-support" }))
        await m.helperReadinessChanged(ready: true)
        #expect(m.rootPartMissing && m.uninstallTick(row).reason == "Preen's helper took no part in this scan.")
        try await fixShot("apps-helper-ready-scan-again", window(app))
    }

    @Test func theResultOfAnUninstallThatDidNotHappen() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        let (app, m) = await appsWindow(e, clock: clock)
        await m.scan()
        m.dryRun = false
        m.openReview(group: "installed-apps")
        let row = try #require(m.appRows.first { $0.id == "k1" })
        m.toggleUninstall(row)
        let ids = m.selected.sorted()
        e.script("plan", [Recorded.plan(ids)])
        let said = "an administrator must remove this app; switch on Preen's helper, then scan again"
        var steps: [ScreenEngine.Step] = []
        for id in ids {
            let it = Recorded.appItems.first { $0.id == id }
            let isBundle = id == "k1-bundle"
            steps.append(.event(.result(ResultEvent(requestID: "x", item: id, path: it?.path ?? "", state: isBundle ? "failed" : "skipped",
                                                    reason: isBundle ? "needs-helper" : "app-stays", detail: isBundle ? said
                                                    : "the app could not be removed, so its files were left alone",
                                                    stoppedJobs: isBundle ? ["com.example.pixelstudio.agent"] : [],
                                                    stoppedText: isBundle ? "Preen stopped its jobs: com.example.pixelstudio.agent. They start again at the next login." : ""))))
        }
        steps.append(.event(.appDone(AppDoneEvent(appKey: "k1", name: "Pixel Studio", item: "k1-bundle", state: "not-uninstalled", note: "not uninstalled; " + said,
                                                     stoppedJobs: ["com.example.pixelstudio.agent"],
                                                     stoppedText: "Preen stopped its jobs: com.example.pixelstudio.agent. They start again at the next login."))))
        steps.append(.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(skipped: ids.count - 1, failed: 1),
                                                  freeBefore: FreeBody(raw: 48_200_000_000), freeAfter: FreeBody(raw: 48_200_000_000)))))
        e.script("execute", steps)
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        let a = try #require(r.apps.first)
        #expect(a.quiet && !r.costsSomething)
        #expect(a.cause == "An administrator must remove this app. Switch on Preen's helper, then scan again.")
        // The cause is told once: the card has it, the Failed list only the short sentence.
        let failed = try #require(r.results.first { $0.itemID == "k1-bundle" })
        #expect(r.appItemIDs.contains(failed.itemID))
        #expect(a.afterLine == "The app could not be removed, so its files were left alone. Preen stopped its jobs: com.example.pixelstudio.agent. They start again at the next login.")
        #expect(failed.shortReasonText == "An administrator must remove this app. Switch on Preen's helper, then scan again.")
        try await fixShot("apps-result-not-uninstalled", window(app))
    }

    @Test func theResultOfAnUninstallThatLeftFilesOnTheMac() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        let (app, m) = await appsWindow(e, clock: clock)
        await m.scan()
        m.dryRun = false
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try #require(m.appRows.first { $0.id == "k1" }))
        let ids = m.selected.sorted()
        e.script("plan", [Recorded.plan(ids)])
        var steps: [ScreenEngine.Step] = ids.map { Recorded.appResult($0, "trashed") }
        let left = ["/Library/PrivilegedHelperTools/com.example.pixelstudio.helper", Recorded.home + "/Library/Caches/com.example.pixelstudio"]
        steps.append(.event(.appDone(AppDoneEvent(appKey: "k1", name: "Pixel Studio", item: "k1-bundle", state: "uninstalled", left: left))))
        steps.append(.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: ids.count, trashedBytes: 1_100_000_000),
                                                  freeBefore: FreeBody(raw: 48_200_000_000), freeAfter: FreeBody(raw: 48_200_000_000)))))
        e.script("execute", steps)
        await m.clean()
        clock.advance(1)
        await m.confirmPlan()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(try #require(r.apps.first).leftOnMac == left)
        try await fixShot("apps-result-left-on-mac", window(app))
    }
}
