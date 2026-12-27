import Foundation
import Testing
@testable import PreenKit

// Holding the files of a session against a script with invented files. Nothing on disk is touched.

private let key = AgentControlKey(agent: "Claude Code", session: "s1")

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

private func file(_ id: String, _ state: String = "made", kind: String = "script", can: Bool = true,
                  ticked: Bool = true, size: Int = 100, reason: String = "") -> [String: Any] {
    ["id": id, "path": "/Users/test/shop/\(id).sh", "name": "\(id).sh", "size": size, "state": state,
     "kind": kind, "can": can, "ticked": ticked, "reason": reason]
}

private func list(_ files: [[String: Any]], plan: String = "p1", running: Bool = false, more: Bool = false,
                  expires: Date = Date(timeIntervalSinceNow: 600)) -> EngineEvent {
    var o: [String: Any] = ["type": "agentlog_hold_list", "request_id": "l", "files": files, "more": more]
    if !more {
        o["plan"] = plan; o["running"] = running
        o["expires"] = ISO8601DateFormatter().string(from: expires)
    }
    return event(o)
}

private func answer(moved: [String], failed: [(String, String)] = [], loaded: Bool = false) -> EngineEvent {
    event(["type": "agentlog_hold", "request_id": "h", "dry_run": false, "loaded_maybe": loaded,
           "moved": moved.map { ["id": $0, "path": "/Users/test/shop/\($0).sh"] },
           "failed": failed.map { ["id": $0.0, "reason": $0.1] }])
}

private func failure(_ code: String, _ message: String) -> Step {
    .event(event(["type": "error", "request_id": "h", "code": code, "message": message]))
}

private var some: [[String: Any]] { [file("a"), file("b", ticked: false), file("c", "perhaps", ticked: false),
                    file("d", "before", can: false, ticked: false, reason: "before")] }

private func engine(_ files: [[String: Any]] = some, running: Bool = false) -> ScriptedEngine {
    let e = ScriptedEngine()
    e.script("agentlog_held", [.event(event(["type": "agentlog_held", "request_id": "h", "sessions": []]))])
    e.script("agentlog_hold_list", [.event(list(files, running: running))])
    e.script("agentlog_hold", [.event(answer(moved: ["a"]))])
    e.script("agentlog_pause", [.event(event(["type": "agentlog_control", "request_id": "c", "action": "pause",
                                               "state": "paused", "counts": ["paused": 2]]))])
    return e
}

@MainActor private func setup(_ e: ScriptedEngine) -> (AgentLogModel, AgentHoldModel) {
    let log = AgentLogModel(client: e, home: "/Users/test")
    return (log, log.hold)
}

private func sent(_ e: ScriptedEngine, _ type: String) -> [EngineRequest] { e.requests.filter { $0.type == type } }

@MainActor private func soon(_ what: String, _ condition: () -> Bool) async {
    await waitUntil(what) { condition() }
}

@Suite struct AgentHoldWireTests {
    @Test func theAnswersDecodeAndUnknownValuesDoNotBreakThem() {
        var odd = file("x", "floating", kind: "spell", reason: "moon")
        odd["extra"] = 1
        odd["made"] = "2026-12-20T10:00:00.123456789Z"
        guard case .agentlogHoldList(let l) = list([odd], running: true) else { Issue.record("no list"); return }
        #expect(l.files.first?.state == "floating" && l.files.first?.kind == "spell")
        #expect(l.files.first?.made != nil && l.running && l.plan == "p1" && l.expires != nil)
        #expect(AgentHoldText.reason("moon") == "Cannot be held" && AgentHoldText.kind("spell").isEmpty)
        guard case .agentlogHold(let r) = answer(moved: ["a"], failed: [("b", "gone")], loaded: true)
        else { Issue.record("no answer"); return }
        #expect(!r.dryRun && r.loadedMaybe && r.moved.map(\.id) == ["a"] && r.failed.first?.reason == "gone")
    }

