import SwiftUI
import PreenKit

/// Under the row of a system item that was moved: a quiet Restore button, or what came of it.
/// Nothing shows when there is no restore model or the helper is not ready.
struct RestoreRow: View {
    let restores: RootRestoreModel?
    let outcome: ItemOutcome

    var body: some View {
        if let restores {
            if let done = restores.outcome(for: outcome.record), outcome.isSystem {
                switch done {
                case .putBack:
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: Gap.xs) {
                            Image(systemName: "arrow.uturn.backward.circle").font(Typo.icon(.s)).accessibilityHidden(true)
                            Text(done.text)
                        }
                        if let note = restores.notes[outcome.record] {
                            Text(note).font(Typo.small).foregroundStyle(Palette.tertiary).fixedSize(horizontal: false, vertical: true)
                        }
                    }
                    .font(Typo.caption).foregroundStyle(Palette.secondary)
                case .failed(let why):
                    ReasonLine(text: why, tier: .failed)
                }
            } else if restores.canOffer(outcome) {
                HStack(spacing: Gap.s) {
                    Button(SystemText.restoreButton) { Task { await restores.begin(outcome) } }
                        .buttonStyle(ChipButtonStyle())
                        .disabled(!restores.isFree)
                        .accessibilityLabel("Restore \((outcome.path as NSString).lastPathComponent.shownName)")
                        .recordFrame("restore:\(outcome.record)")
                    if restores.working == outcome.record { Spinner().scaleEffect(0.32).frame(width: 18, height: 18) }
                }
            }
        }
    }
}

/// "Put <name> back in <folder>?": Cancel and Restore, with the dry run's steps under "What will happen".
/// A restore that cannot be done says why and has no yes. Restore has no key of its own: Escape and Return both cancel.
struct RestoreQuestionView: View {
    let restores: RootRestoreModel
    let question: RootRestoreModel.Question
    @State private var open: Bool

    init(restores: RootRestoreModel, question: RootRestoreModel.Question, stepsOpen: Bool = false) {
        self.restores = restores; self.question = question; _open = State(initialValue: stepsOpen)
    }

    var body: some View {
        let cancel = { restores.cancel() }
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(question.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                if let why = question.whyNot {
                    ReasonLine(text: why, tier: .caution)
                } else {
                    Text("It goes from your Trash back to where it was.").font(Typo.body).foregroundStyle(Palette.secondary)
                }
                ForEach(question.notes, id: \.self) { n in
                    Text(n).font(Typo.body).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
                if let n = restores.notice {
                    Text(n).font(Typo.body).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
                if !question.steps.isEmpty { steps }
                DialogButtons {
                    Button(question.canRestore ? SystemText.restoreCancel : SystemText.restoreClose, action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("restore-cancel")
                } main: {
                    if question.canRestore {
                        Button { Task { await restores.confirm() } } label: { Text(SystemText.restoreButton) }
                            .buttonStyle(PillButtonStyle())
                            .accessibilityLabel(question.title)
                            .recordFrame("restore-confirm")
                    }
                }
                .returnKeyDoes(cancel)
            }
        }
    }

    private var steps: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Button { open.toggle() } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs)).rotationEffect(.degrees(open ? 90 : 0))
                    Text(SystemText.disclosure)
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(open ? "Open" : "Closed")
            if open {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(Array(question.steps.prefix(12).enumerated()), id: \.offset) { _, s in
                        Text(s).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    if question.steps.count > 12 {
                        Text("and \(question.steps.count - 12) more").font(Typo.caption).foregroundStyle(Palette.secondary)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
