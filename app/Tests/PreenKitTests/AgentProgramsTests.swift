import Foundation
import Testing
@testable import PreenKit

// The page Programs and Network: its wire types, tree, words and model. No recorded stream of the engine holds
// `agentlog_programs`, so the lines here follow the form in core/serve/README.md.

private let now = Date(timeIntervalSince1970: 1_798_113_600) // 2026-12-24T12:00:00Z
private let utc = TimeZone(identifier: "UTC")!
private let ref = AgentLogSessionRef(agent: "Claude Code", session: "s1")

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

private func host(_ name: String = "registry.example.com", _ address: String = "192.0.2.10",
                  port: Int = 443, programs: Int = 1) -> [String: Any] {
    var o: [String: Any] = ["address": address, "port": port, "proto": "tcp", "first": stamp(90), "last": stamp(30),
                            "programs": programs]
    if !name.isEmpty { o["host"] = name }
    return o
}

private func row(_ id: String, _ name: String = "git", parent: String = "",
                 _ extra: [String: Any] = [:]) -> [String: Any] {
    var o: [String: Any] = ["id": id, "name": name, "path": "/usr/bin/" + name, "pid": 100, "start": stamp(60),
                            "end": stamp(46)]
    if !parent.isEmpty { o["parent"] = parent }
    o.merge(extra) { _, new in new }
    return o
}

private func row(_ id: String, _ extra: [String: Any]) -> [String: Any] { row(id, "git", parent: "", extra) }

private func answer(_ list: [[String: Any]], hosts: [[String: Any]] = [], more: Bool = false,
                    _ extra: [String: Any] = [:]) -> EngineEvent {
    var o: [String: Any] = ["type": "agentlog_programs", "request_id": "9", "programs": list, "hosts": hosts,
                            "source": "list", "more": more]
    o.merge(extra) { _, new in new }
    return event(o)
}

private func decoded(_ list: [[String: Any]]) -> [AgentLogProgram] {
    guard case .agentlogPrograms(let p) = answer(list) else { return [] }
    return p.programs
}

private func info(_ state: String = "ended") -> EngineEvent {
    event(["type": "agentlog_session", "request_id": "i", "agent": "Claude Code", "session": "s1", "state": state])
}

private func changes(programs: Bool) -> AgentLogChanges {
    guard case .agentlogChanges(let c) = event(["type": "agentlog_changes", "request_id": "w", "programs": programs])
    else { fatalError() }
    return c
}

private func engine(_ state: String = "ended") -> ScriptedEngine {
    let e = ScriptedEngine()
    e.script("agentlog_state", [.event(event(["type": "agentlog_state", "request_id": "s", "on": true]))])
    e.script("agentlog_watch", [.hold])
    e.script("agentlog_session", [.event(info(state))])
    e.script("agentlog_lanes", [.event(event(["type": "agentlog_lanes", "request_id": "l", "lanes": []]))])
    e.script("agentlog_steps", [.event(event(["type": "agentlog_steps", "request_id": "p", "steps": []]))])
    e.script("agentlog_programs", [.event(answer([row("a", "sh")]))])
    return e
}

private func count(_ e: ScriptedEngine) -> Int { e.requests.filter { $0.type == "agentlog_programs" }.count }

@MainActor private func soon(_ what: String, _ condition: () -> Bool) async {
    await waitUntil(what) { condition() }
}

private func pause() async { try? await Task.sleep(for: .milliseconds(30)) }

private func allOpen(_ id: String, _ depth: Int) -> Bool { true }
private func ids(_ tree: AgentProgramTree, _ f: AgentProgramFilter = AgentProgramFilter(),
                 open: (String, Int) -> Bool = allOpen) -> [String] {
    tree.lines(f, open: open).map(\.id)
}

