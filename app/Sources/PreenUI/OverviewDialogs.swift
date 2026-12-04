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

// MARK: The one confirmation

/// The one confirmation of an Overview run: what happens to the storage
/// items, a switch for each item that asks first, each startup item by name and
/// program, and what the plan left out.
/// Cancel is the default and the Escape action; the confirm button has no key
/// and works a moment after the dialog shows.
struct OverviewConfirmDialog: View {
    let model: OverviewModel
    let confirmation: OverviewConfirmation
    /// Only a picture draws the disclosure open at the start.
    var rootStepsOpen = false

    var body: some View {
        let p = confirmation.parts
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
                // The system part is named apart, with the helper's dry run. Its items are in the count above.
                if let root = confirmation.root {
                    VStack(alignment: .leading, spacing: Gap.s) {
                        Text(root.rootText).font(Typo.body).foregroundStyle(Palette.text)
                            .fixedSize(horizontal: false, vertical: true)
                        RootDisclosure(steps: root.steps, initiallyOpen: rootStepsOpen)
                    }
                }
                if let first = p.threats.first {
                    VStack(alignment: .leading, spacing: Gap.s) {
                        line(first, color: Palette.text)
                        threatList(Array(p.threats.dropFirst()))
                    }
                }
                ForEach(Array(p.rest.enumerated()), id: \.offset) { _, l in line(l) }
                if !confirmation.asks.isEmpty { asks }
                if !confirmation.rejectionLines.isEmpty { rejected }
                HStack(spacing: Gap.s) {
                    Button("Cancel", action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("confirm-cancel")
                    Spacer()
                    Button { Task { await model.confirmPlan() } } label: { Text(confirmation.buttonLabel) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirmPlan)
                        .accessibilityHint(model.canConfirmPlan ? "" : "Available in a moment")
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

    /// The items that ask first, each with its own switch, off at the start. The
    /// line under them has its place even when nothing is left off, so the buttons never move.
    private var asks: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            AskSwitchList(items: confirmation.asks, isOn: { model.isAskOn($0) },
                          goes: { AskText.goes($0, dryRun: confirmation.dry, permanent: false) },
                          set: { model.setAsk($0, on: $1) })
            let off = confirmation.askedOff.count
            Text(off == 1 ? "1 item left off is not cleaned." : "\(off) items left off are not cleaned.")
                .font(Typo.caption).foregroundStyle(Palette.secondary)
                .opacity(off == 0 ? 0 : 1)
                .accessibilityHidden(off == 0)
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

    /// Each threat on its own line, in the face of a path.
    @ViewBuilder private func threatList(_ rows: [String]) -> some View {
        let list = VStack(alignment: .leading, spacing: Gap.xs) {
            ForEach(Array(rows.enumerated()), id: \.offset) { _, r in
                Text(r).font(Typo.path).foregroundStyle(Palette.text).textSelection(.enabled)
                    .lineLimit(2).truncationMode(.middle)
            }
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.row))
        .recordFrame("confirm-threats")
        if rows.count > 6 {
            Scroller { list }.frame(height: 150)
        } else {
            list
        }
    }

    private var rejected: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text("Left alone in this clean (\(confirmation.rejectionLines.count))")
                .font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            ForEach(Array(confirmation.rejectionLines.enumerated()), id: \.offset) { _, l in
                ReasonLine(text: l, tier: .caution)
            }
        }
        .accessibilityElement(children: .contain)
    }
}
