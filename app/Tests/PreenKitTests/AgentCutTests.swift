import Foundation
import Testing
@testable import PreenKit

// Cutting the network of a session, against a script with invented sessions. Nothing is cut.

private let key = AgentControlKey(agent: "Claude Code", session: "s1")

private func event(_ object: [String: Any]) -> EngineEvent {
    let data = (try? JSONSerialization.data(withJSONObject: object)) ?? Data()
    do { return try EngineEvent.decode(line: data) } catch {
        Issue.record("the sample does not decode: \(error)")
        return .unknown(type: "bad", requestID: "")
    }
}

private func result(_ state: String, action: String = "cut", counts: [String: Int] = [:],
                    reason: String = "") -> EngineEvent {
    event(["type": "agentlog_control", "request_id": "c", "action": action, "state": state, "counts": counts,
           "reason": reason])
}

private func cuts(_ ids: [String], available: Bool = true, reason: String = "") -> EngineEvent {
    event(["type": "agentlog_cuts", "request_id": "n", "available": available, "reason": reason, "cuts": ids.map {
        ["agent": "Claude Code", "session": $0, "title": "Fix \($0)", "since": "2027-01-15T08:00:00Z",
         "programs": 12] as [String: Any]
    }])
}

private func canCut(_ cut: Bool, isCut: Bool = false) throws -> AgentLogCanControl {
    try JSONDecoder().decode(AgentLogCanControl.self,
                             from: Data(#"{"pause":true,"cut":\#(cut),"is_cut":\#(isCut)}"#.utf8))
}

private func engine() -> ScriptedEngine {
    let e = ScriptedEngine()
    e.script("agentlog_state", [.event(event(["type": "agentlog_state", "request_id": "s", "on": true]))])
    e.script("agentlog_watch", [.hold])
    e.script("agentlog_held", [.event(event(["type": "agentlog_held", "request_id": "h", "sessions": []]))])
    e.script("agentlog_cuts", [.event(cuts(["s1"]))])
    e.script("agentlog_cut", [.event(result("cut", counts: ["planned": 12, "cut": 12]))])
    e.script("agentlog_uncut", [.event(result("uncut", action: "uncut"))])
    e.script("agentlog_pause", [.event(result("paused", action: "pause"))])
    return e
}

private func sent(_ e: ScriptedEngine, _ type: String) -> Int { e.requests.filter { $0.type == type }.count }

@MainActor private func soon(_ what: String, _ condition: () -> Bool) async {
    await waitUntil(what) { condition() }
}

private final class NoStore: PreferenceStore, @unchecked Sendable {
    func bool(forKey key: String) -> Bool { false }
    func set(_ value: Bool, forKey key: String) {}
    func string(forKey key: String) -> String? { nil }
    func set(_ value: String?, forKey key: String) {}
}

@Suite struct AgentCutWordTests {
    @Test func theAnswersDecode() throws {
        guard case .agentlogCuts(let c) = cuts(["s1"]) else { Issue.record("no cuts"); return }
        #expect(c.available && c.cuts.first?.programs == 12 && c.cuts.first?.since != nil)
        guard case .agentlogChanges(let change) = event(["type": "agentlog_changes", "request_id": "w", "cut": true])
        else { Issue.record("no changes"); return }
        #expect(change.cut && !change.held)
        let control = try canCut(false, isCut: true)
        #expect(control.isCut && !control.cut)
    }

    @Test func theWords() {
        func said(_ e: EngineEvent, _ a: AgentControlAction) -> [String] {
            guard case .agentlogControl(let r) = e else { return [] }
            return AgentControlText.answer(r, action: a).lines
        }
        #expect(said(result("cut", counts: ["cut": 12]), .cut) == ["Its network is cut. 12 programs."])
        #expect(said(result("cut", counts: ["cut": 1]), .cut) == ["Its network is cut. 1 program."])
        #expect(said(result("uncut"), .uncut) == ["Its network is back."])
        #expect(said(result("partly", counts: ["cut": 2, "failed": 1]), .cut)
            == ["Its network is cut. 2 programs.", "Not all could be cut off."])
        #expect(said(result("refused", reason: "off"), .cut) == ["Turn on the log to cut the network."])
        #expect(said(result("refused", reason: "shared"), .cut)
            == ["Two sessions fit the same program, so Preen does not know which one to cut off."])
        #expect(said(result("refused", reason: "not_running"), .cut) == ["This session is not running."])
        #expect(AgentControlText.cutTitle(1) == "1 session has its network cut")
        #expect(AgentControlText.cutTitle(2) == "2 sessions have their network cut")
        #expect(AgentControlText.historyCut(agent: "Claude Code") == "Network cut for Claude Code")
        #expect(AgentControlText.historyCut(agent: nil) == "Network cut for an agent")
    }

    @Test func theHistoryOfTheFirewallNamesTheCut() {
        let r = NetRequest(seq: 1, at: Date(), ip: "192.0.2.1", blocked: true,
                           blockedBy: "the network of an agent was cut")
        #expect(FirewallLists.blockedByText(r, lists: []) == "Network cut for an agent")
        #expect(FirewallLists.blockedByText(r, lists: [], cutAgent: "Claude Code") == "Network cut for Claude Code")
    }

    /// The name kept with the record stands also when no cut is in force, and a
    /// name from the engine cannot break the line.
    @Test func theRecordKeepsTheNameOfTheAgent() throws {
        func read(_ extra: String) throws -> NetRequest {
            let line = #"{"seq":1,"ip":"192.0.2.1","blocked":true,"blocked_by":"the network of an agent was cut"\#(extra)}"#
            return try JSONDecoder().decode(NetRequest.self, from: Data(line.utf8))
        }
        #expect(FirewallLists.blockedByText(try read(#","blocked_agent":"Codex""#), lists: [], cutAgent: "Claude Code")
                == "Network cut for Codex")
        #expect(FirewallLists.blockedByText(try read(""), lists: []) == "Network cut for an agent")
        let hostile = try read(#","blocked_agent":"a\nb\u202e""#)
        let text = try #require(FirewallLists.blockedByText(hostile, lists: []))
        #expect(!text.contains("\n") && !text.contains("\u{202e}"))
    }
}

