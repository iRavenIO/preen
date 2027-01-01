import Foundation
import Testing
@testable import PreenKit

// The pages Sessions and Timeline: their wire types, their two models and the watch. The engine is a script and
// the clock is the test's.

private let now = Date(timeIntervalSince1970: 1_798_113_600) // 2026-12-24T12:00:00Z

private func stamp(_ secondsAgo: TimeInterval) -> String {
    ISO8601DateFormatter().string(from: now.addingTimeInterval(-secondsAgo))
}

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

/// Time that moves only when the test says so.
final class TestClock: @unchecked Sendable {
    private let lock = NSLock()
    private var time = Date(timeIntervalSince1970: 1_798_113_600)
    private var sleepers: [Int: (until: Date, wake: CheckedContinuation<Void, Error>)] = [:]
    private var counter = 0
    private var _asked: [Duration] = []

    var date: Date { lock.withLock { time } }
    var asked: [Duration] { lock.withLock { _asked } }
    var sleeping: Int { lock.withLock { sleepers.count } }

    var read: @Sendable () -> Date { { self.date } }
    var sleep: AgentLogSleep { { try await self.wait($0) } }

    private func wait(_ d: Duration) async throws {
        let id = lock.withLock { counter += 1; _asked.append(d); return counter }
        let seconds = Double(d.components.seconds) + Double(d.components.attoseconds) / 1e18
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { c in
                let cancelled = lock.withLock { () -> Bool in
                    if Task.isCancelled { return true }
                    sleepers[id] = (time.addingTimeInterval(seconds), c)
                    return false
                }
                if cancelled { c.resume(throwing: CancellationError()) }
            }
        } onCancel: {
            lock.withLock { sleepers.removeValue(forKey: id) }?.wake.resume(throwing: CancellationError())
        }
    }

    func advance(_ seconds: TimeInterval) {
        let due = lock.withLock { () -> [CheckedContinuation<Void, Error>] in
            time = time.addingTimeInterval(seconds)
            let ids = sleepers.filter { $0.value.until <= time }.map(\.key)
            return ids.compactMap { sleepers.removeValue(forKey: $0)?.wake }
        }
        for c in due { c.resume() }
    }
}

private func stateEvent(on: Bool = true) -> EngineEvent {
    event(["type": "agentlog_state", "request_id": "s", "on": on, "keep": "everything", "readable": ["Claude Code"]])
}

private func run(_ id: String, title: String = "please run make", tokens: [String: Any]? = nil,
                 state: String = "ended", marked: Int = 0) -> [String: Any] {
    ["agent": "Claude Code", "session": id, "project": "/work/demo", "first": stamp(600), "last": stamp(466),
     "kinds": ["command": 2, "file_read": 1], "title": title, "state": state, "marked": marked,
     "tokens": tokens ?? ["input": 800_000, "output": 36_500, "calls": 2, "cost": 4.37, "recorded": true],
     "shape": ["model": String(repeating: "5", count: 40)]]
}

private func runs(_ list: [[String: Any]], next: String = "", more: Bool = false) -> EngineEvent {
    var o: [String: Any] = ["type": "agentlog_sessions", "request_id": "r", "sessions": list, "more": more]
    if !next.isEmpty { o["next"] = next }
    return event(o)
}

private func info(_ session: String = "s1", title: String = "please run make", actions: Int = 3,
                  state: String = "working") -> EngineEvent {
    let tokens: [String: Any] = ["input": 1000, "output": 500, "calls": 2, "cost": 1.5, "recorded": true]
    return event([
        "type": "agentlog_session", "request_id": "i", "agent": "Claude Code", "session": session, "title": title,
        "project": "/work/demo", "state": state, "first": stamp(600), "last": stamp(0), "more": false,
        "prices_read_on": "24 December 2026",
        "figures": ["actions": actions, "duration_ms": 128_000, "results": ["failed": 1], "marked": 1, "tokens": tokens,
                    "models": [["model": "m", "input": 1, "recorded": true, "calls": 1]]],
        "own": ["actions": actions],
        "requests": [["id": "q1", "text": "first\nrequest", "start": stamp(600), "end": stamp(300), "actions": 2,
                      "tokens": tokens],
                     ["id": "q2", "text": "second", "start": stamp(300), "end": stamp(0), "actions": 1,
                      "tokens": ["recorded": false]]],
    ])
}

private func lanes(_ marks: [[String: Any]] = [], helpers: [[String: Any]] = []) -> EngineEvent {
    event(["type": "agentlog_lanes", "request_id": "l", "more": false,
           "lanes": [["lane": "commands", "marks": marks], ["lane": "helpers", "marks": helpers],
                     ["lane": "a lane to come", "marks": [["id": "x"]]]]])
}

private func step(_ id: String, group: String = "q1", result: String = "done", line: String? = nil,
                  ago: TimeInterval = 100) -> [String: Any] {
    ["id": id, "request_id": group, "kind": "command", "tool": "Bash", "time": stamp(ago), "end": stamp(ago - 14),
     "result": result, "line": line ?? "run \(id)"]
}

private func steps(_ list: [[String: Any]], next: String = "") -> EngineEvent {
    var o: [String: Any] = ["type": "agentlog_steps", "request_id": "p", "steps": list, "more": false]
    if !next.isEmpty { o["next"] = next }
    return event(o)
}

private func detail(_ id: String, previous: String = "", next: String = "") -> EngineEvent {
    event(["type": "agentlog_step", "request_id": "d",
           "step": ["id": id, "kind": "command", "text": "make", "previous": previous, "next": next,
                    "output": ["text": "ok", "length": 2]]])
}

private func changes(_ sessions: [[String: String]], reset: Bool = false) -> AgentLogChanges {
    guard case .agentlogChanges(let c) = event(["type": "agentlog_changes", "request_id": "w", "actions": [],
                                                "sessions": sessions, "reset": reset]) else { fatalError() }
    return c
}

private func changed(_ session: String, parent: String = "") -> AgentLogChanges {
    changes([["agent": "Claude Code", "session": session, "parent_session": parent]])
}

private func sent(_ e: ScriptedEngine, _ type: String) -> [[String: Any]] {
    e.requests.filter { $0.type == type }.map {
        (try? JSONSerialization.jsonObject(with: (try? $0.encoded(id: "1")) ?? Data())) as? [String: Any] ?? [:]
    }
}

private func count(_ e: ScriptedEngine, _ type: String) -> Int { e.requests.filter { $0.type == type }.count }

