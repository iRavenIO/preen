import Testing
import os

@testable import PreenMonitorCore

private typealias Reply = @Sendable ([UInt8]?) -> Void

private final class FakeChannel: HelperChannel {
    struct Log: Sendable {
        var sent: [(text: String, reply: Reply)] = []
        var cancelled = false
    }
    let log = OSAllocatedUnfairLock(initialState: Log())
    let onMessage: @Sendable ([UInt8]) -> Void
    let onClosed: @Sendable () -> Void

    init(onMessage: @escaping @Sendable ([UInt8]) -> Void, onClosed: @escaping @Sendable () -> Void) {
        self.onMessage = onMessage
        self.onClosed = onClosed
    }

    func send(_ message: [UInt8], reply: @escaping Reply) {
        log.withLock { $0.sent.append((String(decoding: message, as: UTF8.self), reply)) }
    }
    func cancel() { log.withLock { $0.cancelled = true } }

    var sent: [String] { log.withLock { $0.sent.map(\.text) } }
    var cancelled: Bool { log.withLock { $0.cancelled } }
    func sent(_ op: String) -> [String] { sent.filter { $0.contains("\"op\":\"\(op)\"") } }
    func answer(_ op: String, _ text: String?, at index: Int = 0) {
        let reply = log.withLock { $0.sent.filter { $0.text.contains("\"op\":\"\(op)\"") }[index].reply }
        reply(text.map { [UInt8]($0.utf8) })
    }
    func push(_ text: String) { onMessage([UInt8](text.utf8)) }
}

private final class FakeClock: MonitorClock {
    let timers = OSAllocatedUnfairLock(initialState: [(wait: UInt64, body: @Sendable () -> Void)]())
    func now() -> UInt64 { 1_000 }
    func after(_ nanoseconds: UInt64, _ body: @escaping @Sendable () -> Void) {
        timers.withLock { $0.append((nanoseconds, body)) }
    }
    var seconds: [UInt64] { timers.withLock { $0.map { $0.wait / 1_000_000_000 } } }
    func fireLast() { timers.withLock { $0.last?.body }?() }
}

private final class Results: Sendable {
    private let list = OSAllocatedUnfairLock(initialState: [CheckResult]())
    var all: [CheckResult] { list.withLock { $0 } }
    var record: @Sendable (CheckResult) -> Void { { value in self.list.withLock { $0.append(value) } } }
}

private let file = FileIdentity(device: 1, inode: 2, size: 10, changeSeconds: 5, changeNanoseconds: 0)
private let other = FileIdentity(device: 1, inode: 3, size: 10, changeSeconds: 5, changeNanoseconds: 0)
private let identity = #""dev":1,"ino":2,"size":10,"ctime_sec":5,"ctime_nsec":0"#
private let hello =
    #"{"type":"monitor_hello","protocol":1,"build":"9","team":"ABCDE12345","identifiers":["own"]}"#
private let replacedError = #"{"type":"error","code":"replaced","message":"m"}"#
private let holdMessage = #"{"type":"monitor_hold","path":"/h",\#(identity),"family":"F"}"#
private let releaseMessage = #"{"type":"monitor_release",\#(identity)}"#

private func part(_ number: Int, last: Bool, team: String = "BADTEAM", held: String = "") -> String {
    #"{"type":"monitor_table","rules":"0000000000000007","teams":{"\#(team)":"T"},"cdhashes":{},"held":[\#(held)],"kept":[],"part":\#(number),"last":\#(last)}"#
}
private let ok = #"{"type":"ok"}"#
private let fields = #""ctime_nsec":0,"ctime_sec":5,"dev":1,"ino":2"#
private let malware = #"{"type":"monitor_verdict","verdict":"malware","rules":"0000000000000007","family":"X"}"#
private let heldEntry = #"{"path":"/h",\#(identity),"family":"F"}"#

private struct Rig {
    let channels = OSAllocatedUnfairLock(initialState: [FakeChannel]())
    let clock = FakeClock()
    let link: HelperLink
    let engine: MonitorEngine
    let held = OSAllocatedUnfairLock(initialState: [String]())

