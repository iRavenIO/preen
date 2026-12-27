import os

/// One connection to the helper.
public protocol HelperChannel: Sendable {
    /// `reply` gets nil when no reply will come.
    func send(_ message: [UInt8], reply: @escaping @Sendable ([UInt8]?) -> Void)
    func cancel()
}

/// The monitor's side of the talk with the helper: it asks about files, takes
/// the helper's table and connects again when the line is lost.
/// No closure is called and no channel used while the lock is held.
public final class HelperLink: FileChecker, Sendable {
    /// Makes a channel. Pushed messages must arrive one at a time and in order.
    public typealias Connector = @Sendable (
        _ onMessage: @escaping @Sendable ([UInt8]) -> Void, _ onClosed: @escaping @Sendable () -> Void
    ) -> any HelperChannel

    static let maxWaiting = 256
    /// The most messages that wait for the helper at once.
    static let maxQueued = 4096
    // Room is left for every waiting check and the one state report, so that
    // no message a program waits for is ever dropped for another.
    static let maxPosts = maxQueued - maxWaiting - 1
    /// The most paths, and started programs, kept while there is no connection.
    static let maxKept = 1000
    private static let maxParts = 1024
    private static let second: UInt64 = 1_000_000_000
    private static let longestWait: UInt64 = 30

    private enum Phase {
        case idle, connecting, greeting, ready, waiting, replaced
    }

    private struct Report: Equatable {
        var state: MonitorState
        var gaps: UInt64
    }

    private struct Change {
        var file: FileIdentity?
        var program: Bool
    }

    private struct State {
        var engine: MonitorEngine?
        var phase = Phase.idle
        // Rises with each connection and each loss, so that late news is told apart.
        var generation: UInt64 = 0
        var channel: (any HelperChannel)?
        var waiting: [UInt64: @Sendable (CheckResult) -> Void] = [:]
        var nextCheck: UInt64 = 0
        var nextWait: UInt64 = 1
        var parts: [TablePart] = []
        var own: MonitorState?
        var gaps: UInt64 = 0
        var sent: Report?
        var reporting = false
        // What the helper was last told of following, and whether that message still waits for its answer.
        var followSaid = false
        var followSaying = false
        // Posted and not yet answered, and those of them not yet handed to the channel.
        var posted: [UInt64: MonitorRequest] = [:]
        var nextPost: UInt64 = 0
        var outbox: [UInt64] = []
        var sending = false
        // Waiting for a connection: each changed path once, in the order it came.
        var changes: [String: Change] = [:]
        var changeOrder: [String] = []
        var ran: [MonitorRequest] = []
    }

    private let build: String
    private let connector: Connector
    private let clock: any MonitorClock
    private let follower: Follower?
    private let state = OSAllocatedUnfairLock(uncheckedState: State())

    public init(
        build: String, clock: any MonitorClock, follower: Follower? = nil, connector: @escaping Connector
    ) {
        self.follower = follower
        self.build = build
        self.clock = clock
        self.connector = connector
        follower?.onHearsChanged { [weak self] in self?.sayFollow() }
    }

    public func start(engine: MonitorEngine) {
        let first = state.withLockUnchecked { s in
            guard s.engine == nil else { return false }
            s.engine = engine
            return true
        }
        if first { connect() }
    }

    /// `follow_ready` goes out only when the greeting is done and the follower hears what programs do, and
    /// is taken back when it no longer does. One message at a time, so that they keep their order.
    /// A helper that does not know it answers with an error: then nothing is followed, and the rest goes on.
    private func sayFollow() {
        guard let follower else { return }
        let next: (Bool, any HelperChannel, UInt64)? = state.withLockUnchecked { s in
            guard s.phase == .ready, !s.followSaying, let channel = s.channel, follower.hears != s.followSaid
            else { return nil }
            s.followSaid.toggle()
            s.followSaying = true
            return (s.followSaid, channel, s.generation)
        }
        guard let (on, channel, generation) = next else { return }
        if on {
            // Before the message goes, because the helper's list can come before its ok.
            follower.connected { [weak self] message, done in
                self?.sendFollow(message, generation, done)
            }
        } else {
            follower.disconnected()
        }
        let request = on ? MonitorRequest.followReady : .followStopped
        channel.send(request.encoded()) { [self] bytes in
            guard let bytes else { return lost(generation) }
            let current = state.withLockUnchecked { s in
                guard s.generation == generation else { return false }
                s.followSaying = false
                return true
            }
            guard current else { return }
            if on, HelperMessage.decode(bytes) != .ok { follower.disconnected() }
            sayFollow()
        }
    }

