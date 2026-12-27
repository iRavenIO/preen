import Foundation

/// The line to the helper. A message that cannot go is lost; the caller then says `helperLost`.
public protocol FilterHelperLine: AnyObject {
    func send(_ message: [UInt8])
}

/// The flows of the system.
public protocol FlowControl: AnyObject {
    /// The answer for a flow that was left waiting.
    func answer(flow: UInt64, allow: Bool)
    /// Open flows that the new rules block: the caller ends them.
    func end(flows: [UInt64])
    /// Whether the process of the audit token still runs.
    func lives(process: Data) -> Bool
}

public let engineMaxOpen = 8192
/// How long a flow waits for the helper to say whether its process is cut. Then it passes: a helper that
/// died must not take the network of the whole Mac.
public let cutCheckNanoseconds: UInt64 = 1_000_000_000
/// How many processes are asked about at once. One more waits for its turn, within the time above.
public let cutMaxWaiting = 256
/// How many flows wait in all. A flow with a process that is known to be cut is blocked before this counts.
public let cutMaxHeld = 2000
/// After this many checks in a row with no answer, nothing is held for a while: a helper that hangs must not
/// slow every connection of the Mac.
public let cutMaxMisses = 3
public let cutPauseNanoseconds: UInt64 = 30_000_000_000
/// How often a broken table is asked for again before the filter says it has a fault.
private let maxAskAgain = 3
/// How old a batch of records without a confirmation is when it is sent again.
public let recordsResendNanoseconds: UInt64 = 30_000_000_000

/// Puts the decision, the waiting flows, the records and the messages together. It has no thread and no
/// clock of its own: the caller makes one call at a time and passes the time in.
public final class FilterEngine {
    private struct Open {
        var facts: FlowFacts
        var by: String?
        var blocked = false
    }

    /// A flow that waits to be told whether one of its processes is cut.
    private struct Held {
        var facts: FlowFacts
        var process: Data?
        var waits: Set<CutProc>
    }

    /// One question to the helper, shared by every flow of the process.
    private struct Check {
        var id: UInt64
        var since: UInt64
        var asked: CutStamp
        /// Asked late, after a wait for its turn: no answer then says nothing about the helper.
        var queued = false
    }

    private let build: String
    private let line: any FilterHelperLine
    /// Weak: the owner of the engine is the one that controls the flows.
    private weak var flows: (any FlowControl)?

    private var rules: FilterRules?
    public private(set) var strict = false
    /// The generation of the rules in use, 0 with none.
    public private(set) var generation: UInt64 = 0
    private var own = OwnCode.nobody
    private var greeted = false
    private var assembly = RulesAssembly()
    private var askedAgain = 0
    private var sendAgain = false
    private var queue = AskQueue()
    private var records = FlowRecords()
    private var open: [UInt64: Open] = [:]
    /// Flows that were allowed after a wait and are not resumed yet.
    private var leaving: [UInt64: FlowFacts] = [:]
    private var cuts = CutList()
    private var cutAssembly = CutAssembly()
    private var held: [UInt64: Held] = [:]
    private var checks: [CutProc: Check] = [:]
    private var lastCheck: UInt64 = 0
    /// Processes that wait to be asked about, with the time their flows began to wait.
    private var queuedChecks: [CutProc: UInt64] = [:]
    /// The keys of `queuedChecks`, oldest first. Some may have left it.
    private var queuedOrder: [CutProc] = []
    /// The causes of the state "fault".
    private var rulesFault = false
    private var cutsBroken = false
    private var readsStuck = false
    /// When the batch of records on its way was last sent.
    private var recordsSent: UInt64 = 0
    /// Checks in a row that ran out of time.
    private var misses = 0
    private var pausedUntil: UInt64 = 0
    /// `cuts_ready` is out and nothing has answered it yet.
    private var cutsUnanswered = false
    public private(set) var notKept: UInt64 = 0

    public init(build: String, line: any FilterHelperLine, flows: any FlowControl) {
        self.build = build
        self.line = line
        self.flows = flows
    }

