import Foundation
import Testing
@testable import PreenKit

// Pause, Continue and Stop against a script with invented sessions. No program is touched.

private let key = AgentControlKey(agent: "Claude Code", session: "s1")

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

private func result(_ state: String, action: String = "pause", counts: [String: Int] = [:],
                    names: [[String: Any]] = [], extra: [String: Any] = [:]) -> EngineEvent {
    var o: [String: Any] = ["type": "agentlog_control", "request_id": "c", "action": action, "state": state,
                            "counts": counts, "names": names]
    o.merge(extra) { _, new in new }
    return event(o)
}

private func parsed(_ e: EngineEvent) -> AgentLogControlResult {
    guard case .agentlogControl(let r) = e else { fatalError("not a control answer") }
    return r
}

private func said(_ e: EngineEvent, _ action: AgentControlAction = .pause,
                  titles: [String] = []) -> AgentControlAnswer {
    AgentControlText.answer(parsed(e), action: action, titles: titles)
}

private func program(_ name: String, _ outcome: String, _ reason: String = "") -> [String: Any] {
    ["name": name, "pid": 4000, "outcome": outcome, "reason": reason]
}

private func held(_ ids: [String]) -> EngineEvent {
    event(["type": "agentlog_held", "request_id": "h", "sessions": ids.map {
        ["agent": "Claude Code", "session": $0, "title": "Fix \($0)", "programs": 3, "alive": 3] as [String: Any]
    }])
}

private func engine() -> ScriptedEngine {
    let e = ScriptedEngine()
    e.script("agentlog_state", [.event(event(["type": "agentlog_state", "request_id": "s", "on": true]))])
    e.script("agentlog_watch", [.hold])
    e.script("agentlog_held", [.event(held([]))])
    e.script("agentlog_pause", [.event(result("paused", counts: ["paused": 12]))])
    e.script("agentlog_continue", [.event(result("continued", action: "continue"))])
    e.script("agentlog_stop", [.event(result("stopped", action: "stop", counts: ["ended": 10, "forced": 2]))])
    return e
}

private func sent(_ e: ScriptedEngine, _ type: String) -> Int { e.requests.filter { $0.type == type }.count }

@MainActor private func soon(_ what: String, _ condition: () -> Bool) async {
    await waitUntil(what) { condition() }
}

@Suite struct AgentControlWordTests {
    @Test func wordsThatAreNewDoNotBreakTheAnswers() {
        let r = parsed(result("melted", names: [program("x", "vanished", "moon")],
                              extra: ["reason": "weather", "something": 1]))
        #expect(r.state == "melted" && r.names.first?.outcome == "vanished")
        #expect(AgentControlText.answer(r, action: .pause).lines.first == "Preen could not tell what happened.")
        #expect(said(result("refused", extra: ["reason": "weather"])).lines == ["The session was not paused. Nothing was changed."])
        let session = event(["type": "agentlog_session", "request_id": "i", "state": "paused",
                             "control": ["pause": false, "reason": "weather"]])
        guard case .agentlogSession(let info) = session else { Issue.record("no session"); return }
        #expect(info.control?.reason == "weather" && info.state == "paused")
        guard case .agentlogChanges(let c) = event(["type": "agentlog_changes", "request_id": "w", "held": true]),
              case .agentlogHeld(let h) = held(["s1"]) else { Issue.record("no events"); return }
        #expect(c.held && h.sessions.first?.programs == 3)
    }

    @Test func whatWasDone() {
        #expect(said(result("paused", counts: ["paused": 12])).lines == ["Paused. 12 programs are held."])
        #expect(said(result("paused", counts: ["paused": 1])).lines == ["Paused. 1 program is held."])
        #expect(said(result("continued"), .resume).lines == ["Goes on."])
        let stopped = said(result("stopped", counts: ["ended": 10, "forced": 2]), .stop)
        #expect(stopped.lines == ["Stopped. 12 programs ended, 2 of them by force."])
        #expect(!stopped.warning && stopped.details.isEmpty)
        let fg = said(result("continued", extra: ["needs_fg": true]), .resume)
        #expect(fg.lines == ["Goes on.", "Type fg in its terminal to go on."] && !fg.warning)
    }

