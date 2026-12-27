import Foundation
import Observation

/// Where an action was started, so that its answer is shown there.
public enum AgentControlOrigin: Sendable { case page, list, strip }

public enum AgentControlMenuItem: Sendable, Hashable {
    case pause, resume, stop, cut, uncut

    public var title: String {
        switch self {
        case .pause: AgentControlText.pause
        case .resume: AgentControlText.resume
        case .stop: AgentControlText.stop
        case .cut: AgentControlText.cutItem
        case .uncut: AgentControlText.uncutItem
        }
    }
}

/// One paused session, safe to draw.
public struct AgentControlHeld: Equatable, Sendable, Identifiable {
    public var id: String { key.agent + "/" + key.session }
    public var key: AgentControlKey
    public var title, agent: String
    public var since: Date?
}

/// One session whose network is cut, safe to draw.
public struct AgentControlCut: Equatable, Sendable, Identifiable {
    public var id: String { key.agent + "/" + key.session }
    public var key: AgentControlKey
    public var title, agent: String
    public var since: Date?
    public var programs: Int
}

/// The question before Stop.
public struct AgentStopQuestion: Equatable, Sendable {
    public var key: AgentControlKey
    public var agent: String
    /// The programs that run now; nil when not known.
    public var count: Int?
    /// Not for a session that is paused already.
    public var offersPause: Bool
    public var origin: AgentControlOrigin
}

/// Pause, Continue and Stop for the window. It lives with the log model, not with a page, so that an action goes
/// on when its page is left. Nothing is ever sent twice by itself.
@MainActor @Observable
public final class AgentControlModel {
    public private(set) var held: [AgentControlHeld] = []
    /// Until the first answer, the state of a row or a page is what its own read said.
    public private(set) var heldKnown = false
    public private(set) var damaged = false
    public private(set) var cuts: [AgentControlCut] = []
    public private(set) var cutsKnown = false
    /// The network filter runs, so a session can be cut.
    public private(set) var cutsAvailable = false
    @ObservationIgnored private var cutsAsked = 0
    public private(set) var running: [AgentControlKey: AgentControlAction] = [:]
    public private(set) var answers: [AgentControlKey: AgentControlAnswer] = [:]
    public private(set) var question: AgentStopQuestion?
    /// The session whose programs of the last answer are listed.
    public private(set) var detailsKey: AgentControlKey?
    private var notices: [AgentControlOrigin: AgentControlKey] = [:]

    @ObservationIgnored private weak var log: AgentLogModel?
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private var asked = 0
    @ObservationIgnored private(set) var engineGone = false

    init(log: AgentLogModel, client: any EngineService) {
        self.log = log; self.client = client
    }

    public func engineDidExit() {
        engineGone = true
        question = nil
    }

    // MARK: What is paused

    /// A read that fails keeps what was known: a paused session must not vanish from the window.
    public func readHeld() async { _ = await readHeldNow() }

    /// False when this read gave nothing.
    private func readHeldNow() async -> Bool {
        guard !engineGone else { return false }
        asked += 1
        let mine = asked
        guard let answer = try? await client.agentlogHeld(), mine == asked else { return false }
        held = answer.sessions.map {
            AgentControlHeld(key: AgentControlKey(agent: $0.agent, session: $0.session),
                             title: AgentLogText.line($0.title, limit: 120),
                             agent: AgentLogText.line($0.agent, limit: 60), since: $0.since)
        }
        damaged = answer.damaged
        heldKnown = true
        return true
    }

    public func isPaused(_ key: AgentControlKey, otherwise: Bool) -> Bool {
        heldKnown ? held.contains { $0.key == key } : otherwise
    }

    // MARK: What is cut

    /// As for what is paused. Without the helper nothing is known about the cuts, and they stay as last read.
    public func readCuts() async {
        guard !engineGone else { return }
        cutsAsked += 1
        let mine = cutsAsked
        guard let answer = try? await client.agentlogCuts(), mine == cutsAsked else { return }
        cutsAvailable = answer.available
        if answer.reason == "no_helper" { return }
        cuts = answer.cuts.map {
            AgentControlCut(key: AgentControlKey(agent: $0.agent, session: $0.session),
                            title: AgentLogText.line($0.title, limit: 120),
                            agent: AgentLogText.line($0.agent, limit: 60), since: $0.since, programs: $0.programs)
        }
        cutsKnown = true
    }

    public func isCut(_ key: AgentControlKey, otherwise: Bool = false) -> Bool {
        cutsKnown ? cuts.contains { $0.key == key } : otherwise
    }

    /// What the "More" menu of a session offers: nothing when it cannot be cut and is not cut.
    public func cutChoice(_ key: AgentControlKey, control: AgentLogCanControl?) -> AgentControlMenuItem? {
        if isCut(key, otherwise: control?.isCut == true) { return .uncut }
        return control?.cut == true ? .cut : nil
    }

