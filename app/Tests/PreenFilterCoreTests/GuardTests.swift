import Foundation
import Testing

@testable import PreenFilterCore

private func engine(_ line: Line, rules: [FilterRule] = [], strict: Bool = false) -> FilterEngine {
    let e = FilterEngine(build: "1", line: line, flows: line)
    e.helperConnected()
    e.receive(helloJSON, now: 0, time: 0)
    e.receive(rulesJSON(rules, strict: strict), now: 0, time: 0)
    return e
}

private func records(_ e: FilterEngine, _ line: Line, now: UInt64 = 0) -> [String] {
    e.tick(now: now, time: 0)
    return line.sent("filter_records")
}

private let badRequest = [UInt8](#"{"type":"error","code":"bad-request","message":"m"}"#.utf8)

@Suite struct FilterGuardTests {
    @Test func unreadableCodeStillFitsABlockRuleAndNoAllowRule() {
        let code = unreadableCode(identifier: "com.example.app", path: "", claim: nil)
        #expect(!code.valid && code.team == nil && !code.apple && code.codeID.isEmpty)
        let block = engine(Line(), rules: [rule(1, .block, team: teamA)])
        #expect(block.newFlow(1, flow(code), now: 0, time: 0) == false)
        let line = Line()
        let strict = engine(line, rules: [rule(1, .allow, team: teamA)], strict: true)
        strict.receive(present, now: 0, time: 0)
        #expect(strict.newFlow(1, flow(code), now: 0, time: 0) == nil)
    }

    @Test func onlyAnEndedProcessIsGone() {
        #expect(processIsGone(pathLength: 0, error: ESRCH))
        #expect(!processIsGone(pathLength: 0, error: ENOENT))
        #expect(!processIsGone(pathLength: 40, error: 0))
    }

    @Test func aSystemProcessDoesNotStandForAnAppThatCannotBeRead() {
        let system = app("com.apple.nsurlsessiond", team: nil, apple: true)
        let mine = Data([1])
        let theirs = Data([2])
        let read: (Data) -> CodeFacts? = { $0 == theirs ? system : nil }
        let other = flowCode(app: mine, program: theirs, read: read)
        #expect(other.app == nil && other.program == nil && other.token == nil)
        for appToken in [nil, theirs] {
            let same = flowCode(app: appToken, program: theirs, read: read)
            #expect((same.app ?? same.program) == system && same.token == theirs)
        }
    }

    @Test func readsThatHangAreStuckOnlyWhenEveryPlaceIsTaken() {
        var watch = ReadWatch()
        let first = watch.began(at: 0)
        for _ in 1..<(readsAtOnce - 1) { _ = watch.began(at: 0) }
        #expect(!watch.stuck(now: readStuckNanoseconds * 2))
        _ = watch.began(at: 5)
        #expect(!watch.stuck(now: readStuckNanoseconds + 5))
        #expect(watch.stuck(now: readStuckNanoseconds + 6))
        watch.ended(first)
        #expect(!watch.stuck(now: readStuckNanoseconds * 2))
    }

    @Test func stuckReadsAreAFaultAndANewTableDoesNotHideIt() {
        let line = Line()
        let e = engine(line)
        let fault = #"{"op":"filter_state","rules":1,"state":"fault"}"#
        e.readsAreStuck(true)
        #expect(line.sent.last == fault)
        e.receive(rulesJSON([]), now: 0, time: 0)
        #expect(line.sent.last == fault)
        e.readsAreStuck(false)
        #expect(line.sent.last == #"{"op":"filter_state","rules":1,"state":"on"}"#)
    }

    @Test func aMessageWithoutUsableDataIsHandledAsABrokenOne() {
        let bytes: [UInt8] = [1, 2]
        bytes.withUnsafeBytes {
            #expect(helperBytes($0.baseAddress, length: 2) == [1, 2])
            #expect(helperBytes($0.baseAddress, length: helperMessageMaxBytes + 1).isEmpty)
        }
        #expect(helperBytes(nil, length: 2).isEmpty)
        let line = Line()
        let e = engine(line)
        let before = line.sent.count
        e.receive([], now: 0, time: 0)
        #expect(line.sent.count == before + 1)
    }

    @Test func aFlowAllowedTooLateIsToldAsBlocked() {
        let line = Line()
        let e = engine(line)
        #expect(e.newFlow(1, flow(), now: 0, time: 0) == true)
        e.expired(1, time: 0)
        let sent = records(e, line).joined()
        #expect(sent.contains(#""blocked":true"#) && sent.contains(#""by":"no-answer""#))
    }

    @Test func aForgottenFlowIsCountedAndNotToldAsEnded() {
        let line = Line()
        let e = engine(line)
        #expect(e.newFlow(1, flow(), now: 0, time: 0) == true)
        e.forget(1)
        let sent = records(e, line).joined()
        #expect(sent.contains(#""dropped":1"#) && sent.contains(#""records":[]"#))
    }

    @Test func aLostConfirmationIsNotWaitedForWithoutEnd() {
        let line = Line()
        let e = engine(line)
        e.forget(9)
        #expect(e.newFlow(1, flow(), now: 0, time: 0) == true)
        e.ended(1, bytesIn: 1, bytesOut: 1, time: 0)
        #expect(records(e, line).count == 1 && e.hasWork)
        #expect(records(e, line, now: recordsResendNanoseconds - 1).count == 1)
        let again = records(e, line, now: recordsResendNanoseconds)
        #expect(again.count == 2 && again[0] == again[1])
    }

    @Test func aBadRequestGivesTheBatchUpOnlyTheSecondTime() {
        let line = Line()
        let e = engine(line)
        // The answer to the greeting comes first: an error before it is taken as that answer.
        e.receive([UInt8](#"{"type":"cuts","revision":1,"part":0,"last":true,"procs":[]}"#.utf8), now: 0, time: 0)
        #expect(e.newFlow(1, flow(), now: 0, time: 0) == true)
        e.ended(1, bytesIn: 1, bytesOut: 1, time: 0)
        _ = records(e, line)
        e.receive(badRequest, now: 0, time: 0)
        let again = records(e, line)
        #expect(again.count == 2 && again[0] == again[1])
        e.receive(badRequest, now: 0, time: 0)
        #expect(records(e, line).last?.contains(#""dropped":1"#) == true)
    }

    @Test func moreQuestionsThanTheHelperTakesAreBlocked() {
        var queue = AskQueue()
        _ = queue.setSomebody(true, now: 0)
        for i in 0..<askMaxWaiting {
            let facts = flow(app("com.example.app\(i)", team: nil, codeID: "c\(i)"))
            _ = queue.add(flow: UInt64(i), facts: facts, process: Data("\(i)".utf8), now: 0)
            _ = queue.drop(flow: UInt64(i))
        }
        #expect(queue.waiting == 0)
        let more = queue.add(flow: 1000, facts: flow(app("com.example.more", team: nil, codeID: "m")), now: 0)
        let released = more.compactMap { effect -> Release? in
            if case .release(let release) = effect { release } else { nil }
        }
        #expect(released.map(\.allow) == [false] && released.map(\.why) == [.tooMany])
        let joins = queue.add(flow: 1001, facts: flow(app("com.example.app0", team: nil, codeID: "c0")), now: 0)
        #expect(joins.isEmpty && queue.waiting == 1)
    }
}
