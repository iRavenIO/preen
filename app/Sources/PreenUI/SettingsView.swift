import SwiftUI
import PreenKit

/// The words on the Settings window.
public enum SettingsText {
    public static let developerMode = "Developer mode"
    public static let showHostNames = "Show host names"
    public static let showHostNamesDetail = "The helper reads the names of the sites your apps connect to. They are kept in the network history on this Mac until you clear it. The firewall reads them also when this is off."
    public static let developerModeDetail = "Shows the Dry run switch. A dry run makes every check and removes nothing."
    public static let menuBar = "Show Preen in the menu bar"
    public static let menuBarFigure = "Show beside the icon"
    public static func menuBarFigureName(_ f: MenuBarFigure) -> String {
        switch f {
        case .none: "Nothing"
        case .memory: "Memory used"
        case .disk: "Free disk"
        case .network: "Network speed"
        }
    }
    public static let menuBarDetail = "Keeps Preen in the menu bar when its window is closed. Turn it off and closing the window quits Preen."
    public static let appearance = "Appearance"
    public static let appearanceDetail = "Light or dark. System follows the Mac's own setting."
    public static func appearanceName(_ choice: Preferences.Appearance) -> String {
        switch choice {
        case .system: "System"
        case .light: "Light"
        case .dark: "Dark"
        }
    }
    public static let alerts = "Alerts"
    public static let threatFound = "Harmful items found"
    public static let agentFlagged = "An AI agent file was flagged"
    public static let siteBlocked = "Tell me when a site is blocked"
    public static let lowDisk = "Low disk space"
    public static let firewallStopped = "Firewall stopped"
    public static let firewallStoppedHelp = "When the firewall is on but its rules could not be loaded."
    public static let trashLarge = "Trash is large"
    public static let trashLargeHelp = "When the Trash holds 2 GB or more."
    public static let alertBelow = "Alert below"
    public static func gigabytes(_ n: Int) -> String { "\(n) GB" }
    public static let memoryPressure = "High memory pressure"
    public static let alertsOff = "Alerts are off in System Settings"
    public static let openSystemSettings = "Open System Settings"
    public static let scans = "Scans"
    public static let scansDetail = "A scheduled scan only measures. It cleans nothing."
    public static let agentWatch = "While Preen runs, a changed agent file is checked soon after."
    public static func scheduleName(_ kind: ScheduleKind) -> String {
        switch kind {
        case .cleanupSize: "Cleanup size check"
        case .protectionQuick: "Protection scan"
        case .agentCheck: "Agent check"
        case .appUpdates: UpdatesText.byItself
        }
    }
    public static func frequencyName(_ f: ScheduleFrequency) -> String {
        switch f {
        case .off: "Off"
        case .daily: "Daily"
        case .weekly: "Weekly"
        }
    }
    /// The row under a scan that is on: when it runs.
    public static let scheduleTime = "Time"
    public static let scheduleDayAndTime = "Day and time"
    public static let scheduleAt = "At"
    public static let scheduleOn = "On"
    /// "09:00": an hour of the day.
    public static func hourName(_ h: Int) -> String { h < 10 ? "0\(h):00" : "\(h):00" }
    /// "Sunday" for 1 to "Saturday" for 7, as `Calendar` counts.
    public static func weekdayName(_ d: Int) -> String {
        ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"][min(max(d, 1), 7) - 1]
    }
    /// "Last run: 24 December 2026, 09:00", in the person's time zone.
    public static func lastRun(_ date: Date) -> String { "Last run: \(moment(date))" }
    /// "24 December 2026, 09:00", in the person's time zone.
    public static func moment(_ date: Date) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_GB")
        f.dateFormat = "d MMMM yyyy, HH:mm"
        return f.string(from: date)
    }
    public static let notRunYet = "Not run yet"
    public static let runningNow = "Running now"
    public static let about = "About"
    public static let general = "General"
    public static let menuBarSection = "Menu bar"
    public static let advanced = "Advanced"
    public static let setupGuide = "Setup guide"
    public static let setupGuideDetail = "Goes through access, protection, notifications and your account once more."
    /// "Version 0.1.0": the version of the program that does the work.
    public static func engineLine(_ version: String) -> String { "Version \(version)" }
    public static let licence = "Licensed under the Apache License 2.0"
}

/// The content of the standard Settings window (Command-comma).
public struct SettingsView: View {
    @Bindable var preferences: Preferences
    let app: AppModel?
    let helper: HelperModel?
    let login: LoginLaunchModel?
    let alerts: AlertWatcher?
    let scans: ScanScheduler?
    let protectionOn: Bool
    let server: ServerModel?
    let lock: OwnerLockModel?
    @Environment(\.openWindow) private var openWindow
    /// A picture of the whole window shows every group.
    @Environment(\.staticFullHeight) private var fullHeight