private func engine() -> ScriptedEngine {
    let e = ScriptedEngine()
    e.script("agentlog_state", [.event(stateEvent())])
    e.script("agentlog_watch", [.hold])
    e.script("agentlog_sessions", [.event(runs([run("s1")]))])
    e.script("agentlog_session", [.event(info())])
    e.script("agentlog_lanes", [.event(lanes())])
    e.script("agentlog_steps", [.event(steps([step("c2"), step("c1")]))])
    e.script("agentlog_step", [.event(detail("c2", previous: "c1"))])
    return e
}

@MainActor
private func logModel(_ e: ScriptedEngine, _ clock: TestClock) -> AgentLogModel {
    AgentLogModel(client: e, now: clock.read, sleep: clock.sleep)
}

private let ref = AgentLogSessionRef(agent: "Claude Code", session: "s1")

private func page(_ from: Int, _ count: Int, next: String) -> EngineEvent {
    steps((from..<(from + count)).map { step("c\($0)", ago: TimeInterval(200 + $0)) }, next: next)
}

@MainActor @Suite struct AgentSessionWireTests {
    private func recorded() throws -> [EngineEvent] {
        var dir = URL(fileURLWithPath: #filePath)
        for _ in 0..<4 { dir.deleteLastPathComponent() }
        let text = try String(contentsOf: dir.appendingPathComponent("core/serve/testdata/agentlog.out.jsonl"),
                              encoding: .utf8)
        return try text.split(separator: "\n").map { try EngineEvent.decode(line: Data($0.utf8)) }
    }

    @Test func theRecordedStreamDecodes() throws {
        var seen: Set<String> = []
        for ev in try recorded() {
            switch ev {
            case .agentlogSession(let s):
                seen.insert("session")
                #expect(s.title == "please run make" && s.state == "working" && s.figures.actions == 3)
                #expect(s.figures.tokens.cost == 12 && s.figures.models.map(\.model).contains("unlisted-model"))
                #expect(s.requests.first?.tokens.total == 4_000_000 && !s.more)
            case .agentlogLanes(let l):
                seen.insert("lanes")
                let marks = LaneMark.all(l.lanes)
                #expect(marks.count == 6)
                let read = try #require(marks.first { $0.kind == "file_read" })
                #expect(read.open && read.lane == .files)
            case .agentlogSteps(let p):
                seen.insert("steps")
                #expect(p.steps.map(\.id).first == "claude-code:s1:c3" && !p.next.isEmpty)
                #expect(p.steps.allSatisfy { $0.group.hasSuffix(":0") })
            case .agentlogStep(let s):
                seen.insert("step")
                #expect(s.step.output?.text == "out of c2" && s.step.next == "claude-code:s1:c3")
            case .agentlogSessions(let s) where s.sessions.first?.title.isEmpty == false:
                seen.insert("runs")
                #expect(s.sessions.first?.state == "working")
                #expect(s.sessions.first?.shape.commands.count == 40)
            default: break
            }
        }
        #expect(seen == ["session", "lanes", "steps", "step", "runs"])
    }

    @Test func requestsAreWrittenAsTheReadmeSays() throws {
        func json(_ r: EngineRequest) throws -> [String: Any] {
            try #require(try JSONSerialization.jsonObject(with: r.encoded(id: "7")) as? [String: Any])
        }
        var f = AgentLogFilter()
        f.needsLook = true
        let r = try json(.agentlogRuns(filter: f, limit: 500, page: ""))
        #expect(r["type"] as? String == "agentlog_sessions" && r["runs"] as? Bool == true)
        #expect(r["limit"] as? Int == 200 && r["needs_look"] as? Bool == true && r["page"] == nil)
        var q = AgentLogStepQuery()
        q.kinds = ["command"]; q.failed = true; q.text = "make"; q.inOutput = true
        q.span = AgentLogSpan(now, now)
        let s = try json(.agentlogSteps(agent: "Codex", session: "s", query: q))
        #expect(Set(s.keys) == ["type", "request_id", "agent", "session", "limit", "kinds", "failed", "text",
                                "in_output", "from", "to"])
        #expect((s["from"] as? String ?? "") < (s["to"] as? String ?? ""))
        let step = try json(.agentlogStep(agent: "Codex", session: "s", id: "c1"))
        #expect(step["id"] as? String == "c1" && step["type"] as? String == "agentlog_step")
        #expect(try json(.agentlogLanes(agent: "Codex", session: "s", span: nil)).count == 4)
    }

    @Test func unknownWordsAndMissingListsDoNotFailALine() {
        guard case .agentlogSteps(let p) = event(["type": "agentlog_steps", "request_id": "p"]),
              case .agentlogSession(let s) = event(["type": "agentlog_session", "request_id": "i", "state": "asleep"])
        else { Issue.record("not decoded"); return }
        #expect(p.steps.isEmpty && !p.more && s.requests.isEmpty && s.state == "asleep")
    }

    @Test func answersInPartsArePutTogether() async throws {
        let e = ScriptedEngine()
        e.script("agentlog_session", [
            .event(event(["type": "agentlog_session", "request_id": "i", "requests": [["id": "a"]], "more": true])),
            .event(event(["type": "agentlog_session", "request_id": "i", "title": "t", "requests": [["id": "b"]]])),
        ])
        func part(_ lane: String, _ id: String, more: Bool) -> Step {
            .event(event(["type": "agentlog_lanes", "request_id": "l", "more": more,
                          "lanes": [["lane": lane, "marks": [["id": id]]]]]))
        }
        e.script("agentlog_lanes", [part("commands", "1", more: true), part("commands", "2", more: true),
                                    part("files", "3", more: false)])
        let s = try await e.agentlogSession(agent: "a", session: "s", span: nil)
        #expect(s.title == "t" && s.requests.map(\.id) == ["a", "b"])
        let l = try await e.agentlogLanes(agent: "a", session: "s", span: nil)
        #expect(l.lanes.map(\.lane) == ["commands", "files"] && l.lanes[0].marks.map(\.id) == ["1", "2"])
    }

    @Test func theWordsForNumbers() {
        #expect([14, 128, 8040].map { AgentLogText.duration($0) } == ["14s", "2m 08s", "2h 14m"])
        #expect([999, 836_500, 1_000, 2_500_000].map(AgentLogText.tokens) == ["999", "836.5K", "1K", "2.5M"])
        #expect(AgentLogText.cost(4.37) == "$4.37 at API prices")
        #expect(AgentLogText.actions(1) == "1 action" && AgentLogText.actions(2) == "2 actions")
        #expect(AgentLogText.newSteps(4) == "4 new steps")
        #expect(AgentLogText.line("a\u{202E}b\u{200F}c\u{07}\nd **e**") == "abc d **e**")
        #expect(AgentLogText.block("a\n\u{1B}b") == "a\nb")
    }
}