    @Test func whatWasLeftAloneNamesThreeAndCountsTheRest() {
        let names = ["a", "b", "c", "d", "e", "f", "g"].map { program($0, "spared", "app") }
            + [program("tmux", "spared", "terminal"), program("preen", "spared", "preen"),
               program("sshd", "spared", "other_user"), program("sh", "spared", "changed")]
        let a = said(result("paused", counts: ["paused": 2, "spared": 11], names: names))
        #expect(Array(a.lines.dropFirst()) == [
            "Left alone: a, b, c and 4 more (an app with its own window)",
            "Left alone: tmux (a terminal program that can hold other work)",
            "Left alone: preen (part of Preen)",
            "Left alone: sshd (another person's program)",
            "Left alone: sh (it changed meanwhile)"])
        #expect(!a.warning && a.details.count == 11)
    }

    @Test func onlyWhatFailedOrStillLivesLooksLikeAWarning() {
        let a = said(result("partly", counts: ["failed": 1], names: [program("node", "failed")]))
        #expect(a.lines == ["Not all could be paused.", "Failed: node"] && a.warning)
        let still = said(result("partly", counts: ["still_there": 1], names: [program("node", "still_there")]), .stop)
        #expect(still.lines == ["Not all could be stopped.", "Still running: node"] && still.warning)
        let more = said(result("partly", extra: ["incomplete": true]))
        #expect(more.lines.last == "Not every program may have been reached. Pause again." && !more.warning)
    }

    @Test func eachRefusalIsQuiet() {
        let words: [(String, AgentControlAction, String)] = [
            ("off", .pause, "Turn on the log to use Pause and Stop."),
            ("not_running", .pause, "This session is not running."),
            ("shared", .pause, "Two sessions fit the same program, so Preen does not know which one to pause."),
            ("shared", .stop, "Two sessions fit the same program, so Preen does not know which one to stop."),
            ("busy", .pause, "Preen is already working on this. Try again in a moment."),
            ("changed", .pause, "The program changed meanwhile, so nothing was touched."),
            ("unknown", .pause, "Preen could not tell what belongs to this session, so nothing was touched.")]
        for (reason, action, line) in words {
            let a = said(result("refused", extra: ["reason": reason]), action)
            #expect(a.lines == [line] && !a.warning, "\(reason)")
        }
        let shared = said(result("refused", extra: ["reason": "shared"]), .pause, titles: ["One", "Two\nlines"])
        #expect(shared.lines.first?.contains("“One” and “Two") == true)
        #expect(shared.lines.first?.contains("\n") == false)
    }

    @Test func theQuestionAndTheStrip() {
        #expect(AgentControlText.stopQuestion(agent: "Claude Code", count: 12)
            == "Preen ends Claude Code and the programs it started, 12 now. A program that has not ended after 5 "
            + "seconds is ended by force. This cannot be undone. Work that is not saved is lost. "
            + "The files stay as they are.")
        #expect(AgentControlText.stopQuestion(agent: "Claude Code", count: nil)
            .hasPrefix("Preen ends Claude Code and the programs it started. A program"))
        #expect(AgentControlText.heldTitle(1) == "1 session is paused")
        #expect(AgentControlText.heldTitle(5) == "5 sessions are paused")
    }

    @Test func theButtonsOfEachState() throws {
        func can(_ pause: Bool, _ reason: String = "") throws -> AgentLogCanControl {
            try JSONDecoder().decode(AgentLogCanControl.self,
                                     from: Data(#"{"pause":\#(pause),"reason":"\#(reason)"}"#.utf8))
        }
        let running = AgentControlButtons(paused: false, control: try can(true))
        #expect(running.pause && running.pauseEnabled && running.stop && !running.resume)
        let paused = AgentControlButtons(paused: true, control: try can(false, "shared"))
        #expect(paused.resume && paused.stop && !paused.pause && paused.why == nil)
        for reason in ["shared", "unknown"] {
            let b = AgentControlButtons(paused: false, control: try can(false, reason))
            #expect(b.pause && !b.pauseEnabled && !b.stop && b.why != nil, "\(reason)")
        }
        for reason in ["not_running", "off", "weather"] {
            let b = AgentControlButtons(paused: false, control: try can(false, reason))
            #expect(!b.pause && !b.stop && !b.resume, "\(reason)")
        }
        #expect(!AgentControlButtons(paused: false, control: nil).pause)
    }
}

@MainActor @Suite struct AgentControlModelTests {
    private func setup(_ e: ScriptedEngine) -> (AgentLogModel, AgentControlModel) {
        let log = AgentLogModel(client: e)
        return (log, log.control)
    }

    @Test func aSecondClickSendsNothing() async {
        let e = engine(), latch = Latch()
        let (log, m) = setup(e)
        defer { _ = log }
        e.delay("agentlog_pause", [latch])
        let first = Task { await m.pause(key) }
        await soon("sent") { sent(e, "agentlog_pause") == 1 }
        #expect(m.running[key] == .pause)
        await m.pause(key)
        await m.resume(key)
        await m.askStop(key, paused: false)
        #expect(sent(e, "agentlog_pause") == 1 && sent(e, "agentlog_continue") == 0 && m.question == nil)
        latch.open()
        await first.value
        #expect(m.running.isEmpty && m.answers[key]?.lines == ["Paused. 12 programs are held."])
    }

    @Test func anActionGoesOnWhenThePageIsLeft() async {
        let e = engine(), latch = Latch()
        let (log, m) = setup(e)
        defer { _ = log }
        e.delay("agentlog_pause", [latch])
        let first = Task { await m.pause(key) }
        await soon("sent") { sent(e, "agentlog_pause") == 1 }
        m.left(key)
        latch.open()
        await first.value
        #expect(m.answers[key] != nil)
        // Seen now: leaving again takes it away.
        m.left(key)
        #expect(m.answers[key] == nil)
    }

    @Test func aLostEngineEndsTheWaitAsksWhatIsHeldAndRepeatsNothing() async {
        let e = engine()
        e.script("agentlog_stop", [.fail(.engine(code: "gone", message: "The engine ended."))])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.askStop(key, paused: false)
        await m.confirmStop()
        #expect(m.running.isEmpty)
        #expect(m.answers[key]?.lines.first?.hasPrefix("It is not known whether this worked.") == true)
        #expect(sent(e, "agentlog_stop") == 1 && sent(e, "agentlog_held") == 1)
    }

    @Test func theWatchAsksWhatIsHeldAgain() async {
        let e = engine()
        let (log, m) = setup(e)
        defer { log.stop() }
        await log.screenAppeared()
        await soon("watching") { sent(e, "agentlog_watch") == 1 }
        e.script("agentlog_held", [.event(held(["s1"]))])
        e.push(event(["type": "agentlog_changes", "request_id": "w", "held": true]))
        await soon("held") { m.held.map(\.key) == [key] }
        #expect(m.isPaused(key, otherwise: false))
        // A read that fails keeps what was known.
        e.script("agentlog_held", [.fail(.engine(code: "x", message: "no"))])
        await m.readHeld()
        #expect(m.held.count == 1)
    }

    @Test func stopAsksFirstWithTheProgramsThatRunNow() async {
        let e = engine()
        let running: [String: Any] = ["id": "a", "name": "sh", "running": true]
        let ended: [String: Any] = ["id": "b", "name": "ls", "running": false]
        e.script("agentlog_programs", [.event(event(["type": "agentlog_programs", "request_id": "p",
                                                     "programs": [running, ended], "hosts": []]))])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.askStop(key, paused: false)
        #expect(m.question?.count == 1 && m.question?.offersPause == true)
        m.cancelStop()
        await m.confirmStop()
        #expect(sent(e, "agentlog_stop") == 0)
        await m.askStop(key, paused: false)
        await m.pauseInstead()
        #expect(sent(e, "agentlog_stop") == 0 && sent(e, "agentlog_pause") == 1)
        await m.askStop(key, paused: true)
        await m.pauseInstead()
        #expect(sent(e, "agentlog_pause") == 1)
        await m.confirmStop()
        await m.confirmStop()
        #expect(sent(e, "agentlog_stop") == 1)
    }
}

@Suite struct AgentRefusalWordTests {
    /// Every reason constant of the engine's cut has words of its own.
    @Test func everyReasonOfTheCutHasWords() throws {
        var root = URL(fileURLWithPath: #filePath)
        for _ in 0..<4 { root.deleteLastPathComponent() }
        let source = try String(contentsOf: root.appendingPathComponent("core/serve/agentlog_cut.go"), encoding: .utf8)
        let reasons = source.matches(of: /alNo\w+\s+=\s+"([a-z_]+)"/).map { String($0.1) }
        #expect(reasons.count >= 2, "the source was not read: \(reasons)")
        for reason in reasons {
            #expect(AgentControlText.refused(reason, action: .cut, titles: []) != AgentControlText.refused("no such reason", action: .cut, titles: []),
                    "\(reason) has no words")
        }
    }

    @Test func theQuestionsSayThatNothingCanBeUndone() {
        let stop = AgentControlText.stopQuestion(agent: "Claude Code", count: nil)
        #expect(stop.contains("A program that has not ended after 5 seconds is ended by force. This cannot be undone."))
        #expect(AgentLogText.clearQuestion(since: nil, size: 0).hasSuffix("This cannot be undone."))
    }
}
