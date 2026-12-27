import SwiftUI
import PreenKit

/// The question before nodes of Folder sizes go to the Trash, the same card as the one of the other Files lists:
/// title, rows that scroll, notes, Cancel and the move. A folder and anything of a cloud has a box of its own.
/// Escape cancels; Return does nothing; the button works a moment after the card appears.
struct FilesSizesConfirmView: View {
    let model: FilesModel
    let question: SizeQuestion

    /// The height the rows take before they scroll.
    static let rowsHeight: CGFloat = 250

    var body: some View {
        DialogOverlay(width: 620, edgeMargin: Gap.s) { card }
            .task(id: question.askedAt) {
                try? await Task.sleep(for: .milliseconds(Int(FilesModel.armAfter * 1000) + 20))
                model.refreshArming()
            }
    }

    private var card: some View {
        ViewThatFits(in: .vertical) {
            VStack(alignment: .leading, spacing: Gap.sm) {
                title
                middle
                buttons
            }
            VStack(alignment: .leading, spacing: Gap.sm) {
                title
                Scroller { middle }
                buttons
            }
        }
    }

    private var title: some View {
        Text(SizeRemoveText.title(question)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityAddTraits(.isHeader).recordFrame("files-size-question-title")
    }

    private var middle: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            if question.asked {
                Banner(kind: .note, text: SizeRemoveText.askedAgain)
            }
            if question.rows.count > 3 {
                Scroller { rows }.frame(height: Self.rowsHeight)
            } else {
                rows
            }
            if !question.refused.isEmpty {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text("Left alone (\(question.refused.count))").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
                    ForEach(question.refused, id: \.self) { line in
                        Text(verbatim: line).font(Typo.small).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
                .recordFrame("files-size-question-refused")
            }
            Text(question.secondAsk ? SizeRemoveText.again : SizeRemoveText.space).font(Typo.small)
                .foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }

    private var rows: some View {
        VStack(spacing: Gap.xs) {
            ForEach(question.rows) { row in
                HStack(alignment: .top, spacing: Gap.s) {
                    if row.needsBox {
                        Toggle(isOn: Binding(get: { question.checked.contains(row.id) },
                                             set: { model.checkSize(row.id, $0) })) { words(row) }
                            .toggleStyle(TickToggleStyle())
                    } else {
                        words(row)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, Gap.sm).padding(.vertical, Gap.s)
                .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
                .recordFrame("files-size-question-row:\(row.id)")
            }
        }
    }

    private func words(_ row: SizeQuestionRow) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(verbatim: row.name).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                .lineLimit(1).truncationMode(.middle)
            Text(verbatim: row.path).font(Typo.small).foregroundStyle(Palette.tertiary)
                .lineLimit(1).truncationMode(.middle)
            Text(verbatim: row.detail).font(Typo.small).foregroundStyle(Palette.secondary)
                .fixedSize(horizontal: false, vertical: true)
            if !row.cloud.isEmpty {
                Text(verbatim: row.cloud).font(Typo.small).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var buttons: some View {
        let title = SizeRemoveText.confirmButton(question)
        return VStack(alignment: .leading, spacing: Gap.sm) {
        // A button that is off says what turns it on.
        if !question.rows.isEmpty, !question.canMove {
            ReasonLine(text: SizeRemoveText.tickEach, tier: .note)
                .testMark("files-size-question-tick-each", SizeRemoveText.tickEach)
        }
        DialogButtons {
            Button(SizeRemoveText.cancel) { model.cancelSizeQuestion() }
                .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                .dialogFirstFocus()
                .recordFrame("files-size-question-cancel")
        } main: {
            Button { Task { await model.moveSizes() } } label: { Text(title) }
                .buttonStyle(PillButtonStyle())
                .disabled(!question.canMove || !model.sizeArmed)
                .accessibilityLabel(title)
                .recordFrame("files-size-move-yes")
        }
        }
    }
}