@Suite struct AgentProgramsTreeTests {
    @Test func theAnswerDecodesAndItsPartsAreJoined() async throws {
        let e = ScriptedEngine()
        e.script("agentlog_programs", [
            .event(answer([row("a", "sh", ["args": "sh -c true", "running": true, "unlogged": true,
                                            "shared": ["s2"], "action": "c1", "more_hosts": 2,
                                            "hosts": [host()]])], more: true)),
            .event(answer([row("b", parent: "a", ["end_unknown": true])], hosts: [host(programs: 2)],
                          ["since": stamp(100), "left_out": 3, "cut": true])),
        ])
        let p = try await e.agentlogPrograms(agent: "Claude Code", session: "s1", span: nil)
        #expect(p.programs.map(\.id) == ["a", "b"] && p.programs[1].parent == "a" && p.programs[1].endUnknown)
        #expect(p.programs[0].running && p.programs[0].unlogged && p.programs[0].shared == ["s2"])
        #expect(p.programs[0].action == "c1" && p.programs[0].moreHosts == 2 && p.programs[0].hosts.first?.port == 443)
        #expect(p.hosts.first?.programs == 2 && p.leftOut == 3 && p.cut && p.since != nil && p.source == "list")
        #expect(changes(programs: true).programs && !changes(programs: false).programs)
    }

    @Test func theTreeIsOpenAlongTheWayAndKeepsTheOrder() {
        let tree = AgentProgramTree(decoded([row("a", "sh"), row("b", "npm", parent: "a"),
                                             row("c", "node", parent: "b"), row("d", "vi")]))
        #expect(ids(tree) == ["a", "b", "c", "d"])
        #expect(tree.lines(AgentProgramFilter(), open: allOpen).map(\.depth) == [0, 1, 2, 0])
        #expect(ids(tree, open: { _, depth in depth == 0 }) == ["a", "b", "d"])
        #expect(tree.parentOf("c")?.id == "b" && tree.ancestors("c") == ["b", "a"])
        // A parent that is not in the answer, or itself, leaves the program at the top.
        let odd = AgentProgramTree(decoded([row("x", parent: "x"), row("y", parent: "gone")]))
        #expect(ids(odd) == ["x", "y"])
    }

    @Test func equalFinishedChildrenAreOneLine() {
        var list = [row("a", "sh")]
        list += (1...4).map { row("g\($0)", parent: "a") }
        list += [row("r1", parent: "a", ["running": true]), row("r2", parent: "a", ["running": true]),
                 row("r3", parent: "a", ["running": true]), row("r4", parent: "a", ["running": true])]
        list += (1...3).map { row("t\($0)", "ls", parent: "a") }
        let tree = AgentProgramTree(decoded(list))
        let closed = tree.lines(AgentProgramFilter(), open: { id, _ in !id.hasPrefix("g:") })
        // Running ones stand alone, and three are not yet a row.
        #expect(closed.map(\.id) == ["a", "g:g1", "r1", "r2", "r3", "r4", "t1", "t2", "t3"])
        #expect(closed[1].kind == .group(open: false, count: 4, unlogged: 0))
        #expect(ids(tree).prefix(6) == ["a", "g:g1", "g1", "g2", "g3", "g4"])
        #expect(tree.ancestors("g3") == ["g:g1", "a"])
        // A child with children of its own is not one of many.
        let nested = AgentProgramTree(decoded([row("a", "sh")] + (1...4).map { row("g\($0)", parent: "a") }
                                              + [row("k", "less", parent: "g2")]))
        #expect(!ids(nested).contains { $0.hasPrefix("g:") })
    }

