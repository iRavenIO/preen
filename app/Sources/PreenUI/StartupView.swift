import AppKit
import SwiftUI
import PreenKit

/// The Startup screen. It holds no decisions: the model asks the engine, and
/// the engine says which item may be changed and by whom.
struct StartupView: View {
    @Environment(\.staticRender) private var staticRender
    let model: StartupModel
    /// Set by the window when the Overview exists: a list the Overview handed over leads back to it.
    var backToOverview: (() -> Void)? = nil
    /// Set by the window when the Applications screen exists: opens it, for an item that goes with an app.
    var showInApps: (() -> Void)? = nil

    var body: some View {
        ZStack {
            screen
                .fromOverviewLine(model.fromOverviewAt.map(OverviewText.fromOverview(at:)), back: backToOverview)
                .disabled(model.pending != nil || model.batchPending != nil || model.resetPending || model.restores?.question != nil)
            if let p = model.pending {
                StartupDialog(model: model, pending: p).id("\(p.row.id) \(p.action.rawValue)")
            }
            if let b = model.batchPending {
                StartupBatchDialog(model: model, batch: b)
            }
            if model.resetPending { StartupResetDialog(model: model) }
            // The question of a Restore, for a file the helper moved.
            if let r = model.restores, let q = r.question { RestoreQuestionView(restores: r, question: q) }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        // A test that draws the screen to an image shows it as it is: drawing
        // is not "coming into view" and not "leaving", so it reads and closes nothing.
        .task { if !staticRender { await model.screenAppeared() } }
        .onDisappear { if !staticRender { model.screenLeft() } }
    }

    private var screen: some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.l) {
                header
                messages
                if let s = model.snapshot {
                    StartupControlsBar(model: model)
                    StartupBatchBar(model: model)
                    StartupResetBar(model: model)
                    StartupList(model: model, showInApps: showInApps)
                    StartupNotesView(notes: s.notes)
                } else if model.readFailure == nil && model.engineGone == nil {
                    HStack(spacing: Gap.m) {
                        Spinner()
                        Text(StartupText.reading).font(Typo.lead).foregroundStyle(Palette.secondary)
                    }
                    .frame(maxWidth: .infinity, minHeight: 200)
                }
            }
            .padding(.horizontal, Gap.xl).padding(.vertical, Gap.l)
        }
    }

    private var header: some View {
        HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(StartupText.title).font(Typo.title).foregroundStyle(Palette.text)
                Text(StartupText.subtitle).font(Typo.lead).foregroundStyle(Palette.secondary)
            }
            Spacer()
            HStack(spacing: Gap.s) {
                if model.activity == .reading {
                    Spinner().scaleEffect(0.4).frame(width: 20, height: 20)
                }
                Button { Task { await model.load() } } label: { Text(StartupText.refresh) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .disabled(model.busy || model.pending != nil || model.engineGone != nil)
                    .recordFrame("startup-refresh")
            }
        }
    }

    @ViewBuilder private var messages: some View {
        if let gone = model.engineGone { StoppedBanner(text: gone, canRestart: model.canRestart) { await model.restart() } }
        if let f = model.readFailure { Banner(kind: .note, text: f) }
        if let n = model.notice { Banner(kind: .note, text: n) }
        if case .removingBroken(let done, let total, let name) = model.activity {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text("Removing \(done + 1) of \(total)").font(Typo.statValue).foregroundStyle(Palette.text).monospacedDigit()
                    Text(name).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                }
                Spacer(minLength: 0)
                Button("Stop") { model.stopBatch() }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .accessibilityLabel("Stop removing broken items after this one")
                    .recordFrame("startup-batch-stop")
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
            .accessibilityElement(children: .contain)
        }
        if !model.batchOutcomes.isEmpty { StartupBatchOutcomes(model: model) }
        if case .changing(let name, let action) = model.activity {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                Text(Self.working(name, action)).font(Typo.statValue)
                    .foregroundStyle(Palette.text)
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        if case .resetting = model.activity {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                Text("Resetting the background items list").font(Typo.statValue).foregroundStyle(Palette.text)
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        if let r = model.resetOutcome { Banner(kind: r.warning ? .warning : .note, text: r.text) }
        if let o = model.outcome { StartupOutcomeCard(model: model, outcome: o) }
    }

    private static func working(_ name: String, _ action: StartupAction) -> String {
        switch action {
        case .disable: "Switching off \(name)"
        case .enable: "Switching on \(name)"
        case .remove: "Moving \(name) to the Trash"
        }
    }
}

