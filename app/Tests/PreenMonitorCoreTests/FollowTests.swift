import Foundation
import Testing
import os

@testable import PreenMonitorCore

private final class Clock: MonitorClock {
    let at = OSAllocatedUnfairLock(initialState: UInt64(1_000_000_000_000))
    let timers = OSAllocatedUnfairLock(initialState: [@Sendable () -> Void]())
    func now() -> UInt64 { at.withLock { $0 } }
    func after(_ nanoseconds: UInt64, _ body: @escaping @Sendable () -> Void) { timers.withLock { $0.append(body) } }
    func pass(seconds: Double) { at.withLock { $0 += UInt64(seconds * 1e9) } }
    func fire() {
        let due = timers.withLock { t in
            defer { t = [] }
            return t
        }
        for body in due { body() }
    }
}

/// What the helper got, with the answer still to give.
private final class Wire: Sendable {
    typealias Done = @Sendable (Bool) -> Void
    let sent = OSAllocatedUnfairLock(initialState: [(text: String, done: Done)]())
    var send: @Sendable ([UInt8], @escaping Done) -> Void {
        { bytes, done in self.sent.withLock { $0.append((String(decoding: bytes, as: UTF8.self), done)) } }
    }
    var count: Int { sent.withLock { $0.count } }
    func object(_ i: Int) -> [String: Any] {
        let text = sent.withLock { $0[i].text }
        return (try? JSONSerialization.jsonObject(with: Data(text.utf8))) as? [String: Any] ?? [:]
    }
    func events(_ i: Int) -> [[String: Any]] { object(i)["events"] as? [[String: Any]] ?? [] }
    var pids: [Int] { (0..<count).flatMap { events($0).compactMap { $0["pid"] as? Int } } }
    func ok(_ i: Int, _ value: Bool = true) { sent.withLock { $0[i].done }(value) }
}

private func key(_ pid: Int32, _ version: UInt32 = 1) -> ProcKey { ProcKey(pid: pid, version: version) }

private func exec(_ new: ProcKey, parent: ProcKey?, old: ProcKey? = nil, path: String = "/bin/zsh") -> FollowExec {
    FollowExec(
        old: old, key: new, parent: parent, ppid: parent?.pid ?? 1, uid: 501, start: 5, time: 5, path: path, folder: nil,
        args: ["zsh"], argsCut: false)
}

private func part(_ roots: [ProcKey], revision: UInt64 = 1, part: Int = 0, last: Bool = true) -> FollowPart {
    FollowPart(revision: revision, part: part, last: last, procs: roots)
}

private func ready(_ roots: [ProcKey] = [key(100)]) -> (Follower, Clock, Wire) {
    let clock = Clock()
    let follower = Follower(clock: clock)
    let wire = Wire()
    follower.connected(send: wire.send)
    if !roots.isEmpty { follower.follow(part(roots)) }
    return (follower, clock, wire)
}

private func lines(_ name: String, from file: String = #filePath) throws -> [String] {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    while dir.path != "/" && !FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/helper/testdata").path) {
        dir.deleteLastPathComponent()
    }
    return try String(contentsOf: dir.appendingPathComponent("core/helper/testdata/\(name)"), encoding: .utf8)
        .split(separator: "\n").map(String.init)
}

private func dictionary(_ text: String) -> NSDictionary {
    var o = (try? JSONSerialization.jsonObject(with: Data(text.utf8))) as? [String: Any] ?? [:]
    o["id"] = nil
    return o as NSDictionary
}

@Suite struct FollowMessagesTests {
    @Test func theRecordedLinesOfTheHelperAreTaken() throws {
        let got = try lines("follow_from_helper.jsonl").map { HelperMessage.decode([UInt8]($0.utf8)) }
        #expect(got.count == 5 && !got.contains(nil))
        #expect(got[0] == .follow(part([])))
        #expect(got[2] == .follow(part([key(100)], revision: 2)))
    }