    /// `app` is only read, for the engine version. `helper` adds the section of the
    /// administrator helper; without it the section is not shown. `login` adds the
    /// switch for opening at login. `alerts` adds the switches of the alerts. `scans` adds the
    /// schedules of the scans that have a runner. `protectionOn` adds the switch of the threat alert. `server`
    /// adds "Server" and "Account and updates". `lock` adds the time for which a password counts.
    public init(preferences: Preferences, app: AppModel? = nil, helper: HelperModel? = nil,
                login: LoginLaunchModel? = nil, alerts: AlertWatcher? = nil, scans: ScanScheduler? = nil,
                protectionOn: Bool = false, server: ServerModel? = nil, lock: OwnerLockModel? = nil) {
        self.preferences = preferences; self.app = app; self.helper = helper; self.login = login
        self.alerts = alerts; self.scans = scans; self.protectionOn = protectionOn
        self.server = server; self.lock = lock
    }

    /// The width of the window, and its height on a screen too short for all groups.
    static let width: CGFloat = 560
    static let shortHeight: CGFloat = 560

    /// The groups as they are, or, on a screen too short for them, the same groups scrolling.
    public var body: some View {
        Group {
            if fullHeight {
                groups
            } else {
                ViewThatFits(in: .vertical) {
                    groups
                    Scroller { groups }.frame(width: Self.width, height: Self.shortHeight)
                }
                .frame(maxHeight: 600)
            }
        }
        .background(Backdrop())
    }

    private var groups: some View {
        VStack(alignment: .leading, spacing: Gap.l) {
            if let server { AccountSettingsView(server: server) }
            general
            if let lock { OwnerLockSettings(lock: lock) }
            menuBar
            if let alerts { AlertSettingsView(alerts: alerts, protectionOn: protectionOn, agentsOn: app?.hasAgents == true) }
            if let app, app.agentLog != nil { AgentWarningSettingsView(warnings: app.agentWarnings) }
            if let scans { ScanSettingsView(scans: scans) }
            if let helper { HelperSettingsView(helper: helper, developer: preferences.developerMode) }
            advanced
            about
        }
        .padding(Gap.l)
        .frame(width: Self.width, alignment: .leading)
    }

    private var general: some View {
        SettingsSection(SettingsText.general) {
            SettingsRow(SettingsText.appearance, detail: SettingsText.appearanceDetail) {
                SegmentedGroup {
                    ForEach(Preferences.Appearance.allCases, id: \.self) { choice in
                        ChipChoice(title: SettingsText.appearanceName(choice), chosen: preferences.appearance == choice) {
                            preferences.appearance = choice
                        }
                        .recordFrame("setting:appearance-\(choice)")
                    }
                }
                .fixedSize()
                .accessibilityElement(children: .contain)
                .accessibilityLabel(SettingsText.appearance)
            }
            .onChange(of: preferences.appearance) { _, choice in AppAppearance.apply(choice) }
            if let login { LoginLaunchSettings(login: login) }
            if let app, app.setupAvailable {
                SettingsRow(SettingsText.setupGuide, detail: SettingsText.setupGuideDetail) {
                    Button(SetupText.showAgain) {
                        app.showSetup()
                        openWindow(id: "main")
                        NSApp.activate(ignoringOtherApps: true)
                    }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel(SetupText.showAgain)
                }
            }
        }
    }

    private var menuBar: some View {
        SettingsSection(SettingsText.menuBarSection) {
            SettingsRow(SettingsText.menuBar, detail: SettingsText.menuBarDetail) {
                SettingsSwitch(SettingsText.menuBar, isOn: $preferences.showInMenuBar)
            }
            SettingsRow(SettingsText.menuBarFigure) {
                SettingsChoice(SettingsText.menuBarFigure,
                               choices: MenuBarFigure.allCases.filter { $0 != .network || app?.hasNetwork == true },
                               chosen: $preferences.menuBarFigure, name: SettingsText.menuBarFigureName)
            }
            .disabled(!preferences.showInMenuBar)
        }
    }

    private var advanced: some View {
        SettingsSection(SettingsText.advanced) {
            SettingsRow(SettingsText.showHostNames, detail: SettingsText.showHostNamesDetail) {
                SettingsSwitch(SettingsText.showHostNames, isOn: $preferences.showHostNames)
            }
            SettingsRow(SettingsText.developerMode, detail: SettingsText.developerModeDetail) {
                SettingsSwitch(SettingsText.developerMode, isOn: $preferences.developerMode)
            }
        }
    }

    private var about: some View {
        SettingsSection(SettingsText.about) {
            HStack(spacing: Gap.sm) {
                BrandMark(side: 32, breathes: false)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Preen").font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    Text(SettingsText.licence).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                Spacer(minLength: Gap.m)
                if let version = app?.engineVersion, !version.isEmpty {
                    Text(SettingsText.engineLine(version)).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .textSelection(.enabled)
                }
            }
            .settingsRowRoom()
        }
    }
}