    @Test func theFiltersShowTheHitsAndTheWayToThem() {
        let tree = AgentProgramTree(decoded([
            row("a", "sh"), row("b", "npm", parent: "a", ["args": "npm install left-pad"]),
            row("c", "node", parent: "b", ["running": true, "hosts": [host()]]),
            row("d", "vi", parent: "a", ["unlogged": true]), row("e", "make", ["path": "/opt/Tools/make"]),
        ]))
        func hits(_ edit: (inout AgentProgramFilter) -> Void) -> [String] {
            var f = AgentProgramFilter()
            edit(&f)
            return ids(tree, f)
        }
        #expect(hits { $0.search = "NODE" } == ["a", "b", "c"])
        #expect(hits { $0.search = "left-pad" } == ["a", "b"])
        #expect(hits { $0.search = "opt/tools" } == ["e"])
        #expect(hits { $0.search = "registry.example" } == ["a", "b", "c"])
        #expect(hits { $0.search = "192.0.2.10" } == ["a", "b", "c"])
        #expect(hits { $0.running = true } == ["a", "b", "c"])
        #expect(hits { $0.unlogged = true } == ["a", "d"])
        #expect(hits { $0.host = AgentHostKey(decodedHost()) } == ["a", "b", "c"])
        #expect(hits { $0.search = "nothing here" }.isEmpty)
    }

    private func decodedHost() -> AgentLogHost {
        decoded([row("h", ["hosts": [host()]])])[0].hosts[0]
    }

    @Test func theWordsSayWhatIsKnown() {
        let p = decoded([row("a", "sh", ["start": stamp(14), "running": true])])[0]
        #expect(AgentLogText.programStarted(p, timeZone: utc) == "started 11:59:46")
        #expect(AgentLogText.programDuration(p, now: now) == "14s" && AgentLogText.programState(p) == "Running")
        #expect(AgentLogText.programCommand(p) == "/usr/bin/sh")
        let done = decoded([row("b", "sh", ["args": "sh\n-c\u{202E} x", "unlogged": true, "shared": ["s2"],
                                            "hosts": [host(), host("", "192.0.2.11")], "more_hosts": 1])])[0]
        #expect(AgentLogText.programCommand(done) == "sh -c x")
        #expect(AgentLogText.programDuration(done, now: now) == "14s" && AgentLogText.programState(done) == "Ended")
        #expect(AgentLogText.programVoice(done, now: now, timeZone: utc) == "sh, sh -c x, started 11:59:00, "
            + "14 seconds, Ended, Not in the agent's own log, Shared with another session, 3 hosts")
        let lost = decoded([row("c", ["end_unknown": true])])[0]
        #expect(AgentLogText.programState(lost) == "End not seen")
        #expect(AgentLogText.programDuration(lost, now: now).isEmpty)
        #expect(AgentLogText.hostName(done.hosts[1]) == "192.0.2.11" && AgentLogText.hostPort(done.hosts[1]) == "443 tcp")
        #expect(AgentLogText.programsSince(now, timeZone: utc) == "Programs are recorded since 24 Dec 12:00.")
        #expect(AgentLogText.timesOver("git", 14) == "git, 14 times")
    }

    @Test func fiveThousandProgramsTakeUnderATenthOfASecond() {
        var list = [row("root", "sh")]
        for i in 1..<5000 { list.append(row("p\(i)", "tool\(i % 7)", parent: i % 50 == 1 ? "root" : "p\(i - i % 50 + 1)")) }
        let programs = decoded(list)
        var f = AgentProgramFilter()
        f.search = "tool3"
        var shown = 0
        // Processor time of this thread: other programs on a busy Mac do not count.
        let took = (0..<3).map { _ in
            let start = clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID)
            let tree = AgentProgramTree(programs)
            shown = tree.lines(AgentProgramFilter(), open: allOpen).count + tree.lines(f, open: allOpen).count
            return Double(clock_gettime_nsec_np(CLOCK_THREAD_CPUTIME_ID) - start) / 1e6
        }.min()!
        #expect(shown > 4000)
        quick(.seconds(took / 1000), under: .milliseconds(100))
    }
}

@MainActor @Suite struct AgentProgramsModelTests {
    private func setup(_ clock: TestClock = TestClock(), _ e: ScriptedEngine = engine())
        -> (AgentLogModel, AgentSessionModel) {
        let log = AgentLogModel(client: e, now: clock.read, sleep: clock.sleep)
        return (log, log.session)
    }