// MARK: Notes

/// The lines of the list that are not rows, above it.
struct StartupNotesView: View {
    let notes: StartupNotes

    var body: some View {
        let lines = StartupText.notes(notes)
        if !lines.isEmpty {
            VStack(alignment: .leading, spacing: Gap.s) {
                HStack(spacing: Gap.tight) {
                    Image(systemName: "info.circle.fill").font(Typo.icon(.m, .regular)).foregroundStyle(Palette.lilac)
                        .accessibilityHidden(true)
                    Text(StartupText.notesTitle).font(Typo.heading.weight(.semibold)).foregroundStyle(Palette.text)
                }
                ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                    Text(l).font(Typo.caption).foregroundStyle(Palette.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Button(StartupText.openSettings) { LoginItemsSettings.openPage() }
                    .buttonStyle(ChipButtonStyle())
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
    }
}

// MARK: Filters, search, sort

struct StartupControlsBar: View {
    @Bindable var model: StartupModel

    private var filters: some View {
        SegmentedGroup {
            ForEach(StartupText.Filter.allCases, id: \.rawValue) { f in
                ChipChoice(title: f.title, chosen: model.filter == f) { model.filter = f }
            }
        }
        .fixedSize(horizontal: true, vertical: false)
    }

    private var sort: some View {
        HStack(spacing: Gap.s) {
            Text("Sort").font(Typo.caption).foregroundStyle(Palette.secondary)
            SegmentedGroup {
                ForEach(StartupText.Sort.allCases, id: \.rawValue) { s in
                    ChipChoice(title: s.title, chosen: model.sort == s) { model.sort = s }
                }
            }
            .fixedSize(horizontal: true, vertical: false)
        }
    }

    /// One line when the window is wide; when it is narrow the search field takes a line of its own.
    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Gap.m) {
                filters
                SearchField(prompt: StartupText.searchPrompt, text: $model.search).frame(minWidth: 220)
                sort
            }
            VStack(alignment: .leading, spacing: Gap.s) {
                HStack(spacing: Gap.m) { filters; Spacer(minLength: Gap.s); sort }
                SearchField(prompt: StartupText.searchPrompt, text: $model.search)
            }
        }
    }
}

// MARK: The list

struct StartupList: View {
    let model: StartupModel
    var showInApps: (() -> Void)? = nil

    var body: some View {
        let sections = model.sections
        VStack(alignment: .leading, spacing: Gap.l) {
            if sections.isEmpty {
                Text(StartupText.empty).font(Typo.body).foregroundStyle(Palette.secondary)
            }
            ForEach(sections, id: \.section.rawValue) { sec in
                VStack(alignment: .leading, spacing: Gap.s) {
                    SectionTitle(title: sec.section.title, count: sec.rows.count).padding(.horizontal, Gap.xs)
                    RowStack {
                        ForEach(sec.rows) { StartupRowView(model: model, row: $0, showInApps: showInApps) }
                    }
                }
            }
        }
    }
}

