import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Updates page at the least window size, with made-up apps. No server is asked, no app is touched, and Show in
/// Finder is a stand-in.
@Suite(.serialized) @MainActor
struct UpdatesScreenTests {
    private static let long = String(repeating: "Averyvery", count: 23).prefix(200).description

    private static func event(_ object: [String: Any]) -> ScreenEngine.Step {
        .event(try! EngineEvent.decode(line: try! JSONSerialization.data(withJSONObject: object)))
    }

    private static func row(_ id: String, _ name: String, _ state: String = "newer") -> [String: Any] {
        var o: [String: Any] = ["id": id, "name": name, "path": "/Applications/\(id).app", "bundle_id": id,
                                "version": "1.0", "source": "sparkle", "state": state, "size": 12_000_000]
        if state == "newer" { o["new_version"] = "2.0" }
        return o
    }

    private static var mixed: [[String: Any]] {
        [row("a", "Reader"), row("b", "Writer"), row("c", "Painter", "needs-newer-macos"), row("d", "Player", "failed"),
         row("e", "Mailer", "not-secure"), row("f", "Clock", "current"), row("g", "Notes", "store"),
         row("h", "Tool", "cannot-check")]
    }

    private static func list(_ apps: [[String: Any]]) -> ScreenEngine.Step {
        event(["type": "updates", "request_id": "x", "apps": apps, "cut": false, "checked_at": ""])
    }

    private static func done(_ state: String, reason: String = "") -> ScreenEngine.Step {
        event(["type": "update_done", "request_id": "x", "id": "a", "state": state, "reason": reason, "version": "2.0",
               "in_trash": state == "installed", "ran": true, "reopened": false, "no_key": false])
    }

    private static func progress(_ step: String) -> ScreenEngine.Step {
        event(["type": "update_progress", "request_id": "x", "id": "a", "step": step, "done": 4, "total": 10])
    }

