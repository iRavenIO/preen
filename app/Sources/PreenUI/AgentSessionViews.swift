import SwiftUI
import PreenKit

// The page of one session: head, tabs, and on the Timeline the lanes and the list of steps. It draws what `AgentSessionModel` says and decides
// nothing. Every text an agent wrote is drawn verbatim.

struct AgentRunPage: View {
    let app: AppModel
    let model: AgentSessionModel
    let ref: AgentLogSessionRef
    /// A narrow page, given from outside as the Log's is.
    var narrow = false

    @State private var chosen: ChosenMark?
    @State private var highlighted: String?
    @State private var jump = Jump()
    @State private var query = ""
    @State private var searchFocused = false
    @State private var wide = false
    /// A window with little height: the head and the lanes shrink, so that at least five steps are seen.
    @State private var low = false

    /// A request to scroll; the count makes the same row twice two requests.
    struct Jump: Equatable {
        var id = ""
        var count = 0
    }

    static let lowHeight: CGFloat = 660

    private var sheetOpen: Bool { model.selectedID != nil || model.programsPage.openedID != nil }
    /// The model still holds another session until `open` has run.
    private var shown: Bool { model.ref == ref }

    var body: some View {
        ZStack {
            VStack(alignment: .leading, spacing: low ? Gap.xs : Gap.s) {
                content
            }
            .padding(.horizontal, Metrics.pageEdge).pageTop().padding(.bottom, Gap.s)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            .background(GeometryReader { g in
                Color.clear.onChange(of: g.size.height < Self.lowHeight, initial: true) { _, is_ in low = is_ }
            })
            .disabled(sheetOpen)
            .accessibilityHidden(sheetOpen)
            if model.selectedID != nil { AgentStepSheet(model: model) }
            if model.programsPage.openedID != nil {
                AgentProgramSheet(model: model.programsPage, showInTimeline: showStep)
            }
        }
        .onDisappear { control?.left(AgentControlKey(ref)) }
        .onChange(of: ref) { old, _ in control?.left(AgentControlKey(old)) }
        .task(id: Opening(ref: ref, wants: model.wants)) {
            // From the Log the session opens anew, so that no filter or span hides the step.
            if let wanted = model.takeWanted(ref) {
                chosen = nil; highlighted = nil; query = ""
                await model.open(ref)
                let row = await model.reveal(step: wanted.id, at: wanted.time)
                // The list has to be there before it is told to move.
                try? await Task.sleep(for: .milliseconds(60))
                if let row { show(row: row) }
            } else if model.ref != ref {
                chosen = nil; highlighted = nil; query = ""
                await model.open(ref)
            } else {
                await model.appeared()
            }
        }
        .onDisappear { model.disappeared() }
        .onChange(of: query) { _, new in
            guard new != model.filter.text else { return }
            var f = model.filter
            f.text = new
            Task { await model.setFilter(f) }
        }
        .onChange(of: model.filter.text, initial: true) { _, new in if new != query { query = new } }
    }

    private struct Opening: Equatable {
        var ref: AgentLogSessionRef
        var wants: Int
    }

    private var back: some View {
        Button { app.agentsRunShown = nil } label: {
            Label(AgentLogText.sessionsPage, systemImage: "chevron.left")
        }
        .buttonStyle(ChipButtonStyle())
        .fixedSize()
        // Escape closes the sheet first, and empties a search field first.
        .keyboardShortcut(sheetOpen || searchFocused ? nil : KeyboardShortcut.cancelAction)
        .background {
            Button("") { app.agentsRunShown = nil }
                .keyboardShortcut("[", modifiers: .command)
                .opacity(0).accessibilityHidden(true).allowsHitTesting(false)
        }
        .recordFrame("session-back")
    }

    @ViewBuilder private var content: some View {
        let phase = shown ? model.phase : .loading
        switch phase {
        case .ready:
            if let head = model.head { page(head) }
        case .none, .loading: note(AgentLogText.loading, nil)
        case .logOff: note(AgentLogText.logOff, AgentNoteSymbol.off)
        case .cleared: note(AgentLogText.cleared, AgentNoteSymbol.list)
        case .gone: note(AgentLogText.runGone, AgentNoteSymbol.gone)
        case .failed(let message):
            note(message, AgentNoteSymbol.failed) {
                Button(AgentLogText.tryAgain) { Task { await model.retry() } }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("session-retry")
            }
        }
    }

