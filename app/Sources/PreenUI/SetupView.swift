import AppKit
import SwiftUI
import PreenKit

/// The first-run setup: what Preen needs from the person, one step on a page. The page of a step says why, has the one
/// primary button and always a way on without the step. The last page offers the daily updates and starts the first scan. Nothing here turns
/// anything on by itself: each button calls what the matching page of the window calls.
struct SetupView: View {
    let app: AppModel
    /// Shows the floating guide. A picture or a test passes nothing.
    var guide: SetupGuidePanelController? = .shared
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        let layout = app.setupLayout
        Scroller(centered: true) {
            VStack(spacing: Gap.l) {
                BrandMark(side: 80, breathes: false)
                if let current = layout.current {
                    if layout.counted.count > 1 { SetupSteps(layout: layout) }
                    let row = layout.rows[current]
                    SetupStepView(row: row, number: layout.number, progress: layout.progress, server: app.server,
                                  press: { press($0) }, skip: { app.skipSetupStep(row.step) })
                        .id(row.step)
                        .task(id: row.step) { if row.step == .data, !staticRender { await app.setupDataAppeared() } }
                    foot
                } else {
                    last(layout)
                }
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
        .disabled(app.autoUpdates?.asking == true)
        .overlay { if let auto = app.autoUpdates, auto.asking { AutoUpdatesDialog(auto: auto) } }
        .onAppear {
            // Opened by the installer, Preen comes to the front, not behind the Installer.
            NSApplication.shared.activate(ignoringOtherApps: true)
            app.startSetupWatch()
            app.noteSetupPage()
            syncGuide()
        }
        .onDisappear {
            app.stopSetupWatch()
            guide?.hide()
        }
        .onChange(of: layout.current.map { layout.rows[$0].step }) {
            app.noteSetupPage()
            app.startSetupWatch()
        }
        .onChange(of: app.setupFloatingGuide) { syncGuide() }
    }

    /// Says that the steps can wait, and leaves the setup.
    private var foot: some View {
        VStack(spacing: Gap.s) {
            Text(SetupText.welcome).font(Typo.caption).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: Metrics.readable)
            Button { app.closeSetup() } label: {
                Text(SetupText.start).font(Typo.captionStrong).foregroundStyle(Palette.link)
                    .padding(.horizontal, Gap.s).frame(minHeight: Metrics.control)
            }
            .buttonStyle(PressableStyle(ringed: true))
            .accessibilityLabel(SetupText.start)
            .recordFrame("setup-start")
        }
    }

    /// Every step is done or left out: what each came to, and the first scan with a quiet Not now beside it.
    @ViewBuilder private func last(_ layout: SetupLayout) -> some View {
        VStack(spacing: Gap.sm) {
            Text(layout.allDone ? layout.progress : SetupText.ready).font(Typo.display).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            Text(layout.allDone ? SetupText.welcomeDone : SetupText.readySkipped).font(Typo.lead).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: Metrics.readable)
            if !layout.leftOut.isEmpty {
                Text(SetupText.leftOut(layout.leftOut)).font(Typo.body).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: Metrics.readable)
                    .testMark("setup-left-out", SetupText.leftOut(layout.leftOut))
            }
        }
        ListCard(layout.rows, id: \.title) { row in
            HStack(alignment: .top, spacing: Gap.sm) {
                SetupMarkIcon(row: row).frame(width: TileSide.list, alignment: .leading)
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(row.title).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    Text(row.text).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
            .rowCard(interactive: false)
            .accessibilityElement(children: .combine)
        }
        .frame(maxWidth: Metrics.readable)
        if let auto = app.autoUpdates {
            SettingsSection(UpdatesText.byItselfTitle, note: UpdatesText.byItselfDetail) {
                SettingsRow(UpdatesText.byItself) {
                    SettingsSwitch(UpdatesText.byItself, isOn: Binding(get: { auto.isOn }, set: { auto.set($0) }))
                        .recordFrame("setup-auto-updates")
                }
            }
            .frame(maxWidth: Metrics.readable)
        }
        HStack(spacing: Gap.sm) {
            Button(SetupText.notNow) { app.closeSetup() }
                .buttonStyle(PillButtonStyle(prominent: false))
                .keyboardShortcut(.cancelAction)
                .accessibilityLabel(SetupText.notNow)
                .recordFrame("setup-not-now")
            Button(SetupText.startFirstScan) { Task { await app.startFirstScan() } }
                .buttonStyle(PillButtonStyle())
                .keyboardShortcut(.defaultAction)
                .accessibilityLabel(SetupText.startFirstScan)
                .recordFrame("setup-first-scan")
        }
    }

    private func press(_ button: SetupButton) {
        app.setupButtonPressed(button)
        switch button {
        case .openSystemSettings, .openMonitorAccess: FirstLaunchView.openSettings()
        // The same calls as Settings and the pages: each model checks first, the owner check included.
        case .installHelper: Task { await app.helper?.installHelper() }
        case .reinstallHelper: Task { await app.helper?.reinstallHelper() }
        case .openLoginItems: LoginItemsSettings.openPage()
        case .turnOnMonitor: Task { await app.monitor?.turnOn() }
        case .openExtensions: PrivacySettings.open("monitor-extension")
        case .turnOnFilter: Task { await app.setupFilter?.turnOn() }
        case .turnOnFilterInSettings:
            PrivacySettings.open("filter-extension")
            Task { await app.setupFilter?.turnOn() }
        case .openFilterSettings: PrivacySettings.open("filter-extension")
        case .allowNotifications: Task { await app.askSetupNotifications() }
        }
        // A step that was left open again is watched again.
        app.startSetupWatch()
    }

    private func syncGuide() {
        guard let guide else { return }
        if let shown = app.setupFloatingGuide {
            guide.show(guide: shown) { app.dismissFloatingGuide() }
        } else {
            guide.hide()
        }
    }
}