    private func sendFollow(_ message: [UInt8], _ generation: UInt64, _ done: @escaping @Sendable (Bool) -> Void) {
        let channel = state.withLockUnchecked { $0.generation == generation ? $0.channel : nil }
        guard let channel else { return done(false) }
        channel.send(message) { [self] bytes in
            guard let bytes else {
                done(false)
                return lost(generation)
            }
            let ok = HelperMessage.decode(bytes) == .ok
            done(ok)
            // A refused batch ends following on the helper's side.
            if !ok, state.withLockUnchecked({ $0.generation == generation }) { follower?.disconnected() }
        }
    }

    public func setState(_ new: MonitorState) {
        state.withLockUnchecked { $0.own = new }
        report()
    }

    public func eventsMissed(_ count: UInt64) {
        guard count > 0 else { return }
        state.withLockUnchecked { s in
            Self.count(count, &s)
        }
        report()
    }

    public func check(path: String, file: FileIdentity, reply: @escaping @Sendable (CheckResult) -> Void) {
        guard MonitorRequest.canSend(path: path) else {
            eventsMissed(1)
            reply(.notSent)
            return
        }
        let message = MonitorRequest.check(path: path, file: file).encoded()
        // No room counts nothing here: the engine then sends the file as changed,
        // and that is checked later or counted.
        let target: (any HelperChannel, UInt64, UInt64)? = state.withLockUnchecked { s in
            guard s.phase == .ready, let channel = s.channel, s.waiting.count < Self.maxWaiting else { return nil }
            s.nextCheck += 1
            s.waiting[s.nextCheck] = reply
            return (channel, s.generation, s.nextCheck)
        }
        guard let (channel, generation, number) = target else { return reply(.unknown) }
        channel.send(message) { [self] bytes in checked(number, generation, bytes) }
    }

    public func checkLater(path: String, file: FileIdentity?, program: Bool) {
        post(.changed(path: path, file: file, program: program), path: path)
    }

    public func stopped(path: String, file: FileIdentity, family: String, what: StoppedWhat, rule: StopRule) {
        // The helper has its own name for the family, so none is sent.
        post(.stopped(path: path, file: file, what: what, rule: rule), path: path)
    }

    public func started(path: String, file: FileIdentity) {
        post(.started(path: path, file: file), path: path)
    }

    /// Queues a request that is answered with ok, or keeps it for the next connection.
    private func post(_ request: MonitorRequest, path: String) {
        guard MonitorRequest.canSend(path: path) else { return eventsMissed(1) }
        let taken = state.withLockUnchecked { s in
            switch s.phase {
            case .ready:
                guard s.posted.count < Self.maxPosts else { return false }
                Self.queue(request, &s)
                return true
            case .replaced:
                return false
            default:
                return Self.keep(request, &s)
            }
        }
        if !taken { eventsMissed(1) }
        drain()
    }

    private static func count(_ missed: UInt64, _ s: inout State) {
        let (sum, over) = s.gaps.addingReportingOverflow(missed)
        s.gaps = over ? .max : sum
    }

    private static func queue(_ request: MonitorRequest, _ s: inout State) {
        s.nextPost += 1
        s.posted[s.nextPost] = request
        s.outbox.append(s.nextPost)
    }

    /// False when there is no room, so that it is counted.
    private static func keep(_ request: MonitorRequest, _ s: inout State) -> Bool {
        switch request {
        case .changed(let path, let file, let program):
            if let old = s.changes[path] {
                s.changes[path] = Change(file: file, program: program || old.program)
                return true
            }
            guard s.changes.count < maxKept else { return false }
            s.changes[path] = Change(file: file, program: program)
            s.changeOrder.append(path)
            return true
        case .started:
            guard s.ran.count < maxKept else { return false }
            s.ran.append(request)
            return true
        // A refusal without a helper is not kept; the next one is told.
        default:
            return true
        }
    }

