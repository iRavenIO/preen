import Foundation

public let askMaxWaiting = 256
public let askMaxKept = 4096
/// How long a question waits for its answer.
public let askNanoseconds: UInt64 = 60_000_000_000
/// How long the word that somebody is there holds. The helper repeats it, so a helper that hangs does
/// not leave flows to wait for a person who is never asked.
public let askPresenceNanoseconds: UInt64 = 15_000_000_000
/// How long an app is not asked about after the helper refused its question.
public let askRefusedNanoseconds: UInt64 = 60_000_000_000
/// How many processes can keep an answer alive.
public let askMaxProcesses = 1024
public let unknownProgramName = "An unknown program"

/// Who one question and one kept answer are about.
struct SubjectKey: Hashable, Sendable {
    var identifier: String
    var team: String?
    var bundleID: String?
    var valid: Bool
    var apple: Bool
    var code: String

    /// Nil when nothing tells this code apart: then nothing is shared with it.
    init?(_ facts: CodeFacts) {
        // One app has several helper programs: with a proven team they are one app to the person.
        if let team = facts.validTeam, let app = facts.bundleID {
            identifier = ""
            self.team = team
            bundleID = app
            valid = true
            apple = false
            code = ""
            return
        }
        // A team or Apple with a valid signature proves the identifier. Else the code itself counts.
        let trusted = facts.validApple || facts.validTeam != nil
        if !trusted, facts.codeID.isEmpty { return nil }
        identifier = facts.identifier
        team = facts.team
        bundleID = facts.bundleID
        valid = facts.valid
        apple = facts.apple
        code = trusted ? "" : facts.codeID
    }
}

/// An answer for one direction says nothing about the other.
struct AskKey: Hashable, Sendable {
    var subject: SubjectKey
    var way: FlowWay
}

/// The processes that keep an answer alive, by audit token. When it is full one more is not taken, so
/// its answer is not kept for it.
struct ProcessBook: Sendable {
    private var keys: [Data: Set<AskKey>] = [:]
    private var tokens: [AskKey: Set<Data>] = [:]

    var isEmpty: Bool { keys.isEmpty }
    var all: [Data] { Array(keys.keys) }
    func first(_ key: AskKey) -> Data? { tokens[key]?.first }

    mutating func join(_ token: Data, _ key: AskKey) {
        if keys[token] == nil, keys.count >= askMaxProcesses { return }
        keys[token, default: []].insert(key)
        tokens[key, default: []].insert(token)
    }

    /// The process ended. Gives the keys that no process holds any more.
    mutating func leave(_ token: Data) -> [AskKey] {
        var empty: [AskKey] = []
        for key in keys.removeValue(forKey: token) ?? [] {
            tokens[key]?.remove(token)
            if tokens[key]?.isEmpty == true {
                tokens[key] = nil
                empty.append(key)
            }
        }
        return empty
    }

    mutating func drop(_ key: AskKey) {
        for token in tokens.removeValue(forKey: key) ?? [] {
            keys[token]?.remove(key)
            if keys[token]?.isEmpty == true { keys[token] = nil }
        }
    }
}

public struct Question: Equatable, Sendable {
    public var id: UInt64
    public var name: String
    public var bundleID: String?
    public var team: String?
    public var host: String?
    public var address: [UInt8]
    public var port: UInt16
    public var canAlways: Bool
    /// For one that comes in, the port is this Mac's.
    public var way: FlowWay
}

/// Why a flow left the queue.
public enum WaitEnd: Equatable, Sendable {
    case answered, noAnswer, tooMany, notAsked
    case decided(FlowAnswer)
}

public struct Release: Equatable, Sendable {
    public var flow: UInt64
    public var facts: FlowFacts
    public var allow: Bool
    public var why: WaitEnd
}

public enum AskEffect: Equatable, Sendable {
    case ask(Question)
    case askEnd(UInt64)
    case release(Release)
}

/// The flows that wait in strict mode. Every flow put in comes out as exactly one release.
public struct AskQueue: Sendable {
    private struct Waiting: Sendable {
        var flow: UInt64
        var facts: FlowFacts
    }

    private struct Pending: Sendable {
        var key: AskKey?
        var since: UInt64
        /// What the question was made from, for the rules once no flow waits.
        var facts: FlowFacts
        var flows: [Waiting]
    }

    private var pending: [UInt64: Pending] = [:]
    private var bySubject: [AskKey: UInt64] = [:]
    private var waitingFlows = Set<UInt64>()
    private var kept: [AskKey: Bool] = [:]
    /// The keys of `kept`, oldest first.
    private var keptOrder: [AskKey] = []
    private var book = ProcessBook()
    /// Until when an app is not asked about again.
    private var refused: [AskKey: UInt64] = [:]
    private var lastQuestion: UInt64 = 0
    private var presentUntil: UInt64 = 0
    /// Until the helper says so, there is nobody, and flows pass.
    public private(set) var somebody = false