    @Test func aQuarantineEntryKeepsItsOriginAndAnUnknownOneIsAPlainEntry() throws {
        func entry(_ origin: String) throws -> ProtectQuarantineEntry {
            try JSONDecoder().decode(ProtectQuarantineEntry.self, from: Data(#"{"id":"q"\#(origin)}"#.utf8))
        }
        let ours = try entry(#","origin":{"kind":"agent","agent":"Claude Code","session":"s1"}"#)
        #expect(ours.origin == AgentQuarantineOrigin(agent: "Claude Code", session: "s1"))
        #expect(try entry("").origin == nil)
        #expect(try entry(#","origin":{"kind":"moon"}"#).origin == nil)
        #expect(try entry(#","origin":7"#).origin == nil)
    }

    @Test func theRequestsCarryIdsAndNoPath() throws {
        let run = EngineRequest.agentlogHold(plan: "p1", ids: ["a", "b"], apply: true)
        let text = String(decoding: try run.encoded(id: "9"), as: UTF8.self)
        #expect(run.type == "agentlog_hold" && text.contains(#""ids":["a","b"]"#) && !text.contains("path"))
        #expect(EngineRequest.agentlogHoldList(agent: "Claude Code", session: "s1").type == "agentlog_hold_list")
    }
}

@Suite struct AgentHoldWordTests {
    /// Every reason the engine's sources name has words of its own.
    @Test func everyReasonHasWords() throws {
        var root = URL(fileURLWithPath: #filePath)
        for _ in 0..<4 { root.deleteLastPathComponent() }
        func read(_ path: String) throws -> String {
            try String(contentsOf: root.appendingPathComponent(path), encoding: .utf8)
        }
        let dir = "core/agentlog/hold"
        let own = try FileManager.default.contentsOfDirectory(atPath: root.appendingPathComponent(dir).path)
            .filter { $0.hasSuffix(".go") && !$0.hasSuffix("_test.go") }
            .map { try read("\(dir)/\($0)") }.joined(separator: "\n")
        let sources = own + (try read("core/protect/act/hold.go"))
        var values: [String: String] = [:]
        for m in (sources + (try read("core/protect/act/act.go")))
            .matches(of: /((?:Reason|State)\w+)\s+(?:Reason\s+)?=\s+"([a-z_-]+)"/) {
            values[String(m.1)] = String(m.2)
        }
        for m in sources.matches(of: /(Reason\w+)\s+=\s+(State\w+)/) { values[String(m.1)] = values[String(m.2)] }
        let named = Set(sources.matches(of: /\bReason[A-Z]\w*/).compactMap { values[String($0.0)] })
        #expect(named.count >= 14, "the sources were not read: \(named)")
        for reason in named.sorted() {
            #expect(AgentHoldText.reason(reason) != "Cannot be held", "\(reason) has no words")
        }
    }

    @Test func theSentences() {
        #expect(AgentHoldText.held(3) == "3 files are held. They cannot start there.")
        #expect(AgentHoldText.held(1) == "1 file is held. It cannot start there.")
        #expect(AgentHoldText.hold(3) == "Hold 3 Files" && AgentHoldText.hold(1) == "Hold 1 File")
        #expect(AgentHoldText.ticked(2, of: 14) == "2 of 14 ticked")
        #expect(AgentHoldText.questionBody(2, size: 0).hasSuffix(
            "They move to the quarantine of Preen and cannot start there. You can put each back."))
        #expect(AgentHoldText.reason("before") == "Was there before")
        #expect(AgentHoldText.reason("other_volume") == "On another disk")
        #expect(AgentHoldText.reason("other-volume") == "On another disk")
        #expect(AgentHoldText.kind("startup") == "Startup item")
    }
}

@Suite(.serialized) @MainActor
struct AgentHoldModelTests {
    @Test func theEnginesTicksAndOnlyWhatCanBeHeld() async {
        let e = engine()
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        #expect(m.ticks == ["a"] && m.holdable == 3 && m.loaded)
        m.toggle("d")
        m.toggle("nothing")
        #expect(m.ticks == ["a"])
        m.tickAllMade()
        #expect(m.ticks == ["a", "b"], "a file perhaps made is not ticked by this")
        m.toggle("c"); m.toggle("a")
        #expect(m.ticks == ["b", "c"])
        #expect(!m.rows.contains { $0.id == "d" }, "the third group is closed at first")
        m.toggleNotHeld()
        #expect(m.rows.first { $0.id == "d" }?.why == "Was there before")
        #expect(m.rows.first { $0.name.hasPrefix("Perhaps") }?.folder == "A command wrote it and it was new then.")
        m.setSearch("c.sh")
        #expect(m.rows.compactMap { $0.kind == .file ? $0.id : nil } == ["c"] && m.ticks == ["b", "c"])
    }

    @Test func aStateThatIsNotKnownIsNotOffered() async {
        let e = engine([file("x", "floating")])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        m.toggle("x")
        #expect(m.ticks.isEmpty && m.holdable == 0)
    }

    @Test func holdSendsTheTickedIdsOnce() async {
        let e = engine(), latch = Latch()
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        m.toggle("c")
        await m.hold()
        #expect(sent(e, "agentlog_hold").isEmpty, "nothing was asked")
        m.ask(); m.cancel()
        await m.hold()
        #expect(sent(e, "agentlog_hold").isEmpty)
        e.delay("agentlog_hold", [latch])
        m.ask()
        let first = Task { await m.hold() }
        await soon("sent") { sent(e, "agentlog_hold").count == 1 }
        m.ask()
        await m.hold()
        m.toggle("a")
        #expect(!m.confirming && m.ticks == ["a", "c"])
        latch.open()
        await first.value
        #expect(sent(e, "agentlog_hold") == [.agentlogHold(plan: "p1", ids: ["a", "c"], apply: true)])
        #expect(m.result?.headline == "1 file is held. It cannot start there.")
    }

    @Test func failedOnesAreNamedAndAStartupItemIsSaid() async {
        let e = engine()
        e.script("agentlog_hold", [.event(answer(moved: ["a"], failed: [("b", "changed")], loaded: true))])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        m.tickAllMade()
        m.ask()
        await m.hold()
        #expect(m.result?.failed == ["b.sh: Changed after the session last wrote it"])
        #expect(m.result?.loaded == true)
    }

    @Test(arguments: ["The plan is too old (10 minutes). Make a new one.",
                      "The plan was already run. Make a new one.",
                      "the list is not known or too old; ask for a new one"])
    func anOldPlanIsReadAgainAndNothingMoves(_ message: String) async {
        let e = engine()
        e.script("agentlog_hold", [failure("bad-request", message)])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        m.toggle("b"); m.toggle("c")
        // The new list: a is the same, b changed, c is gone, e is new and ticked by the engine.
        e.script("agentlog_hold_list", [.event(list([file("a"), file("b", "changed", can: false, ticked: false),
                                                     file("e")], plan: "p2"))])
        m.ask()
        await m.hold()
        #expect(sent(e, "agentlog_hold").count == 1, "never sent twice by itself")
        #expect(sent(e, "agentlog_hold_list").count == 2)
        #expect(m.ticks == ["a"] && m.note == AgentHoldText.stale && m.result == nil && !m.confirming)
        e.script("agentlog_hold", [.event(answer(moved: ["a"]))])
        m.ask()
        await m.hold()
        #expect(sent(e, "agentlog_hold").last == .agentlogHold(plan: "p2", ids: ["a"], apply: true))
    }

    @Test func aPlanPastItsTimeIsNotSentAtAll() async {
        let e = engine()
        e.script("agentlog_hold_list", [.event(list(some, expires: Date(timeIntervalSinceNow: -5)))])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        m.ask()
        await m.hold()
        #expect(sent(e, "agentlog_hold").isEmpty && sent(e, "agentlog_hold_list").count == 2 && m.ticks == ["a"])
    }

    @Test func aBusyEngineKeepsTheList() async {
        let e = engine()
        e.script("agentlog_hold", [failure("busy", "Preen is busy.")])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        m.ask()
        await m.hold()
        #expect(m.note == "Preen is busy." && m.ticks == ["a"] && sent(e, "agentlog_hold_list").count == 1)
    }

    @Test func leavingWhileItMovesLetsItEndAndTheResultShowsOnReturn() async {
        let e = engine(), latch = Latch()
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        e.delay("agentlog_hold", [latch])
        m.ask()
        let move = Task { await m.hold() }
        await soon("sent") { sent(e, "agentlog_hold").count == 1 }
        m.close()
        #expect(!m.shown && m.moving)
        // Another session cannot start a second action: the running one is shown.
        await m.open(AgentControlKey(agent: "Claude Code", session: "s2"))
        #expect(m.shown && m.key == key && sent(e, "agentlog_hold_list").count == 1)
        m.close()
        latch.open()
        await move.value
        #expect(!m.shown && m.result == nil)
        await m.open(key)
        #expect(m.result?.headline == "1 file is held. It cannot start there.")
        #expect(sent(e, "agentlog_hold_list").count == 1 && sent(e, "agentlog_hold").count == 1)
        m.close()
        await m.open(key)
        #expect(m.result == nil && sent(e, "agentlog_hold_list").count == 2)
    }

    @Test func aLateListIsDropped() async {
        let e = engine(), latch = Latch()
        let (log, m) = setup(e)
        defer { _ = log }
        e.delay("agentlog_hold_list", [latch])
        let first = Task { await m.open(key) }
        await soon("asked") { sent(e, "agentlog_hold_list").count == 1 }
        m.close()
        latch.open()
        await first.value
        #expect(!m.shown && !m.loaded && m.rows.isEmpty && m.ticks.isEmpty)
    }

    @Test func theEngineLostIsSaidAndTheListIsReadOnRequest() async {
        let e = engine()
        e.script("agentlog_hold", [.fail(.engineExited(EngineExit(status: 1)))])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        m.ask()
        await m.hold()
        #expect(m.result?.headline == AgentHoldText.lost && !m.moving)
        m.close()
        await m.open(key)
        m.engineDidExit()
        #expect(m.failure == EngineText.stopped && !m.loaded && !m.canHold)
        await m.readAgain()
        #expect(m.failure == nil && m.loaded && sent(e, "agentlog_hold").count == 1)
    }

    @Test func pauseFirstGoesThroughTheOneControlModel() async {
        let e = engine(running: true)
        let (log, m) = setup(e)
        defer { _ = log }
        await m.open(key)
        #expect(m.offersPause)
        e.script("agentlog_held", [.event(event(["type": "agentlog_held", "request_id": "h", "sessions": [
            ["agent": "Claude Code", "session": "s1"]]]))])
        await m.pauseFirst()
        #expect(sent(e, "agentlog_pause").count == 1 && log.control.isPaused(key, otherwise: false))
        #expect(!m.offersPause && sent(e, "agentlog_hold").isEmpty)
    }
}