    /// The agent of the cuts that were on at that time, when they name one only.
    public func cutAgent(at time: Date) -> String? {
        let names = Set(cuts.filter { $0.since.map { $0 <= time } ?? false }.map(\.agent))
        return names.count == 1 ? names.first : nil
    }

    /// The menu of a row. The list is not told whether Pause can work, so a run at work is offered and the engine's
    /// refusal is shown above the list.
    public func menu(_ row: AgentSessionRow) -> [AgentControlMenuItem] {
        let key = AgentControlKey(row.ref)
        guard running[key] == nil else { return [] }
        if isPaused(key, otherwise: row.paused) { return [.resume, .stop] }
        return row.working ? [.pause, .stop] : []
    }

    // MARK: The actions

    /// The state the engine answered with; nil when nothing was sent or no answer came.
    @discardableResult
    public func pause(_ key: AgentControlKey, from origin: AgentControlOrigin = .page) async -> String? {
        await act(.pause, key, origin)
    }

    @discardableResult
    public func resume(_ key: AgentControlKey, from origin: AgentControlOrigin = .page) async -> String? {
        await act(.resume, key, origin)
    }

    /// It asks nothing: it can be taken back.
    @discardableResult
    public func cut(_ key: AgentControlKey, from origin: AgentControlOrigin = .page) async -> String? {
        await act(.cut, key, origin)
    }

    @discardableResult
    public func uncut(_ key: AgentControlKey, from origin: AgentControlOrigin = .page) async -> String? {
        await act(.uncut, key, origin)
    }

    /// Only for a caller that asked the person before, as the message about a dangerous action does.
    @discardableResult
    func stop(_ key: AgentControlKey) async -> String? { await act(.stop, key, .page) }

    @discardableResult
    private func act(_ action: AgentControlAction, _ key: AgentControlKey,
                     _ origin: AgentControlOrigin) async -> String? {
        // One at a time for a session; set before anything waits, so a second click finds it.
        guard running[key] == nil, !engineGone else { return nil }
        running[key] = action
        answers[key] = nil
        if detailsKey == key { detailsKey = nil }
        if origin != .page { notices[origin] = key }
        var state: String?
        do {
            let result = try await client.agentlogControl(action, agent: key.agent, session: key.session)
            state = result.state
            answers[key] = AgentControlText.answer(result, action: action, titles: titles(result.sessions), agent: key.agent)
        } catch {
            answers[key] = AgentControlAnswer(lines: [AgentControlText.lost(FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1)])
        }
        if action == .cut || action == .uncut {
            await readCuts()
        } else if await !readHeldNow(), action == .pause, state == "paused" || state == "partly",
                  !held.contains(where: { $0.key == key }) {
            // The pause worked and the list could not be read: the session is held, and Continue has to be offered.
            held.append(AgentControlHeld(key: key, title: "", agent: AgentLogText.line(key.agent, limit: 60), since: nil))
        }
        running[key] = nil
        log?.tellHeld()
        return state
    }

    private func titles(_ sessions: [String]) -> [String] {
        sessions.compactMap { id in
            log?.sessions.rows.first { $0.ref.session == id }?.title
                ?? held.first { $0.key.session == id }?.title
                ?? (log?.session.ref?.session == id ? log?.session.head?.title : nil)
        }
    }

    // MARK: Stop

    public func askStop(_ key: AgentControlKey, paused: Bool, from origin: AgentControlOrigin = .page) async {
        guard running[key] == nil, question == nil, !engineGone else { return }
        question = AgentStopQuestion(key: key, agent: key.agent, count: nil, offersPause: !paused, origin: origin)
        guard let programs = try? await client.agentlogPrograms(agent: key.agent, session: key.session, span: nil),
              question?.key == key else { return }
        // The agent itself is named beside the number.
        let now = programs.programs.filter { $0.running && $0.agent.isEmpty }.count
        question?.count = now > 0 ? now : nil
    }

    public func cancelStop() { question = nil }

    public func confirmStop() async {
        guard let q = question else { return }
        question = nil
        await act(.stop, q.key, q.origin)
    }

    public func pauseInstead() async {
        guard let q = question, q.offersPause else { return }
        question = nil
        await act(.pause, q.key, q.origin)
    }

    // MARK: Answers

    /// The session an action of the list or of the strip was for.
    public func notice(_ origin: AgentControlOrigin) -> AgentControlKey? { notices[origin] }

    public func showDetails(_ key: AgentControlKey) {
        if answers[key]?.details.isEmpty == false { detailsKey = key }
    }

    public func closeDetails() { detailsKey = nil }

    /// The person leaves a session's page. A result goes; one that has not come yet shows on return.
    public func left(_ key: AgentControlKey) {
        if running[key] == nil { answers[key] = nil }
        if detailsKey == key { detailsKey = nil }
    }

    public func left(_ origin: AgentControlOrigin) {
        if let key = notices[origin], running[key] == nil { notices[origin] = nil }
    }
}
