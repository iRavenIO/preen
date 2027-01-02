import SwiftUI
import PreenKit

/// The Updates page. Opening it asks nothing: the check starts from its button, or once a day when the person turned
/// that on. Every choice is made by `UpdatesModel` and `AutoUpdates`.
struct UpdatesView: View {
    let model: UpdatesModel
    var auto: AutoUpdates?
    var own: SelfUpdate?
    var reveal: @MainActor (String) -> Void = { FinderReveal.show(path: $0) }
    var openStore: @MainActor () -> Void = { AppStorePage.open() }
    /// Whether the App Store updates its apps by itself; nil when macOS does not say.
    var storeIsAutomatic: Bool? = AppStoreUpdates.automatic()
    @State private var searchFocused = false

    var body: some View {
        VStack(spacing: 0) {
            header
            Scroller {
                LazyVStack(alignment: .leading, spacing: Metrics.rowGap) { content }
                    .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.s)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .disabled(model.question != nil || auto?.asking == true)
        .overlay {
            if let row = model.question { UpdateDialog(model: model, row: row) } else if let auto, auto.asking { AutoUpdatesDialog(auto: auto) }
        }
    }

    private var header: some View {
        @Bindable var model = model
        return ListPageHead(title: UpdatesText.title, lead: auto?.isOn == true ? UpdatesText.leadOn : UpdatesText.lead) {
            if model.checking != nil {
                Button(UpdatesText.cancel) { Task { await model.cancelCheck() } }
                    .buttonStyle(ChipButtonStyle())
                    .accessibilityLabel("Cancel the check")
                    .recordFrame("updates-check-cancel")
            } else {
                Button(UpdatesText.checkButton) { Task { await model.check() } }
                    .buttonStyle(PillButtonStyle(prominent: !model.checked))
                    .disabled(!model.canCheck)
                    .recordFrame("updates-check")
            }
        } tools: {
            if model.checked, !model.rows.isEmpty {
                ListTools {
                } sort: {
                    SortChoice(choices: [ReviewSort.name, .size], chosen: $model.sort)
                } search: {
                    SearchField(prompt: UpdatesText.search, text: $model.query, focus: $searchFocused)
                        .recordFrame("updates-search")
                }
            }
        }
    }

    @ViewBuilder private var content: some View {
        if let gone = model.engineGone {
            StoppedBanner(text: gone, canRestart: model.canRestart) { await model.restart() }
        }
        // A restart of the engine keeps the names, when the rows that said it are gone.
        ForEach(Array(model.lost.enumerated()).filter { _, name in
            !model.rows.contains { $0.name == name && model.results[$0.id]?.state == .unknown }
        }, id: \.offset) { _, name in
            Banner(kind: .warning, text: UpdatesText.unknown(name))
        }
        ForEach(model.leftovers, id: \.path) { leftover($0) }
        if let own { SelfUpdateSection(model: own) }
        if let auto, model.canInstall { AutoUpdatesSection(auto: auto) }
        check
        if model.checked { list }
    }

    private func leftover(_ l: UpdateLeftover) -> some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            Banner(kind: .warning, text: UpdatesText.leftover(l.name))
                .testMark("updates-leftover", l.path)
            UpdatesLine(DisplayText.path(l.path))
            Button(UpdatesText.showInFinder) { reveal(l.path) }
                .buttonStyle(ChipButtonStyle()).fixedSize()
                .accessibilityLabel("\(UpdatesText.showInFinder), the folder of \(l.name.isEmpty ? "an earlier update" : l.name)")
                .recordFrame("updates-leftover-show")
        }
        .padding(.bottom, Gap.s)
    }

    @ViewBuilder private var check: some View {
        if let progress = model.checking {
            let text = UpdatesText.checking(progress.done, of: progress.total)
            UpdatesLine(text).testMark("updates-checking", text)
            if progress.total > 0 {
                ProgressBar(fraction: Double(progress.done) / Double(progress.total)).accessibilityHidden(true)
            }
        } else if !model.checked {
            UpdatesLine(UpdatesText.address, font: Typo.body).testMark("updates-address", "shown")
        }
        if let problem = model.problem {
            UpdatesLine(problem).testMark("updates-problem", problem)
        }
    }

    @ViewBuilder private var list: some View {
        let newer = model.shown(.newer)
        if !model.query.isEmpty, model.rows.allSatisfy({ !model.matches($0) }) {
            UpdatesLine(UpdatesText.noMatch, font: Typo.body).testMark("updates-no-match", "shown")
        }
        if model.rows(.newer).isEmpty {
            let summary = model.emptySummary
            Text(summary).font(Typo.heading).foregroundStyle(Palette.text)
                .fixedSize(horizontal: false, vertical: true)
                .padding(.top, Gap.m)
                .testMark("updates-summary", summary)
        }
        if model.cut { UpdatesLine(UpdatesText.cut) }
        if model.dropped > 0 {
            UpdatesLine(UpdatesText.notShown(model.dropped)).testMark("updates-dropped", "\(model.dropped)")
        }
        if !newer.isEmpty {
            let count = UpdatesText.updates(model.newerCount ?? 0)
            SectionTitle(title: count).padding(.top, Gap.m).testMark("updates-count", count)
            ListCard(newer) { UpdateRowView(model: model, auto: auto, row: $0, reveal: reveal) }
        }
        ForEach(UpdateState.allCases.filter { $0 != .newer }, id: \.self) { group($0) }
    }

    @ViewBuilder private func group(_ state: UpdateState) -> some View {
        let rows = model.shown(state)
        if !rows.isEmpty {
            let open = model.openGroups.contains(state)
            Button { model.toggle(state) } label: {
                HStack(spacing: Gap.s) {
                    Image(systemName: open ? "chevron.down" : "chevron.right").font(Typo.icon(.xs))
                        .frame(width: 14)
                    Text(UpdatesText.groupTitle(state)).font(Typo.heading)
                    Text("\(rows.count)").font(Typo.tag).monospacedDigit()
                    Spacer(minLength: 0)
                }
                .foregroundStyle(Palette.text)
                .contentShape(Rectangle())
            }
            .buttonStyle(PressableStyle())
            .padding(.top, Gap.m)
            .accessibilityLabel("\(UpdatesText.groupTitle(state)), \(UpdatesText.apps(rows.count))")
            .accessibilityValue(open ? "Open" : "Closed")
            .recordFrame("updates-group:\(state.rawValue)")
            UpdatesLine(UpdatesText.groupReason(state))
                .testMark("updates-reason:\(state.rawValue)", "\(rows.count)")
            if state == .store {
                HStack(spacing: Gap.m) {
                    UpdatesLine(AppStoreUpdates.words(storeIsAutomatic)).testMark("updates-store", AppStoreUpdates.words(storeIsAutomatic))
                    Spacer(minLength: Gap.s)
                    Button(AppStoreUpdates.button) { openStore() }
                        .buttonStyle(ChipButtonStyle()).fixedSize()
                        .recordFrame("updates-open-store")
                }
            }
            if open {
                ListCard(rows) { row in
                    HStack(spacing: Gap.m) {
                        Text(row.name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                        Spacer(minLength: Gap.s)
                        Text(row.newVersion.isEmpty ? row.version : UpdatesText.versions(row))
                            .font(Typo.small).foregroundStyle(Palette.secondary).lineLimit(1)
                        if state == .ownUpdater, row.path.hasSuffix(".app") {
                            Button(UpdatesText.showInFinder) { reveal(row.path) }
                                .buttonStyle(ChipButtonStyle()).fixedSize()
                                .accessibilityLabel("Show \(row.name.shownName) in Finder")
                        }
                    }
                    .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
                    .rowCard(interactive: false)
                    .accessibilityElement(children: state == .ownUpdater ? .contain : .combine)
                    .recordFrame("row:\(row.id)")
                }
            }
        }
    }
}

