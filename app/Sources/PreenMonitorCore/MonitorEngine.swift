import os

/// Answers program starts and opens from the verdict table, and asks the checker about the rest.
/// The checker, the clock and the answers are never called while a lock is held.
public final class MonitorEngine: Sendable {
    private struct State: Sendable {
        var table: VerdictTable
        var gaps: [UInt32: SequenceGap] = [:]
        var decision: ExecDecision
        var heldChanged: HeldChanged?
        // The held paths as last told, and the changes not yet told.
        var told: Set<String> = []
        var untold: [(add: [String], remove: [String])] = []
        var telling = false
        var unchecked = Unchecked()
    }

    /// Gives the number of paths in `add` that could not be held.
    public typealias HeldChanged = @Sendable (_ add: [String], _ remove: [String]) -> Int

    private struct Part: Sendable {
        var path: String
        var file: FileIdentity
    }

    private final class Pending: Sendable {
        struct Progress: Sendable {
            var came: [Int: CheckResult] = [:]
            var answered = false
        }
        let parts: [Part]
        let progress = OSAllocatedUnfairLock(initialState: Progress())
        let answer: @Sendable (Bool) -> Void

        init(parts: [Part], answer: @escaping @Sendable (Bool) -> Void) {
            self.parts = parts
            self.answer = answer
        }
    }

    private enum Step: Sendable {
        case allow(later: [Part])
        case deny(Part?, family: String, rule: StopRule)
        case ask([Part], wait: UInt64)
    }

    private let checker: any FileChecker
    private let clock: any MonitorClock
    private let state: OSAllocatedUnfairLock<State>

    public init(
        decision: ExecDecision, checker: any FileChecker, clock: any MonitorClock, rulesVersion: UInt64 = 0
    ) {
        self.checker = checker
        self.clock = clock
        state = OSAllocatedUnfairLock(
            initialState: State(table: VerdictTable(rulesVersion: rulesVersion), decision: decision))
    }

    /// `answer` is called exactly once. True means allow.
    public func programStart(
        facts: ProgramFacts, path: String, scriptPath: String?, deadlineNanoseconds: UInt64,
        answer: @escaping @Sendable (Bool) -> Void
    ) {
        let now = clock.now()
        let step: Step = state.withLock { s in
            var program: Part? = Part(path: path, file: facts.file)
            if facts.isPlatformBinary { program = nil }
            var script: Part?
            if let file = facts.script, let scriptPath { script = Part(path: scriptPath, file: file) }
            let unknown = [program, script].compactMap { $0 }.filter { Self.isUnknown($0.file, s.table) }

            switch s.decision.decide(facts, table: s.table, nowNanoseconds: now, deadlineNanoseconds: deadlineNanoseconds) {
            case .allow(let reason):
                return .allow(later: reason == .noTime ? unknown : [])
            case .deny(let family, let rule):
                let programDenied = program != nil && Self.isDenied(facts, s.table)
                return .deny(programDenied ? program : script, family: family, rule: rule)
            case .ask(let wait):
                return unknown.isEmpty ? .allow(later: []) : .ask(unknown, wait: wait)
            }
        }

        switch step {
        case .allow(let later):
            answer(true)
            for part in later { letThrough(part, send: true) }
        case .deny(let part, let family, let rule):
            answer(false)
            if let part { checker.stopped(path: part.path, file: part.file, family: family, what: .start, rule: rule) }
        case .ask(let parts, let wait):
            let pending = Pending(parts: parts, answer: answer)
            // The timer starts first, so a slow check cannot hold it back.
            clock.after(wait) { [self] in timedOut(pending) }
            for (index, part) in parts.enumerated() {
                checker.check(path: part.path, file: part.file) { [self] result in
                    replied(pending, index, result)
                }
            }
        }
    }

