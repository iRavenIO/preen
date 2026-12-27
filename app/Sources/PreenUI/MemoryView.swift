import SwiftUI
import PreenKit

/// The Memory screen. It holds no decisions: the model asks the engine, and
/// the engine decides which app may be quit.
struct MemoryView: View {
    let model: MemoryModel
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        ZStack {
            PageLoad(moduleID: AppModel.memoryID, status: MemoryText.reading, answered: model.firstAnswerCame) {
                screen
            }
            .disabled(model.dialog != nil)
            if let d = model.dialog {
                MemoryDialog(model: model, dialog: d).id("\(d.row.id) \(d.isForce)")
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        // A still picture is no visit: it reads nothing, and its end does not close a question.
        .onAppear { if !staticRender { model.screenAppeared() } }
        .onDisappear { if !staticRender { model.screenLeft() } }
    }

    private var screen: some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.l) {
                header
                messages
                if let s = model.snapshot {
                    MemoryFigures(stats: s.stats)
                    MemoryList(model: model, snapshot: s)
                }
            }
            .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
        }
    }

    private var header: some View {
        PageHead(title: "Memory",
                      lead: model.snapshot.map { "\(MemoryText.size($0.stats.installed)) memory" } ?? "Reading the figures") {
            Button { Task { await model.freeUp() } } label: { Text("Free Up Memory") }
                .buttonStyle(PillButtonStyle(prominent: false))
                .disabled(model.activity != .idle || model.engineGone != nil)
                .help(MemoryText.freeHelp)
                .recordFrame("memory-free")
        }
    }

    @ViewBuilder private var messages: some View {
        if let gone = model.engineGone { StoppedBanner(text: gone, canRestart: model.canRestart) { await model.restart() } }
        if let f = model.readFailure { Banner(kind: .note, text: f) }
        if let n = model.notice { Banner(kind: .note, text: n) }
        if case .quitting(let name, let force) = model.activity {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    Text(force ? "Forcing \(name.shownName) to end" : "Waiting for \(name.shownName) to quit")
                        .font(Typo.statValue).foregroundStyle(Palette.text)
                    Text(MemoryText.waitingDetail(force: force))
                        .font(Typo.caption).foregroundStyle(Palette.secondary)
                }
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        if model.activity == .sending {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                Text("Sending the request").font(Typo.statValue)
                    .foregroundStyle(Palette.text)
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        if model.activity == .freeing {
            HStack(spacing: Gap.m) {
                Spinner().scaleEffect(0.6).frame(width: 30, height: 30)
                Text("Emptying the file cache").font(Typo.statValue)
                    .foregroundStyle(Palette.text)
                Spacer(minLength: 0)
            }
            .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
        }
        if let o = model.outcome { QuitOutcomeCard(model: model, outcome: o) }
        if let f = model.freeOutcome { FreeOutcomeCard(model: model, outcome: f) }
    }
}

// MARK: Figures

/// The bar of the memory figures and the lines under it.
struct MemoryFigures: View {
    let stats: MemoryStats

    private struct Part: Identifiable {
        var id: String { label }
        var label: String
        var bytes: UInt64
        var colour: Color
        /// The figure shown; "Free" follows from the others, so that they add up to the total.
        var figure: String? = nil
        var words: String { figure ?? MemoryText.size(bytes) }
    }

