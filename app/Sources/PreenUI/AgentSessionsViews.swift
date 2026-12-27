import SwiftUI
import PreenKit

// The page Sessions. It draws what `AgentSessionsModel` says. Every text an agent wrote is drawn verbatim.

struct AgentSessionsPage: View {
    let app: AppModel
    let log: AgentLogModel
    let model: AgentSessionsModel
    /// A session's page lies over the list: it then reads and watches nothing.
    let covered: Bool

    @State private var query = ""
    @State private var chosen: String?
    @State private var focusToken = 0
    @State private var ringed = false
    @State private var searchFocused = false

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.sm) {
            header
            filters
            GeometryReader { g in list(wide: g.size.width >= AgentSessionRowView.wideFrom) }
        }
        .padding(.horizontal, Metrics.pageEdge).padding(.top, Gap.l)
        .task(id: covered) {
            if covered {
                model.disappeared()
            } else {
                focusToken += 1
                await model.appeared()
            }
        }
        .onDisappear { model.disappeared(); log.control.left(.list) }
        .onChange(of: query) { _, new in if new != model.text { Task { await model.setText(new) } } }
        .onChange(of: model.text, initial: true) { _, new in if new != query { query = new } }
    }

    private var header: some View {
        PageHead(title: AgentLogText.sessionsPage, lead: AgentLogText.sessionsLine) {
            if let state = log.state, state.on { RecordMenu(model: log, state: state) }
        }
    }

    private var search: some View {
        SearchField(prompt: AgentLogText.search, text: $query, focus: $searchFocused)
            .frame(minWidth: 150, maxWidth: 290)
            .recordFrame("sessions-search")
    }

    private var times: some View {
        SegmentedGroup {
            ForEach(AgentTimeFilter.allCases) { t in
                ChipChoice(title: AgentLogText.timeFilter(t), chosen: model.time == t) {
                    Task { await model.setTime(t) }
                }
                .recordFrame("sessions-time-\(t.rawValue)")
            }
        }
        .fixedSize()
    }

    private var menus: some View {
        HStack(spacing: Gap.s) {
            AgentMenu(model.agent.isEmpty ? AgentLogText.allAgents : AgentLogText.line(model.agent, limit: 24)) {
                Button(AgentLogText.allAgents) { Task { await model.setAgent("") } }
                ForEach(model.agents, id: \.self) { name in
                    Button { Task { await model.setAgent(name) } } label: { Text(verbatim: AgentLogText.line(name)) }
                }
            }
            .recordFrame("sessions-agent")
            AgentMenu(model.project.isEmpty ? AgentLogText.allProjects
                        : AgentLogText.line((model.project as NSString).lastPathComponent, limit: 24)) {
                Button(AgentLogText.allProjects) { Task { await model.setProject("") } }
                ForEach(model.projects.prefix(50), id: \.self) { path in
                    Button { Task { await model.setProject(path) } } label: { Text(verbatim: AgentLogText.line(path, limit: 80)) }
                }
            }
            .recordFrame("sessions-project")
            AgentFilterChip(title: AgentLogText.needsALook, on: model.needsLook, name: "sessions-look") {
                Task { await model.setNeedsLook(!model.needsLook) }
            }
        }
    }

    private var filters: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Gap.s) { times; menus; Spacer(minLength: Gap.s); search }
            VStack(alignment: .leading, spacing: Gap.s) {
                times
                HStack(spacing: Gap.s) { menus; Spacer(minLength: Gap.s); search }
            }
        }
    }

    @ViewBuilder private func list(wide: Bool) -> some View {
        let state = model.state
        switch state {
        case .rows: rows(wide: wide)
        case .loading: note(AgentLogText.loading, nil)
        case .logOff: note(AgentLogText.logOff, AgentNoteSymbol.off)
        case .empty: note(AgentLogText.noSessions, AgentNoteSymbol.list)
        case .nothingForFilter: note(AgentLogText.noSessionsForFilter, AgentNoteSymbol.filter)
        case .failed(let message):
            note(message, AgentNoteSymbol.failed) {
                Button(AgentLogText.tryAgain) { Task { await model.retry() } }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("sessions-retry")
            }
        }
    }

    private func note(_ text: String, _ symbol: String?,
                      @ViewBuilder button: () -> some View = { EmptyView() }) -> some View {
        AgentNote(text, symbol: symbol, mark: "sessions-note", action: button)
    }

    private func open(_ row: AgentSessionRow) {
        chosen = row.id
        app.agentsRunShown = row.ref
    }

    private func move(_ key: AgentKey, _ proxy: ScrollViewProxy) {
        let rows = model.rows
        guard !rows.isEmpty else { return }
        let at = rows.firstIndex { $0.id == chosen }
        switch key {
        case .up, .down:
            let next = at.map { min(rows.count - 1, max(0, $0 + (key == .down ? 1 : -1))) } ?? 0
            chosen = rows[next].id
            proxy.scrollTo(rows[next].id)
        case .enter:
            if let at { open(rows[at]) }
        case .left, .right:
            break
        }
    }

    private func rows(wide: Bool) -> some View {
        ScrollViewReader { proxy in
            Scroller {
                VStack(spacing: Gap.s) {
                    if let failure = model.failure { quiet(failure, mark: "sessions-failure") }
                    if let key = log.control.notice(.list) {
                        AgentControlResult(model: log.control, key: key, mark: "sessions-control")
                    }
                    ListCard(model.rows) { row in
                        AgentSessionRowView(row: shown(row), wide: wide, chosen: ringed && chosen == row.id) { open(row) }
                            .contextMenu { menu(row) }
                            .onAppear {
                                if model.hasMore, model.rows.suffix(5).contains(where: { $0.id == row.id }) {
                                    Task { await model.loadMore() }
                                }
                            }
                    }
                    if model.loadingMore { ListLoadingRow(status: AgentLogText.loading) }
                }
                .padding(.bottom, Gap.l)
            }
            .background(KeyCatcher(focusToken: focusToken, onKey: { move($0, proxy) }, onFocus: { ringed = $0 }))
        }
        .testMark("sessions-count", "\(model.rows.count)")
        .testMark("sessions-chosen", chosen ?? "")
    }

    private func shown(_ row: AgentSessionRow) -> AgentSessionRow {
        let paused = log.control.isPaused(AgentControlKey(row.ref), otherwise: row.paused)
        var r = row
        r.cut = log.control.isCut(AgentControlKey(row.ref))
        guard paused != row.paused else { return r }
        r.paused = paused
        r.state = AgentLogText.state(working: r.working && !paused, paused: paused)
        return r
    }

    @ViewBuilder private func menu(_ row: AgentSessionRow) -> some View {
        let key = AgentControlKey(row.ref)
        ForEach(log.control.menu(shown(row)), id: \.self) { item in
            Button(item.title) {
                Task {
                    switch item {
                    case .pause: await log.control.pause(key, from: .list)
                    case .resume: await log.control.resume(key, from: .list)
                    case .stop: await log.control.askStop(key, paused: shown(row).paused, from: .list)
                    // The list offers no cut: it is in the session's "More".
                    case .cut, .uncut: break
                    }
                }
            }
        }
    }

    private func quiet(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true).frame(maxWidth: .infinity, alignment: .leading)
            .testMark(mark, text)
    }
}

