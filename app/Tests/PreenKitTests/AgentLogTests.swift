import Foundation
import Testing
@testable import PreenKit

// The agent log: its wire types, the Agents section of the sidebar and the model of the Activity page. The engine
// is a script; no real log is read and no Touch ID is asked.

private func repoRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file)
    for _ in 0..<10 {
        dir.deleteLastPathComponent()
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata").path) { return dir }
    }
    return nil
}

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

private let now = Date(timeIntervalSince1970: 1_798_113_600) // 2026-12-24T12:00:00Z

private func stamp(_ secondsAgo: TimeInterval) -> String {
    ISO8601DateFormatter().string(from: now.addingTimeInterval(-secondsAgo))
}

private func state(on: Bool = true, keep: String = "everything", size: Int = 0, noRoom: Bool = false,
                   agents: [[String: Any]] = []) -> EngineEvent {
    event(["type": "agentlog_state", "request_id": "s", "on": on, "keep": keep, "since": "2026-12-24T09:00:00Z",
           "size": size, "limit": 1 << 30, "no_room": noRoom, "full": false, "agents": agents, "gaps": [],
           "readable": ["Claude Code", "Codex", "opencode"]])
}

private func action(_ agent: String, ago: TimeInterval, target: String = "make lint", kind: String = "command",
                    result: String = "done") -> [String: Any] {
    ["id": "\(agent):\(ago)", "agent": agent, "session": "s1", "project": "/work/demo", "kind": kind, "tool": "Bash",
     "target": target, "result": result, "start": stamp(ago)]
}

private func activity(_ agents: [[String: Any]]) -> EngineEvent {
    event(["type": "agentlog_activity", "request_id": "a", "agents": agents])
}

private func row(_ agent: String, ago: TimeInterval, today: Int = 1, marked: Int = 0, high: Int = 0,
                 open: [[String: Any]] = [], target: String = "make lint") -> [String: Any] {
    ["agent": agent, "last": action(agent, ago: ago, target: target), "today": today, "marked": marked, "high": high,
     "open": open]
}

private func watch(_ state: String, error: String = "") -> EngineEvent {
    event(["type": "agentlog_watch", "request_id": "w", "state": state, "error": error])
}

private func engine(caps: [String] = ["agentlog", "agents", "protect"]) -> ScriptedEngine {
    let e = ScriptedEngine()
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "c")],
                                        capabilities: caps))
    return e
}

private func count(_ e: ScriptedEngine, _ type: String) -> Int { e.requests.filter { $0.type == type }.count }

@MainActor
private func model(_ e: ScriptedEngine, check: any OwnerCheck = NoOwnerCheck()) -> AgentLogModel {
    AgentLogModel(client: e, ownerCheck: check, now: { now })
}

