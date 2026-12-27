import os

/// What the monitor has to hear of from macOS.
public enum FollowWants: Equatable, Sendable {
    /// No helper that can follow: nothing.
    case nothing
    /// Starts, forks and ends, to keep the last 10 seconds.
    case processes
    /// Those and file events, because something is followed.
    case files
}

/// The monitor's side of following: the tree, the last seconds and the events that wait.
/// It never touches the answer to a program start: a fault or a full queue only drops and counts.
/// No closure is called while the lock is held.
public final class Follower: Sendable {
    /// How long events wait for more, so that they go in batches.
    static let gather: UInt64 = 200_000_000

    private struct State {
        var on = false
        var tree = FollowTree()
        var ring = FollowRing()
        var queue = FollowQueue()
        var parts: [FollowPart] = []
        var refused: UInt64 = 0
        var seq: UInt64 = 0
        // One batch is on its way: the next one goes only after its ok.
        var sending = false
        var planned = false
        var generation: UInt64 = 0
        var send: (@Sendable ([UInt8], @escaping @Sendable (Bool) -> Void) -> Void)?
        var wanted = FollowWants.nothing
        var changed: (@Sendable (FollowWants) -> Void)?
        // The client of macOS exists and is subscribed.
        var hears = false
        var hearsChanged: (@Sendable () -> Void)?
        // The one timer that lets old facts of the ring go.
        var expiring = false
    }

    private let clock: any MonitorClock
    private let state = OSAllocatedUnfairLock(uncheckedState: State())

    public init(clock: any MonitorClock) { self.clock = clock }

    /// `changed` is told when the events that are needed change.
    public func onWantsChanged(_ changed: @escaping @Sendable (FollowWants) -> Void) {
        let now = state.withLockUnchecked { s in
            s.changed = changed
            return s.wanted
        }
        changed(now)
    }

    /// Whether the client of macOS that listens exists with its subscription in place. Without it the helper
    /// is not told that programs are followed.
    public func clientHears(_ hears: Bool) {
        let changed = state.withLockUnchecked { s -> (@Sendable () -> Void)? in
            guard s.hears != hears else { return nil }
            s.hears = hears
            return s.hearsChanged
        }
        changed?()
    }

    var hears: Bool { state.withLockUnchecked { $0.hears } }

    func onHearsChanged(_ changed: @escaping @Sendable () -> Void) {
        state.withLockUnchecked { $0.hearsChanged = changed }
    }

    /// What waits in memory of programs that nobody follows.
    var kept: Int { state.withLockUnchecked { $0.ring.count } }

    public var wants: FollowWants { state.withLockUnchecked { $0.wanted } }

    /// The helper can follow. `send` hands one message over; its closure says whether the helper said ok.
    func connected(send: @escaping @Sendable ([UInt8], @escaping @Sendable (Bool) -> Void) -> Void) {
        change { s in
            s.generation += 1
            s.on = true
            s.send = send
            s.seq = 0
            s.sending = false
            s.parts = []
        }
    }

    /// The connection ended, or the helper refused: nothing is followed. The last seconds are kept.
    func disconnected() {
        change { s in
            s.generation += 1
            s.on = false
            s.send = nil
            s.sending = false
            s.parts = []
            s.tree.replace(roots: [])
            s.queue.removeAll()
        }
    }

    /// Old facts go also when nothing new comes: by the clock, with at most one timer and none for an empty ring.
    private func expireLater() {
        let now = clock.now()
        let wait: UInt64? = state.withLockUnchecked { s in
            guard !s.expiring, let at = s.ring.oldest else { return nil }
            s.expiring = true
            let due = at &+ FollowRing.seconds * 1_000_000_000
            return due > now ? due - now : 0
        }
        guard let wait else { return }
        clock.after(wait) { [self] in
            let now = clock.now()
            state.withLockUnchecked { s in
                s.expiring = false
                s.ring.expire(now: now)
            }
            expireLater()
        }
    }

    func follow(_ part: FollowPart) {
        let now = clock.now()
        change { s in
            guard s.on else { return }
            if part.part == 0 { s.parts = [] }
            guard part.part == s.parts.count, s.parts.first.map({ $0.revision == part.revision }) ?? true,
                s.parts.count < FollowTree.maxProcesses / FollowPart.maxProcs
            else {
                s.parts = []
                return
            }
            s.parts.append(part)
            guard part.last else { return }
            s.tree.replace(roots: s.parts.flatMap(\.procs))
            s.parts = []
            guard !s.tree.isEmpty else { return }
            s.ring.expire(now: now)
            var tree = s.tree
            var found: [FollowEvent] = []
            var unfit: UInt64 = 0
            _ = s.ring.take { fact in
                switch fact {
                case .forkedOff(let child, let parent):
                    return tree.forked(child, parent: parent)
                case .exec(var e):
                    // A root itself is known to the helper; only the children of followed processes are told.
                    if tree.contains(e.key), !(e.parent.map(tree.contains) ?? false) { return false }
                    let above = tree.above(old: e.old, parent: e.parent)
                    guard tree.started(old: e.old, key: e.key, parent: e.parent) else { return false }
                    if let above { (e.parent, e.ppid) = (above, above.pid) }
                    if let told = Self.sendable(e) { found.append(.exec(told)) } else { unfit += 1 }
                case .exit(let key, let time, let code):
                    let quiet = tree.onlyForked(key)
                    guard tree.exited(key) else { return false }
                    if !quiet, key.pid > 1, time > 0 { found.append(.exit(key, time: time, code: code)) }
                }
                return true
            }
            s.tree = tree
            for event in found { s.queue.add(event, now: now) }
            if unfit > 0 { s.queue.drop(unfit) }
        }
        plan()
    }