@MainActor @Suite struct AgentSessionsModelTests {
    @Test func aRowSaysWhatTheRunDid() async throws {
        let e = engine()
        e.script("agentlog_sessions", [.event(runs([run("s1", title: "do\nit\u{202E}", state: "working", marked: 2),
                                                    run("s2", title: "", tokens: ["recorded": false])]))])
        let log = logModel(e, TestClock())
        await log.sessions.appeared()
        let rows = log.sessions.rows
        #expect(log.sessions.state == .rows && rows.count == 2)
        #expect(rows[0].title == "do it" && rows[0].state == "Working now" && rows[0].look == "2 need a look")
        #expect(rows[0].duration == "2m 14s" && rows[0].actions == "3 actions" && rows[0].tokens == "836.5K")
        #expect(rows[0].cost == "$4.37 at API prices" && rows[0].shape.model.count == 40)
        #expect(rows[1].title.hasPrefix("demo, ") && rows[1].tokens == AgentLogText.notRecorded && rows[1].cost.isEmpty)
        #expect(log.sessions.projects == ["/work/demo"])
    }

    @Test(arguments: [EngineError.badEvent("agentlog_sessions"), .engine(code: "internal", message: "")])
    func anAnswerWithoutASentenceSaysThatTheEngineGaveNone(_ error: EngineError) async {
        let e = engine()
        e.script("agentlog_sessions", [.fail(error)])
        let log = logModel(e, TestClock())
        await log.sessions.appeared()
        #expect(log.sessions.state == .failed("Preen got no answer from the engine."))
        #expect(log.sessions.failure?.localizedCaseInsensitiveContains("firewall") != true)
    }

    @Test func theStates() async {
        let e = engine()
        e.script("agentlog_state", [.event(stateEvent(on: false))])
        let off = logModel(e, TestClock())
        await off.sessions.appeared()
        #expect(off.sessions.state == .logOff && count(e, "agentlog_sessions") == 0)

        let f = engine()
        f.script("agentlog_sessions", [.event(runs([]))])
        let log = logModel(f, TestClock())
        #expect(log.sessions.state == .loading)
        await log.sessions.appeared()
        #expect(log.sessions.state == .empty)
        await log.sessions.setNeedsLook(true)
        #expect(log.sessions.state == .nothingForFilter)
        f.script("agentlog_sessions", [.fail(.engine(code: "internal", message: "no"))])
        await log.sessions.retry()
        #expect(log.sessions.state == .failed("no"))
        f.script("agentlog_sessions", [.event(runs([run("s1")]))])
        await log.sessions.retry()
        #expect(log.sessions.state == .rows && log.sessions.failure == nil)
    }

    @Test func filtersGoWithTheRequestAndTextWaits() async throws {
        let e = engine(), clock = TestClock(), log = logModel(e, clock)
        let m = log.sessions
        await m.appeared()
        await m.setTime(.hour)
        await m.setAgent("Claude Code")
        await m.setProject("/work/demo")
        await m.setNeedsLook(true)
        let last = try #require(sent(e, "agentlog_sessions").last)
        #expect(last["from"] as? String == stamp(3600) && last["agent"] as? String == "Claude Code")
        #expect(last["project"] as? String == "/work/demo" && last["needs_look"] as? Bool == true)
        let before = count(e, "agentlog_sessions")
        let first = Task { await m.setText("ma") }
        await waitUntil { clock.sleeping == 1 }
        let second = Task { await m.setText("make") }
        await waitUntil { clock.sleeping == 2 }
        clock.advance(1)
        await finish(first); await finish(second)
        #expect(count(e, "agentlog_sessions") == before + 1)
        #expect(sent(e, "agentlog_sessions").last?["text"] as? String == "make")
    }

    @Test func pagesAddOlderRunsAndARefreshKeepsThem() async {
        let e = engine(), clock = TestClock(), log = logModel(e, clock)
        e.scriptEach("agentlog_sessions", [
            [.event(runs([run("s3"), run("s2")], next: "p2"))],
            [.event(runs([run("s1")]))],
            [.event(runs([run("s4"), run("s3", title: "new")], next: "p9"))],
        ])
        let m = log.sessions
        await m.appeared()
        #expect(m.hasMore)
        await m.loadMore()
        #expect(m.rows.map(\.ref.session) == ["s3", "s2", "s1"] && !m.hasMore)
        #expect(sent(e, "agentlog_sessions")[1]["page"] as? String == "p2")
        let id = m.rows[0].id
        m.logChanged(nil)
        await waitUntil { m.rows.count == 4 }
        #expect(m.rows.map(\.ref.session) == ["s4", "s3", "s2", "s1"] && !m.hasMore)
        #expect(m.rows[1].id == id && m.rows[1].title == "new")
    }

    @Test func theWatchRefreshesAtMostOnceInTwoSeconds() async {
        let e = engine(), clock = TestClock(), log = logModel(e, clock)
        let m = log.sessions
        await m.appeared()
        m.logChanged(nil)
        await waitUntil { count(e, "agentlog_sessions") == 2 }
        for _ in 0..<5 { m.logChanged(nil) }
        await waitUntil { clock.sleeping == 1 }
        #expect(count(e, "agentlog_sessions") == 2 && clock.asked.last == .seconds(2))
        clock.advance(2)
        await waitUntil { count(e, "agentlog_sessions") == 3 }
        m.disappeared()
        m.logChanged(nil)
        #expect(clock.sleeping == 0 && count(e, "agentlog_sessions") == 3)
    }

    @Test func aLateAnswerForAnotherFilterIsDropped() async {
        let e = engine(), log = logModel(e, TestClock()), latch = Latch()
        let m = log.sessions
        e.scriptEach("agentlog_sessions", [[.event(runs([run("old")]))], [.event(runs([run("new")]))]])
        e.delay("agentlog_sessions", [latch])
        let first = Task { await m.appeared() }
        await waitUntil { count(e, "agentlog_sessions") == 1 }
        await m.setAgent("Codex")
        latch.open()
        await finish(first)
        #expect(m.rows.map(\.ref.session) == ["new"])
    }