    @ViewBuilder private func note(_ text: String, _ symbol: String?,
                                   @ViewBuilder button: () -> some View = { EmptyView() }) -> some View {
        HStack { back; Spacer() }
        AgentNote(text, symbol: symbol, mark: "session-note", action: button)
    }

    @ViewBuilder private func page(_ head: AgentSessionHead) -> some View {
        heading(head)
        controlLines(head)
        // The groups stand apart; a low window keeps the room for the steps.
        figures(head.figures).padding(.top, low ? 0 : Gap.s)
        if let line = model.line, line != nothingRead { quiet(line, mark: "session-line") }
        if head.helpersCut { quiet(AgentLogText.helpersCut, mark: "session-helpers-cut") }
        tabs.padding(.top, low ? 0 : Gap.m).padding(.bottom, low ? 0 : Gap.s)
        switch model.tab {
        case .timeline: timeline
        case .tokens:
            spanRow
            AgentTokensPage(model: model, showHelper: showHelper)
        case .files:
            spanRow
            AgentFilesPage(model: model, searchFocused: $searchFocused)
        case .programs:
            spanRow
            AgentProgramsPage(model: model, searchFocused: $searchFocused)
        }
    }

    private var tabs: some View {
        HStack {
            SegmentedGroup {
                ForEach(AgentSessionTab.allCases, id: \.self) { tab in
                    let title = switch tab {
                    case .timeline: AgentLogText.timelinePage
                    case .tokens: AgentLogText.tokensPage
                    case .files: AgentLogText.filesTab
                    case .programs: AgentLogText.programsTab
                    }
                    ChipChoice(title: title, chosen: model.tab == tab) { model.show(tab) }
                        .recordFrame("session-tab-\(tab.rawValue)")
                        .testMark("session-tab-\(tab.rawValue)", model.tab == tab ? "chosen" : "")
                }
            }
            .fixedSize()
            Spacer()
            if low, model.tab == .timeline { AgentLanesMenu(model: model) }
        }
    }

    /// The steps could not be read and the lanes hold nothing: the error is said once, in place of an empty chart.
    private var nothingRead: String? {
        guard model.tab == .timeline, model.layout.marks.isEmpty, case .failed(let why) = model.stepsState else { return nil }
        return why
    }

    @ViewBuilder private var timeline: some View {
        if let why = nothingRead {
            EmptyState(symbol: "exclamationmark.triangle", title: why, button: AgentLogText.tryAgain, mark: "steps-note") {
                Task { await model.retry() }
            }
        } else {
            AgentLanesCard(model: model, chosen: $chosen, low: low) { show(row: $0) }
            filters
            if !model.filter.path.isEmpty { pathChip }
            if model.searchCut { quiet(AgentLogText.searchCut, mark: "session-search-cut") }
            list
        }
    }

    private func show(row id: String) {
        highlighted = id
        jump = Jump(id: id, count: jump.count + 1)
    }

    /// The same way as a click on the helper's mark in the lanes.
    private func showHelper(_ session: String) {
        guard let index = model.markIndex(helper: session) else { return }
        model.show(.timeline)
        Task {
            let row = await model.reveal(mark: index)
            // The list has to be there before it is told to move.
            try? await Task.sleep(for: .milliseconds(60))
            if let row { show(row: row) }
        }
    }

    /// From a program to the action that explains it.
    private func showStep(_ program: AgentLogProgram) {
        model.programsPage.closeDetails()
        Task {
            let row = await model.showInTimeline(step: program.action, at: program.start)
            // The list has to be there before it is told to move.
            try? await Task.sleep(for: .milliseconds(60))
            if let row { show(row: row) }
        }
    }

