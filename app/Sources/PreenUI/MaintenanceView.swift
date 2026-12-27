import SwiftUI
import PreenKit

/// The Maintenance page. Every choice is made by `MaintenanceModel`; nothing runs until the person presses.
struct MaintenanceView: View {
    let model: MaintenanceModel
    var openMemory: (@MainActor () -> Void)?
    @Environment(\.staticRender) private var staticRender

    var body: some View {
        ZStack {
            screen.disabled(model.question != nil)
            switch model.question {
            case .spotlight: SpotlightQuestion(model: model)
            case .snapshots: SnapshotsConfirmView(model: model)
            case nil: EmptyView()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        // A picture shows the page as it is: it reads nothing.
        .task { if !staticRender { await model.opened() } }
        // A list on screen grows old: the picks are dropped when the engine would no longer take them.
        .task(id: model.loaded && !model.stale && !model.reading) {
            guard model.loaded, !model.stale, !model.reading else { return }
            try? await Task.sleep(for: .seconds(model.secondsLeft + 0.1))
            model.refreshAge()
        }
    }

    private var screen: some View {
        VStack(spacing: 0) {
            content
            if !model.reading, !model.snapshots.isEmpty { SnapshotsBar(model: model) }
        }
    }

    private var content: some View {
        Scroller {
            VStack(alignment: .leading, spacing: Gap.m) {
                PageHead(title: MaintenanceText.title,
                              lead: MaintenanceText.lead) { EmptyView() }
                if let gone = model.engineGone {
                    StoppedBanner(text: gone, canRestart: model.canRestart) { await model.restart() }
                }
                if !model.helperReady {
                    HelperNeeded(text: MaintenanceText.needsHelper, frame: "maintenance-helper",
                                 helper: model.helperModel())
                }
                ListCard(entries, id: \.self) { entry in
                    if let task = entry { TaskCard(model: model, task: task) } else if let openMemory { memory(openMemory) }
                }
                SnapshotsCard(model: model)
            }
            .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.l)
        }
    }

    /// The tasks and, as the last row (nil), the way to Memory.
    private var entries: [MaintenanceTask?] { MaintenanceTask.allCases.map { $0 } + (openMemory == nil ? [] : [nil]) }

    private func memory(_ open: @escaping @MainActor () -> Void) -> some View {
        HStack(spacing: Gap.m) {
            VStack(alignment: .leading, spacing: Gap.xxs) {
                Text(MaintenanceText.memoryTitle).font(Typo.heading).foregroundStyle(Palette.text)
                MaintenanceLine(MaintenanceText.memoryLine)
            }
            Spacer(minLength: 0)
            Button(action: open) { Text(MaintenanceText.memoryButton) }
                .buttonStyle(ChipButtonStyle()).recordFrame("maintenance-memory")
        }
        .padding(Gap.m)
        .accessibilityElement(children: .contain)
    }
}

private struct MaintenanceLine: View {
    let text: String
    var color = Palette.secondary

    init(_ text: String, color: Color = Palette.secondary) { self.text = text; self.color = color }

    var body: some View {
        Text(text).font(Typo.caption).foregroundStyle(color).fixedSize(horizontal: false, vertical: true)
    }
}

private struct MaintenanceBusy: View {
    let text: String

    var body: some View {
        HStack(spacing: Gap.s) {
            Spinner().scaleEffect(0.4).frame(width: 20, height: 20).accessibilityHidden(true)
            MaintenanceLine(text)
        }
    }
}

/// One task: what it does and when it ran last, with its button at the right.
private struct TaskCard: View {
    let model: MaintenanceModel
    let task: MaintenanceTask