    @Test func aClearedLogEmptiesThePage() async {
        let e = engine(), log = logModel(e, TestClock())
        await log.sessions.appeared()
        log.sessions.logCleared()
        #expect(log.sessions.rows.isEmpty && log.sessions.state == .empty)
    }
}

@MainActor @Suite struct AgentSessionModelTests {
    @Test func theHeadTheGroupsAndTheRows() async throws {
        let e = engine(), log = logModel(e, TestClock()), m = log.session
        #expect(m.phase == .none)
        e.script("agentlog_steps", [.event(steps([step("c3", group: "q2", result: "open", line: "a\nb"),
                                                  step("c2", result: "failed"), step("c1")]))])
        await m.open(ref)
        #expect(m.phase == .ready && m.stepsState == .rows)
        let head = try #require(m.head)
        #expect(head.working && head.project == "demo")
        #expect(head.figures.map(\.value) == ["2m 08s", "2", "2", "3", "1", "1.5K", "$1.50", "1"])
        #expect(m.groups.map(\.id) == ["q2", "q1"] && m.groups[1].rowIDs == ["c2", "c1"])
        #expect(m.groups[1].title == "first request" && m.groups[1].duration == "5m 00s")
        #expect(m.groups[1].actions == "2 actions" && m.groups[1].tokens == "1.5K")
        #expect(m.row("c3")?.text == "a b" && m.row("c3")?.trailing == "Running")
        #expect(m.row("c2")?.trailing == "Failed" && m.row("c1")?.trailing == "14s" && m.row("c1")?.kind == "Command")
        let tokens = try #require(m.tokenReport)
        #expect(tokens.total == 1500 && tokens.costLine.hasPrefix("$1.50 at API prices, read on 24 December 2026."))
        #expect(tokens.requests.map(\.number) == [2, 1] && tokens.requests.map(\.total) == [0, 1500])
        #expect(tokens.models.map(\.id) == ["m"])
    }

    @Test func aSpanLimitsTheFiguresAndTheListButNotTheLanes() async throws {
        let e = engine(), log = logModel(e, TestClock()), m = log.session
        await m.open(ref)
        await m.selectRequest("q2")
        #expect(m.span?.from == now.addingTimeInterval(-300) && m.spanLine() != nil)
        #expect(sent(e, "agentlog_session").last?["from"] != nil && sent(e, "agentlog_steps").last?["from"] != nil)
        #expect(sent(e, "agentlog_lanes").allSatisfy { $0["from"] == nil })
        #expect(m.head?.figures[1].value == "1")
        await m.showAll()
        #expect(m.span == nil && sent(e, "agentlog_steps").last?["from"] == nil)
    }

    @Test func filtersAreSentAndSearchWaits() async throws {
        let e = engine(), clock = TestClock(), log = logModel(e, clock), m = log.session
        await m.open(ref)
        var f = AgentStepFilter()
        f.failedOnly = true; f.needsLook = true; f.kinds = ["web", "command"]; f.helpers = false
        await m.setFilter(f)
        var last = try #require(sent(e, "agentlog_steps").last)
        #expect(last["failed"] as? Bool == true && last["look"] as? Bool == true && last["helpers"] == nil)
        #expect(last["kinds"] as? [String] == ["command", "web"])
        e.script("agentlog_steps", [.event(steps([]))])
        f.text = "make"; f.inOutputs = false
        let searched = f
        let search = Task { await m.setFilter(searched) }
        await waitUntil { clock.sleeping == 1 }
        clock.advance(1)
        await finish(search)
        last = try #require(sent(e, "agentlog_steps").last)
        #expect(last["text"] as? String == "make")
        #expect(m.stepsState == .nothingForFilter)
    }

    @Test func aLateAnswerOfAnotherRunIsDropped() async {
        let e = engine(), log = logModel(e, TestClock()), m = log.session, latch = Latch()
        e.scriptEach("agentlog_session", [[.event(info("s1", title: "old"))], [.event(info("s2", title: "new"))]])
        e.delay("agentlog_session", [latch])
        let first = Task { await m.open(ref) }
        await waitUntil { count(e, "agentlog_session") == 1 }
        await m.open(AgentLogSessionRef(agent: "Claude Code", session: "s2"))
        latch.open()
        await finish(first)
        #expect(m.info?.session == "s2" && m.head?.title == "new")
    }

    @Test func aLateListForAnotherFilterIsDropped() async {
        let e = engine(), log = logModel(e, TestClock()), m = log.session, latch = Latch()
        await m.open(ref)
        e.scriptEach("agentlog_steps", [[.event(steps([step("old")]))], [.event(steps([step("new")]))]])
        e.delay("agentlog_steps", [latch])
        var f = AgentStepFilter()
        f.failedOnly = true
        let one = f
        let first = Task { await m.setFilter(one) }
        await waitUntil { count(e, "agentlog_steps") == 2 }
        f.needsLook = true
        await m.setFilter(f)
        latch.open()
        await finish(first)
        #expect(m.rowIDs == ["new"])
    }

    @Test func atTheTopNewStepsComeInByThemselves() async {
        let e = engine(), clock = TestClock(), log = logModel(e, clock), m = log.session
        await m.open(ref)
        e.script("agentlog_steps", [.event(steps([step("c3"), step("c2", result: "failed"), step("c1")]))])
        m.logChanged(changed("s1"))
        await waitUntil { m.rowIDs == ["c3", "c2", "c1"] }
        #expect(m.pill == nil && m.row("c2")?.failed == true)
    }

    @Test func aScrolledListDoesNotMoveAndAPillSaysWhatCame() async {
        let e = engine(), clock = TestClock(), log = logModel(e, clock), m = log.session
        await m.open(ref)
        await m.setAtTop(false)
        e.script("agentlog_steps", [.event(steps([step("c6"), step("c5"), step("c4"), step("c3"),
                                                  step("c2", result: "failed"), step("c1")]))])
        m.logChanged(changed("s1"))
        await waitUntil { m.pill != nil }
        #expect(m.pill == "4 new steps" && m.rowIDs == ["c2", "c1"])
        #expect(m.row("c2")?.failed == true)
        await m.showNew()
        #expect(m.rowIDs == ["c6", "c5", "c4", "c3", "c2", "c1"] && m.pill == nil)
    }

