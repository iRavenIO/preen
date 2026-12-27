import Foundation
import Testing
import os

@testable import PreenMonitorCore

private final class FakeChecker: FileChecker {
    struct Log: Sendable {
        var replies: [(path: String, reply: @Sendable (CheckResult) -> Void)] = []
        var later: [String] = []
        var sentIdentity: [FileIdentity?] = []
        var programs: [Bool] = []
        var ran: [String] = []
        var missed: [UInt64] = []
        var stopped: [String] = []
    }
    let log = OSAllocatedUnfairLock(initialState: Log())
    let immediate: CheckResult?

    init(immediate: CheckResult? = nil) { self.immediate = immediate }

    func check(path: String, file: FileIdentity, reply: @escaping @Sendable (CheckResult) -> Void) {
        log.withLock { $0.replies.append((path, reply)) }
        if let immediate { reply(immediate) }
    }
    func checkLater(path: String, file: FileIdentity?, program: Bool) {
        log.withLock {
            $0.later.append(path)
            $0.sentIdentity.append(file)
            $0.programs.append(program)
        }
    }
    func eventsMissed(_ count: UInt64) { log.withLock { $0.missed.append(count) } }
    func stopped(path: String, file: FileIdentity, family: String, what: StoppedWhat, rule: StopRule) {
        log.withLock { $0.stopped.append("\(path) \(family) \(rule)") }
    }
    func started(path: String, file: FileIdentity) { log.withLock { $0.ran.append(path) } }

    func reply(_ path: String, _ result: CheckResult) {
        let found = log.withLock { $0.replies.filter { $0.path == path }.map(\.reply) }
        #expect(!found.isEmpty)
        found.last?(result)
    }
    var later: [String] { log.withLock { $0.later } }
    var programs: [Bool] { log.withLock { $0.programs } }
    var ran: [String] { log.withLock { $0.ran } }
    var stoppedList: [String] { log.withLock { $0.stopped } }
    var asked: [String] { log.withLock { $0.replies.map(\.path) } }
}

private final class FakeClock: MonitorClock {
    let timers = OSAllocatedUnfairLock(initialState: [(wait: UInt64, body: @Sendable () -> Void)]())
    func now() -> UInt64 { 1_000 }
    func after(_ nanoseconds: UInt64, _ body: @escaping @Sendable () -> Void) {
        timers.withLock { $0.append((nanoseconds, body)) }
    }
    var waits: [UInt64] { timers.withLock { $0.map(\.wait) } }
    func fire() {
        for body in timers.withLock({ $0.map(\.body) }) { body() }
    }
}

private final class Answers: Sendable {
    private let list = OSAllocatedUnfairLock(initialState: [Bool]())
    var all: [Bool] { list.withLock { $0 } }
    var record: @Sendable (Bool) -> Void { { value in self.list.withLock { $0.append(value) } } }
}

private func file(_ inode: UInt64) -> FileIdentity {
    FileIdentity(device: 1, inode: inode, size: 10, changeSeconds: 5, changeNanoseconds: 0)
}

private struct Rig {
    let checker: FakeChecker
    let clock = FakeClock()
    let engine: MonitorEngine

    init(immediate: CheckResult? = nil) {
        let c = FakeChecker(immediate: immediate)
        checker = c
        engine = MonitorEngine(
            decision: ExecDecision(ownTeamID: "TEAM", ownIdentifiers: ["own"]), checker: c, clock: clock,
            rulesVersion: 1)
    }

    func start(
        _ inode: UInt64 = 1, script: UInt64? = nil, deadline: UInt64 = 10_000_000_000,
        platform: Bool = false, team: String = "", signing: String = "", cdhash: String = ""
    ) -> Answers {
        let answers = Answers()
        let facts = ProgramFacts(
            file: file(inode), script: script.map(file), cdhash: cdhash, teamID: team, signingID: signing,
            isPlatformBinary: platform, signatureValid: !team.isEmpty || !cdhash.isEmpty)
        engine.programStart(
            facts: facts, path: "p\(inode)", scriptPath: script.map { "s\($0)" },
            deadlineNanoseconds: deadline, answer: answers.record)
        return answers
    }
}

