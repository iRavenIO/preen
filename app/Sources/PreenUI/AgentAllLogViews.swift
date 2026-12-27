import AppKit
import SwiftUI
import PreenKit

// The page Log. It draws what `AgentAllLogModel` says and decides nothing. Every text an agent wrote is drawn
// verbatim.

private struct AgentSaveChooserKey: EnvironmentKey {
    static let defaultValue: @MainActor @Sendable (String) -> String? = { name in
        let panel = NSSavePanel()
        panel.nameFieldStringValue = name
        panel.canCreateDirectories = true
        guard panel.runModal() == .OK, let url = panel.url else { return nil }
        return (url.path as NSString).standardizingPath
    }
}

extension EnvironmentValues {
    /// Asks where to save; nil when the person cancels. A test gives its own, so that no panel opens.
    var agentSaveChooser: @MainActor @Sendable (String) -> String? {
        get { self[AgentSaveChooserKey.self] }
        set { self[AgentSaveChooserKey.self] = newValue }
    }
}

struct AgentAllLogPage: View {
    let app: AppModel
    let log: AgentLogModel
    let model: AgentAllLogModel
    /// A narrow page: one button for the four filters, and the reason of a high risk on a line of its own. Given from
    /// outside, so that the page is never drawn wide first.
    let narrow: Bool

    @Environment(\.agentSaveChooser) private var choose
    @Environment(\.renderNow) private var renderNow
    @State private var query = ""
    @State private var searchFocused = false
    @State private var focusToken = 0

    static let narrowBelow: CGFloat = 800

    private static let kinds = ["command", "file_read", "file_change", "web", "tool_server", "helper_agent",
                                "question", "other"]
    private static let results = ["open", "done", "failed", "refused"]

    private var sheetOpen: Bool { model.selectedID != nil }