    private var parts: [Part] {
        // The colours of data, not of a state: a normal Mac must not look like a warning.
        [Part(label: "App memory", bytes: stats.app, colour: Palette.data1),
         Part(label: "System", bytes: stats.wired, colour: Palette.data2),
         Part(label: "Compressed", bytes: stats.compressed, colour: Palette.data3),
         Part(label: "Cached files", bytes: stats.cached, colour: Palette.data4),
         Part(label: "Other", bytes: MemoryText.other(stats) ?? 0, colour: Palette.hairline),
         Part(label: "Free", bytes: MemoryText.freeBytes(stats), colour: Palette.chipHover, figure: MemoryText.free(stats))]
            .filter { $0.label != "Other" || $0.bytes > 0 }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.m) {
            bar
            // All on one line where they fit, closer together if need be; else on two.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Gap.m) { legend }
                HStack(spacing: Gap.sm) { legend }
                HStack(spacing: Gap.s) { legend }
                FlowLayout(spacing: Gap.m, lineSpacing: Gap.s) { legend }
            }
            Divider().overlay(Palette.hairline)
            HStack(alignment: .top, spacing: Gap.xl) {
                figure("Used", MemoryText.size(stats.used)).help(MemoryText.formulas)
                VStack(alignment: .leading, spacing: 0) {
                    Text("Pressure").font(Typo.caption).foregroundStyle(Palette.secondary)
                    HStack(spacing: Gap.tight) {
                        Image(systemName: pressureSymbol).font(Typo.icon(.s)).foregroundStyle(pressureColour)
                            .accessibilityHidden(true)
                        Text(MemoryText.pressure(stats.pressure))
                            .font(Typo.statValue).foregroundStyle(Palette.text)
                    }
                }
                .accessibilityElement(children: .combine)
                figure("Swap", MemoryText.size(stats.swapUsed, of: stats.swapTotal))
                Spacer(minLength: 0)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }

    private var legend: some View {
        ForEach(parts) { p in
            HStack(spacing: Gap.xs) {
                Circle().fill(p.colour)
                    .overlay(Circle().strokeBorder(Palette.fieldBorder, lineWidth: ["Free", "Other"].contains(p.label) ? 1 : 0))
                    .frame(width: 10, height: 10).accessibilityHidden(true)
                Text(p.label).font(Typo.caption).foregroundStyle(Palette.secondary)
                Text(p.words).font(Typo.figure).foregroundStyle(Palette.text)
            }
            .fixedSize()
            .accessibilityElement(children: .combine)
        }
    }

    private func figure(_ label: String, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(label).font(Typo.caption).foregroundStyle(Palette.secondary)
            Text(value).font(Typo.statValue).foregroundStyle(Palette.text)
        }
        .accessibilityElement(children: .combine)
    }

    private var pressureSymbol: String {
        switch stats.pressure {
        case "normal": "checkmark.circle"
        case "warning": "exclamationmark.circle"
        case "critical": "xmark.octagon"
        default: "questionmark.circle"
        }
    }

    private var pressureColour: Color {
        switch stats.pressure {
        case "normal": Palette.good
        case "warning": Palette.secondary
        case "critical": Palette.bad
        default: Palette.secondary
        }
    }

    private var bar: some View {
        GeometryReader { g in
            let total = Double(max(stats.installed, 1))
            HStack(spacing: 2) {
                ForEach(parts) { p in
                    Rectangle().fill(p.colour)
                        .frame(width: max(0, g.size.width * min(1, Double(p.bytes) / total) - 2))
                }
                Spacer(minLength: 0)
            }
            .clipShape(Capsule())
            .background(Capsule().fill(Palette.row))
        }
        .frame(height: 18)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Memory use")
        .accessibilityValue(parts.map { "\($0.label) \($0.words)" }.joined(separator: ", "))
    }
}

// MARK: The consumers

struct MemoryList: View {
    let model: MemoryModel
    let snapshot: MemorySnapshot
    @State private var query: String
    @State private var byName = false

    init(model: MemoryModel, snapshot: MemorySnapshot, query: String = "") {
        self.model = model; self.snapshot = snapshot
        _query = State(initialValue: query)
    }