    @Test func aFollowThatIsNotFullyRightIsNotTaken() {
        for bad in [
            #"{"type":"follow","revision":1,"part":0,"last":true}"#,
            #"{"type":"follow","revision":1,"part":-1,"last":true,"procs":[]}"#,
            #"{"type":"follow","revision":1,"part":0,"last":true,"procs":[{"pid":1,"version":1}]}"#,
            #"{"type":"follow","revision":1,"part":0,"last":true,"procs":[{"pid":5}]}"#,
        ] { #expect(HelperMessage.decode([UInt8](bad.utf8)) == nil, "\(bad)") }
    }

    @Test func theRecordedLinesOfTheMonitorAreWhatIsSent() throws {
        let recorded = try lines("follow_from_monitor.jsonl")
        #expect(recorded.count == 3)
        #expect(dictionary(String(decoding: MonitorRequest.followReady.encoded(), as: UTF8.self)) == dictionary(recorded[0]))
        let all = (dictionary(recorded[1])["events"] as? [[String: Any]]) ?? []
        let uid = (all.first?["uid"] as? Int).map { UInt32($0) }
        let start = FollowExec(
            old: nil, key: key(101, 2), parent: key(100), ppid: 100, uid: uid, start: 2000, time: 2000, path: "/bin/zsh",
            folder: "/Users/u/project", args: ["zsh", "-c", "make"], argsCut: false)
        var built: [FollowEvent] = [.exec(start)]
        for e in all.dropFirst() {
            let at = Int64(e["time"] as? Int ?? 0)
            let who = key(Int32(e["pid"] as? Int ?? 0), UInt32(e["version"] as? Int ?? 0))
            if e["kind"] as? String == "exit" {
                built.append(.exit(who, time: at, code: Int32(e["code"] as? Int ?? 0)))
            } else {
                built.append(
                    .file(
                        who, time: at, op: FollowOp(rawValue: e["op"] as? String ?? "") ?? .create,
                        path: e["path"] as? String ?? "", to: e["to"] as? String, count: e["count"] as? Int ?? 0))
            }
        }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes]
        for (i, seq, dropped) in [(1, 1, 0), (2, 2, 4)] {
            let events = i == 1 ? try built.map { [UInt8](try encoder.encode($0)) } : []
            let message = Follower.message(seq: UInt64(seq), dropped: UInt64(dropped), events: events)
            #expect(dictionary(String(decoding: message, as: UTF8.self)) == dictionary(recorded[i]))
        }
    }
}

@Suite struct FollowTreeTests {
    @Test func childrenJoinByTheParentsTokenAndAnyOtherProcessDoesNot() {
        var tree = FollowTree()
        tree.replace(roots: [key(100)])
        let r1 = tree.join(key(101), parent: key(100))
        #expect(r1)
        let r2 = tree.join(key(102), parent: key(101))
        #expect(r2)
        let r3 = tree.join(key(200), parent: key(199))
        #expect(!r3)
        // The same number with another version is another process.
        let r4 = tree.join(key(201), parent: key(100, 2))
        #expect(!r4)
    }

    @Test func aStartGivesTheSameProcessItsNewVersion() {
        var tree = FollowTree()
        tree.replace(roots: [key(100)])
        let r5 = tree.started(old: key(100), key: key(100, 2), parent: nil)
        #expect(r5)
        #expect(tree.contains(key(100, 2)) && !tree.contains(key(100)))
        let r6 = tree.join(key(101), parent: key(100, 2))
        #expect(r6)
    }

    @Test func anEndTakesOutAfterItsChildrenWereSeen() {
        var tree = FollowTree()
        tree.replace(roots: [key(100)])
        _ = tree.join(key(101), parent: key(100))
        let r7 = tree.exited(key(100))
        #expect(r7)
        #expect(!tree.contains(key(100)) && tree.contains(key(101)))
        let r8 = tree.join(key(102), parent: key(100))
        #expect(!r8)
        // A list that names another root keeps the children of the one that ended.
        tree.replace(roots: [key(300)])
        #expect(tree.contains(key(101)))
    }