@MainActor @Suite struct AgentLogWireTests {
    @Test func theRecordedStreamDecodes() throws {
        let root = try #require(repoRoot())
        let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/agentlog.out.jsonl"),
                              encoding: .utf8)
        var kinds: [String] = []
        var lists: [AgentLogList] = []
        for line in text.split(separator: "\n") {
            let ev = try EngineEvent.decode(line: Data(line.utf8))
            if case .unknown(let t, _) = ev { Issue.record("unknown type \(t)") }
            kinds.append(String(String(describing: ev).prefix { $0 != "(" }))
            if case .agentlogList(let l) = ev { lists.append(l) }
            if case .agentlogEntries(let l) = ev { #expect(l.entries.first?.by == "person" && l.entries.count == 3) }
            if case .agentlogSessions(let s) = ev { #expect(s.sessions.first?.kinds["command"] == 2) }
            if case .agentlogActivity(let a) = ev { #expect(a.agents.first?.today == 3 && a.agents.first?.last?.tool == "Read") }
            if case .agentlogExported(let x) = ev { #expect(x.count == 3) }
        }
        let four = try #require(lists.first { $0.requestID == "4" })
        #expect(four.actions.count == 2 && four.actions[0].result == "open" && four.actions[1].start != nil && !four.next.isEmpty)
        for want in ["agentlogState", "agentlogList", "agentlogEntries", "agentlogSessions", "agentlogActivity",
                     "agentlogExported", "error"] {
            #expect(kinds.contains(want), "no \(want)")
        }
    }

    @Test func wordsOfANewerEngineStillDecode() {
        var a = action("Some New Agent", ago: 1, kind: "teleport", result: "half")
        a["look"] = [["rule": "new-rule", "high": true, "why": "w"]]
        a["extra"] = ["x": 1]
        guard case .agentlogChanges(let c) = event(["type": "agentlog_changes", "request_id": "w", "actions": [a],
                                                     "reset": false, "more_news": 2]) else {
            Issue.record("not changes"); return
        }
        #expect(c.actions.first?.kind == "teleport" && c.actions.first?.result == "half")
        #expect(c.actions.first?.look.first?.rule == "new-rule")
        #expect(AgentLogText.kind("teleport").word == "Action")
        let nano = event(["type": "agentlog_state", "request_id": "s", "on": true, "keep": "brief",
                          "since": "2026-12-24T12:00:00.123456789Z"])
        guard case .agentlogState(let s) = nano else { Issue.record("not state"); return }
        #expect(s.keep == "brief" && s.since != nil)
    }

    @Test func onlySetClearAndExportChangeSomething() throws {
        let f = AgentLogFilter()
        #expect(EngineRequest.agentlogSet(on: true, keep: .actions).changesTheMac)
        #expect(EngineRequest.agentlogClear.changesTheMac)
        #expect(EngineRequest.agentlogExport(filter: f, format: "json", path: "/x").changesTheMac)
        for r: EngineRequest in [.agentlogState, .agentlogActivity, .agentlogWatch, .agentlogSessions(filter: f),
                                 .agentlogList(filter: f, limit: 50, page: ""),
                                 .agentlogEntries(session: "s", action: "", agent: "", limit: 5, page: "")] {
            #expect(!r.changesTheMac, "\(r.type)")
        }
        var filter = AgentLogFilter()
        filter.kind = "command"; filter.needsLook = true
        let data = try EngineRequest.agentlogList(filter: filter, limit: 50, page: "").encoded(id: "1")
        let o = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(o["kind"] as? String == "command" && o["needs_look"] as? Bool == true && o["limit"] as? Int == 50)
        #expect(o["page"] == nil && o["agent"] == nil && o["type"] as? String == "agentlog_list")
    }

    /// The real client: parts are joined, and the activity the watch sends does not end the watch.
    @Test func theClientKeepsTheWatchOpenAndJoinsParts() async throws {
        let fake = try FakeEngine(arms: #"""
        hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"f","capabilities":["agentlog"]}\n' "$id";;
        agentlog_watch) printf '{"type":"agentlog_activity","request_id":"%s","agents":[]}\n' "$id"
            printf '{"type":"agentlog_activity","request_id":"%s","agents":[]}\n' "$id"
            printf '{"type":"error","request_id":"%s","code":"cancelled","message":"stopped"}\n' "$id";;
        agentlog_list) printf '{"type":"agentlog_list","request_id":"%s","actions":[{"id":"1"}],"more":true}\n' "$id"
            printf '{"type":"agentlog_list","request_id":"%s","actions":[{"id":"2"}],"more":false,"next":"n"}\n' "$id";;
        """#)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let events = try await collect(try await client.agentlogWatch())
        #expect(events.count == 3 && events.last?.isError == true)
        let list = try await client.agentlogList(AgentLogFilter(), limit: 2, page: "")
        #expect(list.actions.map(\.id) == ["1", "2"] && list.next == "n")
        try await stop(client)
    }

    @Test func anEngineWithoutTheCapabilityIsNotAsked() async throws {
        let fake = try FakeEngine(arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        await #expect(throws: (any Error).self) { try await client.agentlogState() }
        try await stop(client)
    }
}

@MainActor @Suite struct AgentSectionTests {
    private func app(_ caps: [String]) async -> (AppModel, ScriptedEngine) {
        let e = engine(caps: caps)
        e.script("agentlog_state", [.event(state(on: false))])
        let app = AppModel(client: e, now: { now }, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        return (app, e)
    }

    @Test func theSidebarAndPagesFollowTheCapabilities() async {
        for (caps, section, page) in [(["protect"], false, AgentsPage.files),
                                      (["agents"], true, .files), (["agentlog"], true, .activity),
                                      (["agentlog", "agents", "protect"], true, .activity)] {
            let (app, _) = await app(caps)
            #expect(app.sidebarOrder.contains("agents") == section, "\(caps)")
            if section {
                #expect(app.chooseScreen("agents") && app.agentsSelected)
                #expect(app.shownAgentsPage == page, "\(caps)")
            }
        }
        let layout = ModuleNames.layout(available: ["protection", "agents", "developer"])
        #expect(layout.map(\.title) == ["Protection", "Agents", "For Developers"])
        #expect(ModuleNames.name(for: "agents", fallback: "") == "Agents")
    }

    @Test func aRestartedEngineGetsExactlyOneNewWatch() async {
        let e = engine()
        e.script("agentlog_state", [.event(state())])
        e.script("agentlog_activity", [.event(activity([]))])
        e.script("agentlog_watch", [.hold])
        let app = AppModel(client: e, now: { now }, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        await waitUntil("the watch") { count(e, "agentlog_watch") == 1 }
        await app.agentLog?.screenAppeared()
        await app.agentLog?.load()
        #expect(count(e, "agentlog_watch") == 1)
        let first = app.agentLog
        await app.engineExited(EngineExit(status: 1, bySignal: false, requested: false))
        #expect(first?.engineGone == true && first?.watchStarted == false)
        await app.restartEngine()
        #expect(app.agentLog !== first)
        await waitUntil("the watch again") { count(e, "agentlog_watch") == 2 }
        await app.agentLog?.screenAppeared()
        await app.agentLog?.screenAppeared()
        await waitUntil("settled") { app.agentLog?.state != nil }
        #expect(count(e, "agentlog_watch") == 2)
    }
}

@MainActor @Suite struct AgentLogModelTests {
    @Test func offStartsNoWatchUntilThePageOpens() async {
        let e = engine()
        e.script("agentlog_state", [.event(state(on: false))])
        e.script("agentlog_watch", [.hold])
        let m = model(e)
        await m.load()
        #expect(!m.isOn && !m.watchStarted && count(e, "agentlog_watch") == 0 && count(e, "agentlog_activity") == 0)
        await m.screenAppeared()
        await waitUntil("the watch") { count(e, "agentlog_watch") == 1 }
    }

    @Test func turningOnSendsTheChoiceAndReadsProgressAndActivity() async {
        let e = engine()
        e.script("agentlog_state", [.event(state(on: false))])
        let m = model(e)
        await m.load()
        m.choice = .actions
        e.script("agentlog_set", [.event(state(keep: "actions"))])
        e.script("agentlog_state", [.event(state(keep: "actions"))])
        e.script("agentlog_activity", [.event(activity([]))])
        e.script("agentlog_watch", [.hold])
        await m.turnOn()
        #expect(e.requests.contains(.agentlogSet(on: true, keep: .actions)) && m.isOn)
        await waitUntil("the watch") { count(e, "agentlog_watch") == 1 }
        e.push(event(["type": "agentlog_progress", "request_id": "w", "agent": "Codex", "files_done": 1,
                      "files_total": 4, "bytes_done": 25, "bytes_total": 100]))
        await waitUntil("progress") { m.progress != nil }
        #expect(AgentLogText.progress(agent: "Codex", done: 25, total: 100) == "Reading Codex: 25%")
        e.push(activity([row("Codex", ago: 10)]))
        await waitUntil("activity") { !m.activity.isEmpty }
        #expect(m.progress == nil && m.cards().first?.name == "Codex")
        e.push(event(["type": "agentlog_changes", "request_id": "w", "actions": [], "reset": true]))
        await waitUntil("reset") { m.resetCount == 1 }
        #expect(m.activity.isEmpty && m.changeCount == 1)
    }

    @Test func aRefusedSetStaysOffWithTheEnginesWords() async {
        let e = engine()
        e.script("agentlog_state", [.event(state(on: false))])
        let m = model(e)
        await m.load()
        e.script("agentlog_set", [.event(event(["type": "error", "request_id": "s", "code": "agentlog-failed",
                                                "message": "the agent log setting could not be changed"]))])
        await m.turnOn()
        #expect(!m.isOn && m.line == "the agent log setting could not be changed" && !m.watchStarted)
    }

    @Test func cardsOrderQuietOpenLookAndError() async {
        let e = engine()
        e.script("agentlog_state", [.event(state(agents: [
            ["name": "Codex", "unreadable": 2, "error": "the files could not be opened"],
            ["name": "Claude Code", "unreadable": 0], ["name": "opencode", "unreadable": 0]]))])
        e.script("agentlog_activity", [.event(activity([
            row("Codex", ago: 3 * 86_400, today: 0),
            row("Claude Code", ago: 500, today: 4, marked: 2, high: 1, open: [action("Claude Code", ago: 500)])]))])
        e.script("agentlog_watch", [.hold])
        let m = model(e)
        await m.load()
        let cards = m.cards()
        #expect(cards.map(\.name) == ["Claude Code", "Codex", "opencode"])
        #expect(cards[0].working && cards[0].when == "Working now" && cards[0].marked == 2 && cards[0].high == 1)
        #expect(cards[0].project == "demo" && cards[0].projectPath == "/work/demo" && cards[0].line == "Bash  make lint")
        #expect(!cards[1].working && cards[1].when == "3 days ago")
        #expect(cards[1].problem == "the files could not be opened. 2 files could not be read")
        #expect(cards[1].problemSentence == "The files could not be opened. 2 files could not be read")
        #expect(cards[2].quiet && cards[2].when == "Not used in the last 30 days" && cards[2].line.isEmpty)
    }

    @Test func recentWithoutAnOpenActionIsWorkingForTwoMinutes() async {
        let e = engine()
        e.script("agentlog_state", [.event(state())])
        e.script("agentlog_activity", [.event(activity([row("Codex", ago: 119), row("opencode", ago: 121)]))])
        e.script("agentlog_watch", [.hold])
        let m = model(e)
        await m.load()
        let cards = Dictionary(uniqueKeysWithValues: m.cards().map { ($0.name, $0) })
        #expect(cards["Codex"]?.working == true && cards["opencode"]?.when == "2 minutes ago")
    }

    private func onModel(_ check: any OwnerCheck) async -> (ScriptedEngine, AgentLogModel) {
        let e = engine()
        e.script("agentlog_state", [.event(state(size: 100))])
        e.script("agentlog_activity", [.event(activity([row("Codex", ago: 10)]))])
        e.script("agentlog_watch", [.hold])
        e.script("agentlog_clear", [.event(state(on: true))])
        let m = model(e, check: check)
        await m.load()
        return (e, m)
    }

    @Test func clearNeedsTheConfirmationAndTheOwner() async {
        let yes = FakeOwnerCheck(.approved)
        let (e, m) = await onModel(yes)
        await m.confirmClear()
        #expect(count(e, "agentlog_clear") == 0)
        m.askClear()
        #expect(m.question == .clear && count(e, "agentlog_clear") == 0)
        m.cancelQuestion()
        await m.confirmClear()
        #expect(count(e, "agentlog_clear") == 0)
        m.askClear()
        await m.confirmClear()
        #expect(count(e, "agentlog_clear") == 1 && m.activity.isEmpty && m.question == nil)
    }

    @Test func aRefusedOwnerCheckClearsNothing() async {
        for check in [FakeOwnerCheck(.refused), FakeOwnerCheck(.cancelled), FakeOwnerCheck(.unavailable)] {
            let (e, m) = await onModel(check)
            m.askClear()
            await m.confirmClear()
            #expect(count(e, "agentlog_clear") == 0 && m.line != nil && !m.activity.isEmpty)
        }
    }

    @Test func actionsOnlyAsksFirstAndEverythingDoesNot() async {
        let (e, m) = await onModel(NoOwnerCheck())
        e.script("agentlog_set", [.event(state(keep: "actions"))])
        await m.changeKeep(.actions)
        #expect(m.question == .toActions && count(e, "agentlog_set") == 0)
        await m.confirmKeepChange()
        #expect(e.requests.contains(.agentlogSet(on: true, keep: .actions)))
        e.script("agentlog_set", [.event(state())])
        e.script("agentlog_state", [.event(state(keep: "actions"))])
        await m.changeKeep(.everything)
        #expect(m.question == nil && e.requests.contains(.agentlogSet(on: true, keep: .everything)))
    }

    @Test func aBusyOrFailingWatchIsSaid() async {
        let (e, m) = await onModel(NoOwnerCheck())
        await waitUntil("the watch") { count(e, "agentlog_watch") == 1 }
        e.push(watch("busy"))
        await waitUntil("busy") { m.watchState == "busy" }
        e.push(watch("on", error: "the agent log could not be read"))
        await waitUntil("error") { !m.watchError.isEmpty }
        e.push(watch("on"))
        await waitUntil("taken back") { m.watchError.isEmpty }
    }

    @Test func agentTextStaysOneSafeShortLine() async {
        let big = String(repeating: "a", count: 1 << 20) + "END"
        let hostile = "rm\u{1B}[31m \u{202E}txt.exe\n[click](https://example.invalid) **x**"
        let line = AgentLogText.oneLine(hostile)
        #expect(!line.unicodeScalars.contains { $0.value == 0x1B || $0.value == 0x202E || $0.value == 10 })
        #expect(line.contains("[click](https://example.invalid) **x**"))
        let cut = AgentLogText.oneLine(big)
        #expect(cut.count <= AgentLogText.lineLimit && cut.hasSuffix("END") && cut.contains("…"))
        let e = engine()
        e.script("agentlog_state", [.event(state())])
        e.script("agentlog_activity", [.event(activity([row("Codex", ago: 10, target: big)]))])
        e.script("agentlog_watch", [.hold])
        let m = model(e)
        await m.load()
        #expect((m.cards().first?.line.count ?? 9999) <= AgentLogText.lineLimit)
    }

    @Test func sizesAreInTheUnitsOfTheLimits() {
        #expect(AgentLogText.amount(1 << 30) == "1 GB" && AgentLogText.amount(200 << 20) == "200 MB")
        // The line words the day in the zone of the Mac.
        let noon = Calendar.current.date(from: DateComponents(year: 2026, month: 12, day: 24, hour: 12))
        #expect(AgentLogText.stateLine(since: noon, size: 202 << 20, limit: 1 << 30, keep: "everything")
                == "On since 24 December. 202 MB of 1 GB.")
    }
}

extension AgentLogModelTests {
    @Test func aHelpersActionOpensTheSessionOnTop() async {
        let e = engine()
        var last = action("Claude Code", ago: 30)
        last["session"] = "helper-1"
        last["parent_session"] = "s1"
        e.script("agentlog_state", [.event(state())])
        e.script("agentlog_watch", [.hold])
        e.script("agentlog_activity", [.event(activity([
            ["agent": "Claude Code", "last": last, "today": 1, "open": [last]]]))])
        let m = model(e)
        await m.load()
        #expect(m.cards().first?.session == AgentLogSessionRef(agent: "Claude Code", session: "s1"))
    }
}

/// A one-shot request whose stream ends with no event.
@Suite struct AgentLogReplyTests {
    @Test func aRequestThatEndsWithNoEventBlamesTheEngineNotTheHelper() async {
        let call = EngineCall(id: "x", events: AsyncThrowingStream { $0.finish() })
        do {
            _ = try await AgentLogReply.state(of: call)
            Issue.record("an answer out of nothing")
        } catch {
            #expect(error as? EngineError == .engine(code: "no-answer", message: "Preen got no answer from the engine."))
        }
    }
}
