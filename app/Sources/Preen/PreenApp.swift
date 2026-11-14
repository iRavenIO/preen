import AppKit
import PreenKit
import PreenUI
import SwiftUI

/// The one model, built with the real engine at its place in the bundle.
@MainActor
enum Shared {
    static let model = AppModel(client: EngineClient(executable: PreenKit.engineURL(in: .main)))
}

/// Stops the engine before the app quits, then lets the quit go on.
@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        Task { @MainActor in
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
        }
        .windowResizability(.contentMinSize)
    }
}
