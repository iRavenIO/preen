import SwiftUI
import PreenKit

/// What an uninstall run shows while it quits apps: a line for each step, and
/// the question about an app that stayed open.
struct UninstallRunView: View {
    let model: ModuleModel
    var body: some View {
        let run = model.uninstallRun
        if !run.isEmpty {
            VStack(alignment: .leading, spacing: Gap.s) {
                ForEach(Array(run.steps.enumerated()), id: \.offset) { _, line in
                    HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                        Image(systemName: Self.symbol(line.tier)).font(Typo.icon(.m)).foregroundStyle(Self.tint(line.tier)).accessibilityHidden(true)
                        Text(line.text).font(Typo.body).foregroundStyle(Palette.text)
                    }
                }
                ForEach(run.asking) { a in
                    HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                        Image(systemName: "hourglass").font(Typo.icon(.m)).foregroundStyle(Palette.secondary).accessibilityHidden(true)
                        Text(a.text).font(Typo.body).foregroundStyle(Palette.text)
                    }
                }
                if let n = run.notice { Banner(kind: .info, text: n) }
                if let card = run.card { StillOpenCard(model: model, card: card, answering: run.answering) }
            }
            .frame(maxWidth: 560, alignment: .leading)
            .testMark("uninstall-run", "shown")
        }
    }
}

extension UninstallRunView {
    /// A green check only for a step that went well; a note or a warning has its own sign.
    static func symbol(_ t: LineTier) -> String {
        switch t { case .good: "checkmark.circle"; case .note: "info.circle"; case .warn: "exclamationmark.triangle" }
    }
    static func tint(_ t: LineTier) -> Color {
        switch t { case .good: Palette.good; case .note: Palette.secondary; case .warn: Palette.warn }
    }
}

/// The app that stayed open: what to do next, and the time left. The three
/// buttons answer this one question; Force Quit has its own confirmation.
struct StillOpenCard: View {
    let model: ModuleModel
    let card: PendingQuitCard
    let answering: QuitAnswer?
    @Environment(\.renderNow) private var renderNow
    @Environment(\.attention) private var attention

    var body: some View {
        let busy = answering != nil
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .center, spacing: Gap.m) {
                Image(systemName: "info.circle").font(Typo.icon(.xl)).foregroundStyle(Palette.secondary).accessibilityHidden(true)
                Text(UninstallText.stillOpenTitle(card.name)).font(Typo.heading).foregroundStyle(Palette.text)
            }
            Text(UninstallText.stillOpenBody(card.name)).font(Typo.body).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if !card.running.isEmpty {
                Text(UninstallText.stillRunning(card.running)).font(Typo.caption).foregroundStyle(Palette.tertiary)
            }
            TimelineView(.periodic(from: .now, by: 1)) { ctx in
                let left = card.secondsLeft(now: renderNow ?? ctx.date)
                Text(left > 0 ? UninstallText.timeLeft(left, name: card.name) : UninstallText.timeUp(name: card.name))
                    .font(Typo.caption).foregroundStyle(Palette.secondary).monospacedDigit()
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: Gap.s) {
                if card.tryAgainLeft {
                    Button(UninstallText.tryAgain) { Task { await model.answerQuit(.tryAgain) } }
                        .buttonStyle(PillButtonStyle()).disabled(busy)
                        .recordFrame("quit-try-again")
                }
                if card.forceOK {
                    Button(UninstallText.forceQuit) { model.askToForceQuit() }
                        .buttonStyle(PillButtonStyle(prominent: false)).disabled(busy)
                        .recordFrame("quit-force")
                        .accessibilityLabel("Force Quit \(card.name.shownName)")
                }
                Button(UninstallText.skip(card.name.shownName)) { Task { await model.answerQuit(.skip) } }
                    .buttonStyle(PillButtonStyle(prominent: false)).disabled(busy)
                    .recordFrame("quit-skip")
            }
            .padding(.top, Gap.xs)
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        .accessibilityElement(children: .contain)
        // One bounce of the Dock icon for each question, when Preen is not in front.
        .task(id: card.pending) { attention.askIfInBackground() }
    }
}

/// The confirmation of Force Quit, apart from every other. Cancel is the
/// default and the Escape action; Return does not force. The Force Quit button
/// works only after the dialog has been on screen for a moment, and only for
/// the question it was opened for.
struct ForceQuitDialog: View {
    let model: ModuleModel
    let dialog: ForceDialog

    var body: some View {
        DialogOverlay(width: 520) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(UninstallText.forceTitle(dialog.name.shownName)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                Text(UninstallText.forceDetail(dialog.name.shownName)).font(Typo.body).foregroundStyle(Palette.warn)
                    .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    Button("Cancel") { model.cancelForceQuit() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus().recordFrame("force-cancel")
                } main: {
                    Button { Task { await model.confirmForceQuit() } } label: { Text(UninstallText.forceButton) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirmForceQuit)
                        .recordFrame("force-confirm")
                        .accessibilityLabel("Force Quit \(dialog.name.shownName)")
                        .accessibilityHint(model.canConfirmForceQuit ? "" : "Available in a moment")
                }
                // Return answers Cancel, never Force Quit.
                Button("") { model.cancelForceQuit() }.keyboardShortcut(.defaultAction)
                    .frame(width: 0, height: 0).opacity(0).accessibilityHidden(true)
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshForceArming()
        }
    }
}