    init(greet: Bool = true) {
        let channels = channels
        link = HelperLink(build: "12", clock: clock) { onMessage, onClosed in
            let made = FakeChannel(onMessage: onMessage, onClosed: onClosed)
            channels.withLock { $0.append(made) }
            return made
        }
        engine = MonitorEngine(
            decision: ExecDecision(ownTeamID: "", ownIdentifiers: []), checker: link, clock: clock)
        let held = held
        engine.onHeldChanged { add, remove in
            held.withLock { $0 += add.map { "+" + $0 } + remove.map { "-" + $0 } }
            return 0
        }
        link.start(engine: engine)
        if greet { channel.answer("monitor_hello", hello) }
    }

    var channel: FakeChannel { channels.withLock { $0.last! } }
    var count: Int { channels.withLock { $0.count } }
    var changes: [String] { held.withLock { $0 } }
    var opens: Bool { engine.openHeld(file: file, path: nil, openerIsPreen: false) }
    func check(_ results: Results, path: String = "/a") { link.check(path: path, file: file, reply: results.record) }
    func start(_ facts: ProgramFacts, deadline: UInt64 = 1_000_000) {
        engine.programStart(
            facts: facts, path: "/p", scriptPath: nil, deadlineNanoseconds: deadline) { _ in }
    }
    /// Whether a program of the denied team is stopped.
    func teamDenied() -> Bool {
        let answer = OSAllocatedUnfairLock(initialState: true)
        engine.programStart(
            facts: ProgramFacts(file: file, teamID: "BADTEAM", signatureValid: true), path: "/p",
            scriptPath: nil, deadlineNanoseconds: 1_000
        ) { allow in answer.withLock { $0 = allow } }
        return !answer.withLock { $0 }
    }
}

@Suite struct HelperLinkTests {
    @Test func helloGivesTheOwnTeam() {
        let rig = Rig(greet: false)
        #expect(rig.channel.sent == [#"{"build":"12","op":"monitor_hello","protocol":1}"#])
        #expect(!rig.engine.isPreen(teamID: "", signingID: "own", signatureValid: true))
        rig.channel.answer("monitor_hello", hello)
        #expect(rig.engine.isPreen(teamID: "ABCDE12345", signingID: "own", signatureValid: true))
        #expect(!rig.engine.isPreen(teamID: "ABCDE12345", signingID: "own", signatureValid: false))
    }

    @Test func tableBeforeTheHelloReply() {
        let rig = Rig(greet: false)
        rig.channel.push(part(0, last: false, held: heldEntry))
        #expect(rig.opens)
        rig.channel.push(part(1, last: true, team: "SECOND"))
        #expect(!rig.opens)
        #expect(rig.changes == ["+/h"])
        #expect(rig.teamDenied())
    }

    @Test func incompleteOutOfOrderAndBrokenTablesChangeNothing() {
        let broken = #"{"type":"monitor_table","part":1}"#
        let cases: [[String]] = [
            [part(0, last: false, held: heldEntry)],
            [part(1, last: true, held: heldEntry)],
            [part(0, last: false, held: heldEntry), part(2, last: true)],
            [part(0, last: false, held: heldEntry), part(2, last: false), part(1, last: true)],
            [part(0, last: false, held: heldEntry), broken, part(2, last: true)],
        ]
        for messages in cases {
            let rig = Rig()
            for message in messages { rig.channel.push(message) }
            #expect(rig.opens)
            #expect(rig.changes.isEmpty)
            #expect(!rig.teamDenied())
        }
    }

    @Test func holdAfterKeep() {
        let rig = Rig()
        let older = FileIdentity(device: 1, inode: 2, size: 9, changeSeconds: 4, changeNanoseconds: 0)
        rig.engine.release(older)
        rig.engine.release(file)
        rig.channel.push(holdMessage)
        #expect(!rig.opens)
        #expect(rig.changes == ["+/h"])
    }

    @Test func releaseAfterHoldWithADeniedTeam() {
        let rig = Rig()
        rig.channel.push(part(0, last: true))
        rig.channel.push(holdMessage)
        #expect(rig.teamDenied())
        rig.channel.push(releaseMessage)
        #expect(!rig.teamDenied())
        #expect(rig.opens)
        #expect(rig.changes == ["+/h", "-/h"])
    }