    private func page(_ apps: [[String: Any]] = mixed, check: Bool = true) async throws -> (ScreenEngine, AppModel, UpdatesModel) {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "s")],
            capabilities: [updatesCheckCapability, updateInstallCapability, maintenanceCapability])
        e.script("updates_check", [Self.list(apps)])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen(updatesPageID)
        let m = try #require(app.updates)
        if check { await m.check() }
        return (e, app, m)
    }

    private func shot(_ app: AppModel, _ name: String) throws {
        for dark in [false, true] {
            let r = ImageRenderer(content: window(app).frame(width: ScreenPictures.width(Metrics.minWidth), height: Metrics.minHeight)
                .environment(\.colorScheme, dark ? .dark : .light).preferredColorScheme(dark ? .dark : .light))
            r.scale = 1
            let cg = try #require(r.cgImage)
            #expect(cg.width == Int(ScreenPictures.width(Metrics.minWidth)) && cg.height == Int(Metrics.minHeight))
            let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
            #expect(png.count > 10_000)
            try ScreenPictures.write(name, dark ? .dark : .light, png)
        }
    }

    /// A run held at `step`, then the picture, then its end.
    private func running(_ name: String, _ step: String) async throws {
        let (e, app, m) = try await page()
        e.script("update_install", [Self.progress(step), .hold])
        m.ask("a")
        let t = Task { await m.confirm() }
        try await waitUntil("the step") { m.running?.total == 10 }
        try shot(app, name)
        e.finishHeld()
        await t.value
    }

    private func finished(_ name: String, _ end: ScreenEngine.Step) async throws {
        let (e, app, m) = try await page()
        e.script("update_install", [end])
        m.ask("a")
        await m.confirm()
        try shot(app, name)
    }

    @Test func picturesBeforeAndWhileChecking() async throws {
        let (e, app, m) = try await page(check: false)
        try shot(app, "updates-before")
        #expect(e.requestTypes.filter { $0 == "updates_check" }.isEmpty)
        e.script("updates_check", [Self.event(["type": "updates_progress", "request_id": "x", "done": 3, "total": 40]), .hold])
        let t = Task { await m.check() }
        try await waitUntil("the progress") { m.checking?.done == 3 }
        try shot(app, "updates-checking")
        e.finishHeld()
        await t.value
    }

    @Test func picturesOfTheListAndTheQuestion() async throws {
        let (_, app, m) = try await page()
        try shot(app, "updates-list")
        m.ask("a")
        try shot(app, "updates-confirm")
    }

    @Test func picturesOfTheNewStatesAndAMajorUpgrade() async throws {
        var major = Self.row("a", "Reader")
        major["developer"] = "Example Software Company Limited"
        major["major"] = true
        var inApp = Self.row("b", "Writer", "newer-in-app")
        inApp["new_version"] = "3.0"
        let (e, app, m) = try await page(check: false)
        e.script("updates_check", [Self.list([major, inApp, Self.row("c", "Painter", "not-for-this-mac")])])
        await m.check()
        try shot(app, "updates-more-states")
        m.ask("a")
        try shot(app, "updates-more-major")
        m.back()
        e.script("update_install", [Self.done("unchanged", reason: "background")])
        m.ask("a")
        await m.confirm()
        try shot(app, "updates-more-background")
    }

    @Test func picturesOfARunAndItsEnds() async throws {
        try await running("updates-downloading", "download")
        try await finished("updates-updated", Self.done("installed"))
        try await finished("updates-unchanged", Self.done("unchanged", reason: "app-management"))
        try await finished("updates-unknown", Self.done("unknown"))
    }

    @Test func picturesOfNothingNewAndOfALeftover() async throws {
        let (_, current, _) = try await page([Self.row("f", "Clock", "current")])
        try shot(current, "updates-all-current")
        let (_, none, _) = try await page([])
        try shot(none, "updates-no-apps")
        let (_, some, _) = try await page([Self.row("f", "Clock", "current"), Self.row("d", "Player", "failed")])
        try shot(some, "updates-no-newer")
        let (e, app, m) = try await page(check: false)
        e.script("updates_check", [Self.event(["type": "leftover", "request_id": "x", "path": "/tmp/made/updates/1",
                                               "name": "Reader"]), Self.list(Self.mixed)])
        await m.check()
        try shot(app, "updates-leftover")
    }

    @Test func picturesOfLongNamesAndThreeHundredApps() async throws {
        let (_, long, m) = try await page([Self.row("a", Self.long)])
        try shot(long, "updates-long-names")
        m.ask("a")
        try shot(long, "updates-long-confirm")
        let (_, many, n) = try await page((0..<300).map { Self.row("a\($0)", "App \($0)") })
        #expect(n.newerCount == 300)
        try shot(many, "updates-300")
    }

    private func host(_ m: UpdatesModel, _ recorder: FrameRecorder, auto: AutoUpdates? = nil, own: SelfUpdate? = nil, store: @escaping @MainActor () -> Void = {},
                      reveal: @escaping @MainActor (String) -> Void = { _ in }) -> NSWindow {
        TestApp.start()
        let size = NSSize(width: 800, height: 2400)
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: UpdatesView(model: m, auto: auto, own: own, reveal: reveal, openStore: store, storeIsAutomatic: false)
            .frame(width: size.width, height: size.height).recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        return w
    }

    private func click(_ w: NSWindow, _ name: String, _ recorder: FrameRecorder) async throws {
        try await waitUntil(name) { recorder.frames[name] != nil }
        try await settle(w, recorder)
        let f = try #require(recorder.frames[name])
        let h = try #require(w.contentView?.bounds.height)
        try await Mouse.click(w, at: NSPoint(x: f.midX, y: h - f.midY), recorder: recorder)
    }

    private struct NoHold: UpdateConditions { func hold() async -> UpdateHold? { nil } }

    private func byItself(_ m: UpdatesModel) -> AutoUpdates {
        let store = MemoryPreferenceStore()
        return AutoUpdates(scans: ScanScheduler(store: store), updates: { m }, conditions: NoHold(), store: store, now: { Recorded.now })
    }

    /// The switch only asks. After the yes the closed app is updated, the open one waits, and its button asks it to quit.
    @Test func clicksOnTheUpdatesThatRunByThemselves() async throws {
        let (e, app, m) = try await page(check: false)
        let recorder = FrameRecorder(), auto = byItself(m)
        app.autoUpdates = auto
        let w = host(m, recorder, auto: auto)
        defer { w.close() }
        try await click(w, "auto-updates-switch", recorder)
        #expect(auto.asking && !auto.isOn && e.updateRequests.isEmpty)
        try shot(app, "updates-auto-question")
        try await click(w, "auto-updates-cancel", recorder)
        #expect(!auto.asking && !auto.isOn)

        try await click(w, "auto-updates-switch", recorder)
        try await Task.sleep(for: .seconds(ModuleModel.armAfter + 0.3))
        func end(_ id: String, _ state: String, _ reason: String) -> [ScreenEngine.Step] {
            [Self.event(["type": "update_done", "request_id": "x", "id": id, "state": state, "reason": reason, "version": "2.0"])]
        }
        e.scriptEach("update_install", [end("a", "installed", ""), end("b", "unchanged", "open")])
        try await click(w, "auto-updates-yes", recorder)
        try await waitUntil("the first run") { auto.scans.lastRuns[.appUpdates] != nil }
        #expect(auto.isOn && e.updateRequests == ["a 2.0", "b 2.0"])
        try await settle(w, recorder)
        #expect(recorder.marks["auto-updates-ready:/Applications/b.app"] == "2.0")
        #expect(recorder.marks["auto-updates-entry:/Applications/a.app"] == "installed")
        try shot(app, "updates-auto-on")

        e.scriptEach("update_install", [end("b", "installed", "")])
        try await click(w, "auto-updates-install", recorder)
        try await waitUntil("the second update") { auto.ready.isEmpty && !auto.working }
        #expect(auto.history.map(\.name) == ["Writer", "Reader"])
    }

    @Test func theAppStoreIsOpenedByItsButton() async throws {
        let (_, _, m) = try await page()
        let recorder = FrameRecorder()
        var opened = 0
        let w = host(m, recorder, store: { opened += 1 })
        defer { w.close() }
        try await click(w, "updates-open-store", recorder)
        #expect(opened == 1 && recorder.marks["updates-store"] == AppStoreUpdates.words(false))
    }

    private struct NoHelper: PreenInstalling {
        func ready() async -> Bool { false }
        func install(_ file: URL) async throws {}
    }

    @Test func clicksOnPreensOwnUpdate() async throws {
        let (e, app, m) = try await page(check: false)
        let recorder = FrameRecorder()
        let own = SelfUpdate(client: e, installer: NoHelper(), current: "0.18.0", store: MemoryPreferenceStore())
        var shown: [String] = []
        own.canQuit = { true }
        own.reveal = { shown.append($0) }
        app.selfUpdate = own
        e.script("self_check", [Self.event(["type": "self_update", "request_id": "x", "state": "newer", "version": "0.18.0", "new_version": "0.19.0", "size": 7])])
        e.script("self_fetch", [Self.event(["type": "self_ready", "request_id": "x", "state": "ready", "new_version": "0.19.0", "path": "/made/Preen.pkg"])])
        let w = host(m, recorder, own: own)
        defer { w.close() }
        try await click(w, "self-update-check", recorder)
        try await waitUntil("the package") { own.package != nil && !own.isBusy }
        try shot(app, "updates-preen-ready")
        try await click(w, "self-update-install", recorder)
        try await waitUntil("the Finder") { !shown.isEmpty }
        #expect(shown == ["/made/Preen.pkg"])
        try await settle(w, recorder)
        #expect(recorder.marks["self-update"] == SelfUpdateText.byHand)
    }

    @Test func anAppCanBeLeftOut() async throws {
        let (_, _, m) = try await page()
        let recorder = FrameRecorder(), auto = byItself(m)
        auto.scans.schedules.appUpdates.frequency = .daily
        let w = host(m, recorder, auto: auto)
        defer { w.close() }
        try await click(w, "update-leave-out:a", recorder)
        #expect(auto.leftOut == ["/Applications/a.app": "Reader"])
        try await click(w, "auto-updates-include:/Applications/a.app", recorder)
        #expect(auto.leftOut.isEmpty)
    }

    @Test func clicksOnCheckUpdateCancelAndShowInFinder() async throws {
        let (e, _, m) = try await page(check: false)
        let recorder = FrameRecorder()
        var shown: [String] = []
        let w = host(m, recorder, reveal: { shown.append($0) })
        defer { w.close() }
        // Time for a page that would ask on opening to do it.
        try await settle(w, recorder)
        try await Task.sleep(for: .milliseconds(300))
        #expect(e.requestTypes.filter { $0 == "updates_check" }.isEmpty)
        try await click(w, "updates-check", recorder)
        try await waitUntil("the list") { m.checked }
        #expect(e.requestTypes.filter { $0 == "updates_check" }.count == 1)

        try await click(w, "update:a", recorder)
        #expect(m.question?.id == "a" && e.updateRequests.isEmpty, "the button only asks")
        try await click(w, "update-cancel", recorder)
        #expect(m.question == nil && e.updateRequests.isEmpty)

        e.script("update_install", [Self.progress("download"), .hold])
        e.onCancel([try EngineEvent.decode(line: Data(
            #"{"type":"update_done","request_id":"x","id":"a","state":"unchanged","reason":"cancelled"}"#.utf8))])
        try await click(w, "update:a", recorder)
        // The button of a question works only after half a second, so that a double click answers nothing.
        try await Task.sleep(for: .seconds(ModuleModel.armAfter + 0.3))
        try await click(w, "update-confirm", recorder)
        try await waitUntil("the download") { m.running?.total == 10 }
        #expect(e.updateRequests == ["a 2.0"])
        try await click(w, "update-stop:a", recorder)
        try await waitUntil("the end") { !m.isUpdating }
        #expect(m.results["a"]?.reason == "cancelled" && recorder.marks["update-result:a"] == "unchanged")
        try await click(w, "update-show:a", recorder)
        #expect(shown == ["/Applications/a.app"])

        try await click(w, "updates-group:store", recorder)
        #expect(!m.openGroups.contains(.store) && m.openGroups.contains(.newerInApp))
    }

    @Test func theSidebarShowsTheNumberOnlyAfterACheck() async throws {
        let (_, app, m) = try await page(check: false)
        let recorder = FrameRecorder()
        TestApp.start()
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 240, height: 720),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: Sidebar(app: app).frame(width: 240, height: 720)
            .recordingStill(recorder))
        w.orderFrontRegardless()
        defer { w.close() }
        try await waitUntil("the row") { recorder.frames["sidebar:updates"] != nil }
        #expect(recorder.marks["sidebar-count:updates"] == nil)
        await m.check()
        try await waitUntil("the number") { recorder.marks["sidebar-count:updates"] == "2" }
    }

    /// The names VoiceOver can say, in the order it meets them.
    private func spoken(_ m: UpdatesModel, until: String) async throws -> [String] {
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let w = host(m, FrameRecorder())
        defer { w.close() }
        let host = try #require(w.contentView)
        var names: [String] = []
        func walk(_ node: Any, _ depth: Int) {
            guard depth < 40, let o = node as? NSObject else { return }
            for key in ["accessibilityLabel", "accessibilityTitle", "accessibilityValue"] where o.responds(to: Selector((key))) {
                if let s = o.value(forKey: key) as? String, !s.isEmpty { names.append(s) }
            }
            guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
            for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { walk(c, depth + 1) }
        }
        for _ in 0..<600 where !names.contains(until) {
            try await Task.sleep(for: .milliseconds(10))
            names = []
            walk(host, 0)
        }
        return names
    }

    @Test func theButtonsHaveNamesInReadingOrder() async throws {
        let (_, _, m) = try await page()
        let names = try await spoken(m, until: "Update Writer")
        let order = [UpdatesText.title, "Update Reader", "Update Writer", "Needs a newer macOS, 1 app",
                     "Preen cannot check, 1 app"].map { names.firstIndex(of: $0) }
        #expect(order.allSatisfy { $0 != nil } && order.compactMap { $0 } == order.compactMap { $0 }.sorted(),
                "\(names)")
    }
}