    /// `file` is nil for a clone, whose new file macOS does not describe.
    public func fileChanged(path: String, file: FileIdentity?, kind: ChangeKind, from: String? = nil) {
        if let file {
            mutate { s in
                // Only the clean mark goes. A deny and a Keep stay.
                s.table.unmarkClean(file)
                s.table.notePath(path, of: file, from: from)
            }
        }
        // A move changes the change time itself, so the event's identity would not match.
        checker.checkLater(path: path, file: kind == .closedAfterWrite ? file : nil, program: false)
    }

    /// `links` is the number of names the file had before this one went.
    public func fileRemoved(file: FileIdentity, path: String? = nil, links: UInt64 = 1) {
        mutate { $0.table.removeName(of: file, path: path, links: links) }
    }

    /// A file got one more name.
    public func linked(path: String, file: FileIdentity) { mutate { $0.table.notePath(path, of: file) } }

    public func folderMoved(from: String, to: String) { mutate { $0.table.folderMoved(from: from, to: to) } }

    /// False only for a held file opened by someone other than Preen.
    public func openHeld(file: FileIdentity, path: String?, openerIsPreen: Bool) -> Bool {
        if openerIsPreen { return true }
        let family = state.withLock { s in s.table.heldFamily(device: file.device, inode: file.inode) }
        guard let family else { return true }
        if let path { checker.stopped(path: path, file: file, family: family, what: .open, rule: .file) }
        return false
    }

    public func setOwn(teamID: String, identifiers: Set<String>) {
        state.withLock { s in
            s.decision.ownTeamID = teamID
            s.decision.ownIdentifiers = identifiers
        }
    }

    public func isPreen(teamID: String, signingID: String, signatureValid: Bool) -> Bool {
        state.withLock { s in
            signatureValid && !s.decision.ownTeamID.isEmpty && teamID == s.decision.ownTeamID
                && s.decision.ownIdentifiers.contains(signingID)
        }
    }

    /// Told at once of what is held now, then of each change, in order.
    public func onHeldChanged(_ body: @escaping HeldChanged) {
        mutate { s in
            s.heldChanged = body
            s.told = []
            s.untold = []
            s.table.tellAll()
        }
    }

    public func sequence(eventType: UInt32, number: UInt64) {
        let missed = state.withLock { s in s.gaps[eventType, default: SequenceGap()].note(number) }
        if missed > 0 { checker.eventsMissed(missed) }
    }

    public func eventsMissed(_ count: UInt64) { checker.eventsMissed(count) }

    public func deny(file: FileIdentity, family: String) {
        mutate { $0.table.deny(file: file, family: family) }
    }

    public func replaceAll(
        rulesVersion: UInt64, teams: [String: String], cdhashes: [String: String], held: [HeldFile],
        kept: [FileIdentity]
    ) {
        let ran = mutate { s in
            s.table.replaceAll(rulesVersion: rulesVersion, teams: teams, cdhashes: cdhashes, held: held, kept: kept)
            return held.compactMap { item -> Part? in
                guard !s.table.keptFiles.contains(item.file), let path = s.unchecked.found(item.file) else { return nil }
                return Part(path: path, file: item.file)
            }
        }
        for part in ran { checker.started(path: part.path, file: part.file) }
    }

    public func hold(file: FileIdentity, family: String, path: String? = nil) {
        let ran = mutate { s in
            s.table.hold(file: file, family: family, path: path)
            return s.unchecked.found(file)
        }
        if let ran { checker.started(path: ran, file: file) }
    }

    public func release(_ file: FileIdentity) { mutate { $0.table.release(file) } }

    public func forget(_ file: FileIdentity) { mutate { $0.table.forget(file) } }

    /// Changes the table and then tells of a changed held list, outside the lock.
    private func mutate<T: Sendable>(_ body: @Sendable (inout State) -> T) -> T {
        let (result, unheld): (T, UInt64) = state.withLock { s in
            let result = body(&s)
            // Also with nobody to tell, so that the changes do not pile up.
            let change = s.table.takeHeldChanges(&s.told)
            if s.heldChanged == nil {
                s.told = []
            } else if !change.add.isEmpty || !change.remove.isEmpty {
                s.untold.append(change)
            }
            return (result, s.table.takeUnheld())
        }
        if unheld > 0 { checker.eventsMissed(unheld) }
        tell()
        return result
    }