    /// The line of a chosen span, on the pages that have no lanes to say it.
    @ViewBuilder private var spanRow: some View {
        if let line = model.spanLine() {
            HStack(spacing: Gap.s) {
                Text(verbatim: line).font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.text)
                    .lineLimit(1).fixedSize().testMark("page-span", line)
                Button(AgentLogText.showAll) { Task { await model.showAll() } }
                    .buttonStyle(ChipButtonStyle()).fixedSize().recordFrame("page-show-all")
                Spacer(minLength: 0)
            }
        }
    }

    private var pathChip: some View {
        let path = model.filter.path
        let name = AgentLogText.line((path as NSString).lastPathComponent, limit: 60)
        return HStack {
            Button { change { $0.path = "" } } label: {
                HStack(spacing: Gap.tight) {
                    AgentLogCardView.agentText(name).lineLimit(1)
                    Image(systemName: "xmark").accessibilityHidden(true)
                }
            }
            .buttonStyle(ChipButtonStyle())
            .help(Text(verbatim: AgentLogText.line(path, limit: 1024)))
            .accessibilityLabel(Text(verbatim: "\(name). \(AgentLogText.removeFileFilter)"))
            .recordFrame("session-path-clear")
            .testMark("session-path", name)
            Spacer(minLength: 0)
        }
    }

    private func heading(_ head: AgentSessionHead) -> some View {
        HStack(alignment: .center, spacing: Gap.sm) {
            back
            VStack(alignment: .leading, spacing: 0) {
                AgentLogCardView.agentText(head.title).font(Typo.dialogTitle).foregroundStyle(Palette.text).lineLimit(1)
                    .help(Text(verbatim: head.title))
                    .accessibilityAddTraits(.isHeader)
                    .testMark("session-title", head.title)
                HStack(spacing: Gap.s) {
                    Text(verbatim: [head.agent, head.project].filter { !$0.isEmpty }.joined(separator: " · "))
                        .lineLimit(1).truncationMode(.middle).layoutPriority(1).help(Text(verbatim: head.projectPath))
                    if paused(head) {
                        AgentStateWords(word: AgentControlText.paused, working: false, paused: true)
                            .testMark("agent-chip", AgentControlText.paused)
                    } else {
                        // The words of a read from before the session went on.
                        let word = head.paused ? AgentLogText.state(working: head.working) : head.state
                        AgentStateWords(word: word, working: head.working)
                    }
                    if isCut(head) {
                        AgentSignWords(symbol: "wifi.slash", words: AgentControlText.cutChip, colour: Palette.text)
                            .testMark("agent-cut-chip", AgentControlText.cutChip)
                    }
                    if let start = head.start {
                        // The day goes first when the line is narrow.
                        ViewThatFits(in: .horizontal) {
                            Text(verbatim: "started " + AgentLogText.dayAndTime(start)).fixedSize()
                            Text(verbatim: AgentLogText.clock(start, date: true)).fixedSize()
                            Color.clear.frame(width: 0, height: 1)
                        }
                    }
                }
                .font(Typo.caption).foregroundStyle(Palette.secondary)
                .testMark("session-state", paused(head) ? AgentControlText.paused : head.state)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            controls(head)
        }
    }

    private var control: AgentControlModel? { app.agentLog?.control }

    private func paused(_ head: AgentSessionHead) -> Bool {
        control?.isPaused(AgentControlKey(ref), otherwise: head.paused) ?? head.paused
    }

    private func isCut(_ head: AgentSessionHead) -> Bool {
        control?.isCut(AgentControlKey(ref), otherwise: head.control?.isCut == true) ?? false
    }

    @ViewBuilder private func controls(_ head: AgentSessionHead) -> some View {
        if let control {
            AgentControlBar(model: control, key: AgentControlKey(ref),
                            buttons: AgentControlButtons(paused: paused(head), control: head.control),
                            cut: control.cutChoice(AgentControlKey(ref), control: head.control))
        }
    }

    @ViewBuilder private func controlLines(_ head: AgentSessionHead) -> some View {
        if let control {
            let buttons = AgentControlButtons(paused: paused(head), control: head.control)
            if let why = buttons.why { quiet(why, mark: "agent-why") }
            if isCut(head) { quiet(model.cutNote, mark: "agent-cut-note") }
            AgentControlResult(model: control, key: AgentControlKey(ref))
        }
    }

    private func figures(_ list: [AgentFigure]) -> some View {
        HStack(alignment: .top, spacing: Gap.m) {
            ForEach(list) { figure in
                let long = figure.value.count > 10
                VStack(alignment: .leading, spacing: Gap.xxs) {
                    Text(verbatim: figure.title).font(Typo.small).foregroundStyle(Palette.secondary).lineLimit(1)
                    HStack(spacing: Gap.tight) {
                        if let sign = Self.sign(figure) {
                            Image(systemName: sign.symbol).font(Typo.icon(.s)).foregroundStyle(sign.colour).accessibilityHidden(true)
                        }
                        Text(verbatim: figure.value).font(long ? Typo.small : Typo.statValue.monospacedDigit())
                            .foregroundStyle(Palette.text)
                            .lineLimit(long ? 3 : 1).fixedSize(horizontal: !long, vertical: true)
                    }
                }
                .frame(maxWidth: long ? 90 : nil, alignment: .leading)
                .accessibilityElement(children: .combine)
                .recordFrame("figure:\(figure.title)")
                .testMark("figure:\(figure.title)", figure.value)
            }
            Spacer(minLength: 0)
        }
    }

    /// The sign beside a number that is not nought and wants a look.
    private static func sign(_ figure: AgentFigure) -> (symbol: String, colour: Color)? {
        guard figure.value != "0" else { return nil }
        return switch figure.title {
        case "Failed": (AgentRisk.failedSymbol, Palette.bad)
        case "Need a look": (AgentRisk.look.symbol, AgentRisk.look.colour)
        default: nil
        }
    }

    private func quiet(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
            .testMark(mark, text)
    }

    // MARK: Filters

    private func change(_ edit: (inout AgentStepFilter) -> Void) {
        var f = model.filter
        edit(&f)
        Task { await model.setFilter(f) }
    }

    private static let kinds = ["request", "answer", "thought", "command", "file_read", "file_change", "web",
                                "tool_server", "helper_agent"]

    private var filters: some View {
        HStack(spacing: Gap.s) {
            SearchField(prompt: AgentLogText.searchSession, text: $query, focus: $searchFocused)
                .frame(minWidth: 180, maxWidth: 260)
                .recordFrame("session-search")
            AgentMenu(model.filter.kinds.isEmpty ? AgentLogText.allKinds
                        : model.filter.kinds.sorted().map(AgentLogText.stepKind).prefix(2).joined(separator: ", ")) {
                Button(AgentLogText.allKinds) { change { $0.kinds = [] } }
                ForEach(Self.kinds, id: \.self) { kind in
                    Toggle(AgentLogText.stepKind(kind), isOn: Binding(
                        get: { model.filter.kinds.contains(kind) },
                        set: { on in change { if on { $0.kinds.insert(kind) } else { $0.kinds.remove(kind) } } }))
                }
            }
            .recordFrame("session-kinds")
            AgentFilterChip(title: AgentLogText.failedOnly, on: model.filter.failedOnly, name: "session-failed") {
                change { $0.failedOnly.toggle() }
            }
            AgentFilterChip(title: AgentLogText.needsALook, on: model.filter.needsLook, name: "session-look") {
                change { $0.needsLook.toggle() }
            }
            AgentFilterChip(title: AgentLogText.withHelpers, on: model.filter.helpers, name: "session-helpers") {
                change { $0.helpers.toggle() }
            }
            Spacer(minLength: 0)
            // The order is said only where there is room for it.
            if wide {
                Text(AgentLogText.newestFirst).font(Typo.caption).foregroundStyle(Palette.secondary).fixedSize()
            }
        }
        .background(GeometryReader { g in
            Color.clear.onChange(of: g.size.width >= 760, initial: true) { _, is_ in wide = is_ }
        })
    }

    // MARK: The list

    @ViewBuilder private var list: some View {
        let state = model.stepsState
        switch state {
        case .rows: steps
        case .loading: listNote(AgentLogText.loading, nil)
        case .empty: listNote(AgentLogText.noSteps, AgentNoteSymbol.list)
        case .nothingForFilter: listNote(AgentLogText.noStepsForFilter, AgentNoteSymbol.filter)
        case .failed(let message): listNote(message, AgentNoteSymbol.failed, retry: true)
        }
    }

    private func listNote(_ text: String, _ symbol: String?, retry: Bool = false) -> some View {
        AgentNote(text, symbol: symbol, mark: "steps-note") {
            if retry {
                Button(AgentLogText.tryAgain) { Task { await model.retry() } }
                    .buttonStyle(PillButtonStyle(prominent: false))
            }
        }
    }

    private var steps: some View {
        AgentStepList(model: model, highlighted: highlighted, jump: jump, narrow: narrow)
            .agentCard(lines: model.groups.reduce(0) { total, group in
                total + 1 + group.rowIDs.count + (narrow ? group.rowIDs.filter {
                    model.row($0).map { $0.high && !$0.reason.isEmpty } ?? false
                }.count : 0)
            })
            .frame(minHeight: 90)
            .recordFrame("steps-list")
    }
}