struct StartupRowView: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let model: StartupModel
    let row: StartupRowBody
    var showInApps: (() -> Void)? = nil
    /// The program and the label are paths and names for a closer look: one click opens them.
    @State private var open = false

    var body: some View {
        let control = StartupText.control(row)
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .center, spacing: Gap.m) {
                // The engine sends the app's bundle id, not its path, so no
                // bundle can be read for an icon here: a neutral tile stands in.
                CategoryTile(CategorySymbol.startup(kind: row.kind), size: TileSide.group)
                VStack(alignment: .leading, spacing: 3) {
                    FlowLayout(spacing: Gap.s, lineSpacing: Gap.xs) {
                        Text(StartupText.name(row)).font(Typo.rowTitle)
                            .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                        ForEach(StartupText.chips(row), id: \.rawValue) { StartupChip(chip: $0) }
                    }
                    if !row.appName.isEmpty {
                        Text(StartupText.visible(row.label)).font(Typo.caption)
                            .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                    } else if !row.apps.isEmpty {
                        Text(StartupText.appLine(row)).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .lineLimit(2)
                    }
                    if let signed = StartupText.signedLine(row) {
                        Text(signed).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                            .accessibilityIdentifier("startup-signed:\(row.id)")
                    }
                    if let grants = StartupText.grantsLine(row) {
                        Text(grants).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .accessibilityIdentifier("startup-grants:\(row.id)")
                    }
                    if !StartupText.stateNote(row).isEmpty {
                        ReasonLine(text: StartupText.stateNote(row), tier: .note)
                    }
                    if row.broken, !row.brokenWhy.isEmpty {
                        ReasonLine(text: StartupText.visible(row.brokenWhy), tier: .failed)
                    }
                }
                Spacer(minLength: Gap.s)
                trailing(control).frame(width: 190, alignment: .trailing)
                Button { withMotion(.snappy, reduce: reduceMotion) { open.toggle() } } label: {
                    Image(systemName: "chevron.right").font(Typo.icon(.m, .bold)).foregroundStyle(Palette.secondary)
                        .rotationEffect(.degrees(open ? 90 : 0))
                        .motion(.snappy, value: open)
                        .frame(width: 24, height: 24).contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle())
                .accessibilityLabel(open ? "Hide the details of \(StartupText.name(row))" : "Show the details of \(StartupText.name(row))")
                .help(open ? "Hide the details" : "Show the details")
                .recordFrame("startup-chevron:\(row.id)")
            }
            below(control)
            if open {
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Divider().overlay(Palette.hairline)
                    detail("Label", StartupText.visible(row.label))
                    detail("Program", StartupText.program(row))
                }
                .padding(.leading, TileSide.group + Gap.m)
                .transition(reduceMotion ? .opacity : .reveal)
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(tint: nil)
        // A click anywhere on the row opens its details, as the chevron does.
        .rowTap { withMotion(.snappy, reduce: reduceMotion) { open.toggle() } }
        .help(StartupText.program(row).shownPath)
        .recordFrame("startup-row:\(row.id)")
        .testMark("startup-open:\(row.id)", open ? "open" : "closed")
        .accessibilityElement(children: .contain)
    }

    private func detail(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.s) {
            Text(label).font(Typo.caption).foregroundStyle(Palette.secondary).frame(width: 60, alignment: .leading)
            Text(value.shownPath).font(Typo.path).foregroundStyle(Palette.text).textSelection(.enabled)
                .lineLimit(2).truncationMode(.middle)
        }
    }

    @ViewBuilder private func trailing(_ control: StartupText.Control) -> some View {
        switch control {
        case .person(let toggle, let remove), .root(let toggle, let remove):
            HStack(spacing: Gap.s) {
                if let toggle {
                    StartupSwitch(on: toggle == .disable, name: StartupText.name(row), enabled: model.canAsk) {
                        model.ask(toggle, row)
                    }
                }
                if remove {
                    Button(StartupText.remove) { model.ask(.remove, row) }
                        .buttonStyle(DestructiveButtonStyle())
                        .disabled(!model.canAsk)
                        .accessibilityLabel("Remove \(StartupText.name(row))")
                }
            }
        case .settings:
            Button(StartupText.openSettings) { LoginItemsSettings.openPage() }
                .buttonStyle(ChipButtonStyle())
        case .administrator:
            ReasonLine(text: "Needs an administrator", tier: .locked)
        case .info(let text):
            VStack(alignment: .trailing, spacing: Gap.xs) {
                Text(text).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
                if StartupText.isWithApp(row), let showInApps {
                    Button("Show in Apps") { showInApps() }.buttonStyle(ChipButtonStyle())
                        .accessibilityLabel("Show \(StartupText.name(row)) in Apps")
                        .recordFrame("startup-show-in-apps")
                }
            }
        case .locked(let reason):
            HStack(alignment: .top, spacing: Gap.tight) {
                Image(systemName: "lock.fill").font(Typo.icon(.s, .regular)).foregroundStyle(Palette.secondary)
                    .padding(.top, 2).accessibilityHidden(true)
                Text(StartupText.lock(reason)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .combine)
            .accessibilityLabel("Locked. \(StartupText.lock(reason))")
        }
    }

    @ViewBuilder private func below(_ control: StartupText.Control) -> some View {
        switch control {
        case .administrator(let command, let action):
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(command == nil ? StartupText.administratorNoCommand : StartupText.administratorLead(action))
                    .font(Typo.caption).foregroundStyle(Palette.secondary)
                if let command { CopyCommandView(command: command, about: StartupText.visible(row.label)) }
            }
        case .settings:
            Text(StartupText.settingsLead).font(Typo.caption).foregroundStyle(Palette.secondary)
        case .root:
            // A broken row of the helper that offers no Remove says why: nothing is offered that its actions do not list.
            if let note = StartupText.removeNote(row) {
                Text(note).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
            }
        default:
            EmptyView()
        }
    }
}