    private var shown: [MemoryRow] {
        let words = query.trimmingCharacters(in: .whitespaces)
        let found = words.isEmpty ? snapshot.rows : snapshot.rows.filter { $0.name.localizedCaseInsensitiveContains(words) }
        return byName ? found.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending } : found
    }

    /// What can stand at the end of a row in this list. Each row keeps room for the widest, so the column is as wide as
    /// that and the sizes stand right before it.
    private var column: MemoryRowView.Column {
        MemoryRowView.Column(quit: snapshot.rows.contains(where: \.quittable),
                             reasons: Array(Set(snapshot.rows.filter { !$0.quittable }.map { MemoryText.whyNot($0.whyNot) })).sorted())
    }

    /// The app that was just quit: it has left the list, and its row says what came of it.
    private var quitRow: QuitOutcome? {
        guard let o = model.outcome, o.state == "quit", !snapshot.rows.contains(where: { $0.id == o.rowID }) else { return nil }
        return o
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            SectionTitle(title: "Apps using the most memory", count: snapshot.rows.isEmpty ? nil : snapshot.rows.count,
                         detail: snapshot.rows.contains(where: \.quittable) ? MemoryText.quitFrees : nil)
            if !snapshot.rows.isEmpty {
                ListTools {
                } sort: {
                    SortChoice(choices: [false, true], chosen: $byName) { $0 ? "Name" : "Memory" }
                } search: {
                    SearchField(prompt: MemoryText.searchPrompt, text: $query).recordFrame("memory-search")
                }
            }
            if let o = quitRow { ListCard([o], id: \.rowID) { QuitRowView(outcome: $0) } }
            if snapshot.rows.isEmpty {
                Text("No apps were found.").font(Typo.body).foregroundStyle(Palette.secondary)
            } else if shown.isEmpty {
                Text(MemoryText.noMatch).font(Typo.body).foregroundStyle(Palette.secondary)
            }
            ListCard(shown) { MemoryRowView(model: model, row: $0, column: column) }
            .onHover { model.setPointerOverList($0) }
            if model.listPausedLong {
                ReasonLine(text: "List paused while the pointer is over it", tier: .note)
            }
            if snapshot.unread > 0 {
                Text(MemoryText.unread(snapshot.unread)).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .padding(.top, Gap.xs)
            }
        }
    }
}

/// The row of an app that was quit.
struct QuitRowView: View {
    let outcome: QuitOutcome

    var body: some View {
        HStack(spacing: Gap.m) {
            AppIcon(path: outcome.rowID, name: outcome.name, size: TileSide.group)
            Text(outcome.name.shownName).font(Typo.rowTitle).foregroundStyle(Palette.text)
                .lineLimit(1).truncationMode(.middle).help(outcome.name.shownName)
            Spacer(minLength: Gap.s)
            Image(systemName: "checkmark.circle").foregroundStyle(Palette.good).accessibilityHidden(true)
            Text(MemoryText.rowResult(state: outcome.state, free: outcome.after?.free) ?? "")
                .font(Typo.bodyMedium).foregroundStyle(Palette.text)
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.xs).frame(minHeight: Metrics.rowTwo)
        .rowCard(interactive: false)
        .accessibilityElement(children: .combine)
    }
}

struct MemoryRowView: View {
    let model: MemoryModel
    let row: MemoryRow
    /// What the end of the rows of this list holds.
    struct Column { var quit = false; var reasons: [String] = [] }
    var column = Column()

    var body: some View {
        let heavy = MemoryText.isHeavy(row)
        HStack(alignment: .center, spacing: Gap.m) {
            AppIcon(path: row.id, name: row.name, size: TileSide.group)
            VStack(alignment: .leading, spacing: Gap.xs) {
                HStack(spacing: Gap.s) {
                    Text(row.name.shownName).font(Typo.rowTitle)
                        .foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                    if heavy {
                        StatusChip(text: "Heavy", symbol: "chart.pie", tint: Palette.secondary)
                            .accessibilityLabel("Uses more than a fifth of installed memory")
                    }
                }
            }
            .help(row.bundleID.isEmpty ? row.name.shownName : "\(row.name.shownName) (app ID \(row.bundleID.shownName))")
            Spacer(minLength: Gap.s)
            HStack(alignment: .firstTextBaseline, spacing: Gap.sm) {
                Text(MemoryText.share(row.share)).font(Typo.caption).monospacedDigit()
                    .foregroundStyle(Palette.secondary)
                Text(MemoryText.size(row.footprint)).font(Typo.rowFigure)
                    .foregroundStyle(Palette.text).monospacedDigit()
                    .frame(minWidth: Self.sizeWidth, alignment: .trailing)
            }
            .fixedSize()
            ZStack(alignment: .trailing) {
                Group {
                    if column.quit { quitButton }
                    ForEach(column.reasons, id: \.self) { reason($0) }
                }
                .hidden().accessibilityHidden(true).allowsHitTesting(false)
                .frame(height: 0)
                trailing
            }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.xs).frame(minHeight: Metrics.rowTwo)
        .rowCard(tint: nil, interactive: false)
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private var trailing: some View {
        if row.quittable {
            quitButton
                .disabled(!model.canQuit(row))
                .accessibilityLabel("Quit \(row.name.shownName)")
        } else {
            reason(MemoryText.whyNot(row.whyNot))
        }
    }

    /// Room for the longest size, "1000.0 GB".
    private static let sizeWidth: CGFloat = 64

    private var quitButton: some View {
        Button("Quit") { model.askToQuit(row) }.buttonStyle(ChipButtonStyle()).fixedSize()
    }

    private func reason(_ words: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Gap.tight) {
            Image(systemName: "lock").font(Typo.icon(.xs)).foregroundStyle(Palette.tertiary)
                .accessibilityHidden(true)
            Text(words).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
        }
        .fixedSize()
    }
}