    public init() {}

    public var waiting: Int { waitingFlows.count }
    /// A question can be open with no flow left, and its time still has to end it.
    public var asking: Bool { !pending.isEmpty }
    public var keptAnswers: Int { kept.count }
    public var watching: Bool { !book.isEmpty }
    /// The processes whose end the caller has to report with `ended`.
    public var watched: [Data] { book.all }

    public var nextDeadline: UInt64? {
        let next = pending.values.map { $0.since &+ askNanoseconds }.min()
        return next.map { somebody ? min($0, presentUntil) : $0 }
    }

    public func isWaiting(_ flow: UInt64) -> Bool { waitingFlows.contains(flow) }

    /// A flow that `decide` answered with "ask". A flow already waiting is not taken twice. `process` is
    /// the audit token of the code that `facts.subject` speaks of; `lives` says whether one still runs.
    public mutating func add(
        flow: UInt64, facts: FlowFacts, process: Data? = nil, now: UInt64, lives: (Data) -> Bool = { _ in true }
    ) -> [AskEffect] {
        var effects = tick(now: now)
        if waitingFlows.contains(flow) { return effects }
        let key = facts.subject.flatMap(SubjectKey.init).map { AskKey(subject: $0, way: facts.way) }
        func release(_ allow: Bool, _ why: WaitEnd) -> [AskEffect] {
            effects + [.release(Release(flow: flow, facts: facts, allow: allow, why: why))]
        }
        if let key, kept[key] != nil, runs(key, lives), let allow = kept[key] {
            if let process { book.join(process, key) }
            return release(allow, .answered)
        }
        if !somebody { return release(true, .notAsked) }
        if let key, let until = refused[key] {
            if now < until { return release(true, .notAsked) }
            refused[key] = nil
        }
        // The helper takes only so many questions, and one it refuses lets its flow pass. So a flow that would
        // open one more is blocked, also when the flows of the open ones have ended.
        let joins = key.map { bySubject[$0] != nil } ?? false
        if waitingFlows.count >= askMaxWaiting || (!joins && pending.count >= askMaxWaiting) {
            return release(false, .tooMany)
        }
        waitingFlows.insert(flow)
        if let key, let process { book.join(process, key) }
        if let key, let id = bySubject[key] {
            pending[id]?.flows.append(Waiting(flow: flow, facts: facts))
            return effects
        }
        lastQuestion += 1
        pending[lastQuestion] = Pending(key: key, since: now, facts: facts, flows: [Waiting(flow: flow, facts: facts)])
        if let key { bySubject[key] = lastQuestion }
        effects.append(.ask(Self.question(lastQuestion, facts)))
        return effects
    }

    private static func question(_ id: UInt64, _ facts: FlowFacts) -> Question {
        let code = facts.subject
        let bundleID = [code?.bundleID, code?.identifier].compactMap { $0 }.first(where: isBundleID)
        let name = code.map { shownName($0) } ?? unknownProgramName
        return Question(
            id: id, name: name, bundleID: bundleID, team: code?.validTeam, host: facts.host,
            address: facts.address, port: facts.port,
            // Without a proven team a rule for a copy that lies about its name would hit the real app.
            canAlways: bundleID != nil && code?.validTeam != nil, way: facts.way)
    }

    /// The person's answer. One for a question that ended changes nothing. It is kept only while a
    /// process of the app runs; else it decides what waits and no more.
    public mutating func answer(
        question: UInt64, allow: Bool, now: UInt64, lives: (Data) -> Bool = { _ in true }
    ) -> [AskEffect] {
        var effects = tick(now: now)
        guard let ended = take(question) else { return effects }
        if let key = ended.key {
            if runs(key, lives) { keep(key, allow) } else { tidy(key) }
        }
        effects += ended.flows.map { .release(Release(flow: $0.flow, facts: $0.facts, allow: allow, why: .answered)) }
        return effects
    }

    /// The helper did not take the question: nobody will see it, so what waits passes.
    public mutating func refuse(question: UInt64, now: UInt64) -> [AskEffect] {
        var effects = tick(now: now)
        guard let ended = take(question) else { return effects }
        if let key = ended.key {
            refused = refused.filter { now < $0.value }
            if refused.count < askMaxKept { refused[key] = now &+ askRefusedNanoseconds }
            tidy(key)
        }
        effects += ended.flows.map { .release(Release(flow: $0.flow, facts: $0.facts, allow: true, why: .notAsked)) }
        return effects
    }

