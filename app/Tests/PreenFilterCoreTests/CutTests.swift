import Foundation
import Testing

@testable import PreenFilterCore

private let one = CutProc(pid: 100, version: 1)
private let two = CutProc(pid: 101, version: 2)
private let other = CutProc(pid: 200, version: 1)

private func cuts(
    _ procs: [CutProc], revision: UInt64 = 1, part: Int = 0, last: Bool = true
) -> [UInt8] {
    let list = procs.map { "{\"pid\":\($0.pid),\"version\":\($0.version)}" }.joined(separator: ",")
    return [UInt8](
        "{\"type\":\"cuts\",\"revision\":\(revision),\"part\":\(part),\"last\":\(last),\"procs\":[\(list)]}".utf8)
}

private func answer(_ id: UInt64, _ p: CutProc, _ cut: Bool) -> [UInt8] {
    [UInt8]("{\"type\":\"cut_answer\",\"id\":\(id),\"pid\":\(p.pid),\"version\":\(p.version),\"cut\":\(cut)}".utf8)
}

private func flow(of procs: [CutProc], to address: String = "93.184.216.34", code: CodeFacts? = app()) -> FlowFacts {
    var f = PreenFilterCoreTests.flow(code, to: address)
    f.processes = procs
    return f
}

private func engine(_ line: Line, rules: [FilterRule] = [], strict: Bool = false) -> FilterEngine {
    let e = FilterEngine(build: "1", line: line, flows: line)
    e.helperConnected()
    e.receive(helloJSON, now: 0, time: 0)
    e.receive(rulesJSON(rules, strict: strict), now: 0, time: 0)
    e.receive(present, now: 0, time: 0)
    return e
}

private func send(_ e: FilterEngine, _ bytes: [UInt8], now: UInt64 = 0) { e.receive(bytes, now: now, time: 0) }

@discardableResult
private func new(_ e: FilterEngine, _ id: UInt64, _ procs: [CutProc], now: UInt64 = 0) -> Bool? {
    e.newFlow(id, flow(of: procs), now: now, time: 0)
}

private func checksSent(_ line: Line) -> [String] { line.sent("cut_check") }

private func records(_ e: FilterEngine, _ line: Line) -> String {
    e.tick(now: 0, time: 0)
    return line.sent("filter_records").joined()
}

@Suite struct CutTests {
    @Test func cutsReadyFollowsTheGreeting() {
        let line = Line()
        _ = engine(line)
        #expect(line.sent("cuts_ready") == [#"{"op":"cuts_ready"}"#])
    }

    @Test func nothingIsAskedWhenNothingIsCut() {
        let line = Line()
        let e = engine(line)
        #expect(new(e, 1, [one]) == true)
        send(e, cuts([]))
        #expect(new(e, 2, [one]) == true)
        #expect(checksSent(line).isEmpty)
    }