/// How far a step has come, as an icon. The words beside it say the same.
struct SetupMarkIcon: View {
    let row: SetupStepRow

    var body: some View {
        Image(systemName: symbol).font(Typo.icon(.xxl))
            .foregroundStyle(row.mark == .done ? Palette.good : Palette.secondary)
            .accessibilityHidden(true)
    }

    private var symbol: String {
        if row.skipped { return "minus.circle" }
        return switch row.mark {
        case .done: "checkmark.circle"
        case .waiting: "clock"
        case .todo: "circle"
        }
    }
}

/// The pages side by side, with what each has come to. The one to do now is in the strong text. Where the names do
/// not fit, the marks stand alone.
struct SetupSteps: View {
    let layout: SetupLayout

    var body: some View {
        ViewThatFits(in: .horizontal) {
            steps(named: true)
            steps(named: false)
        }
    }

    private func steps(named: Bool) -> some View {
        HStack(spacing: named ? Gap.l : Gap.m) {
            ForEach(Array(layout.counted.enumerated()), id: \.offset) { position, index in
                let row = layout.rows[index]
                let now = index == layout.current
                HStack(spacing: Gap.s) {
                    SetupMarkIcon(row: row)
                    if named {
                        Text(Self.words(row)).font(now ? Typo.captionStrong : Typo.caption)
                            .foregroundStyle(now ? Palette.text : Palette.secondary)
                            .fixedSize()
                    }
                }
                .accessibilityElement(children: .ignore)
                .accessibilityLabel("\(row.title), \(Self.state(row))")
                .testMark("setup-step:\(position + 1)", Self.state(row))
            }
        }
    }

    /// The name, and its state once there is one to tell.
    static func words(_ row: SetupStepRow) -> String {
        row.mark == .todo && !row.skipped ? row.title : "\(row.title), \(state(row))"
    }

    static func state(_ row: SetupStepRow) -> String {
        if row.skipped { return "skipped" }
        return switch row.mark {
        case .todo: "to do"
        case .waiting: "waiting"
        case .done: "done"
        }
    }
}

/// The page of one step: its name, why it is asked for or the short guide, and its buttons. The account's page holds
/// the sign-in form, and Return belongs to it there.
struct SetupStepView: View {
    let row: SetupStepRow
    let number: Int
    let progress: String
    var server: ServerModel?
    var press: (SetupButton) -> Void
    var skip: () -> Void

    var body: some View {
        VStack(spacing: Gap.l) {
            VStack(spacing: Gap.sm) {
                Text(progress).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                Text(row.title).font(Typo.display).foregroundStyle(Palette.text)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityAddTraits(.isHeader)
                if row.guide == nil {
                    HStack(spacing: Gap.s) {
                        if row.spinning { Spinner().scaleEffect(0.4).frame(width: 20, height: 20) }
                        Text(row.text).font(Typo.lead).foregroundStyle(Palette.secondary)
                            .multilineTextAlignment(.center)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .frame(maxWidth: Metrics.readable)
                }
            }
            if row.form, let server {
                AccountSection(server: server).frame(maxWidth: Metrics.readable)
            }
            if let guide = row.guide {
                VStack(alignment: .leading, spacing: Gap.s) {
                    ForEach(Array(SetupText.numbered(guide).enumerated()), id: \.offset) { _, line in
                        Text(line).font(Typo.lead).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(Gap.l)
                .tile()
            }
            if let note = row.note {
                // A failed press changed nothing on the Mac: a quiet line, no warning look.
                Text(note).font(Typo.body).foregroundStyle(Palette.text)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: Metrics.readable)
            }
            HStack(spacing: Gap.sm) {
                Button(SetupText.skip, action: skip)
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .accessibilityLabel("\(SetupText.skip): \(row.title)")
                    .recordFrame("setup-skip:\(number)")
                if let again = row.again {
                    Button(SetupText.openAgain) { press(again) }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .keyboardShortcut(.defaultAction)
                        .accessibilityLabel("\(SetupText.openAgain): \(row.title)")
                        .recordFrame("setup-again:\(number)")
                }
                if let button = row.button {
                    Button(button.title) { press(button) }
                        .buttonStyle(PillButtonStyle(prominent: row.primary))
                        .keyboardShortcut(row.primary ? .defaultAction : nil)
                        .accessibilityLabel(button.title)
                        .recordFrame("setup-button:\(number)")
                }
            }
        }
    }
}
