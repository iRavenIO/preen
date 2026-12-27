import Foundation
import Observation

/// The questions of strict mode: asks the engine for them, holds them, and sends the person's answers. It asks
/// whatever the window knows: a person who is no administrator cannot read the firewall's state and is still
/// asked. Nothing here answers by itself: a question whose time ends only leaves.
@MainActor @Observable
public final class StrictModel {
    public static let pause: Duration = .milliseconds(500)
    public static let slowPause: Duration = .seconds(5)
    /// The helper takes a window that is silent for 3 seconds as gone, so under strict mode a failed poll is
    /// tried again at once, this many in a row.
    public static let quickTries = 6
    /// The least time between two reads of the rules after one failed.
    public static let readAgainAfter: TimeInterval = 5
    /// A poll without an answer is given up, so that the next one can go.
    public static let answerLimit: Duration = .seconds(5)
    /// A new panel takes no click or key for this long: one meant for something else must not allow an app.
    public static let armAfter: TimeInterval = 0.5
    /// The time the helper gives a question.
    public static let longest = 60

    /// The open questions, oldest first.
    public private(set) var questions: [FwAsk] = []
    /// "Always" of the question shown. Off for each new one.
    public private(set) var always = false
    /// Why the last answer did not go through.
    public private(set) var line: String?
    private var answering: Set<UInt64> = []

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let firewall: @MainActor () -> FirewallModel?
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private let now: @Sendable () -> Date
    /// Called when the questions change, so the panel follows.
    @ObservationIgnored public var onChange: (@MainActor () -> Void)?
    @ObservationIgnored private var deadlines: [UInt64: Date] = [:]
    /// Questions already answered, until the helper stops naming them.
    @ObservationIgnored private var done: Set<UInt64> = []
    @ObservationIgnored private var armedAt: Date?
    @ObservationIgnored private var loop: Task<Void, Never>?
    @ObservationIgnored private var stopped = false
    /// The model whose state is read for "Always" or was, so that it is read once.
    @ObservationIgnored private weak var readFor: FirewallModel?
    @ObservationIgnored private var readFailed: Date?
    @ObservationIgnored private var failures = 0
    /// What the last good answer said.
    @ObservationIgnored private var strict = false
    @ObservationIgnored private(set) var ruleRead: Task<Void, Never>?

    public init(client: any EngineService, firewall: @escaping @MainActor () -> FirewallModel?,
                ticker: any MemoryTicker = SystemTicker(), now: @escaping @Sendable () -> Date = { Date() }) {
        self.client = client; self.firewall = firewall; self.ticker = ticker; self.now = now
    }

    /// The question shown: the oldest. New ones join behind it, so it never changes under the person's hand.
    public var current: FwAsk? { questions.first }
    public var busy: Bool { current.map { answering.contains($0.id) } ?? false }

    /// Starts the one loop. A second call does nothing.
    public func start() {
        guard loop == nil else { return }
        stopped = false
        loop = Task { [weak self] in
            while !Task.isCancelled {
                guard let pause = await self?.step(), let ticker = self?.ticker else { return }
                do { try await ticker.sleep(pause) } catch { return }
            }
        }
    }

    public func stop() {
        stopped = true
        loop?.cancel()
        loop = nil
        take([])
    }

    /// The window's own state says that a question can come.
    private var expected: Bool {
        guard let s = firewall()?.current else { return false }
        return s.enabled && s.strict == true
    }

    /// One turn: at most one question to the engine. Gives the pause before the next turn.
    @discardableResult
    public func step() async -> Duration {
        expire()
        guard !stopped else { return Self.slowPause }
        let client = self.client
        let reply = await answered(within: Self.answerLimit, on: ticker) { try? await client.firewallAsks() }
        guard !stopped else { return Self.slowPause }
        guard case let reply?? = reply else {
            failures += 1
            return strict && failures < Self.quickTries ? Self.pause : Self.slowPause
        }
        failures = 0
        strict = reply.strict
        take(reply.strict ? reply.asks : [])
        readRules()
        return reply.strict || expected ? Self.pause : Self.slowPause
    }

    /// "Always" needs the rules in force: they are read once when a question could have it, and again after
    /// a read that failed.
    private func readRules() {
        guard let fw = firewall(), fw.current == nil, readFor !== fw, questions.contains(where: Self.couldHaveRule),
              readFailed.map({ now().timeIntervalSince($0) >= Self.readAgainAfter }) ?? true
        else { return }
        readFor = fw
        ruleRead = Task { [weak self] in
            await fw.load()
            guard let self else { return }
            if fw.current == nil {
                readFor = nil
                readFailed = now()
            }
            onChange?()
        }
    }

    private static func couldHaveRule(_ q: FwAsk) -> Bool { q.canAlways && q.bundleID != nil && q.team != nil }

    /// "Always" shows only when the rules were read and the person may change them.
    public func offersAlways(_ q: FwAsk) -> Bool {
        guard Self.couldHaveRule(q), let fw = firewall(), fw.current != nil else { return false }
        return fw.filter?.state != .notAdmin
    }