    var body: some View {
        HStack(alignment: .center, spacing: Gap.m) {
            words
            Spacer(minLength: Gap.s)
            control
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
    }

    private var words: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(MaintenanceText.name(task)).font(Typo.heading).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            Text(MaintenanceText.what(task)).font(Typo.body).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
            MaintenanceLine("\(MaintenanceText.helps(task)) \(MaintenanceText.takes(task))")
            MaintenanceLine(MaintenanceText.lastRun(model.lastRun(task)))
            if task == .spotlight, let reason = model.spotlightReason { MaintenanceLine(reason) }
            if let line = model.lines[task] { ReasonLine(text: line) }
            if let result = model.results[task] {
                if result.state == .failed {
                    ReasonLine(text: result.message, tier: .failed)
                } else {
                    Text(result.message).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    @ViewBuilder private var control: some View {
        if model.running == task {
            MaintenanceBusy(text: MaintenanceText.running).fixedSize()
        } else {
            Button { Task { await model.run(task) } } label: { Text(MaintenanceText.button(task)) }
                .buttonStyle(ChipButtonStyle()).fixedSize()
                .disabled(!model.canRun(task))
                .recordFrame("maintenance-\(task.rawValue)")
        }
    }
}

/// The main action of the page: delete the ticked snapshots, or stop a delete that runs.
private struct SnapshotsBar: View {
    let model: MaintenanceModel

    var body: some View {
        BottomBar(first: MaintenanceText.chosen(model.picked.count)) {
            if model.deleting {
                Button { Task { await model.cancel() } } label: { Text(MaintenanceText.stop) }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .disabled(model.stopping)
                    .recordFrame("snapshots-stop")
            } else {
                Button { model.askDelete() } label: { Text(MaintenanceText.deleteButton(model.picked.count)) }
                    .buttonStyle(PillButtonStyle())
                    .disabled(!model.canDelete)
                    .recordFrame("snapshots-delete")
            }
        }
    }
}

private struct SnapshotsCard: View {
    let model: MaintenanceModel
    @State private var query = ""
    @State private var newestFirst = true

    private var shown: [LocalSnapshot] {
        let words = query.trimmingCharacters(in: .whitespaces)
        let found = words.isEmpty ? model.snapshots
            : model.snapshots.filter { MaintenanceText.date($0.date).localizedCaseInsensitiveContains(words) }
        return found.sorted { newestFirst ? $0.date > $1.date : $0.date < $1.date }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            Text(MaintenanceText.snapshotsTitle).font(Typo.heading).foregroundStyle(Palette.text)
                .accessibilityAddTraits(.isHeader)
            MaintenanceLine(MaintenanceText.snapshotsIntro)
            if let rows = model.report { report(rows) }
            if let line = model.snapshotLine { ReasonLine(text: line) }
            if model.reading {
                MaintenanceBusy(text: MaintenanceText.reading)
            } else {
                list
            }
        }
        .padding(Gap.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .tile()
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private var list: some View {
        if !model.note.isEmpty {
            MaintenanceLine(model.note)
        } else if model.loaded, model.snapshots.isEmpty {
            MaintenanceLine(MaintenanceText.noSnapshots)
        }
        if !model.snapshots.isEmpty {
            MaintenanceLine(MaintenanceText.limit)
            ListTools {
            } sort: {
                SortChoice(choices: [true, false], chosen: $newestFirst) {
                    $0 ? MaintenanceText.newestFirst : MaintenanceText.oldestFirst
                }
            } search: {
                SearchField(prompt: MaintenanceText.searchPrompt, text: $query).recordFrame("snapshots-search")
            }
            if shown.isEmpty { MaintenanceLine(MaintenanceText.noMatch) }
            ListCard(shown, bare: true) { SnapshotRow(model: model, snapshot: $0) }
                .padding(.horizontal, -Gap.s)
        }
        if model.stale { MaintenanceLine(MaintenanceText.tooOld) }
        if model.deleting {
            MaintenanceBusy(text: MaintenanceText.deleting)
        } else if model.stale || !model.loaded || !model.note.isEmpty {
            Button { Task { await model.load() } } label: { Text(MaintenanceText.listAgain) }
                .buttonStyle(ChipButtonStyle())
                .disabled(model.isBusy)
                .recordFrame("snapshots-again")
        }
    }

    private func report(_ rows: [SnapshotsDeleteDone.Row]) -> some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Text(MaintenanceText.summary(gone: rows.filter { $0.state == .gone }.count, of: rows.count))
                .font(Typo.bodyMedium).foregroundStyle(Palette.text)
            LazyVStack(alignment: .leading, spacing: Gap.xs) {
                ForEach(rows) { r in
                    ResultRow(tier: r.state == .gone ? .done : r.state == .stillThere ? .failed : .note,
                              name: MaintenanceText.date(r.date), line: MaintenanceText.result(r))
                }
            }
            // The step a result names has its button beside it.
            if rows.contains(where: { $0.state != .gone }) && !(model.stale || !model.loaded || !model.note.isEmpty) {
                Button { Task { await model.load() } } label: { Text(MaintenanceText.listAgain) }
                    .buttonStyle(ChipButtonStyle())
                    .disabled(model.isBusy)
                    .recordFrame("snapshots-again-result")
            }
        }
        .recordFrame("snapshots-report")
    }
}

private struct SnapshotRow: View {
    let model: MaintenanceModel
    let snapshot: LocalSnapshot

    var body: some View {
        let on = model.picked.contains(snapshot.id)
        let date = MaintenanceText.date(snapshot.date)
        HStack(spacing: Gap.s) {
            TickButton(state: on ? .on : .off, enabled: model.canPick, label: date,
                       value: on ? "selected" : "not selected") { model.toggle(snapshot.id) }
            Text(date).font(Typo.body).foregroundStyle(Palette.text).accessibilityHidden(true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.s)
        .rowCard(interactive: model.canPick)
        .rowTap(enabled: model.canPick) { model.toggle(snapshot.id) }
    }
}

/// The question before Spotlight builds its index again. Nothing is lost, so it stays calm.
private struct SpotlightQuestion: View {
    let model: MaintenanceModel

    var body: some View {
        DialogOverlay(width: 480) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(MaintenanceText.spotlightTitle).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                Text(MaintenanceText.spotlightWarning).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    Button("Back") { model.back() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .disabled(model.asking)
                        .dialogFirstFocus()
                        .recordFrame("spotlight-back")
                } main: {
                    Button { Task { await model.rebuildSpotlight() } } label: { Text(MaintenanceText.spotlightYes) }
                        .buttonStyle(PillButtonStyle())
                        .disabled(model.asking)
                        .recordFrame("spotlight-yes")
                }
            }
        }
    }
}

/// The question before snapshots are deleted: every date, what is lost, and the one button.
struct SnapshotsConfirmView: View {
    let model: MaintenanceModel