// MARK: Outcomes

/// Memory before and after a quit or a free, from the engine's own readings.
struct MemoryChange: View {
    var rows: [(String, KeyPath<MemoryStats, UInt64>)]
    var before: MemoryStats
    var after: MemoryStats
    /// Leaves out a figure that reads the same before and after.
    var changedOnly = false

    var body: some View {
        let shown = rows.filter { !changedOnly || MemoryText.size(before[keyPath: $0.1]) != MemoryText.size(after[keyPath: $0.1]) }
        if !shown.isEmpty { list(shown) }
    }

    private func list(_ shown: [(String, KeyPath<MemoryStats, UInt64>)]) -> some View {
        VStack(alignment: .leading, spacing: Gap.xxs) {
            Text("Memory before and after").font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            ForEach(shown, id: \.0) { label, key in
                HStack(spacing: Gap.s) {
                    Text(label).font(Typo.body).foregroundStyle(Palette.secondary).frame(width: 100, alignment: .leading)
                    Text("\(MemoryText.size(before[keyPath: key])) before, \(MemoryText.size(after[keyPath: key])) now")
                        .font(Typo.bodyMedium).foregroundStyle(Palette.text)
                }
            }
        }
    }
}

struct QuitOutcomeCard: View {
    let model: MemoryModel
    let outcome: QuitOutcome

    private var colour: Color {
        switch outcome.state {
        case "quit": Palette.good
        case "gone": Palette.secondary
        case "failed": Palette.bad
        default: Palette.secondary
        }
    }

    private var symbol: String {
        switch outcome.state {
        case "quit": "checkmark.circle"
        case "gone": "info.circle"
        case "failed": "xmark.octagon"
        default: "info.circle"
        }
    }