/// The groups and their rows.
struct AgentStepList: View {
    let model: AgentSessionModel
    let highlighted: String?
    let jump: AgentRunPage.Jump
    /// As in the Log: in a narrow list the reason of a high risk has a line of its own.
    var narrow = false

    private enum Line: Identifiable {
        case head(AgentStepGroup)
        case row(String)
        case reason(String)

        var id: String {
            switch self {
            case .head(let group): "head:" + group.id
            case .row(let id): "row:" + id
            case .reason(let id): "reason:" + id
            }
        }
    }

    /// Every line of a narrow list, where the reasons move the places of the rows.
    private var narrowLines: [Line] {
        model.groups.flatMap { group in
            [Line.head(group)] + group.rowIDs.flatMap { id -> [Line] in
                guard let row = model.row(id), row.high, !row.reason.isEmpty else { return [.row(id)] }
                return [.row(id), .reason(id)]
            }
        }
    }

    private func lines(_ range: Range<Int>) -> [Line] {
        var out: [Line] = []
        var at = 0
        for group in model.groups {
            if at >= range.upperBound { break }
            if range.contains(at) { out.append(.head(group)) }
            let rows = (at + 1)..<(at + 1 + group.rowIDs.count)
            let seen = rows.clamped(to: range)
            out += seen.map { .row(group.rowIDs[$0 - rows.lowerBound]) }
            at = rows.upperBound
        }
        return out
    }