    @Test func onlyThisRunAndItsHelpersRefreshAndAtMostOnceASecond() async {
        let e = engine(), clock = TestClock(), log = logModel(e, clock), m = log.session
        e.script("agentlog_lanes", [.event(lanes(helpers: [["id": "h1", "start": stamp(50)]]))])
        await m.open(ref)
        m.logChanged(changed("another"))
        #expect(count(e, "agentlog_session") == 1)
        m.logChanged(changed("h1"))
        await waitUntil { count(e, "agentlog_steps") == 2 }
        m.logChanged(changed("h2", parent: "s1"))
        m.logChanged(changed("s1"))
        await waitUntil { clock.sleeping == 1 }
        #expect(count(e, "agentlog_session") == 2 && clock.asked.last == .seconds(1))
        clock.advance(1)
        await waitUntil { count(e, "agentlog_steps") == 3 }
        #expect(count(e, "agentlog_session") == 3)
    }

    @Test func olderPagesStayAfterARefresh() async {
        let e = engine(), clock = TestClock(), log = logModel(e, clock), m = log.session
        e.scriptEach("agentlog_steps", [[.event(page(0, 3, next: "p2"))], [.event(page(3, 3, next: ""))],
                                        [.event(page(0, 3, next: "p2"))]])
        await m.open(ref)
        #expect(m.hasOlder)
        await m.loadOlder()
        #expect(m.rowIDs.count == 6 && !m.hasOlder)
        m.logChanged(changed("s1"))
        await waitUntil { count(e, "agentlog_steps") == 3 }
        #expect(m.rowIDs == (0..<6).map { "c\($0)" } && !m.hasOlder)
    }

    @Test func textsFarAwayAreDroppedAndAskedAgain() async {
        let e = engine(), log = logModel(e, TestClock()), m = log.session
        e.scriptEach("agentlog_steps", (0..<7).map { [.event(page($0 * 200, 200, next: $0 < 6 ? "p\($0 + 1)" : ""))] })
        await m.open(ref)
        for _ in 0..<6 { await m.loadOlder() }
        #expect(m.rowIDs.count == 1400 && m.heldTexts <= 1000)
        #expect(m.row("c0")?.text == nil && m.row("c1399")?.text == "run c1399")
        e.script("agentlog_steps", [.event(page(0, 200, next: "p1"))])
        await m.rowAppeared("c0")
        #expect(m.row("c0")?.text == "run c0" && m.heldTexts <= 1000)
        #expect(m.row("c1399")?.text == nil && m.rowIDs.count == 1400)
    }

    @Test func theChosenStepAndItsNeighbours() async {
        let e = engine(), log = logModel(e, TestClock()), m = log.session
        await m.open(ref)
        await m.select("c2")
        #expect(m.selectedID == "c2" && m.detail?.output?.text == "ok")
        e.script("agentlog_step", [.event(detail("c1", next: "c2"))])
        await m.selectPrevious()
        #expect(m.selectedID == "c1" && sent(e, "agentlog_step").last?["id"] as? String == "c1")
        await m.selectNext()
        #expect(m.selectedID == "c2")
        m.closeDetail()
        #expect(m.selectedID == nil && m.detail == nil)
    }

    @Test func aClickOnAMarkReadsOlderStepsUntilItsRow() async throws {
        let e = engine(), log = logModel(e, TestClock()), m = log.session
        e.script("agentlog_lanes", [.event(lanes([["id": "c4", "kind": "command", "start": stamp(204),
                                                   "end": stamp(190), "result": "done"]]))])
        e.scriptEach("agentlog_steps", [[.event(page(0, 3, next: "p2"))], [.event(page(3, 3, next: ""))]])
        await m.open(ref)
        let index = try #require(m.layout.marks.firstIndex { $0.id == "c4" })
        #expect(await m.reveal(mark: index) == "c4")
        #expect(m.words(mark: index) == "Command, run c4, 14 seconds")
    }

    @Test func leavingThePageDropsWhatIsOpen() async {
        let e = engine(), log = logModel(e, TestClock()), m = log.session, latch = Latch()
        e.delay("agentlog_session", [latch])
        let first = Task { await m.open(ref) }
        await waitUntil { count(e, "agentlog_session") == 1 }
        m.disappeared()
        latch.open()
        await finish(first)
        #expect(m.info == nil && count(e, "agentlog_steps") == 0)
    }

    @Test func aClearedLogAndAGoneRunArePlainStates() async {
        let e = engine(), log = logModel(e, TestClock()), m = log.session
        await m.open(ref)
        m.logCleared()
        #expect(m.phase == .cleared && m.head == nil && m.groups.isEmpty && m.tokenReport == nil)
        e.script("agentlog_session", [.fail(.engine(code: "bad-request", message: "the session is not in the log"))])
        await m.open(ref)
        #expect(m.phase == .gone && m.head == nil)
        e.script("agentlog_session", [.fail(.engine(code: "internal", message: "no"))])
        await m.open(ref)
        #expect(m.phase == .failed("no"))
        e.script("agentlog_session", [.event(info())])
        await m.retry()
        #expect(m.phase == .ready)
    }
}

@MainActor @Suite struct AgentLogRetryTests {
    private func fail(_ e: ScriptedEngine) { e.failHeld(.engine(code: "internal", message: "no")) }

    @Test func aFailedWatchStartsAgainLaterAndLaterWhileAPageIsOpen() async {
        let e = engine(), clock = TestClock(), log = logModel(e, clock)
        await log.sessions.appeared()
        for (i, wait) in [5, 15, 60, 60].enumerated() {
            await waitUntil { count(e, "agentlog_watch") == i + 1 }
            fail(e)
            await waitUntil { clock.sleeping == 1 }
            #expect(clock.asked.last == .seconds(wait))
            clock.advance(Double(wait) - 1)
            #expect(count(e, "agentlog_watch") == i + 1)
            clock.advance(1)
        }
        await waitUntil { count(e, "agentlog_watch") == 5 }
        // It works again, so the next failure waits the shortest time.
        e.push(event(["type": "agentlog_watch", "request_id": "w", "state": "on"]))
        await waitUntil { log.watchState == "on" }
        clock.advance(10)
        fail(e)
        await waitUntil { clock.asked.last == .seconds(5) }
        log.sessions.disappeared()
        await waitUntil { clock.sleeping == 0 }
        clock.advance(100)
        #expect(count(e, "agentlog_watch") == 5)
        log.stop()
    }

    @Test func theWatchReachesAnOpenPage() async {
        let e = engine(), clock = TestClock(), log = logModel(e, clock), m = log.session
        await m.open(ref)
        e.push(event(["type": "agentlog_changes", "request_id": "w", "reset": true]))
        await waitUntil { m.phase == .cleared }
        log.stop()
    }
}