    // One thread tells at a time, so that an older change never follows a newer one.
    private func tell() {
        let mine = state.withLock { s in
            if s.telling { return false }
            s.telling = true
            return true
        }
        guard mine else { return }
        while true {
            let next: (HeldChanged, [String], [String])? = state.withLock { s in
                if let body = s.heldChanged, !s.untold.isEmpty {
                    let change = s.untold.removeFirst()
                    return (body, change.add, change.remove)
                }
                s.telling = false
                return nil
            }
            guard let (body, add, remove) = next else { return }
            let refused = body(add, remove)
            if refused > 0 { checker.eventsMissed(UInt64(refused)) }
        }
    }

    private func replied(_ pending: Pending, _ index: Int, _ result: CheckResult) {
        let part = pending.parts[index]
        // Late and repeated replies still reach the table.
        let (harmful, ran): (String?, String?) = mutate { s in
            switch result {
            case .clean(let version):
                s.table.markClean(part.file, rulesVersion: version)
                s.unchecked.cleared(part.file)
                return (nil, nil)
            case .malware(let family):
                s.table.deny(file: part.file, family: family, path: part.path)
                if s.table.keptFiles.contains(part.file) { return (nil, nil) }
                return (family, s.unchecked.found(part.file))
            case .unknown, .notSent:
                return (nil, nil)
            }
        }

        let (answer, unjudged): (Bool?, [(Part, CheckResult)]) = pending.progress.withLock { p in
            if p.came[index] == nil { p.came[index] = result }
            // A harmful reply counts even as a second reply for the same part.
            if p.answered { return (nil, []) }
            if harmful != nil {
                p.answered = true
                return (false, [])
            }
            guard p.came.count == pending.parts.count else { return (nil, []) }
            p.answered = true
            let unjudged = p.came.sorted { $0.key < $1.key }.filter { $0.value == .unknown || $0.value == .notSent }
            return (true, unjudged.map { (pending.parts[$0.key], $0.value) })
        }

        if let answer { pending.answer(answer) }
        if let ran { checker.started(path: ran, file: part.file) }
        if answer == false, let harmful {
            checker.stopped(path: part.path, file: part.file, family: harmful, what: .start, rule: .file)
        }
        for (part, result) in unjudged { letThrough(part, send: result != .notSent) }
    }

    private func timedOut(_ pending: Pending) {
        let waiting: [(Part, CheckResult?)]? = pending.progress.withLock { p in
            if p.answered { return nil }
            p.answered = true
            return pending.parts.enumerated().compactMap { index, part in
                switch p.came[index] {
                case nil, .unknown, .notSent: (part, p.came[index])
                case .clean, .malware: nil
                }
            }
        }
        guard let waiting else { return }
        pending.answer(true)
        for (part, result) in waiting { letThrough(part, send: result != .notSent) }
    }

    /// A program part started without a verdict. `send` is false when the path
    /// or the queue did not take it, which is counted already.
    private func letThrough(_ part: Part, send: Bool) {
        let ran: String? = state.withLock { s in
            let harmful = s.table.deniedFiles[part.file] != nil && !s.table.keptFiles.contains(part.file)
            return s.unchecked.letThrough(part.file, path: part.path, harmful: harmful)
        }
        if let ran { checker.started(path: ran, file: part.file) }
        if send { checker.checkLater(path: part.path, file: part.file, program: true) }
    }

    private static func isUnknown(_ file: FileIdentity, _ table: VerdictTable) -> Bool {
        !table.keptFiles.contains(file) && table.deniedFiles[file] == nil && !table.isClean(file)
    }

    /// Whether the program itself, not its script, is what the table denies.
    private static func isDenied(_ p: ProgramFacts, _ table: VerdictTable) -> Bool {
        if table.keptFiles.contains(p.file) { return false }
        if table.deniedFiles[p.file] != nil { return true }
        return p.signatureValid && (table.deniedCDHashes[p.cdhash] != nil || table.deniedTeams[p.teamID] != nil)
    }
}
