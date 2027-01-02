import AppKit
import PreenAccount
import PreenKit
import PreenUI
import SwiftUI

/// The one model, built with the real engine at its place in the bundle.
@MainActor
enum Shared {
    static let client = EngineClient(executable: PreenKit.engineURL(in: .main))
    static let model = AppModel(client: client, preferences: Preferences.standard, ownerCheck: ownerCheck)
    /// What the menu bar panel shows. It uses the one engine and the one model.
    static let menu = MenuBarModel(app: model, client: client, system: system)
    /// The one owner check of the window: after a success it stays valid for the time the person chose.
    static let ownerCheck = OwnerLock(inner: LocalOwnerCheck(), system: system,
                                      time: OwnerLockModel.stored(in: DefaultsPreferenceStore()))
    /// The lock in the sidebar and in Settings.
    static let lock = OwnerLockModel(check: ownerCheck, store: DefaultsPreferenceStore())
    /// Whether the Mac is awake and unlocked. The readings wait while it is not.
    static let system = SystemStateWatcher()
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
    static let alerts = AlertWatcher(app: model, client: client, poster: alertPoster, store: DefaultsPreferenceStore(),
                                    system: system)
    /// Runs the scheduled scans. A scheduled scan only measures: it makes no plan and cleans nothing. The updates of
    /// apps run on it too, once the person turned them on.
    static let scans = ScanScheduler(store: DefaultsPreferenceStore())
    /// Updates the person's apps once a day, after their one yes.
    static let autoUpdates = AutoUpdates(scans: scans, updates: { model.updates }, conditions: SystemUpdateConditions(),
                                         store: DefaultsPreferenceStore())
    /// Preen's own newer versions. The helper installs them; without it the person opens the package.
    static let selfUpdate = SelfUpdate(
        client: client, installer: HelperPreenInstaller(client: helperClient, usable: { helper.state == .ready }),
        current: Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "", store: DefaultsPreferenceStore())
    /// Checks the agent files soon after one of them changed, while the app runs.
    static let agentWatch = AgentFileWatch(
        watcher: FolderEvents(),
        busy: { scans.running.contains(.agentCheck) || model.agents?.canCheckQuietly != true },
        check: { await scans.runNow(.agentCheck) })
    /// The ask panel under the menu bar item: a blocked site of a browser, with "Keep Blocked" and "Allow", a
    /// question of strict mode, and the message about a dangerous action of an agent.
    static let askPanel = AskPanelController(alerts: alerts, strict: strict, warnings: model.agentWarnings,
                                             system: system, openWindow: { Shared.showMain() })
    /// The questions of strict mode, asked for from launch.
    static let strict = StrictModel(client: client, firewall: { model.firewall })
    /// The server, the account and the updates.
    static let server = ServerModel(
        connector: OdinConnector(store: DefaultsPreferenceStore()), store: DefaultsPreferenceStore(),
        engine: client,
        helper: HelperDataSender(client: helperClient, installed: {
            ![.unsigned, .wrongPlace, .notInstalled, .needsApproval, .notAdmin].contains(helper.state)
        }),
        environment: ProcessInfo.processInfo.environment, choosable: ServerSetting.isChoosable())
    /// True once the watchers started.
    static var alertsStarted = false
    static var menuStarted = false
    /// Opens the main window. Set by the menu bar item's label, which has the window system's action.
    static var openMain: (@MainActor () -> Void)?

    /// Starts the menu bar item's readings, once, when it first shows.
    static func startMenu() {
        guard !menuStarted else { return }
        menuStarted = true
        menu.start()
    }

    /// Starts the alerts and the scheduled scans and asks for permission to post, once, at launch.
    static func startAlerts() {
        guard !alertsStarted else { return }
        alertsStarted = true
        // A blocked site of a browser with Ask on gets the ask panel; its "Allow" still asks the owner check.
        alerts.askPresenter = { cards in Shared.askPanel.offer(cards) }
        alerts.start()
        scans.start()
        // Until the setup is finished, its page asks, and only by a press.
        if model.preferences.setupDone { Task { await alerts.askPermission() } }
    }