@Suite struct MonitorEngineTests {
    @Test func platformAndOwnProgramsAreAllowedUnasked() {
        let rig = Rig()
        #expect(rig.start(platform: true).all == [true])
        #expect(rig.start(team: "TEAM", signing: "own").all == [true])
        #expect(rig.checker.asked.isEmpty)
    }

    @Test func deniedFileCDHashAndTeamAreStopped() {
        let rig = Rig()
        rig.engine.replaceAll(rulesVersion: 1, teams: ["BAD": "C"], cdhashes: ["ab": "B"], held: [], kept: [])
        rig.engine.deny(file: file(1), family: "A")
        rig.engine.deny(file: file(9), family: "S")
        #expect(rig.start(1).all == [false])
        #expect(rig.start(2, cdhash: "ab").all == [false])
        #expect(rig.start(3, team: "BAD").all == [false])
        #expect(rig.start(4, script: 9, platform: true).all == [false])
        #expect(rig.checker.stoppedList == ["p1 A file", #"p2 B cdhash("ab")"#, #"p3 C team("BAD")"#, "s9 S file"])
        #expect(rig.checker.asked.isEmpty)
    }

    @Test func keptFileStartsAndStaysKeptOnAMalwareReply() {
        let rig = Rig()
        let answers = rig.start()
        rig.engine.release(file(1))
        rig.checker.reply("p1", .malware(family: "X"))
        #expect(answers.all == [true])
        #expect(rig.checker.stoppedList.isEmpty)
        #expect(rig.start().all == [true])
    }

    @Test func cleanReplyAllowsAndIsRemembered() {
        let rig = Rig()
        let answers = rig.start()
        #expect(answers.all.isEmpty)
        #expect(rig.clock.waits == [2_000_000_000])
        rig.checker.reply("p1", .clean(rulesVersion: 1))
        rig.clock.fire()
        #expect(answers.all == [true])
        #expect(rig.start().all == [true])
        #expect(rig.checker.asked == ["p1"])
        #expect(rig.checker.later.isEmpty)
    }

    @Test func cleanWithOtherRulesIsNotRemembered() {
        let rig = Rig()
        _ = rig.start()
        rig.checker.reply("p1", .clean(rulesVersion: 9))
        #expect(rig.start().all.isEmpty)
    }

    @Test func malwareBeforeTheTimerIsStopped() {
        let rig = Rig()
        let answers = rig.start()
        rig.checker.reply("p1", .malware(family: "X"))
        rig.clock.fire()
        #expect(answers.all == [false])
        #expect(rig.checker.stoppedList == ["p1 X file"])
        #expect(rig.start().all == [false])
    }

    @Test func malwareAfterTheTimerDeniesTheNextStartOnly() {
        let rig = Rig()
        let answers = rig.start()
        rig.clock.fire()
        #expect(rig.checker.later == ["p1"])
        rig.checker.reply("p1", .malware(family: "X"))
        #expect(answers.all == [true])
        #expect(rig.checker.stoppedList.isEmpty)
        #expect(rig.checker.programs == [true])
        #expect(rig.checker.ran == ["p1"])
        #expect(!rig.engine.openHeld(file: file(1), path: nil, openerIsPreen: false))
        #expect(rig.start().all == [false])
    }

    @Test func oneMalwarePartStopsWithoutTheOther() {
        let rig = Rig()
        let answers = rig.start(1, script: 2)
        #expect(rig.checker.asked == ["p1", "s2"])
        rig.checker.reply("s2", .malware(family: "X"))
        rig.clock.fire()
        #expect(answers.all == [false])
        #expect(rig.checker.stoppedList == ["s2 X file"])
    }

    @Test func bothPartsMustReplyBeforeAnEarlyAllow() {
        let rig = Rig()
        let answers = rig.start(1, script: 2)
        rig.checker.reply("p1", .clean(rulesVersion: 1))
        rig.checker.reply("p1", .clean(rulesVersion: 1))
        #expect(answers.all.isEmpty)
        rig.clock.fire()
        #expect(answers.all == [true])
        #expect(rig.checker.later == ["s2"])
    }

