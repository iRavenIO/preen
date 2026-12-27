import Foundation
import Testing

@testable import PreenFilterCore

private func engine(_ line: Line, hello: Bool = true) -> FilterEngine {
    let e = FilterEngine(build: "1", line: line, flows: line)
    e.helperConnected()
    if hello { e.receive(helloJSON, now: 0, time: 0) }
    return e
}

private func send(_ e: FilterEngine, _ bytes: [UInt8]) { e.receive(bytes, now: 0, time: 0) }
private func send(_ e: FilterEngine, _ text: String) { send(e, [UInt8](text.utf8)) }
private func new(_ e: FilterEngine, _ id: UInt64, _ f: FlowFacts = flow()) -> Bool? {
    e.newFlow(id, f, now: 0, time: 0)
}

@Suite struct FilterEngineTests {
    @Test func noRulesAllowsAll() {
        let line = Line()
        let e = engine(line)
        #expect(!e.hasRules)
        #expect(new(e, 1) == true)
        #expect(line.sent.last == #"{"op":"filter_state","rules":0,"state":"on"}"#)
    }

    @Test func nothingBeforeTheGreeting() {
        let line = Line()
        let e = engine(line, hello: false)
        send(e, rulesJSON([rule(1, .block)]))
        #expect(!e.hasRules)
        #expect(line.sent.count == 1)
    }