    /// Without rules nothing is blocked, and the state must say so.
    public var hasRules: Bool { rules != nil }
    public var waiting: Int { queue.waiting }
    public var nextDeadline: UInt64? {
        let check = (checks.values.map(\.since) + queuedChecks.values).min().map { $0 &+ cutCheckNanoseconds }
        return [queue.nextDeadline, check].compactMap { $0 }.min()
    }
    /// The processes whose end the caller reports with `ended(processes:)`.
    public var watching: Bool { queue.watching }
    public var watched: [Data] { queue.watched }
    /// Whether `tick` has something to do, now or later.
    public var hasWork: Bool {
        queue.asking || !checks.isEmpty || !queuedChecks.isEmpty || records.unconfirmed != nil || records.waiting > 0
            || records.dropped > 0
    }

    // MARK: the helper

    public func helperConnected() {
        greeted = false
        cutsUnanswered = false
        misses = 0
        assembly.reset()
        cutAssembly.reset()
        // The helper sends both tables again.
        rulesFault = false
        cutsBroken = false
        send(.hello(build: build))
    }

    /// The last complete rules and cuts stay. Nobody can be asked, so what waits passes.
    public func helperLost(time: Int64) {
        greeted = false
        assembly.reset()
        cutAssembly.reset()
        apply(queue.setSomebody(false), time: time)
        // No answer comes any more. What is in the list stays cut.
        checks = [:]
        queuedChecks = [:]
        queuedOrder = []
        for flow in held.keys.sorted() { finish(flow, now: 0, time: time) }
    }

    public func receive(_ bytes: [UInt8], now: UInt64, time: Int64) {
        defer { askQueued(now: now, time: time) }
        guard let message = FilterHelperMessage.decode(bytes) else {
            // It may have been a part of a table.
            if greeted { askAgain() }
            return
        }
        if case .hello(let code) = message {
            own = code
            greeted = true
            askedAgain = 0
            assembly.reset()
            cutAssembly.reset()
            send(.cutsReady)
            cutsUnanswered = true
            sayState()
            if records.unconfirmed != nil { resendRecords(now: now) } else { sendRecords(now: now) }
            return
        }
        // Nothing counts before the helper said who Preen is.
        guard greeted else { return }
        switch message {
        case .hello:
            break
        case .rules(let part):
            switch assembly.take(part, bytes: bytes.count) {
            case .waiting: break
            case .dropped: askAgain()
            case .complete(let table): use(table, now: now, time: time)
            }
        case .present(let present):
            apply(queue.setSomebody(present, now: now), time: time)
        case .answer(let question, let allow):
            let effects = queue.answer(question: question, allow: allow, now: now, lives: lives)
            apply(effects, time: time, answered: question)
        case .recordsOK(let batch):
            cutsUnanswered = false
            records.confirm(batch)
            sendRecords(now: now)
        case .error(_, _, let question?):
            // It is about that question alone: the records on their way stay.
            apply(queue.refuse(question: question, now: now), time: time, answered: question)
        case .error where cutsUnanswered:
            // An older helper does not know cuts_ready. It answers in order, so this is that answer, and the
            // records on their way stay.
            cutsUnanswered = false
        case .error(let code, _, _) where code == "bad-request":
            records.refused()
            sendAgain = records.unconfirmed != nil
        case .cuts(let part):
            cutsUnanswered = false
            // A broken list is dropped and the last good one stays. The helper sends the next one on a change.
            // Until then it must not count the new cuts as done.
            switch cutAssembly.take(part) {
            case .waiting: break
            case .dropped:
                if !cutsBroken {
                    cutsBroken = true
                    sayState()
                }
            case .complete(let procs):
                cuts.replace(procs)
                cutsChanged(now: now, time: time)
                if cutsBroken {
                    cutsBroken = false
                    sayState()
                }
            }
        case .cutAnswer(let id, let proc, let cut):
            guard let check = checks[proc], check.id == id else { break }
            checks[proc] = nil
            misses = 0
            if !cuts.answer(proc, cut: cut, asked: check.asked), cut {
                // It may have been taken back since. What waits asks again, within the same time.
                ask(proc, since: check.since)
                break
            }
            if cut { cutsChanged(now: now, time: time) }
            resolve(proc, now: now, time: time)
        case .checkFailed(let id):
            guard let proc = checks.first(where: { $0.value.id == id })?.key else { break }
            checks[proc] = nil
            misses = 0
            resolve(proc, now: now, time: time)
        case .error:
            // Not at once: a helper that always says no would be asked without end.
            sendAgain = true
        }
    }