    @Test func holdStaysWhileAnotherVersionIsDenied() {
        let rig = Rig()
        rig.channel.push(holdMessage)
        rig.engine.deny(file: FileIdentity(device: 1, inode: 2, size: 11, changeSeconds: 6, changeNanoseconds: 0), family: "F")
        rig.channel.push(releaseMessage)
        #expect(!rig.opens)
    }

    @Test func aMovedHeldFileIsHeldAtItsNewPath() {
        let rig = Rig()
        rig.channel.push(holdMessage)
        rig.engine.fileChanged(path: "/moved", file: file, kind: .movedIn)
        #expect(rig.changes == ["+/h", "+/moved"])
    }

    @Test func aDeniedOpenIsReported() {
        let rig = Rig()
        rig.channel.push(holdMessage)
        #expect(!rig.engine.openHeld(file: file, path: "/h", openerIsPreen: false))
        #expect(rig.channel.sent("monitor_stopped").map { $0.contains(#""what":"open""#) } == [true])
    }

    @Test func aDeniedStartIsReported() {
        let rig = Rig()
        rig.channel.push(part(0, last: true))
        #expect(rig.teamDenied())
        #expect(rig.channel.sent("monitor_stopped").map { $0.contains(#""what":"start""#) } == [true])
    }

    @Test func verdicts() {
        let rig = Rig()
        let results = Results()
        let replies = [
            #"{"type":"monitor_verdict","verdict":"clean","rules":"0000000000000007"}"#,
            #"{"type":"monitor_verdict","verdict":"malware","rules":"0000000000000007","family":"X"}"#,
            #"{"type":"monitor_verdict","verdict":"unwanted","rules":"0000000000000007","family":"A"}"#,
            #"{"type":"monitor_verdict","verdict":"unknown","rules":"0000000000000007"}"#,
            #"{"type":"error","code":"busy","message":"m"}"#,
            "junk", nil,
        ]
        for (index, reply) in replies.enumerated() {
            rig.check(results)
            rig.channel.answer("monitor_check", reply, at: index)
        }
        #expect(
            results.all == [
                .clean(rulesVersion: 7), .malware(family: "X"), .unknown, .unknown, .unknown, .unknown, .unknown,
            ])
    }

    @Test func replyTwiceAndAfterTheClose() {
        let rig = Rig()
        let results = Results()
        rig.check(results)
        rig.check(results)
        let channel = rig.channel
        channel.answer("monitor_check", nil)
        channel.answer("monitor_check", nil)
        #expect(results.all == [.unknown])
        channel.onClosed()
        channel.onClosed()
        channel.answer("monitor_check", nil, at: 1)
        #expect(results.all == [.unknown, .unknown])
        #expect(channel.cancelled)
        #expect(rig.clock.seconds == [1])
    }

    @Test func noConnectionAnswersAtOnce() {
        let rig = Rig(greet: false)
        let results = Results()
        rig.check(results)
        #expect(results.all == [.unknown])
        #expect(rig.channel.sent("monitor_check").isEmpty)
    }

    @Test func the257thCheckIsAnsweredAtOnce() {
        let rig = Rig()
        let results = Results()
        for _ in 0..<256 { rig.check(results) }
        #expect(results.all.isEmpty)
        rig.check(results)
        #expect(results.all == [.unknown])
        #expect(rig.channel.sent("monitor_check").count == 256)
    }

    @Test func reconnectTimes() {
        let rig = Rig(greet: false)
        for _ in 0..<7 {
            rig.channel.onClosed()
            rig.clock.fireLast()
        }
        #expect(rig.clock.seconds == [1, 2, 4, 8, 16, 30, 30])
        rig.channel.answer("monitor_hello", hello)
        rig.channel.onClosed()
        #expect(rig.clock.seconds.last == 1)
    }

    @Test func anotherProtocolIsAFaultTriedEvery30Seconds() {
        let rig = Rig(greet: false)
        for _ in 0..<2 {
            rig.channel.answer("monitor_hello", #"{"type":"error","code":"bad-request","message":"m"}"#)
            rig.clock.fireLast()
        }
        rig.channel.answer("monitor_hello", hello.replacingOccurrencesOfProtocol())
        #expect(rig.clock.seconds == [30, 30, 30])
        rig.clock.fireLast()
        rig.channel.answer("monitor_hello", hello)
        #expect(rig.clock.seconds == [30, 30, 30])
    }

    @Test func replacedEndsIt() {
        for way in 0..<3 {
            let rig = Rig(greet: way != 0)
            let results = Results()
            if way == 0 { rig.channel.answer("monitor_hello", replacedError) }
            if way == 1 { rig.channel.push(replacedError) }
            if way == 2 {
                rig.check(results)
                rig.channel.answer("monitor_check", replacedError)
                #expect(results.all == [.unknown])
            }
            rig.channel.onClosed()
            #expect(rig.channel.cancelled)
            #expect(rig.clock.seconds.isEmpty)
            #expect(rig.count == 1)
        }
    }

    @Test func stateIsSentWhenKnownAndWhenItChanges() {
        let rig = Rig()
        rig.link.eventsMissed(2)
        #expect(rig.channel.sent("monitor_state").isEmpty)
        rig.link.setState(.on)
        rig.link.setState(.on)
        rig.link.eventsMissed(1)
        rig.link.eventsMissed(1)
        // One report is on its way at a time.
        #expect(rig.channel.sent("monitor_state") == [#"{"gaps":2,"op":"monitor_state","state":"on"}"#])
        rig.channel.answer("monitor_state", ok)
        #expect(rig.channel.sent("monitor_state").last == #"{"gaps":4,"op":"monitor_state","state":"on"}"#)
        #expect(rig.channel.sent("monitor_state").count == 2)
    }

    @Test func changedPathsBeforeTheHelloAreSentAfterItOnce() {
        let rig = Rig(greet: false)
        rig.engine.fileChanged(path: "/a", file: other, kind: .closedAfterWrite)
        rig.engine.fileChanged(path: "/b", file: file, kind: .movedIn)
        rig.link.checkLater(path: "/a", file: file, program: true)
        rig.engine.fileChanged(path: "/a", file: file, kind: .closedAfterWrite)
        #expect(rig.channel.sent("monitor_changed").isEmpty)
        rig.channel.answer("monitor_hello", hello)
        #expect(
            rig.channel.sent("monitor_changed") == [
                "{\(fields),\"op\":\"monitor_changed\",\"path\":\"/a\",\"program\":true,\"size\":10}",
                #"{"op":"monitor_changed","path":"/b"}"#,
            ])
        #expect(rig.channel.sent.first?.contains("monitor_hello") == true)
        rig.link.setState(.on)
        #expect(rig.channel.sent("monitor_state") == [#"{"gaps":0,"op":"monitor_state","state":"on"}"#])
    }

    @Test func thePathOverTheThousandthIsAGap() {
        let rig = Rig(greet: false)
        for index in 0..<1_001 { rig.link.checkLater(path: "/\(index)", file: nil, program: false) }
        rig.link.checkLater(path: "/0", file: nil, program: false)
        rig.link.setState(.on)
        rig.channel.answer("monitor_hello", hello)
        #expect(rig.channel.sent("monitor_changed").count == 1_000)
        #expect(rig.channel.sent("monitor_changed").last == #"{"op":"monitor_changed","path":"/999"}"#)
        #expect(rig.channel.sent("monitor_state") == [#"{"gaps":1,"op":"monitor_state","state":"on"}"#])
    }

    @Test func aLostConnectionKeepsWhatWasNotAnswered() {
        let rig = Rig()
        rig.link.setState(.on)
        rig.link.checkLater(path: "/done", file: nil, program: false)
        rig.channel.answer("monitor_changed", ok)
        rig.link.checkLater(path: "/sent", file: nil, program: false)
        rig.channel.answer("monitor_changed", nil, at: 1)
        rig.channel.onClosed()
        rig.link.checkLater(path: "/after", file: nil, program: false)
        rig.clock.fireLast()
        #expect(rig.channel.sent("monitor_changed").isEmpty)
        rig.channel.answer("monitor_hello", hello)
        #expect(
            rig.channel.sent("monitor_changed") == [
                #"{"op":"monitor_changed","path":"/sent"}"#, #"{"op":"monitor_changed","path":"/after"}"#,
            ])
        #expect(rig.channel.sent("monitor_state") == [#"{"gaps":0,"op":"monitor_state","state":"on"}"#])
    }

    @Test(arguments: ["monitor_changed", "monitor_state"])
    func anEmptyReplyEndsTheConnectionAlsoWithoutANotice(op: String) {
        let rig = Rig()
        rig.link.setState(.on)
        rig.link.checkLater(path: "/a", file: nil, program: false)
        rig.channel.answer(op, nil)
        #expect(rig.channel.cancelled)
        rig.clock.fireLast()
        rig.channel.answer("monitor_hello", hello)
        #expect(rig.channel.sent("monitor_changed").count == 1)
        #expect(rig.channel.sent("monitor_state").count == 1)
    }

    @Test func aFullQueueIsAGapAndDropsNoWaitingCheck() {
        let rig = Rig()
        rig.link.setState(.on)
        for index in 0..<HelperLink.maxPosts {
            rig.link.checkLater(path: "/\(index)", file: nil, program: false)
        }
        rig.link.checkLater(path: "/over", file: nil, program: false)
        #expect(rig.channel.sent("monitor_changed").count == HelperLink.maxPosts)
        #expect(HelperLink.maxPosts + HelperLink.maxWaiting < HelperLink.maxQueued)
        let results = Results()
        rig.check(results)
        #expect(results.all.isEmpty)
        #expect(rig.channel.sent("monitor_check").count == 1)
        rig.channel.answer("monitor_state", ok)
        #expect(rig.channel.sent("monitor_state").last == #"{"gaps":1,"op":"monitor_state","state":"on"}"#)
        rig.channel.answer("monitor_changed", ok)
        rig.link.checkLater(path: "/room", file: nil, program: false)
        #expect(rig.channel.sent("monitor_changed").last == #"{"op":"monitor_changed","path":"/room"}"#)
    }

    // Every program let through without a verdict is checked later or counted exactly once.
    // The monitor's side of it; `gaps` is what it counts itself.
    //
    // | way it went through            | sent as changed | gaps |
    // | no room in the waiting checks  | yes             | 0    |
    // | no room, and no room to post   | no              | 1    |
    // | no time to ask                 | yes             | 0    |
    // | path cannot be sent            | no              | 1    |
    @Test(arguments: [(0, 1, 0), (1, 0, 1), (2, 1, 0), (3, 0, 1)])
    func aProgramLetThroughIsSentOrCountedOnce(way: Int, sent: Int, gaps: Int) {
        let rig = Rig()
        rig.link.setState(.on)
        if way < 2 {
            let results = Results()
            for _ in 0..<256 { rig.check(results) }
        }
        if way == 1 {
            for index in 0..<HelperLink.maxPosts { rig.link.checkLater(path: "/\(index)", file: nil, program: false) }
        }
        let path = way == 3 ? "/" + String(repeating: "a", count: 1024) : "/p"
        rig.engine.programStart(
            facts: ProgramFacts(file: file), path: path, scriptPath: nil,
            deadlineNanoseconds: way == 2 ? 0 : 10_000_000_000, answer: { _ in })
        #expect(rig.channel.sent("monitor_changed").filter { $0.contains("\"path\":\"\(path)\"") }.count == sent)
        rig.channel.answer("monitor_state", ok)
        let last = rig.channel.sent("monitor_state").last ?? ""
        #expect(last.contains("\"gaps\":\(gaps),"))
    }

    @Test func aRefusalSaysWhichRuleRefused() {
        let cdhash = String(repeating: "a", count: 40)
        for (rule, facts) in [
            (#""by":"team","ctime_nsec""#, ProgramFacts(file: file, teamID: "BADTEAM", signatureValid: true)),
            (#""by":"cdhash","ctime_nsec""#, ProgramFacts(file: file, cdhash: cdhash, signatureValid: true)),
        ] {
            let rig = Rig()
            rig.engine.replaceAll(
                rulesVersion: 7, teams: ["BADTEAM": "T"], cdhashes: [cdhash: "H"], held: [], kept: [])
            rig.start(facts)
            let value = rule.contains("team") ? "BADTEAM" : cdhash
            #expect(
                rig.channel.sent("monitor_stopped") == [
                    "{\(rule):0,\"ctime_sec\":5,\"dev\":1,\"ino\":2,\"op\":\"monitor_stopped\",\"path\":\"/p\",\"size\":10,\"value\":\"\(value)\",\"what\":\"start\"}"
                ])
        }
        let rig = Rig()
        rig.channel.push(holdMessage)
        _ = rig.engine.openHeld(file: file, path: "/h", openerIsPreen: false)
        #expect(
            rig.channel.sent("monitor_stopped") == [
                "{\"by\":\"file\",\(fields),\"op\":\"monitor_stopped\",\"path\":\"/h\",\"size\":10,\"what\":\"open\"}"
            ])
    }

    @Test func malwareAfterTheTimerIsToldOnceAsStarted() {
        let rig = Rig()
        rig.start(ProgramFacts(file: file))
        rig.clock.fireLast()
        #expect(rig.channel.sent("monitor_changed").map { $0.contains(#""program":true"#) } == [true])
        #expect(rig.channel.sent("monitor_started").isEmpty)
        rig.channel.answer("monitor_check", malware)
        rig.channel.push(holdMessage)
        rig.channel.push(part(0, last: true, held: heldEntry))
        #expect(
            rig.channel.sent("monitor_started")
                == ["{\(fields),\"op\":\"monitor_started\",\"path\":\"/p\",\"size\":10}"])
    }

    @Test func aProgramLetThroughByAFullQueueOrNoTimeIsToldWhenHeld() {
        for way in 0..<3 {
            let rig = Rig()
            if way == 0 {
                let results = Results()
                for _ in 0..<256 { rig.check(results) }
            }
            rig.start(ProgramFacts(file: file), deadline: way == 1 ? 0 : 1_000_000)
            if way == 2 { rig.channel.answer("monitor_check", nil) }
            #expect(rig.channel.sent("monitor_started").isEmpty)
            rig.channel.push(way == 1 ? part(0, last: true, held: heldEntry) : holdMessage)
            rig.channel.push(holdMessage)
            // With a lost reply the answer comes from the timer.
            if way == 2 { rig.clock.fireLast() }
            #expect(rig.channel.sent("monitor_started").count == 1)
        }
    }

    @Test func aCleanAnswerOrAnUnheldFileIsNotToldAsStarted() {
        let rig = Rig()
        rig.start(ProgramFacts(file: file))
        rig.clock.fireLast()
        rig.channel.answer("monitor_check", #"{"type":"monitor_verdict","verdict":"clean","rules":"0000000000000007"}"#)
        rig.channel.push(holdMessage)
        #expect(rig.channel.sent("monitor_started").isEmpty)
        let never = Rig()
        never.channel.push(holdMessage)
        #expect(never.channel.sent("monitor_started").isEmpty)
    }

    @Test func aFileThatRanIsToldOnceWhateverChangesInIt() {
        let rig = Rig()
        var newer = file
        newer.changeSeconds = 9
        rig.start(ProgramFacts(file: file))
        rig.clock.fireLast()
        rig.start(ProgramFacts(file: newer))
        rig.clock.fireLast()
        rig.channel.answer("monitor_check", malware, at: 1)
        #expect(rig.channel.sent("monitor_started").map { $0.contains(#""ctime_sec":9"#) } == [true])
        rig.channel.answer("monitor_check", malware)
        #expect(rig.channel.sent("monitor_started").count == 1)
    }

    // The change time moves with a new mode or attribute, which the program can do to itself.
    @Test func aHoldOfANewVersionOfAFileThatRanIsToldAsStarted() {
        let rig = Rig()
        rig.start(ProgramFacts(file: file))
        rig.clock.fireLast()
        rig.channel.push(holdMessage.replacingOccurrences(of: #""ctime_sec":5"#, with: #""ctime_sec":9"#))
        #expect(rig.channel.sent("monitor_started").count == 1)
    }

    @Test func anotherFileAtThePathHasNoMark() {
        let rig = Rig()
        rig.start(ProgramFacts(file: file))
        rig.clock.fireLast()
        rig.channel.push(holdMessage.replacingOccurrences(of: #""ino":2"#, with: #""ino":3"#))
        #expect(rig.channel.sent("monitor_started").isEmpty)
    }

    // A clean answer for a newer version says nothing of the one that ran unchecked.
    @Test func onlyACleanAnswerForWhatRanClearsIt() {
        let rig = Rig()
        var newer = file
        newer.changeSeconds = 9
        rig.start(ProgramFacts(file: file))
        rig.clock.fireLast()
        rig.start(ProgramFacts(file: newer))
        rig.clock.fireLast()
        rig.channel.answer(
            "monitor_check", #"{"type":"monitor_verdict","verdict":"clean","rules":"0000000000000007"}"#, at: 1)
        rig.channel.answer("monitor_check", malware)
        #expect(rig.channel.sent("monitor_started").count == 1)
    }

    @Test func aStartedProgramFoundBeforeTheHelloIsToldAfterIt() {
        let rig = Rig(greet: false)
        rig.start(ProgramFacts(file: file), deadline: 0)
        rig.channel.push(holdMessage)
        #expect(rig.channel.sent("monitor_started").isEmpty)
        rig.channel.answer("monitor_hello", hello)
        #expect(rig.channel.sent("monitor_started").count == 1)
    }

    @Test func aNameThatHoldsTheReplacementCharacterIsSent() {
        let rig = Rig()
        rig.check(Results(), path: "/a\u{FFFD}b")
        #expect(rig.channel.sent("monitor_check").count == 1)
        rig.check(Results(), path: "")
        #expect(rig.channel.sent("monitor_check").count == 1)
    }

    @Test func aPathThatCannotBeSentIsUnknownAndCountedOnce() {
        let rig = Rig()
        rig.link.setState(.on)
        let long = "/" + String(repeating: "a", count: 1024)
        let answers = OSAllocatedUnfairLock(initialState: [Bool]())
        rig.engine.programStart(
            facts: ProgramFacts(file: file), path: long, scriptPath: nil, deadlineNanoseconds: 1_000_000
        ) { allow in answers.withLock { $0.append(allow) } }
        #expect(answers.withLock { $0 } == [true])
        #expect(rig.channel.sent("monitor_check").isEmpty)
        #expect(rig.channel.sent("monitor_changed").isEmpty)
        rig.channel.answer("monitor_state", ok)
        #expect(rig.channel.sent("monitor_state").last == #"{"gaps":1,"op":"monitor_state","state":"on"}"#)
    }

    @Test func concurrentChecksAndCloses() async {
        let rig = Rig()
        let results = Results()
        await withTaskGroup(of: Void.self) { group in
            for index in 0..<400 {
                group.addTask {
                    rig.check(results)
                    if index % 50 == 0 {
                        rig.channel.onClosed()
                        rig.clock.fireLast()
                        rig.channels.withLock { $0.last! }.log.withLock { $0.sent.first?.reply }?([UInt8](hello.utf8))
                    }
                    rig.link.eventsMissed(1)
                }
            }
        }
        rig.channel.onClosed()
        #expect(results.all.count == 400)
    }
}

extension String {
    fileprivate func replacingOccurrencesOfProtocol() -> String {
        split(separator: ",").map { $0 == #""protocol":1"# ? #""protocol":2"# : String($0) }.joined(separator: ",")
    }
}

@Suite struct HelperLinkBrokenTests {
    @Test(arguments: [[], [UInt8]("{".utf8), [UInt8](part(1, last: true).utf8)])
    func aPushThatCannotBeUsedEndsTheConnectionAndCounts(_ push: [UInt8]) {
        let rig = Rig()
        let first = rig.channel
        rig.link.setState(.on)
        first.onMessage(push)
        #expect(first.cancelled)
        rig.clock.fireLast()
        #expect(rig.count == 2)
        rig.channel.answer("monitor_hello", hello)
        #expect(rig.channel.sent("monitor_state") == [#"{"gaps":1,"op":"monitor_state","state":"on"}"#])
    }

    @Test func aReportTheHelperRefusesIsCounted() {
        let rig = Rig()
        rig.link.setState(.on)
        rig.link.checkLater(path: "/x", file: nil, program: false)
        rig.channel.answer("monitor_changed", #"{"type":"error","code":"bad-request","message":"m"}"#)
        rig.channel.answer("monitor_state", ok)
        #expect(rig.channel.sent("monitor_state").last == #"{"gaps":1,"op":"monitor_state","state":"on"}"#)
    }
}
