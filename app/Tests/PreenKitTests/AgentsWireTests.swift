import Foundation
import Testing
@testable import PreenKit

/// Lines as core/serve/agents.go writes them.
enum AgentsJSON {
    static let finding = #"{"rule_id":"send","kind":"instructions","severity":"high","reason":"It sends files to a server.","line":3,"excerpt":"curl -d @x","json_path":"a.b","in_file":true}"#

    static func file(path: String = "/Users/test/code/app/AGENTS.md", display: String = "~/code/app/AGENTS.md",
                     agent: String = "Codex", kind: String = "instructions", high: Int = 1, medium: Int = 0,
                     low: Int = 0, kept: Bool = false, extra: String = "") -> String {
        let findings = high + medium + low > 0
            ? "[{\"rule_id\":\"r\",\"kind\":\"k\",\"severity\":\"\(high > 0 ? "high" : medium > 0 ? "medium" : "low")\",\"reason\":\"Why.\",\"line\":1,\"excerpt\":\"x\"}]"
            : "[]"
        return "{\"type\":\"agents_file\",\"request_id\":\"a\",\"agent\":\"\(agent)\",\"kind\":\"\(kind)\",\"path\":\"\(path)\",\"display_path\":\"\(display)\",\"size\":12,\"modified\":\"2026-12-01T10:20:30.123456789+01:00\",\"sha256\":\"h-\(path)\",\"kept\":\(kept),\"findings\":\(findings),\"high\":\(high),\"medium\":\(medium),\"low\":\(low)\(extra)}"
    }

    static func job(kind: String, path: String = "", display: String = "", key: String = "", findings: Int = 1,
                    extra: String = "") -> String {
        let list = Array(repeating: finding, count: findings).joined(separator: ",")
        return "{\"type\":\"agents_job\",\"request_id\":\"a\",\"kind\":\"\(kind)\",\"agent\":\"Claude Code\",\"path\":\"\(path)\",\"display_path\":\"\(display)\",\"sha256\":\"h-\(path)\",\"key\":\"\(key)\",\"when\":\"every day\",\"command\":\"claude -p\",\"starts_agent\":true,\"starts_script\":false,\"kept\":false,\"findings\":[\(list)]\(extra)}"
    }

    static func done(files: Int = 0, jobs: Int = 0, high: Int = 0, medium: Int = 0, low: Int = 0, tooLarge: Int = 0,
                     unreadable: Int = 0, incomplete: Int = 0, truncated: Bool = false, cancelled: Bool = false,
                     jobsNotChecked: Int = 0) -> String {
        "{\"type\":\"agents_scan_done\",\"request_id\":\"a\",\"files\":\(files),\"kept\":0,\"high\":\(high),\"medium\":\(medium),\"low\":\(low),\"not_checked\":{\"too_large\":\(tooLarge),\"unreadable\":\(unreadable),\"incomplete\":\(incomplete)},\"truncated\":\(truncated),\"cancelled\":\(cancelled),\"rules_version\":4,\"jobs\":\(jobs),\"jobs_not_checked\":\(jobsNotChecked)}"
    }

    static func ready(display: String = "~/code/app/AGENTS.md") -> String {
        "{\"type\":\"agents_plan_ready\",\"request_id\":\"e\",\"plan_id\":\"p1\",\"display_path\":\"\(display)\",\"agent\":\"Codex\",\"size\":12,\"modified\":\"2026-12-01T10:20:30Z\"}"
    }

    static func refused(_ reason: String, _ detail: String) -> String {
        "{\"type\":\"agents_plan_refused\",\"request_id\":\"e\",\"reason\":\"\(reason)\",\"detail\":\"\(detail)\"}"
    }

    static func ran(_ state: String, reason: String = "", detail: String = "") -> String {
        "{\"type\":\"agents_execute_done\",\"request_id\":\"f\",\"state\":\"\(state)\",\"reason\":\"\(reason)\",\"detail\":\"\(detail)\"}"
    }

    static func ignored(_ entries: String) -> String {
        "{\"type\":\"agents_ignore_done\",\"request_id\":\"b\",\"entries\":[\(entries)]}"
    }

    static func event(_ json: String) -> EngineEvent {
        do { return try EngineEvent.decode(line: Data(json.utf8)) } catch {
            Issue.record("the sample does not decode: \(error)")
            return .unknown(type: "bad", requestID: "")
        }
    }
}

private func refuses(_ json: String, sourceLocation: SourceLocation = #_sourceLocation) {
    #expect(throws: (any Error).self, sourceLocation: sourceLocation) { try EngineEvent.decode(line: Data(json.utf8)) }
}