private struct UpdatesLine: View {
    let text: String
    let font: Font
    init(_ text: String, font: Font = Typo.caption) { self.text = text; self.font = font }
    var body: some View {
        Text(text).font(font).foregroundStyle(Palette.secondary).fixedSize(horizontal: false, vertical: true)
    }
}

/// One app with a newer version: what it is, what runs, and what became of it.
private struct UpdateRowView: View {
    let model: UpdatesModel
    let auto: AutoUpdates?
    let row: UpdateRow
    let reveal: @MainActor (String) -> Void

    private var result: UpdateDone? { model.results[row.id] }
    private var run: UpdateRun? { model.running?.id == row.id ? model.running : nil }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.xs) {
            HStack(spacing: Gap.m) {
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(row.name).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1).truncationMode(.middle)
                    Text(facts).font(Typo.small).foregroundStyle(Palette.secondary).monospacedDigit()
                        .fixedSize(horizontal: false, vertical: true)
                }
                .accessibilityElement(children: .combine)
                Spacer(minLength: Gap.s)
                control
            }
            if let run { progress(run) }
            if let line = model.lines[row.id] { ReasonLine(text: line, tier: .note).testMark("update-line:\(row.id)", line) }
            if let result { outcome(result) }
        }
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.cozy)
        .rowCard(interactive: false)
        .recordFrame("row:\(row.id)")
    }

    private var facts: String {
        [UpdatesText.versions(row), row.size.map(Format.size) ?? "", UpdatesText.from(row.source)].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    @ViewBuilder private var control: some View {
        if let run {
            if run.canCancel {
                Button(UpdatesText.cancel) { Task { await model.cancelUpdate() } }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .accessibilityLabel("Cancel the update of \(row.name)")
                    .recordFrame("update-stop:\(row.id)")
            }
        } else if model.offersUpdate(row) {
            if let auto, auto.isOn, auto.includes(row) {
                Button(UpdatesText.leaveOut) { auto.leaveOut(row) }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .accessibilityLabel("Never update \(row.name.shownName) by itself")
                    .recordFrame("update-leave-out:\(row.id)")
            }
            Button(UpdatesText.update) { model.ask(row.id) }
                .buttonStyle(ChipButtonStyle()).fixedSize()
                .disabled(!model.canUpdate(row))
                .accessibilityLabel("\(UpdatesText.update) \(row.name)")
                .recordFrame("update:\(row.id)")
        } else if let result, result.state == .unchanged, UpdatesText.isOnlyInApp(result.reason) {
            Text(UpdatesText.updateInApp).font(Typo.small).foregroundStyle(Palette.secondary).fixedSize()
                .testMark("update-in-app:\(row.id)", UpdatesText.updateInApp)
        }
    }

    @ViewBuilder private func progress(_ run: UpdateRun) -> some View {
        let text = UpdatesText.step(run.step, name: row.name, share: run.share)
        UpdatesLine(text).testMark("update-step:\(row.id)", text)
        if let share = run.share {
            ProgressBar(fraction: Double(share) / 100).accessibilityHidden(true)
        }
    }

    @ViewBuilder private func outcome(_ done: UpdateDone) -> some View {
        switch done.state {
        case .installed:
            let version = done.version.isEmpty ? row.newVersion : done.version
            UpdatesLine(UpdatesText.installed(done, name: row.name, version: version))
                .testMark("update-result:\(row.id)", "installed")
        case .unchanged:
            ReasonLine(text: UpdatesText.unchanged(done.reason, name: row.name)
                       + UpdatesText.openYourself(done, name: row.name), tier: .note)
                .testMark("update-result:\(row.id)", "unchanged")
        case .unknown:
            Banner(kind: .warning, text: UpdatesText.unknown(row.name) + UpdatesText.openYourself(done, name: row.name))
                .testMark("update-result:\(row.id)", "unknown")
        }
        if let line = UpdatesText.unnoted(done) {
            UpdatesLine(line).testMark("update-unnoted:\(row.id)", line)
        }
        HStack(spacing: Gap.s) {
            if done.state == .unchanged, done.reason == "app-management" {
                Button(UpdatesText.openSettings) { PrivacySettings.open("app-management") }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .recordFrame("update-settings:\(row.id)")
            }
            if done.state != .installed, !row.path.isEmpty {
                Button(UpdatesText.showInFinder) { reveal(row.path) }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .accessibilityLabel("Show \(row.name.shownName) in Finder")
                    .recordFrame("update-show:\(row.id)")
            }
        }
    }
}