    /// Hands the queued messages to the channel. One caller at a time, so that
    /// they keep their order.
    private func drain() {
        guard
            state.withLockUnchecked({ s in
                if s.sending { return false }
                s.sending = true
                return true
            })
        else { return }
        while true {
            let next: ([(UInt64, MonitorRequest)], any HelperChannel, UInt64)? = state.withLockUnchecked { s in
                let batch = s.outbox.compactMap { number in s.posted[number].map { (number, $0) } }
                s.outbox = []
                if let channel = s.channel, !batch.isEmpty { return (batch, channel, s.generation) }
                s.sending = false
                return nil
            }
            guard let (batch, channel, generation) = next else { return }
            for (number, request) in batch {
                channel.send(request.encoded()) { [self] bytes in answered(number, generation, bytes) }
            }
        }
    }

    private func answered(_ number: UInt64, _ generation: UInt64, _ bytes: [UInt8]?) {
        // No reply means the connection is gone, also when no one says so. The loss
        // keeps the message for the next one.
        guard let bytes else { return lost(generation) }
        let answer = HelperMessage.decode(bytes)
        if case .error("replaced", _) = answer { return replaced(generation) }
        let refused = state.withLockUnchecked { s in
            guard s.generation == generation, s.posted.removeValue(forKey: number) != nil else { return false }
            return answer != .ok
        }
        if refused { eventsMissed(1) }
    }

    /// Sends the state until what was sent is what is true. One report is on its
    /// way at a time, so that a slow helper gets no pile of them.
    private func report() {
        let next: (Report, any HelperChannel, UInt64)? = state.withLockUnchecked { s in
            guard s.phase == .ready, !s.reporting, let channel = s.channel, let own = s.own else { return nil }
            let now = Report(state: own, gaps: s.gaps)
            guard now != s.sent else { return nil }
            s.sent = now
            s.reporting = true
            return (now, channel, s.generation)
        }
        guard let (now, channel, generation) = next else { return }
        channel.send(MonitorRequest.state(now.state, gaps: now.gaps).encoded()) { [self] bytes in
            guard let bytes else { return lost(generation) }
            if case .error("replaced", _) = HelperMessage.decode(bytes) { return replaced(generation) }
            state.withLockUnchecked { s in
                if s.generation == generation { s.reporting = false }
            }
            report()
        }
    }

    private func connect() {
        let generation: UInt64? = state.withLockUnchecked { s in
            guard s.phase == .idle || s.phase == .waiting else { return nil }
            s.generation += 1
            s.phase = .connecting
            s.parts = []
            return s.generation
        }
        guard let generation else { return }
        let channel = connector(
            { [self] bytes in received(bytes, generation) },
            { [self] in lost(generation) })
        let kept = state.withLockUnchecked { s in
            guard s.generation == generation, s.phase == .connecting else { return false }
            s.channel = channel
            s.phase = .greeting
            return true
        }
        guard kept else { return channel.cancel() }
        channel.send(MonitorRequest.hello(build: build).encoded()) { [self] bytes in greeted(bytes, generation) }
    }

    private func greeted(_ bytes: [UInt8]?, _ generation: UInt64) {
        let message = bytes.flatMap(HelperMessage.decode)
        let current = state.withLockUnchecked { $0.generation == generation && $0.phase == .greeting }
        guard current else { return }
        switch message {
        case .hello(monitorProtocolVersion, _, let team, let identifiers):
            let engine: MonitorEngine? = state.withLockUnchecked { s in
                guard s.generation == generation, s.phase == .greeting else { return nil }
                s.phase = .ready
                s.nextWait = 1
                s.sent = nil
                s.followSaid = false
                s.followSaying = false
                for path in s.changeOrder {
                    guard let change = s.changes[path] else { continue }
                    Self.queue(.changed(path: path, file: change.file, program: change.program), &s)
                }
                for request in s.ran { Self.queue(request, &s) }
                s.changes = [:]
                s.changeOrder = []
                s.ran = []
                return s.engine
            }
            guard let engine else { return }
            engine.setOwn(teamID: team, identifiers: Set(identifiers))
            drain()
            report()
            sayFollow()
        // bad-request is what the helper answers to a protocol it does not speak.
        case .hello, .error("bad-request", _):
            lost(generation, fault: true)
        case .error("replaced", _):
            replaced(generation)
        default:
            lost(generation)
        }
    }

