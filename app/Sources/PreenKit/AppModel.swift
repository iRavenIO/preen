import Foundation
import Observation

public enum FullDiskAccess: Equatable, Sendable { case granted, denied, unknown }

/// What quitting needs: nothing, or the person's word that a real run may be stopped.
public enum QuitDecision: Equatable, Sendable {
    case quitNow, askToStop
    /// A quit is already under way; a second one must not ask or reply again.
    case alreadyQuitting
}

/// The pages of the Agents section.
public enum AgentsPage: Equatable, Sendable { case activity, sessions, log, files }

/// The app's one model: the engine client, the modules and the sidebar choice.
@MainActor
@Observable
public final class AppModel {
    public enum State: Equatable, Sendable {
        case launching
        case ready
        case failed(message: String)
    }

    public private(set) var state: State = .launching
    public private(set) var engineVersion = ""
    public private(set) var modules: [ModuleModel] = []
    /// What the engine offers besides its modules, from its hello.
    public private(set) var capabilities: [String] = []
    /// The Memory screen's model; nil when the engine does not offer memory.
    public private(set) var memory: MemoryModel?
    /// The Maintenance page's model; nil when the engine does not offer `maintenance`.
    public private(set) var maintenance: MaintenanceModel?
    /// The sidebar choice that stands for the Maintenance page.
    public static let maintenanceID = "maintenance"
    /// The Updates page's model; nil when the engine does not offer `updates-check`.
    public private(set) var updates: UpdatesModel?
    /// The permissions of the apps; nil when the engine does not offer `permissions`.
    public private(set) var permissions: PermissionsModel?
    /// The sidebar choice that stands for the Memory screen. It is no module
    /// of the engine, so it never clashes with one.
    public static let memoryID = "memory"
    /// The Startup screen's model; nil when the engine does not offer startup.
    public private(set) var startup: StartupModel?
    /// The sidebar choice that stands for the Startup screen.
    public static let startupID = "startup"
    /// The Protection screen's model; nil when the engine does not offer `protect`.
    public private(set) var protection: ProtectionModel?
    /// The model of the agent files; nil when the engine does not offer `agents`.
    public private(set) var agents: AgentsModel?
    /// The Activity page's model; nil when the engine does not offer `agentlog`.
    public private(set) var agentLog: AgentLogModel?
    /// The message about a dangerous action of an agent. One for the app, joined to each engine's log.
    public let agentWarnings: AgentWarningModel
    /// The sidebar choice that stands for the Agents section.
    public static let agentsID = "agents"
    /// The page chosen in the Agents section.
    public var agentsPage: AgentsPage = .activity
    /// The session whose page is open over the list of Sessions, nil on the list. Kept while another screen shows.
    public var agentsRunShown: AgentLogSessionRef?
    /// The sidebar choice that stands for the Protection screen.
    public static let protectionID = "protection"
    /// The Network screen's model; nil when the engine does not offer `network`.
    public private(set) var network: NetworkModel?
    /// Called after each live answer of the Network model: the app hands the blocked cards to the notices.
    @ObservationIgnored public var onLiveBlocked: (@MainActor () -> Void)?
    /// The sidebar choice that stands for the Network screen.
    public static let networkID = "network"
    /// The Firewall screen's model; nil when the engine does not offer `firewall`.
    public private(set) var firewall: FirewallModel?
    /// The sidebar choice that stands for the Firewall screen.
    public static let firewallID = "firewall"
    /// The Large Files screen's model; nil unless the engine's hello lists the module `files`.
    public private(set) var files: FilesModel?
    /// The sidebar choice that stands for Large Files.
    public static let filesID = filesModuleID
    /// The Overview's model; nil when the engine does not offer the `overview` capability.
    public private(set) var overview: OverviewModel?
    /// The sidebar choice that stands for the Overview.
    public static let overviewID = "overview"
    /// What the last `openFromOverview` said when it refused, in words.
    public internal(set) var overviewNotice: String?
    public var selectedModuleID: String? {
        // A change of module puts the choice to delete permanently back to the Trash.
        didSet {
            guard selectedModuleID != oldValue else { return }
            for m in modules { m.resetRemoval() }
        }
    }
    /// Unknown until the engine answers, and when it cannot.
    public private(set) var access: FullDiskAccess = .unknown
    public private(set) var accessLocations: [StatusLocation] = []
    /// The operations log the engine reported; nil from an older engine.
    public private(set) var logPath: String?
    /// The quiet line about apps the engine opened again at its start, or nil.
    public private(set) var reopenedLine: String?
    /// True while a quit waits for a real run to finish its current item.
    public private(set) var quitting = false
    /// Set once a quit was accepted, so a second quit changes nothing.
    public private(set) var quitRequested = false
    /// True while Preen's helper is being started again, so a second press does nothing.
    public private(set) var isRestarting = false
    @ObservationIgnored private var started = false
    /// Counts the requests of Find; a search field that is shown takes focus when it changes.
    public private(set) var findCount = 0
    /// True while the Help sheet is open.
    public var helpShown = false

    /// True in the real app: the first-run setup is there, in place of the first-launch screen. Tests leave it off.
    public var setupAvailable = false
    /// The helper the setup installs and watches. Nil where there is none: the setup then has one step.
    public var helper: HelperModel?
    /// Real-time protection. Nil where there is none.
    public var monitor: MonitorModel?
    /// Makes the network filter's model for the Firewall screen. Nil in tests and where there is none.
    public var makeFilter: ((any EngineService) -> FilterModel)?
    /// What real-time protection found. Nil where there is none.
    public var monitorFound: MonitorFoundModel?
    /// The updates of apps that run by themselves.
    public var autoUpdates: AutoUpdates?
    /// Preen's own update.
    public var selfUpdate: SelfUpdate?
    /// Held files the person has not decided about, for the menu bar.
    public var threatsHeld: Int { monitorFound?.threatsHeld ?? 0 }
    /// Those of them that started before their check ended.
    public var threatsStarted: Int { monitorFound?.threatsStarted ?? 0 }
    /// The replacement of an older monitor that the start of the app began.
    @ObservationIgnored private(set) var monitorUpdate: Task<Void, Never>?