    private func askAgain() {
        assembly.drop()
        // After the fault is said, silence: two sides that do not understand each other would go on without end.
        guard askedAgain <= maxAskAgain else { return }
        askedAgain += 1
        if askedAgain > maxAskAgain {
            rulesFault = true
            sayState()
            return
        }
        // The helper sends the table again only to a filter that says "on".
        send(.state(.on, rules: generation))
        if state == .fault { sayState() }
    }

    private var state: FilterState { rulesFault || cutsBroken || readsStuck ? .fault : .on }

    private func sayState() { send(.state(state, rules: generation)) }

    /// Whether signature reads hang: then no rule for an app is applied to a newly started program.
    public func readsAreStuck(_ stuck: Bool) {
        guard stuck != readsStuck else { return }
        readsStuck = stuck
        sayState()
    }

    private func use(_ table: RulesAssembly.Table, now: UInt64, time: Int64) {
        guard let new = FilterRules(table.rules) else {
            rulesFault = true
            sayState()
            return
        }
        askedAgain = 0
        rulesFault = false
        rules = new
        strict = table.strict
        generation = table.generation
        apply(queue.decideAgain { answer($0) }, time: time)
        apply(queue.setSomebody(table.ask, now: now), time: time)
        endBlocked()
        sayState()
    }

    /// The rules and the cuts together. With no rules ever, only a cut blocks.
    private func answer(_ facts: FlowFacts) -> FlowAnswer {
        let cut = isCut(facts)
        if let rules { return decide(facts, rules: rules, strict: strict, own: own, cut: cut) }
        return cut && !isExempt(facts, own: own) ? .block(cutRuleName) : .allow(.notStrict)
    }

    private func endBlocked() {
        var ended: [UInt64] = []
        for (flow, entry) in open where !entry.blocked {
            if case .block(let rule) = answer(entry.facts) {
                open[flow]?.blocked = true
                open[flow]?.by = rule
                ended.append(flow)
            }
        }
        if !ended.isEmpty { flows?.end(flows: ended.sorted()) }
    }

    // MARK: cuts

    private func isCut(_ facts: FlowFacts) -> Bool { facts.processes.contains { cuts.decide($0) == .cut } }

    /// What waits or runs is judged again.
    private func cutsChanged(now: UInt64, time: Int64) {
        apply(queue.decideAgain { answer($0) }, time: time)
        endBlocked()
        // Cut meanwhile, or nothing is cut any more: no need to wait for the answer.
        for flow in held.keys.sorted() where cuts.isEmpty || held[flow].map({ isCut($0.facts) }) == true {
            finish(flow, now: now, time: time)
        }
    }

    /// The question about this process ended, with an answer or without one.
    private func resolve(_ proc: CutProc, now: UInt64, time: Int64) {
        for flow in held.keys.sorted() {
            guard var entry = held[flow], entry.waits.remove(proc) != nil else { continue }
            held[flow] = entry
            if entry.waits.isEmpty || isCut(entry.facts) { finish(flow, now: now, time: time) }
        }
    }

    /// A held flow goes on to the normal decision.
    private func finish(_ flow: UInt64, now: UInt64, time: Int64) {
        guard let entry = held.removeValue(forKey: flow) else { return }
        guard let allow = judge(flow, entry.facts, process: entry.process, now: now, time: time) else { return }
        if allow { leaving[flow] = entry.facts }
        flows?.answer(flow: flow, allow: allow)
    }

    /// Asks the helper about the processes of the flow that are not known. False when nothing has to wait.
    private func hold(_ flow: UInt64, _ facts: FlowFacts, process: Data?, now: UInt64) -> Bool {
        if !greeted || cuts.isEmpty || isExempt(facts, own: own) || isCut(facts) { return false }
        var unknown = facts.processes.filter { cuts.decide($0) == .unknown }
        if unknown.isEmpty || held.count >= cutMaxHeld { return false }
        if misses >= cutMaxMisses {
            if now < pausedUntil { return false }
            // One check is tried. More flows of that process wait with it.
            if checks.isEmpty {
                unknown = [unknown[0]]
            } else if !unknown.allSatisfy({ checks[$0] != nil }) {
                return false
            }
        }
        held[flow] = Held(facts: facts, process: process, waits: Set(unknown))
        // The limit counts processes: a flow of a process already asked about costs no message. Flows that
        // ended leave their question behind until its time is over.
        for proc in unknown where checks[proc] == nil && queuedChecks[proc] == nil {
            if checks.count < cutMaxWaiting {
                ask(proc, since: now)
            } else {
                queuedChecks[proc] = now
                queuedOrder.append(proc)
            }
        }
        return true
    }

