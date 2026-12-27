import SwiftUI
import PreenKit

/// The confirmation of a real clean whose plan holds system items. It is the one
/// confirmation: the person's part and the system part together, with the helper's dry
/// run under "What will happen". Its button is armed after the usual delay and is
/// never the default button, so Return cannot answer it.
struct RootSheetView: View {
    let model: ModuleModel
    let preview: RootPreview
    let stepsOpen: Bool

    init(model: ModuleModel, preview: RootPreview, stepsOpen: Bool = false) {
        self.model = model; self.preview = preview; self.stepsOpen = stepsOpen
    }

    var body: some View {
        DialogOverlay(width: 640) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(preview.title).font(Typo.dialogTitle)
                    .accessibilityAddTraits(.isHeader)
                    .foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                Text(preview.summary).font(Typo.body).foregroundStyle(Palette.secondary)
                ForEach(preview.personLines, id: \.self) { line in
                    Text(line).font(Typo.body).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
                Text(preview.rootText).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("root-part")
                ForEach(preview.notes, id: \.self) { note in
                    Text(note).font(Typo.body).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                }
                RootDisclosure(steps: preview.steps, initiallyOpen: stepsOpen)
                if !preview.left.isEmpty {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        Text("Left alone (\(preview.left.count))").font(Typo.rowTitle).foregroundStyle(Palette.text)
                        ForEach(preview.left.prefix(8)) { StayLine(part: $0) }
                        if preview.left.count > 8 {
                            Text("and \(preview.left.count - 8) more").font(Typo.caption).foregroundStyle(Palette.secondary)
                        }
                    }
                }
                DialogButtons {
                    // Back is the cancel key. There is no default key: Return answers nothing here.
                    Button("Back") { model.backFromPlan() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("root-back")
                } main: {
                    Button { Task { await model.confirmPlan() } } label: { Text(preview.buttonLabel) }
                        .buttonStyle(PillButtonStyle(prominent: true))
                        .disabled(!model.canConfirmPlan)
                        .accessibilityLabel(preview.buttonLabel)
                        .accessibilityHint(model.canConfirmPlan ? "" : "Available in a moment")
                        .recordFrame("root-confirm")
                }
            }
        }
        .task {
            // The button works once the sheet has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}

/// "What will happen": the helper's dry run, one line for each system item. It stays closed until
/// the person opens it. The lines are aligned with the text above them.
struct RootDisclosure: View {
    let steps: [RootStep]
    @State private var open: Bool

    init(steps: [RootStep], initiallyOpen: Bool = false) {
        self.steps = steps; _open = State(initialValue: initiallyOpen)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Button { open.toggle() } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs))
                        .rotationEffect(.degrees(open ? 90 : 0))
                    Text(SystemText.disclosure)
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(open ? "Open" : "Closed")
            .recordFrame("root-steps")
            if open {
                if steps.count > 8 {
                    Scroller { list }.frame(height: 200)
                } else {
                    list
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var list: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            ForEach(Array(steps.prefix(Metrics.maxListedOutcomes))) { step in
                VStack(alignment: .leading, spacing: 1) {
                    Text(step.path.shownPath).font(Typo.path).textSelection(.enabled)
                        .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                    if !step.to.isEmpty {
                        Text("Goes to the Trash: \(step.to.shownPath)").font(Typo.path).textSelection(.enabled)
                            .foregroundStyle(Palette.tertiary).lineLimit(1).truncationMode(.middle)
                    }
                    if !step.note.isEmpty { ReasonLine(text: step.note, tier: .caution) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            if steps.count > Metrics.maxListedOutcomes {
                Text("and \(steps.count - Metrics.maxListedOutcomes) more").font(Typo.caption).foregroundStyle(Palette.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
