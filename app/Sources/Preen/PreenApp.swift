import AppKit
import PreenKit
import PreenUI
import SwiftUI

/// The one model, built with the real engine at its place in the bundle.
@MainActor
enum Shared {
    static let client = EngineClient(executable: PreenKit.engineURL(in: .main))
    static let model = AppModel(client: client, preferences: Preferences.standard)
    /// What the menu bar panel shows. It uses the one engine and the one model.
    static let menu = MenuBarModel(app: model, client: client)
}

/// Stops the engine before the app quits, then lets the quit go on.
@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    /// With Preen in the menu bar the app stays when its window closes. Without
    /// it, a real run keeps the app open; the Dock icon brings the window back.
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        Shared.model.quitsWhenWindowCloses
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        // The Dock icon follows the windows: none open and Preen in the menu bar, no icon.
        let center = NotificationCenter.default
        for name in [NSWindow.willCloseNotification, NSWindow.didBecomeMainNotification, NSWindow.didBecomeKeyNotification] {
            center.addObserver(forName: name, object: nil, queue: .main) { _ in
                // A window that is closing is still visible now: look again after it is gone.
                DispatchQueue.main.async { MainActor.assumeIsolated { AppDelegate.applyActivationPolicy() } }
            }
        }
    }

    /// The windows a person sees as windows: not the menu bar panel, not a menu or a popover.
    static func countWindows() -> Int {
        NSApp.windows.filter { $0.isVisible && $0.canBecomeMain && !($0 is NSPanel) && $0.level == .normal }.count
    }

    static func applyActivationPolicy() {
        let rule = ActivationRule.policy(menuBarShown: Shared.model.preferences.showInMenuBar, windows: countWindows())
        let policy: NSApplication.ActivationPolicy = rule == .accessory ? .accessory : .regular
        if NSApp.activationPolicy() != policy { NSApp.setActivationPolicy(policy) }
    }

    /// Brings Preen to the front with a Dock icon, ready for a window or for Settings.
    static func comeToFront() {
        if NSApp.activationPolicy() != .regular { NSApp.setActivationPolicy(.regular) }
        NSApp.activate(ignoringOtherApps: true)
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool { true }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        // A real run needs the person's word. A dry run or a scan does not.
        // A second quit while the first finishes changes nothing: the first reply stays the only one.
        let decision = Shared.model.quitDecision
        if decision == .alreadyQuitting { return .terminateCancel }
        let stop = decision == .askToStop
        if stop {
            let alert = NSAlert()
            alert.messageText = "Stop after the current item and quit?"
            alert.informativeText = Shared.model.quitAlertText
            alert.addButton(withTitle: "Stop and Quit")
            alert.addButton(withTitle: "Keep Running")
            // Escape answers the safe choice: Keep Running.
            alert.buttons[1].keyEquivalent = "\u{1b}"
            if alert.runModal() != .alertFirstButtonReturn { return .terminateCancel }
        }
        Shared.model.beginQuit()
        Task { @MainActor in
            if stop { await Shared.model.stopForQuit() }
            await Shared.model.shutdown()
            NSApp.reply(toApplicationShouldTerminate: true)
        }
        return .terminateLater
    }
}

/// The content of the menu bar panel, with the actions that need the window system.
struct MenuBarHost: View {
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        MenuBarPanel(model: Shared.menu, actions: MenuBarActions(
            openWindow: {
                AppDelegate.comeToFront()
                openWindow(id: "main")
            },
            openSettings: {
                AppDelegate.comeToFront()
                openSettings()
            },
            quit: { NSApp.terminate(nil) }))
    }
}

@main
struct PreenApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate

    var body: some Scene {
        Window("Preen", id: "main") {
            RootView(app: Shared.model)
                .remembersWindowFrame()
        }
        // No title bar: the traffic lights sit over the sidebar.
        .windowStyle(.hiddenTitleBar)
        .windowResizability(.contentMinSize)
        .defaultSize(width: 1100, height: 740)
        .commands { PreenCommands(app: Shared.model) }
        // The item in the menu bar: the same app, no second process. Removing it
        // (Command-drag) turns the setting off. Without a window it keeps Preen running.
        MenuBarExtra(isInserted: Binding(get: { Shared.model.preferences.showInMenuBar },
                                         set: { Shared.model.preferences.showInMenuBar = $0 })) {
            MenuBarHost()
        } label: {
            switch Shared.menu.statusIcon {
            case .brand: Image(nsImage: MenuBarGlyph.image)
            case .warning(let symbol): Image(systemName: symbol)
            }
        }
        .menuBarExtraStyle(.window)
        // The standard Settings window, opened with Command-comma.
        Settings {
            SettingsView(preferences: Shared.model.preferences, app: Shared.model)
        }
    }
}