    /// Sends the checks that waited for their turn, as far as there is room.
    private func askQueued(now: UInt64, time: Int64) {
        var next = 0
        while next < queuedOrder.count, checks.count < cutMaxWaiting, misses < cutMaxMisses {
            let proc = queuedOrder[next]
            next += 1
            guard let since = queuedChecks.removeValue(forKey: proc) else { continue }
            if cuts.decide(proc) == .unknown {
                ask(proc, since: since, queued: true)
            } else {
                resolve(proc, now: now, time: time)
            }
        }
        queuedOrder.removeFirst(next)
        if queuedOrder.count > 2 * queuedChecks.count + 16 { queuedOrder.removeAll { queuedChecks[$0] == nil } }
    }

    private func ask(_ proc: CutProc, since: UInt64, queued: Bool = false) {
        lastCheck += 1
        checks[proc] = Check(id: lastCheck, since: since, asked: cuts.stamp, queued: queued)
        send(.cutCheck(id: lastCheck, proc))
    }

    // MARK: flows

    /// The verdict at once, true for allow; nil when the flow waits and `FlowControl.answer` follows.
    public func newFlow(_ flow: UInt64, _ facts: FlowFacts, process: Data? = nil, now: UInt64, time: Int64) -> Bool? {
        if queue.isWaiting(flow) || held[flow] != nil { return nil }
        if hold(flow, facts, process: process, now: now) { return nil }
        return judge(flow, facts, process: process, now: now, time: time)
    }

    private func judge(_ flow: UInt64, _ facts: FlowFacts, process: Data?, now: UInt64, time: Int64) -> Bool? {
        // With no rules ever, everything but a cut passes: a fault in Preen must not cut the Mac off.
        switch answer(facts) {
        case .allow:
            keep(flow, facts, by: nil)
            return true
        case .block(let rule):
            record(FlowRecord(facts, blocked: true, by: rule, time: time), of: facts)
            return false
        case .ask:
            let effects = queue.add(flow: flow, facts: facts, process: process, now: now, lives: lives)
            return apply(effects, time: time, current: flow)
        }
    }

    /// For a flow that waited and is to be allowed, just before it is resumed: false when a block came
    /// in the meantime.
    public func resume(_ flow: UInt64, allow: Bool, time: Int64) -> Bool {
        let waited = leaving.removeValue(forKey: flow)
        guard allow else { return false }
        guard let facts = open[flow]?.facts ?? waited else { return true }
        guard case .block(let rule) = answer(facts) else {
            // A block that came and went again: the flow goes out.
            open[flow]?.blocked = false
            return true
        }
        open[flow] = nil
        record(FlowRecord(facts, blocked: true, by: rule, time: time), of: facts)
        return false
    }

    public func ended(_ flow: UInt64, bytesIn: UInt64, bytesOut: UInt64, time: Int64) {
        leaving[flow] = nil
        // It ended before the helper answered: it never got out, and nothing was decided.
        if let gone = held.removeValue(forKey: flow) {
            for proc in gone.waits where queuedChecks[proc] != nil {
                if !held.values.contains(where: { $0.waits.contains(proc) }) { queuedChecks[proc] = nil }
            }
            return
        }
        let waited = queue.drop(flow: flow, lives: lives)
        if let facts = waited.facts {
            // It never got out, and nobody answered for it.
            record(FlowRecord(facts, blocked: true, by: "no-answer", time: time), of: facts)
            apply(waited.effects, time: time)
            return
        }
        guard let entry = open.removeValue(forKey: flow) else { return }
        record(
            FlowRecord(
                entry.facts, blocked: entry.blocked, by: entry.by, time: time, bytesIn: bytesIn, bytesOut: bytesOut),
            of: entry.facts)
    }

