import Foundation
import Testing
@testable import PreenKit

// The page Log: its filter, its order, the changes of the watch, the pill, late answers, the limit and Save. The
// engine is a script and the clock is the test's.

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

private func action(_ id: String, ago: TimeInterval, agent: String = "Claude Code", project: String = "/work/demo",
                    session: String = "s1", parent: String = "", kind: String = "command", result: String = "done",
                    look: Bool = false) -> [String: Any] {
    var o: [String: Any] = ["id": id, "agent": agent, "session": session, "project": project, "kind": kind,
                            "tool": "Bash", "target": "run " + id, "result": result, "start": stamp(ago)]
    if !parent.isEmpty { o["parent_session"] = parent }
    if result != "open" { o["end"] = stamp(ago - 2) }
    if look { o["look"] = [["rule": "r", "why": "Because.", "high": false]] }
    return o
}

private func list(_ actions: [[String: Any]], next: String = "", cut: Bool = false, unreadable: Int = 0) -> EngineEvent {
    var o: [String: Any] = ["type": "agentlog_list", "request_id": "l", "actions": actions, "more": false]
    if !next.isEmpty { o["next"] = next }
    if cut { o["cut"] = true }
    if unreadable > 0 { o["unreadable"] = unreadable }
    return event(o)
}

private func changes(_ actions: [[String: Any]], reset: Bool = false) -> AgentLogChanges {
    let e = event(["type": "agentlog_changes", "request_id": "w", "actions": actions, "reset": reset])
    guard case .agentlogChanges(let c) = e else { fatalError("not changes") }
    return c
}

private func decoded(_ o: [String: Any]) -> AgentLogAction { changes([o]).actions[0] }

private func stateEvent(on: Bool = true, readable: [String] = ["Claude Code", "Codex"]) -> EngineEvent {
    event(["type": "agentlog_state", "request_id": "s", "on": on, "keep": "everything", "readable": readable])
}

private func engine(_ first: [[String: Any]] = [action("a3", ago: 30), action("a2", ago: 60), action("a1", ago: 90)],
                    next: String = "") -> ScriptedEngine {
    let e = ScriptedEngine()
    e.script("agentlog_state", [.event(stateEvent())])
    e.script("agentlog_watch", [.hold])
    e.script("agentlog_list", [.event(list(first, next: next))])
    return e
}

/// The page does not own the model above it, so the tests hold it.
@MainActor private var held: [AgentLogModel] = []

@MainActor
private func opened(_ e: ScriptedEngine, _ clock: TestClock = TestClock(),
                    calendar: Calendar? = nil) async -> (AgentLogModel, AgentAllLogModel) {
    let log = AgentLogModel(client: e, now: clock.read, sleep: clock.sleep)
    let page = calendar.map { AgentAllLogModel(log: log, client: e, now: clock.read, sleep: clock.sleep, calendar: $0) }
        ?? log.allActions
    held.append(log)
    await page.appeared()
    return (log, page)
}

private func asked(_ e: ScriptedEngine, _ type: String = "agentlog_list") -> [[String: Any]] {
    e.requests.filter { $0.type == type }.map {
        (try? JSONSerialization.jsonObject(with: (try? $0.encoded(id: "1")) ?? Data())) as? [String: Any] ?? [:]
    }
}