    /// The app came to the front: the helper is read again, and macOS is asked while the page is shown.
    public func cameToFront() async {
        await helper?.refresh()
        if protectionSelected { await monitor?.refresh() }
        if setupServerLooked { await checkSetupUpgrade() }
    }
    /// The server, the account and the data, for the setup's last two pages. Nil where there are none.
    public var server: ServerModel? {
        didSet { server?.offerHeld = setupAvailable && (!preferences.setupDone || setupUpgradePossible) }
    }
    /// The question about notifications. Nil where there is none: the setup then has no page for it.
    public var notifications: (any SetupNotifications)?
    /// The person asked for the setup again (Settings, Help menu).
    public private(set) var setupAskedAgain = false
    /// A person who finished an older setup has a page open: the setup is shown once more.
    public private(set) var setupUpgrade = false
    /// What macOS has on record about notifications; nil until it was read.
    public private(set) var setupPermission: NotificationPermission?
    /// The network filter's model while the engine has no firewall page to own it.
    private var spareFilter: FilterModel?
    @ObservationIgnored private var setupServerLooked = false

    private var setupUpgradePossible: Bool { preferences.setupDone && preferences.setupVersion < SetupRules.version }

    /// True while the setup is on screen: the first time, until the person closes it, when asked for again, and once
    /// after an older setup left a page open.
    public var setupShown: Bool { setupAvailable && (!preferences.setupDone || setupAskedAgain || setupUpgrade) }

    /// The buttons the person pressed. A page whose button opened System Settings shows its short guide.
    public private(set) var setupPressed: Set<SetupButton> = []
    /// The pages that were on screen: they go on counting once they are done.
    public private(set) var setupPagesShown: Set<SetupStep> = []
    /// The button the floating guide is for. Cleared when the person closes the guide.
    @ObservationIgnored private var floatingAsked: SetupButton?
    @ObservationIgnored private var setupWatch: Task<Void, Never>?
    /// False while the watch has not yet read the states once.
    @ObservationIgnored private var setupRead = false

    /// The one filter model there is: the Firewall page's when it has one.
    public var setupFilter: FilterModel? { firewall?.filter ?? spareFilter }

    private func makeSpareFilter() {
        if state == .ready, firewall == nil, spareFilter == nil { spareFilter = makeFilter?(client) }
    }

    /// Shows the setup again, from Settings or the Help menu. What was left out is asked again.
    public func showSetup() {
        guard setupAvailable else { return }
        preferences.setupSkipped = []
        setupPressed = []
        setupPagesShown = []
        setupAskedAgain = true
    }
    /// Closes the setup. It is not shown again by itself.
    public func closeSetup() {
        preferences.setupDone = true; setupAskedAgain = false; setupUpgrade = false
        preferences.setupVersion = SetupRules.version
        // The setup was the offer of an account.
        server?.offerShown()
        server?.offerHeld = false
        stopSetupWatch()
        floatingAsked = nil
        setupFloatingVersion += 1
    }
    /// Leaves a step out. It is remembered over a restart.
    public func skipSetupStep(_ step: SetupStep) {
        setupPagesShown.insert(step)
        preferences.setupSkipped.insert(step)
        if floatingAsked?.step == step { dismissFloatingGuide() }
    }

    /// For a person who finished an older setup: reads every state once, and shows the setup if a page is open.
    /// Nothing is decided while a state is unknown. The server has to have been looked at first.
    public func checkSetupUpgrade() async {
        setupServerLooked = true
        guard setupAvailable, setupUpgradePossible, !setupUpgrade, state == .ready else { return }
        await helper?.ensureChecked()
        await readSetupStates()
        guard setupUpgradePossible, access != .unknown, server?.status != .looking,
              notifications == nil || setupPermission != nil else { return }
        let open = setupLayout.rows.contains {
            $0.step != .data && $0.mark != .done && !$0.skipped && !$0.passed && ($0.button != nil || $0.form)
        }
        if open {
            setupUpgrade = true
        } else {
            preferences.setupVersion = SetupRules.version
            server?.offerHeld = false
        }
    }

    /// The primary button of a finished setup: closes it, and starts the Overview scan when the Overview is there.
    public func startFirstScan() async {
        closeSetup()
        guard let overview else { return }
        chooseScreen(Self.overviewID)
        await overview.scan()
    }

    private var setupAccount: SetupAccount? {
        guard let server else { return nil }
        switch server.status {
        case .looking: return .looking
        case .unreachable: return .unreachable(server.whyUnreachable)
        case .managedWrong: return .unreachable(ServerText.managedWrong)
        case .ready:
            switch server.account?.state {
            case nil, .hidden: return nil
            case .signedIn: return .signedIn
            default: return .signedOut
            }
        }
    }

    private var setupData: SetupData? {
        guard let updates = server?.updates else { return nil }
        if updates.looking { return .running(updates.rows.filter { $0.state == .updating }.map(\.name)) }
        let failed = updates.problem != nil || updates.rows.contains { if case .failed = $0.state { true } else { false } }
        if failed, let words = updates.lookResult ?? updates.problem { return .failed(words) }
        if let words = updates.lookResult { return .ended(words) }
        return updates.byItself ? .starting : .off
    }