    /// A flow that was allowed after it could no longer be resumed: it never went out.
    public func expired(_ flow: UInt64, time: Int64) {
        let waited = leaving.removeValue(forKey: flow)
        guard let facts = open.removeValue(forKey: flow)?.facts ?? waited else { return }
        record(FlowRecord(facts, blocked: true, by: "no-answer", time: time), of: facts)
    }

    /// An open flow put out of the caller's table to make room. It still runs, so it is not told as ended,
    /// only counted. No later rule or cut reaches it.
    public func forget(_ flow: UInt64) {
        leaving[flow] = nil
        if open.removeValue(forKey: flow) != nil { records.drop() }
    }

    public func ended(processes: some Sequence<Data>) { apply(queue.ended(processes: processes), time: 0) }

    private func lives(_ process: Data) -> Bool { flows?.lives(process: process) ?? false }

    public func tick(now: UInt64, time: Int64) {
        apply(queue.tick(now: now), time: time)
        func over(_ since: UInt64) -> Bool { now >= since && now - since >= cutCheckNanoseconds }
        // Those that never got their turn pass too.
        for proc in queuedOrder where queuedChecks[proc].map(over) == true {
            queuedChecks[proc] = nil
            resolve(proc, now: now, time: time)
        }
        let late = checks.filter { over($0.value.since) }
        let asked = late.values.filter { !$0.queued }.count
        if asked > 0 {
            misses += asked
            if misses >= cutMaxMisses { pausedUntil = now &+ cutPauseNanoseconds }
        }
        for (proc, _) in late.sorted(by: { $0.value.id < $1.value.id }) {
            checks[proc] = nil
            resolve(proc, now: now, time: time)
        }
        let old = now >= recordsSent && now - recordsSent >= recordsResendNanoseconds
        if sendAgain || old { resendRecords(now: now) }
        sendAgain = false
        sendRecords(now: now)
        askQueued(now: now, time: time)
    }

    private func keep(_ flow: UInt64, _ facts: FlowFacts, by: String?) {
        // Never blocked and never recorded, so it takes no place from another flow.
        if facts.isLoopback { return }
        if open.count >= engineMaxOpen, open[flow] == nil {
            notKept += 1
            records.drop()
            return
        }
        open[flow] = Open(facts: facts, by: by)
    }

    private func record(_ record: FlowRecord, of facts: FlowFacts) {
        // Traffic inside the Mac is no request of the network.
        if !facts.isLoopback { records.add(record) }
    }

    /// Gives the verdict of `current` back instead of passing it to `FlowControl`.
    @discardableResult
    private func apply(_ effects: [AskEffect], time: Int64, current: UInt64? = nil, answered: UInt64? = nil) -> Bool? {
        var verdict: Bool?
        for effect in effects {
            switch effect {
            case .ask(let question): send(.ask(question))
            case .askEnd(let id):
                if id != answered { send(.askEnd(id)) }
            case .release(let r):
                let by: String? =
                    switch r.why {
                    case .answered: "answer"
                    case .noAnswer: "no-answer"
                    case .tooMany: "too-many"
                    case .notAsked: "not-asked"
                    case .decided(.block(let rule)): rule
                    case .decided: nil
                    }
                if r.allow {
                    keep(r.flow, r.facts, by: by)
                } else {
                    record(FlowRecord(r.facts, blocked: true, by: by, time: time), of: r.facts)
                }
                if r.flow == current {
                    verdict = r.allow
                } else {
                    if r.allow { leaving[r.flow] = r.facts }
                    flows?.answer(flow: r.flow, allow: r.allow)
                }
            }
        }
        return verdict
    }

    private func sendRecords(now: UInt64) {
        guard greeted, let batch = records.nextBatch() else { return }
        recordsSent = now
        send(.records(batch))
    }

    /// The helper knows a batch it has taken and confirms it without storing it twice.
    private func resendRecords(now: UInt64) {
        guard greeted, let batch = records.unconfirmed else { return }
        recordsSent = now
        send(.records(batch))
    }

    /// Before the greeting only the greeting goes out.
    private func send(_ request: FilterRequest) {
        if case .hello = request {} else if !greeted { return }
        line.send(request.encoded())
    }
}
