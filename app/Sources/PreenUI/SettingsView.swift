import SwiftUI
import PreenKit

/// The words on the Settings window.
public enum SettingsText {
    public static let developerMode = "Developer mode"
    public static let showHostNames = "Show host names"
    public static let showHostNamesDetail = "The helper reads the names of the sites your apps connect to. Nothing else is read, and nothing is kept."
    public static let developerModeDetail = "Shows the Dry run switch. A dry run makes every check and removes nothing."
    public static let menuBar = "Show Preen in the menu bar"
    public static let menuBarDetail = "Keeps Preen in the menu bar when its window is closed. Turn it off and closing the window quits Preen."
    public static let appearance = "Appearance"
    public static let appearanceDetail = "Light or dark. Automatic follows the Mac's own setting."
    public static func appearanceName(_ choice: Preferences.Appearance) -> String {
        switch choice {
        case .system: "Automatic"
        case .light: "Light"
        case .dark: "Dark"
        }
    }
    public static let alerts = "Alerts"
    public static let threatFound = "Harmful items found"
    public static let siteBlocked = "Tell me when a site is blocked"
    public static let lowDisk = "Low disk space"
    public static let alertBelow = "Alert below"
    public static func gigabytes(_ n: Int) -> String { "\(n) GB" }
    public static let memoryPressure = "High memory pressure"
    public static let alertsOff = "Alerts are off in System Settings"
    public static let scans = "Scans"
    public static let scansDetail = "A scheduled scan only measures. It cleans nothing."
    public static func scheduleName(_ kind: ScheduleKind) -> String {
        switch kind {
        case .cleanupSize: "Cleanup size check"
        case .protectionQuick: "Protection scan"
        case .agentCheck: "Agent check"
        }
    }
    public static func frequencyName(_ f: ScheduleFrequency) -> String {
        switch f {
        case .off: "Off"
        case .daily: "Daily"
        case .weekly: "Weekly"
        }
    }
    public static let scheduleAt = "At"
    public static let scheduleOn = "On"
    /// "09:00": an hour of the day.
    public static func hourName(_ h: Int) -> String { h < 10 ? "0\(h):00" : "\(h):00" }
    /// "Sunday" for 1 to "Saturday" for 7, as `Calendar` counts.
    public static func weekdayName(_ d: Int) -> String {
        ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"][min(max(d, 1), 7) - 1]
    }
    public static func lastRun(_ date: Date) -> String {
        "Last run: \(date.formatted(date: .abbreviated, time: .shortened))"
    }
    public static let notRunYet = "Not run yet"
    public static let runningNow = "Running now"
    public static let about = "About"
    /// "Engine 0.1.0": the version of the program that does the work.
    public static func engineLine(_ version: String) -> String { "Version \(version)" }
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
    @Environment(\.openWindow) private var openWindow

    /// `app` is only read, for the engine version. `helper` adds the section of the
    /// administrator helper; without it the section is not shown. `login` adds the
    /// switch for opening at login. `alerts` adds the switches of the alerts. `scans` adds the
    /// schedules of the scans that have a runner. `protectionOn` adds the switch of the threat alert.
    public init(preferences: Preferences, app: AppModel? = nil, helper: HelperModel? = nil,
                login: LoginLaunchModel? = nil, alerts: AlertWatcher? = nil, scans: ScanScheduler? = nil,
                protectionOn: Bool = false) {
        self.preferences = preferences; self.app = app; self.helper = helper; self.login = login
        self.alerts = alerts; self.scans = scans; self.protectionOn = protectionOn
    }

    /// The panes as they are, or, on a screen too short for them, the same panes scrolling.
    public var body: some View {
        ViewThatFits(in: .vertical) {
            panes
            Scroller { panes }.frame(width: 420, height: 560)
        }
        .frame(maxHeight: 600)
    }

