import SwiftUI
import PreenKit

/// The words on the Settings window.
public enum SettingsText {
    public static let developerMode = "Developer mode"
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
    @Environment(\.openWindow) private var openWindow

    /// `app` is only read, for the engine version. `helper` adds the section of the
    /// administrator helper; without it the section is not shown. `login` adds the
    /// switch for opening at login.
    public init(preferences: Preferences, app: AppModel? = nil, helper: HelperModel? = nil,
                login: LoginLaunchModel? = nil) {
        self.preferences = preferences; self.app = app; self.helper = helper; self.login = login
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
            if let login {
                LoginLaunchSettings(login: login)
                Divider().padding(.vertical, Gap.xs)
            }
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
