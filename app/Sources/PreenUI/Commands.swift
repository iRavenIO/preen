import SwiftUI
import PreenKit

/// The menu commands of the window. Each one calls what the screens already
/// call, and is off when the shown screen could not do it.
public struct PreenCommands: Commands {
    let app: AppModel

    public init(app: AppModel) { self.app = app }

    public var body: some Commands {
        CommandMenu("Scan") {
            Button("Scan Again") { Task { await app.scanAgain() } }
                .keyboardShortcut("r", modifiers: .command)
                .disabled(!app.canScanAgain)
            Button("Stop") { Task { await app.stopCurrent() } }
                .keyboardShortcut(".", modifiers: .command)
                .disabled(!app.canStop)
            Divider()
            Button("Show Log") { LogReveal.show(path: app.logPath) }
                .disabled(app.logPath == nil)
        }
        CommandGroup(after: .textEditing) {
            Button("Find") { app.requestFind() }
                .keyboardShortcut("f", modifiers: .command)
                .disabled(!app.canFind)
        }
        CommandGroup(after: .pasteboard) {
            Button("Select All Items") { app.selectAll() }
                .keyboardShortcut("a", modifiers: .command)
                .disabled(!app.canSelectAll)
            Button("Select No Items") { app.selectNone() }
                .keyboardShortcut("a", modifiers: [.command, .shift])
                .disabled(!app.canSelectNone)
        }
        CommandGroup(before: .sidebar) {
            ForEach(Array(app.sidebarOrder.prefix(9).enumerated()), id: \.element) { index, id in
                Button(app.screenName(id)) { app.chooseScreen(id) }
                    .keyboardShortcut(KeyEquivalent(Character(String(index + 1))), modifiers: .command)
                    .disabled(!app.canSwitchScreen)
            }
            Divider()
        }
        CommandGroup(replacing: .help) {
            Button("Preen Help") { app.helpShown = true }
            Button(SetupText.showAgain) { app.showSetup() }
                .disabled(!app.setupAvailable)
        }
    }
}
