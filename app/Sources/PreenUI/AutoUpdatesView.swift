import SwiftUI
import PreenKit

/// The updates that run by themselves, on the page Updates: the switch and its time, the updates that wait for an
/// open app, the apps that are left out, and what was done. Every choice is made by `AutoUpdates`.
struct AutoUpdatesSection: View {
    let auto: AutoUpdates

    var body: some View {
        @Bindable var auto = auto
        VStack(alignment: .leading, spacing: Gap.m) {
            SettingsSection(UpdatesText.byItselfTitle, note: UpdatesText.byItselfDetail) {
                SettingsRow(UpdatesText.byItself, status: status) {
                    SettingsSwitch(UpdatesText.byItself, isOn: Binding(get: { auto.isOn }, set: { auto.set($0) }))
                        .recordFrame("auto-updates-switch")
                }
                if auto.isOn {
                    SettingsRow(UpdatesText.byItselfAt) {
                        SettingsChoice(UpdatesText.byItselfAt, choices: Array(0..<24), chosen: $auto.hour, name: SettingsText.hourName)
                    }
                }
            }
            if !auto.ready.isEmpty {
                SettingsSection(UpdatesText.readyTitleOnPage) {
                    ForEach(auto.ready, id: \.path) { r in
                        SettingsRow(r.name.shownName, detail: "New version \(DisplayText.safe(r.version))") { EmptyView() }
                            .accessibilityElement(children: .combine)
                            .testMark("auto-updates-ready:\(r.path)", r.version)
                    }
                    SettingsRow(auto.note ?? UpdatesText.readyBody(auto.ready.map(\.name))) {
                        Button(UpdatesText.quitAndInstall) { Task { await auto.quitAndInstall() } }
                            .buttonStyle(ChipButtonStyle()).fixedSize()
                            .disabled(auto.working)
                            .recordFrame("auto-updates-install")
                    }
                }
            }
            if !auto.leftOut.isEmpty {
                SettingsSection(UpdatesText.leftOutTitle) {
                    ForEach(auto.leftOut.sorted { $0.value.localizedCaseInsensitiveCompare($1.value) == .orderedAscending }, id: \.key) { path, name in
                        SettingsRow(name.shownName) {
                            Button(UpdatesText.takeIn) { auto.takeIn(path) }
                                .buttonStyle(ChipButtonStyle()).fixedSize()
                                .accessibilityLabel("\(UpdatesText.takeIn) \(name.shownName)")
                                .recordFrame("auto-updates-include:\(path)")
                        }
                    }
                }
            }
            if !auto.history.isEmpty {
                SettingsSection(UpdatesText.historyTitle) {
                    ForEach(Array(auto.history.prefix(10).enumerated()), id: \.offset) { _, e in
                        SettingsRow(e.name.shownName, detail: UpdatesText.entry(e), status: SettingsText.moment(e.date)) { EmptyView() }
                            .accessibilityElement(children: .combine)
                            .testMark("auto-updates-entry:\(e.path)", e.state)
                    }
                }
            }
        }
        .padding(.bottom, Gap.m)
    }

    private var status: String? {
        guard auto.isOn else { return nil }
        if auto.working { return SettingsText.runningNow }
        if let hold = auto.hold { return UpdatesText.holdWords(hold) }
        return auto.scans.lastRuns[.appUpdates].map(SettingsText.lastRun) ?? SettingsText.notRunYet
    }
}

/// The one question before the first run. Return presses nothing; Escape is Cancel.
struct AutoUpdatesDialog: View {
    let auto: AutoUpdates
    /// The yes waits a moment, so that a double click cannot answer the question.
    @State private var armed = false

    var body: some View {
        DialogOverlay(width: 480) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(UpdatesText.askTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .testMark("auto-updates-question", "shown")
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(UpdatesText.askFacts, id: \.self) {
                        Text(verbatim: $0).font(Typo.body).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                DialogButtons {
                    Button(UpdatesText.cancel) { auto.back() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("auto-updates-cancel")
                } main: {
                    Button(UpdatesText.askYes) { Task { await auto.confirm() } }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!armed)
                        .recordFrame("auto-updates-yes")
                }
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000)))
            if !Task.isCancelled { armed = true }
        }
    }
}

/// The line of the menu bar panel about updates that wait for open apps.
struct AutoUpdatesMenuLine: View {
    let auto: AutoUpdates

    var body: some View {
        let words = UpdatesText.readyBody(auto.offered.map(\.name))
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(words).font(Typo.caption).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: Gap.s) {
                Button(UpdatesText.quitAndInstall) { Task { await auto.quitAndInstall() } }
                    .buttonStyle(ChipButtonStyle()).fixedSize().disabled(auto.working)
                    .recordFrame("menu:updates-install")
                Button(UpdatesText.later) { auto.later() }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .recordFrame("menu:updates-later")
            }
        }
        .testMark("menu:updates", words)
    }
}

/// Preen's own update on the page Updates.
struct SelfUpdateSection: View {
    let model: SelfUpdate

    var body: some View {
        SettingsSection(SelfUpdateText.title) {
            SettingsRow(SelfUpdateText.version(model.current), detail: detail) {
                Button(SelfUpdateText.check) { Task { await model.check() } }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .disabled(model.isBusy)
                    .recordFrame("self-update-check")
            }
            .testMark("self-update", detail ?? "")
            if let v = model.offered, model.package != nil, model.phase != .installing {
                SettingsRow(SelfUpdateText.ready(v)) {
                    Button(SelfUpdateText.install) { Task { await model.install() } }
                        .buttonStyle(ChipButtonStyle()).fixedSize()
                        .disabled(model.isBusy)
                        .recordFrame("self-update-install")
                }
            }
        }
        .padding(.bottom, Gap.m)
    }

    private var detail: String? {
        switch model.phase {
        case .idle: model.note
        case .checking: SelfUpdateText.checking
        case .downloading(let done, let total):
            total > 0 ? "Downloading, \(Int(100 * done / total)) %" : "Downloading"
        case .installing: SelfUpdateText.installing
        }
    }
}

/// The line of the menu bar panel about a newer Preen.
struct SelfUpdateMenuLine: View {
    let model: SelfUpdate

    var body: some View {
        let words = SelfUpdateText.readyTitle(model.offered ?? "")
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(words).font(Typo.caption).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: Gap.s) {
                Button(SelfUpdateText.install) { Task { await model.install() } }
                    .buttonStyle(ChipButtonStyle()).fixedSize().disabled(model.isBusy)
                    .recordFrame("menu:self-update-install")
                Button(UpdatesText.later) { model.putOff() }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .recordFrame("menu:self-update-later")
            }
        }
        .testMark("menu:self-update", words)
    }
}