    /// A waiting flow ended before its verdict. Nil facts when it did not wait. While the app runs, the
    /// question stays: the person may be reading it, and the app tries again.
    public mutating func drop(
        flow: UInt64, lives: (Data) -> Bool = { _ in true }
    ) -> (facts: FlowFacts?, effects: [AskEffect]) {
        guard waitingFlows.remove(flow) != nil else { return (nil, []) }
        for (id, q) in pending {
            guard let at = q.flows.firstIndex(where: { $0.flow == flow }) else { continue }
            let facts = q.flows[at].facts
            pending[id]?.flows.remove(at: at)
            if q.flows.count > 1 { return (facts, []) }
            if let key = q.key, runs(key, lives) { return (facts, []) }
            if let key = take(id)?.key { tidy(key) }
            return (facts, [.askEnd(id)])
        }
        return (nil, [])
    }

    /// Ends the questions that waited too long, and the presence that was not repeated.
    public mutating func tick(now: UInt64) -> [AskEffect] {
        var effects: [AskEffect] = []
        if somebody, now >= presentUntil { effects = setSomebody(false) }
        for id in pending.keys.sorted() {
            guard let q = pending[id], now >= q.since, now - q.since >= askNanoseconds, let ended = take(id) else {
                continue
            }
            if let key = ended.key { tidy(key) }
            effects.append(.askEnd(id))
            effects += ended.flows.map {
                .release(Release(flow: $0.flow, facts: $0.facts, allow: false, why: .noAnswer))
            }
        }
        return effects
    }

    /// `now` counts only for "somebody is there".
    public mutating func setSomebody(_ present: Bool, now: UInt64 = 0) -> [AskEffect] {
        somebody = present
        if present {
            presentUntil = now &+ askPresenceNanoseconds
            return []
        }
        var effects: [AskEffect] = []
        for id in pending.keys.sorted() {
            guard let ended = take(id) else { continue }
            if let key = ended.key { tidy(key) }
            effects.append(.askEnd(id))
            effects += ended.flows.map {
                .release(Release(flow: $0.flow, facts: $0.facts, allow: true, why: .notAsked))
            }
        }
        return effects
    }

    /// After the rules or the strict switch changed: lets out what is now decided.
    public mutating func decideAgain(_ decision: (FlowFacts) -> FlowAnswer) -> [AskEffect] {
        var effects: [AskEffect] = []
        for id in pending.keys.sorted() {
            guard let q = pending[id] else { continue }
            if q.flows.isEmpty, decision(q.facts) == .ask { continue }
            var stay: [Waiting] = []
            for w in q.flows {
                let answer = decision(w.facts)
                if answer == .ask {
                    stay.append(w)
                    continue
                }
                var allow = true
                if case .block = answer { allow = false }
                waitingFlows.remove(w.flow)
                effects.append(.release(Release(flow: w.flow, facts: w.facts, allow: allow, why: .decided(answer))))
            }
            pending[id]?.flows = stay
            if stay.isEmpty {
                if let key = take(id)?.key { tidy(key) }
                effects.append(.askEnd(id))
            }
        }
        return effects
    }

    /// These processes ended. An answer whose last process is gone ends with it, and so does a question
    /// that no flow waits for.
    @discardableResult
    public mutating func ended(processes: some Sequence<Data>) -> [AskEffect] {
        var effects: [AskEffect] = []
        for process in processes {
            for key in book.leave(process) {
                forget(key)
                if let id = bySubject[key], pending[id]?.flows.isEmpty == true {
                    _ = take(id)
                    effects.append(.askEnd(id))
                }
            }
        }
        return effects
    }

    /// Whether a process of the app still runs. Those found ended leave at once: the look that reports
    /// them comes only now and then.
    private mutating func runs(_ key: AskKey, _ lives: (Data) -> Bool) -> Bool {
        while let process = book.first(key) {
            if lives(process) { return true }
            for gone in book.leave(process) { forget(gone) }
        }
        return false
    }

    private mutating func forget(_ key: AskKey) {
        guard kept.removeValue(forKey: key) != nil else { return }
        keptOrder.removeAll { $0 == key }
    }

    /// Processes are watched only for an open question or a kept answer.
    private mutating func tidy(_ key: AskKey) {
        if kept[key] == nil, bySubject[key] == nil { book.drop(key) }
    }

    private mutating func keep(_ key: AskKey, _ allow: Bool) {
        if kept.updateValue(allow, forKey: key) == nil { keptOrder.append(key) }
        if keptOrder.count > askMaxKept {
            let oldest = keptOrder.removeFirst()
            kept.removeValue(forKey: oldest)
            tidy(oldest)
        }
    }

    private mutating func take(_ id: UInt64) -> Pending? {
        guard let q = pending.removeValue(forKey: id) else { return nil }
        if let key = q.key { bySubject.removeValue(forKey: key) }
        for w in q.flows { waitingFlows.remove(w.flow) }
        return q
    }
}