    /// The rows of the setup and how they are arranged, from the states as they are now.
    public var setupLayout: SetupLayout {
        let filter = setupFilter
        let facts = SetupFacts(access: access, helper: helper?.state, helperNote: helper?.message,
                               monitor: monitor?.state, monitorNote: monitor?.message,
                               filter: filter?.state, filterNote: filter?.message,
                               notifications: notifications != nil, permission: setupPermission,
                               account: setupAccount, data: setupData)
        return SetupRules.layout(facts, skipped: preferences.setupSkipped, pressed: setupPressed, shown: setupPagesShown)
    }
    public var setupRows: [SetupStepRow] { setupLayout.rows }

    /// The page on screen is remembered, so that it goes on counting once it is done.
    public func noteSetupPage() {
        guard setupRead || setupWatch == nil else { return }
        let layout = setupLayout
        if let i = layout.current { setupPagesShown.insert(layout.rows[i].step) }
    }

    /// Records that a button of the setup was pressed. A button that opens System Settings also asks for the floating guide.
    /// The action itself (opening the page, installing, turning on) is the view's, by the same calls as the pages.
    public func setupButtonPressed(_ button: SetupButton) {
        setupPressed.insert(button)
        setupPagesShown.insert(button.step)
        if button.opensSystemSettings { floatingAsked = button; setupFloatingVersion += 1 }
    }

    /// The person's press on "Allow Notifications": macOS asks only when it was never asked.
    public func askSetupNotifications() async {
        guard let notifications, await notifications.permission() == .notAsked else {
            setupPermission = await notifications?.permission()
            return
        }
        await notifications.askPermission()
        setupPermission = await notifications.permission()
    }

    /// The data page is on screen: one look, when none was made or is under way.
    public func setupDataAppeared() async {
        guard let updates = server?.updates, updates.lookResult == nil, !updates.running else { return }
        await updates.update(byHand: false)
    }

    /// Bumped when the floating guide's wish changes, so a view that reads it redraws.
    public private(set) var setupFloatingVersion = 0

    /// The guide the floating panel shows now: the one asked for, while the setup is open and its step still needs it.
    public var setupFloatingGuide: SetupGuide? {
        _ = setupFloatingVersion
        guard setupShown, let asked = floatingAsked, let row = setupRows.first(where: { $0.step == asked.step }),
              row.mark != .done else { return nil }
        // A page that moved on to another switch needs another guide, not this one.
        if asked.step != .access, asked.step != .helper, (row.button ?? row.again)?.guide != asked.guide { return nil }
        return asked.guide
    }

    /// The person closed the floating guide.
    public func dismissFloatingGuide() { floatingAsked = nil; setupFloatingVersion += 1 }

    // MARK: The watch

    /// True while the setup asks for the states by itself.
    public var isWatchingSetup: Bool { setupWatch != nil }

    /// Everything System Settings can change, asked once.
    private func readSetupStates() async {
        await recheckAccess()
        await helper?.refresh()
        await monitor?.refresh()
        makeSpareFilter()
        await setupFilter?.refresh()
        if let notifications { setupPermission = await notifications.permission() }
    }

    /// While the setup is visible and something System Settings can change is open, asks every two seconds, so a step
    /// ticks while the person is still there. It stops when nothing is open or the setup closes. Nothing else polls.
    public func startSetupWatch() {
        guard setupShown, setupWatch == nil else { return }
        makeSpareFilter()
        guard setupLayout.watchOpen else { return }
        let ticker = memoryTicker
        setupRead = false
        setupWatch = Task { [weak self] in
            while !Task.isCancelled {
                guard let self, self.setupShown, self.setupLayout.watchOpen else { break }
                await self.readSetupStates()
                if Task.isCancelled { break }
                self.setupRead = true
                self.noteSetupPage()
                // Nothing open: nothing more to ask, and nothing asks again.
                if !self.setupLayout.watchOpen { break }
                do { try await ticker.sleep(.seconds(2)) } catch { break }
            }
            if !Task.isCancelled { self?.setupWatch = nil }
        }
    }

    public func stopSetupWatch() { setupWatch?.cancel(); setupWatch = nil }

    /// The window was closed. It opens on the Overview again, unless the screen is busy with a scan or a run.
    /// An alert or a row of the menu bar that opens the window chooses its screen after this.
    public func windowClosed() {
        guard overview != nil, let id = selectedModuleID, !screenIsScanning(id) else { return }
        chooseScreen(Self.overviewID)
    }

    /// Whether the main window can be seen, and whether the Mac is awake and unlocked. The live page of Agents
    /// is told to the engine as looked at only while both hold.
    @ObservationIgnored private var windowSeen = true
    @ObservationIgnored private var macAwake = true

    public func window(seen: Bool) { windowSeen = seen; agentLog?.looking.window(seen: seen) }
    public func mac(awake: Bool) { macAwake = awake; agentLog?.looking.mac(awake: awake) }

    /// The person chose to go on without Full Disk Access. Kept in memory only.
    public private(set) var continuedWithoutAccess = false

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored let now: @Sendable () -> Date
    @ObservationIgnored private let memoryTicker: any MemoryTicker
    /// The window's settings, handed to every module.
    public let preferences: Preferences
    @ObservationIgnored private var watcher: Task<Void, Never>?
    /// Puts back what the root helper moved: one for every Done screen. It follows the helper's state.
    public let restores: RootRestoreModel
    /// Called after each engine hello with the capabilities it listed, before any screen can
    /// send a request. The root relay starts here.
    @ObservationIgnored public var onEngineReady: (@Sendable ([String]) async -> Void)?

    /// The person's home folder, which the Large Files screen suggests folders in.
    @ObservationIgnored let home: String

