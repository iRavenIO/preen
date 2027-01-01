import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// The lock in the sidebar, its panel and its row in Settings. No real check is asked.

private struct Yes: OwnerCheck {
    func confirm(reason: String) async -> OwnerCheckResult { .approved }
}

@Suite(.serialized) @MainActor
struct OwnerLockScreenTests {
    private func lock(_ time: OwnerLockTime = .five) -> OwnerLockModel {
        OwnerLockModel(check: OwnerLock(inner: Yes(), system: nil, time: time), store: MemoryPreferenceStore())
    }

    @Test func words() async {
        #expect(OwnerLockTime.allCases.map(OwnerLockText.name) == ["Every time", "After 1 minute", "After 5 minutes",
            "After 15 minutes", "After 30 minutes", "After 1 hour"])
        let m = lock()
        #expect(OwnerLockText.title(m) == "Locked")
        await m.unlock()
        #expect(OwnerLockText.title(m).hasPrefix("Unlocked until "))
    }

    @Test func aClickOpensThePanel() async throws {
        _ = NSApplication.shared
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules)
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        let recorder = FrameRecorder()
        let size = NSSize(width: Metrics.sidebarWidth, height: 600)
        // Far off every screen, so a test run shows nothing.
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        defer { w.close() }
        w.contentView = NSHostingView(rootView: Sidebar(app: app).frame(width: size.width, height: size.height)
            .environment(lock()).recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await waitUntil("the lock") { recorder.frames["sidebar:lock"] != nil }
        let row = try #require(recorder.frames["sidebar:lock"])
        #expect(w.childWindows?.isEmpty != false)
        try await Mouse.click(w, at: NSPoint(x: row.minX + 30, y: size.height - row.midY), recorder: recorder)
        try await waitUntil("the panel") { w.childWindows?.isEmpty == false }
    }

    @Test func pictures() async throws {
        let open = lock()
        await open.unlock()
        for (name, model) in [("locked", lock()), ("open", open), ("every-time", lock(.everyTime))] {
            let view = OwnerLockPanel(lock: model).background(Palette.side).environment(\.staticRender, true)
            let r = ImageRenderer(content: view)
            r.scale = 2
            let image = try #require(r.cgImage)
            #expect(image.width == Int(OwnerLockPanel.width) * 2)
            try ScreenPictures.keep("owner-lock-\(name)", view: view, scale: 2)
        }
        for (name, model, rail) in [("locked", lock(), false), ("open", open, false), ("open-rail", open, true)] {
            let e = ScreenEngine()
            e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules)
            let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
            await app.start()
            try ScreenPictures.keep("owner-lock-sidebar-\(name)", view: Sidebar(app: app, rail: rail).frame(height: 420)
                .environment(model).environment(\.staticRender, true), scale: 2)
        }
        let p = Preferences(store: MemoryPreferenceStore())
        try ScreenPictures.keep("owner-lock-settings", view: SettingsView(preferences: p, lock: open)
            .environment(\.staticRender, true).environment(\.staticFullHeight, true)
            .frame(width: SettingsView.width).fixedSize(horizontal: false, vertical: true), scale: 2)
    }
}