    var body: some View {
        ZStack {
            VStack(alignment: .leading, spacing: Gap.sm) {
                header
                filters
                if model.time == .at { momentRow }
                notes
                content
            }
            .padding(.horizontal, Metrics.pageEdge).padding(.top, Gap.l).padding(.bottom, Gap.m)
            .disabled(sheetOpen)
            .accessibilityHidden(sheetOpen)
            if sheetOpen {
                AgentStepSheet(model: model, showInTimeline: { showInTimeline() })
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .task {
            focusToken += 1
            await model.appeared()
        }
        .onDisappear { model.disappeared() }
        .onChange(of: query) { _, new in if new != model.text { Task { await model.setText(new) } } }
        .onChange(of: model.text, initial: true) { _, new in if new != query { query = new } }
        // The keyboard comes back to the list when the sheet closes.
        .onChange(of: sheetOpen) { _, open in if !open { focusToken += 1 } }
    }

    private func showInTimeline() {
        guard let target = model.target else { return }
        model.closeDetail()
        log.session.want(target.ref, step: target.id, at: target.time)
        app.agentsRunShown = target.ref
        app.agentsPage = .sessions
    }

    private var header: some View {
        PageHead(title: AgentLogText.logPage, lead: AgentLogText.logPageLine) {
            if let state = log.state, state.on {
                saveMenu
                RecordMenu(model: log, state: state)
            }
        }
    }

    private var saveMenu: some View {
        AgentMenu(AgentLogText.save, action: true) {
            Button(AgentLogText.saveAsText) { save("text") }
            Button(AgentLogText.saveAsJSON) { save("json") }
            Divider()
            Text(AgentLogText.saveMasked)
        }
        .disabled(model.saving)
        .help(AgentLogText.saveMasked)
        .recordFrame("log-save")
    }

    private func save(_ format: String) {
        Task { await Self.save(format, of: model, now: renderNow ?? Date(), choose: choose) }
    }

    /// What an item of the menu Save does: asks for a place, then writes there.
    static func save(_ format: String, of model: AgentAllLogModel, now: Date,
                     choose: @MainActor (String) -> String?) async {
        guard let path = choose(AgentLogText.logFileName(now, format: format, calendar: model.calendar)) else { return }
        await model.save(format: format, to: path)
    }

    // MARK: Filters

    private var search: some View {
        SearchField(prompt: AgentLogText.search, text: $query, focus: $searchFocused)
            .frame(minWidth: 150, maxWidth: 290)
            .recordFrame("log-search")
    }

    private var times: some View {
        SegmentedGroup {
            ForEach(AgentTimeFilter.allCases) { t in
                ChipChoice(title: AgentLogText.timeFilter(t), chosen: model.time == .preset(t)) {
                    Task { await model.setTime(.preset(t)) }
                }
                .recordFrame("log-time-\(t.rawValue)")
            }
            ChipChoice(title: AgentLogText.atATime, chosen: model.time == .at) { Task { await model.setTime(.at) } }
                .recordFrame("log-time-at")
        }
        .fixedSize()
    }

    @ViewBuilder private func menu(_ label: String, name: String, all: String, values: [String], word: @escaping (String) -> String,
                                   pick: @escaping @MainActor (String) async -> Void) -> some View {
        let items = Group {
            Button(all) { Task { await pick("") } }
            ForEach(values, id: \.self) { value in
                Button { Task { await pick(value) } } label: { Text(verbatim: word(value)) }
            }
        }
        // In the one menu of a narrow page each filter is a menu that says what it is set to.
        if narrow { Menu { items } label: { Text(verbatim: label) } } else { AgentMenu(label) { items }.recordFrame(name) }
    }

    private var chosenFilters: Int { [model.agent, model.project, model.kind, model.result].filter { !$0.isEmpty }.count }

    private var oneMenu: some View {
        let words = AgentLogText.filterMenu(chosenFilters)
        return AgentMenu(words) { menuItems }.recordFrame("log-filter").testMark("log-filter", words)
    }

    private var menus: some View { HStack(spacing: Gap.s) { menuItems } }

    private var menuItems: some View {
        Group {
            menu(model.agent.isEmpty ? AgentLogText.allAgents : AgentLogText.line(model.agent, limit: 24),
                 name: "log-agent", all: AgentLogText.allAgents, values: model.agents,
                 word: { AgentLogText.line($0) }) { await model.setAgent($0) }
            menu(model.project.isEmpty ? AgentLogText.allProjects
                    : AgentLogText.line((model.project as NSString).lastPathComponent, limit: 24),
                 name: "log-project", all: AgentLogText.allProjects, values: Array(model.projects.prefix(50)),
                 word: { AgentLogText.line($0, limit: 80) }) { await model.setProject($0) }
            menu(model.kind.isEmpty ? AgentLogText.allKinds : AgentLogText.stepKind(model.kind),
                 name: "log-kind", all: AgentLogText.allKinds, values: Self.kinds,
                 word: { $0 == "other" ? "Other" : AgentLogText.stepKind($0) }) { await model.setKind($0) }
            menu(model.result.isEmpty ? AgentLogText.allResults : AgentLogText.resultName(model.result),
                 name: "log-result", all: AgentLogText.allResults, values: Self.results,
                 word: { AgentLogText.resultName($0) }) { await model.setResult($0) }
        }
    }

    private var chips: some View {
        HStack(spacing: Gap.s) {
            AgentFilterChip(title: AgentLogText.alsoInOutputs, on: model.inOutputs, name: "log-outputs") {
                Task { await model.setInOutputs(!model.inOutputs) }
            }
            AgentFilterChip(title: AgentLogText.needsALook, on: model.needsLook, name: "log-look") {
                Task { await model.setNeedsLook(!model.needsLook) }
            }
            if model.filtered {
                Button(AgentLogText.clearFilters) { Task { await model.clearFilters() } }
                    .buttonStyle(ChipButtonStyle()).fixedSize().recordFrame("log-clear-filters")
            }
        }
    }

    private var filters: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            if narrow {
                HStack(spacing: Gap.s) { times; oneMenu }
            } else {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: Gap.s) { times; menus }
                    VStack(alignment: .leading, spacing: Gap.s) { times; menus }
                }
            }
            HStack(spacing: Gap.s) { chips; Spacer(minLength: Gap.s); search }
        }
    }

    private var momentRow: some View {
        HStack(spacing: Gap.s) {
            DatePicker(AgentLogText.atATimeField,
                       selection: Binding(get: { model.moment }, set: { d in Task { await model.setMoment(d) } }),
                       displayedComponents: [.date, .hourAndMinute])
                .datePickerStyle(.field).labelsHidden().fixedSize()
                .recordFrame("log-moment")
            SegmentedGroup {
                ForEach(AgentLogAround.allCases) { a in
                    ChipChoice(title: AgentLogText.around(a), chosen: model.around == a) {
                        Task { await model.setAround(a) }
                    }
                    .recordFrame("log-around-\(a.rawValue)")
                }
            }
            .fixedSize()
        }
    }

    // MARK: The list

    @ViewBuilder private var notes: some View {
        if model.state == .rows {
            if let failure = model.failure { quiet(failure, mark: "log-failure") }
            if model.cut { quiet(AgentLogText.searchRanOut, mark: "log-cut") }
            if model.capped { quiet(AgentLogText.narrowForOlder, mark: "log-capped") }
        }
        if model.unreadable > 0 { quiet(AgentLogText.unreadableLines(model.unreadable), mark: "log-unreadable") }
        if let line = log.line { quiet(line, mark: "log-refused") }
        if let line = model.savedLine { quiet(line, mark: "log-saved") }
    }

    private func quiet(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
            .testMark(mark, text)
    }

    @ViewBuilder private var content: some View {
        switch model.state {
        case .rows: AgentLogRows(model: model, sheetOpen: sheetOpen, focusToken: focusToken, narrow: narrow)
        case .loading: note(AgentLogText.loading, nil)
        case .logOff: note(AgentLogText.logOff, AgentNoteSymbol.off)
        case .empty: note(AgentLogText.noActions, AgentNoteSymbol.list)
        case .cleared: note(AgentLogText.cleared, AgentNoteSymbol.list)
        case .noAgents: note(AgentLogText.noAgents, AgentNoteSymbol.list)
        case .nothingForFilter: note(AgentLogText.noActionsForFilter, AgentNoteSymbol.filter)
        case .cut:
            note(AgentLogText.searchRanOut, AgentNoteSymbol.filter) {
                if model.hasMore {
                    Button(AgentLogText.showOlder) { Task { await model.loadMore() } }
                        .buttonStyle(PillButtonStyle(prominent: false))
                        .recordFrame("log-older")
                }
            }
        case .failed(let message):
            note(message, AgentNoteSymbol.failed) {
                Button(AgentLogText.tryAgain) { Task { await model.retry() } }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("log-retry")
            }
        }
    }

    private func note(_ text: String, _ symbol: String?,
                      @ViewBuilder button: () -> some View = { EmptyView() }) -> some View {
        AgentNote(text, symbol: symbol, mark: "log-note", action: button)
    }
}