@MainActor @Suite struct AgentCutModelTests {
    private func setup(_ e: ScriptedEngine) -> (AgentLogModel, AgentControlModel) {
        let log = AgentLogModel(client: e)
        return (log, log.control)
    }

    @Test func oneActionAtATimeForASession() async {
        let e = engine(), latch = Latch()
        let (log, m) = setup(e)
        defer { _ = log }
        e.delay("agentlog_cut", [latch])
        let first = Task { await m.cut(key) }
        await soon("sent") { sent(e, "agentlog_cut") == 1 }
        #expect(m.running[key] == .cut)
        await m.cut(key)
        await m.uncut(key)
        await m.pause(key)
        #expect(sent(e, "agentlog_cut") == 1 && sent(e, "agentlog_uncut") == 0 && sent(e, "agentlog_pause") == 0)
        latch.open()
        await first.value
        #expect(m.running.isEmpty && m.answers[key]?.lines == ["Its network is cut. 12 programs."])
        // The cuts are read again, not what is paused.
        #expect(sent(e, "agentlog_cuts") == 1 && m.isCut(key) && m.cuts.first?.title == "Fix s1")
    }

    @Test func theChoiceIsNotShownWithoutTheFilter() async throws {
        let e = engine()
        e.script("agentlog_cuts", [.event(cuts([], available: false, reason: "no_filter"))])
        let (log, m) = setup(e)
        defer { _ = log }
        await m.readCuts()
        let (no, yes) = (try canCut(false), try canCut(true))
        #expect(!m.cutsAvailable && m.cutChoice(key, control: no) == nil)
        #expect(m.cutChoice(key, control: nil) == nil)
        #expect(m.cutChoice(key, control: yes) == .cut)
    }

    @Test func aCutSessionOffersToGiveItBack() async throws {
        let e = engine()
        let (log, m) = setup(e)
        defer { _ = log }
        // Before the list is read, the session's own page says it.
        let (cut, not) = (try canCut(false, isCut: true), try canCut(false))
        #expect(m.cutChoice(key, control: cut) == .uncut)
        await m.readCuts()
        #expect(m.cutChoice(key, control: not) == .uncut)
    }

    @Test func withoutTheHelperTheCutsStayAsLastRead() async {
        let e = engine()
        let (log, m) = setup(e)
        defer { _ = log }
        await m.readCuts()
        e.script("agentlog_cuts", [.event(cuts([], available: false, reason: "no_helper"))])
        await m.readCuts()
        #expect(m.cuts.count == 1 && !m.cutsAvailable)
        e.script("agentlog_cuts", [.event(cuts([]))])
        await m.readCuts()
        #expect(m.cuts.isEmpty && !m.isCut(key, otherwise: true))
    }

    @Test func theAgentOfACutIsNamedOnlyFromItsStartOn() async {
        let e = engine()
        let (log, m) = setup(e)
        defer { _ = log }
        await m.readCuts()
        let since = m.cuts[0].since!
        #expect(m.cutAgent(at: since.addingTimeInterval(1)) == "Claude Code")
        #expect(m.cutAgent(at: since.addingTimeInterval(-1)) == nil)
    }

    @Test func theMessageCutsAndAsksNothing() async {
        let e = engine()
        e.script("agentlog_cuts", [.event(cuts([]))])
        e.script("agentlog_session", [.event(event(["type": "agentlog_session", "request_id": "i", "title": "Fix",
                                                    "control": ["pause": true, "cut": true]]))])
        e.script("agentlog_programs", [.event(event(["type": "agentlog_programs", "request_id": "p",
                                                     "programs": []]))])
        let log = AgentLogModel(client: e)
        let warnings = AgentWarningModel(store: NoStore())
        warnings.canDraw = true
        warnings.attach(log)
        let at = ISO8601DateFormatter().string(from: Date())
        guard case .agentlogChanges(let c) = event(["type": "agentlog_changes", "request_id": "w", "actions": [[
            "id": "a1", "agent": "Claude Code", "session": "s1", "kind": "command", "result": "done", "start": at,
            "look": [["rule": "secret-sent", "high": true, "why": "x"]]]]]) else { Issue.record("not agentlog_changes"); return }
        await warnings.receive(c.actions)
        #expect(warnings.cutChoice == .cut)
        e.script("agentlog_cuts", [.event(cuts(["s1"]))])
        await warnings.toggleCut()
        #expect(sent(e, "agentlog_cut") == 1 && warnings.current?.phase == .ask)
        #expect(warnings.cutSaid == "Its network is cut. 12 programs." && warnings.cutChoice == .uncut)
    }
}

extension AgentCutWordTests {
    @Test func aCutSaysWhatItCanMissWithoutTheMonitor() {
        let more = AgentControlText.cutLine + " Without the monitor, a program that detaches at once can be missed."
        #expect(AgentControlText.cutNote(monitor: "on") == AgentControlText.cutLine)
        for monitor in ["", "off", "lost"] { #expect(AgentControlText.cutNote(monitor: monitor) == more, "\(monitor)") }
    }
}