    /// Asked before any request the root helper acts on. Handed to every screen model.
    @ObservationIgnored let ownerCheck: any OwnerCheck

    public init(client: any EngineService, now: @escaping @Sendable () -> Date = { Date() },
                memoryTicker: any MemoryTicker = SystemTicker(), preferences: Preferences = Preferences(),
                home: String = NSHomeDirectory(), ownerCheck: any OwnerCheck = NoOwnerCheck()) {
        self.client = client; self.now = now; self.memoryTicker = memoryTicker; self.preferences = preferences
        self.home = home
        self.ownerCheck = ownerCheck
        self.restores = RootRestoreModel(client: client)
        self.restores.ownerCheck = ownerCheck
        self.agentWarnings = AgentWarningModel(store: preferences.store, now: now)
        agentWarnings.onShow = { [weak self] target in self?.showAgents(target) }
        agentWarnings.onHold = { [weak self] target in self?.holdAgentFiles(target) }
    }

    public var selectedModule: ModuleModel? { modules.first { $0.id == selectedModuleID } }

    /// True when the sidebar shows the Memory entry: only when the engine says
    /// it offers memory.
    public var hasMemory: Bool { memory != nil }

    /// True when the engine offers the menu bar panel's figures (`vitals`).
    public var hasVitals: Bool { capabilities.contains(vitalsCapability) }

    /// True when the engine offers the Protection scan (`protect`).
    public var hasProtect: Bool { capabilities.contains(protectCapability) }

    /// True when the sidebar shows the Startup entry: only when the engine
    /// says it offers startup.
    public var hasStartup: Bool { startup != nil }

    /// True while the Startup screen is the one chosen.
    public var startupSelected: Bool { selectedModuleID == Self.startupID && startup != nil }

    /// True when the sidebar shows Maintenance: only when the engine offers `maintenance`.
    public var hasMaintenance: Bool { maintenance != nil }

    /// True while the Maintenance page is the one chosen.
    public var maintenanceSelected: Bool { selectedModuleID == Self.maintenanceID && maintenance != nil }

    /// Set by the app: the Updates page is then there with every engine, for Preen's own data.
    public var hasPreenData = false
    /// True when the sidebar shows Updates.
    public var hasUpdates: Bool { updates != nil || hasPreenData }

    /// True while the Updates page is the one chosen.
    public var updatesSelected: Bool { selectedModuleID == updatesPageID && hasUpdates }

    /// True when the engine offers the check of agent files (`agents`).
    public var hasAgents: Bool { capabilities.contains(agentsCapability) }
    /// True when the sidebar shows Agents: the engine offers the record, the check of agent files, or both.
    public var hasAgentsSection: Bool { agentLog != nil || agents != nil }
    /// True while the Agents section is the one chosen.
    public var agentsSelected: Bool { selectedModuleID == Self.agentsID && hasAgentsSection }
    /// The page shown: an engine without one of the two shows the other.
    public var shownAgentsPage: AgentsPage {
        if agentLog == nil { return .files }
        return agents == nil && agentsPage == .files ? .activity : agentsPage
    }
    /// Opens the Agents section: on a session at its step, or on Activity.
    public func showAgents(_ target: AgentWarningTarget?) {
        guard chooseScreen(Self.agentsID) else { return }
        if let target, let log = agentLog {
            if !target.step.isEmpty { log.session.want(target.ref, step: target.step, at: target.at) }
            agentsRunShown = target.ref
            agentsPage = .sessions
        } else {
            agentsRunShown = nil
            agentsPage = .activity
        }
    }
    /// The session's page with the sheet that holds its files. Nothing is moved by this.
    private func holdAgentFiles(_ target: AgentWarningTarget) {
        showAgents(target)
        guard selectedModuleID == Self.agentsID, agentsRunShown == target.ref, let log = agentLog else { return }
        Task { await log.hold.open(AgentControlKey(target.ref)) }
    }
    /// True when the sidebar shows the Protection entry: only when the engine offers `protect`.
    public var hasProtection: Bool { protection != nil }

    /// True while the Protection screen is the one chosen.
    public var protectionSelected: Bool { selectedModuleID == Self.protectionID && protection != nil }

    /// True when the sidebar shows the Network entry: only when the engine offers `network`.
    public var hasNetwork: Bool { network != nil }

    /// True while the Network screen is the one chosen.
    public var networkSelected: Bool { selectedModuleID == Self.networkID && network != nil }

    /// Opens the Network screen, when the engine offers it and switching is allowed.
    @discardableResult
    public func selectNetwork() -> Bool { chooseScreen(Self.networkID) }

    /// True when the sidebar shows the Firewall entry: only when the engine offers `firewall`.
    public var hasFirewall: Bool { firewall != nil }

    /// True while the Firewall screen is the one chosen.
    public var firewallSelected: Bool { selectedModuleID == Self.firewallID && firewall != nil }

    /// Opens the Firewall screen, when the engine offers it and switching is allowed.
    @discardableResult
    public func selectFirewall() -> Bool { chooseScreen(Self.firewallID) }

    /// True while the Protection screen scans, makes its plan or runs it. A scan the schedule asked for
    /// does not count: it only looks, and the person did not start it.
    var protectionBusy: Bool {
        switch protection?.active.phase {
        case .scanning: protection?.inBackground != true
        case .planning, .running: true
        default: false
        }
    }

    /// True while the Memory screen is the one chosen.
    public var memorySelected: Bool { selectedModuleID == Self.memoryID && memory != nil }

    /// True when the sidebar shows the Overview entry: only when the engine
    /// says it offers the Overview.
    public var hasOverview: Bool { overview != nil }

    /// True while the Overview is the screen chosen.
    public var overviewSelected: Bool { selectedModuleID == Self.overviewID && overview != nil }