/// One run. The figures stand in columns of fixed widths, so that they line up from row to row. A narrow page puts
/// them on a line of their own.
struct AgentSessionRowView: View {
    /// From this width of the list on everything stands on one line, with room for the whole name of a project.
    static let wideFrom: CGFloat = 1040

    let row: AgentSessionRow
    let wide: Bool
    let chosen: Bool
    let open: @MainActor () -> Void
    @Environment(\.cardPlace) private var place

    var body: some View {
        Button(action: open) {
            Group {
                if wide {
                    HStack(spacing: Gap.sm) {
                        names
                        picture
                        state
                        figures
                    }
                } else {
                    VStack(alignment: .leading, spacing: Gap.tight) {
                        HStack(spacing: Gap.sm) { names; picture; state }
                        HStack(spacing: Gap.sm) { figures; Spacer(minLength: 0) }
                    }
                }
            }
            .padding(.horizontal, Gap.m)
            .frame(maxWidth: .infinity, minHeight: wide ? 60 : 82, maxHeight: wide ? 60 : 82)
            .rowCard(tint: chosen ? Palette.chosen : nil)
            .overlay((place ?? CardPlace(first: true, last: true)).shape
                .strokeBorder(Palette.focus, lineWidth: 2).opacity(chosen ? 1 : 0))
            .contentShape(Rectangle())
        }
        .buttonStyle(PressableStyle())
        .focusEffectDisabled()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: spoken))
        .accessibilityAddTraits(.isButton)
        .accessibilityAddTraits(chosen ? .isSelected : [])
        .accessibilityAction { open() }
        .recordFrame("session-row:\(row.ref.session)")
        .testMark("session-words:\(row.ref.session)", spoken)
    }

    private var spoken: String {
        [row.title, row.agent, row.project, started, row.state, row.cut ? AgentControlText.cutChip : "", row.duration, row.actions,
         row.tokens == AgentLogText.notRecorded ? row.tokens : AgentLogText.tokenCount(row.tokens), row.cost, row.look]
            .filter { !$0.isEmpty }.joined(separator: ", ")
    }

    private var started: String {
        guard let start = row.start else { return "" }
        return AgentLogText.clock(start, date: true)
    }

    private var names: some View {
        VStack(alignment: .leading, spacing: Gap.xxs) {
            AgentLogCardView.agentText(row.title).font(Typo.rowTitle).foregroundStyle(Palette.text).lineLimit(1)
                .help(Text(verbatim: row.title))
            Text(verbatim: [row.agent, row.project, started].filter { !$0.isEmpty }.joined(separator: " · "))
                .font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1).truncationMode(.middle)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var picture: some View {
        AgentShapeView(shape: row.shape).frame(width: 72, height: 28)
    }

    private var state: some View {
        VStack(alignment: .leading, spacing: 0) {
            AgentStateWords(word: row.state, working: row.working, paused: row.paused)
            if row.cut {
                Text(verbatim: AgentControlText.cutChip).font(Typo.caption).foregroundStyle(Palette.text).lineLimit(1)
                    .testMark("session-cut:\(row.ref.session)", AgentControlText.cutChip)
            }
        }
        .frame(width: 100, alignment: .leading)
        .recordFrame("session-state:\(row.ref.session)")
    }

    private var figures: some View {
        Group {
            figure(row.duration, width: 60)
            figure(row.actions, width: 76)
            figure(row.tokens == AgentLogText.notRecorded ? row.tokens : AgentLogText.tokenCount(row.tokens), width: 100)
                .recordFrame("session-tokens:\(row.ref.session)")
            Text(verbatim: row.cost.replacingOccurrences(of: " at API prices", with: ""))
                .font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.text).lineLimit(1)
                .frame(width: 56, alignment: wide ? .trailing : .leading)
                .help(Text(verbatim: row.cost))
            // A stack keeps its room when there is nothing to say, so that the columns line up.
            HStack(spacing: 0) {
                if row.high > 0 {
                    AgentSignWords(.high, AgentLogText.high(row.high))
                } else if !row.look.isEmpty {
                    AgentSignWords(.look, row.look)
                }
            }
            .frame(width: 112, alignment: .leading)
            .help(Text(verbatim: row.look))
        }
    }

    private func figure(_ text: String, width: CGFloat) -> some View {
        Text(verbatim: text).font(Typo.caption.monospacedDigit()).foregroundStyle(Palette.secondary)
            .lineLimit(2).multilineTextAlignment(wide ? .trailing : .leading)
            .frame(width: width, alignment: wide ? .trailing : .leading)
    }
}

/// The small picture of a run: what the model did, the commands, the files and what needs a look, over its time.
struct AgentShapeView: View {
    let shape: AgentSessionShape

    var body: some View {
        Canvas { context, size in
            let lanes: [([Int], AgentColour.Pair)] = [
                (shape.model, AgentColour.model), (shape.commands, AgentColour.commands),
                (shape.files, AgentColour.files), (shape.look, AgentColour.marked),
            ]
            let h = size.height / 4, w = size.width / 40
            for (k, lane) in lanes.enumerated() {
                var path = Path()
                var i = 0
                while i < lane.0.count {
                    guard lane.0[i] > 0 else { i += 1; continue }
                    var j = i + 1
                    while j < lane.0.count, lane.0[j] > 0 { j += 1 }
                    path.addRoundedRect(in: CGRect(x: Double(i) * w, y: Double(k) * h + 1.5,
                                                   width: max(3, Double(j - i) * w - 1), height: max(2, h - 3)),
                                        cornerSize: CGSize(width: 2, height: 2))
                    i = j
                }
                context.fill(path, with: .color(lane.1.color))
            }
        }
        .accessibilityHidden(true)
    }
}
