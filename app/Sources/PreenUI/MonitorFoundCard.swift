import SwiftUI
import PreenKit

/// What real-time protection found, with the choices for each file. It holds no decisions: the model asks and
/// acts. With an empty list there is no card, only what is left to say about the last choice.
struct MonitorFoundCard: View {
    let found: MonitorFoundModel
    /// Opens the card before Keep: Keep never acts from the row.
    let askKeep: (MonitorFoundItem) -> Void
    /// True where no other button of the page is the main one: the first file has it then.
    var leads = false
    /// The page's scan and check, offered for a listed file that is not at its path any more.
    var page: ProtectionModel? = nil
    @State private var showsAll = false
    @Environment(\.renderNow) private var renderNow

    static let shortList = 3

    /// What the action is doing while no dialog shows it.
    private var working: String? {
        switch found.action?.phase {
        case .scanning, .planning: ProtectText.planning
        case .running: ProtectText.running
        default: nil
        }
    }

    var body: some View {
        if !found.items.isEmpty || found.lastKept != nil || found.keepNote != nil
            || found.message != nil || working != nil {
            VStack(alignment: .leading, spacing: Gap.s) {
                if !found.items.isEmpty { card }
                if found.more > 0 { text(MonitorText.more(found.more)).testMark("found-more", "\(found.more)") }
                quiet
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    // What started comes first, then what is held, so the short list never leaves one out for a lesser one.
    private var all: [MonitorFoundItem] {
        found.off ? found.items
            : found.items.filter(\.started) + found.items.filter { $0.held && !$0.started } + found.items.filter { !$0.held }
    }

    private var shown: [MonitorFoundItem] { showsAll ? all : Array(all.prefix(Self.shortList)) }

    private var card: some View {
        let off = found.off
        let all = all
        let shown = shown
        let started = shown.filter(\.started)
        let first = leads ? shown.first?.id : nil
        return VStack(alignment: .leading, spacing: Gap.sm) {
            if off {
                group(MonitorText.foundBy, shown, tint: Palette.secondary, line: MonitorText.offLine, lead: first)
            } else {
                let held = shown.filter { $0.held && !$0.started }
                group(MonitorText.startedBy, started, tint: Palette.warn, lead: first)
                // What is held cannot run: only a file that started is a warning.
                group(MonitorText.stoppedBy, held, tint: Palette.secondary, lead: first, below: !started.isEmpty)
                group(MonitorText.foundBy, shown.filter { !$0.held }, tint: Palette.secondary, lead: first,
                      below: !started.isEmpty || !held.isEmpty)
            }
            if shown.count < all.count {
                Button(MonitorText.showAll(all.count)) { showsAll = true }
                    .buttonStyle(ChipButtonStyle())
                    .recordFrame("found-show-all")
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
        .recordFrame("found-card")
    }

    @ViewBuilder private func group(_ title: String, _ items: [MonitorFoundItem], tint: Color,
                                    line note: String? = nil, lead: String?, below: Bool = false) -> some View {
        if !items.isEmpty {
            if below { Rectangle().fill(Palette.hairline).frame(height: 1).padding(.bottom, Gap.xs) }
            VStack(alignment: .leading, spacing: Gap.xs) {
                HStack(spacing: Gap.s) {
                    if tint == Palette.warn {
                        Image(systemName: "exclamationmark.triangle").font(Typo.icon(.m)).foregroundStyle(tint).accessibilityHidden(true)
                    }
                    Text(title).font(Typo.heading).foregroundStyle(Palette.text)
                        .accessibilityAddTraits(.isHeader)
                        .testMark("found-group:\(title)", "\(items.count)")
                }
                if let note { text(note).testMark("found-off", note) }
                ListCard(items, bare: true) { row($0, main: $0.id == lead) }.padding(.horizontal, -Gap.s)
            }
        }
    }

    private func row(_ item: MonitorFoundItem, main: Bool) -> some View {
        let now = renderNow ?? Date()
        return VStack(alignment: .leading, spacing: Gap.s) {
        HStack(alignment: .center, spacing: Gap.s) {
            VStack(alignment: .leading, spacing: 3) {
                line(item.name, Typo.rowTitle, Palette.text).recordFrame("found-name:\(item.id)")
                if item.moved {
                    let said = item.located ? MonitorText.movedHere : MonitorText.movedUnknown
                    text(said).testMark("found-moved:\(item.id)", said)
                }
                if item.located { line(item.folder, Typo.path, Palette.tertiary).textSelection(.enabled) }
                line(MonitorText.harm(item.family, held: item.held), Typo.caption, Palette.secondary)
                if item.started { text(MonitorText.startedLine).testMark("found-started:\(item.id)", MonitorText.startedLine) }
                if let at = item.found {
                    text(MonitorText.found(at, now: now))
                }
                if item.held, !item.started, item.count > 0, let at = item.lastStopped {
                    text(MonitorText.lastStopped(item.count, at: at, now: now, off: found.off))
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
            // Nothing can be done with a file that is not there, or that is another one.
            if item.moved { movedActions(item) } else if !found.isLost(item) { actions(item, main: main) }
        }
            // The answer about this file stands in its own row, where its buttons were.
            if found.isLost(item), let lost = found.lost {
                Text(found.lostLine).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("found-message", found.lostLine)
                if let page { look(page, lost) }
            }
        }
        .padding(.horizontal, Gap.s).padding(.vertical, Gap.s)
        .rowCard(interactive: false)
    }

    /// A moved file has two choices: nothing is planned for it.
    @ViewBuilder private func movedActions(_ item: MonitorFoundItem) -> some View {
        if item.located { choice(ProtectText.choice(.keep), "found-keep", item) { askKeep(item) } }
        choice(MonitorText.takeOff, "found-forget", item) { found.askForget(item) }
    }

    @ViewBuilder private func actions(_ item: MonitorFoundItem, main: Bool) -> some View {
        choice(ProtectText.choice(.quarantine), "found-quarantine", item, main: main) { Task { await found.quarantine(item) } }
        Button(MonitorText.delete) { Task { await found.delete(item) } }
            .buttonStyle(DestructiveButtonStyle())
            .fixedSize()
            .disabled(found.busy)
            .help(ProtectText.choiceLine(deletePermanently: true))
            .accessibilityLabel("\(MonitorText.delete) \(item.name)")
            .accessibilityHint(ProtectText.choiceLine(deletePermanently: true))
            .recordFrame("found-delete:\(item.id)")
        choice(ProtectText.choice(.keep), "found-keep", item) { askKeep(item) }
    }

    /// The ways on from a lost file: check what is at the path now, or look for the file elsewhere.
    private func look(_ page: ProtectionModel, _ lost: (item: MonitorFoundItem, how: LostFile)) -> some View {
        HStack(spacing: Gap.s) {
            if page.offersCheck, lost.how.hasFile {
                Button(ProtectText.checkThisFile) { found.looked(); Task { await page.checkItems([lost.item.path]) } }
                    .recordFrame("found-check-this")
            }
            Button(ProtectText.scanAgain) { found.looked(); Task { await page.scan() } }
                .recordFrame("found-scan-again")
            if page.offersCheck, !lost.how.hasFile {
                Button(ProtectText.checkFile) { found.looked(); ProtectionFilePicker.choose(page) }
                    .recordFrame("found-check")
            }
        }
        .buttonStyle(ChipButtonStyle())
        .fixedSize()
        .disabled(found.busy)
    }

    /// One line that never sets the width of the card: a long name or path is cut in the middle.
    private func line(_ text: String, _ font: Font, _ color: Color) -> some View {
        Text(text).font(font).foregroundStyle(color).lineLimit(1).truncationMode(.middle)
    }

    private func choice(_ title: String, _ frame: String, _ item: MonitorFoundItem,
                        main: Bool = false, act: @escaping () -> Void) -> some View {
        Button(title, action: act)
            .buttonStyle(PillButtonStyle(prominent: main))
            .fixedSize()
            .disabled(found.busy)
            .accessibilityLabel("\(title) \(item.name)")
            .recordFrame("\(frame):\(item.id)")
    }

    @ViewBuilder private var quiet: some View {
        if let working {
            text(working)
        }
        if let kept = found.lastKept {
            HStack(spacing: Gap.s) {
                Text(MonitorText.kept(kept.name)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .lineLimit(1).truncationMode(.middle)
                    .testMark("found-kept", kept.name)
                Button(MonitorText.undo) { Task { await found.undoKeep() } }
                    .buttonStyle(ChipButtonStyle())
                    .fixedSize()
                    .disabled(found.busy)
                    .recordFrame("found-undo")
            }
        }
        if let note = found.keepNote { text(note) }
        // A lost file that has its row in the card is answered there.
        let inRow = shown.contains(where: found.isLost)
        if let message = found.message, !(inRow && message == found.lostLine) {
            text(message).testMark("found-message", message)
        }
        if !inRow, let lost = found.lost, let page { look(page, lost) }
    }

    private func text(_ s: String) -> some View {
        Text(s).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
    }
}

/// The confirmation and the report of the action on one found file: those of a scan. Yes and no go through
/// `found`, so that the owner check comes first.
struct MonitorFoundActionDialog: View {
    let found: MonitorFoundModel
    let action: ProtectionModel

    private func cancel() {
        action.cancelPlan()
        found.dismiss()
    }

    var body: some View {
        if action.phase == .confirming, let root = action.rootPlan {
            ProtectionHelperConfirmDialog(model: action, plan: root, confirm: { await found.confirm() }, cancel: cancel)
        } else if action.phase == .confirming, let plan = action.plan {
            ProtectionConfirmDialog(model: action, plan: plan, confirm: { await found.confirm() }, cancel: cancel,
                                    note: found.message ?? (action.sameFileUnknown ? ProtectText.sameFileUnknown : nil))
        } else if action.phase == .done {
            DialogOverlay(width: 600) {
                VStack(alignment: .leading, spacing: Gap.m) {
                    ProtectionDone(model: action)
                    HStack {
                        Spacer()
                        Button(MonitorText.done) { found.dismiss() }
                            .buttonStyle(PillButtonStyle()).keyboardShortcut(.cancelAction)
                            .dialogFirstFocus()
                            .returnKeyDoes { found.dismiss() }
                            .recordFrame("found-done")
                    }
                }
            }
        }
    }
}

/// The card before Keep. Cancel has the first focus, and Return keeps nothing. The safe answer is the main button: it
/// leaves Keep and asks for the quarantine as the row does.
struct MonitorKeepDialog: View {
    let item: MonitorFoundItem
    let cancel: () -> Void
    let quarantine: () -> Void
    let keep: () -> Void

    var body: some View {
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(MonitorText.keepTitle(item.name)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle)
                    .accessibilityAddTraits(.isHeader)
                    .testMark("found-keep-title", MonitorText.keepTitle(item.name))
                Text(MonitorText.keepBody(item.name, held: item.held)).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    Button(ProtectText.cancel, action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("found-keep-cancel")
                } main: {
                    HStack(spacing: Gap.s) {
                        if item.held {
                            keepButton.buttonStyle(WarningButtonStyle())
                        } else {
                            keepButton.buttonStyle(PillButtonStyle(prominent: false))
                        }
                        if !item.moved {
                            Button(MonitorText.quarantineInstead, action: quarantine)
                                .buttonStyle(PillButtonStyle())
                                .recordFrame("found-keep-quarantine")
                        }
                    }
                }
            }
        }
    }

    private var keepButton: some View {
        Button(MonitorText.keepButton(held: item.held), action: keep).recordFrame("found-keep-confirm")
    }
}

/// The one question before a moved file leaves the list. Cancel has the first focus and is the main answer.
struct MonitorForgetDialog: View {
    let item: MonitorFoundItem
    let cancel: () -> Void
    let forget: () -> Void

    var body: some View {
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(MonitorText.forgetTitle(item.name)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .lineLimit(1).truncationMode(.middle)
                    .accessibilityAddTraits(.isHeader)
                    .testMark("found-forget-title", MonitorText.forgetTitle(item.name))
                Text(MonitorText.forgetBody(item.name)).font(Typo.body).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    EmptyView()
                } main: {
                    // The safe answer is the main one, at the right, as in the other questions.
                    HStack(spacing: Gap.s) {
                        Button(MonitorText.takeOff, action: forget)
                            .buttonStyle(WarningButtonStyle())
                            .recordFrame("found-forget-confirm")
                        Button(ProtectText.cancel, action: cancel)
                            .buttonStyle(PillButtonStyle()).keyboardShortcut(.cancelAction)
                            .dialogFirstFocus()
                            .recordFrame("found-forget-cancel")
                    }
                }
            }
        }
    }
}
