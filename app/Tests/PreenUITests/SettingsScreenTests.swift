import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// Settings with all its groups, the Help sheet and the page that asks for Full Disk Access: their pictures, their
// clicks and the names of their controls. The services are fakes, so nothing is registered and no permission is asked.

/// A window off the screen around one view, with its frames recorded.
@MainActor
func partWindow(_ view: some View, size: NSSize, recorder: FrameRecorder) async throws -> NSWindow {
    _ = NSApplication.shared
    let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                     styleMask: [.borderless], backing: .buffered, defer: false)
    w.isReleasedWhenClosed = false
    w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
        .environment(\.renderNow, Recorded.now).recordingStill(recorder))
    w.orderFrontRegardless()
    w.contentView?.layoutSubtreeIfNeeded()
    try await Task.sleep(for: .milliseconds(300))
    try await settle(w, recorder)
    return w
}

@MainActor
func partClick(_ w: NSWindow, _ name: String, _ recorder: FrameRecorder) async throws {
    let f = try #require(recorder.frames[name], "no \(name)")
    let h = try #require(w.contentView?.bounds.height)
    try await Mouse.click(w, at: NSPoint(x: f.midX, y: h - f.midY), recorder: recorder)
    try await Task.sleep(for: .milliseconds(150))
}

private struct SilentPoster: AlertPoster {
    func allowed() async -> Bool { false }
    func ask() async -> Bool { false }
    func post(_ alert: PostedAlert) async {}
}

private final class FakeLogin: LoginLaunchService, @unchecked Sendable {
    var state: LoginLaunchState { .needsApproval }
    func turnOn() throws {}
    func turnOff() throws {}
}

@Suite(.serialized) @MainActor
struct SettingsScreenTests {
    private func scene() async throws -> (AppModel, AlertWatcher, ScanScheduler) {
        let e = ScreenEngine()
        let (app, _) = try await menuBarScene(e, start: false)
        let alerts = AlertWatcher(app: app, client: e, poster: SilentPoster(), store: MemoryPreferenceStore(), ticker: StillTicker())
        await alerts.askPermission()
        let store = MemoryPreferenceStore()
        var x = ScanSchedules()
        x.cleanupSize = ScheduleSetting(.weekly, hour: 12, minute: 0, weekday: 2)
        x.save(to: store)
        let scans = ScanScheduler(store: store, ticker: StillTicker())
        scans.setRunner(.cleanupSize) { true }
        scans.setRunner(.protectionQuick) { true }
        return (app, alerts, scans)
    }

    private func settings(_ app: AppModel, _ alerts: AlertWatcher, _ scans: ScanScheduler) -> SettingsView {
        SettingsView(preferences: app.preferences, app: app, login: LoginLaunchModel(service: FakeLogin()), alerts: alerts,
                     scans: scans, protectionOn: true)
    }

    @Test func allGroups() async throws {
        let (app, alerts, scans) = try await scene()
        let view = settings(app, alerts, scans).environment(\.staticRender, true).environment(\.staticFullHeight, true)
        try ScreenPictures.keep("settings-01-all", view: view.fixedSize(horizontal: false, vertical: true), scale: 2)
        try ScreenPictures.keep("settings-04-long-words", view: view.longWords().fixedSize(horizontal: false, vertical: true), scale: 2)
        #expect(alerts.notificationsAllowed == false)
    }

    @Test func aSwitchAndAChoiceChangeTheSetting() async throws {
        let (app, alerts, scans) = try await scene()
        let p = app.preferences
        let recorder = FrameRecorder()
        let w = try await partWindow(settings(app, alerts, scans),
                                     size: NSSize(width: SettingsView.width, height: SettingsView.shortHeight), recorder: recorder)
        defer { w.close(); NSApp.appearance = nil }
        let shown = p.showInMenuBar
        try await partClick(w, "setting:\(SettingsText.menuBar)", recorder)
        #expect(p.showInMenuBar == !shown)
        try await partClick(w, "setting:appearance-dark", recorder)
        #expect(p.appearance == .dark)
        for (name, f) in recorder.frames where name.hasPrefix("setting:") {
            #expect(f.minX >= 0 && f.maxX <= SettingsView.width, "\(name) \(f)")
        }
    }