/// The list alone, so that a new action draws it and not the whole page.
private struct AgentLogRows: View {
    let model: AgentAllLogModel
    /// The sheet is over the list: the keys are not for it.
    let sheetOpen: Bool
    let focusToken: Int
    let narrow: Bool

    /// A line of the list; in a narrow one the reason of a high risk has a line of its own, as high as the others.
    private enum Line: Identifiable, Equatable {
        case day(Date), row(String), reason(String)
        var id: String {
            switch self {
            case .day(let d): "day:\(d.timeIntervalSince1970)"
            case .row(let id): "row:" + id
            case .reason(let id): "reason:" + id
            }
        }
    }

    private var lines: [Line] {
        model.lines.flatMap { line -> [Line] in
            switch line {
            case .day(let d): return [.day(d)]
            case .row(let id):
                guard narrow, let row = model.row(id), row.high, !row.reason.isEmpty else { return [.row(id)] }
                return [.row(id), .reason(id)]
            }
        }
    }

    @Environment(\.renderNow) private var renderNow
    @State private var chosen: String?
    @State private var jump = AgentRunPage.Jump()
    @State private var ringed = false

    private func open(_ id: String) {
        chosen = id
        Task { await model.select(id) }
    }

    private func move(_ key: AgentKey) {
        let ids = model.rowIDs
        guard !ids.isEmpty, !sheetOpen else { return }
        let at = chosen.flatMap { ids.firstIndex(of: $0) }
        switch key {
        case .up, .down:
            let next = at.map { min(ids.count - 1, max(0, $0 + (key == .down ? 1 : -1))) } ?? 0
            chosen = ids[next]
            jump = AgentRunPage.Jump(id: ids[next], count: jump.count + 1)
        case .enter:
            if let at { open(ids[at]) }
        case .left, .right:
            break
        }
    }