    @Test func repeatedRepliesAnswerOnce() {
        let rig = Rig()
        let answers = rig.start()
        rig.checker.reply("p1", .clean(rulesVersion: 1))
        rig.checker.reply("p1", .malware(family: "X"))
        rig.checker.reply("p1", .malware(family: "X"))
        rig.clock.fire()
        #expect(answers.all == [true])
        #expect(rig.start().all == [false])
    }

    @Test func replyInsideCheckAnswersOnce() {
        for (result, allow) in [(CheckResult.clean(rulesVersion: 1), true), (.malware(family: "X"), false)] {
            let rig = Rig(immediate: result)
            let answers = rig.start(1, script: 2)
            rig.clock.fire()
            #expect(answers.all == [allow])
        }
    }

    @Test func unknownReplyAllowsAndLeavesTheFileUnmarked() {
        let rig = Rig()
        let answers = rig.start()
        rig.checker.reply("p1", .unknown)
        #expect(answers.all == [true])
        #expect(rig.checker.later == ["p1"])
        #expect(rig.start().all.isEmpty)
    }

    @Test func noTimeAllowsAndChecksLater() {
        let rig = Rig()
        #expect(rig.start(deadline: 1_000).all == [true])
        #expect(rig.start(2, script: 3, deadline: 0).all == [true])
        #expect(rig.checker.later == ["p1", "p2", "s3"])
        #expect(rig.checker.asked.isEmpty)
    }

    @Test func manyStartsGetExactlyOneAnswerEach() {
        let rig = Rig()
        let count = 1_000
        let all = OSAllocatedUnfairLock(initialState: [Int: Answers]())
        DispatchQueue.concurrentPerform(iterations: count) { i in
            let answers = rig.start(UInt64(i * 2 + 1), script: UInt64(i * 2 + 2))
            all.withLock { $0[i] = answers }
        }
        let replies = rig.checker.log.withLock { $0.replies }
        let jobs = (replies + replies).shuffled()
        DispatchQueue.concurrentPerform(iterations: jobs.count + 1) { i in
            if i == jobs.count / 2 { return rig.clock.fire() }
            let job = jobs[i < jobs.count ? i : jobs.count / 2]
            job.reply([.clean(rulesVersion: 1), .malware(family: "X"), .unknown].randomElement() ?? .unknown)
        }
        let results = all.withLock { $0 }
        #expect(results.count == count)
        #expect(results.values.allSatisfy { $0.all.count == 1 })
    }

    @Test func changedFileLosesItsCleanMarkButNotItsDeny() {
        let rig = Rig()
        _ = rig.start()
        rig.checker.reply("p1", .clean(rulesVersion: 1))
        rig.engine.fileChanged(path: "p1", file: file(1), kind: .closedAfterWrite)
        #expect(rig.checker.later == ["p1"])
        #expect(rig.checker.log.withLock { $0.sentIdentity } == [file(1)])
        #expect(rig.checker.programs == [false])
        #expect(rig.start().all.isEmpty)

        rig.engine.deny(file: file(2), family: "X")
        rig.engine.fileChanged(path: "p2", file: file(2), kind: .movedIn)
        #expect(rig.start(2).all == [false])

        rig.engine.deny(file: file(3), family: "X")
        rig.engine.release(file(3))
        rig.engine.fileChanged(path: "p3", file: file(3), kind: .movedIn)
        #expect(rig.start(3).all == [true])
    }

    @Test func aMovedOrClonedFileIsSentWithoutAnIdentity() {
        let rig = Rig()
        rig.engine.fileChanged(path: "/moved", file: file(1), kind: .movedIn)
        rig.engine.fileChanged(path: "/cloned", file: nil, kind: .movedIn)
        #expect(rig.checker.later == ["/moved", "/cloned"])
        #expect(rig.checker.log.withLock { $0.sentIdentity } == [nil, nil])
        #expect(rig.checker.programs == [false, false])
    }

    @Test func aProgramLetThroughIsSentOnceAsAProgram() {
        let rig = Rig()
        _ = rig.start()
        rig.clock.fire()
        rig.checker.reply("p1", .unknown)
        #expect(rig.checker.later == ["p1"])
        #expect(rig.checker.programs == [true])
    }