    var body: some View {
        let picked = model.pickedSnapshots
        DialogOverlay(width: 560) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(MaintenanceText.confirmTitle(picked.count)).font(Typo.dialogTitle).foregroundStyle(Palette.text).accessibilityAddTraits(.isHeader)
                    .fixedSize(horizontal: false, vertical: true)
                Scroller {
                    VStack(alignment: .leading, spacing: Gap.xxs) {
                        ForEach(picked) { s in
                            Text(MaintenanceText.date(s.date)).font(Typo.bodyMedium).foregroundStyle(Palette.text)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    }
                }
                .frame(height: min(CGFloat(picked.count) * 20, 200))
                Banner(kind: .warning, text: MaintenanceText.noUndo)
                Text(MaintenanceText.everyDisk).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                DialogButtons {
                    // Back is the cancel key. There is no default key: Return answers nothing here.
                    Button("Back") { model.back() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .disabled(model.asking)
                        .dialogFirstFocus()
                        .recordFrame("snapshots-confirm-back")
                } main: {
                    Button { Task { await model.delete() } } label: { Text(MaintenanceText.deleteButton(picked.count)) }
                        .buttonStyle(DestructiveButtonStyle())
                        .disabled(!model.armed || model.asking)
                        .accessibilityHint(model.armed ? "" : "Available in a moment")
                        .recordFrame("snapshots-confirm")
                }
            }
        }
        .task {
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 20))
            model.refreshArming()
        }
    }
}