/// The question before one update. Return presses nothing; Escape is Cancel.
private struct UpdateDialog: View {
    let model: UpdatesModel
    let row: UpdateRow

    /// A very long name is cut in its middle, so that no fact after it is lost.
    private var name: String { DisplayText.path(row.name, limit: 60) }
    /// The yes waits a moment, so that a double click cannot answer the question.
    @State private var armed = false

    var body: some View {
        DialogOverlay(width: 480) {
            VStack(alignment: .leading, spacing: Gap.m) {
                Text(UpdatesText.confirmTitle(name)).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                    .testMark("update-question", row.id)
                VStack(alignment: .leading, spacing: Gap.xs) {
                    fact(UpdatesText.confirmVersions(row))
                    if row.major { fact(UpdatesText.major) }
                    if !row.developer.isEmpty {
                        fact(UpdatesText.developer(DisplayText.path(row.developer, limit: 60)))
                    }
                    if let size = row.size { fact(UpdatesText.downloadSize(Format.size(size))) }
                    fact(UpdatesText.confirmBody(name))
                }
                DialogButtons {
                    Button(UpdatesText.cancel) { model.back() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("update-cancel")
                } main: {
                    Button(UpdatesText.update) { Task { await model.confirm() } }
                        .buttonStyle(PillButtonStyle())
                        .disabled(!armed)
                        .accessibilityLabel("\(UpdatesText.update) \(row.name.shownName)")
                        .recordFrame("update-confirm")
                }
            }
        }
        .task(id: row.id) {
            armed = false
            try? await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000)))
            if !Task.isCancelled { armed = true }
        }
    }

    private func fact(_ text: String) -> some View {
        Text(verbatim: text).font(Typo.body).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
    }
}