@MainActor @Suite struct AgentAllLogTests {
    @Test func theWindowMatchesEveryFieldAsTheEngineDoes() {
        let a = decoded(action("x", ago: 100, look: true))
        func fits(_ edit: (inout AgentLogFilter) -> Void) -> Bool {
            var f = AgentLogFilter()
            edit(&f)
            return AgentAllLogModel.matches(f, a)
        }
        #expect(fits { _ in })
        #expect(fits { $0.agent = "Claude Code" } && !fits { $0.agent = "claude code" })
        #expect(fits { $0.project = "/work/demo" } && !fits { $0.project = "/work/dem" }
            && !fits { $0.project = "/work/demo/" })
        #expect(fits { $0.session = "s1" } && !fits { $0.session = "s2" })
        #expect(fits { $0.kind = "command" } && !fits { $0.kind = "web" })
        #expect(fits { $0.result = "done" } && !fits { $0.result = "failed" })
        #expect(fits { $0.needsLook = true })
        var plain = AgentLogFilter()
        plain.needsLook = true
        #expect(!AgentAllLogModel.matches(plain, decoded(action("y", ago: 1))))
        let at = now.addingTimeInterval(-100)
        #expect(fits { $0.from = at } && !fits { $0.from = at.addingTimeInterval(1) })
        #expect(!fits { $0.to = at } && fits { $0.to = at.addingTimeInterval(1) })
        // Names are compared byte for byte, as Go does: the two ways to write an accented letter differ.
        let accent = decoded(action("z", ago: 1, project: "/work/caf\u{e9}"))
        var f = AgentLogFilter()
        f.project = "/work/cafe\u{301}"
        #expect(!AgentAllLogModel.matches(f, accent))
    }

    @Test func changesKeepTheProjectFilter() async {
        let e = engine()
        let (_, page) = await opened(e)
        await page.setProject("/work/demo")
        page.logChanged(changes([action("other", ago: 1, project: "/work/else"), action("mine", ago: 2)]))
        #expect(page.rowIDs == ["mine", "a3", "a2", "a1"])
        await page.setKind("web")
        e.script("agentlog_list", [.event(list([]))])
        await page.setAgent("Codex")
        page.logChanged(changes([action("k", ago: 1), action("w", ago: 1, agent: "Codex", kind: "web")]))
        #expect(page.rowIDs == ["w"])
    }

    @Test func theOrderIsByTimeWithNoDoubles() async throws {
        let e = engine()
        // In UTC all five actions are of one day, wherever the Mac stands.
        var utc = Calendar(identifier: .gregorian)
        utc.timeZone = try #require(TimeZone(identifier: "UTC"))
        let (_, page) = await opened(e, calendar: utc)
        page.logChanged(changes([action("b", ago: 75), action("a3", ago: 30), action("c", ago: 10), action("b", ago: 75)]))
        #expect(page.rowIDs == ["c", "a3", "a2", "b", "a1"])
        #expect(page.lines.count == 6, "one day heading")
    }

    @Test func anActionThatEndedChangesInPlace() async {
        let e = engine([action("o", ago: 5, result: "open"), action("a1", ago: 90)])
        let (_, page) = await opened(e)
        #expect(page.row("o")?.trailing == "Running")
        page.logChanged(changes([action("o", ago: 5, result: "failed")]))
        #expect(page.rowIDs == ["o", "a1"] && page.row("o")?.trailing == "Failed" && page.row("o")?.failed == true)
        e.script("agentlog_list", [.event(list([action("o", ago: 5, result: "open")]))])
        await page.setResult("open")
        page.logChanged(changes([action("o", ago: 5, result: "refused")]))
        #expect(page.rowIDs.isEmpty, "it does not fit any more")
    }

    @Test func newActionsWaitBehindThePillWhileTheListIsScrolled() async {
        let e = engine()
        let (_, page) = await opened(e)
        await page.setAtTop(false)
        page.logChanged(changes([action("n1", ago: 2), action("n2", ago: 1)]))
        #expect(page.rowIDs == ["a3", "a2", "a1"], "the list does not move")
        #expect(page.pill == "2 new actions")
        page.logChanged(changes([action("a3", ago: 30, result: "failed")]))
        #expect(page.row("a3")?.failed == true)
        await page.showNew()
        #expect(page.rowIDs == ["n2", "n1", "a3", "a2", "a1"] && page.pill == nil)
    }

    @Test func olderPagesComeWhileNewOnesArrive() async {
        let e = engine([action("a3", ago: 30), action("a2", ago: 60)], next: "n")
        let (_, page) = await opened(e)
        e.script("agentlog_list", [.event(list([action("a2", ago: 60), action("a1", ago: 90)]))])
        page.logChanged(changes([action("new", ago: 1), action("old", ago: 500)]))
        #expect(page.rowIDs == ["new", "a3", "a2"], "an older one comes with its page")
        await page.rowAppeared("a2")
        #expect(page.rowIDs == ["new", "a3", "a2", "a1"] && !page.hasMore)
        #expect(asked(e).last?["page"] as? String == "n" && asked(e).last?["limit"] as? Int == 100)
    }

    @Test func aLateAnswerForAnEarlierFilterChangesNothing() async throws {
        let e = engine()
        let (_, page) = await opened(e)
        let latch = Latch()
        e.delay("agentlog_list", [latch])
        e.scriptEach("agentlog_list", [[.event(list([action("slow", ago: 1)]))],
                                       [.event(list([action("fast", ago: 1)]))]])
        let first = Task { await page.setKind("command") }
        try await waitUntil("asked") { asked(e).count == 2 }
        await page.setKind("web")
        #expect(page.rowIDs == ["fast"])
        latch.open()
        await first.value
        #expect(page.rowIDs == ["fast"])
    }

    @Test func typingWaitsAndASearchReadsAgainAtMostEveryFiveSeconds() async throws {
        let e = engine()
        let clock = TestClock()
        let (_, page) = await opened(e, clock)
        let typing = Task { await page.setText("make") }
        try await waitUntil("the pause") { clock.sleeping == 1 }
        #expect(asked(e).count == 1 && clock.asked.last == .milliseconds(300))
        clock.advance(0.3)
        await typing.value
        #expect(asked(e).count == 2 && asked(e).last?["text"] as? String == "make")
        page.logChanged(changes([action("n", ago: 1)]))
        try await waitUntil("read again") { asked(e).count == 3 }
        #expect(!page.rowIDs.contains("n"), "the engine decides about a search")
        e.script("agentlog_list", [.event(list([action("n", ago: 1), action("a3", ago: 30)]))])
        page.logChanged(changes([action("n", ago: 1)]))
        try await waitUntil("waiting") { clock.sleeping == 1 }
        #expect(asked(e).count == 3)
        clock.advance(5)
        try await waitUntil("the new one") { page.rowIDs.first == "n" }
        #expect(asked(e).count == 4)
    }

    @Test func theTimeWindowsFollowTheCalendarAndTheMoment() async throws {
        var zone = Calendar(identifier: .gregorian)
        zone.timeZone = TimeZone(secondsFromGMT: -13 * 3600)!
        let e = engine([])
        let clock = TestClock()
        let (_, page) = await opened(e, clock, calendar: zone)
        await page.setTime(.preset(.today))
        // At 12:00 UTC it is 23:00 of the day before in this zone, which began at 13:00 UTC.
        #expect(asked(e).last?["from"] as? String == "2026-12-23T13:00:00Z")
        #expect(asked(e).last?["to"] == nil)
        await page.setTime(.preset(.hour))
        #expect(asked(e).last?["from"] as? String == "2026-12-24T11:00:00Z")
        await page.setTime(.preset(.today))
        clock.advance(2 * 3600)
        let before = asked(e).count
        page.logChanged(changes([]))
        try await waitUntil("the new day") { asked(e).count == before + 1 }
        #expect(asked(e).last?["from"] as? String == "2026-12-24T13:00:00Z")

        await page.setTime(.at)
        #expect(asked(e).last?["from"] as? String == "2026-12-24T13:30:00Z")
        #expect(asked(e).last?["to"] as? String == "2026-12-24T14:30:00Z")
        await page.setAround(.quarter)
        #expect(asked(e).last?["from"] as? String == "2026-12-24T13:52:30Z")
        await page.setAround(.three)
        let moving = Task { await page.setMoment(now) }
        try await waitUntil("the pause") { clock.sleeping == 1 }
        clock.advance(0.3)
        await moving.value
        #expect(asked(e).last?["from"] as? String == "2026-12-24T10:30:00Z")
        #expect(asked(e).last?["to"] as? String == "2026-12-24T13:30:00Z")
        page.logChanged(changes([action("in", ago: 0), action("out", ago: -3 * 3600)]))
        #expect(page.rowIDs == ["in"])
    }

    @Test func noMoreThanTheLimitIsHeld() async {
        let e = engine([action("a3", ago: 30), action("a2", ago: 60)], next: "n")
        let log = AgentLogModel(client: e)
        let page = log.allActions
        page.limit = 3
        page.waitingLimit = 2
        await page.appeared()
        page.logChanged(changes([action("n1", ago: 2), action("n2", ago: 1)]))
        #expect(page.rowIDs == ["n2", "n1", "a3"] && page.capped)
        let before = asked(e).count
        await page.loadMore()
        #expect(asked(e).count == before, "older ones are not read")
        await page.setAtTop(false)
        page.logChanged(changes((0..<3).map { action("w\($0)", ago: 0) }))
        #expect(page.pill == AgentLogText.manyNewActions)
    }

    @Test func aClearEmptiesThePage() async {
        let e = engine()
        let (_, page) = await opened(e)
        page.logCleared()
        #expect(page.rowIDs.isEmpty && page.lines.isEmpty && page.state == .cleared)
        page.logChanged(changes([action("after", ago: 1)]))
        #expect(page.rowIDs == ["after"] && page.state == .rows)
    }

    @Test func theStates() async {
        let e = engine([])
        let (_, page) = await opened(e)
        #expect(page.state == .empty)
        await page.setKind("web")
        #expect(page.state == .nothingForFilter)
        e.script("agentlog_list", [.event(list([], next: "n", cut: true, unreadable: 2))])
        await page.setKind("command")
        #expect(page.state == .cut && page.unreadable == 2 && page.hasMore)
        e.script("agentlog_list", [.event(event(["type": "error", "request_id": "e", "code": "failed",
                                                 "message": "the log could not be read"]))])
        await page.setKind("file_read")
        #expect(page.state == .failed("the log could not be read"))
        e.script("agentlog_list", [.event(list([]))])
        await page.retry()
        #expect(page.state == .nothingForFilter)

        let none = engine([])
        none.script("agentlog_state", [.event(stateEvent(readable: []))])
        let (_, empty) = await opened(none)
        #expect(empty.state == .noAgents)
        let off = engine()
        off.script("agentlog_state", [.event(stateEvent(on: false))])
        let (_, dark) = await opened(off)
        #expect(dark.state == .logOff && asked(off).isEmpty)
    }

    @Test func saveWritesExactlyTheFilterShown() async {
        let e = engine()
        let (_, page) = await opened(e)
        await page.setProject("/work/demo")
        await page.setNeedsLook(true)
        await page.setTime(.at)
        e.script("agentlog_export", [.event(event(["type": "agentlog_exported", "request_id": "x", "count": 1204]))])
        await page.save(format: "text", to: "/tmp/log.txt")
        let sent = asked(e, "agentlog_export").last
        let listed = asked(e).last
        for key in ["project", "needs_look", "from", "to"] {
            #expect("\(sent?[key] ?? "none")" == "\(listed?[key] ?? "missing")", "\(key)")
        }
        #expect(sent?["format"] as? String == "text" && sent?["path"] as? String == "/tmp/log.txt")
        #expect(page.savedLine == "Saved 1,204 actions to log.txt.")
        e.script("agentlog_export", [.event(event(["type": "error", "request_id": "e", "code": "failed",
                                                   "message": "the file could not be written"]))])
        await page.save(format: "json", to: "/tmp/log.jsonl")
        #expect(page.savedLine == "the file could not be written")
        #expect(asked(e, "agentlog_export").last?["format"] as? String == "json")
    }

    @Test func theDetailsWalkTheRowsAndAHelperBelongsToItsSession() async {
        let e = engine([action("h", ago: 10, session: "h1", parent: "s1"), action("a1", ago: 90)])
        e.script("agentlog_step", [.event(event(["type": "agentlog_step", "request_id": "d",
                                                 "step": ["id": "h", "kind": "command"]]))])
        let (_, page) = await opened(e)
        await page.select("h")
        #expect(asked(e, "agentlog_step").last?["session"] as? String == "s1")
        #expect(page.target?.ref.session == "s1" && page.target?.id == "h")
        #expect(page.hasPreviousStep && !page.hasNextStep)
        await page.selectPrevious()
        #expect(page.selectedID == "a1" && !page.hasPreviousStep && page.hasNextStep)
        await page.selectNext()
        #expect(page.selectedID == "h")
    }

    @Test func showInTimelineReachesANearAndAFarStepAndElseChoosesItsTime() async {
        func steps(_ ids: [String], next: String = "") -> [Step] {
            var o: [String: Any] = ["type": "agentlog_steps", "request_id": "p", "more": false,
                                    "steps": ids.map { ["id": $0, "kind": "command", "time": stamp(100), "line": $0] }]
            if !next.isEmpty { o["next"] = next }
            return [.event(event(o))]
        }
        let e = engine()
        e.script("agentlog_session", [.event(event(["type": "agentlog_session", "request_id": "i",
                                                    "agent": "Claude Code", "session": "s1", "more": false,
                                                    "figures": ["actions": 3]]))])
        e.script("agentlog_lanes", [.event(event(["type": "agentlog_lanes", "request_id": "l", "lanes": [],
                                                  "more": false]))])
        e.scriptEach("agentlog_steps", [steps(["c9"], next: "n"), steps(["c5"])])
        let log = AgentLogModel(client: e)
        await log.load()
        let session = log.session
        await session.open(AgentLogSessionRef(agent: "Claude Code", session: "s1"))
        #expect(await session.reveal(step: "c9", at: now) == "c9")
        #expect(asked(e, "agentlog_steps").count == 1 && session.span == nil)
        #expect(await session.reveal(step: "c5", at: now) == "c5")
        #expect(session.span == nil, "an older page had it")
        e.scriptEach("agentlog_steps", [steps(["c0"])])
        #expect(await session.reveal(step: "c0", at: now.addingTimeInterval(-9000)) == "c0")
        #expect(session.span == AgentLogSpan(now.addingTimeInterval(-9150), now.addingTimeInterval(-8850)))
    }
}

extension AgentAllLogTests {
    @Test func aClearWhileThePageWasLeftEmptiesIt() async {
        let e = engine()
        let log = AgentLogModel(client: e, ownerCheck: FakeOwnerCheck(.approved), sleep: TestClock().sleep)
        let page = log.allActions
        await page.appeared()
        #expect(!page.rowIDs.isEmpty)
        page.disappeared()
        e.script("agentlog_clear", [.event(stateEvent())])
        e.script("agentlog_list", [.event(list([]))])
        log.askClear()
        await log.confirmClear()
        await page.appeared()
        #expect(page.rowIDs.isEmpty && page.lines.isEmpty)
    }
}