    /// Joins the parts: the relay starts after each engine hello, and hears of each change of the helper's state.
    static func wire() {
        let relay = relay, helper = helper
        // The first-run setup takes the place of the first-launch screen, and watches the helper.
        model.setupAvailable = true
        model.helper = helper
        model.server = server
        model.notifications = alerts
        let monitor = MonitorModel.live(client: helperClient, ownerCheck: ownerCheck, helper: helper)
        // A filter of an engine without a firewall part is turned off too.
        let spare = FilterModel.live(client: client, ownerCheck: ownerCheck, helper: helper)
        FilterModel.joinRemoval(helper: helper, monitor: monitor, filter: { model.firewall?.filter ?? spare })
        model.monitor = monitor
        model.makeFilter = { client in FilterModel.live(client: client, ownerCheck: ownerCheck, helper: helper) }
        model.monitorFound = .started(app: model, client: client, poster: alertPoster, system: system, enabled: { Shared.alerts.settings.threatFound }, inFront: { model.protectionSelected && NSApp.isActive && AppDelegate.countWindows() > 0 })
        // The engine hears the helper's real state before any scan can start: the first read comes first.
        model.onEngineReady = { capabilities in
            await helper.ensureChecked()
            await relay.engineStarted(capabilities: capabilities)
        }
        // One chain: changes are handled one after another in the order they happened, and the engine hears each
        // change before any screen does.
        let chain = HelperChangeChain(
            engine: { ready, questions, build in await relay.helperChanged(ready: ready, questions: questions, build: build) },
            screens: { ready in await model.helperReadinessChanged(ready: ready) })
        Shared.server.onNewData = { kind in
            Task {
                await model.network?.dataInstalled(kind)
                await model.firewall?.dataInstalled(kind)
            }
        }
        helper.onChange = { ready, build in
            model.restores.helperReady = ready
            chain.yield(ready: ready, questions: helper.state == .notAdmin, build: build)
            if ready { Shared.server.helperBecameReady(build: build) }
        }
        // The helper is not updated while a call is open, and a failed connection takes `ready` back.
        helper.hasOpenCalls = { relay.openCalls > 0 }
        relay.onConnectionFailure = { Task { @MainActor in await helper.refresh() } }
        // The panel hands its readings to the watcher; a click on an alert opens the window on its screen.
        menu.alerts = alerts
        // The Cleanup size check waits while a main window shows, so it never changes what the person sees.
        scans.setRunner(.cleanupSize) {
            await Shared.menu.scheduledSizeCheck(windowOpen: AppDelegate.countMainWindows() > 0)
        }
        wireProtection()
        wireAgents()
        wireUpdates()
        // The panel draws the message when it can; else a notification tells of it.
        askPanel.start()
        model.agentWarnings.notify = { alert in await Shared.alerts.postAgentAction(alert) }
        alertPoster.onOpen = { target, detail in Shared.openAlert(target, detail: detail) }
        // Each live answer of the Network model: a new blocked site may be announced.
        model.onLiveBlocked = { Task { await Shared.alerts.feedBlocked() } }
        // No blocked-site notice while the Firewall screen is in front of the person.
        alerts.firewallInFront = { model.firewallSelected && NSApp.isActive && AppDelegate.countWindows() > 0 }
    }