/// The switches of the alerts the menu bar item can post: harmful items found (only with Protection), Low disk
/// with its threshold, memory pressure, and a site the firewall blocked.
struct AlertSettingsView: View {
    @Bindable var alerts: AlertWatcher
    var protectionOn = false
    var agentsOn = false

    var body: some View {
        SettingsSection(SettingsText.alerts) {
            if alerts.notificationsAllowed == false {
                SettingsRow(SettingsText.alertsOff) {
                    Button(SettingsText.openSystemSettings) { PrivacySettings.open("notifications") }
                        .buttonStyle(ChipButtonStyle())
                        .recordFrame("settings:alerts-open")
                }
            }
            if protectionOn { row(SettingsText.threatFound, $alerts.settings.threatFound) }
            if agentsOn { row(SettingsText.agentFlagged, $alerts.settings.agentFlagged) }
            row(SettingsText.lowDisk, $alerts.settings.lowDisk)
            if alerts.settings.lowDisk {
                SettingsRow(SettingsText.alertBelow) {
                    SettingsChoice(SettingsText.alertBelow, choices: AlertSettings.thresholdChoices,
                                   chosen: $alerts.settings.diskThresholdGB, name: SettingsText.gigabytes)
                }
            }
            row(SettingsText.memoryPressure, $alerts.settings.memoryPressure)
            row(SettingsText.siteBlocked, $alerts.settings.siteBlocked)
            row(SettingsText.firewallStopped, $alerts.settings.firewallStopped, detail: SettingsText.firewallStoppedHelp)
            row(SettingsText.trashLarge, $alerts.settings.trashLarge, detail: SettingsText.trashLargeHelp)
        }
        // Read again only once Preen has asked: before that, "not allowed" would only mean "not asked yet".
        .task { if alerts.notificationsAllowed != nil { await alerts.refreshPermission() } }
    }

    private func row(_ title: String, _ on: Binding<Bool>, detail: String? = nil) -> some View {
        SettingsRow(title, detail: detail) { SettingsSwitch(title, isOn: on) }
    }
}

/// The schedules of the scans that have a runner: how often, at what hour and on what day, and when
/// each last ran. A scheduled scan only measures.
struct ScanSettingsView: View {
    @Bindable var scans: ScanScheduler

    var body: some View {
        SettingsSection(SettingsText.scans, note: SettingsText.scansDetail) {
            ForEach(ScheduleKind.scans.filter { scans.hasRunner($0) }, id: \.self) { kind in
                rows(kind)
            }
        }
    }

    @ViewBuilder
    private func rows(_ kind: ScheduleKind) -> some View {
        let title = SettingsText.scheduleName(kind)
        let frequency = scans.schedules[kind].frequency
        SettingsRow(title, detail: kind == .agentCheck && frequency != .off ? SettingsText.agentWatch : nil, status: statusLine(kind)) {
            SettingsChoice(title, choices: [ScheduleFrequency.off, .daily, .weekly], chosen: $scans.schedules[kind].frequency,
                           name: SettingsText.frequencyName)
        }
        if frequency != .off {
            SettingsRow(frequency == .weekly ? SettingsText.scheduleDayAndTime : SettingsText.scheduleTime) {
                HStack(spacing: Gap.s) {
                    if frequency == .weekly {
                        SettingsChoice("\(title), \(SettingsText.scheduleOn)", choices: Array(1...7),
                                       chosen: $scans.schedules[kind].weekday, name: SettingsText.weekdayName)
                    }
                    SettingsChoice("\(title), \(SettingsText.scheduleAt)", choices: Array(0..<24),
                                   chosen: $scans.schedules[kind].hour, name: SettingsText.hourName)
                }
            }
        }
    }

    private func statusLine(_ kind: ScheduleKind) -> String {
        if scans.running.contains(kind) { return SettingsText.runningNow }
        if let date = scans.lastRuns[kind] { return SettingsText.lastRun(date) }
        return SettingsText.notRunYet
    }
}

/// The switch for opening at login, with what macOS said about it. Its rows stand in the card General.
struct LoginLaunchSettings: View {
    let login: LoginLaunchModel

    var body: some View {
        SettingsRow(LoginLaunchText.title, detail: LoginLaunchText.detail, status: login.problem) {
            SettingsSwitch(LoginLaunchText.title, isOn: Binding(get: { login.isOn }, set: { login.set($0) }))
        }
        .onAppear { login.refresh() }
        if login.state == .needsApproval {
            SettingsRow(LoginLaunchText.needsApproval) {
                Button(LoginLaunchText.openLoginItems) { LoginItemsSettings.openPage() }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel(LoginLaunchText.openLoginItems)
            }
        }
    }
}