    private func take(_ asks: [FwAsk]) {
        done.formIntersection(asks.map(\.id))
        let open = asks.filter { !done.contains($0.id) && $0.secondsLeft > 0 }
        let t = now()
        deadlines = Dictionary(open.map { ($0.id, t.addingTimeInterval(TimeInterval($0.secondsLeft))) },
                               uniquingKeysWith: { a, _ in a })
        set(open)
    }

    private func set(_ new: [FwAsk]) {
        guard new != questions else { return }
        if new.first?.id != current?.id {
            always = false
            line = nil
            armedAt = nil
        }
        questions = new
        onChange?()
    }

    /// Drops the questions whose time ended. Sends nothing: the helper blocked that connection itself.
    public func expire() {
        let t = now()
        set(questions.filter { (deadlines[$0.id] ?? t) > t })
    }

    public func secondsLeft(_ id: UInt64) -> Int {
        guard let end = deadlines[id] else { return 0 }
        return max(0, Int(end.timeIntervalSince(now()).rounded(.up)))
    }

    /// The part of the helper's time left, from 1 to 0.
    public func fraction(_ id: UInt64) -> Double {
        guard let end = deadlines[id] else { return 0 }
        return max(0, min(1, end.timeIntervalSince(now()) / TimeInterval(Self.longest)))
    }

    // MARK: The answers

    /// The panel with this question came on the screen: clicks count after `armAfter`.
    public func presented(_ id: UInt64) {
        guard current?.id == id else { return }
        armedAt = now().addingTimeInterval(Self.armAfter)
    }

    public var armed: Bool {
        guard let armedAt else { return false }
        return now() >= armedAt
    }

    public func setAlways(_ on: Bool, for id: UInt64) {
        guard armed, !busy, let q = current, q.id == id, offersAlways(q) else { return }
        always = on
    }

    /// "Allow" or "Block". With "Always" the rule comes first, through the owner check; only a rule that was
    /// accepted lets the answer follow.
    public func answer(_ id: UInt64, allow: Bool) async {
        guard armed, let q = current, q.id == id, !answering.contains(id) else { return }
        let makeRule = always && offersAlways(q)
        answering.insert(id)
        defer { answering.remove(id) }
        line = nil
        if makeRule, !(await rule(for: q, allow: allow)) { return }
        do {
            try await client.firewallAnswer(question: id, allow: allow)
            finished(id)
        } catch {
            let (code, words) = FirewallModel.split(error)
            if code == "gone" { finished(id) } else { say(words, for: id) }
        }
    }

    /// True when a rule for the app stands, new or old.
    private func rule(for q: FwAsk, allow: Bool) async -> Bool {
        guard let fw = firewall(), let state = fw.current, let bundle = q.bundleID, let team = q.team else {
            say(FirewallText.noAnswer, for: q.id)
            return false
        }
        let action = allow ? "allow" : "block"
        if Self.hasRule(action, direction: q.direction, bundle: bundle, team: team, in: state) { return true }
        let new = FwNewRule.about(FwApp(bundleID: bundle, teamID: team, name: q.name), action: action, direction: q.direction)
        switch await fw.add(new) {
        case .done: return true
        case .busy: say(FirewallAsk.panelBusy, for: q.id)
        case .notApproved(let words), .badRequest(let words), .failed(let words): say(words, for: q.id)
        }
        return false
    }

    /// A rule of another team is for another app, whatever its name: it does not count.
    static func hasRule(_ action: String, direction: String, bundle: String, team: String, in state: FwState) -> Bool {
        state.rules.contains { r in
            r.kind == "app" && r.action == action && !r.off && (r.direction == direction || r.direction == "both")
                && r.app?.bundleID == bundle && r.app?.teamID == team
        }
    }

    private func say(_ words: String, for id: UInt64) {
        if current?.id == id { line = words }
    }

    private func finished(_ id: UInt64) {
        done.insert(id)
        set(questions.filter { $0.id != id })
    }
}

/// What the one panel shows next, over the questions of strict mode, the message about a dangerous action of an
/// agent and the cards of blocked sites. A question comes first, because a program waits for it, then the message,
/// then the cards. What is on the screen stays until it is over, with two exceptions for a question: it takes the
/// place of a card unless the card's owner check runs, and of the message unless it is pausing or stopping.
public enum AskOrder {
    public enum Shown: Equatable, Sendable { case nothing, question, card(checking: Bool), warning(busy: Bool) }
    public enum Next: Equatable, Sendable { case keep, question, warning, card, nothing }

    /// The message on the screen, as `next` takes it.
    public static func message(_ phase: AgentWarningPhase?) -> Shown {
        .warning(busy: phase == .pausing || phase == .stopping)
    }

    /// `paused`: the message only says that an agent is held. It stays until the person chooses, which can take hours,
    /// so everything else goes before it and it comes back after.
    public static func next(shown: Shown, question: Bool, warning: Bool = false, paused: Bool = false,
                            cards: Int) -> Next {
        switch shown {
        case .question: .keep
        case .card(let checking): question && !checking ? .question : .keep
        case .warning(let busy): question && !busy ? .question : paused && cards > 0 ? .card : .keep
        case .nothing:
            question ? .question : warning && !(paused && cards > 0) ? .warning : cards > 0 ? .card : .nothing
        }
    }
}