    private var panes: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Picker(SettingsText.appearance, selection: $preferences.appearance) {
                ForEach(Preferences.Appearance.allCases, id: \.self) { Text(SettingsText.appearanceName($0)).tag($0) }
            }
            .pickerStyle(.segmented)
            .onChange(of: preferences.appearance) { _, choice in AppAppearance.apply(choice) }
            Text(SettingsText.appearanceDetail)
                .font(Typo.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Divider().padding(.vertical, Gap.xs)
            Toggle(SettingsText.menuBar, isOn: $preferences.showInMenuBar)
                .accessibilityLabel(SettingsText.menuBar)
            Text(SettingsText.menuBarDetail)
                .font(Typo.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Divider().padding(.vertical, Gap.xs)
            if let alerts {
                AlertSettingsView(alerts: alerts, protectionOn: protectionOn)
                Divider().padding(.vertical, Gap.xs)
            }
            if let scans {
                ScanSettingsView(scans: scans)
                Divider().padding(.vertical, Gap.xs)
            }
            if let login {
                LoginLaunchSettings(login: login)
                Divider().padding(.vertical, Gap.xs)
            }
            Toggle(SettingsText.showHostNames, isOn: $preferences.showHostNames)
                .accessibilityLabel(SettingsText.showHostNames)
            Text(SettingsText.showHostNamesDetail)
                .font(Typo.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Divider().padding(.vertical, Gap.xs)
            Toggle(SettingsText.developerMode, isOn: $preferences.developerMode)
                .accessibilityLabel(SettingsText.developerMode)
            Text(SettingsText.developerModeDetail)
                .font(Typo.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            Divider().padding(.vertical, Gap.xs)
            if let helper {
                HelperSettingsView(helper: helper)
                Divider().padding(.vertical, Gap.xs)
            }
            if let app, app.setupAvailable {
                Button(SetupText.showAgain) {
                    app.showSetup()
                    openWindow(id: "main")
                    NSApp.activate(ignoringOtherApps: true)
                }
                .accessibilityLabel(SetupText.showAgain)
                Divider().padding(.vertical, Gap.xs)
            }
            Text(SettingsText.about).font(Typo.captionStrong).foregroundStyle(.secondary)
            HStack(spacing: Gap.sm) {
                BrandMark(side: 40, breathes: false)
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text("Preen").font(.headline)
                    if let version = app?.engineVersion, !version.isEmpty {
                        Text(SettingsText.engineLine(version)).font(Typo.caption).foregroundStyle(.secondary)
                            .textSelection(.enabled)
                    }
                }
            }
        }
        .padding(Gap.l)
        .frame(width: 420, alignment: .leading)
    }
}

/// The switches of the alerts the menu bar item can post: harmful items found (only with Protection), Low disk
/// with its threshold, memory pressure, and a site the firewall blocked.
struct AlertSettingsView: View {
    @Bindable var alerts: AlertWatcher
    var protectionOn = false

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(SettingsText.alerts).font(Typo.captionStrong).foregroundStyle(.secondary)
            if protectionOn {
                Toggle(SettingsText.threatFound, isOn: $alerts.settings.threatFound)
                    .accessibilityLabel(SettingsText.threatFound)
            }
            Toggle(SettingsText.lowDisk, isOn: $alerts.settings.lowDisk)
                .accessibilityLabel(SettingsText.lowDisk)
            if alerts.settings.lowDisk {
                Picker(SettingsText.alertBelow, selection: $alerts.settings.diskThresholdGB) {
                    ForEach(AlertSettings.thresholdChoices, id: \.self) { Text(SettingsText.gigabytes($0)).tag($0) }
                }
                .accessibilityLabel(SettingsText.alertBelow)
            }
            Toggle(SettingsText.memoryPressure, isOn: $alerts.settings.memoryPressure)
                .accessibilityLabel(SettingsText.memoryPressure)
            Toggle(SettingsText.siteBlocked, isOn: $alerts.settings.siteBlocked)
                .accessibilityLabel(SettingsText.siteBlocked)
            if alerts.notificationsAllowed == false {
                Text(SettingsText.alertsOff)
                    .font(Typo.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        // Read again only once Preen has asked: before that, "not allowed" would only mean "not asked yet".
        .task { if alerts.notificationsAllowed != nil { await alerts.refreshPermission() } }
    }
}

/// The schedules of the scans that have a runner: how often, at what hour and on what day, and when
/// each last ran. A scheduled scan only measures.
struct ScanSettingsView: View {
    @Bindable var scans: ScanScheduler

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(SettingsText.scans).font(Typo.captionStrong).foregroundStyle(.secondary)
            Text(SettingsText.scansDetail)
                .font(Typo.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            ForEach(ScheduleKind.allCases.filter { scans.hasRunner($0) }, id: \.self) { kind in
                block(kind)
            }
        }
    }

    @ViewBuilder
    private func block(_ kind: ScheduleKind) -> some View {
        let title = SettingsText.scheduleName(kind)
        Picker(title, selection: $scans.schedules[kind].frequency) {
            ForEach([ScheduleFrequency.off, .daily, .weekly], id: \.self) { Text(SettingsText.frequencyName($0)).tag($0) }
        }
        .accessibilityLabel(title)
        if scans.schedules[kind].frequency != .off {
            Picker(SettingsText.scheduleAt, selection: $scans.schedules[kind].hour) {
                ForEach(0..<24, id: \.self) { Text(SettingsText.hourName($0)).tag($0) }
            }
            .accessibilityLabel("\(title), \(SettingsText.scheduleAt)")
        }
        if scans.schedules[kind].frequency == .weekly {
            Picker(SettingsText.scheduleOn, selection: $scans.schedules[kind].weekday) {
                ForEach(1...7, id: \.self) { Text(SettingsText.weekdayName($0)).tag($0) }
            }
            .accessibilityLabel("\(title), \(SettingsText.scheduleOn)")
        }
        Text(statusLine(kind))
            .font(Typo.caption).foregroundStyle(.secondary)
    }

    private func statusLine(_ kind: ScheduleKind) -> String {
        if scans.running.contains(kind) { return SettingsText.runningNow }
        if let date = scans.lastRuns[kind] { return SettingsText.lastRun(date) }
        return SettingsText.notRunYet
    }
}

/// The switch for opening at login, with what macOS said about it.
struct LoginLaunchSettings: View {
    let login: LoginLaunchModel

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Toggle(LoginLaunchText.title, isOn: Binding(get: { login.isOn }, set: { login.set($0) }))
                .accessibilityLabel(LoginLaunchText.title)
            Text(LoginLaunchText.detail)
                .font(Typo.caption).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if login.state == .needsApproval {
                HStack(spacing: Gap.sm) {
                    Text(LoginLaunchText.needsApproval).font(Typo.caption)
                        .fixedSize(horizontal: false, vertical: true)
                    Button(LoginLaunchText.openLoginItems) { LoginItemsSettings.openPage() }
                        .accessibilityLabel(LoginLaunchText.openLoginItems)
                }
            }
            if let problem = login.problem {
                Text(problem).font(Typo.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .onAppear { login.refresh() }
    }
}