struct StartupChip: View {
    let chip: StartupText.Chip

    private var colour: Color {
        switch chip {
        case .administrator: Palette.lilac
        case .running: Palette.good
        case .off, .unknown: Palette.secondary
        case .broken, .missing: Palette.secondary
        }
    }

    private var symbol: String {
        switch chip {
        case .administrator: "person.badge.key.fill"
        case .running: "play.fill"
        case .off: "poweroff"
        case .unknown: "questionmark"
        case .broken: "xmark.circle"
        case .missing: "questionmark.folder"
        }
    }

    var body: some View {
        StatusChip(text: chip.rawValue, symbol: symbol, tint: colour).lineLimit(1).fixedSize()
    }
}

/// The switch, drawn here. It shows the item's state; a tap does not flip it:
/// it opens the confirmation, and the list read again shows the new state.
struct StartupSwitch: View {
    let on: Bool
    let name: String
    let enabled: Bool
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            ToggleCapsule(on: on)
                .padding(3)
                .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.45)
        .accessibilityLabel(name)
        .accessibilityValue(on ? "On" : "Off")
        .help(on ? "Switch off" : "Switch on")
    }
}

// MARK: Outcome

struct StartupOutcomeCard: View {
    let model: StartupModel
    let outcome: StartupOutcome

