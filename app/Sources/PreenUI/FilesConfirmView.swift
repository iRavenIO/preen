import SwiftUI
import PreenKit

/// The one confirmation of a Large Files clean. It is made from the engine's
/// plan, never from the ticks alone: it shows what the plan accepted, what it
/// refused and why, and each item that asks first with a switch that starts
/// off. A plan that needs the person's count waits for it. Escape
/// cancels; Return does nothing; the button works a moment after
/// the card appears.
struct FilesConfirmView: View {
    let model: FilesModel
    let plan: FilesConfirmation

    /// How many named items show at once; the list scrolls beyond that.
    static let visibleRows = 6
    /// The same, when the card also holds items that ask first or items that were refused.
    static let visibleRowsWithMore = 4
    static let rowHeight: CGFloat = 46
    static let rowGap: CGFloat = Gap.xs

    private var shownRows: Int { plan.asks.isEmpty && plan.refused.isEmpty ? Self.visibleRows : Self.visibleRowsWithMore }

    var body: some View {
        DialogOverlay(width: 620, edgeMargin: Gap.s) { card }
            .task {
                // The button works once the card has been on screen for a moment.
                try? await Task.sleep(for: .milliseconds(Int(FilesModel.armAfter * 1000) + 20))
                model.refreshArming()
            }
            .task(id: plan.askOn) {
                try? await Task.sleep(for: .milliseconds(Int(FilesModel.armAfter * 1000) + 20))
                model.refreshArming()
            }
    }

    /// The card is as tall as its content. When the window is too short for that, the middle of
    /// the card scrolls and the title, the count and the buttons stay in view.
    private var card: some View {
        ViewThatFits(in: .vertical) {
            VStack(alignment: .leading, spacing: Gap.sm) {
                top
                middle
                bottom
            }
            VStack(alignment: .leading, spacing: Gap.sm) {
                top
                Scroller { middle.frame(maxWidth: .infinity, alignment: .leading) }
                bottom
            }
        }
    }

    private var top: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            Text(plan.title).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
            if plan.dryRun {
                Banner(kind: .info, text: "Dry run: nothing will be moved. This shows what a real clean would do.")
            }
            if plan.canRunAtAll { totals } else {
                Text("Nothing can be moved with these choices.").font(Typo.lead).foregroundStyle(Palette.secondary)
            }
        }
    }

    private var middle: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            if let similar = plan.similar, plan.canRunAtAll {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(similar.lines, id: \.self) { line in
                        Text(line).font(Typo.small).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                    }
                }
                .recordFrame("files-confirm-similar")
            }
            if plan.canRunAtAll { itemList }
            // The engine's own notes, as it sent them.
            VStack(alignment: .leading, spacing: Gap.xs) {
                if !plan.summary.spaceNote.isEmpty {
                    Text(plan.summary.spaceNote).font(Typo.small).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .recordFrame("files-confirm-space-note")
                }
                if !plan.summary.openNote.isEmpty {
                    Text(plan.summary.openNote).font(Typo.small).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            if !plan.asks.isEmpty {
                AskSwitchList(items: plan.asks.map(\.confirmation), isOn: { model.isAskOn($0) },
                              goes: { c in plan.asks.first { $0.id == c.itemID }?.goes ?? "" },
                              set: { id, on in Task { await model.setAsk(id, on: on) } })
            }
            if !plan.refused.isEmpty { refused }
        }
    }

    private var bottom: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            if plan.summary.countRequired { countField }
            buttons
        }
    }

    /// Every item the plan accepted, in the order of the plan: what it is, where it is, how big it is,
    /// what it frees and when it was last opened. This is the list of what goes to the Trash, whatever
    /// the list behind the card shows.
    private var itemList: some View {
        let items = model.confirmedItems
        let hidden = FilesText.hiddenLine(items: items.count, hidden: model.confirmedHiddenCount)
        return VStack(alignment: .leading, spacing: Gap.s) {
            if let hidden {
                Text(hidden).font(Typo.captionStrong).foregroundStyle(Palette.warn)
                    .fixedSize(horizontal: false, vertical: true)
                    .recordFrame("files-confirm-hidden")
            }
            let rows = VStack(spacing: Self.rowGap) {
                ForEach(items, id: \.id) { FilesConfirmRow(item: $0, home: model.home) }
            }
            if items.count > shownRows {
                Scroller { rows }
                    .frame(height: CGFloat(shownRows) * Self.rowHeight + CGFloat(shownRows - 1) * Self.rowGap)
                Text(FilesText.scrollLine(shown: shownRows, total: items.count)).font(Typo.small).foregroundStyle(Palette.tertiary)
                    .recordFrame("files-confirm-scroll-line")
            } else { rows }
        }
        .recordFrame("files-confirm-items")
    }

    private var totals: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(FilesText.onDiskLine(items: plan.summary.items, files: plan.summary.files, onDisk: plan.summary.onDisk))
                .font(Typo.figure).foregroundStyle(Palette.text)
                .recordFrame("files-confirm-totals")
            Text(FilesText.freesLine(frees: plan.summary.frees, atLeast: plan.summary.freesAtLeast))
                .font(Typo.figure).foregroundStyle(Palette.text)
                .recordFrame("files-confirm-frees")
        }
    }

    private var refused: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text("Left alone (\(plan.refused.count))").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            let rows = VStack(alignment: .leading, spacing: Gap.s) {
                ForEach(plan.refused) { r in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(r.name).font(Typo.bodyMedium).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                        ReasonLine(text: r.text, tier: .caution)
                    }
                }
            }
            if plan.refused.count > 3 { Scroller { rows }.frame(height: 130) } else { rows }
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
        .recordFrame("files-confirm-refused")
    }

    private var countField: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(FilesText.countPrompt(plan.summary.countNeeded)).font(Typo.body).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
            CountField(model: model)
            if model.countEntryIsWrong {
                ReasonLine(text: FilesText.countWrongEntry, tier: .caution)
                    .recordFrame("files-count-wrong")
            }
        }
    }

    private var confirmTitle: String {
        FilesText.trashButton(count: plan.summary.items, bytes: plan.summary.onDisk, dryRun: plan.dryRun)
    }

    private var buttons: some View {
        DialogButtons {
            Button("Cancel") { model.cancelConfirmation() }
                .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                .dialogFirstFocus()
                .recordFrame("files-confirm-cancel")
        } main: {
            Button { Task { await model.confirm() } } label: { Text(confirmTitle) }
                .buttonStyle(PillButtonStyle())
                .disabled(!model.canConfirm)
                .accessibilityLabel(confirmTitle)
                .accessibilityHint(model.canConfirm ? "" : (model.promptIsArmed ? "Type the number of items first" : "Available in a moment"))
                .recordFrame("files-confirm")
        }
    }
}

