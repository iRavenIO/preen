import SwiftUI
import PreenKit

/// The Agents section: the pages Activity, Sessions, Log and Files and Access. An engine without the record shows the
/// files alone, one without the check of files shows the record's pages. The page of one session lies over the
/// list, which stays underneath so that Back returns to the same place.
struct AgentsScreen: View {
    let app: AppModel

    private var page: AgentsPage { app.shownAgentsPage }
    private var moveAsked: Bool {
        if case .asking = app.agents?.move { true } else { false }
    }
    private var stopAsked: Bool { app.agentLog?.control.question != nil }
    private var detailsShown: AgentControlKey? { app.agentLog?.control.detailsKey }
    private var holdShown: Bool { app.agentLog?.hold.shown == true }
    /// The session whose page is open; only Sessions has one.
    private var run: AgentLogSessionRef? { page == .sessions && app.agentLog != nil ? app.agentsRunShown : nil }

    var body: some View {
        ZStack {
            content.disabled(app.agentLog?.question != nil || stopAsked || detailsShown != nil || holdShown)
            // Over the whole screen, the choice of pages too.
            if let log = app.agentLog, let question = log.question { AgentLogDialog(model: log, question: question) }
            if let hold = app.agentLog?.hold, hold.shown { AgentHoldDialog(model: hold) }
            if let control = app.agentLog?.control {
                if let question = control.question { AgentStopDialog(model: control, question: question) }
                if let key = detailsShown { AgentControlDetailsDialog(model: control, key: key) }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task { await app.agentLog?.control.readHeld() }
        // A click on an alert about an agent file opens the page of the files, once.
        .onChange(of: app.agents?.pageAsked == true, initial: true) {
            if app.agents?.takePage() == true { app.agentsPage = .files }
        }
        .onDisappear { app.agentLog?.screenDisappeared() }
    }

    private var content: some View {
        let open = run
        return ZStack {
            pages
                .opacity(open == nil ? 1 : 0)
                .disabled(open != nil)
                .accessibilityHidden(open != nil)
            if let open, let log = app.agentLog {
                GeometryReader { g in
                    AgentRunPage(app: app, model: log.session, ref: open,
                                 narrow: g.size.width < AgentAllLogPage.narrowBelow)
                }
            }
        }
    }

    private var pages: some View {
        VStack(spacing: 0) {
            if app.agentLog != nil { tabs.disabled(moveAsked) }
            if page == .files, let agents = app.agents {
                AgentsView(model: agents, underTabs: app.agentLog != nil)
            } else if page == .sessions, let log = app.agentLog {
                AgentSessionsPage(app: app, log: log, model: log.sessions, covered: run != nil)
            } else if page == .log, let log = app.agentLog {
                GeometryReader { g in
                    AgentAllLogPage(app: app, log: log, model: log.allActions, narrow: g.size.width < AgentAllLogPage.narrowBelow)
                }
            } else if let log = app.agentLog {
                AgentLogPage(model: log, restart: { await app.restartEngine() },
                             openSessions: { name in
                                 Task { await log.sessions.show(agent: name) }
                                 app.agentsRunShown = nil
                                 app.agentsPage = .sessions
                             },
                             openSession: { ref in
                                 app.agentsRunShown = ref
                                 app.agentsPage = .sessions
                             },
                             openLog: { name in
                                 Task { await log.allActions.show(agent: name) }
                                 app.agentsPage = .log
                             })
                    // Activity in front of the person: what needed a look is seen.
                    .task(id: run == nil) { if run == nil { app.agentWarnings.activityOpened() } }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var tabs: some View {
        SegmentedGroup {
            ChipChoice(title: AgentLogText.activityPage, chosen: page == .activity) { app.agentsPage = .activity }
                .recordFrame("agents-tab-activity")
            ChipChoice(title: AgentLogText.sessionsPage, chosen: page == .sessions) { app.agentsPage = .sessions }
                .recordFrame("agents-tab-sessions")
            ChipChoice(title: AgentLogText.logPage, chosen: page == .log) { app.agentsPage = .log }
                .recordFrame("agents-tab-log")
            if app.agents != nil {
                ChipChoice(title: AgentLogText.filesPage(toLookAt: app.agents?.toLookAt ?? 0), chosen: page == .files) {
                    app.agentsPage = .files
                }
                .recordFrame("agents-tab-files")
                .testMark("agents-tab-files", AgentLogText.filesPage(toLookAt: app.agents?.toLookAt ?? 0))
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(AgentLogText.pages)
        .padding(.horizontal, Metrics.pageEdge).frame(maxWidth: .infinity, alignment: .leading)
        .pageTop()
        .testMark("agents-page", page == .files ? "files" : page == .sessions ? "sessions" : page == .log ? "log" : "activity")
    }
}