    @Test func aStoppedProgramIsNeverToldAsStarted() {
        let rig = Rig()
        _ = rig.start()
        rig.checker.reply("p1", .malware(family: "X"))
        rig.clock.fire()
        rig.engine.hold(file: file(1), family: "X")
        #expect(rig.checker.ran.isEmpty)
        #expect(rig.checker.later.isEmpty)
    }

    @Test func aReleasedFileStartsAgainstADeniedTeamAndCDHash() {
        let rig = Rig()
        rig.engine.replaceAll(rulesVersion: 1, teams: ["BAD": "C"], cdhashes: ["ab": "B"], held: [], kept: [file(1)])
        rig.engine.release(file(2))
        #expect(rig.start(1, team: "BAD", cdhash: "ab").all == [true])
        #expect(rig.start(2, team: "BAD").all == [true])
        #expect(rig.start(2, cdhash: "ab").all == [true])
        #expect(rig.start(3, team: "BAD").all == [false])
        #expect(rig.checker.stoppedList == [#"p3 C team("BAD")"#])
    }

    @Test func theMemoryOfStartedFilesForgetsTheOldest() {
        var memory = Unchecked()
        for inode in 0...UInt64(Unchecked.limit) {
            #expect(memory.letThrough(file(inode), path: "p", harmful: false) == nil)
        }
        #expect(memory.found(file(0)) == nil)
        #expect(memory.found(file(1)) == "p")
        #expect(memory.found(file(UInt64(Unchecked.limit))) == "p")
        #expect(memory.found(file(1)) == nil)
    }

    @Test func removedFileIsForgotten() {
        let rig = Rig()
        rig.engine.deny(file: file(1), family: "X")
        rig.engine.fileRemoved(file: file(1))
        #expect(rig.engine.openHeld(file: file(1), path: nil, openerIsPreen: false))
        #expect(rig.start().all.isEmpty)
    }

    @Test func openHeld() {
        let rig = Rig()
        rig.engine.deny(file: file(1), family: "X")
        rig.engine.deny(file: file(2), family: "X")
        rig.engine.release(file(2))
        #expect(!rig.engine.openHeld(file: file(1), path: nil, openerIsPreen: false))
        #expect(rig.engine.openHeld(file: file(1), path: nil, openerIsPreen: true))
        #expect(rig.engine.openHeld(file: file(2), path: nil, openerIsPreen: false))
        #expect(rig.engine.openHeld(file: file(3), path: nil, openerIsPreen: false))
    }

    @Test func heldFileStaysHeldWhenItsSizeOrChangeTimeChanges() {
        let rig = Rig()
        rig.engine.deny(file: file(1), family: "X")
        var touched = file(1)
        touched.changeNanoseconds = 7
        var grown = file(1)
        grown.size = 11
        var elsewhere = file(1)
        elsewhere.device = 2
        #expect(!rig.engine.openHeld(file: touched, path: nil, openerIsPreen: false))
        #expect(!rig.engine.openHeld(file: grown, path: nil, openerIsPreen: false))
        #expect(rig.engine.openHeld(file: grown, path: nil, openerIsPreen: true))
        #expect(rig.engine.openHeld(file: file(2), path: nil, openerIsPreen: false))
        #expect(rig.engine.openHeld(file: elsewhere, path: nil, openerIsPreen: false))
        rig.engine.release(file(1))
        #expect(rig.engine.openHeld(file: grown, path: nil, openerIsPreen: false))
    }

    @Test func sequenceGapsAreCountedPerType() {
        let rig = Rig()
        rig.engine.sequence(eventType: 1, number: 0)
        rig.engine.sequence(eventType: 2, number: 10)
        rig.engine.sequence(eventType: 1, number: 1)
        rig.engine.sequence(eventType: 2, number: 14)
        rig.engine.sequence(eventType: 1, number: 3)
        #expect(rig.checker.log.withLock { $0.missed } == [3, 1])
    }