/// The field where the person types the number of items. It holds digits only.
struct CountField: View {
    let model: FilesModel
    @Environment(\.staticRender) private var staticRender
    @FocusState private var focused: Bool

    private var text: Binding<String> {
        Binding(get: { model.typedCount }, set: { model.setTypedCount($0) })
    }

    var body: some View {
        HStack {
            if staticRender {
                Text(model.typedCount.isEmpty ? FilesText.countFieldHint : model.typedCount).font(Typo.body)
                    .foregroundStyle(model.typedCount.isEmpty ? Palette.tertiary : Palette.text)
                    .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                TextField("", text: text).textFieldStyle(.plain).fieldHint(FilesText.countFieldHint, shown: text.wrappedValue.isEmpty)
                    .font(Typo.body).foregroundStyle(Palette.text)
                    .focused($focused)
                    .accessibilityLabel("Number of items")
            }
        }
        .padding(.horizontal, Gap.sm).padding(.vertical, Gap.tight)
        .frame(maxWidth: 220)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.field))
        .overlay(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
            .strokeBorder(focused ? Palette.focus : Palette.fieldBorder, lineWidth: focused ? 2 : 1))
        .contentShape(Rectangle())
        .onTapGesture { focused = true }
        .recordFrame("files-count-field")
    }
}

/// One accepted item of the confirmation: its name and size, where it is (the home as `~`), and
/// what removing it frees and when it was last opened. One line each, so the list keeps a fixed row height.
struct FilesConfirmRow: View {
    let item: ItemBody
    let home: String
    @Environment(\.renderNow) private var renderNow

    var body: some View {
        let now = renderNow ?? Date()
        let facts = "\(FilesText.lastOpened(item, now: now)), \(FilesText.frees(item))"
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: Gap.m) {
                Text(DisplayText.safe(item.displayName)).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle)
                if let source = FilesText.sourceLine(item) {
                    Text(source).font(Typo.small).foregroundStyle(Palette.secondary).lineLimit(1)
                        .recordFrame("files-confirm-source:\(item.id)")
                }
                Spacer(minLength: Gap.s)
                Text(SizeText.format(item.sizeOnDisk)).font(Typo.rowFigure).foregroundStyle(Palette.text).monospacedDigit()
            }
            HStack(spacing: Gap.m) {
                Text(FilesText.homePath(item.path, home: home, limit: 64)).font(Typo.small).foregroundStyle(Palette.tertiary)
                    .lineLimit(1).truncationMode(.middle)
                Spacer(minLength: Gap.s)
                Text(facts).font(Typo.small).foregroundStyle(Palette.secondary).lineLimit(1).fixedSize()
            }
        }
        .padding(.horizontal, Gap.sm)
        .frame(height: FilesConfirmView.rowHeight)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
        .accessibilityElement(children: .combine)
        .recordFrame("files-confirm-row:\(item.id)")
    }
}