    @Test func aNewListReplacesTheWholeAndAnEmptyOneEndsEverything() {
        var tree = FollowTree()
        tree.replace(roots: [key(100)])
        _ = tree.join(key(101), parent: key(100))
        tree.replace(roots: [key(200)])
        #expect(!tree.contains(key(100)) && !tree.contains(key(101)) && tree.contains(key(200)))
        tree.replace(roots: [])
        #expect(tree.isEmpty)
    }

    @Test func theTreeHoldsAtMost65536Processes() {
        var tree = FollowTree()
        tree.replace(roots: [key(2)])
        for i in 3..<(3 + FollowTree.maxProcesses) { _ = tree.join(key(Int32(i)), parent: key(2)) }
        #expect(tree.count == FollowTree.maxProcesses && tree.refused == 1)
    }

    @Test func thePartsOfOneListAreTakenTogether() {
        let (follower, clock, wire) = ready([])
        follower.follow(part([key(100)], last: false))
        #expect(follower.wants == .processes)
        follower.follow(part([key(200)], part: 1))
        #expect(follower.wants == .files)
        follower.started(exec(key(101), parent: key(100)))
        follower.started(exec(key(201), parent: key(200)))
        clock.fire()
        #expect(wire.pids == [101, 201])
    }
}

@Suite struct FollowerTests {
    @Test func onlyWhatAProcessOfTheTreeDoesIsSent() {
        let (follower, clock, wire) = ready()
        follower.started(exec(key(101), parent: key(100)))
        follower.started(exec(key(901), parent: key(900)))
        follower.file(key(902), parent: key(900), time: 9, op: .create, path: "/tmp/a")
        follower.exited(key(901), time: 9, code: 0)
        follower.file(key(101), parent: key(100), time: 9, op: .create, path: "/tmp/b")
        clock.fire()
        #expect(wire.pids == [101, 101])
    }

    @Test func aNewRootTakesItsChildrenOutOfTheRingInOrder() {
        let (follower, clock, wire) = ready([])
        follower.started(exec(key(101), parent: key(100)))
        follower.started(exec(key(901), parent: key(900)))
        follower.started(exec(key(102), parent: key(101)))
        follower.exited(key(102), time: 7, code: 1)
        follower.follow(part([key(100)]))
        clock.fire()
        #expect(wire.pids == [101, 102, 102])
        #expect(wire.events(0).map { $0["kind"] as? String } == ["exec", "exec", "exit"])
    }

    @Test func theRingKeepsTheLast10Seconds() {
        let (follower, clock, wire) = ready([])
        follower.started(exec(key(101), parent: key(100)))
        clock.pass(seconds: 9.9)
        follower.started(exec(key(102), parent: key(100)))
        clock.pass(seconds: 0.1)
        follower.follow(part([key(100)]))
        clock.fire()
        #expect(wire.pids == [102])
    }

    @Test func nothingStaysInMemoryAfterTheHelperWentAway() {
        let (follower, clock, _) = ready([])
        follower.started(exec(key(101), parent: key(100)))
        follower.disconnected()
        #expect(follower.kept == 1)
        clock.pass(seconds: 10)
        clock.fire()
        #expect(follower.kept == 0)
    }

    @Test func theRingHoldsAtMost20000Facts() {
        var ring = FollowRing()
        for i in 0..<(FollowRing.maxFacts + 5) { ring.add(.exit(key(Int32(i + 2)), time: 1, code: 0), now: 1) }
        #expect(ring.count == FollowRing.maxFacts)
    }

    @Test func eventsOfOnePathOfOneProgramInOneSecondAreOneWithACount() {
        let (follower, clock, wire) = ready()
        let second: Int64 = 1_000_000_000
        for time in [second, second + 5, 2 * second] {
            follower.file(key(100), parent: nil, time: time, op: .modify, path: "/tmp/a")
        }
        follower.file(key(100), parent: nil, time: second, op: .delete, path: "/tmp/a")
        follower.file(key(101), parent: key(100), time: second, op: .modify, path: "/tmp/a")
        clock.fire()
        #expect(wire.events(0).map { $0["count"] as? Int } == [2, 1, 1, 1])
    }