    var body: some View {
        let offer = model.availableForce.flatMap { $0.rowID == outcome.rowID ? $0 : nil }
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .center, spacing: Gap.s) {
                Image(systemName: symbol).font(Typo.icon(.xl)).foregroundStyle(colour)
                    .accessibilityHidden(true)
                Text(outcome.text).font(Typo.rowTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                if let offer {
                    Button("Force Quit") { model.askToForce() }
                        .buttonStyle(DestructiveButtonStyle()).fixedSize()
                        .accessibilityLabel("Force Quit \(offer.name.shownName)")
                }
                Button("Dismiss") { model.dismissMessages() }.buttonStyle(ChipButtonStyle()).fixedSize()
            }
            if offer != nil {
                Text("Force Quit ends it at once. Unsaved work is lost. This is offered for two minutes.")
                    .font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
            }
            if let b = outcome.before, let a = outcome.after {
                MemoryChange(rows: [("Free memory", \.free), ("Used", \.used), ("Cached files", \.cached)], before: b, after: a,
                             changedOnly: true)
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

struct FreeOutcomeCard: View {
    let model: MemoryModel
    let outcome: FreeOutcome
    @State private var terminal = false
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(alignment: .center, spacing: Gap.s) {
                if outcome.kind == .needsAdmin {
                    Image(systemName: "info.circle").font(Typo.icon(.xl)).foregroundStyle(Palette.secondary)
                        .accessibilityHidden(true)
                }
                Text(outcome.text).font(outcome.kind == .needsAdmin ? Typo.body : Typo.rowFigure)
                    .foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: Gap.s)
                if outcome.kind == .needsAdmin {
                    // With the helper set up and ready, Free Up works without a command.
                    Button(MenuBarText.setUpHelper) { openSettings() }
                        .buttonStyle(ChipButtonStyle()).fixedSize()
                        .recordFrame("memory:set-up-helper")
                }
                Button("Dismiss") { model.dismissMessages() }.buttonStyle(ChipButtonStyle()).fixedSize()
            }
            if outcome.kind == .needsAdmin {
                Button { terminal.toggle() } label: {
                    HStack(spacing: Gap.xs) {
                        Image(systemName: "chevron.right").font(Typo.icon(.xs)).rotationEffect(.degrees(terminal ? 90 : 0))
                            .accessibilityHidden(true)
                        Text(MemoryText.useTerminal)
                    }
                    .font(Typo.buttonSmall).foregroundStyle(Palette.secondary).contentShape(Rectangle())
                }
                .buttonStyle(PressableStyle(ringed: true))
                .accessibilityValue(terminal ? "Open" : "Closed")
                .recordFrame("memory:use-terminal")
                if terminal {
                    CopyCommandView(command: MemoryText.freeCommand(), about: "freeing memory")
                        .testMark("memory:terminal", "open")
                }
            }
            if outcome.kind == .done {
                if let b = outcome.before, let a = outcome.after {
                    MemoryChange(rows: [("Free memory", \.free), ("Cached files", \.cached)], before: b, after: a)
                }
                Text(MemoryText.temporary).font(Typo.caption).foregroundStyle(Palette.secondary)
                if !outcome.detail.isEmpty {
                    Text(outcome.detail).font(Typo.caption).foregroundStyle(Palette.secondary)
                }
            }
        }
        .padding(Gap.m).frame(maxWidth: .infinity, alignment: .leading).tile()
    }
}

// MARK: The two confirmations

/// Quit and Force Quit each have a confirmation of their own. The button that
/// answers works a moment after the dialog appears, so a double click cannot
/// answer it by accident.
struct MemoryDialog: View {
    let model: MemoryModel
    let dialog: MemoryModel.Dialog

    private var isForce: Bool { dialog.isForce }
    private var row: MemoryRow { dialog.row }

    var body: some View {
        DialogOverlay(width: 520) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(isForce ? MemoryText.forceTitle(row.name.shownName) : MemoryText.quitTitle(row.name.shownName))
                    .accessibilityAddTraits(.isHeader)
                    .font(Typo.dialogTitle).foregroundStyle(Palette.text)
                HStack(alignment: .center, spacing: Gap.m) {
                    AppIcon(path: row.id, name: row.name, size: TileSide.group)
                    VStack(alignment: .leading, spacing: Gap.xs) {
                        Text(row.name.shownName).font(Typo.heading).foregroundStyle(Palette.text)
                        Text(MemoryText.size(row.footprint)).font(Typo.figure).foregroundStyle(Palette.text)
                    }
                    Spacer(minLength: 0)
                }
                .dialogWell()
                Group {
                    if isForce {
                        Label(MemoryText.forceDetail, systemImage: "exclamationmark.triangle").foregroundStyle(Palette.warn)
                    } else {
                        Text(MemoryText.quitDetail).foregroundStyle(Palette.secondary)
                    }
                }
                .font(Typo.body)
                .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    Button("Cancel") { model.cancelDialog() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                } main: {
                    Button { Task { await model.confirmDialog() } } label: { Text(isForce ? "Force Quit" : "Quit") }
                        // What cannot be undone has the red outline; a plain Quit stays the main button.
                        .buttonStyle(PermanentAwareStyle(warning: isForce))
                        .disabled(!model.canConfirm)
                        .accessibilityLabel(isForce ? "Force Quit \(row.name.shownName)" : "Quit \(row.name.shownName)")
                        .accessibilityHint(model.canConfirm ? "" : "Available in a moment")
                }
            }
                    }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}
