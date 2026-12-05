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
    /// The one connection to the root helper, shared by Settings and the relay.
    static let helperClient = XPCHelperClient()
    /// The root helper's state. Reading it registers nothing.
    static let helper = HelperModel.live(client: helperClient)
    /// Preen's own login item.
    static let login = LoginLaunchModel(service: MainAppLoginLaunch())
    /// Carries the engine's calls to the helper.
    static let relay = RootRelay(transport: client, helper: helperClient)
    /// Posts the alerts as macOS notifications.
    static let alertPoster = SystemAlertPoster()
    /// Reads the Mac for the Low disk and Memory pressure alerts. It removes, frees and quits nothing.
    static let alerts = AlertWatcher(app: model, client: client, poster: alertPoster, store: DefaultsPreferenceStore())
    /// Runs the scheduled scans. A scheduled scan only measures: it makes no plan and cleans nothing.
    static let scans = ScanScheduler(store: DefaultsPreferenceStore())
    /// The ask panel under the menu bar item: a blocked site of a browser, with "Deny" and "Allow" (design 22).
    static let askPanel = AskPanelController(alerts: alerts)
    /// True once the menu bar item was first shown and the watcher started.
    static var alertsStarted = false
    /// Opens the main window. Set by the menu bar item's label, which has the window system's action.
    static var openMain: (@MainActor () -> Void)?

    /// Starts the watcher and asks for permission to post, once, when the menu bar item first shows.
    static func startAlerts() {
        guard !alertsStarted else { return }
        alertsStarted = true
        // A blocked site of a browser with Ask on gets the ask panel; its "Allow" still asks the owner check.
        alerts.askPresenter = { cards in Shared.askPanel.offer(cards) }
        alerts.start()
        scans.start()
        Task { await alerts.askPermission() }
    }

    /// Joins the parts: the relay starts after each engine hello, and hears of each change of the helper's state.
    static func wire() {
        let relay = relay, helper = helper
        // The first-run setup takes the place of the first-launch screen, and watches the helper.
        model.setupAvailable = true
        model.helper = helper
        // The engine hears the helper's real state before any scan can start: the first read comes first.
        model.onEngineReady = { capabilities in
            await helper.ensureChecked()
            await relay.engineStarted(capabilities: capabilities)
        }
        // One chain: changes are handled one after another in the order they happened, and the engine hears each
        // change before any screen does (design 10, rule 23).
        let chain = HelperChangeChain(
            engine: { ready, build in await relay.helperChanged(ready: ready, build: build) },
            screens: { ready in await model.helperReadinessChanged(ready: ready) })
        helper.onChange = { ready, build in
            model.restores.helperReady = ready
            chain.yield(ready: ready, build: build)
        }
        // The helper is not updated while a call is open, and a failed connection takes `ready` back.
        helper.hasOpenCalls = { relay.openCalls > 0 }
        relay.onConnectionFailure = { Task { @MainActor in await helper.refresh() } }
        // The panel hands its readings to the watcher; a click on an alert opens the window on its screen.
        menu.alerts = alerts
        // The Cleanup size check waits while a main window shows, so it never changes what the person sees.
        scans.setRunner(.cleanupSize) {
            await Shared.menu.scheduledSizeCheck(windowOpen: AppDelegate.countWindows() > 0)
        }
        wireProtection()
        alertPoster.onOpen = { target, detail in Shared.openAlert(target, detail: detail) }
        // Each live answer of the Network model: a new blocked site may be announced.
        model.onLiveBlocked = { Task { await Shared.alerts.feedBlocked() } }
        // No blocked-site notice while the Firewall screen is in front of the person.
        alerts.firewallInFront = { model.firewallSelected && NSApp.isActive && AppDelegate.countWindows() > 0 }
    }

    /// The Protection model is made after each engine hello, after `onEngineReady`, and made again after a
    /// restart, so it is not there when `wire` runs. This watches `model.protection` and joins each new one:
    /// its threats go to the alerts, and the scheduled Protection scan gets its runner once Protection exists.
    /// The scheduled scan only looks: it never plans and never acts.
    static func wireProtection() {
        if let protection = model.protection {
            protection.onThreats = { keys in Task { await Shared.alerts.feedThreats(keys) } }
            if !scans.hasRunner(.protectionQuick) {
                scans.setRunner(.protectionQuick) {
                    guard let protection = Shared.model.protection else { return false }
                    return await protection.scheduledScan(windowOpen: AppDelegate.countWindows() > 0)
                }
            }
        }
        withObservationTracking { _ = model.protection } onChange: {
            Task { @MainActor in wireProtection() }
        }
    }

    /// Opens the window on the screen an alert names: Cleanup as the panel's Disk row does, Memory as its
    /// Memory row does, a blocked site on the Firewall screen with its card's "Allow…" sheet when the card is still
    /// there, any other alert on the window as it is.
    static func openAlert(_ target: AlertTarget, detail: String = "") {
        switch target {
        case .cleanup: menu.choose(.cleanup)
        case .memory: menu.choose(.memory)
        case .protection: model.chooseScreen(AppModel.protectionID)
        case .firewall:
            if !detail.isEmpty, let fw = model.firewall {
                model.chooseScreen(AppModel.firewallID)
                if let net = model.network { fw.openAllow(groupID: detail, from: net) }
            }
        case .agentCheck: break
        }
        AppDelegate.comeToFront()
        if let openMain {
            openMain()
        } else if let window = NSApp.windows.first(where: { $0.identifier?.rawValue == "main" }) {
            window.makeKeyAndOrderFront(nil)
        }
    }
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
        Shared.wire()
        AppAppearance.apply(Shared.model.preferences.appearance)
        // The menu bar item shows from launch: the alerts start, and macOS asks once for permission to post.
        if Shared.model.preferences.showInMenuBar { Shared.startAlerts() }
        // Opening at login is on by default: turned on once, the first time Preen runs from Applications.
        // The state is read first, so the launch that turns it on never counts as a login launch.
        let login = Shared.login
        let atLogin = LoginLaunchModel.isLoginLaunch(uptime: ProcessInfo.processInfo.systemUptime, state: login.state)
        login.turnOnOnce(preferences: Shared.model.preferences, installed: Bundle.main.bundlePath.hasPrefix("/Applications/"))
        // At login only the menu bar item opens. Without the item the window stays, or Preen could not be reached.
        if atLogin, Shared.model.preferences.showInMenuBar {
            DispatchQueue.main.async {
                MainActor.assumeIsolated {
                    for window in NSApp.windows where AppDelegate.isPersonWindow(window) { window.close() }
                    AppDelegate.applyActivationPolicy()
                }
            }
        }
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
    static func countWindows() -> Int { NSApp.windows.filter(isPersonWindow).count }

    static func isPersonWindow(_ w: NSWindow) -> Bool {
        w.isVisible && w.canBecomeMain && !(w is NSPanel) && w.level == .normal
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

    /// Reads the helper's state again when the app comes to the front (design 7.2, step 5).
    func applicationDidBecomeActive(_ notification: Notification) {
        Task { await Shared.helper.refresh() }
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

/// The picture of the menu bar item. When it first shows, it hands the window system's open action to
/// `Shared` and starts the alerts.
struct MenuBarLabel: View {
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        Group {
            switch Shared.menu.statusIcon {
            case .brand: Image(nsImage: MenuBarGlyph.image)
            case .warning(let symbol): Image(systemName: symbol)
            }
        }
        .onAppear {
            Shared.openMain = { openWindow(id: "main") }
            Shared.startAlerts()
        }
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
            MenuBarLabel()
        }
        .menuBarExtraStyle(.window)
        // The standard Settings window, opened with Command-comma.
        Settings {
            SettingsView(preferences: Shared.model.preferences, app: Shared.model, helper: Shared.helper,
                         login: Shared.login, alerts: Shared.alerts, scans: Shared.scans,
                         protectionOn: Shared.model.hasProtect)
        }
    }
}
