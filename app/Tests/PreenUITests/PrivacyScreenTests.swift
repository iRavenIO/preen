import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Made-up traces for the pictures of the Privacy page: a long profile name, a line without a tick and a browser
/// macOS did not let Preen read.
extension Recorded {
    static let longProfile = "Profile of a very long name that somebody typed for the work account of the second office"

    static func trace(_ id: String, _ group: String, _ title: String, _ label: String, files: Int, blocked: String = "",
                      by: String = "", note: String = "", open: Bool = false) -> ItemBody {
        var i = ItemBody(id: id, path: home + "/Library/Application Support/x/\(id)", rule: "privacy.\(group)", module: "privacy",
                         group: group, title: title, risk: "never-auto", remove: "trash", sizeOnDisk: 4_200_000,
                         nominalSize: 4_200_000, lastUsed: ago(1), blocked: blocked, blockedBy: by, label: label, note: note,
                         members: (0..<files).map { "f\($0)" })
        if open { i.blocked = "owner-running"; i.blockedBy = "Google Chrome"; i.ownerID = "com.google.Chrome"
                  i.ownerQuittable = true; i.ownerKind = "app" }
        return i
    }

    static let historyWords = "Also clears the list of downloads and the suggestions in the address bar. Bookmarks, passwords, open tabs and downloaded files stay. If the browser syncs its history, it can come back."

    static let traces: [ItemBody] = [
        trace("h1", "browser-history", "Chrome history", "Profile 1", files: 7, note: historyWords, open: true),
        trace("h2", "browser-history", "Chrome history", longProfile, files: 3, note: historyWords),
        trace("h3", "browser-history", "Firefox history", "abc.default-release", files: 0, blocked: "firefox-history",
              by: "Firefox keeps history and bookmarks in one file. Clear the history in Firefox."),
        trace("c1", "browser-cookies", "Chrome cookies", "Profile 1", files: 2, note: "You will be signed out of websites.", open: true),
        trace("r1", "recent-items", "Recent documents", "", files: 1,
              note: "Clears the list of recent documents. The files themselves and the favourites in the Finder sidebar stay."),
    ]

    static let privacyHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
        HelloModule(id: "cleanup", title: "Cleanup", summary: "s"), HelloModule(id: "applications", title: "Applications", summary: "s"),
        HelloModule(id: "privacy", title: "Privacy", summary: "The history and cookies of browsers and the lists of recent items. Nothing is selected for you.")],
        capabilities: ["permissions"])

    static func privacySteps() -> [ScreenEngine.Step] {
        let groups = [("browser-history", "Browser history", 3), ("browser-cookies", "Browser cookies", 1), ("recent-items", "Recent items", 1)]
            .map { GroupBody(id: $0.0, title: $0.1, rules: ["privacy.\($0.0)"], items: $0.2, size: Int64($0.2) * 4_200_000) }
        return traces.map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
            .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1",
                notes: [NoteBody(rule: "privacy.browser-history", path: home + "/Library/Safari", reason: "no-access")],
                groups: groups, free: FreeBody(raw: 48_200_000_000, withPurgeable: 61_000_000_000))))]
    }

    static func privacyPlan() -> ScreenEngine.Step {
        let keeps = "The Trash keeps it until you empty it."
        return .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: [AcceptedBody(item: "h1", action: "trash", notes: [keeps]),
                       AcceptedBody(item: "h2", action: "trash", notes: [keeps]),
                       AcceptedBody(item: "c1", action: "trash", notes: ["You will be signed out of websites.", keeps])],
            ownerQuits: [OwnerQuitBody(bundleID: "com.google.Chrome", name: "Google Chrome", items: 2, bytes: 100)])))
    }
}

@Suite(.serialized) @MainActor
struct PrivacyScreenTests {
    private func page() async throws -> (AppModel, ModuleModel, ScreenEngine, TestClock) {
        let e = ScreenEngine()
        e.helloResult = Recorded.privacyHello
        e.script("scan", Recorded.privacySteps())
        e.script("plan", [Recorded.privacyPlan()])
        let clock = TestClock()
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()),
                           ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("privacy")
        let m = try #require(app.modules.first { $0.isPrivacy })
        await m.scan()
        return (app, m, e, clock)
    }

    /// The window at its least size; the picture is kept when PREEN_SCREENS_DIR is set.
    private func shot(_ app: AppModel, _ name: String, dark: Bool) throws {
        let r = ImageRenderer(content: window(app).frame(width: ScreenPictures.width(Metrics.minWidth), height: Metrics.minHeight)
            .environment(\.colorScheme, dark ? .dark : .light).preferredColorScheme(dark ? .dark : .light))
        r.scale = 1
        let cg = try #require(r.cgImage)
        #expect(cg.width == Int(ScreenPictures.width(Metrics.minWidth)) && cg.height == Int(Metrics.minHeight))
        let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
        #expect(png.count > 10_000)
        try ScreenPictures.write(name, dark ? .dark : .light, png)
    }

    @Test func thePageAtTheLeastWindowSize() async throws {
        let (app, m, _, _) = try await page()
        #expect(m.selected.isEmpty)
        m.openReview(group: "browser-history")
        for dark in [false, true] { try shot(app, "privacy-page", dark: dark) }
    }

    @Test func theConfirmationAtTheLeastWindowSize() async throws {
        let (app, m, _, clock) = try await page()
        for i in m.items where m.canSelect(i) { m.toggle(i) }
        await m.clean()
        for c in m.cleanPrompt?.ask ?? [] { m.setAsk(c.itemID, on: true) }
        clock.advance(1)
        await m.confirmClean()
        guard case .confirmPrivacy = m.state else { Issue.record("state: \(m.state)"); return }
        for dark in [false, true] { try shot(app, "privacy-confirm", dark: dark) }
    }

    @Test func theResultsAtTheLeastWindowSize() async throws {
        let (app, m, _, _) = try await page()
        #expect(m.onShowPermissions != nil)
        for dark in [false, true] { try shot(app, "privacy-results", dark: dark) }
    }
}