    @Test func over2000ASecondAndOver10000WaitingAreDroppedAndCounted() {
        var queue = FollowQueue()
        for i in 0..<2005 { queue.add(.exit(key(Int32(i + 2)), time: 1, code: 0), now: 0) }
        #expect(queue.count == 2000 && queue.dropped == 5)
        for second in 1...4 {
            for i in 0..<2000 { queue.add(.exit(key(Int32(i + 2)), time: 1, code: 0), now: UInt64(second) * 1_000_000_000) }
        }
        #expect(queue.count == FollowQueue.maxWaiting && queue.dropped == 5)
        queue.add(.exit(key(2), time: 1, code: 0), now: 9_000_000_000)
        #expect(queue.count == FollowQueue.maxWaiting && queue.dropped == 6)
    }

    @Test func aFullQueueReturnsAtOnceWithNobodyToTakeIt() {
        let (follower, clock, wire) = ready()
        let returned = DispatchSemaphore(value: 0)
        // On a thread of its own, so that a queue that blocks fails the test and does not hang it.
        Thread.detachNewThread {
            for i in 0..<30_000 {
                if i % 1000 == 0 { clock.pass(seconds: 1) }
                follower.file(key(100), parent: nil, time: 1, op: .create, path: "/tmp/\(i)")
            }
            returned.signal()
        }
        guard returned.wait(timeout: .now() + 20) == .success else {
            Issue.record("the queue did not return")
            return
        }
        clock.fire()
        #expect(wire.count == 1 && wire.events(0).count == 500)
    }

    @Test func aBatchHoldsAtMost500EventsAndFitsOneMessage() {
        var queue = FollowQueue()
        let long = "/" + String(repeating: "a", count: 1000)
        for i in 0..<600 { queue.add(.exit(key(Int32(i + 2)), time: 1, code: 0), now: 0) }
        #expect(queue.batch().count == 500)
        #expect(queue.batch().count == 100)
        for i in 0..<200 { queue.add(.file(key(Int32(i + 2)), time: 1, op: .create, path: long, to: nil, count: 1), now: 1_000_000_000) }
        let batch = queue.batch()
        #expect(batch.count < 200 && Follower.message(seq: 1, dropped: 0, events: batch).count <= monitorMaxMessage)
    }

    @Test func theNextBatchGoesOnlyAfterTheOkAndTheNumbersRiseFrom1() {
        let (follower, clock, wire) = ready()
        follower.file(key(100), parent: nil, time: 1, op: .create, path: "/tmp/a")
        clock.fire()
        follower.file(key(100), parent: nil, time: 1, op: .create, path: "/tmp/b")
        clock.fire()
        #expect(wire.count == 1 && wire.object(0)["seq"] as? Int == 1)
        wire.ok(0)
        clock.fire()
        #expect(wire.count == 2 && wire.object(1)["seq"] as? Int == 2)
        // A new connection counts from 1 again.
        follower.disconnected()
        follower.connected(send: wire.send)
        follower.follow(part([key(100)]))
        follower.file(key(100), parent: nil, time: 1, op: .create, path: "/tmp/c")
        clock.fire()
        #expect(wire.object(2)["seq"] as? Int == 1)
    }

    @Test func aPathTheHelperWouldRefuseIsDroppedAndCounted() {
        let (follower, clock, wire) = ready()
        for path in [nil, "relative", "/a/../b", "/a//b", "/a/", "/" + String(repeating: "a", count: 1024)] {
            follower.file(key(100), parent: nil, time: 1, op: .create, path: path)
        }
        clock.fire()
        #expect(wire.object(0)["dropped"] as? Int == 6 && wire.events(0).isEmpty)
    }

    @Test func nothingIsFollowedOrKeptWithoutAHelperThatCan() {
        let follower = Follower(clock: Clock())
        follower.started(exec(key(101), parent: key(100)))
        follower.follow(part([key(100)]))
        #expect(follower.wants == .nothing)
        #expect(follower.kept == 0)
    }