// MARK: The pages Tokens and Files

private func fileRow(_ path: String, reads: Int = 1, changes: Int = 0, added: Int = 0, removed: Int = 0,
                     outside: Bool = false, more: [String: Any] = [:]) -> [String: Any] {
    var o: [String: Any] = ["path": path, "outside": outside, "reads": reads, "changes": changes, "added": added,
                            "removed": removed]
    o.merge(more) { _, new in new }
    return o
}

private func filesEvent(_ list: [[String: Any]], more: Bool = false, cut: Bool = false) -> EngineEvent {
    event(["type": "agentlog_files", "request_id": "f", "files": list, "more": more, "cut": cut])
}

private func contextEvent(_ points: [[String: Any]], calls: Int? = nil, more: Bool = false) -> EngineEvent {
    event(["type": "agentlog_context", "request_id": "c", "points": points, "calls": calls ?? points.count,
           "recorded": true, "more": more])
}

private func decoded(_ list: [[String: Any]]) -> [AgentLogFile] {
    guard case .agentlogFiles(let f) = filesEvent(list) else { fatalError() }
    return f.files
}

private func allOpen(_ id: String, _ depth: Int) -> Bool { true }

@MainActor
private func soon(_ what: String, _ condition: () -> Bool) async {
    await waitUntil(what) { condition() }
}

@MainActor @Suite struct AgentPagesWordsTests {
    @Test func theRecordedFilesAndContextDecode() async throws {
        var dir = URL(fileURLWithPath: #filePath)
        for _ in 0..<4 { dir.deleteLastPathComponent() }
        let text = try String(contentsOf: dir.appendingPathComponent("core/serve/testdata/agentlog.out.jsonl"),
                              encoding: .utf8)
        var seen = 0
        for line in text.split(separator: "\n") {
            switch try EngineEvent.decode(line: Data(line.utf8)) {
            case .agentlogFiles(let f):
                seen += 1
                #expect(f.files.map(\.path) == ["go.mod"] && f.files[0].reads == 1 && !f.files[0].outside)
                #expect(f.files[0].first != nil && !f.cut && !f.more)
            case .agentlogContext(let c):
                seen += 1
                #expect(c.calls == 2 && c.recorded && c.points.map(\.used) == [1_000_000, 1_000_000])
                let chart = AgentContextChart(c)
                #expect(chart.points.map(\.model) == ["claude-sonnet-5-5", "unlisted-model"] && !chart.thinned)
            default: break
            }
        }
        #expect(seen == 2)
    }

    @Test func thePartsOfTheTwoAnswersAndOfTheHelpersArePutTogether() async throws {
        let e = ScriptedEngine()
        e.script("agentlog_files", [.event(filesEvent([fileRow("a")], more: true)),
                                    .event(filesEvent([fileRow("b")], cut: true))])
        e.script("agentlog_context", [.event(contextEvent([["id": "1", "used": 5]], calls: 2, more: true)),
                                      .event(contextEvent([["id": "2", "used": 6]], calls: 2))])
        e.script("agentlog_session", [
            .event(event(["type": "agentlog_session", "request_id": "i", "requests": [["id": "a"]], "more": true])),
            .event(event(["type": "agentlog_session", "request_id": "i", "requests": [], "more": true,
                          "helper_list": [["session": "h1", "title": "look", "state": "ended", "model": "m"]]])),
            .event(event(["type": "agentlog_session", "request_id": "i", "requests": [["id": "b"]]])),
        ])
        let f = try await e.agentlogFiles(agent: "a", session: "s", span: nil)
        #expect(f.files.map(\.path) == ["a", "b"] && f.cut)
        let c = try await e.agentlogContext(agent: "a", session: "s", span: nil)
        #expect(c.points.map(\.used) == [5, 6] && c.calls == 2)
        let s = try await e.agentlogSession(agent: "a", session: "s", span: nil)
        #expect(s.requests.map(\.id) == ["a", "b"] && s.helperList.map(\.session) == ["h1"])
        let sent = sent(e, "agentlog_files")
        #expect(sent.count == 1 && sent[0]["agent"] as? String == "a" && sent[0]["from"] == nil)
    }

    @Test func theTreeJoinsChainsPutsFoldersFirstAndKeepsOutsideApart() {
        let tree = AgentFileTree(decoded([
            fileRow("src/components/a10.tsx", reads: 2, changes: 1, added: 3, removed: 1),
            fileRow("src/components/a9.tsx", reads: 1),
            fileRow("readme.md"),
            fileRow("/Users/test/.config/tool/x.toml", outside: true),
            fileRow("/etc/hosts", outside: true),
        ]), home: "/Users/test")
        let lines = tree.lines(open: allOpen)
        #expect(lines.map(\.name) == ["src/components", "a9.tsx", "a10.tsx", "readme.md", AgentLogText.outsideProject,
                                      "/etc", "hosts", "~/.config/tool", "x.toml"])
        #expect(lines.map(\.depth) == [0, 1, 1, 0, 0, 0, 1, 0, 1])
        #expect(lines[0].sums.reads == 3 && lines[0].sums.changes == 1 && lines[0].sums.added == 3)
        #expect(lines.last?.path == "/Users/test/.config/tool/x.toml" && lines.last?.outside == true)
        #expect(tree.lines(open: { _, _ in false }).map(\.name)
            == ["src/components", "readme.md", AgentLogText.outsideProject, "/etc", "~/.config/tool"])
    }

    @Test func thePathOfAnOutsideFileIsAskedForAsItIs() {
        #expect(AgentSessionModel.filterPath(project: "/work/demo", path: "a/b.go", outside: false) == "/work/demo/a/b.go")
        #expect(AgentSessionModel.filterPath(project: "/work/demo", path: "/etc/hosts", outside: true) == "/etc/hosts")
        #expect(AgentSessionModel.filterPath(project: "/work/demo", path: "~/x", outside: true) == "~/x")
    }

    @Test func hostileNamesAreOneCleanLine() {
        let long = String(repeating: "n", count: 300)
        let lines = AgentFileTree(decoded([fileRow("a\nb\u{202E}c"), fileRow(long)]), home: "/h").lines(open: allOpen)
        #expect(lines.map(\.shownName).contains("a bc"))
        #expect(lines.allSatisfy { !$0.shownName.contains("\n") && $0.shownName.count <= AgentLogText.lineLimit + 1 })
    }

    @Test func fiveThousandFilesBecomeATreeQuickly() {
        let files = decoded((0..<5_000).map {
            fileRow("src/module\($0 % 40)/part\($0 % 7)/file\($0).swift", changes: $0 % 2)
        })
        var best = Double.infinity
        for _ in 0..<5 {
            // Processor time of this thread: a busy Mac does not make the tree slow.
            let start = clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)
            let lines = AgentFileTree(files, home: "/h").lines(open: allOpen)
            best = min(best, Double(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID) - start) / 1e6)
            #expect(lines.filter { $0.kind == .file }.count == 5_000)
        }
        quick(.seconds(best / 1000), under: .milliseconds(100))
    }

    @Test func theWordsOfTheFiles() {
        let utc = TimeZone(identifier: "UTC")!
        #expect(AgentLogText.fileCounts(reads: 3, changes: 2) == "3 reads · 2 changes")
        #expect(AgentLogText.fileCounts(reads: 1, changes: 0) == "1 read")
        #expect(AgentLogText.changedLines(added: 12, removed: 3, atLeast: false, changes: 1) == "+12 \u{2212}3")
        #expect(AgentLogText.changedLines(added: 12, removed: 3, atLeast: true, changes: 1) == "at least +12 \u{2212}3")
        #expect(AgentLogText.changedLines(added: 0, removed: 0, atLeast: false, changes: 0) == "")
        let a = Date(timeIntervalSince1970: 1_798_101_660) // 08:41 UTC
        #expect(AgentLogText.times(a, a.addingTimeInterval(900), timeZone: utc) == "08:41 to 08:56")
        #expect(AgentLogText.times(a, a.addingTimeInterval(86_400), timeZone: utc) == "24 Dec 08:41 to 25 Dec 08:41")
        #expect(AgentLogText.times(a, a, timeZone: utc) == "08:41")
    }

    @Test func theShareFromTheCacheLeavesTheOutputOut() {
        var t = AgentLogTokens()
        t.input = 4; t.cacheRead = 94; t.cacheWrite = 2; t.output = 900; t.recorded = true
        #expect(AgentLogText.cacheShare(t) == "94% of the input was read from the cache.")
        #expect(AgentLogText.cacheShare(AgentLogTokens()) == "")
        #expect(AgentLogText.percent(0, of: 0) == nil && AgentTokenPart.all(AgentLogTokens()).map(\.share) == ["0%", "0%", "0%", "0%"])
        #expect(AgentLogText.percent(1, of: 1000) == "under 1%" && AgentLogText.percent(999, of: 1000) == "99%")
        let widths = AgentTokenPart.widths([1, 0, 1_000_000, 1], in: 300)
        #expect(widths[0] == 2 && widths[1] == 0 && widths[3] == 2 && abs(widths.reduce(0, +) - 300) < 0.001)
    }

    @Test func theWordsOfTheContextAndItsMarks() {
        let utc = TimeZone(identifier: "UTC")!, at = Date(timeIntervalSince1970: 1_798_102_262)
        #expect(AgentLogText.contextCall(212, about: false, time: at, used: 143_000, window: 200_000, model: "m",
                                         timeZone: utc) == "Call 212, 08:51:02, 143K of 200K tokens (72%), m")
        #expect(AgentLogText.contextCall(3, about: false, time: nil, used: 900, window: 0, model: "") == "Call 3, 900 tokens")
        #expect(AgentContextChart.thinned([0, 10, 70, 100, 140], wordWidth: 66) == [0, 2, 4])
        guard case .agentlogContext(let c) = contextEvent([["used": 10, "window": 100, "model": "a"],
                                                           ["used": 90], ["used": 20, "compacted": true]], calls: 21)
        else { fatalError() }
        let chart = AgentContextChart(c)
        #expect(chart.points.map(\.window) == [100, 100, 100] && chart.points.map(\.model) == ["a", "a", "a"])
        #expect(chart.thinned && chart.points.map(\.call) == [1, 11, 21] && chart.words(1).hasPrefix("About call 11,"))
        #expect(chart.summary == "21 model calls, highest 90 tokens, now 20 tokens, compacted once")
        #expect(chart.nearest(0.45) == 1 && chart.nearest(2) == 2)
    }
}