    private func names(_ m: AgentSessionModel) -> [String] { m.programsPage.lines.map(\.program.name) }

    @Test func thePageReadsOnlyWhenSeenAndAtMostOnceInTenSeconds() async {
        let clock = TestClock(), e = engine()
        let (log, m) = setup(clock, e)
        defer { _ = log; m.disappeared() }
        await m.open(ref)
        #expect(count(e) == 0)
        m.show(.programs); m.programsSeen()
        await soon("first") { m.programsPage.state == .ready }
        e.script("agentlog_programs", [.event(answer([row("b", "npm")]))])
        m.logChanged(changes(programs: true))
        await soon("waiting") { clock.sleeping >= 2 }
        clock.advance(9)
        await pause()
        #expect(count(e) == 1 && names(m) == ["sh"])
        clock.advance(1.1)
        await soon("the second") { names(m) == ["npm"] }
        #expect(count(e) == 2)
        // A page that is not seen reads nothing, and coming back does not jump the line.
        m.programsHidden()
        m.logChanged(changes(programs: true))
        await pause()
        m.programsSeen()
        await pause()
        #expect(count(e) == 2)
        await soon("waiting again") { clock.sleeping >= 2 }
        clock.advance(10.1)
        await soon("the third") { count(e) == 3 }
    }

    @Test func aSessionThatWorksIsReadEveryTenSeconds() async {
        for (state, reads) in [("working", 3), ("ended", 1)] {
            let clock = TestClock(), e = engine(state)
            let (log, m) = setup(clock, e)
            defer { _ = log; m.disappeared() }
            await m.open(ref)
            m.show(.programs); m.programsSeen()
            await soon("first") { m.programsPage.state == .ready }
            for tick in 0..<2 {
                await soon("ticking") { clock.sleeping > 0 }
                clock.advance(10.1)
                if reads > 1 { await soon("tick \(tick)") { count(e) == tick + 2 } }
                await pause()
            }
            #expect(count(e) == reads, "\(state)")
        }
    }

    @Test func aLateAnswerOfAnotherSpanChangesNothing() async {
        let e = engine(), latch = Latch()
        e.delay("agentlog_programs", [latch])
        // The first request gets the old answer and is held, the second the new one.
        e.scriptEach("agentlog_programs", [[.event(answer([row("old", "old")]))], [.event(answer([row("new", "new")]))]])
        let (log, m) = setup(TestClock(), e)
        defer { _ = log; m.disappeared() }
        await m.open(ref)
        m.show(.programs); m.programsSeen()
        await soon("asked") { count(e) == 1 }
        m.programsPage.load.spanChanged(AgentLogSpan(now.addingTimeInterval(-60), now))
        await soon("the new one") { names(m) == ["new"] }
        latch.open()
        await pause()
        #expect(names(m) == ["new"])
    }

