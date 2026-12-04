import AppKit
import SwiftUI
import PreenKit

/// The first-run setup: a welcome line and the two things macOS makes a person switch on by hand. One step is
/// current and has the one primary button; a done step folds into one line; a later step waits, dimmed. Nothing
/// here registers anything by itself: the helper's Install button is the one in Settings, by the same call.
struct SetupView: View {
    let app: AppModel
    /// Shows the floating guide. A picture or a test passes nothing.
    var guide: SetupGuidePanelController? = .shared

    var body: some View {
        let layout = app.setupLayout
        Scroller(centered: true) {
            VStack(spacing: Gap.l) {
                BrandMark(side: 80, breathes: false).padding(.top, Gap.m)
                VStack(spacing: Gap.xs) {
                    Text(SetupText.title).font(Typo.display).foregroundStyle(Palette.text)
                    Text(layout.progress).font(Typo.captionStrong).textCase(.uppercase).tracking(0.5)
                        .foregroundStyle(Palette.lilac)
                        .accessibilityLabel(layout.progress)
                }
                Text(layout.bothDone ? SetupText.welcomeDone : SetupText.welcome).font(Typo.lead).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: Metrics.readable)
                VStack(spacing: Gap.m) {
                    ForEach(Array(layout.rows.enumerated()), id: \.offset) { index, row in
                        SetupStepView(row: row, number: index + 1,
                                      press: { press($0) }, skip: { app.skipHelperStep() })
                    }
                }
                .frame(maxWidth: 620)
                startButtons(layout)
            }
            .padding(Gap.xl)
            .frame(maxWidth: .infinity)
        }
        .onAppear {
            // Opened by the installer, Preen comes to the front, not behind the Installer.
            NSApp.activate(ignoringOtherApps: true)
            app.startSetupWatch()
            syncGuide()
        }
        .onDisappear {
            app.stopSetupWatch()
            guide?.hide()
        }
        .onChange(of: app.setupFloatingStep) { syncGuide() }
    }

    /// When every step is done or skipped the one primary button starts the first scan, with a quiet Not now beside it.
    /// Until then Start Using Preen is quiet: the current step has the primary button.
    @ViewBuilder private func startButtons(_ layout: SetupLayout) -> some View {
        if layout.allPassed {
            HStack(spacing: Gap.m) {
                Button(SetupText.notNow) { app.closeSetup() }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .accessibilityLabel(SetupText.notNow)
                    .recordFrame("setup-not-now")
                Button { Task { await app.startFirstScan() } } label: { Text(SetupText.startFirstScan).frame(minWidth: 180) }
                    .buttonStyle(PillButtonStyle())
                    .keyboardShortcut(.defaultAction)
                    .accessibilityLabel(SetupText.startFirstScan)
                    .recordFrame("setup-first-scan")
            }
        } else {
            Button { app.closeSetup() } label: { Text(SetupText.start).frame(minWidth: 180) }
                .buttonStyle(PillButtonStyle(prominent: false))
                .accessibilityLabel(SetupText.start)
                .recordFrame("setup-start")
        }
    }

    private func press(_ button: SetupButton) {
        app.setupButtonPressed(button)
        switch button {
        case .openSystemSettings: FirstLaunchView.openSettings()
        // The same call as Settings: the model checks the place and the signature, then registers.
        case .installHelper: Task { await app.helper?.installHelper() }
        case .reinstallHelper: Task { await app.helper?.reinstallHelper() }
        case .openLoginItems: LoginItemsSettings.openPage()
        }
    }

    private func syncGuide() {
        guard let guide else { return }
        if let step = app.setupFloatingStep {
            guide.show(step: step) { app.dismissFloatingGuide() }
        } else {
            guide.hide()
        }
    }
}

/// One step: folded to a line when done, open when current, dimmed when it has to wait.
struct SetupStepView: View {
    let row: SetupStepRow
    let number: Int
    var press: (SetupButton) -> Void
    var skip: () -> Void

    var body: some View {
        Group {
            if row.phase == .collapsed { folded } else { open }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, row.phase == .collapsed ? Gap.sm : Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
        .opacity(row.phase == .later ? 0.55 : (row.skipped ? 0.8 : 1))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(row.title), \(label)")
    }

    /// A done step: its green mark and one line.
    private var folded: some View {
        HStack(spacing: Gap.m) {
            mark.frame(width: 28, height: 28)
            Text(row.text).font(Typo.bodyMedium).foregroundStyle(row.skipped ? Palette.secondary : Palette.text)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
    }

    private var open: some View {
        HStack(alignment: .top, spacing: Gap.m) {
            mark.frame(width: 28, height: 28)
            VStack(alignment: .leading, spacing: Gap.s) {
                Text(row.title).font(Typo.heading).foregroundStyle(Palette.text)
                if let guide = row.guide {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        ForEach(Array(SetupText.numbered(guide).enumerated()), id: \.offset) { _, line in
                            Text(line).font(Typo.body).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                } else {
                    Text(row.text).font(Typo.body).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                if let note = row.note {
                    // A failed install changed nothing on the Mac: a quiet line, no warning look.
                    Text(note).font(Typo.caption).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                }
                if let button = row.button {
                    Button(button.title) { press(button) }
                        .buttonStyle(PillButtonStyle(prominent: row.primary))
                        .accessibilityLabel(button.title)
                        .recordFrame("setup-button:\(number)")
                }
                if let again = row.again {
                    Button(SetupText.openAgain) { press(again) }
                        .buttonStyle(.plain)
                        .font(Typo.caption).foregroundStyle(Palette.lilac)
                        .accessibilityLabel("\(SetupText.openAgain): \(row.title)")
                        .recordFrame("setup-again:\(number)")
                }
                if row.canSkip {
                    Button(SetupText.skip, action: skip)
                        .buttonStyle(.plain)
                        .font(Typo.caption).foregroundStyle(Palette.tertiary)
                        .accessibilityLabel("\(SetupText.skip): \(row.title)")
                        .recordFrame("setup-skip:\(number)")
                }
            }
            Spacer(minLength: 0)
        }
    }

    private var label: String {
        switch row.mark {
        case .todo: row.skipped ? "skipped" : "to do"
        case .waiting: "waiting"
        case .done: "done"
        }
    }

    @ViewBuilder private var mark: some View {
        if row.spinning {
            ProgressView().controlSize(.small).accessibilityHidden(true)
        } else {
            markImage
        }
    }

    @ViewBuilder private var markImage: some View {
        switch row.mark {
        case .done:
            Image(systemName: "checkmark.circle.fill").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.good)
        case .waiting:
            Image(systemName: "clock.fill").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.secondary)
        case .todo:
            Image(systemName: "circle").font(Typo.icon(.xxl, .regular)).foregroundStyle(Palette.tertiary)
        }
    }
}