    private var colour: Color {
        switch outcome.state {
        case "done": Palette.good
        case "refused": Palette.secondary
        default: Palette.bad
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .top, spacing: Gap.s) {
                Image(systemName: outcome.state == "done" ? "checkmark.circle.fill"
                      : outcome.state == "refused" ? "info.circle" : "xmark.octagon.fill")
                    .font(Typo.lead).foregroundStyle(colour).padding(.top, 1).accessibilityHidden(true)
                Text(outcome.text).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                Button("Dismiss") { model.dismissMessages() }.buttonStyle(ChipButtonStyle())
            }
            if !outcome.detail.isEmpty {
                Text(outcome.detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !outcome.trashedTo.isEmpty {
                Text("In your Trash: \(StartupText.visible(outcome.trashedTo))")
                    .font(Typo.pathLarge).foregroundStyle(Palette.secondary)
                    .lineLimit(2).truncationMode(.middle)
            }
            if !outcome.steps.isEmpty { StartupStepsDisclosure(steps: outcome.steps) }
            // What the helper moved to the Trash can be put back, file by file.
            ForEach(outcome.restorable, id: \.itemID) { o in
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text((o.path as NSString).lastPathComponent.shownName).font(Typo.path).foregroundStyle(Palette.secondary)
                        .lineLimit(1).truncationMode(.middle)
                    RestoreRow(restores: model.restores, outcome: o)
                }
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

/// What the helper did, in order, under a disclosure.
struct StartupStepsDisclosure: View {
    let steps: [String]
    @State private var open: Bool

    init(steps: [String], initiallyOpen: Bool = false) { self.steps = steps; _open = State(initialValue: initiallyOpen) }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Button { open.toggle() } label: {
                HStack(spacing: Gap.xs) {
                    Image(systemName: "chevron.right").font(Typo.icon(.xs, .bold)).rotationEffect(.degrees(open ? 90 : 0))
                    Text(SystemText.disclosure)
                }
                .font(Typo.buttonSmall).foregroundStyle(Palette.secondary).contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .accessibilityValue(open ? "Open" : "Closed")
            if open {
                ForEach(Array(steps.enumerated()), id: \.offset) { _, s in
                    Text(s).font(Typo.caption).foregroundStyle(Palette.secondary).frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
    }
}

// MARK: The confirmation

/// One confirmation for each action. The button that answers works a moment
/// after the dialog appears, so a double click cannot answer it by accident.
struct StartupDialog: View {
    let model: StartupModel
    let pending: StartupPending

    private var row: StartupRowBody { pending.row }

    var body: some View {
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(StartupText.confirmTitle(pending.action, name: StartupText.name(row)))
                    .font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(StartupText.confirmLines(row, pending.action), id: \.self) { l in
                        Text(l).font(Typo.body).foregroundStyle(Palette.text)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(StartupText.confirmWarnings(row, pending.action), id: \.self) { w in
                        Text(w).font(Typo.body).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                HStack(spacing: Gap.s) {
                    Spacer()
                    Button("Cancel") { model.cancelPending() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("startup-cancel")
                    Button { Task { await model.confirm() } } label: { Text(StartupText.confirmButton(pending.action)) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirm)
                        .accessibilityHint(model.canConfirm ? "" : "Available in a moment")
                        .accessibilityLabel("\(StartupText.confirmButton(pending.action)) \(StartupText.name(row))")
                }
            }
                    }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}


// MARK: The batch of broken items

/// Under the Broken filter: one button that removes every broken item the
/// person can remove alone, after one confirmation.
struct StartupBatchBar: View {
    let model: StartupModel

    var body: some View {
        if let title = model.batchButtonTitle {
            HStack(spacing: Gap.m) {
                Image(systemName: "info.circle").font(Typo.icon(.l, .regular)).foregroundStyle(Palette.secondary)
                    .accessibilityHidden(true)
                Text("These items are broken and you can remove them yourself. Each is moved to your Trash after you say yes.")
                    .font(Typo.body).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                Button { model.askRemoveBroken() } label: { Text(title) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(!model.canAsk)
                    .accessibilityLabel(title)
                    .recordFrame("startup-batch")
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
            .accessibilityElement(children: .contain)
        }
    }
}

/// What each row of the last batch came to, in the order they were sent.
struct StartupBatchOutcomes: View {
    let model: StartupModel

    private func mark(_ state: String) -> (symbol: String, tint: Color) {
        switch state {
        case "done": ("checkmark.circle.fill", Palette.good)
        case "refused", "not-run": ("info.circle", Palette.secondary)
        default: ("xmark.octagon.fill", Palette.bad)
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack {
                Text("Broken items").font(Typo.heading).foregroundStyle(Palette.text)
                Spacer()
                if model.activity == .idle {
                    Button("Dismiss") { model.dismissMessages() }.buttonStyle(ChipButtonStyle())
                        .recordFrame("startup-batch-dismiss")
                }
            }
            ForEach(model.batchOutcomes) { o in
                let m = mark(o.state)
                HStack(alignment: .top, spacing: Gap.s) {
                    Image(systemName: m.symbol).font(Typo.icon(.xl, .regular)).foregroundStyle(m.tint)
                        .padding(.top, 1).accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        Text(o.text).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                            .fixedSize(horizontal: false, vertical: true)
                        if !o.detail.isEmpty {
                            Text(o.detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        if !o.trashedTo.isEmpty {
                            Text("In your Trash: \(StartupText.visible(o.trashedTo))").font(Typo.path)
                                .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                        }
                    }
                }
                .accessibilityElement(children: .combine)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

/// The one confirmation of the batch. Cancel is the default and the Escape
/// action; the button that removes works a moment after the dialog shows.
struct StartupBatchDialog: View {
    let model: StartupModel
    let batch: StartupBatch

    var body: some View {
        let lines = batch.lines
        // The first line leads in, the last says how it can be undone; the rows are between.
        let lead = lines.first ?? ""
        let rows = lines.count > 2 ? Array(lines[1..<(lines.count - 1)]) : []
        let last = lines.count > 1 ? lines.last : nil
        let cancel = { model.cancelBatch() }
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(batch.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                Text(lead).font(Typo.body).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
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
                if rows.count > 6 { Scroller { list }.frame(height: 150) } else { list }
                if let last {
                    Text(last).font(Typo.body).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: Gap.s) {
                    Button("Cancel", action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("startup-batch-cancel")
                    Spacer()
                    Button { Task { await model.confirmRemoveBroken() } } label: { Text(batch.button) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirmBatch)
                        .accessibilityHint(model.canConfirmBatch ? "" : "Available in a moment")
                        .accessibilityLabel(batch.button)
                        .recordFrame("startup-batch-confirm")
                }
                .returnKeyDoes(cancel)
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}

// MARK: Reset the background items list

/// A quiet line under the broken items, with the button that opens the confirmation.
struct StartupResetBar: View {
    let model: StartupModel

    var body: some View {
        if model.offersReset {
            HStack(spacing: Gap.m) {
                Image(systemName: "info.circle").font(Typo.icon(.l, .regular)).foregroundStyle(Palette.secondary)
                    .accessibilityHidden(true)
                Text(StartupResetText.line)
                    .font(Typo.body).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                Button { model.askReset() } label: { Text(StartupResetText.button) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .disabled(!model.canAsk)
                    .accessibilityLabel(StartupResetText.button)
                    .recordFrame("startup-reset")
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
            .accessibilityElement(children: .contain)
        }
    }
}

/// The confirmation of the reset. Cancel is the default and the Escape action; the button that resets
/// works a moment after the dialog shows.
struct StartupResetDialog: View {
    let model: StartupModel

    var body: some View {
        let cancel = { model.cancelReset() }
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(StartupResetText.title).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                ForEach(StartupResetText.facts, id: \.self) { f in
                    Text(f).font(Typo.body).foregroundStyle(Palette.text).fixedSize(horizontal: false, vertical: true)
                }
                HStack(spacing: Gap.s) {
                    Button(StartupResetText.cancel, action: cancel)
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("startup-reset-cancel")
                    Spacer()
                    Button { Task { await model.confirmReset() } } label: { Text(StartupResetText.button) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirmReset)
                        .accessibilityHint(model.canConfirmReset ? "" : "Available in a moment")
                        .accessibilityLabel(StartupResetText.button)
                        .recordFrame("startup-reset-confirm")
                }
                .returnKeyDoes(cancel)
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}