    private func place(of id: String) -> Int? {
        var at = 0
        for group in model.groups {
            if let i = group.rowIDs.firstIndex(of: id) { return at + 1 + i }
            at += 1 + group.rowIDs.count
        }
        return nil
    }

    var body: some View {
        let flat = narrow ? narrowLines : nil
        return AgentLineList(total: flat?.count ?? model.groups.reduce(0) { $0 + 1 + $1.rowIDs.count }, jump: jump,
                             place: { id in flat.map { $0.firstIndex { $0.id == "row:" + id } } ?? place(of: id) },
                             onTop: { top in Task { await model.setAtTop(top) } }) { range in
            ForEach(flat.map { Array($0[range.clamped(to: 0..<$0.count)]) } ?? lines(range)) { line in
                switch line {
                case .head(let group): AgentStepHead(model: model, group: group)
                case .row(let id):
                    AgentStepRowView(model: model, id: id, highlighted: highlighted == id, narrow: narrow)
                case .reason(let id):
                    AgentLogReasonLine(text: model.row(id)?.reason ?? "", id: id) { Task { await model.select(id) } }
                }
            }
        } foot: {
            if model.loadingOlder {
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
                .padding(.top, Gap.xs)
                .recordFrame("steps-pill")
                .testMark("steps-pill", pill)
            }
        }
        // A list that comes back from another page starts at the top.
        .onAppear { Task { await model.setAtTop(true) } }
    }
}

/// The head of a group: one request with its duration, actions and tokens.
struct AgentStepHead: View {
    let model: AgentSessionModel
    let group: AgentStepGroup

    private var title: String {
        guard !group.id.isEmpty else { return AgentLogText.beforeFirst }
        let real = (model.info?.requests ?? []).lazy.filter { !$0.id.isEmpty }
        let n = real.map(\.id).enumerated().first { $0.element == group.id }?.offset
        return n.map { AgentLogText.requestNumber($0 + 1) } ?? AgentLogText.stepKind("request")
    }

    var body: some View {
        let figures = [title, group.duration, group.actions, group.tokens.isEmpty ? "" : AgentLogText.tokenCount(group.tokens)]
            .filter { !$0.isEmpty }.joined(separator: " · ")
        HStack(spacing: Gap.s) {
            Text(verbatim: figures).font(Typo.captionStrong.monospacedDigit()).foregroundStyle(Palette.secondary)
                .lineLimit(1).fixedSize()
            if !group.id.isEmpty {
                AgentLogCardView.agentText(group.title).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                    .help(Text(verbatim: group.title))
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Gap.xs)
        .frame(height: AgentStepRowView.height)
        .accessibilityAddTraits(.isHeader)
        .testMark("group:\(group.id)", figures)
    }
}

/// One step on one line.
struct AgentStepRowView: View {
    static let height: CGFloat = 30

    let model: AgentSessionModel
    let id: String
    let highlighted: Bool
    var narrow = false
    @State private var hover = false