    @Test func tickScalingDoesNotOverflow() {
        #expect(scaledNanoseconds(ticks: 24, numer: 125, denom: 3) == 1_000)
        #expect(scaledNanoseconds(ticks: .max, numer: 125, denom: 3) == .max)
        #expect(scaledNanoseconds(ticks: .max, numer: 1, denom: 1) == .max)
        #expect(scaledNanoseconds(ticks: 5, numer: 1, denom: 0) == 0)
    }
}

@Suite struct MonitorEngineHeldPathTests {
    private func listen(_ engine: MonitorEngine, refusing: Int = 0) -> OSAllocatedUnfairLock<[String]> {
        let told = OSAllocatedUnfairLock(initialState: [String]())
        engine.onHeldChanged { add, remove in
            told.withLock { $0 += add.map { "+" + $0 } + remove.map { "-" + $0 } }
            return refusing
        }
        return told
    }

    @Test func anotherNameAndAMovedFolderAreHeld() {
        let rig = Rig()
        let told = listen(rig.engine)
        rig.engine.hold(file: file(1), family: "F", path: "/d/bad")
        rig.engine.linked(path: "/d/other", file: file(1))
        rig.engine.folderMoved(from: "/d", to: "/e")
        #expect(told.withLock { $0 } == ["+/d/bad", "+/d/other", "+/e/bad", "+/e/other", "-/d/bad", "-/d/other"])
    }

    @Test func aMoveReplacesThePath() {
        let rig = Rig()
        let told = listen(rig.engine)
        rig.engine.hold(file: file(1), family: "F", path: "/a")
        rig.engine.fileChanged(path: "/b", file: file(1), kind: .movedIn, from: "/a")
        #expect(told.withLock { $0 } == ["+/a", "+/b", "-/a"])
    }

    @Test func removingOneOfTwoNamesKeepsTheHold() {
        let rig = Rig()
        rig.engine.hold(file: file(1), family: "F", path: "/a")
        rig.engine.linked(path: "/b", file: file(1))
        rig.engine.fileRemoved(file: file(1), path: "/a", links: 2)
        #expect(!rig.engine.openHeld(file: file(1), path: "/b", openerIsPreen: false))
        rig.engine.fileRemoved(file: file(1), path: "/b", links: 1)
        #expect(rig.engine.openHeld(file: file(1), path: "/b", openerIsPreen: false))
    }

    @Test func aPathThatCannotBeHeldIsCounted() {
        let rig = Rig()
        _ = listen(rig.engine, refusing: 1)
        rig.engine.hold(file: file(1), family: "F", path: "/a")
        #expect(rig.checker.log.withLock { $0.missed } == [1])
    }

    @Test func manyMovesKeepOnePath() {
        var table = VerdictTable(rulesVersion: 1)
        table.hold(file: file(1), family: "F", path: "/p0")
        var told: Set<String> = []
        for i in 1...100_000 {
            table.notePath("/p\(i)", of: file(1), from: "/p\(i - 1)")
            _ = table.takeHeldChanges(&told)
        }
        #expect(table.heldPaths == ["/p100000"] && told == ["/p100000"])
        #expect(table.takeUnheld() == 0)
    }

    @Test func oneFileHasABoundedNumberOfPaths() {
        var table = VerdictTable(rulesVersion: 1)
        table.hold(file: file(1), family: "F", path: "/p0")
        for i in 1..<100 { table.notePath("/p\(i)", of: file(1)) }
        #expect(table.heldPaths.count == heldPathsPerFile)
        #expect(table.takeUnheld() == UInt64(100 - heldPathsPerFile))
    }

    @Test func aNewTableKeepsTheNamesSeenHere() {
        var table = VerdictTable(rulesVersion: 1)
        table.hold(file: file(1), family: "F", path: "/a")
        table.notePath("/b", of: file(1))
        table.replaceAll(
            rulesVersion: 1, teams: [:], cdhashes: [:], held: [HeldFile(path: "/a", file: file(1), family: "F")],
            kept: [])
        #expect(table.heldPaths == ["/a", "/b"])
        table.replaceAll(rulesVersion: 1, teams: [:], cdhashes: [:], held: [], kept: [])
        #expect(table.heldPaths.isEmpty)
    }
}