    /// The screen the access state calls for. The view only reads it.
    public var accessScreen: AccessScreen {
        // With the setup in the app, it takes the place of this screen.
        if setupAvailable { return .none }
        // Never over a scan, a run, a question or a report: only when every module is at Start.
        if modules.contains(where: { $0.state != .start }) { return .none }
        if let o = overview, o.state != .start { return .none }
        if let f = files, f.state != .start { return .none }
        return AccessGate.screen(access: access, locations: accessLocations, continued: continuedWithoutAccess)
    }

    /// True when any module is scanning, running or asking a question.
    public var anyBusy: Bool {
        modules.contains { $0.isBusy } || overview?.isBusy == true || startup?.isRemovingBroken == true || filesBusy
            || protectionBusy || monitorFound?.busy == true || agents?.isMoving == true || wifi?.isBusy == true
            || maintenance?.isBusy == true || extensionsList?.isChanging == true || updates?.isUpdating == true
    }

    /// The extensions of apps and browsers of the Extensions page. Nil without the capability.
    public var extensionsList: ExtensionsModel? { modules.lazy.compactMap(\.extensionsList).first }

    /// The Wi-Fi networks of the Privacy page. Nil without the capability.
    public var wifi: WifiModel? { modules.lazy.compactMap(\.wifi).first }

    /// True while Large Files scans, asks or cleans. Its scan as a step of the Overview does not count: the
    /// person did not start it, and it only looks.
    var filesBusy: Bool {
        guard files?.isBusy == true else { return false }
        return overview?.largeFiles?.phase != .scanning
    }

    /// True when the sidebar shows Large Files: only when the engine lists the module.
    public var hasFiles: Bool { files != nil }

    /// True while the Large Files screen is the one chosen.
    public var filesSelected: Bool { selectedModuleID == Self.filesID && files != nil }

    /// A real run (not a dry run) needs the person's word before the app quits.
    /// A dry run or a scan is stopped without asking.
    /// A change that has no stop of its own: the quit waits until it is done.
    private var changeMustFinish: Bool {
        if let p = protection?.active, p.phase == .running, !p.planDry { return true }
        if agents?.isMoving == true || restores.working != nil { return true }
        switch startup?.activity {
        case .changing, .resetting: return true
        default: return false
        }
    }

    public var quitDecision: QuitDecision {
        if quitRequested { return .alreadyQuitting }
        var real = modules.contains { m in
            if case .running(_, _, _, let dry) = m.state { return !dry }
            return false
        }
        if let o = overview, case .running(_, _, _, let dry) = o.state, !dry { real = true }
        // The Startup batch always changes real files.
        if startup?.isRemovingBroken == true { real = true }
        if wifi?.isForgetting == true { real = true }
        if maintenance?.isRunning == true { real = true }
        if extensionsList?.isChanging == true { real = true }
        if updates?.isUpdating == true { real = true }
        if changeMustFinish { real = true }
        // A Large Files clean moves the person's own files: the same word is asked first.
        if let f = files, case .running(_, _, _, let dry) = f.state, !dry, f.isBusy, !f.isPreparingPlan { real = true }
        return real ? .askToStop : .quitNow
    }

    /// The name of the app a run is waiting on: it stayed open after the
    /// request to quit and the person has not answered yet.
    public var waitingQuestionApp: String? { modules.lazy.compactMap { $0.uninstallRun.card?.name }.first }

    /// What the question "Stop after the current item and quit?" says under its title.
    public var quitAlertText: String {
        if changeMustFinish { return ExtensionsText.quitAlert }
        if !cleanRunning {
            if wifi?.isForgetting == true { return WifiText.quitAlert }
            if let m = maintenance, m.isRunning { return m.quitText }
            if extensionsList?.isChanging == true { return ExtensionsText.quitAlert }
            if updates?.isUpdating == true { return UpdatesText.quitAlert }
        }
        return UninstallText.quitAlertText(waiting: waitingQuestionApp)
    }

    /// Records that a quit was accepted. Later quits then see `.alreadyQuitting`.
    public func beginQuit() {
        quitRequested = true
        // A proof that comes back after this sends nothing.
        wifi?.withdraw()
        maintenance?.withdraw()
        extensionsList?.close()
        updates?.close()
    }

    /// Closing the last window ends the app only when no real run is going;
    /// a run keeps the app open so the person can come back to it.
    public var closingLastWindowQuits: Bool {
        if quitRequested { return true }
        if case .askToStop = quitDecision { return false }
        return true
    }

    /// What closing the last window does. With Preen in the menu bar the app
    /// keeps running (the window comes back from the menu). Without it, the
    /// run rule above decides, as it always did. A quit that was accepted
    /// always ends the app.
    public var quitsWhenWindowCloses: Bool {
        if quitRequested { return true }
        if preferences.showInMenuBar { return false }
        return closingLastWindowQuits
    }

    /// Asks every real run to stop after its current item, then waits until
    /// none is running any more (the engine answered or exited), at most `limit`.
    public func stopForQuit(limit: Duration = .seconds(120)) async {
        quitting = true
        for m in modules { await m.cancel() }
        await overview?.cancel()
        await files?.cancel()
        // The batch stops before its next row; the row being changed finishes.
        startup?.stopBatch()
        // A deletion and a removal of networks stop after the one they are on.
        await wifi?.cancel()
        await maintenance?.cancel()
        await extensionsList?.cancel()
        await updates?.cancel()
        // One snapshot may take 2 minutes, and the list is read after it.
        // The checks of a new app may take 5 minutes.
        let end = ContinuousClock.now + (updates?.isUpdating == true ? max(limit, .seconds(330))
            : maintenance?.deleting == true ? max(limit, .seconds(190)) : limit)
        while modules.contains(where: { if case .running = $0.state { true } else { false } })
                || (overview.map { if case .running = $0.state { true } else { false } } ?? false)
                || startup?.isRemovingBroken == true
                || changeMustFinish
                || wifi?.isForgetting == true
                || maintenance?.isRunning == true
                || extensionsList?.isChanging == true
                || updates?.isUpdating == true
                || (files.map { if case .running = $0.state { true } else { false } } ?? false),
              ContinuousClock.now < end {
            try? await Task.sleep(for: .milliseconds(25))
        }
    }