    var body: some View {
        let row = model.row(id)
        Button { Task { await model.select(id) } } label: {
            HStack(spacing: Gap.sm) {
                if let row { content(row) } else { Spacer(minLength: 0) }
            }
            .padding(.horizontal, Gap.xs)
            .frame(height: Self.height)
            .background(RoundedRectangle(cornerRadius: Radius.status).fill(highlighted ? Palette.chosen : hover ? Palette.rowHover : .clear))
            .overlay(alignment: .top) { Palette.hairline.frame(height: 1) }
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .onHover { hover = $0 }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: row.map(Self.spoken) ?? ""))
        .accessibilityAddTraits(highlighted ? [.isButton, .isSelected] : .isButton)
        .accessibilityAction { Task { await model.select(id) } }
        .onAppear { Task { await model.rowAppeared(id) } }
        .onChange(of: row?.text == nil) { _, dropped in if dropped { Task { await model.rowAppeared(id) } } }
        .recordFrame("step:\(id)")
        .testMark("step:\(id)", row.map(Self.spoken) ?? "")
        .testMark("step-highlight:\(id)", highlighted ? "yes" : "no")
    }

    static func spoken(_ row: AgentStepLine) -> String {
        [row.time.map { AgentLogText.clock($0) } ?? "", row.kind, row.text ?? "", row.high ? AgentLogText.highRisk.lowercased() : "",
         row.trailing, row.reason].filter { !$0.isEmpty }.joined(separator: ", ")
    }

    private func content(_ row: AgentStepLine) -> some View {
        AgentLineCells(time: row.time, kind: row.kind, rawKind: row.rawKind, text: row.text ?? "",
                       failed: row.failed, high: row.high, reason: narrow && row.high ? "" : row.reason,
                       trailing: row.trailing)
    }
}

/// The columns of a line: time, kind, text, the reason of a mark with its sign and at the right the result or the
/// duration. A risky step says so at the right in place of its duration. The Log puts agent and project behind the time.
struct AgentLineCells<Front: View>: View {
    let time: Date?
    let kind, rawKind, text: String
    let failed, high: Bool
    let reason, trailing: String
    @ViewBuilder var front: () -> Front

    var body: some View {
        Text(verbatim: time.map { AgentLogText.clock($0) } ?? "").font(Typo.pathLarge)
            .foregroundStyle(Palette.secondary).frame(width: 62, alignment: .leading)
        front()
        AgentKindTag(kind: kind, raw: rawKind).frame(width: 82, alignment: .leading)
        AgentLogCardView.agentText(text).font(Typo.body).foregroundStyle(Palette.text)
            .lineLimit(1).truncationMode(.tail).layoutPriority(1)
        if !reason.isEmpty {
            HStack(spacing: Gap.tight) {
                Image(systemName: (high ? AgentRisk.high : .look).symbol).font(Typo.icon(.s))
                    .foregroundStyle((high ? AgentRisk.high : .look).colour)
                AgentLogCardView.agentText(reason).font(Typo.caption).foregroundStyle(high ? Palette.bad : Palette.secondary)
            }
                // As much room as the text, so that a long text never leaves only a sliver of the reason.
                .lineLimit(1).layoutPriority(1).help(Text(verbatim: reason))
        }
        Spacer(minLength: 0)
        HStack(spacing: Gap.s) {
            if high { AgentSignWords(.high, AgentLogText.highRisk) }
            if failed {
                AgentSignWords(symbol: AgentRisk.failedSymbol, words: trailing, colour: Palette.bad)
            } else if trailing == AgentLogText.resultName("refused") {
                AgentSignWords(symbol: "nosign", words: trailing, colour: Palette.bad)
            } else if !high {
                Text(verbatim: trailing).font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.secondary)
                    .lineLimit(1).fixedSize()
            }
        }
        .frame(minWidth: 62, alignment: .trailing)
    }
}

extension AgentLineCells where Front == EmptyView {
    init(time: Date?, kind: String, rawKind: String, text: String, failed: Bool, high: Bool, reason: String,
         trailing: String) {
        self.init(time: time, kind: kind, rawKind: rawKind, text: text, failed: failed, high: high, reason: reason,
                  trailing: trailing) { EmptyView() }
    }
}

/// The kind of a step: a line icon and the word.
struct AgentKindTag: View {
    let kind, raw: String

    var body: some View {
        HStack(spacing: Gap.tight) {
            Image(systemName: AgentColour.symbol(step: raw)).font(Typo.icon(.s)).frame(width: 16).accessibilityHidden(true)
            Text(verbatim: kind).font(Typo.caption).lineLimit(1)
        }
        .foregroundStyle(Palette.secondary)
    }
}

/// A filter that is on or off.
struct AgentFilterChip: View {
    let title: String
    let on: Bool
    let name: String
    let action: () -> Void

    var body: some View {
        ChipChoice(title: title, chosen: on, action: action)
            .padding(3)
            .background(Capsule().fill(on ? Palette.chosen : Palette.chip))
            .fixedSize()
            .recordFrame(name)
    }
}
