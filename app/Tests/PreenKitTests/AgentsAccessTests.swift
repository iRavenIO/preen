import Foundation
import Testing
@testable import PreenKit

// What each agent may do (`agents_access`): strict decoding, and words that never claim more than was read.

private typealias J = AgentsJSON
private let settings = "~/.claude/settings.json"

private func fact(_ permission: String, _ answer: String, file: String? = settings, scope: String = "user",
                  isDefault: Bool = false, profile: String = "") -> [String: Any] {
    var o: [String: Any] = ["permission": permission, "answer": answer]
    if let file { o["file"] = file; o["scope"] = scope }
    if isDefault { o["default"] = true }
    if !profile.isEmpty { o["profile"] = profile }
    return o
}

private func sample(agent: String = "Claude Code", commands: String = "yes", sandbox: String = "yes") -> [String: Any] {
    ["type": "agents_access", "request_id": "a", "agent": agent, "cut": false, "not_read": [String](),
     "servers": [["name": "tickets", "host": "tickets.example.com", "file": settings, "scope": "user",
                  "finding": ["id": "r", "level": "high"]]],
     "hooks": [["file": settings, "scope": "user", "count": 2, "events": ["PreToolUse", "Stop"]]],
     "permissions": [fact("commands", commands), fact("edits", "no", file: nil, isDefault: true), fact("network", "unknown", file: nil),
                     fact("sandbox", sandbox)],
     "settings": [["file": settings, "scope": "user", "allow": 3, "ask": 0, "deny": 1, "trusted_projects": 0]]]
}

private func text(_ o: [String: Any]) -> String {
    String(decoding: (try? JSONSerialization.data(withJSONObject: o)) ?? Data(), as: UTF8.self)
}

private func read(_ o: [String: Any]) throws -> AgentsAccess {
    guard case .agentsAccess(let a) = try EngineEvent.decode(line: Data(text(o).utf8)) else {
        throw CocoaError(.coderInvalidValue)
    }
    return a
}

private func refuses(_ change: (inout [String: Any]) -> Void, _ line: Int = #line) {
    var o = sample()
    change(&o)
    #expect(throws: (any Error).self, "line \(line)") { try read(o) }
}

@MainActor private var kept: [AppModel] = []

@MainActor
private func model(_ e: ScriptedEngine, caps: [String] = ["agents", "agents-access"]) async -> AgentsModel {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/test")
    await app.start()
    kept.append(app)
    return app.agents!
}

@MainActor
@Suite struct AgentsAccessTests {
    @Test func anEntryDecodesWithEveryPart() throws {
        let a = try read(sample())
        #expect(a.agent == "Claude Code" && a.servers.first?.host == "tickets.example.com" && a.servers.first?.finding == .high)
        #expect(a.hooks.first?.events == ["PreToolUse", "Stop"] && a.permissions.count == 4 && a.settings.first?.allow == 3)
        #expect(!a.incomplete && !a.nothingKnown && a.files == [settings] && a.finding(of: settings) == .high)
        #expect(!EngineEvent.agentsAccess(a).isTerminal && EngineEvent.agentsAccess(a).requestID == "a")
    }

    @Test func aMissingFieldIsRefused() {
        for key in ["agent", "servers", "hooks", "permissions", "settings", "not_read", "cut"] { refuses { $0[key] = nil } }
        func drop(_ list: String, _ field: String) {
            refuses { o in
                var rows = o[list] as? [[String: Any]] ?? []
                rows[0][field] = nil
                o[list] = rows
            }
        }
        for f in ["name", "file", "scope"] { drop("servers", f) }
        for f in ["file", "scope", "count", "events"] { drop("hooks", f) }
        for f in ["permission", "answer", "scope"] { drop("permissions", f) }
        for f in ["file", "scope", "allow", "ask", "deny", "trusted_projects"] { drop("settings", f) }
    }

    @Test func aWordThisAppDoesNotKnowIsRefused() {
        refuses { $0["agent"] = "" }
        // A permission left out would read as "no".
        refuses { $0["permissions"] = [fact("commands", "yes"), fact("edits", "no"), fact("network", "no")] }
        refuses { $0["permissions"] = AgentsPermission.allCases.map { fact($0.rawValue, "perhaps") } }
        refuses { $0["permissions"] = AgentsPermission.allCases.map { fact($0.rawValue, "yes", scope: "planet") } }
        refuses { $0["permissions"] = AgentsPermission.allCases.map { fact($0.rawValue, "yes", file: nil) } }
        refuses { $0["not_read"] = [String(repeating: "a", count: AgentsLimits.text + 1)] }
        refuses { $0["servers"] = Array(repeating: ["name": "s", "file": "f", "scope": "user"], count: AgentsLimits.access + 1) }
    }

    @Test func anUnknownAgentIsShownByItsName() throws {
        let a = try read(sample(agent: "New\u{202E}Agent"))
        #expect(a.agent == "New<U+202E>Agent" && !a.incomplete && a.servers.count == 1)
    }