    @Test func rulesInParts() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([rule(1, .block)], last: false))
        #expect(!e.hasRules && new(e, 1) == true)
        send(e, rulesJSON([rule(2, .block, "a.b")], part: 1))
        #expect(e.hasRules && e.generation == 1)
        #expect(new(e, 2) == false)
        #expect(line.ended == [[1]])
        #expect(line.sent.last == #"{"op":"filter_state","rules":1,"state":"on"}"#)
    }

    @Test(arguments: [
        // missing, repeated, another generation, the strict flag changed, an undecodable message
        rulesJSON([], generation: 2, part: 2), rulesJSON([], generation: 2, part: 0, last: false),
        rulesJSON([], generation: 3, part: 1), rulesJSON([], generation: 2, part: 1, strict: true),
        [UInt8]("{".utf8),
    ])
    func brokenParts(_ second: [UInt8]) {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([rule(1, .block)]))
        send(e, rulesJSON([], generation: 2, last: false))
        let before = line.sent.count
        send(e, second)
        #expect(line.sent.count == before + 1)
        #expect(line.sent.last == #"{"op":"filter_state","rules":1,"state":"on"}"#)
        // The last part of the dropped table does not complete it, and the old rules stay.
        send(e, rulesJSON([], generation: 2, part: 1))
        #expect(e.generation == 1 && new(e, 1) == false)
    }

    @Test func aRefusedWholeTableIsAskedForAgain() {
        let line = Line()
        let e = engine(line)
        send(e, #"{"type":"filter_rules","extra":1}"#)
        #expect(!e.hasRules)
        #expect(line.sent("filter_state").count == 2)
    }

    @Test func alwaysBrokenIsAFault() {
        let line = Line()
        let e = engine(line)
        for _ in 0..<4 { send(e, "{") }
        #expect(line.sent.last == #"{"op":"filter_state","rules":0,"state":"fault"}"#)
        let count = line.sent.count
        for _ in 0..<50 { send(e, "{") }
        #expect(line.sent.count == count)
        // A good table ends the fault.
        send(e, rulesJSON([rule(1, .block)]))
        #expect(line.sent.last == #"{"op":"filter_state","rules":1,"state":"on"}"#)
    }

    @Test func oneLostPartIsAskedForOnce() {
        let line = Line()
        let e = engine(line)
        let before = line.sent.count
        send(e, rulesJSON([], last: false))
        for part in 2..<40 { send(e, rulesJSON([], part: part, last: part == 39)) }
        #expect(line.sent.count == before + 1 && !e.hasRules)
        send(e, rulesJSON([rule(1, .block)]))
        #expect(e.hasRules)
    }

    @Test func loopbackTakesNoPlace() {
        let line = Line()
        let e = engine(line)
        for id in 1...UInt64(engineMaxOpen + 1) { _ = new(e, id, flow(to: "127.0.0.1")) }
        #expect(e.notKept == 0)
        #expect(new(e, 100_000) == true)
        send(e, rulesJSON([rule(1, .block)]))
        #expect(line.ended == [[100_000]])
    }

    @Test func refusedTableKeepsTheOld() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([rule(1, .block)]))
        send(e, rulesJSON([rule(2, .allow), rule(2, .block)], generation: 2))
        #expect(e.generation == 1 && new(e, 1) == false)
        #expect(line.sent.last == #"{"op":"filter_state","rules":1,"state":"fault"}"#)
    }

    @Test func askAndAnswer() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([], strict: true))
        #expect(e.newFlow(1, flow(), process: Data([1]), now: 0, time: 0) == nil)
        #expect(new(e, 1) == nil)
        #expect(new(e, 2) == nil)
        #expect(line.sent("filter_ask").count == 1)
        send(e, #"{"type":"filter_answer","question":1,"answer":"block"}"#)
        #expect(line.answers.map(\.0) == [1, 2] && line.answers.allSatisfy { !$0.1 })
        #expect(line.sent("filter_ask_end").isEmpty)
        #expect(new(e, 3) == false)
        // The process of the answer ended: the next one is asked about.
        e.ended(processes: [Data([1])])
        #expect(new(e, 4) == nil)
    }

    @Test func aQuestionWithoutAFlowStaysUntilItsProcessEnds() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([], strict: true))
        #expect(e.newFlow(1, flow(), process: Data([1]), now: 0, time: 0) == nil)
        e.ended(1, bytesIn: 0, bytesOut: 0, time: 0)
        #expect(line.sent("filter_ask_end").isEmpty && e.waiting == 0 && e.hasWork)
        e.ended(processes: [Data([1])])
        #expect(line.sent("filter_ask_end").count == 1)
    }

    @Test func timeout() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([], strict: true))
        #expect(new(e, 1) == nil)
        #expect(e.nextDeadline == 15 * second)
        e.receive(present, now: 50 * second, time: 50)
        #expect(e.nextDeadline == 60 * second)
        e.tick(now: 60 * second, time: 60)
        #expect(line.answers.map(\.1) == [false])
        #expect(line.sent("filter_ask_end").count == 1)
        #expect(line.sent("filter_records").first?.contains(#""by":"no-answer""#) == true)
    }

    @Test func tableChangesWhileFlowsWait() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([], strict: true))
        #expect(new(e, 1) == nil)
        #expect(new(e, 2, flow(app("a.b"))) == nil)
        send(e, rulesJSON([rule(1, .block)], generation: 2, strict: true))
        #expect(line.answers.map(\.0) == [1] && line.answers.map(\.1) == [false])
        send(e, rulesJSON([rule(1, .block)], generation: 3))
        #expect(line.answers.map(\.0) == [1, 2] && line.answers.map(\.1) == [false, true])
        #expect(e.waiting == 0)
    }

    @Test func nobodyThere() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([], strict: true))
        #expect(new(e, 1) == nil)
        send(e, #"{"type":"filter_present","present":false}"#)
        #expect(line.answers.map(\.1) == [true])
        #expect(new(e, 2) == true)
        send(e, #"{"type":"filter_present","present":true}"#)
        #expect(new(e, 3) == nil)
    }

    @Test func theLastPartIsNewerThanPresent() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([], last: false, strict: true, ask: true))
        send(e, #"{"type":"filter_present","present":false}"#)
        send(e, rulesJSON([], part: 1, strict: true, ask: true))
        // The part came after the word, so its flag counts.
        #expect(new(e, 1) == nil)
    }

    @Test func helperLostAndBack() {
        let line = Line()
        let e = engine(line)
        send(e, rulesJSON([rule(1, .block, "a.b")], strict: true))
        #expect(new(e, 1) == nil)
        #expect(new(e, 2, flow(app("a.b"))) == false)
        e.tick(now: 0, time: 0)
        let first = line.sent("filter_records")
        #expect(first.count == 1)
        let before = line.sent.count
        e.helperLost(time: 1)
        #expect(line.answers.map(\.1) == [true])
        // The rules stay, and nothing is sent into the lost line.
        #expect(new(e, 3, flow(app("a.b"))) == false)
        #expect(new(e, 4) == true)
        e.tick(now: 0, time: 1)
        #expect(line.sent.count == before)
        e.helperConnected()
        send(e, helloJSON)
        #expect(line.sent("filter_records") == [first[0], first[0]])
        send(e, #"{"type":"cuts","revision":1,"part":0,"last":true,"procs":[]}"#)
        send(e, #"{"type":"error","code":"busy","message":"later"}"#)
        #expect(line.sent("filter_records").count == 2)
        e.tick(now: 0, time: 1)
        #expect(line.sent("filter_records") == [first[0], first[0], first[0]])
        send(e, #"{"type":"filter_records_ok","batch":1}"#)
        #expect(line.sent("filter_records").count == 4)
    }

    @Test func aRefusedBatchDoesNotHoldUpTheRest() {
        let line = Line()
        let e = engine(line)
        // The list the helper pushes on cuts_ready, so that the error below is about the records.
        send(e, #"{"type":"cuts","revision":1,"part":0,"last":true,"procs":[]}"#)
        send(e, rulesJSON([rule(1, .block)]))
        for id in 1...3 { _ = new(e, UInt64(id)) }
        e.tick(now: 0, time: 0)
        // Once it is sent again, then given up.
        send(e, #"{"type":"error","code":"bad-request","message":"no"}"#)
        e.tick(now: 0, time: 0)
        send(e, #"{"type":"error","code":"bad-request","message":"no"}"#)
        _ = new(e, 4)
        e.tick(now: 0, time: 0)
        let sent = line.sent("filter_records")
        #expect(sent.count == 3)
        #expect(sent.last?.contains(#""batch":2,"dropped":3"#) == true)
    }

    @Test func recordsOfEndedFlows() {
        let line = Line()
        let e = engine(line)
        #expect(new(e, 1) == true)
        #expect(new(e, 2, flow(to: "127.0.0.1")) == true)
        send(e, rulesJSON([rule(1, .block)]))
        e.ended(1, bytesIn: 10, bytesOut: 20, time: 9)
        e.ended(2, bytesIn: 1, bytesOut: 1, time: 9)
        e.ended(1, bytesIn: 10, bytesOut: 20, time: 9)
        e.tick(now: 0, time: 9)
        let sent = line.sent("filter_records")
        #expect(sent.count == 1)
        #expect(sent[0].components(separatedBy: #""name""#).count == 2)
        #expect(sent[0].contains(#""bytes_in":10"#) && sent[0].contains(#""blocked":true"#))
    }

    @Test func openFlowsAreBounded() {
        let line = Line()
        let e = engine(line)
        for i in 0..<(engineMaxOpen + 2) { #expect(new(e, UInt64(i)) == true) }
        #expect(e.notKept == 2)
        send(e, rulesJSON([rule(1, .block)]))
        #expect(line.ended.first?.count == engineMaxOpen)
    }

    private func strictEngine(_ line: Line) -> FilterEngine {
        let e = engine(line)
        send(e, rulesJSON([], strict: true, ask: true))
        return e
    }

    @Test func aFlowThatEndsWhileItWaits() {
        let line = Line()
        let e = strictEngine(line)
        #expect(new(e, 1) == nil)
        e.ended(1, bytesIn: 0, bytesOut: 0, time: 0)
        #expect(e.waiting == 0 && line.sent("filter_ask_end").count == 1 && line.answers.isEmpty)
        send(e, #"{"type":"filter_answer","question":1,"answer":"allow"}"#)
        #expect(line.answers.isEmpty)
        e.tick(now: 0, time: 0)
        #expect(line.sent("filter_records").first?.contains(#""by":"no-answer""#) == true)
    }

    @Test func presenceThatEndsWithoutAWord() {
        let line = Line()
        let e = strictEngine(line)
        #expect(new(e, 1) == nil)
        e.tick(now: 15 * second - 1, time: 14)
        #expect(line.answers.isEmpty)
        e.tick(now: 15 * second, time: 15)
        #expect(line.answers.map(\.1) == [true] && line.sent("filter_ask_end").count == 1)
    }

    @Test func aRefusedQuestionLeavesTheRecords() {
        let line = Line()
        let e = strictEngine(line)
        send(e, rulesJSON([rule(1, .block, "a.b")], generation: 2, strict: true, ask: true))
        #expect(new(e, 1, flow(app("a.b"))) == false)
        e.tick(now: 0, time: 0)
        let batch = line.sent("filter_records")
        #expect(batch.count == 1)
        #expect(new(e, 2) == nil)
        send(e, #"{"type":"error","code":"bad-request","message":"no","question":1}"#)
        #expect(line.answers.map(\.0) == [2] && line.answers.map(\.1) == [true])
        #expect(line.sent("filter_ask_end").isEmpty)
        #expect(new(e, 3) == true)
        // The batch is still the one on its way: not refused, not sent again.
        e.tick(now: 0, time: 0)
        #expect(line.sent("filter_records") == batch)
        e.helperConnected()
        send(e, helloJSON)
        #expect(line.sent("filter_records").last == batch[0])
    }

    @Test func aBlockWhileTheResumeWaits() {
        let line = Line()
        let e = strictEngine(line)
        #expect(new(e, 1) == nil)
        #expect(new(e, 2) == nil)
        send(e, #"{"type":"filter_answer","question":1,"answer":"allow"}"#)
        #expect(line.answers.map(\.1) == [true, true])
        #expect(e.resume(1, allow: true, time: 0))
        send(e, rulesJSON([rule(1, .block)], generation: 2, strict: true, ask: true))
        #expect(!e.resume(2, allow: true, time: 0))
        e.tick(now: 0, time: 0)
        #expect(line.sent("filter_records").first?.contains(#""by":"0000000000000001""#) == true)
        #expect(!e.resume(3, allow: false, time: 0))
    }
}