@MainActor @Suite struct AgentPagesModelTests {
    private func setup(_ clock: TestClock = TestClock()) -> (ScriptedEngine, AgentLogModel, AgentSessionModel) {
        let e = engine()
        e.script("agentlog_files", [.event(filesEvent([fileRow("a.go")]))])
        e.script("agentlog_context", [.event(contextEvent([["used": 5]]))])
        let log = logModel(e, clock)
        return (e, log, log.session)
    }

    @Test func aPageReadsOnlyWhenItIsSeenAndAgainForANewSpan() async {
        let (e, log, m) = setup()
        defer { _ = log }
        await m.open(ref)
        #expect(count(e, "agentlog_files") == 0 && count(e, "agentlog_context") == 0 && m.tab == .timeline)
        m.show(.files); m.filesSeen()
        #expect(m.filesPage.state == .loading)
        await soon("files") { m.filesPage.state == .ready }
        m.filesHidden(); m.filesSeen()
        #expect(count(e, "agentlog_files") == 1 && count(e, "agentlog_context") == 0)
        await m.selectRequest("q2")
        await soon("the span") { count(e, "agentlog_files") == 2 }
        #expect(sent(e, "agentlog_files")[1]["from"] != nil)
    }

    @Test func emptyAndFailedAreStatesWithTryAgain() async {
        let (e, log, m) = setup()
        defer { _ = log }
        e.script("agentlog_files", [.event(filesEvent([]))])
        e.script("agentlog_context", [.fail(.engine(code: "internal", message: "no"))])
        await m.open(ref)
        m.filesSeen()
        await soon("empty") { m.filesPage.state == .empty }
        m.filesHidden(); m.tokensSeen()
        await soon("failed") { m.tokensPage.state == .failed("no") }
        e.script("agentlog_context", [.event(contextEvent([["used": 5]]))])
        m.tokensPage.load.retry()
        await soon("ready") { m.tokensPage.state == .ready }
    }