    @Test func theEventsWantedFollowWhatIsFollowed() {
        let (follower, _, _) = ready([])
        #expect(follower.wants == .processes)
        follower.follow(part([key(100)]))
        #expect(follower.wants == .files)
        follower.follow(part([], revision: 2))
        #expect(follower.wants == .processes)
        follower.disconnected()
        #expect(follower.wants == .nothing)
    }

    @Test func argumentsAreAtMost64And4KBAndAreReadAsUTF8() {
        let many = followArguments(count: 100) { _ in [UInt8]("a".utf8) }
        #expect(many.args.count == 64 && many.cut)
        let long = followArguments(count: 3) { _ in [UInt8](repeating: UInt8(ascii: "b"), count: 3000) }
        #expect(long.args.map(\.utf8.count) == [3000, 1096] && long.cut)
        let bad = followArguments(count: 1) { _ in [0x61, 0xff, 0x62] }
        #expect(bad.args == ["a\u{fffd}b"] && !bad.cut)
        let wide = followArguments(count: 1) { _ in [UInt8](String(repeating: "é", count: 3000).utf8) }
        #expect(wide.args[0].utf8.count == 4096 && !wide.args[0].contains("\u{fffd}"))
    }

    @Test func theCodeOfAProgramComesFromItsStatus() {
        #expect(followExitCode(status: 0) == 0)
        #expect(followExitCode(status: 1 << 8) == 1)
        #expect(followExitCode(status: 9) == 137)
    }
}

private final class Channel: HelperChannel {
    let sent = OSAllocatedUnfairLock(initialState: [(text: String, reply: @Sendable ([UInt8]?) -> Void)]())
    let onMessage: @Sendable ([UInt8]) -> Void
    init(_ onMessage: @escaping @Sendable ([UInt8]) -> Void) { self.onMessage = onMessage }
    func send(_ message: [UInt8], reply: @escaping @Sendable ([UInt8]?) -> Void) {
        sent.withLock { $0.append((String(decoding: message, as: UTF8.self), reply)) }
    }
    func cancel() {}
    var texts: [String] { sent.withLock { $0.map(\.text) } }
    func answer(_ part: String, _ text: String) {
        sent.withLock { $0.last { $0.text.contains(part) }?.reply }?([UInt8](text.utf8))
    }
}

