import SwiftUI
import PreenKit

extension View {
    /// Makes Return do `action` while the view is on screen, with no visible
    /// control. A confirmation uses it so that Return and Escape both mean
    /// Cancel: the button that removes things has no key of its own.
    func returnKeyDoes(_ action: @escaping () -> Void) -> some View {
        background {
            Button("", action: action)
                .keyboardShortcut(.defaultAction)
                .frame(width: 0, height: 0).opacity(0)
                .accessibilityHidden(true)
        }
    }
}

// MARK: One question about an item that asks first

/// The question about one never-auto item of the Overview's selection: the
/// same card the module screens use, over the Overview's model.
struct OverviewQuestion: View {
    let model: OverviewModel
    let confirmation: Confirmation

    private var toTrash: Bool {
        guard let item = model.items.first(where: { $0.id == confirmation.itemID }) else { return true }
        return item.risk != "safe" || item.remove == "trash"
    }

    var body: some View {
        QuestionCard(
            confirmation: confirmation,
            title: ConfirmationText.title(dryRun: model.dryRun, remove: confirmation.remove, toTrash: toTrash),
            detail: ConfirmationText.detail(dryRun: model.dryRun, remove: confirmation.remove, toTrash: toTrash,
                                            hasCommand: confirmation.commandLine != nil, viaFinder: confirmation.viaFinder),
            canYes: model.canAnswerYes,
            cancelAll: { model.cancelConfirmations() },
            answer: { yes in Task { await model.answerConfirmation(itemID: confirmation.itemID, yes: yes) } },
            arm: { model.refreshArming() })
    }
}

// MARK: The one confirmation

/// The one confirmation of a real Overview run: what happens to the storage
/// items, each startup item by name and program, and what the plan left out.
/// Cancel is the default and the Escape action; the confirm button has no key
/// and works a moment after the dialog shows.
struct OverviewConfirmDialog: View {
    let model: OverviewModel
    let confirmation: OverviewConfirmation

    /// The lines of `OverviewText.confirmLines`, split into the part about
    /// storage, the lead-in of the startup items, one line for each item, and the rest.
    private var parts: (storage: [String], lead: String?, rows: [String], rest: [String]) {
        let lines = confirmation.lines
        var i = 0
        var storage: [String] = []
        if let p = confirmation.storage {
            let n = min(lines.count, 1 + p.kindLines.count)
            storage = Array(lines[0..<n]); i = n
        }
        var lead: String?
        var rows: [String] = []
        let want = confirmation.startup.count
        if want > 0, i + 1 + want <= lines.count {
            lead = lines[i]
            rows = Array(lines[(i + 1)..<(i + 1 + want)])
            i += 1 + want
        }
        return (storage, lead, rows, Array(lines[i...]))
    }

    var body: some View {
        let p = parts
        let cancel = { model.backFromConfirm() }
        DialogOverlay(width: 580) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(confirmation.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                if let first = p.storage.first {
                    Text(first).font(Typo.figure).foregroundStyle(Palette.text)
                    ForEach(Array(p.storage.dropFirst().enumerated()), id: \.offset) { _, l in
                        line(l)
                    }
                }
                if let lead = p.lead {
                    VStack(alignment: .leading, spacing: Gap.s) {
                        line(lead, color: Palette.text)
                        rowList(p.rows)
                    }
                }
                ForEach(Array(p.rest.enumerated()), id: \.offset) { _, l in line(l) }
                if !confirmation.rejectionLines.isEmpty { rejected }
                HStack(spacing: Gap.s) {
                    Button("Cancel", action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .recordFrame("confirm-cancel")
                    Spacer()
                    Button { Task { await model.confirmPlan() } } label: { Text(confirmation.buttonLabel) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirmPlan)
                        .accessibilityLabel(confirmation.buttonLabel)
                        .recordFrame("confirm-go")
                }
                .returnKeyDoes(cancel)
            }
        }
        .task {
            // The button works once the question has been on screen for a moment.
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }

    private func line(_ text: String, color: Color = Palette.secondary) -> some View {
        Text(text).font(Typo.body).foregroundStyle(color).fixedSize(horizontal: false, vertical: true)
    }

    /// Each startup item on its own line, in the face of a path.
    @ViewBuilder private func rowList(_ rows: [String]) -> some View {
        let list = VStack(alignment: .leading, spacing: Gap.xs) {
            ForEach(Array(rows.enumerated()), id: \.offset) { _, r in
                HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
                    Image(systemName: "power").font(Typo.icon(.s, .semibold)).foregroundStyle(Palette.lilac)
                        .accessibilityHidden(true)
                    Text(r).font(Typo.path).foregroundStyle(Palette.text).textSelection(.enabled)
                        .lineLimit(2).truncationMode(.middle)
                }
            }
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
        if rows.count > 6 {
            Scroller { list }.frame(height: 150)
        } else {
            list
        }
    }

    private var rejected: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text("Left out of this clean (\(confirmation.rejectionLines.count))")
                .font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            ForEach(Array(confirmation.rejectionLines.enumerated()), id: \.offset) { _, l in
                ReasonLine(text: l, tier: .caution)
            }
        }
        .accessibilityElement(children: .contain)
    }
}