    @Test func aLateFilesAnswerOfAnotherSessionIsNotTaken() async {
        let (e, log, m) = setup()
        defer { _ = log }
        let latch = Latch()
        e.delay("agentlog_files", [latch])
        // The first request gets the old answer and is held, the second the new one.
        e.scriptEach("agentlog_files", [[.event(filesEvent([fileRow("old.go")]))], [.event(filesEvent([fileRow("new.go")]))]])
        await m.open(ref)
        m.filesSeen()
        await soon("asked") { count(e, "agentlog_files") == 1 }
        await m.open(AgentLogSessionRef(agent: "Claude Code", session: "s2"))
        m.filesSeen()
        await soon("the new one") { m.filesPage.lines.map(\.name) == ["new.go"] }
        latch.open()
        try? await Task.sleep(for: .milliseconds(50))
        #expect(m.filesPage.lines.map(\.name) == ["new.go"])
    }

    @Test func aSessionThatGrewIsReadAgainAtMostOnceInFiveSeconds() async {
        let clock = TestClock()
        let (e, log, m) = setup(clock)
        defer { _ = log }
        await m.open(ref)
        m.filesSeen()
        await soon("first") { m.filesPage.state == .ready }
        m.filesPage.load.grew()
        await soon("a refresh at once") { count(e, "agentlog_files") == 2 }
        try? await Task.sleep(for: .milliseconds(20))
        e.script("agentlog_files", [.event(filesEvent([fileRow("b.go")]))])
        m.filesPage.load.grew(); m.filesPage.load.grew()
        #expect(m.filesPage.lines.map(\.name) == ["a.go"])
        await soon("waiting") { clock.sleeping > 0 }
        clock.advance(4)
        try? await Task.sleep(for: .milliseconds(20))
        #expect(count(e, "agentlog_files") == 2)
        clock.advance(1.1)
        await soon("after five") { m.filesPage.lines.map(\.name) == ["b.go"] }
        #expect(count(e, "agentlog_files") == 3)
        // A page that is not seen reads when it comes back.
        m.filesHidden(); m.filesPage.load.grew()
        clock.advance(60)
        try? await Task.sleep(for: .milliseconds(20))
        #expect(count(e, "agentlog_files") == 3)
        m.filesSeen()
        await soon("back") { count(e, "agentlog_files") == 4 }
    }

    @Test func theWatchOfTheSessionReachesThePages() async {
        let (e, log, m) = setup()
        defer { _ = log }
        await m.open(ref)
        m.filesSeen()
        await soon("first") { m.filesPage.state == .ready }
        m.logChanged(changed("s1"))
        await soon("again") { count(e, "agentlog_files") == 2 }
    }

    @Test func aClickOnAFileFiltersTheTimelineAndClearingKeepsTheRest() async throws {
        let (_, log, m) = setup()
        defer { _ = log }
        await m.open(ref)
        var f = m.filter; f.failedOnly = true; f.helpers = false
        await m.setFilter(f)
        m.show(.files); m.filesSeen()
        await soon("files") { !m.filesPage.lines.isEmpty }
        await m.showFile(try #require(m.filesPage.lines.first))
        #expect(m.tab == .timeline && m.filter.path == "/work/demo/a.go" && m.filter.failedOnly && m.filter.helpers)
        await m.open(ref)
        #expect(m.tab == .timeline && m.filter.path.isEmpty && m.filesPage.lines.isEmpty)
    }

    @Test func theTreeFoldsSearchesAndTakesKeys() async {
        let (e, log, m) = setup()
        defer { _ = log }
        e.script("agentlog_files", [.event(filesEvent((0..<201).map {
            fileRow("src/\($0 < 100 ? "one" : "two")/f\($0).go", changes: $0 == 150 ? 1 : 0)
        }, cut: true))])
        await m.open(ref)
        m.filesSeen()
        let p = m.filesPage
        await soon("files") { p.state == .ready }
        // Above 200 files only the first level is open.
        #expect(p.lines.map(\.name) == ["src", "one", "two"] && p.notes == [AgentLogText.filesCut])
        p.key(.down); p.key(.down)
        #expect(p.selectedLine?.name == "one")
        p.key(.right)
        #expect(p.lines.count == 103)
        p.key(.left)
        #expect(p.lines.count == 3)
        p.key(.left)
        #expect(p.selectedLine?.name == "src")
        p.setSearch("F150")
        #expect(p.lines.map(\.name) == ["src/two", "f150.go"])
        p.setSearch("")
        p.setChangedOnly(true)
        #expect(p.lines.map(\.name) == ["src/two", "f150.go"])
    }

    @Test func aSpanWithoutACallIsNotAnAgentThatRecordsNothing() async {
        let (e, log, m) = setup()
        defer { _ = log }
        await m.open(ref)
        e.script("agentlog_session", [.event(event(["type": "agentlog_session", "request_id": "i",
                                                    "requests": [["id": "q2", "start": stamp(300), "end": stamp(0)]],
                                                    "figures": ["tokens": ["recorded": false]]]))])
        await m.selectRequest("q2")
        #expect(m.span != nil && m.tokenReport?.recorded == true && m.tokenReport?.calls == 0)
    }

    @Test func theReportOfTokensTakesTheSpanAndSaysMoreHelpers() throws {
        let helpers = (0..<200).map { ["session": "h\($0)", "state": "ended", "tokens": ["recorded": true, "output": $0]] }
        guard case .agentlogSession(let s) = event([
            "type": "agentlog_session", "request_id": "i", "prices_read_on": "24 December 2026",
            "figures": ["helpers": 203, "tokens": ["recorded": true, "calls": 2, "unpriced": 1, "cost": 4.37, "input": 1]],
            "requests": [["id": "", "tokens": ["recorded": true]],
                         ["id": "q1", "start": stamp(600), "end": stamp(300)],
                         ["id": "q2", "start": stamp(300), "end": stamp(0)]],
            "helper_list": helpers,
        ]) else { fatalError() }
        let all = AgentTokenReport.make(s, span: nil, now: now)
        #expect(all.requests.map(\.number) == [2, 1, 0] && all.moreHelpers == "3 more helpers" && all.largestHelper == 199)
        #expect(all.costLine == "$4.37 at API prices, read on 24 December 2026. With a plan you do not pay this.")
        #expect(all.unpricedLine == AgentLogText.unpricedCalls && all.helpers[0].title == AgentLogText.helperTitle)
        let part = AgentTokenReport.make(s, span: AgentLogSpan(now.addingTimeInterval(-200), now), now: now)
        #expect(part.requests.map(\.number) == [2])
        guard case .agentlogSession(let none) = event(["type": "agentlog_session", "request_id": "i"]) else { fatalError() }
        #expect(!AgentTokenReport.make(none, span: nil, now: now).recorded)
    }
}