    var body: some View {
        let lines = lines
        return AgentLineList(total: lines.count, jump: jump, anchor: nil,
                             place: { id in lines.firstIndex(of: .row(id)) },
                             onTop: { top in Task { await model.setAtTop(top) } }) { range in
            ForEach(lines[range]) { line in
                switch line {
                case .day(let day):
                    AgentDayLine(text: AgentLogText.dayHeading(day, now: renderNow ?? Date(), calendar: model.calendar))
                case .row(let id):
                    AgentLogRowView(model: model, id: id, chosen: ringed && chosen == id, narrow: narrow) { open(id) }
                case .reason(let id):
                    AgentLogReasonLine(text: model.row(id)?.reason ?? "", id: id) { open(id) }
                }
            }
        } foot: {
            if model.loadingMore {
                Text(AgentLogText.older).font(Typo.caption).foregroundStyle(Palette.secondary)
                    .frame(maxWidth: .infinity).frame(height: AgentStepRowView.height)
            }
        } over: { toTop in
            if let pill = model.pill {
                Button {
                    Task {
                        await model.showNew()
                        toTop()
                    }
                } label: { Text(verbatim: pill) }
                .buttonStyle(PillButtonStyle(prominent: false))
                // It floats over the rows, so it has a solid ground.
                .background(Capsule().fill(Palette.surfaceDialog))
                .overlay(Capsule().strokeBorder(Palette.hairline, lineWidth: 1))
                .padding(.top, Gap.xs)
                .recordFrame("log-pill")
                .testMark("log-pill", pill)
            }
        }
        .background(KeyCatcher(focusToken: focusToken, onKey: { move($0) }, onFocus: { ringed = $0 }))
        .agentCard(lines: lines.count)
        .frame(minHeight: 90)
        .recordFrame("log-list")
        .testMark("log-count", "\(model.count)")
        .testMark("log-chosen", chosen ?? "")
    }
}

/// Why an action is of high risk, in the full width under its row.
struct AgentLogReasonLine: View {
    let text, id: String
    let open: @MainActor () -> Void

    var body: some View {
        Button(action: open) {
            HStack(spacing: Gap.tight) {
                Image(systemName: AgentRisk.high.symbol).font(Typo.icon(.s)).foregroundStyle(AgentRisk.high.colour)
                AgentLogCardView.agentText(text).font(Typo.caption).foregroundStyle(Palette.bad).lineLimit(1).truncationMode(.tail)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, Gap.xs).frame(height: AgentStepRowView.height).contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .help(Text(verbatim: text))
        // The row above says it already.
        .accessibilityHidden(true)
        .recordFrame("log-reason:\(id)").testMark("log-reason:\(id)", text)
    }
}

/// The line where the day changes.
struct AgentDayLine: View {
    let text: String

    var body: some View {
        Text(verbatim: text).font(Typo.captionStrong).foregroundStyle(Palette.secondary)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Gap.xs)
            .frame(height: AgentStepRowView.height)
            .accessibilityAddTraits(.isHeader)
            .testMark("log-day:\(text)", text)
    }
}

/// One action on one line.
struct AgentLogRowView: View {
    let model: AgentAllLogModel
    let id: String
    let chosen: Bool
    var narrow = false
    let open: @MainActor () -> Void
    @State private var hover = false

    var body: some View {
        let row = model.row(id)
        Button(action: open) {
            HStack(spacing: Gap.sm) {
                if let row { content(row) } else { Spacer(minLength: 0) }
            }
            .padding(.horizontal, Gap.xs)
            .frame(height: AgentStepRowView.height)
            .background(RoundedRectangle(cornerRadius: Radius.status).fill(chosen ? Palette.chosen : hover ? Palette.rowHover : .clear))
            .overlay(alignment: .top) { Palette.hairline.frame(height: 1) }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .focusEffectDisabled()
        .onHover { hover = $0 }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: row.map(Self.spoken) ?? ""))
        .accessibilityAddTraits(chosen ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { open() }
        .onAppear { Task { await model.rowAppeared(id) } }
        .recordFrame("log-row:\(id)")
        .testMark("log-row:\(id)", row.map(Self.spoken) ?? "")
    }

    static func spoken(_ row: AgentAllLogRow) -> String {
        [row.time.map { AgentLogText.clock($0) } ?? "", row.agent, row.project, row.kind, row.text,
         row.high ? AgentLogText.highRisk.lowercased() : "", row.trailing, row.reason].filter { !$0.isEmpty }.joined(separator: ", ")
    }

    private func content(_ row: AgentAllLogRow) -> some View {
        AgentLineCells(time: row.time, kind: row.kind, rawKind: row.rawKind, text: row.text, failed: row.failed,
                       high: row.high, reason: narrow && row.high ? "" : row.reason, trailing: row.trailing) {
            Text(verbatim: row.agent).font(Typo.caption).foregroundStyle(Palette.text).lineLimit(1)
                .frame(width: 76, alignment: .leading)
            Text(verbatim: row.project).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                .truncationMode(.middle).frame(width: 76, alignment: .leading)
                .help(Text(verbatim: row.projectPath))
        }
    }
}