@Suite struct AgentsWireTests {
    @Test func everyEventDecodes() {
        guard case .agentsFile(let f) = AgentsJSON.event(AgentsJSON.file()),
              case .agentsJob(let j) = AgentsJSON.event(AgentsJSON.job(kind: "cron", key: "cron:ab")),
              case .agentsScanDone(let d) = AgentsJSON.event(AgentsJSON.done(files: 1, jobs: 1, high: 1)),
              case .agentsPlanReady(let p) = AgentsJSON.event(AgentsJSON.ready()),
              case .agentsPlanRefused(let r) = AgentsJSON.event(AgentsJSON.refused("kept", "You keep it.")),
              case .agentsExecuteDone(let x) = AgentsJSON.event(AgentsJSON.ran("would_move")),
              case .agentsIgnoreDone(let i) = AgentsJSON.event(AgentsJSON.ignored(
                #"{"path":"/a","display_path":"/a","sha256":"h"},{"key":"cron:ab"}"#))
        else { Issue.record("an event decoded as another kind"); return }
        #expect(f.agent == "Codex" && f.size == 12 && f.modified != nil && f.findings.first?.severity == .high)
        #expect(j.kind == .cron && j.key == "cron:ab" && j.findings.first?.inFile == true)
        #expect(d.complete && !d.nothingFound && d.rulesVersion == 4)
        #expect(p.planID == "p1" && r.reason == "kept" && x.state == .wouldMove && i.entries.count == 2)
        #expect(!EngineEvent.agentsFile(f).isTerminal && !EngineEvent.agentsJob(j).isTerminal)
        #expect(EngineEvent.agentsScanDone(d).isTerminal && EngineEvent.agentsIgnoreDone(i).isTerminal)
    }

    @Test func theZeroTimeIsNoTime() {
        let json = AgentsJSON.file().replacingOccurrences(of: "2026-12-01T10:20:30.123456789+01:00", with: "0001-01-01T00:00:00Z")
        guard case .agentsFile(let f) = AgentsJSON.event(json) else { Issue.record("wrong event"); return }
        #expect(f.modified == nil)
    }

    @Test func malformedEventsAreRefused() {
        refuses(AgentsJSON.file().replacingOccurrences(of: "\"severity\":\"high\"", with: "\"severity\":\"dire\""))
        refuses(AgentsJSON.file().replacingOccurrences(of: "\"display_path\"", with: "\"other\""))
        refuses(AgentsJSON.file().replacingOccurrences(of: "\"size\":12", with: "\"size\":-1"))
        refuses(AgentsJSON.file().replacingOccurrences(of: "2026-12-01T10:20:30.123456789+01:00", with: "yesterday"))
        refuses(AgentsJSON.file(display: String(repeating: "a", count: AgentsLimits.text + 1)))
        refuses(AgentsJSON.job(kind: "timer"))
        refuses(AgentsJSON.job(kind: "cron", findings: AgentsLimits.findings + 1))
        refuses(AgentsJSON.done().replacingOccurrences(of: "\"truncated\":false,", with: ""))
        refuses(AgentsJSON.done().replacingOccurrences(of: "\"files\":0", with: "\"files\":\"0\""))
        refuses(AgentsJSON.ran("deleted"))
        refuses(AgentsJSON.ready().replacingOccurrences(of: "\"p1\"", with: "\"\""))
        refuses(AgentsJSON.ignored(#"{"path":"/a"}"#))
    }

    @Test func requestsEncodeAsTheEngineReadsThem() throws {
        func object(_ r: EngineRequest) throws -> NSDictionary {
            try #require(try JSONSerialization.jsonObject(with: r.encoded(id: "1")) as? NSDictionary)
        }
        #expect(try object(.agentsScan(projects: ["/p"])) == ["type": "agents_scan", "request_id": "1", "projects": ["/p"]])
        #expect(try object(.agentsIgnore(action: .raise, entry: .init(key: "cron:a")))
            == ["type": "agents_ignore", "request_id": "1", "action": "remove", "key": "cron:a"])
        #expect(try object(.agentsIgnore(action: .add, entry: .init(path: "/a", displayPath: "shown", sha256: "h")))
            == ["type": "agents_ignore", "request_id": "1", "action": "add", "path": "/a", "sha256": "h"])
        #expect(try object(.agentsPlan(path: "/a", sha256: "h")) == ["type": "agents_plan", "request_id": "1", "path": "/a", "sha256": "h"])
        // dry_run is always written: the engine refuses a run without it.
        #expect(try object(.agentsExecute(plan: "p", dryRun: false))
            == ["type": "agents_execute", "request_id": "1", "plan_id": "p", "dry_run": false])
    }

    @Test func theClientAsksOnlyAnEngineThatListsTheCapability() async throws {
        let fake = try FakeEngine(arms: FakeEngine.helloOK)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        await #expect(throws: EngineError.self) { _ = try await client.agentsScan(projects: []) }
        await #expect(throws: EngineError.self) { _ = try await client.agentsExecute(plan: "p", dryRun: false) }
        try await stop(client)
    }

    @Test func aMalformedLineEndsTheCallWithAFault() async throws {
        let fake = try FakeEngine(arms: #"""
        hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"fake","capabilities":["agents"]}\n' "$id";;
        agents_scan) printf '{"type":"agents_scan_done","request_id":"%s","files":0}\n' "$id";;
        """#)
        defer { fake.cleanup() }
        let client = fake.client()
        try await hello(client)
        let call = try await client.agentsScan(projects: [])
        await #expect(throws: EngineError.self) { _ = try await collect(call) }
        try await stop(client)
    }
}

@Suite struct AgentsWatchWireTests {
    @Test func aDoneEventWithAndWithoutWatch() throws {
        func done(_ line: String) throws -> AgentsScanDone {
            try JSONDecoder().decode(AgentsScanDone.self, from: Data(line.utf8))
        }
        #expect(try done(AgentsJSON.done()).watch == nil)
        let line = AgentsJSON.done().dropLast()
            + #","watch":["/h/.codex"],"watch_files":["/h/.claude.json"],"watch_cut":true,"watch_match":{"home":["/h/.claude.json"],"projects":["/h/p"],"inside":["AGENTS.md"],"skip":["vendor"]}}"#
        #expect(try done(String(line)).watch == AgentsWatch(
            folders: ["/h/.codex"], files: ["/h/.claude.json"], cut: true, home: ["/h/.claude.json"],
            projects: ["/h/p"], inside: ["AGENTS.md"], skip: ["vendor"]))
        #expect(throws: DecodingError.self) { try done(line.replacingOccurrences(of: #""/h/.codex""#, with: #""rel""#)) }
    }
}