    @Test func statesNotesAndRetry() async {
        let e = engine()
        e.script("agentlog_programs", [.fail(.engine(code: "internal", message: "no"))])
        let (log, m) = setup(TestClock(), e)
        defer { _ = log; m.disappeared() }
        await m.open(ref)
        m.programsSeen()
        await soon("failed") { m.programsPage.state == .failed("no") }
        e.script("agentlog_programs", [.event(answer([], ["since": stamp(6480)]))])
        m.programsPage.load.retry()
        await soon("empty") { m.programsPage.state == .empty }
        #expect(m.programsPage.notes(timeZone: utc) == [
            "Preen looks every 2 seconds. Programs that ended sooner can be missing.",
            "Programs are recorded since 24 Dec 10:12."])
    }

    @Test func aLongTreeStartsWithTwoLevelsAndTheKeysAndTheParentOpenIt() async {
        let e = engine()
        var list = [row("a", "sh"), row("b", "npm", parent: "a"), row("c", "node", parent: "b")]
        list += (0..<200).map { row("x\($0)", "x\($0)") }
        e.script("agentlog_programs", [.event(answer(list, hosts: [host()]))])
        let (log, m) = setup(TestClock(), e)
        defer { _ = log; m.disappeared() }
        await m.open(ref)
        m.programsSeen()
        let p = m.programsPage
        await soon("ready") { p.state == .ready }
        #expect(p.lines.count == 202 && p.lines[1].open == false && p.hosts.count == 1)
        p.key(.down); p.key(.down)
        #expect(p.selected == "b")
        p.key(.right)
        #expect(p.lines.count == 203)
        p.key(.down); p.key(.left)
        #expect(p.selected == "b")
        p.key(.left)
        #expect(p.lines.count == 202)
        p.setSearch("node")
        #expect(p.lines.map(\.id) == ["a", "b", "c"])
        p.open("c")
        #expect(p.openedParent?.id == "b" && p.hasPrevious && !p.hasNext)
        p.openParent()
        #expect(p.openedID == "b")
        // The filter goes when it would hide the parent.
        p.closeDetails(); p.setSearch("")
        p.open("a"); p.openNext()
        #expect(p.openedID == "b")
        p.choose(host: AgentHostKey(p.hosts[0]))
        #expect(p.lines.isEmpty && p.chosenHost != nil)
        p.choose(host: AgentHostKey(p.hosts[0]))
        #expect(p.filter.host == nil && !p.lines.isEmpty)
        // Another session starts clean.
        p.setSearch("sh")
        await m.open(AgentLogSessionRef(agent: "Claude Code", session: "s2"))
        #expect(p.filter == AgentProgramFilter() && p.openedID == nil && p.lines.isEmpty)
    }
}

@Suite struct AgentMonitorWordsTests {
    private let utc = TimeZone(identifier: "UTC")!
    private let at = Date(timeIntervalSince1970: 36720)

    @Test func theLineSaysHowTheProgramsWereFound() {
        func line(_ source: String, _ since: Date? = nil, lost: Bool = false) -> String {
            AgentLogText.sourceLine(source, since: since, lost: lost, timeZone: utc)
        }
        #expect(line("monitor") == "Every program is recorded, also the short ones.")
        #expect(line("list") == AgentLogText.listSource)
        #expect(line("both", at) == "Since 10:12 every program is recorded; before that Preen looked every 2 seconds.")
        #expect(line("both") == AgentLogText.partSource)
    }

    @Test func aLostMonitorNeverSaysThatEveryProgramIsRecorded() {
        for source in ["monitor", "both", "list"] {
            #expect(AgentLogText.sourceLine(source, since: at, lost: true)
                    == "The monitor stopped. Preen looks every 2 seconds.")
        }
    }

    @Test func anEndWithACodeThatIsNot0IsSaid() throws {
        func program(_ json: String) throws -> AgentLogProgram {
            try JSONDecoder().decode(AgentLogProgram.self, from: Data(json.utf8))
        }
        #expect(AgentLogText.programEnd(try program(#"{"id":"a","exit":1}"#)) == "Ended with code 1")
        #expect(AgentLogText.programEnd(try program(#"{"id":"a","exit":0}"#)) == "Ended")
        #expect(AgentLogText.programEnd(try program(#"{"id":"a"}"#)) == "Ended")
    }

    @Test func theFilesTheMonitorSawAreDecodedAndWorded() throws {
        let file = try JSONDecoder().decode(
            AgentLogFile.self,
            from: Data(#"{"path":"node_modules","by_program":"npm","state":"seen_by_mac","counted":true,"changes":1204}"#.utf8))
        #expect(file.macOnly && file.counted && file.byProgram == "npm")
        #expect(AgentLogText.changedBy("npm") == "Changed by npm, not in the agent's log")
        #expect(AgentLogText.countedFolder("node_modules", 1204) == "node_modules, 1,204 changes")
        let lines = AgentFileTree([file], home: "/Users/u").lines { _, _ in true }
        #expect(lines.map(\.kind) == [.counted])
    }
}