    private func checked(_ number: UInt64, _ generation: UInt64, _ bytes: [UInt8]?) {
        var result = CheckResult.unknown
        switch bytes.flatMap(HelperMessage.decode) {
        case .verdict(.clean, let rules, _): result = .clean(rulesVersion: rules)
        case .verdict(.malware, _, let family?): result = .malware(family: family)
        // Unwanted stays unknown for the engine: it must not be denied, and it
        // must not be remembered as clean.
        case .error("replaced", _): replaced(generation)
        default: break
        }
        state.withLockUnchecked { $0.waiting.removeValue(forKey: number) }?(result)
    }

    private func received(_ bytes: [UInt8], _ generation: UInt64) {
        // A push that cannot be read may have held a part of the table or a file to hold. Only a new
        // connection brings it again.
        guard let message = HelperMessage.decode(bytes) else { return broken(generation) }
        let engine: MonitorEngine? = state.withLockUnchecked { s in
            s.generation == generation ? s.engine : nil
        }
        guard let engine else { return }
        switch message {
        case .table(let part):
            let (table, fits) = collect(part, generation)
            guard fits else { return broken(generation) }
            guard let table else { return }
            engine.replaceAll(
                rulesVersion: table[0].rules,
                teams: table.reduce(into: [:]) { $0.merge($1.teams) { _, new in new } },
                cdhashes: table.reduce(into: [:]) { $0.merge($1.cdhashes) { _, new in new } },
                held: table.flatMap(\.held), kept: table.flatMap(\.kept))
        case .hold(let held):
            engine.hold(file: held.file, family: held.family, path: held.path)
        case .release(let file):
            engine.release(file)
        case .follow(let part):
            follower?.follow(part)
        case .error("replaced", _):
            replaced(generation)
        default:
            break
        }
    }

    private func broken(_ generation: UInt64) {
        state.withLockUnchecked { s in
            if s.generation == generation, s.phase != .replaced { Self.count(1, &s) }
        }
        lost(generation)
    }

    /// All parts, once the last one is in. A part out of order drops them all and does not fit.
    private func collect(_ part: TablePart, _ generation: UInt64) -> (table: [TablePart]?, fits: Bool) {
        state.withLockUnchecked { s in
            guard s.generation == generation else { return (nil, true) }
            if part.part == 0 {
                s.parts = [part]
            } else if part.part == s.parts.count, part.rules == s.parts[0].rules, part.part < Self.maxParts {
                s.parts.append(part)
            } else {
                s.parts = []
                return (nil, false)
            }
            guard part.last else { return (nil, true) }
            defer { s.parts = [] }
            return (s.parts, true)
        }
    }

    /// Ends the connection of `generation` and gives what has to be done
    /// outside the lock. Nil when it has ended already.
    private static func end(_ s: inout State, _ generation: UInt64) -> (
        channel: (any HelperChannel)?, waiting: [@Sendable (CheckResult) -> Void]
    )? {
        guard s.generation == generation, s.phase != .replaced, s.phase != .waiting else { return nil }
        s.generation += 1
        let ended = (channel: s.channel, waiting: Array(s.waiting.values))
        s.channel = nil
        s.waiting = [:]
        s.parts = []
        for number in s.posted.keys.sorted() {
            if let request = s.posted[number], !keep(request, &s) { count(1, &s) }
        }
        s.posted = [:]
        s.outbox = []
        s.reporting = false
        return ended
    }

    private func lost(_ generation: UInt64, fault: Bool = false) {
        let ended = state.withLockUnchecked { s -> (
            (any HelperChannel)?, [@Sendable (CheckResult) -> Void], UInt64
        )? in
            guard let ended = Self.end(&s, generation) else { return nil }
            s.phase = .waiting
            var wait = Self.longestWait
            if !fault {
                wait = s.nextWait
                s.nextWait = min(wait * 2, Self.longestWait)
            }
            return (ended.channel, ended.waiting, wait)
        }
        guard let (channel, waiting, wait) = ended else { return }
        follower?.disconnected()
        channel?.cancel()
        for reply in waiting { reply(.unknown) }
        clock.after(wait * Self.second) { [self] in connect() }
    }

    /// A newer monitor is served: this one never connects again.
    private func replaced(_ generation: UInt64) {
        let ended = state.withLockUnchecked { s -> ((any HelperChannel)?, [@Sendable (CheckResult) -> Void])? in
            guard let ended = Self.end(&s, generation) else { return nil }
            s.phase = .replaced
            return ended
        }
        guard let (channel, waiting) = ended else { return }
        follower?.disconnected()
        channel?.cancel()
        for reply in waiting { reply(.unknown) }
    }
}