    /// A process that was forked.
    public func forked(_ child: ProcKey, parent: ProcKey) {
        let now = clock.now()
        change { s in
            guard s.on else { return }
            if !s.tree.forked(child, parent: parent) { s.ring.add(.forkedOff(child, parent: parent), now: now) }
        }
    }

    public func started(_ exec: FollowExec) {
        let now = clock.now()
        change { s in
            guard s.on else { return }
            let above = s.tree.above(old: exec.old, parent: exec.parent)
            guard s.tree.started(old: exec.old, key: exec.key, parent: exec.parent) else {
                return s.ring.add(.exec(exec), now: now)
            }
            var exec = exec
            // The helper knows no process that only forked: it gets the nearest one above that it was told.
            if let above { (exec.parent, exec.ppid) = (above, above.pid) }
            guard let told = Self.sendable(exec) else { return s.queue.drop(1) }
            s.queue.add(.exec(told), now: now)
        }
        plan()
    }

    /// The start as the helper takes it: it refuses a whole batch for one path it cannot take. Nil when the
    /// start cannot be told.
    private static func sendable(_ exec: FollowExec) -> FollowExec? {
        guard followablePath(exec.path), exec.start > 0, exec.time > 0, exec.key.pid > 1 else { return nil }
        var exec = exec
        if let folder = exec.folder, !followablePath(folder) { exec.folder = nil }
        return exec
    }

    public func exited(_ key: ProcKey, time: Int64, code: Int32) {
        let now = clock.now()
        change { s in
            guard s.on else { return }
            let quiet = s.tree.onlyForked(key)
            guard s.tree.exited(key) else { return s.ring.add(.exit(key, time: time, code: code), now: now) }
            if !quiet, key.pid > 1, time > 0 { s.queue.add(.exit(key, time: time, code: code), now: now) }
        }
        plan()
    }

    /// A file that a process made, changed, moved or removed. `path` is nil when macOS cut it short.
    public func file(
        _ key: ProcKey, parent: ProcKey?, time: Int64, op: FollowOp, path: String?, to: String? = nil
    ) {
        let now = clock.now()
        change { s in
            guard s.on, s.tree.join(key, parent: parent) else { return }
            guard let path, followablePath(path), (op == .moved) == (to != nil), to.map(followablePath) ?? true,
                key.pid > 1, time > 0
            else { return s.queue.drop(1) }
            s.queue.add(.file(s.tree.standsFor(key), time: time, op: op, path: path, to: to, count: 1), now: now)
        }
        plan()
    }

    /// Events that macOS or the monitor lost.
    public func missed(_ count: UInt64) {
        change { s in
            if s.on, !s.tree.isEmpty { s.queue.drop(count) }
        }
        plan()
    }

    /// Runs `body` under the lock and tells of a change of what is wanted outside it.
    private func change(_ body: (inout State) -> Void) {
        let told: (@Sendable (FollowWants) -> Void, FollowWants)? = state.withLockUnchecked { s in
            body(&s)
            let refused = s.tree.refused
            if refused > s.refused { s.queue.drop(refused - s.refused) }
            s.refused = refused
            let wanted: FollowWants = !s.on ? .nothing : s.tree.isEmpty ? .processes : .files
            guard wanted != s.wanted else { return nil }
            s.wanted = wanted
            return s.changed.map { ($0, wanted) }
        }
        if let (changed, wanted) = told { changed(wanted) }
        expireLater()
    }

    /// Sends soon, when there is something to say and nothing on its way.
    private func plan() {
        let due = state.withLockUnchecked { s in
            guard s.on, !s.sending, !s.planned, s.queue.count > 0 || s.queue.dropped > 0 else { return false }
            s.planned = true
            return true
        }
        if due { clock.after(Self.gather) { [self] in flush() } }
    }

    private func flush() {
        let next: (([UInt8], @Sendable ([UInt8], @escaping @Sendable (Bool) -> Void) -> Void, UInt64, UInt64))? =
            state.withLockUnchecked { s in
                s.planned = false
                guard s.on, !s.sending, let send = s.send, s.queue.count > 0 || s.queue.dropped > 0 else {
                    return nil
                }
                let batch = s.queue.batch()
                let dropped = s.queue.takeDropped()
                s.seq += 1
                s.sending = true
                return (Self.message(seq: s.seq, dropped: dropped, events: batch), send, s.generation, dropped)
            }
        guard let (message, send, generation, dropped) = next else { return }
        send(message) { [self] ok in
            let again = state.withLockUnchecked { s in
                guard s.generation == generation else { return false }
                s.sending = false
                if !ok { s.queue.drop(dropped) }
                return ok
            }
            if again { plan() }
        }
    }

    static func message(seq: UInt64, dropped: UInt64, events: [[UInt8]]) -> [UInt8] {
        var out = [UInt8](#"{"dropped":\#(dropped),"events":["#.utf8)
        for (i, event) in events.enumerated() {
            if i > 0 { out.append(UInt8(ascii: ",")) }
            out += event
        }
        out += [UInt8](#"],"op":"agent_events","seq":\#(seq)}"#.utf8)
        return out
    }
}