    @Test func everyControlHasAName() async throws {
        let (app, alerts, scans) = try await scene()
        let found = try await partNames(settings(app, alerts, scans), until: SettingsText.developerMode)
        for name in [SettingsText.menuBar, SettingsText.menuBarFigure, SettingsText.lowDisk, SettingsText.alertBelow,
                     SettingsText.trashLarge, SettingsText.showHostNames, SettingsText.developerMode, LoginLaunchText.title] {
            #expect(found.contains(name), "\(name) in \(found.sorted())")
        }
    }

    @Test func theLastRunHasTheDateInWords() {
        let line = SettingsText.lastRun(Date(timeIntervalSince1970: 1_798_070_400))
        #expect(line.hasPrefix("Last run: 2") && line.contains(" December 2026, "), "\(line)")
    }
}

/// The names VoiceOver can say in a view, read from a window off the screen.
@MainActor
func partNames(_ view: some View, until: String) async throws -> Set<String> {
    _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                     with: true, with: "AXEnhancedUserInterface")
    let recorder = FrameRecorder()
    let w = try await partWindow(view, size: NSSize(width: 760, height: 2400), recorder: recorder)
    defer { w.close() }
    var found: Set<String> = []
    func walk(_ node: Any, _ depth: Int) {
        guard depth < 40, let o = node as? NSObject else { return }
        for key in ["accessibilityLabel", "accessibilityTitle"] where o.responds(to: Selector((key))) {
            if let s = o.value(forKey: key) as? String, !s.isEmpty { found.insert(s) }
        }
        guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
        for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { walk(c, depth + 1) }
    }
    for _ in 0..<300 where !found.contains(until) {
        try await Task.sleep(for: .milliseconds(10))
        if let v = w.contentView { walk(v, 0) }
    }
    return found
}

@Suite(.serialized) @MainActor
struct HelpScreenTests {
    @Test func theSheet() async throws {
        let width = ScreenPictures.width(1100)
        let sheet = ZStack { Backdrop(); HelpView {} }.environment(\.staticRender, true)
            // The window draws the fade by itself; a picture is told that more lies below.
            .environment(\.scrollFadeForce, ScrollFadeForce(top: false, bottom: true))
        try await snapshot("help-01", sheet)
        try ScreenPictures.keep("help-02-smallest", view: sheet.frame(width: Metrics.minWidth, height: Metrics.minHeight))
        try ScreenPictures.keep("help-04-760", view: sheet.frame(width: 760, height: 720))
        try ScreenPictures.keep("help-03-whole", view: sheet.environment(\.staticFullHeight, true).longWords()
            .frame(width: width).fixedSize(horizontal: false, vertical: true))
    }

    @Test func theCloseButtonIsWholeInTheSmallestWindow() async throws {
        let recorder = FrameRecorder()
        var closed = 0
        let size = NSSize(width: Metrics.minWidth, height: Metrics.minHeight)
        let w = try await partWindow(HelpView { closed += 1 }, size: size, recorder: recorder)
        defer { w.close() }
        let f = try #require(recorder.frames["help-close"])
        #expect(f.minX >= 0 && f.maxX <= size.width && f.maxY <= size.height, "\(f)")
        try await partClick(w, "help-close", recorder)
        #expect(closed == 1)
    }

    @Test func thePageThatAsksForTheAccess() async throws {
        func page(_ names: [String]) -> some View {
            ZStack { Backdrop(); FirstLaunchView(unreadable: names, openSettings: {}, skip: {}) }.environment(\.staticRender, true)
        }
        try await snapshot("first-01-folders", page(["Trash", "Mail downloads", "Safari", "Old installers", "Phone backups"]))
        try await snapshot("first-02-no-names", page([]))
        try ScreenPictures.keep("first-03-long-words", view: page(["Trash", "Mail downloads", "Safari"]).longWords()
            .frame(width: Metrics.minWidth, height: Metrics.minHeight))
        let recorder = FrameRecorder()
        var opened = 0, skipped = 0
        let size = NSSize(width: Metrics.minWidth, height: Metrics.minHeight)
        let w = try await partWindow(FirstLaunchView(unreadable: ["Trash"], openSettings: { opened += 1 }, skip: { skipped += 1 }),
                                     size: size, recorder: recorder)
        defer { w.close() }
        try await partClick(w, "first-open-settings", recorder)
        try await partClick(w, "first-continue", recorder)
        #expect(opened == 1 && skipped == 1)
    }
}
