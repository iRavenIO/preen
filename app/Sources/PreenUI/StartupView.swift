import AppKit
import SwiftUI
import PreenKit

/// The Startup screen. It holds no decisions: the model asks the engine, and
/// the engine says which item may be changed and by whom.
struct StartupView: View {
    @Environment(\.staticRender) private var staticRender
    let model: StartupModel

    var body: some View {
        ZStack {
            screen.disabled(model.pending != nil)
            if let p = model.pending {
                StartupDialog(model: model, pending: p).id("\(p.row.id) \(p.action.rawValue)")
            }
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
                    StartupNotesView(notes: s.notes)
                    StartupControlsBar(model: model)
                    StartupList(model: model)
                } else if model.readFailure == nil && model.engineGone == nil {
                    HStack(spacing: Gap.m) {
                        Spinner()
                        Text(StartupText.reading).font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
                    }
                    .frame(maxWidth: .infinity, minHeight: 200)
                }
            }
            .padding(Gap.xl)
        }
    }

    private var header: some View {
        HStack(alignment: .top) {
            VStack(alignment: .leading, spacing: Gap.xs) {
                Text(StartupText.title).font(.system(size: 30, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                Text(StartupText.subtitle).font(.system(size: 15, design: .rounded)).foregroundStyle(Palette.secondary)
            }
            Spacer()
            Button { Task { await model.load() } } label: { Text(StartupText.refresh) }
                .buttonStyle(PillButtonStyle(prominent: false))
                .disabled(model.busy || model.pending != nil || model.engineGone != nil)
        }
    }

    @ViewBuilder private var messages: some View {
        if let gone = model.engineGone { Banner(kind: .bad, text: gone) }
        if let f = model.readFailure { Banner(kind: .warning, text: f) }
        if let n = model.notice { Banner(kind: .warning, text: n) }
        if case .changing(let name, let action) = model.activity {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                Text(Self.working(name, action)).font(.system(size: 15, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.text)
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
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
                Text(StartupText.notesTitle).font(.system(size: 13, weight: .semibold, design: .rounded))
                    .foregroundStyle(Palette.secondary)
                ForEach(Array(lines.enumerated()), id: \.offset) { _, l in
                    Text(l).font(.system(size: 12)).foregroundStyle(Palette.secondary)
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
    @Environment(\.staticRender) private var staticRender
    @Bindable var model: StartupModel

    var body: some View {
        HStack(spacing: Gap.m) {
            HStack(spacing: Gap.xs) {
                ForEach(StartupText.Filter.allCases, id: \.rawValue) { f in
                    ChipChoice(title: f.title, chosen: model.filter == f) { model.filter = f }
                }
            }
            HStack(spacing: Gap.s) {
                Image(systemName: "magnifyingglass").font(.system(size: 12)).foregroundStyle(Palette.secondary)
                if staticRender {
                    Text(model.search.isEmpty ? StartupText.searchPrompt : model.search).font(.system(size: 13))
                        .foregroundStyle(Palette.secondary).frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    TextField(StartupText.searchPrompt, text: $model.search).textFieldStyle(.plain)
                        .font(.system(size: 13)).foregroundStyle(Palette.text)
                }
            }
            .padding(.horizontal, Gap.m).padding(.vertical, Gap.s)
            .background(Capsule().fill(Palette.chip))
            HStack(spacing: Gap.xs) {
                Text("Sort").font(.system(size: 12)).foregroundStyle(Palette.secondary)
                ForEach(StartupText.Sort.allCases, id: \.rawValue) { s in
                    ChipChoice(title: s.title, chosen: model.sort == s) { model.sort = s }
                }
            }
        }
    }
}

// MARK: The list

struct StartupList: View {
    let model: StartupModel

    var body: some View {
        let sections = model.sections
        VStack(alignment: .leading, spacing: Gap.l) {
            if sections.isEmpty {
                Text(StartupText.empty).font(.system(size: 14)).foregroundStyle(Palette.secondary)
            }
            ForEach(sections, id: \.section.rawValue) { sec in
                VStack(alignment: .leading, spacing: Gap.s) {
                    Text("\(sec.section.title) (\(sec.rows.count))")
                        .font(.system(size: 18, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                    RowStack {
                        ForEach(sec.rows) { StartupRowView(model: model, row: $0) }
                    }
                }
            }
        }
    }
}

struct StartupRowView: View {
    let model: StartupModel
    let row: StartupRowBody

    var body: some View {
        let control = StartupText.control(row)
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .center, spacing: Gap.m) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: Gap.s) {
                        Text(StartupText.name(row)).font(.system(size: 15, weight: .semibold, design: .rounded))
                            .foregroundStyle(Palette.text).lineLimit(1)
                        ForEach(StartupText.chips(row), id: \.rawValue) { StartupChip(chip: $0) }
                    }
                    if !row.appName.isEmpty {
                        Text(StartupText.visible(row.label)).font(.system(size: 11, design: .monospaced))
                            .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                    }
                    if row.appName.isEmpty, !row.apps.isEmpty {
                        Text(StartupText.appLine(row)).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                            .lineLimit(2)
                    }
                    Text(StartupText.program(row)).font(.system(size: 11, design: .monospaced))
                        .foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
                    if !StartupText.stateNote(row).isEmpty {
                        Text(StartupText.stateNote(row)).font(.system(size: 12)).foregroundStyle(Palette.warn)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if row.broken, !row.brokenWhy.isEmpty {
                        Text(StartupText.visible(row.brokenWhy)).font(.system(size: 12)).foregroundStyle(Palette.warn)
                    }
                }
                Spacer(minLength: Gap.s)
                trailing(control).frame(width: 230, alignment: .trailing)
            }
            below(control)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.s + 2)
        .background(RoundedRectangle(cornerRadius: Radius.small, style: .continuous)
            .fill(row.broken ? Palette.warn.opacity(0.1) : Palette.row))
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private func trailing(_ control: StartupText.Control) -> some View {
        switch control {
        case .person(let toggle, let remove):
            HStack(spacing: Gap.s) {
                if let toggle {
                    StartupSwitch(on: toggle == .disable, name: StartupText.name(row), enabled: model.canAsk) {
                        model.ask(toggle, row)
                    }
                }
                if remove {
                    Button(StartupText.remove) { model.ask(.remove, row) }
                        .buttonStyle(ChipButtonStyle())
                        .disabled(!model.canAsk)
                        .accessibilityLabel("Remove \(StartupText.name(row))")
                }
            }
        case .settings:
            Button(StartupText.openSettings) { LoginItemsSettings.openPage() }
                .buttonStyle(ChipButtonStyle())
        case .administrator:
            Text("Needs an administrator").font(.system(size: 12)).foregroundStyle(Palette.secondary)
        case .info(let text):
            Text(text).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.trailing).fixedSize(horizontal: false, vertical: true)
        case .locked(let reason):
            HStack(alignment: .top, spacing: Gap.xs + 2) {
                Image(systemName: "lock.fill").font(.system(size: 11)).foregroundStyle(Palette.secondary)
                    .padding(.top, 2).accessibilityHidden(true)
                Text(StartupText.lock(reason)).font(.system(size: 12)).foregroundStyle(Palette.secondary)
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
                    .font(.system(size: 12)).foregroundStyle(Palette.secondary)
                if let command { StartupCommand(command: command) }
            }
        case .settings:
            Text(StartupText.settingsLead).font(.system(size: 12)).foregroundStyle(Palette.secondary)
        default:
            EmptyView()
        }
    }
}

struct StartupChip: View {
    let chip: StartupText.Chip

    private var colour: Color {
        switch chip {
        case .running: Palette.good
        case .off, .unknown: Palette.secondary
        case .broken: Palette.bad
        case .missing: Palette.warn
        }
    }

    var body: some View {
        Text(chip.rawValue).font(.system(size: 11, weight: .semibold, design: .rounded))
            .foregroundStyle(colour)
            .padding(.horizontal, Gap.s).padding(.vertical, 2)
            .background(Capsule().fill(colour.opacity(0.18)))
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
            ZStack(alignment: on ? .trailing : .leading) {
                Capsule().fill(on ? AnyShapeStyle(Palette.accent) : AnyShapeStyle(Palette.chip))
                Circle().fill(Palette.text).padding(2)
            }
            .frame(width: 38, height: 22)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled)
        .opacity(enabled ? 1 : 0.45)
        .accessibilityLabel(name)
        .accessibilityValue(on ? "On" : "Off")
        .help(on ? "Switch off" : "Switch on")
    }
}

/// The line an administrator runs, with a Copy button.
struct StartupCommand: View {
    let command: String
    /// The command that was copied last. "Copied" shows only for this text, so
    /// it cannot carry over to another row's command.
    @State private var copiedCommand: String?
    private var copied: Bool { copiedCommand == command }

    var body: some View {
        HStack(spacing: Gap.s) {
            Text(command).font(.system(size: 12, design: .monospaced)).foregroundStyle(Palette.text)
                .textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                .padding(.horizontal, Gap.s).padding(.vertical, Gap.xs)
                .background(RoundedRectangle(cornerRadius: 6, style: .continuous).fill(Palette.chip))
            Button(copied ? StartupText.copied : StartupText.copy) {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(command, forType: .string)
                copiedCommand = command
            }
            .buttonStyle(ChipButtonStyle())
            .accessibilityLabel("Copy the command")
        }
    }
}

// MARK: Outcome

struct StartupOutcomeCard: View {
    let model: StartupModel
    let outcome: StartupOutcome

    private var colour: Color {
        switch outcome.state {
        case "done": Palette.good
        case "refused": Palette.warn
        default: Palette.bad
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .top) {
                Text(outcome.text).font(.system(size: 14, weight: .semibold, design: .rounded)).foregroundStyle(colour)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                Button("Dismiss") { model.dismissMessages() }.buttonStyle(ChipButtonStyle())
            }
            if !outcome.detail.isEmpty {
                Text(outcome.detail).font(.system(size: 12)).foregroundStyle(Palette.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if !outcome.trashedTo.isEmpty {
                Text("In your Trash: \(StartupText.visible(outcome.trashedTo))")
                    .font(.system(size: 12, design: .monospaced)).foregroundStyle(Palette.secondary)
                    .lineLimit(2).truncationMode(.middle)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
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
        ZStack {
            Palette.scrim.contentShape(Rectangle()).onTapGesture {}
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(StartupText.confirmTitle(pending.action, name: StartupText.name(row)))
                    .font(.system(size: 20, weight: .semibold, design: .rounded)).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(StartupText.confirmLines(row, pending.action), id: \.self) { l in
                        Text(l).font(.system(size: 13, design: .rounded)).foregroundStyle(Palette.text)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                VStack(alignment: .leading, spacing: Gap.xs) {
                    ForEach(StartupText.confirmWarnings(row, pending.action), id: \.self) { w in
                        Text(w).font(.system(size: 13)).foregroundStyle(Palette.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                HStack(spacing: Gap.s) {
                    Spacer()
                    Button("Cancel") { model.cancelPending() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                    Button { Task { await model.confirm() } } label: { Text(StartupText.confirmButton(pending.action)) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!model.canConfirm)
                        .accessibilityLabel("\(StartupText.confirmButton(pending.action)) \(StartupText.name(row))")
                }
            }
            .padding(Gap.l)
            .frame(width: 560)
            .background(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous).fill(Palette.sidebarFallback))
            .overlay(RoundedRectangle(cornerRadius: Radius.tile, style: .continuous)
                .strokeBorder(Palette.tileStroke, lineWidth: 1))
            .accessibilityElement(children: .contain)
            .accessibilityAddTraits(.isModal)
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}