    @Test func aListedProcessIsBlockedAndTheRecordSaysCut() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [one]) == false)
        #expect(records(e, line).contains(#""by":"cut""#))
    }

    @Test func theCutComesBeforeAnAllowRule() {
        let line = Line()
        let e = engine(line, rules: [rule(1, .allow, team: teamA)])
        // The rule does fit this app: without the cut the flow passes.
        #expect(new(e, 2, [other]) == true)
        send(e, cuts([one]))
        #expect(new(e, 1, [one]) == false)
    }

    @Test func theCutComesBeforeStrictModeAndNobodyIsAsked() {
        let line = Line()
        let e = engine(line, strict: true)
        send(e, cuts([one]))
        #expect(new(e, 1, [one]) == false)
        #expect(line.sent("filter_ask").isEmpty)
    }

    @Test func aCutWorksBeforeTheFirstRuleTable() {
        let line = Line()
        let e = FilterEngine(build: "1", line: line, flows: line)
        e.helperConnected()
        send(e, helloJSON)
        send(e, cuts([one]))
        #expect(new(e, 1, [one]) == false)
    }

    @Test func preensOwnCodeAndLoopbackAreNeverCut() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        let mine = app("dev.koushamad.preen", team: teamB)
        #expect(e.newFlow(1, flow(of: [one], code: mine), now: 0, time: 0) == true)
        #expect(e.newFlow(2, flow(of: [one], to: "127.0.0.1"), now: 0, time: 0) == true)
        #expect(e.newFlow(3, flow(of: [other], to: "::1"), now: 0, time: 0) == true)
        #expect(checksSent(line).isEmpty)
    }

    @Test func eitherProcessOfAFlowCounts() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([two]))
        #expect(new(e, 1, [other, two]) == false)
    }

    @Test func anUnknownProcessWaitsAndTheAnswerDecides() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        #expect(checksSent(line) == [#"{"id":1,"op":"cut_check","pid":200,"version":1}"#])
        #expect(e.hasWork && e.nextDeadline == cutCheckNanoseconds)
        send(e, answer(1, other, true))
        #expect(line.answers.count == 1 && line.answers[0] == (1, false))
        // The answer is kept: the next flow of the process is blocked at once.
        #expect(new(e, 2, [other]) == false)
        #expect(checksSent(line).count == 1)
    }

    @Test func aClearAnswerGoesOnToTheRulesAndToStrictMode() {
        let line = Line()
        let e = engine(line, rules: [rule(1, .block)])
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        send(e, answer(1, other, false))
        #expect(line.answers[0] == (1, false))
        #expect(new(e, 2, [other]) == false)

        let line2 = Line()
        let strict = engine(line2, strict: true)
        send(strict, cuts([one]))
        #expect(new(strict, 1, [other]) == nil)
        send(strict, answer(1, other, false))
        #expect(line2.answers.isEmpty && line2.sent("filter_ask").count == 1)
    }

    @Test func severalFlowsOfAProcessShareOneCheck() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        #expect(new(e, 2, [other]) == nil)
        #expect(checksSent(line).count == 1)
        send(e, answer(1, other, false))
        #expect(line.answers.map(\.0) == [1, 2])
        #expect(line.answers.allSatisfy { $0.1 })
    }

    @Test func anAnswerForAnotherProcessOrNumberIsNotTaken() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        send(e, answer(9, other, true))
        send(e, answer(1, CutProc(pid: 200, version: 7), true))
        #expect(line.answers.isEmpty)
    }

    @Test func noAnswerForOneSecondAllows() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        e.tick(now: cutCheckNanoseconds - 1, time: 0)
        #expect(line.answers.isEmpty)
        e.tick(now: cutCheckNanoseconds, time: 0)
        #expect(line.answers.count == 1 && line.answers[0] == (1, true))
        // Nothing was learned, so the next flow asks again.
        #expect(new(e, 2, [other], now: cutCheckNanoseconds) == nil)
        #expect(checksSent(line).count == 2)
    }

    @Test func anErrorForTheCheckAllowsAndKeepsTheRecords() {
        let line = Line()
        let e = engine(line)
        // A blocking rule and one blocked flow give a batch of records that is on its way.
        send(e, rulesJSON([rule(1, .block)], generation: 2))
        #expect(new(e, 1, [other]) == false)
        e.tick(now: 0, time: 0)
        // No rule blocks any more, so the answer below comes from the check alone.
        send(e, rulesJSON([], generation: 3))
        send(e, cuts([one]))
        #expect(new(e, 2, [other]) == nil)
        send(e, [UInt8](#"{"type":"error","code":"busy","message":"too many checks","check":1}"#.utf8))
        #expect(line.answers.last! == (2, true))
        e.helperConnected()
        send(e, helloJSON)
        // The batch is still there and is sent again.
        let sent = line.sent("filter_records")
        #expect(sent.count == 2 && sent.first == sent.last)
    }

    @Test func aLostHelperAllowsTheUnknownAndTheCutStaysCut() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        e.helperLost(time: 0)
        #expect(line.answers.count == 1 && line.answers[0] == (1, true))
        #expect(new(e, 2, [other]) == true)
        #expect(new(e, 3, [one]) == false)
        #expect(checksSent(line).count == 1)
    }

    @Test func theLimitCountsProcessesSoNoFlowOfAnAskedOnePasses() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        for i in 0..<300 { #expect(new(e, UInt64(i + 1), [other]) == nil) }
        #expect(checksSent(line).count == 1)
        send(e, answer(1, other, true))
        #expect(line.answers.count == 300 && line.answers.allSatisfy { !$0.1 })
    }

    @Test func onlyAnUnknownProcessOverTheLimitPasses() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        let procs = (0..<cutMaxWaiting).map { CutProc(pid: Int32($0 + 1000), version: 1) }
        for (i, p) in procs.enumerated() { #expect(new(e, UInt64(i + 1), [p]) == nil) }
        #expect(new(e, 5000, [other]) == nil)
        #expect(new(e, 5001, [procs[0]]) == nil)
        #expect(new(e, 5002, [one]) == false)
    }

    @Test func atMost2000FlowsWaitAndAKnownCutOneStaysBlocked() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        for i in 0..<cutMaxHeld { #expect(new(e, UInt64(i + 1), [other]) == nil) }
        #expect(new(e, 9000, [other]) == true)
        #expect(new(e, 9001, [other, one]) == false)
    }

    @Test func afterThreeChecksWithoutAnAnswerNothingIsHeldFor30Seconds() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        let procs = (0..<8).map { CutProc(pid: Int32($0 + 1000), version: 1) }
        let second = cutCheckNanoseconds
        for i in 0..<3 {
            #expect(new(e, UInt64(i + 1), [procs[i]], now: UInt64(i) * second) == nil)
            e.tick(now: UInt64(i + 1) * second, time: 0)
        }
        #expect(new(e, 4, [procs[3]], now: 3 * second) == true)
        #expect(new(e, 5, [procs[3]], now: 32 * second) == true)
        // A listed process stays cut.
        #expect(new(e, 6, [one], now: 32 * second) == false)
        #expect(checksSent(line).count == 3)
        // Then one check is tried, and flows of that process wait with it.
        #expect(new(e, 7, [procs[4]], now: 33 * second) == nil)
        #expect(new(e, 8, [procs[5]], now: 33 * second) == true)
        #expect(new(e, 9, [procs[4]], now: 33 * second) == nil)
        e.tick(now: 34 * second, time: 0)
        #expect(new(e, 10, [procs[6]], now: 35 * second) == true)
        #expect(checksSent(line).count == 4)
    }

    @Test func anAnswerEndsThePause() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        let second = cutCheckNanoseconds
        let procs = (0..<6).map { CutProc(pid: Int32($0 + 1000), version: 1) }
        for i in 0..<3 { #expect(new(e, UInt64(i + 1), [procs[i]]) == nil) }
        e.tick(now: second, time: 0)
        #expect(new(e, 4, [procs[3]], now: 31 * second) == nil)
        send(e, answer(4, procs[3], false), now: 31 * second)
        #expect(new(e, 5, [procs[4]], now: 31 * second) == nil)
        #expect(new(e, 6, [procs[5]], now: 31 * second) == nil)
    }

    @Test func aCutAnswerFromBeforeAListWithoutTheProcessIsNotTaken() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one, two]))
        #expect(new(e, 1, [other]) == nil)
        send(e, cuts([two], revision: 2))
        send(e, answer(1, other, true))
        // Asked again, not blocked.
        #expect(line.answers.isEmpty && checksSent(line).count == 2)
        #expect(new(e, 2, [other]) == nil)
        send(e, answer(2, other, false))
        #expect(line.answers.count == 2 && line.answers.allSatisfy { $0.1 })
    }

    @Test func anErrorRightAfterCutsReadyNeverGivesUpRecords() {
        let line = Line()
        let e = engine(line)
        // Rules that block give a batch of records that is on its way.
        send(e, rulesJSON([rule(1, .block)], generation: 2))
        #expect(new(e, 1, [other]) == false)
        e.tick(now: 0, time: 0)
        let bad = [UInt8](#"{"type":"error","code":"bad-request","message":"unknown op"}"#.utf8)
        send(e, bad)
        e.helperConnected()
        send(e, helloJSON)
        // The batch is still there.
        #expect(line.sent("filter_records").count == 2)
    }

    @Test func aNewCutForgetsTheClearAnswers() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        send(e, answer(1, other, false))
        #expect(new(e, 2, [other]) == true)
        send(e, cuts([one, two], revision: 2))
        #expect(new(e, 3, [other]) == nil)
        #expect(checksSent(line).count == 2)
    }

    @Test func aClearAnswerAskedBeforeANewCutIsNotKept() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        send(e, cuts([one, two], revision: 2))
        send(e, answer(1, other, false))
        #expect(new(e, 2, [other]) == nil)
    }

    @Test func theSameNumberWithANewVersionIsUnknownAgain() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [CutProc(pid: 100, version: 2)]) == nil)
        #expect(new(e, 2, [other]) == nil)
        send(e, answer(2, other, false))
        #expect(new(e, 3, [CutProc(pid: 200, version: 2)]) == nil)
    }

    @Test func theListIsReplacedAndAnUncutProcessPassesAtOnce() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        send(e, cuts([two], revision: 2))
        #expect(new(e, 1, [two]) == false)
        send(e, cuts([], revision: 3))
        #expect(new(e, 2, [two]) == true)
        #expect(new(e, 3, [one]) == true)
    }

    @Test func openFlowsOfACutProcessAreEnded() {
        let line = Line()
        let e = engine(line)
        #expect(new(e, 1, [one]) == true)
        #expect(new(e, 2, [other]) == true)
        send(e, cuts([one]))
        #expect(line.ended == [[1]])
        e.ended(1, bytesIn: 5, bytesOut: 6, time: 0)
        let sent = records(e, line)
        #expect(sent.contains(#""by":"cut""#) && sent.contains(#""blocked":true"#))
    }

    @Test func aWaitingStrictQuestionOfACutProcessEndsAsBlocked() {
        let line = Line()
        let e = engine(line, strict: true)
        #expect(new(e, 1, [one]) == nil)
        send(e, cuts([one]))
        #expect(line.answers.count == 1 && line.answers[0] == (1, false))
        #expect(line.sent("filter_ask_end").count == 1)
        #expect(records(e, line).contains(#""by":"cut""#))
    }

    @Test func aCutThatCameWhileAFlowWaitedBlocksItAtResume() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([two]))
        #expect(new(e, 1, [other]) == nil)
        send(e, answer(1, other, false))
        send(e, cuts([two, other], revision: 2))
        #expect(!e.resume(1, allow: true, time: 0))
    }

    @Test func aBrokenOrHostileListIsDroppedAndTheLastGoodOneStays() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        let bad: [[UInt8]] = [
            cuts([two], revision: 2, part: 1),
            [UInt8](#"{"type":"cuts","revision":2,"part":0,"last":true,"procs":[],"extra":1}"#.utf8),
            [UInt8](#"{"type":"cuts","revision":2,"part":0,"last":true,"last":true,"procs":[]}"#.utf8),
            [UInt8](#"{"type":"cuts","revision":2,"part":0,"last":true,"procs":[{"pid":0,"version":1}]}"#.utf8),
            [UInt8](
                #"{"type":"cuts","revision":2,"part":0,"last":true,"procs":[{"pid":5,"version":4294967296}]}"#.utf8),
            [UInt8](#"{"type":"cuts","revision":2,"part":0,"last":true,"procs":[{"pid":5}]}"#.utf8),
            [UInt8](#"{"type":"cuts","revision":2,"part":0,"last":true,"procs":[{"pid":5,"version":1,"a":1}]}"#.utf8),
        ]
        for message in bad { send(e, message) }
        // A part of another revision, and a gap, do not finish a list.
        send(e, cuts([], revision: 3, last: false))
        send(e, cuts([], revision: 4, part: 1))
        send(e, cuts([], revision: 3, part: 1))
        send(e, cuts([], revision: 5, last: false))
        send(e, cuts([], revision: 5, part: 2))
        #expect(new(e, 1, [one]) == false)
    }

    @Test func aListInPartsCountsWhenItIsComplete() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one], last: false))
        #expect(new(e, 1, [one]) == true)
        send(e, cuts([two], part: 1))
        #expect(new(e, 2, [one]) == false && new(e, 3, [two]) == false)
    }

    @Test func aListOverTheLimitIsDropped() {
        var assembly = CutAssembly()
        let full = (0..<cutMaxProcs).map { CutProc(pid: Int32($0 + 1), version: 1) }
        #expect(assembly.take(CutsPart(revision: 1, part: 0, last: false, procs: full)) == .waiting)
        #expect(assembly.take(CutsPart(revision: 1, part: 1, last: true, procs: [one])) == .dropped)
    }

    @Test func theKnownAnswersAreBounded() {
        var list = CutList()
        list.replace([one])
        for i in 0...cutMaxKnown {
            list.answer(CutProc(pid: Int32(i + 1000), version: 1), cut: false, asked: list.stamp)
        }
        #expect(list.knownCount == cutMaxKnown)
        #expect(list.decide(CutProc(pid: 1000, version: 1)) == .unknown)
        #expect(list.decide(CutProc(pid: 1001, version: 1)) == .clear)
    }

    @Test func aCutAnswerHoldsOnlyWhileTheListHasTheProcess() {
        var list = CutList()
        list.replace([one])
        list.answer(other, cut: true, asked: list.stamp)
        #expect(list.decide(other) == .cut)
        list.replace([one])
        #expect(list.decide(other) == .unknown)
    }

    @Test func aFlowThatEndsWhileItWaitsForTheCheckIsForgotten() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([one]))
        #expect(new(e, 1, [other]) == nil)
        e.ended(1, bytesIn: 0, bytesOut: 0, time: 0)
        send(e, answer(1, other, true))
        #expect(line.answers.isEmpty)
    }
}