    @Test func whatCouldNotBeReadIsNeverNothing() throws {
        var o = sample()
        o["servers"] = [[String: Any]](); o["hooks"] = [[String: Any]](); o["settings"] = [[String: Any]]()
        o["permissions"] = AgentsPermission.allCases.map { fact($0.rawValue, "unknown", file: nil) }
        let whole = try read(o)
        #expect(AgentsAccessText.noServers(whole) == "No tool server in the files Preen read.")
        #expect(whole.nothingKnown && AgentsAccessText.gaps(whole).isEmpty)
        o["not_read"] = [settings, settings]
        let part = try read(o)
        #expect(part.notRead == [settings] && part.files == [settings])
        #expect(AgentsAccessText.gaps(part) == ["Preen could not read 1 file in full, so something may be missing here."])
        #expect(AgentsAccessText.noServers(part) == "Preen saw no tool server, but could not read everything.")
        #expect(AgentsAccessText.noHooks(part) == "Preen saw no hook, but could not read everything.")
        o["not_read"] = [String](); o["cut"] = true
        #expect(AgentsAccessText.gaps(try read(o)) == [AgentsAccessText.cut])
        o["cut"] = false; o["agent"] = "aider"
        #expect(try read(o).incomplete && AgentsAccessText.gaps(try read(o)) == [AgentsAccessText.formUnread])
        o["hooks"] = [["file": settings, "scope": "user", "count": 0, "events": [String](), "unknown": true]]
        #expect(AgentsAccessText.words(try read(o).hooks[0]) == "There are hooks that Preen could not read")
    }

    @Test func onlyAnAgentThatRunsAnythingNowStandsOut() throws {
        func free(_ facts: [[String: Any]]) throws -> Bool {
            var o = sample()
            o["permissions"] = facts + [fact("edits", "no"), fact("network", "no")]
            let a = try read(o)
            return a.permissions.contains(where: a.runsFreely)
        }
        #expect(try free([fact("commands", "yes"), fact("sandbox", "yes")]))
        #expect(try free([fact("commands", "yes"), fact("sandbox", "yes", file: nil, isDefault: true)]))
        #expect(try !free([fact("commands", "yes"), fact("sandbox", "no")]))
        #expect(try !free([fact("commands", "no"), fact("sandbox", "yes")]))
        #expect(try !free([fact("commands", "yes"), fact("sandbox", "unknown", file: nil)]))
        // A profile counts only when it is chosen; another project's sandbox holds nothing here.
        #expect(try !free([fact("commands", "yes", profile: "fast"), fact("commands", "no"), fact("sandbox", "yes")]))
        #expect(try free([fact("commands", "yes"), fact("sandbox", "no", file: "~/p/x", scope: "project"),
                          fact("sandbox", "yes", file: nil, isDefault: true)]))
    }

    @Test func everyAnswerHasItsWordsAndItsSource() throws {
        var seen = Set<String>()
        for p in AgentsPermission.allCases { for answer in ["yes", "no", "unknown"] {
            var o = sample()
            o["permissions"] = AgentsPermission.allCases.map { fact($0.rawValue, answer, scope: "project", profile: "fast") }
            let f = try #require(try read(o).permissions.first { $0.permission == p })
            seen.insert(AgentsAccessText.words(f))
            #expect(AgentsAccessText.source(f) == "Only with the profile fast \u{00B7} In one project \u{00B7} \(settings)")
        } }
        #expect(seen.count == 12)
        let a = try read(sample())
        #expect(AgentsAccessText.source(a.permissions[1]) == "The agent's own default" && AgentsAccessText.source(a.permissions[2]) == "")
    }

    @Test func theScanCarriesTheEntriesAndASecondOneOfAnAgentIsAFault() async {
        let e = ScriptedEngine()
        let m = await model(e)
        e.script("agents_scan", [text(sample()), text(sample(agent: "Codex")), J.done()].map { .event(J.event($0)) })
        await m.scan()
        #expect(m.phase == .results && m.offersAccess && m.access.map(\.agent) == ["Claude Code", "Codex"])
        #expect(m.accessPath(settings) == nil)
        e.script("agents_scan", [text(sample()), text(sample()), J.done()].map { .event(J.event($0)) })
        await m.scan()
        #expect(m.phase == .failed(AgentsText.fault) && m.access.isEmpty && !m.offersAccess)
    }

    @Test func aKeptFileRaisesNothing() async {
        let e = ScriptedEngine()
        let m = await model(e)
        for (isKept, level) in [(false, AgentsSeverity.high), (true, nil)] as [(Bool, AgentsSeverity?)] {
            let file = J.file(path: "/Users/test/.claude/settings.json", display: settings, kind: "settings", high: isKept ? 0 : 1, kept: isKept)
            e.script("agents_scan", [file, text(sample()), J.done(files: 1, high: isKept ? 0 : 1)].map { .event(J.event($0)) })
            await m.scan()
            #expect(m.accessFinding(m.access[0], settings) == level)
            #expect(m.accessPath(settings) == "/Users/test/.claude/settings.json")
        }
    }

    @Test func onlyAnEngineThatListsItIsAsked() async throws {
        let plain = try JSONSerialization.jsonObject(with: EngineRequest.agentsScan(projects: []).encoded(id: "1")) as? NSDictionary
        #expect(plain == ["type": "agents_scan", "request_id": "1"])
        let asks = try JSONSerialization.jsonObject(with: EngineRequest.agentsScan(projects: [], access: true).encoded(id: "1")) as? NSDictionary
        #expect(asks == ["type": "agents_scan", "request_id": "1", "access": true])
        let e = ScriptedEngine()
        let m = await model(e, caps: ["agents"])
        e.script("agents_scan", [.event(J.event(J.done()))])
        await m.scan()
        #expect(m.phase == .results && !m.offersAccess)
    }
}
