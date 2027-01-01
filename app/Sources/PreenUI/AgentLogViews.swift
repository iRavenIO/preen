import SwiftUI
import PreenKit

// The Activity page. It draws what `AgentLogModel` says and decides nothing. Every text an agent wrote is data:
// it is drawn verbatim, never as Markdown, a link or a localisation key.

struct AgentLogPage: View {
    let model: AgentLogModel
    var restart: @MainActor () async -> Void = {}
    var openSessions: @MainActor (String) -> Void = { _ in }
    var openSession: @MainActor (AgentLogSessionRef) -> Void = { _ in }
    var openLog: @MainActor (String) -> Void = { _ in }

    var body: some View {
        PageLoad(moduleID: AppModel.agentsID, status: AgentLogText.reading, answered: model.firstAnswerCame) {
            content
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task { await model.screenAppeared() }
        .onAppear { model.looking.page(shown: true) }
        .onDisappear { model.looking.page(shown: false); model.control.left(.strip) }
    }

    @ViewBuilder private var content: some View {
        if model.engineGone {
            message(AgentLogText.gone, button: AgentLogText.restart) { await restart() }
        } else if let state = model.state {
            if state.on {
                AgentLogCards(model: model, state: state, openSessions: openSessions, openSession: openSession,
                              openLog: openLog)
            } else {
                // A session can stay paused with the log off, and Continue works without it.
                VStack(spacing: 0) {
                    AgentHeldStrip(model: model.control, show: openSession)
                        .padding(.horizontal, Metrics.pageEdge).padding(.top, Gap.l)
                    AgentLogStart(model: model, state: state)
                }
            }
        } else {
            message(model.failure ?? AgentLogText.noAnswer, button: AgentLogText.tryAgain) { await model.screenAppeared() }
        }
    }

    private func message(_ text: String, button: String, _ action: @escaping @MainActor () async -> Void) -> some View {
        VStack(spacing: Gap.m) {
            Text(verbatim: text).font(Typo.body).foregroundStyle(Palette.secondary)
                .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
                .testMark("agentlog-message", text)
            Button(button) { Task { await action() } }
                .buttonStyle(PillButtonStyle(prominent: false))
                .recordFrame("agentlog-retry")
        }
        .padding(Gap.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// The start page, while the record is off.
struct AgentLogStart: View {
    let model: AgentLogModel
    let state: AgentLogState

    var body: some View {
        StartView(moduleID: AppModel.agentsID, title: AgentLogText.startTitle, summary: AgentLogText.startLine,
                  buttonTitle: AgentLogText.turnOn, buttonLabel: AgentLogText.turnOn, canStart: !model.working,
                  buttonFrame: "agentlog-turn-on", titleMark: "agentlog-title", card: AnyView(choice),
                  footer: AnyView(footer), start: { Task { await model.turnOn() } })
    }

    private var choice: some View {
        SegmentedGroup {
            ChipChoice(title: AgentLogText.everything, chosen: model.choice == .everything) { model.choice = .everything }
                .recordFrame("agentlog-everything")
            ChipChoice(title: AgentLogText.actionsOnly, chosen: model.choice == .actions) { model.choice = .actions }
                .recordFrame("agentlog-actions")
        }
        .testMark("agentlog-choice", model.choice.rawValue)
    }

    private var footer: some View {
        VStack(spacing: Gap.s) {
            if !state.readable.isEmpty { quiet(AgentLogText.readableLine(state.readable), mark: "agentlog-readable") }
            if state.damaged { quiet(AgentLogText.damaged, mark: "agentlog-damaged") }
            if let line = model.line { quiet(line, mark: "agentlog-refused") }
            if state.size > 0 {
                quiet(AgentLogText.kept, mark: "agentlog-kept")
                Button(AgentLogText.clear) { model.askClear() }
                    .buttonStyle(PillButtonStyle(prominent: false))
                    .recordFrame("agentlog-clear")
            }
        }
        .frame(maxWidth: 480)
    }

    private func quiet(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.caption).foregroundStyle(Palette.secondary)
            .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            .testMark(mark, text)
    }
}

/// The page with the record on: its state, one card per agent, and the line about what an agent can change.
struct AgentLogCards: View {
    let model: AgentLogModel
    let state: AgentLogState
    var openSessions: @MainActor (String) -> Void = { _ in }
    var openSession: @MainActor (AgentLogSessionRef) -> Void = { _ in }
    var openLog: @MainActor (String) -> Void = { _ in }

    var body: some View {
        Scroller {
            LazyVStack(alignment: .leading, spacing: Gap.sm) {
                header.padding(.bottom, Gap.s)
                if let p = model.progress {
                    quiet(AgentLogText.progress(agent: p.agent, done: p.bytesDone, total: p.bytesTotal),
                          mark: "agentlog-progress")
                }
                if state.noRoom { quiet(AgentLogText.diskFull, mark: "agentlog-disk") }
                if state.full { quiet(AgentLogText.logFull, mark: "agentlog-full") }
                if model.watchState == "busy" { quiet(AgentLogText.busy, mark: "agentlog-busy") }
                if !model.watchError.isEmpty { quiet(DisplayText.safe(model.watchError), mark: "agentlog-error") }
                if let line = model.line { quiet(line, mark: "agentlog-refused") }
                AgentHeldStrip(model: model.control, show: openSession)
                ListCard(model.cards()) { cardView($0) }
                quiet(AgentLogText.footnote, mark: "agentlog-footnote").padding(.top, Gap.s)
            }
            .padding(.horizontal, Metrics.pageEdge).padding(.vertical, Gap.l)
        }
    }

    private func cardView(_ card: AgentLogCard) -> AgentLogCardView {
        var open: (@MainActor () -> Void)?
        if let ref = card.session { open = { openSession(ref) } }
        return AgentLogCardView(card: card, openSessions: { openSessions(card.name) }, openSession: open,
                                openLog: { openLog(card.name) })
    }

    private var header: some View {
        let line = AgentLogText.stateLine(since: state.since, size: state.size, limit: state.limit, keep: state.keep)
        return PageHead(title: AgentLogText.startTitle, lead: line) { RecordMenu(model: model, state: state) }
            .testMark("agentlog-state", line)
    }

    private func quiet(_ text: String, mark: String) -> some View {
        Text(verbatim: text).font(Typo.body).foregroundStyle(Palette.secondary)
            .fixedSize(horizontal: false, vertical: true)
            .testMark(mark, text)
    }
}

/// The menu of the record, on Activity, Sessions and Log.
struct RecordMenu: View {
    let model: AgentLogModel
    let state: AgentLogState

    var body: some View {
        AgentMenu(AgentLogText.menu, action: true) {
            if state.keep == AgentLogKeep.actions.rawValue {
                Button(AgentLogText.toEverything) { Task { await model.changeKeep(.everything) } }
            } else {
                Button(AgentLogText.toActions) { Task { await model.changeKeep(.actions) } }
            }
            Button(AgentLogText.turnOff) { Task { await model.turnOff() } }
            Button(AgentLogText.clear) { model.askClear() }
        }
        .disabled(model.working)
        .recordFrame("agentlog-menu")
    }
}

struct AgentLogCardView: View {
    let card: AgentLogCard
    /// A click on the card: the sessions of this agent.
    var openSessions: @MainActor () -> Void = {}
    /// A click on the last action: its session.
    var openSession: (@MainActor () -> Void)?
    /// The button "Show Log": every action of this agent.
    var openLog: (@MainActor () -> Void)?

    /// The one way a text an agent wrote is drawn.
    static func agentText(_ s: String) -> Text { Text(verbatim: s) }

    var body: some View {
        VStack(alignment: .leading, spacing: Gap.s) {
            HStack(spacing: Gap.sm) {
                AppIconPlaceholder(name: card.name, size: TileSide.group).accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 0) {
                    Self.agentText(card.name).font(Typo.rowTitle)
                        .foregroundStyle(card.quiet ? Palette.secondary : Palette.text).lineLimit(1)
                    if !card.quiet, !card.project.isEmpty {
                        Self.agentText(card.project).font(Typo.caption).foregroundStyle(Palette.secondary)
                            .lineLimit(1).truncationMode(.middle)
                            .help(Self.agentText(card.projectPath))
                    }
                }
                Spacer(minLength: Gap.s)
                if card.cut {
                    AgentSignWords(symbol: "wifi.slash", words: AgentControlText.cutChip, colour: Palette.text)
                        .testMark("agentlog-cut:\(card.name)", AgentControlText.cutChip)
                }
                if card.working || card.paused {
                    AgentStateWords(word: card.when, working: card.working, paused: card.paused)
                } else {
                    Text(verbatim: card.when).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
                }
            }
            if !card.quiet {
                if !card.line.isEmpty { action }
                counts
            }
            if !card.problem.isEmpty {
                // The engine's words follow a name there; here they are a sentence of their own.
                ReasonLine(text: card.problemSentence, tier: .note)
                    .testMark("agentlog-problem:\(card.name)", card.problem)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, Gap.m).padding(.vertical, Gap.sm)
        .rowCard()
        .rowTap { openSessions() }
        .accessibilityElement(children: .combine)
        .accessibilityAction(named: AgentLogText.showSessions) { openSessions() }
        .recordFrame("agentlog-card-frame:\(card.name)")
        .testMark("agentlog-card:\(card.name)", [card.when, card.project, card.line].joined(separator: "|"))
    }

    private var action: some View {
        let line = HStack(spacing: Gap.tight) {
            Image(systemName: card.symbol).font(Typo.icon(.s)).foregroundStyle(Palette.secondary)
                .accessibilityLabel(card.kindWord)
            Self.agentText(card.line).font(Typo.pathLarge).foregroundStyle(Palette.text)
                .lineLimit(1).truncationMode(.middle)
        }
        return Group {
            if let openSession {
                Button { openSession() } label: { line.contentShape(Rectangle()) }
                    .buttonStyle(PressableStyle())
                    .help(AgentLogText.openSession)
                    .accessibilityAction(named: AgentLogText.openSession) { openSession() }
                    .recordFrame("agentlog-action:\(card.name)")
            } else {
                line
            }
        }
    }

    private var counts: some View {
        HStack(spacing: Gap.s) {
            Text(verbatim: AgentLogText.today(card.today)).font(Typo.caption).foregroundStyle(Palette.secondary).lineLimit(1)
            if card.marked > 0 {
                StatusChip(text: AgentLogText.needLook(card.marked), symbol: AgentRisk.look.symbol, tint: AgentRisk.look.colour)
                    .testMark("agentlog-look:\(card.name)", AgentLogText.needLook(card.marked))
            }
            if card.high > 0 {
                StatusChip(text: AgentLogText.high(card.high), symbol: AgentRisk.high.symbol, tint: AgentRisk.high.colour)
                    .testMark("agentlog-high:\(card.name)", AgentLogText.high(card.high))
            }
            Spacer(minLength: Gap.s)
            Button(AgentLogText.open) { if let openSession { openSession() } else { openSessions() } }
                .buttonStyle(ChipButtonStyle()).fixedSize()
                .help(openSession == nil ? AgentLogText.showSessions : AgentLogText.openSession)
                .recordFrame("agentlog-open:\(card.name)")
            if let openLog {
                Button(AgentLogText.showLog) { openLog() }
                    .buttonStyle(ChipButtonStyle()).fixedSize()
                    .recordFrame("agentlog-showlog:\(card.name)")
            }
        }
    }
}

/// The yes of a question about the record: an outline in `bad` when it removes what cannot come back.
struct AgentAnswerStyle: ButtonStyle {
    let removes: Bool
    func makeBody(configuration: Configuration) -> some View {
        StyledButton(configuration: configuration, kind: removes ? .destructive : .primary)
    }
}

/// The question before a clear and before older days are removed.
struct AgentLogDialog: View {
    let model: AgentLogModel
    let question: AgentLogModel.Question

    private var text: String {
        switch question {
        case .clear: AgentLogText.clearQuestion(since: model.state?.since, size: model.state?.size ?? 0)
        case .toActions: AgentLogText.toActionsQuestion
        }
    }

    var body: some View {
        DialogOverlay(width: 460) {
            VStack(alignment: .leading, spacing: Gap.m) {
                // The first sentence asks, the rest says what it means.
                let end = text.firstIndex(of: "?").map { text.index(after: $0) } ?? text.startIndex
                Text(verbatim: String(text[..<end])).font(Typo.dialogTitle).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityAddTraits(.isHeader)
                Text(verbatim: text[end...].trimmingCharacters(in: .whitespaces)).font(Typo.body).foregroundStyle(Palette.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .testMark("agentlog-question", text)
                DialogButtons {
                    Button(AgentLogText.cancel) { model.cancelQuestion() }
                        .buttonStyle(PillButtonStyle(prominent: false)).keyboardShortcut(.cancelAction)
                        .dialogFirstFocus()
                        .recordFrame("agentlog-cancel")
                } main: {
                    Button(question == .clear ? AgentLogText.clearButton : AgentLogText.changeButton) {
                        Task {
                            if question == .clear { await model.confirmClear() } else { await model.confirmKeepChange() }
                        }
                    }
                    .buttonStyle(AgentAnswerStyle(removes: true))
                    .recordFrame("agentlog-confirm")
                }
            }
        }
    }
}
