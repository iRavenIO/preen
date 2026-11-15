import AppKit
import PreenKit
import PreenUI
import SwiftUI

/// The one model, built with the real engine at its place in the bundle.
@MainActor
enum Shared {
    static let model = AppModel(client: EngineClient(executable: PreenKit.engineURL(in: .main)),
                                    preferences: Preferences.standard)
}

/// Stops the engine before the app quits, then lets the quit go on.
@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    /// A real run keeps the app open when its window is closed; the Dock icon brings the window back.
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        Shared.model.closingLastWindowQuits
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
            alert.informativeText = "A clean is running. Preen finishes the item it is on, stops, and then quits. Items already removed stay removed."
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
        // The standard Settings window, opened with Command-comma.
        Settings {
            SettingsView(preferences: Shared.model.preferences, app: Shared.model)
        }
    }
}
