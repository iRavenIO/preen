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
                VStack(alignment: .leading, spacing: Gap.l) {
                    groups(p.groups.filter { $0.kind != .threats })
                    // The system part is named apart, with the helper's dry run.
                    if let root = confirmation.root {
                        VStack(alignment: .leading, spacing: Gap.s) {
                            Text(root.rootText).font(Typo.body).foregroundStyle(Palette.text)
                                .fixedSize(horizontal: false, vertical: true)
                            RootDisclosure(steps: root.steps, initiallyOpen: rootStepsOpen)
                        }
                    }
                    groups(p.groups.filter { $0.kind == .threats })
                    if !p.rest.isEmpty {
                        VStack(alignment: .leading, spacing: Gap.xs) {
                            ForEach(Array(p.rest.enumerated()), id: \.offset) { _, l in line(l) }
                        }
                    }
                }
                if !confirmation.asks.isEmpty { asks }
                if !confirmation.rejectionLines.isEmpty { rejected }
                DialogButtons {
                    Button("Cancel", action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("confirm-cancel")
                } main: {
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

    private func line(_ text: String) -> some View {
        Text(text).font(Typo.body).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
    }

    /// Each thing that happens: one strong line, what must be said with it, its files.
    private func groups(_ list: [OverviewConfirmGroup]) -> some View {
        ForEach(Array(list.enumerated()), id: \.offset) { _, g in
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(g.head).font(Typo.rowTitle).foregroundStyle(Palette.text).monospacedDigit()
                    .fixedSize(horizontal: false, vertical: true)
                ForEach(Array(g.lines.enumerated()), id: \.offset) { _, l in line(l) }
                if !g.files.isEmpty {
                    fileList(g.files).padding(.top, Gap.xs)
                        .recordFrame(g.kind == .threats ? "confirm-threats" : "confirm-startup")
                }
            }
        }
    }

    /// Each file by name, with its path below it. A long path is shortened in the middle; the help and a screen reader
    /// have all of it. A long list scrolls in its own well.
    @ViewBuilder private func fileList(_ files: [OverviewConfirmFile]) -> some View {
        let list = VStack(alignment: .leading, spacing: Gap.s) {
            ForEach(Array(files.enumerated()), id: \.offset) { _, f in
                VStack(alignment: .leading, spacing: 0) {
                    Text(f.title).font(Typo.body).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                    if !f.path.isEmpty {
                        Text(f.path).font(Typo.path).foregroundStyle(Palette.secondary)
                            .lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                    }
                }
                .help(f.line)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(f.line)
            }
        }
        .padding(Gap.sm).frame(maxWidth: .infinity, alignment: .leading)
        let ground = RoundedRectangle(cornerRadius: Radius.small, style: .continuous).fill(Palette.well)
        if files.count > 4 {
            Scroller { list }.frame(height: Self.listHeight).background(ground)
        } else {
            list.background(ground)
        }
    }

    /// The height of a list of files that scrolls: four files and a part of the next, so that one sees it goes on.
    private static let listHeight: CGFloat = 190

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