    func bumpFind() { findCount += 1 }

    /// Hides the first-launch screen until the app is started again.
    public func continueWithoutAccess() { continuedWithoutAccess = true }

    /// Tells every screen that the helper became ready or stopped being ready. No screen scans by itself: a screen
    /// whose scan had no root part says so in a quiet line with its Scan Again button.
    public func helperReadinessChanged(ready: Bool) async {
        for m in modules { await m.helperReadinessChanged(ready: ready) }
        await overview?.helperReadinessChanged(ready: ready)
        protection?.helperReady = ready
        maintenance?.helperReady = ready
        // A helper that was still being updated at launch: the filter's replacement waited for it.
        if ready, let filter = firewall?.filter { Task { await filter.updateIfNeeded() } }
    }

    /// Runs hello, builds the modules and asks for the access state.
    public func start() async {
        // A window opened again must not start over: that would drop the modules and any run.
        guard !started else { return }
        started = true
        state = .launching
        // A new build replaces the monitor at each start, setup or not. It waits for the helper to be read, and
        // has a task of its own, so that the window never waits for macOS.
        defer {
            monitorUpdate = Task { [weak self] in
                await self?.helper?.ensureChecked()
                await self?.monitor?.updateIfNeeded()
            }
            Task { [weak self] in
                await self?.helper?.ensureChecked()
                await self?.firewall?.filter?.updateIfNeeded()
            }
        }
        do {
            let h = try await client.hello()
            engineVersion = h.version
            if !h.logPath.isEmpty { logPath = h.logPath }
            // Beside the start: an app that is slow to open holds nothing up.
            Task { [weak self, client] in
                guard let names = try? await client.reopenOwed(), !names.isEmpty else { return }
                self?.reopenedLine = "Preen opened \(ListFormatter.localizedString(byJoining: names)) again."
            }
            let offered = (h.modules ?? []).filter { !$0.id.isEmpty }
            // Large Files has its own screen and model: it is no module of the generic window, and no step of the Overview.
            let hasFilesModule = offered.contains { $0.id == filesModuleID }
            let listed = offered.filter { $0.id != filesModuleID }
            let list = listed.isEmpty
                ? [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out files that are safe to remove.")]
                : listed
            modules = list.map {
                ModuleModel(id: $0.id, title: $0.title.isEmpty ? $0.id : $0.title, summary: $0.summary,
                            groups: $0.groups, client: client, now: now, preferences: preferences,
                            supportsPermanentDelete: h.capabilities.contains("delete-permanently"))
            }
            for m in modules { m.restores = restores; m.ownerCheck = ownerCheck }
            for m in modules { m.logPath = logPath; m.onRestart = { [weak self] in await self?.restartEngine() } }
            let canQuit = h.capabilities.contains(quitToUninstallCapability)
            for m in modules { m.supportsQuitToUninstall = canQuit }
            let rootUninstall = h.capabilities.contains(uninstallRootCapability)
            for m in modules { m.supportsRootUninstall = rootUninstall; m.helperReady = restores.helperReady }
            if h.capabilities.contains(permissionsCapability) {
                let p = PermissionsModel(client: client, now: now)
                p.leftoversEnabled = h.capabilities.contains(permissionsLeftoversCapability)
                permissions = p
                modules.first { $0.isApplications }?.permissions = p
            } else {
                permissions = nil
            }
            if let traces = modules.first(where: { $0.isPrivacy }), permissions != nil, modules.contains(where: { $0.isApplications }) {
                traces.onShowPermissions = { [weak self] in self?.showAppPermissions() }
            }
            if let plugIns = modules.first(where: { $0.isExtensions }) {
                plugIns.helperModel = { [weak self] in self?.helper }
                if h.capabilities.contains(extensionsCapability) {
                    let list = ExtensionsModel(client: client)
                    list.onRestart = { [weak self] in await self?.restartEngine() }
                    plugIns.extensionsList = list
                }
            }
            if let traces = modules.first(where: { $0.isPrivacy }), h.capabilities.contains(wifiNetworksCapability) {
                let w = WifiModel(client: client, ownerCheck: ownerCheck, now: now)
                w.helperReady = restores.helperReady
                w.helperModel = { [weak self] in self?.helper }
                traces.wifi = w
            }
            capabilities = h.capabilities
            await onEngineReady?(h.capabilities)
            if hasFilesModule {
                let f = FilesModel(client: client, now: now, preferences: preferences, home: home)
                f.logPath = logPath
                f.offersSimilar = h.capabilities.contains(similarPhotosCapability)
                f.onRestart = { [weak self] in await self?.restartEngine() }
                f.canShowModule = { [weak self] id in self?.sidebarOrder.contains(id) == true && id != filesModuleID }
                f.onShowModule = { [weak self] id in self?.chooseScreen(id) }
                files = f
            } else {
                files = nil
            }
            memory = h.capabilities.contains("memory")
                ? MemoryModel(client: client, now: now, ticker: memoryTicker) : nil
            memory?.restores = restores
            memory?.ownerCheck = ownerCheck
            startup = h.capabilities.contains("startup") ? StartupModel(client: client, now: now) : nil
            startup?.rootEnabled = h.capabilities.contains(StartupText.rootCapability)
            startup?.restores = restores
            if h.capabilities.contains(updatesCheckCapability) {
                let u = UpdatesModel(client: client, canInstall: h.capabilities.contains(updateInstallCapability),
                                     lost: updates?.lost ?? [])
                u.onRestart = { [weak self] in await self?.restartEngine() }
                updates = u
            } else {
                updates = nil
            }
            maintenance?.withdraw()
            if h.capabilities.contains(maintenanceCapability) {
                let m = MaintenanceModel(client: client, ownerCheck: ownerCheck, preferences: preferences, now: now)
                m.helperReady = restores.helperReady
                m.helperModel = { [weak self] in self?.helper }
                m.onRestart = { [weak self] in await self?.restartEngine() }
                maintenance = m
            } else {
                maintenance = nil
            }
            startup?.ownerCheck = ownerCheck
            memory?.onRestart = { [weak self] in await self?.restartEngine() }
            startup?.onRestart = { [weak self] in await self?.restartEngine() }
            protection = h.capabilities.contains(protectCapability) ? ProtectionModel(app: self, client: client) : nil
            protection?.quarantine.ownerCheck = ownerCheck
            protection?.helperReady = restores.helperReady
            protection?.hasDryRunSwitch = true
            agents = h.capabilities.contains(agentsCapability)
                ? AgentsModel(app: self, client: client, preferences: preferences, home: home, now: now) : nil
            agentLog = h.capabilities.contains(agentLogCapability)
                ? AgentLogModel(client: client, ownerCheck: ownerCheck, home: home, now: now) : nil
            agentLog?.looking.window(seen: windowSeen)
            agentLog?.looking.mac(awake: macAwake)
            network = h.capabilities.contains(networkCapability) ? NetworkModel(client: client, now: now, preferences: preferences,
                                         history: h.capabilities.contains(networkHistoryCapability)) : nil
            network?.onLive = { [weak self] in self?.onLiveBlocked?() }
            network?.ownerCheck = ownerCheck
            firewall = h.capabilities.contains(firewallCapability) ? FirewallModel(client: client, ownerCheck: ownerCheck, lists: h.capabilities.contains(firewallListsCapability), places: h.capabilities.contains(geoPlacesCapability), preferences: preferences) : nil
            if let fw = firewall {
                fw.cutAgent = { [weak self] at in self?.agentLog?.control.cutAgent(at: at) }
                fw.filter = spareFilter ?? makeFilter?(client)
                spareFilter = nil
                fw.filter?.onChange = { [weak fw] in await fw?.screenAppeared() }
                fw.onShowFilter = { [weak self] in _ = self?.chooseScreen(Self.firewallID) }
            }
            if h.capabilities.contains(overviewCapability) {
                let o = OverviewModel(client: client, modules: list, now: now, preferences: preferences)
                if let p = protection { o.threats = OverviewThreats(protection: p, client: client) }
                if let f = files { o.largeFiles = OverviewLargeFiles(files: f) }
                o.firewall = firewall
                o.blockedRequests = { [weak self] in self?.network?.live?.blocked }
                o.logPath = logPath
                o.restores = restores
                o.ownerCheck = ownerCheck
                o.supportsRootUninstall = rootUninstall
                o.helperReady = restores.helperReady
                o.onRestart = { [weak self] in await self?.restartEngine() }
                o.onRelease = { [weak self] in self?.releaseModulesFromOverview() }
                o.onSummary = { [weak self] in self?.overviewScanEnded() }
                o.onCleanDone = { [weak self] in self?.preferences.clearSizeCheck() }
                o.supportsPartScan = h.capabilities.contains(overviewOnlyCapability)
                o.sessionInUse = { [weak self] in
                    self?.modules.contains { m in
                        if m.isFromOverview && m.isBusy { return true }
                        // A run that waits for its yes or runs now: no scan of a part starts under it.
                        switch m.state {
                        case .running, .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: return true
                        default: return false
                        }
                    } ?? false
                }
                for m in modules {
                    m.fullScanRunning = { [weak o] in if let o, case .scanning = o.state { true } else { false } }
                    // A real clean of the module's own scan: the Overview scans that part again (section 22).
                    m.onCleaned = { [weak self, weak o] id in
                        o?.wantPartScan([id])
                        self?.preferences.clearSizeCheck()
                    }
                    m.onOverviewRunStarts = { [weak o] in await o?.overviewRunStarts() }
                    m.onOverviewRunEnded = { [weak o] in o?.overviewRunEnded() }
                    m.onLeftOverviewDone = { [weak self] id in self?.adoptOverviewResult(into: id) }
                }
                startup?.onBatchRemoved = { [weak o] snapshot, rows in o?.startupRowsRemoved(snapshot: snapshot, rows: rows) }
                startup?.onRemoved = { [weak o] in o?.wantPartScan(["startup"]) }
                overview = o
            } else {
                overview = nil
            }
            // The window opens on the Overview. A screen that is still there stays, as after a restart of the engine.
            let onOffer = Set(sidebarOrder)
            if let current = selectedModuleID, onOffer.contains(current) {
                // kept
            } else {
                selectedModuleID = overview != nil ? Self.overviewID : modules.first?.id
            }
            watchExits()
            state = .ready
            // With the record on, the one watch starts with the app, also with no window.
            if let log = agentLog {
                agentWarnings.attach(log)
                // What was left paused is known from the start, also when the record is off.
                Task { await log.load(); await log.control.readHeld(); await log.control.readCuts() }
            }
            await recheckAccess()
        } catch let e as EngineError {
            if case .protocolMismatch = e {
                started = false
                state = .failed(message: "This app and its helper do not match. Reinstall Preen to fix this.")
            } else {
                started = false
                state = .failed(message: "Preen could not start. \(Self.describe(e))")
            }
        } catch {
            started = false
            state = .failed(message: "Preen could not start. \(error.localizedDescription)")
        }
    }

    /// Starts Preen's helper again after it stopped (or after it failed to
    /// start): a new process, a new hello, and every screen made again at its
    /// start state. What was on the old screens is gone; nothing is resumed.
    public func restartEngine() async {
        guard !quitRequested, !isRestarting else { return }
        isRestarting = true
        defer { isRestarting = false }
        watcher?.cancel()
        watcher = nil
        await client.restart()
        files?.dropSimilar()
        modules = []; memory = nil; startup = nil; overview = nil; permissions = nil; files = nil
        protection = nil
        agents = nil
        agentWarnings.detach()
        agentLog?.stop(); agentLog = nil
        network?.stop(); network = nil
        firewall = nil
        spareFilter = nil
        capabilities = []; engineVersion = ""
        access = .unknown; accessLocations = []
        overviewNotice = nil
        started = false
        await start()
    }

    /// Asks the engine again. Call it when the app comes to the front.
    public func recheckAccess() async {
        do {
            let call = try await client.status()
            for try await ev in call.events {
                if case .status(let s) = ev {
                    access = switch s.fullDiskAccess {
                    case "granted": .granted
                    case "denied": .denied
                    default: .unknown
                    }
                    accessLocations = s.locations
                    if !s.logPath.isEmpty { logPath = s.logPath; for m in modules { m.logPath = s.logPath }; overview?.logPath = s.logPath; files?.logPath = s.logPath }
                    return
                }
            }
            access = .unknown
        } catch {
            access = .unknown
        }
    }

    public func shutdown() async {
        watcher?.cancel()
        watcher = nil
        await client.stop()
    }

    private func watchExits() {
        watcher?.cancel()
        let stream = client.exits
        watcher = Task { [weak self] in
            for await e in stream { await self?.engineExited(e) }
        }
    }

    func engineExited(_ e: EngineExit) async {
        if e.requested { return }
        for m in modules { await m.engineDidExit(e) }
        memory?.engineDidExit(e)
        startup?.engineDidExit(e)
        maintenance?.engineDidExit()
        extensionsList?.engineDidExit()
        updates?.engineDidExit()
        network?.stop()
        agents?.engineDidExit()
        agentLog?.engineDidExit()
        permissions?.engineDidExit()
        await overview?.engineDidExit(e)
        await files?.engineDidExit(e)
    }

    // MARK: Opening a screen from the Overview

    /// What `openFromOverview` did.
    public enum OverviewOpen: Equatable, Sendable {
        case opened
        /// The screen is busy with a scan or a run of its own, or a question; it keeps what it has.
        case busy(String)
        /// There is nothing to open: no finished Overview scan, or no such screen.
        case unavailable
    }

    /// Opens a screen on the Overview's scan, with no new scan. `module` is a
    /// module id, "memory" or "startup". `group` is a group of a storage
    /// module, "unused" or "leftovers" for Apps, or "broken" for Startup.
    /// A module that is scanning or running refuses, and the Overview's own
    /// run counts too. Memory opens as always, with its own fresh readings.
    @discardableResult
    public func openFromOverview(module id: String, group: String? = nil) -> OverviewOpen {
        overviewNotice = nil
        guard let o = overview else { return .unavailable }
        func refuse(_ name: String) -> OverviewOpen {
            let text = "\(name) is busy with a scan or a clean of its own. Wait until it is finished."
            overviewNotice = text
            return .busy(text)
        }
        // The Overview's one confirmation is open: the screen it asked about stays as it is.
        if case .confirm = o.state { return refuse(ModuleNames.name(for: Self.overviewID, fallback: "Overview")) }
        guard case .summary = o.state, let session = o.moduleSession else { return .unavailable }
        switch id {
        case Self.memoryID:
            guard memory != nil else { return .unavailable }
            selectedModuleID = Self.memoryID
            return .opened
        case Self.startupID:
            guard let su = startup, let list = o.startupList else { return .unavailable }
            guard su.adopt(snapshot: list, at: session.scannedAt, openOnBroken: group == "broken") else {
                return refuse(ModuleNames.name(for: id, fallback: "Startup"))
            }
            selectedModuleID = Self.startupID
            return .opened
        default:
            guard let m = modules.first(where: { $0.id == id }) else { return .unavailable }
            let shared: OverviewSelection? = ModuleModel.overviewStorageModules.contains(id) ? o.selection : nil
            let adopted = m.adopt(session, selection: shared, group: group) { [weak o] outcomes, dry in
                o?.applyModuleResults(outcomes, dryRun: dry, module: id)
            }
            guard adopted else { return refuse(ModuleNames.name(for: id, fallback: m.title)) }
            selectedModuleID = id
            return .opened
        }
    }

    /// Back to the Overview from a screen opened from it.
    public func backToOverview() {
        if overview != nil { selectedModuleID = Self.overviewID }
    }

    /// The Overview's scan stops being the one to show (a new scan, a run, Start
    /// Over, a failure or a scan that is too old): the modules that show it go back to Start.
    private func releaseModulesFromOverview() {
        for m in modules where m.isFromOverview { m.leaveOverview() }
        startup?.overviewListReleased()
    }

    private static func describe(_ e: EngineError) -> String {
        switch e {
        case .launchFailed(let m): m
        case .engineExited(let x): x.bySignal ? "It was stopped by the system." : "It exited with status \(x.status)."
        case .engine(_, let m): m
        default: EngineText.helperUnreachable
        }
    }
}