    /// The updates that run by themselves: their message, its buttons, and the end of an app whose update is ready.
    static func wireUpdates() {
        model.autoUpdates = autoUpdates
        model.selfUpdate = selfUpdate
        selfUpdate.post = { await Shared.alerts.postAgentAction($0) }
        selfUpdate.isInUse = { AppDelegate.countMainWindows() > 0 }
        selfUpdate.canQuit = { model.quitDecision == .quitNow && model.agentWarnings.quitQuestion() == nil }
        selfUpdate.quit = { NSApp.terminate(nil) }
        selfUpdate.reveal = { FinderReveal.show(path: $0) }
        autoUpdates.ownUpdate = { await selfUpdate.runDaily() }
        autoUpdates.post = { await Shared.alerts.postAgentAction($0) }
        alertPoster.onButton = { button in
            switch button {
            case .quitAndInstall: await Shared.autoUpdates.quitAndInstall()
            case .later: Shared.autoUpdates.later()
            }
        }
        AppEndWatcher.start { path in Task { await Shared.autoUpdates.appEnded(path) } }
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
                    return await protection.scheduledScan(windowOpen: AppDelegate.countMainWindows() > 0)
                }
            }
        }
        withObservationTracking { _ = model.protection } onChange: {
            Task { @MainActor in wireProtection() }
        }
    }

    /// Joins each model of the agent files, as `wireProtection` does: its findings go to the alerts, and the
    /// scheduled check gets its runner once the engine offers it.
    static func wireAgents() {
        if let agents = model.agents {
            alerts.follow(agents)
            agents.onWatch = { Shared.agentWatch.take($0) }
            if !scans.hasRunner(.agentCheck) {
                scans.setRunner(.agentCheck) {
                    guard let agents = Shared.model.agents else { return false }
                    return await agents.backgroundScan()
                }
            }
        }
        withObservationTracking { _ = model.agents } onChange: {
            Task { @MainActor in wireAgents() }
        }
    }

    /// Opens the window on the screen an alert names: Cleanup as the panel's Disk row does, Memory as its
    /// Memory row does, the Trash on Cleanup with its group in focus, the firewall alert on the Firewall screen, a blocked site on the Firewall screen with its card's "Allow…" sheet when the card is still
    /// there, any other alert on the window as it is.
    static func openAlert(_ target: AlertTarget, detail: String = "") {
        menu.chooseAlert(target)
        if target == .agentAction { model.agentWarnings.openNotified(detail) }
        if target == .firewall, !detail.isEmpty, let fw = model.firewall, let net = model.network {
            fw.openAllow(groupID: detail, from: net)
        }
        showMain()
    }

    /// Brings the main window to the front, and makes it when it is closed.
    static func showMain() {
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
        Shared.agentWatch.follow(Shared.scans)
        // The engine starts with the app, not with its window: the agents' record is watched in the menu bar too.
        Task {
            await Shared.model.start()
            // After the engine: an update asks it first.
            Shared.model.hasPreenData = true
            await Shared.server.look()
            await Shared.model.checkSetupUpgrade()
            // What was ready before a restart of the Mac is installed for the apps that are still closed.
            await Shared.autoUpdates.installReady()
            if Shared.autoUpdates.isOn { await Shared.selfUpdate.atStart() }
        }
        AppAppearance.apply(Shared.model.preferences.appearance)
        // With or without the menu bar item: the alerts, the scheduled scans and the question about a blocked site.
        Shared.startAlerts()
        if Shared.model.preferences.showInMenuBar { Shared.startMenu() }
        // Strict mode asks whether or not the menu bar item shows: without a poll the filter lets every app pass.
        Shared.strict.onChange = { Shared.askPanel.questionsChanged() }
        Shared.strict.start()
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
        // A main window that is closed opens on the Overview the next time.
        center.addObserver(forName: NSWindow.willCloseNotification, object: nil, queue: .main) { note in
            let window = note.object as? NSWindow
            MainActor.assumeIsolated {
                if window?.identifier?.rawValue == "main" {
                    Shared.model.windowClosed()
                    Shared.model.window(seen: false)
                }
            }
        }
        // Closed, hidden, minimised or covered by others: no one looks at the live page of Agents.
        center.addObserver(forName: NSWindow.didChangeOcclusionStateNotification, object: nil, queue: .main) { note in
            let window = note.object as? NSWindow
            MainActor.assumeIsolated {
                guard let window, window.identifier?.rawValue == "main" else { return }
                Shared.model.window(seen: window.occlusionState.contains(.visible))
            }
        }
        Shared.model.mac(awake: Shared.system.isAwake)
        Shared.system.onChange { awake in Task { @MainActor in Shared.model.mac(awake: awake) } }
        for name in [NSWindow.willCloseNotification, NSWindow.didBecomeMainNotification, NSWindow.didBecomeKeyNotification] {
            center.addObserver(forName: name, object: nil, queue: .main) { _ in
                // A window that is closing is still visible now: look again after it is gone.
                DispatchQueue.main.async { MainActor.assumeIsolated { AppDelegate.applyActivationPolicy() } }
            }
        }
    }

    /// The windows a person sees as windows: not the menu bar panel, not a menu or a popover.
    static func countWindows() -> Int { NSApp.windows.filter(isPersonWindow).count }

    /// The windows that put off a scheduled check: Settings is not one of them.
    static func countMainWindows() -> Int {
        NSApp.windows.filter { isPersonWindow($0) && ActivationRule.putsOffChecks(windowIdentifier: $0.identifier?.rawValue) }.count
    }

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

    /// Reads the helper's state again when the app comes to the front.
    func applicationDidBecomeActive(_ notification: Notification) {
        Task { await Shared.model.cameToFront() }
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool { true }

    /// True while the quit is part of a logout, a restart or a shutdown, which the app never holds up.
    private static var macIsEnding: Bool {
        guard let reason = NSAppleEventManager.shared().currentAppleEvent?
            .attributeDescriptor(forKeyword: AEKeyword(kAEQuitReason))?.enumCodeValue else { return false }
        return [kAELogOut, kAEReallyLogOut, kAERestart, kAEShowRestartDialog, kAEShutDown, kAEShowShutdownDialog]
            .contains { OSType($0) == reason }
    }

    /// Set from the moment a quit goes on until it is cancelled.
    private var quitting = false

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        // A real run needs the person's word. A dry run or a scan does not.
        // A quit while one is on its way waits for that one's reply, which ends both. A "cancel" here would
        // also cancel a logout.
        let decision = Shared.model.quitDecision
        if quitting || decision == .alreadyQuitting { return .terminateLater }
        let stop = decision == .askToStop
        // A logout is not asked about: the current item is finished, then Preen quits.
        if stop, !Self.macIsEnding {
            let alert = NSAlert()
            alert.messageText = "Stop after the current item and quit?"
            alert.informativeText = Shared.model.quitAlertText
            alert.addButton(withTitle: "Stop and Quit")
            alert.addButton(withTitle: "Keep Running")
            // Escape answers the safe choice: Keep Running.
            alert.buttons[1].keyEquivalent = "\u{1b}"
            if alert.runModal() != .alertFirstButtonReturn { return .terminateCancel }
        }
        var resume = false
        if let question = Shared.model.agentWarnings.quitQuestion(macIsEnding: Self.macIsEnding) {
            let alert = NSAlert()
            alert.messageText = question.title
            alert.informativeText = question.text
            alert.addButton(withTitle: question.continueAndQuit)
            alert.addButton(withTitle: question.quit)
            alert.addButton(withTitle: question.cancel)
            alert.buttons[2].keyEquivalent = "\u{1b}"
            let answer = alert.runModal()
            if answer == .alertThirdButtonReturn { return .terminateCancel }
            resume = answer == .alertFirstButtonReturn
        }
        quitting = true
        Task { @MainActor in
            // Continue comes first: while a session is still held, nothing of the quit has begun.
            if resume {
                let held = await Shared.model.agentWarnings.continueAll()
                if !held.isEmpty, !Self.quitAnyway(held) {
                    quitting = false
                    NSApp.reply(toApplicationShouldTerminate: false)
                    return
                }
            }
            Shared.model.beginQuit()
            Shared.strict.stop()
            Shared.server.stop()
            Shared.agentWatch.setEnabled(false)
            if stop { await Shared.model.stopForQuit() }
            await Shared.model.shutdown()
            NSApp.reply(toApplicationShouldTerminate: true)
        }
        return .terminateLater
    }

    /// Says which sessions did not go on. True when the person quits all the same and leaves them paused.
    private static func quitAnyway(_ held: [AgentControlHeld]) -> Bool {
        let alert = NSAlert()
        alert.messageText = AgentWarningText.notQuitTitle
        alert.informativeText = AgentWarningText.stillPaused(held)
        alert.addButton(withTitle: AgentWarningText.ok)
        alert.addButton(withTitle: AgentWarningText.quit)
        alert.buttons[0].keyEquivalent = "\u{1b}"
        return alert.runModal() == .alertSecondButtonReturn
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
            quit: { NSApp.terminate(nil) },
            showQuestion: { Shared.askPanel.showQuestion() }), strict: Shared.strict)
    }
}

/// The picture of the menu bar item. When it first shows, it hands the window system's open action to
/// `Shared` and starts the alerts.
struct MenuBarLabel: View {
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        HStack(spacing: 3) {
            Group {
                switch Shared.menu.statusIcon {
                case .brand: Image(nsImage: MenuBarGlyph.image)
                case .warning(let symbol): Image(systemName: symbol)
                }
            }
            .overlay(alignment: .topTrailing) {
                if Shared.menu.hasAlert {
                    Circle().fill(.primary).frame(width: 5, height: 5).offset(x: 2, y: -1)
                }
            }
            if let text = Shared.menu.figureText {
                Text(text).font(.body.monospacedDigit())
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Shared.menu.itemLabel)
        .onAppear {
            Shared.openMain = { openWindow(id: "main") }
            Shared.startMenu()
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
                .environment(Shared.server)
                .environment(Shared.lock)
                .accountOffer(Shared.server)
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
                         protectionOn: Shared.model.hasProtect, server: Shared.server, lock: Shared.lock)
        }
    }
}