@Suite struct FollowLinkTests {
    private func link(_ answer: String) -> (HelperLink, Channel, Follower, Clock) {
        let clock = Clock()
        let follower = Follower(clock: clock)
        let made = OSAllocatedUnfairLock(initialState: [Channel]())
        let link = HelperLink(build: "1", clock: clock, follower: follower) { onMessage, _ in
            let channel = Channel(onMessage)
            made.withLock { $0.append(channel) }
            return channel
        }
        follower.clientHears(true)
        link.start(engine: MonitorEngine(decision: ExecDecision(ownTeamID: "", ownIdentifiers: []), checker: link, clock: clock))
        let channel = made.withLock { $0[0] }
        channel.answer(
            "monitor_hello",
            #"{"type":"monitor_hello","protocol":1,"build":"9","team":"ABCDE12345","identifiers":["own"]}"#)
        channel.answer("follow_ready", answer)
        return (link, channel, follower, clock)
    }

    @Test func followReadyGoesAfterTheHelloAndThePushedListIsTaken() {
        let (link, channel, follower, clock) = link(#"{"type":"ok"}"#)
        #expect(channel.texts.contains(#"{"op":"follow_ready"}"#))
        channel.onMessage([UInt8](#"{"type":"follow","revision":1,"part":0,"last":true,"procs":[{"pid":100,"version":1}]}"#.utf8))
        follower.started(exec(key(101), parent: key(100)))
        clock.fire()
        #expect(channel.texts.last?.contains(#""op":"agent_events","seq":1"#) == true)
        _ = link
    }

    @Test func anOlderHelperThatDoesNotKnowFollowReadyHasNothingFollowed() {
        let (link, channel, follower, clock) = link(#"{"type":"error","code":"bad-request","message":"m"}"#)
        follower.started(exec(key(101), parent: key(100)))
        clock.fire()
        #expect(follower.wants == .nothing && !channel.texts.contains { $0.contains("agent_events") })
        _ = link
    }
}

@Suite struct FollowRuleTests {
    @Test func followReadyGoesOnlyWhileTheClientHearsAndIsTakenBack() {
        let clock = Clock()
        let follower = Follower(clock: clock)
        let made = OSAllocatedUnfairLock(initialState: [Channel]())
        let link = HelperLink(build: "1", clock: clock, follower: follower) { onMessage, _ in
            let channel = Channel(onMessage)
            made.withLock { $0.append(channel) }
            return channel
        }
        link.start(engine: MonitorEngine(decision: ExecDecision(ownTeamID: "", ownIdentifiers: []), checker: link, clock: clock))
        let channel = made.withLock { $0[0] }
        channel.answer(
            "monitor_hello",
            #"{"type":"monitor_hello","protocol":1,"build":"9","team":"ABCDE12345","identifiers":["own"]}"#)
        var said: [String] { channel.texts.filter { $0.contains("follow_ready") } }
        #expect(said == [])
        follower.clientHears(true)
        #expect(said == [#"{"op":"follow_ready"}"#])
        channel.answer("follow_ready", #"{"type":"ok"}"#)
        follower.clientHears(false)
        #expect(said.last == #"{"on":false,"op":"follow_ready"}"#)
        #expect(follower.wants == .nothing)
        channel.answer("follow_ready", #"{"type":"ok"}"#)
        follower.clientHears(true)
        #expect(said.count == 3 && said.last == #"{"op":"follow_ready"}"#)
        #expect(follower.wants == .processes)
    }

    @Test func whatStartsUnderAForkedProcessNamesTheNearestOneThatWasTold() {
        let (follower, clock, wire) = ready()
        follower.forked(key(110), parent: key(100))
        follower.forked(key(111), parent: key(110))
        follower.started(exec(key(111, 2), parent: key(110), old: key(111)))
        follower.file(key(110), parent: key(100), time: 9, op: .create, path: "/tmp/a")
        follower.exited(key(111, 2), time: 9, code: 0)
        follower.exited(key(110), time: 9, code: 0)
        clock.fire()
        let events = wire.events(0)
        #expect(events.map { $0["kind"] as? String } == ["exec", "file", "exit"])
        #expect(events[0]["ppid"] as? Int == 100 && events[0]["pversion"] as? Int == 1)
        #expect(events[1]["pid"] as? Int == 100 && events[2]["pid"] as? Int == 111)
    }

    @Test func forksAreKeptUntilTheRootIsNamed() {
        let (follower, clock, wire) = ready([])
        follower.forked(key(110), parent: key(100))
        follower.started(exec(key(111, 2), parent: key(110), old: key(111)))
        follower.follow(part([key(100)]))
        clock.fire()
        #expect(wire.events(0).map { $0["ppid"] as? Int } == [100])
    }

    @Test func aListedChildIsFollowedWithItsChildrenAndItsStartIsStillTold() {
        let (follower, clock, wire) = ready([])
        follower.started(exec(key(101), parent: key(100)))
        follower.follow(part([key(100), key(101)]))
        follower.forked(key(102), parent: key(101))
        follower.started(exec(key(102, 2), parent: key(101), old: key(102)))
        clock.fire()
        #expect(wire.pids == [101, 102])
    }

    @Test func aListThatNamesAnOldVersionOfARootMeansTheProcessAsItIsNow() {
        let (follower, clock, wire) = ready()
        follower.started(exec(key(100, 2), parent: key(50), old: key(100)))
        follower.started(exec(key(100, 3), parent: key(50), old: key(100, 2)))
        follower.follow(part([key(100), key(200)], revision: 2))
        follower.started(exec(key(101), parent: key(100, 3)))
        clock.fire()
        #expect(wire.pids.last == 101)
    }

    @Test func aStartCarriesTheEffectiveUserOfTheProgram() {
        let (follower, clock, wire) = ready()
        var other = exec(key(101), parent: key(100))
        other.uid = 502
        follower.started(other)
        clock.fire()
        #expect(wire.events(0).first?["uid"] as? Int == 502)
    }

    @Test func aFileEventIsNotJoinedOverAnotherOperationOnThePath() {
        let (follower, clock, wire) = ready()
        for op in [FollowOp.create, .delete, .create, .create] {
            follower.file(key(100), parent: nil, time: 1, op: op, path: "/tmp/a")
        }
        follower.file(key(100), parent: nil, time: 1, op: .moved, path: "/tmp/b", to: "/tmp/a")
        follower.file(key(100), parent: nil, time: 1, op: .create, path: "/tmp/a")
        clock.fire()
        #expect(wire.events(0).map { $0["op"] as? String } == ["create", "delete", "create", "rename", "create"])
        #expect(wire.events(0).map { $0["count"] as? Int } == [1, 1, 2, 1, 1])
    }

    @Test func theRingHoldsAtMost16MBOfArguments() {
        var ring = FollowRing()
        var big = exec(key(101), parent: key(100))
        big.args = [String(repeating: "a", count: 4096)]
        for _ in 0..<5000 { ring.add(.exec(big), now: 1) }
        #expect(ring.argsBytes == FollowRing.maxArgsBytes && ring.count == 4096)
        _ = ring.take { _ in true }
        #expect(ring.argsBytes == 0)
    }

    @Test func oldFactsGoByTheClockWithOneTimerAndNoneForAnEmptyRing() {
        let (follower, clock, _) = ready([])
        #expect(clock.timers.withLock { $0.count } == 0)
        follower.started(exec(key(101), parent: key(100)))
        follower.started(exec(key(102), parent: key(100)))
        #expect(clock.timers.withLock { $0.count } == 1)
        clock.pass(seconds: 10)
        clock.fire()
        #expect(follower.kept == 0 && clock.timers.withLock { $0.count } == 0)
    }
}

@Suite struct FollowUnfitTests {
    @Test(arguments: [("", nil), ("/bin/zsh", "/" + String(repeating: "a", count: 1024))] as [(String, String?)])
    func aStartFromTheRingThatTheHelperWouldRefuseDoesNotSpoilTheBatch(_ path: String, _ folder: String?) {
        let (follower, clock, wire) = ready([])
        var odd = exec(key(101), parent: key(100), path: path)
        odd.folder = folder
        follower.started(odd)
        follower.follow(part([key(100)]))
        clock.fire()
        #expect(!wire.sent.withLock { $0[0].text }.contains("aaaaaaaa"))
        if path.isEmpty {
            #expect(wire.pids.isEmpty && wire.object(0)["dropped"] as? Int == 1)
        } else {
            #expect(wire.pids == [101])
        }
    }

    @Test func anEndedAgentWithNoChildIsForgotten() {
        var tree = FollowTree()
        tree.replace(roots: [key(100), key(200)])
        let joined = tree.forked(key(101), parent: key(100))
        let rootEnded = tree.exited(key(100))
        let childEnded = tree.exited(key(101))
        let otherEnded = tree.exited(key(200))
        #expect(joined && rootEnded && childEnded && otherEnded)
        #expect(tree.isEmpty)
    }

    @Test func clonesLinksExchangesAndMappedWritesAreChanges() {
        func told(_ event: FollowedFile) -> [String] {
            followedChanges(event).map { "\($0.op) \($0.path ?? "-")" }
        }
        #expect(told(.cloned(to: "/a")) == ["create /a"])
        #expect(told(.hardLinked(to: nil)) == ["create -"])
        #expect(told(.exchanged("/a", "/b")) == ["modify /a", "modify /b"])
        #expect(told(.closed("/a", modified: false, messageVersion: 6, mappedWritable: true)) == ["modify /a"])
        #expect(told(.closed("/a", modified: false, messageVersion: 6, mappedWritable: false)).isEmpty)
    }
}
