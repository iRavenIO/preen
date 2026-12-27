import SwiftUI
import PreenKit

/// The confirmation of a real permanent run of a module that lists paths. It is
/// built from the engine's plan: what is deleted for good, what still goes to
/// the Trash, what was left out and why. Its button is armed after the usual
/// delay and is never the default button, so Return cannot answer it.
struct PermanentSheetView: View {
    let model: ModuleModel
    let preview: PermanentPreview

    var body: some View {
        DialogOverlay(width: 640) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(preview.title).font(Typo.dialogTitle)
                    .foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                if !preview.warning.isEmpty {
                    Label(preview.warning, systemImage: "exclamationmark.triangle")
                        .font(Typo.heading).foregroundStyle(Palette.warn).fixedSize(horizontal: false, vertical: true)
                }
                ForEach(preview.lines, id: \.self) { line in
                    let lost = preview.lostLines.contains(line)
                    Text(line).font(lost ? Typo.bodyMedium : Typo.body).fontWeight(lost ? .semibold : nil)
                        .foregroundStyle(lost ? Palette.text : Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
                Scroller {
                    RowStack {
                        ForEach(Array(preview.rows.prefix(Metrics.maxListedOutcomes))) { PermanentRowLine(row: $0) }
                        if preview.rows.count > Metrics.maxListedOutcomes {
                            Text("and \(preview.rows.count - Metrics.maxListedOutcomes) more").font(Typo.caption)
                                .foregroundStyle(Palette.secondary)
                        }
                    }
                }
                .frame(maxHeight: 260)
                if !preview.left.isEmpty {
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        Text("Left alone (\(preview.left.count))").font(Typo.rowTitle)
                            .foregroundStyle(Palette.text)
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
                        .recordFrame("permanent-back")
                } main: {
                    Button { Task { await model.confirmPlan() } } label: { Text(preview.buttonLabel) }
                        .buttonStyle(WarningButtonStyle())
                        .disabled(!model.canConfirmPlan)
                        .accessibilityLabel(preview.buttonLabel)
                        .accessibilityHint(model.canConfirmPlan ? "" : "Available in a moment")
                        .recordFrame("permanent-confirm")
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

/// One item of the plan, with what happens to it.
struct PermanentRowLine: View {
    let row: PermanentRow
    private var word: String {
        switch row.kind {
        case .forGood: "Deleted permanently"
        case .trash: "Goes to the Trash"
        case .deleted: "Deleted in every clean"
        case .emptied: "Emptied with the Trash"
        case .command: "Removed by its tool"
        }
    }
    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 1) {
                Text(row.name.shownName).font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1)
                Text(row.path.shownPath).font(Typo.path).textSelection(.enabled).foregroundStyle(Palette.tertiary).lineLimit(1).truncationMode(.middle)
            }
            Spacer(minLength: Gap.s)
            Text(word).font(Typo.small).foregroundStyle(row.kind == .forGood ? Palette.warn : Palette.secondary)
            Text(Format.size(row.bytes)).font(Typo.buttonSmall).foregroundStyle(Palette.text).monospacedDigit()
        }
    }
}