@Suite struct CutBurstTests {
    private func full(_ line: Line) -> (FilterEngine, [CutProc]) {
        let e = engine(line)
        send(e, cuts([one]))
        let procs = (0..<cutMaxWaiting).map { CutProc(pid: Int32($0 + 1000), version: 1) }
        for (i, p) in procs.enumerated() { #expect(new(e, UInt64(i + 1), [p]) == nil) }
        return (e, procs)
    }

    @Test func aProcessOverTheLimitIsAskedWhenACheckEnds() {
        let line = Line()
        let (e, procs) = full(line)
        #expect(new(e, 5000, [other]) == nil)
        #expect(checksSent(line).count == cutMaxWaiting)
        send(e, answer(1, procs[0], false))
        #expect(checksSent(line).count == cutMaxWaiting + 1)
        send(e, answer(UInt64(cutMaxWaiting + 1), other, true))
        #expect(line.answers.contains { $0 == (5000, false) })
    }

    @Test func oneThatNeverGetsItsTurnPassesAfterASecond() {
        let line = Line()
        let (e, _) = full(line)
        #expect(new(e, 5000, [other]) == nil)
        e.tick(now: cutCheckNanoseconds - 1, time: 0)
        #expect(line.answers.isEmpty)
        e.tick(now: cutCheckNanoseconds, time: 0)
        #expect(line.answers.contains { $0 == (5000, true) })
    }

    @Test func aBrokenListIsAFaultUntilAWholeOneComes() {
        let line = Line()
        let e = engine(line)
        send(e, cuts([two], revision: 2, part: 1))
        #expect(line.sent.last == #"{"op":"filter_state","rules":1,"state":"fault"}"#)
        send(e, cuts([two], revision: 3))
        #expect(line.sent.last == #"{"op":"filter_state","rules":1,"state":"on"}"#)
    }
}
