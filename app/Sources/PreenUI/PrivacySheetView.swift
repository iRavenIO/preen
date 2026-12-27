import SwiftUI
import PreenKit

/// The confirmation of a real clean of traces, built from the engine's plan: what moves, every sentence the plan
/// states about it, the browsers that are quit and opened again, and where it all goes.
struct PrivacySheetView: View {
    let model: ModuleModel
    let preview: PrivacyPreview

    var body: some View {
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(preview.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(preview.rows.prefix(Metrics.maxListedOutcomes)) { r in
                        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                            Text(r.name).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                                .lineLimit(1).truncationMode(.middle)
                            Spacer(minLength: Gap.s)
                            Text(preview.plugIns ? Format.size(r.bytes) : "\(PrivacyText.files(r.files)), \(Format.size(r.bytes))").font(Typo.caption)
                                .foregroundStyle(Palette.secondary).monospacedDigit().fixedSize()
                        }
                    }
                    if preview.rows.count > Metrics.maxListedOutcomes {
                        Text("and \(preview.rows.count - Metrics.maxListedOutcomes) more").font(Typo.caption)
                            .foregroundStyle(Palette.secondary)
                    }
                }
                ForEach(preview.notes) { n in
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        line(n.text, Palette.text)
                        Text("For \(OwnerQuitText.joined(n.names)).").font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityElement(children: .combine)
                }
                ForEach(preview.ownerLines, id: \.self) { line($0, Palette.secondary) }
                // A note that already says the Trash keeps it is not said twice.
                if preview.trashLine != PrivacyText.goesToTrash || !preview.notes.contains(where: { $0.text.contains("The Trash keeps") }) {
                    line(preview.trashLine, Palette.secondary)
                }
                ForEach(Array(preview.left.enumerated()), id: \.offset) { _, l in line("Left alone. \(l)", Palette.secondary) }
                DialogButtons {
                    // Back is the cancel key. There is no default key: Return answers nothing here.
                    Button("Back") { model.backFromPlan() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("privacy-back")
                } main: {
                    Button { Task { await model.confirmPlan() } } label: { Text(PrivacyPreview.button) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirmPlan)
                        .accessibilityLabel(PrivacyPreview.button)
                        .accessibilityHint(model.canConfirmPlan ? "" : "Available in a moment")
                        .recordFrame("privacy-confirm")
                }
            }
        }
        .task {
            // The button works once the sheet has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }

    private func line(_ text: String, _ color: Color) -> some View {
        Text(text).font(Typo.body).foregroundStyle(color).fixedSize(horizontal: false, vertical: true)
    }
}
