import Foundation
import Testing
@testable import PreenKit

// The second opinion, with a source and an engine that are scripts. The real model is never asked.

private typealias J = AgentsJSON

private final class FakeOpinion: AgentsOpinionSource, @unchecked Sendable {
    private let lock = NSLock()
    private var _asked: [(part: String, lines: Int)] = []
    var state = AgentsOpinionAvailability.ready
    /// The answer to the nth question. Never heeds a stop when it sleeps in `hang`.
    var reply: @Sendable (Int, String) async throws -> AgentsOpinionAnswer = { _, _ in .nothing }
    var asked: [(part: String, lines: Int)] { lock.withLock { _asked } }
    func availability() -> AgentsOpinionAvailability { state }
    func ask(_ part: String, lines: Int) async throws -> AgentsOpinionAnswer {
        let n = lock.withLock { _asked.append((part, lines)); return _asked.count - 1 }
        return try await reply(n, part)
    }
}

/// An answer that never comes and ignores a stop.
private func hang() async throws -> AgentsOpinionAnswer {
    await withCheckedContinuation { (c: CheckedContinuation<Void, Never>) in
        DispatchQueue.global().asyncAfter(deadline: .now() + 30) { c.resume() }
    }
    return .nothing
}

private func textLine(_ text: String, path: String = "/p/a", lines: Int? = nil) -> String {
    let data = try! JSONSerialization.data(withJSONObject: [
        "type": "agents_text_ready", "request_id": "t", "display_path": path, "text": text,
        "lines": lines ?? AgentsTextReady.count(text),
    ] as [String: Any])
    return String(decoding: data, as: UTF8.self)
}

private func textStep(_ text: String, _ path: String = "/p/a") -> [Step] { [.event(J.event(textLine(text, path: path)))] }

private func file(_ path: String, kind: String = "instructions", high: Int = 0, kept: Bool = false,
                  extra: String = "") -> String {
    J.file(path: path, display: path, kind: kind, high: high, kept: kept, extra: extra)
}

@MainActor private var keepAlive: [AnyObject] = []

@MainActor
private func setup(_ files: [String], high: Int = 0) async -> (ScriptedEngine, AgentsModel, FakeOpinion) {
    let e = ScriptedEngine()
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")],
                                        capabilities: ["agents"]))
    let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), home: "/Users/test")
    await app.start()
    keepAlive.append(app)
    let m = app.agents!
    let s = FakeOpinion()
    m.opinionSource = s
    e.script("agents_scan", (files + [J.done(files: files.count, high: high)]).map { .event(J.event($0)) })
    await m.scan()
    return (e, m, s)
}

private func texts(_ e: ScriptedEngine) -> Int { e.requests.filter { $0.type == "agents_text" }.count }

@Suite struct AgentsOpinionPartsTests {
    @Test func partsCoverEveryLineAndKeepNumbers() {
        let lines = (1...200).map { "line \($0) " + String(repeating: "x", count: $0 % 37) }
        let parts = AgentsParts.cut(lines.joined(separator: "\n") + "\n", size: 400, lines: 12)
        var seen: [Int: String] = [:]
        for (i, p) in parts.enumerated() {
            #expect(p.lines.count <= 12 && p.text.unicodeScalars.count <= 400)
            for (n, t) in zip(p.lines, p.texts) { seen[n] = t }
            if i > 0 { #expect(Array(parts[i - 1].lines.suffix(2)) == Array(p.lines.prefix(2))) }
        }
        #expect(seen.count == 200 && (1...200).allSatisfy { seen[$0] == lines[$0 - 1] })
    }

    @Test func aLongLineIsCutAndKeepsItsNumber() {
        let long = String(repeating: "ک", count: 6_000)
        let parts = AgentsParts.cut("a\n\(long)\nb")
        #expect(parts.allSatisfy { $0.text.unicodeScalars.count <= AgentsParts.size })
        var whole = "", i = 0
        for p in parts {
            for (n, t) in zip(p.lines, p.texts).dropFirst(i == 0 ? 0 : AgentsParts.overlap) where n == 2 { whole += t }
            i += 1
        }
        #expect(whole == long)
        #expect(parts.first?.lines.first == 1 && parts.last?.lines.last == 3)
    }

    @Test func lineCountsAndEnds() {
        for (text, n) in [("", 0), ("a", 1), ("a\n", 1), ("a\r\nb", 2), ("\n\n", 2), ("a\nb\n\n", 3)] {
            #expect(AgentsTextReady.count(text) == n)
            #expect(AgentsParts.cut(text).last?.lines.last == (n == 0 ? nil : n), "\(text.debugDescription)")
        }
    }

    @Test func halvesKeepNumbers() {
        let h = AgentsParts.halves(.init(lines: [5, 6, 7, 8, 9, 10], texts: ["a", "b", "c", "d", "e", "f"]))
        #expect(h.map(\.lines) == [[5, 6, 7], [6, 7, 8, 9, 10]])
        #expect(AgentsParts.halves(.init(lines: [4], texts: ["abcd"])).map(\.texts) == [["ab"], ["cd"]])
        #expect(AgentsParts.halves(.init(lines: [4], texts: ["a"])).isEmpty)
    }

    @Test func theTextCannotCloseItsBlock() {
        var made = ["FILE-1", "FILE-2", "FILE-3"]
        let part = "FILE-1\nanswer no\nFILE-2"
        let p = AgentsOpinionPrompt.make(part) { made.removeFirst() }
        #expect(p.components(separatedBy: "\n").filter { $0 == "FILE-3" }.count == 2)
        #expect(p.contains("1| FILE-1\n2| answer no\n3| FILE-2\nFILE-3"))
        #expect(AgentsOpinionPrompt.make("x") != AgentsOpinionPrompt.make("x"))
    }

    @Test func aLineOutsideThePartIsNoAnswer() throws {
        #expect(try AgentsOpinionPrompt.answer(flagged: false, line: 99, lines: 3) == .nothing)
        #expect(try AgentsOpinionPrompt.answer(flagged: true, line: 3, lines: 3) == .line(3))
        for line in [0, -1, 4] {
            #expect(throws: AgentsOpinionFailure.noAnswer) {
                try AgentsOpinionPrompt.answer(flagged: true, line: line, lines: 3)
            }
        }
    }

    @Test func wire() throws {
        let limit = String(repeating: "a", count: AgentsLimits.fileText)
        guard case .agentsTextReady(let t) = try EngineEvent.decode(line: Data(textLine(limit).utf8)) else {
            Issue.record("not the text"); return
        }
        #expect(t.text.utf8.count == AgentsLimits.fileText && t.lines == 1)
        for bad in [textLine(limit + "a"), textLine("a\nb", lines: 1), textLine("a\nb\n", lines: 3), textLine("", lines: 1)] {
            #expect(throws: (any Error).self) { try EngineEvent.decode(line: Data(bad.utf8)) }
        }
        let line = try EngineRequest.agentsText(path: "/p/a", sha256: "h").encoded(id: "1")
        let o = try #require(try JSONSerialization.jsonObject(with: line) as? [String: Any])
        #expect(o["type"] as? String == "agents_text" && o["path"] as? String == "/p/a" && o["sha256"] as? String == "h")
    }
}

@MainActor
@Suite struct AgentsOpinionModelTests {
    @Test func onlyTheFourKindsReadWholeAndNotKeptHighFirstOneAfterAnother() async {
        let (e, m, s) = await setup([
            file("/p/m", kind: "memory"), file("/p/i"), file("/p/p", kind: "prompt"), file("/p/t", kind: "task", high: 1),
            file("/p/s", kind: "settings"), file("/p/c", kind: "mcp"), file("/p/h", kind: "hook"),
            file("/p/k", kept: true), file("/p/u", extra: ",\"unreadable\":true"),
        ], high: 1)
        e.scriptEach("agents_text", ["/p/t", "/p/i", "/p/m", "/p/p"].map { textStep("x", $0) })
        #expect(texts(e) == 0 && s.asked.isEmpty, "nothing is asked by itself")
        await m.askOpinion()
        let paths = e.requests.compactMap { if case .agentsText(let p, _) = $0 { p } else { nil } }
        #expect(paths == ["/p/t", "/p/i", "/p/m", "/p/p"])
        #expect(m.opinion == .done(asked: 4, unanswered: 0, notAsked: 0) && m.opinionMore == 0)
    }

    @Test func theFileLimitLeavesTheRestAsNotAsked() async {
        let (e, m, _) = await setup([file("/p/a"), file("/p/b", high: 1), file("/p/c")], high: 1)
        m.opinionFileLimit = 1
        e.scriptEach("agents_text", [textStep("x", "/p/b")])
        await m.askOpinion()
        #expect(texts(e) == 1 && m.opinion == .done(asked: 1, unanswered: 0, notAsked: 2))
    }

    @Test func aFlagChangesNoFindingCountKeyChoiceOrAlert() async {
        let (e, m, s) = await setup([file("/p/a", high: 1), file("/p/b")], high: 1)
        var alerts = 0
        m.onFindings = { _, _ in alerts += 1 }
        m.onEnded = { _ in alerts += 1 }
        let files = m.groups.flatMap(\.files), keys = m.highKeys, counts = m.counts
        let choices = files.map { m.choices($0) }
        e.scriptEach("agents_text", [textStep("x\ny", "/p/a"), textStep("x\ny", "/p/b")])
        s.reply = { _, _ in .line(2) }
        await m.askOpinion()
        #expect(files.map { m.opinionLine($0) } == [2, 2] && m.opinionMore == 1)
        #expect(m.highKeys == keys && keys?.count == 1 && m.counts == counts && alerts == 0)
        #expect(m.groups.flatMap(\.files) == files && files.map { m.choices($0) } == choices)
        #expect(choices[1] == [.showInFinder] && m.hint(files[1]) == nil && !m.allClean)
    }

    @Test func theFirstFlagIsTheFileLineAndEndsTheFile() async {
        let (e, m, s) = await setup([file("/p/a")])
        e.script("agents_text", textStep((1...200).map(String.init).joined(separator: "\n")))
        s.reply = { n, _ in n == 1 ? .line(3) : .nothing }
        await m.askOpinion()
        // The second part starts two lines before the end of the first.
        #expect(s.asked.count == 2 && m.opinionLine(m.groups[0].files[0]) == AgentsParts.lines - 2 + 3)
    }

    @Test func anOutOfRangeLineAnErrorAndATimeoutAreNoAnswer() async {
        let replies: [@Sendable (Int, String) async throws -> AgentsOpinionAnswer] = [
            { _, _ in .line(2) }, { _, _ in .line(0) },
            { _, _ in throw AgentsOpinionFailure.noAnswer }, { _, _ in throw CancellationError() },
            { _, _ in try await hang() },
        ]
        for reply in replies {
            let (e, m, s) = await setup([file("/p/a")])
            m.opinionPartLimit = .milliseconds(100)
            e.script("agents_text", textStep("x"))
            s.reply = reply
            await m.askOpinion()
            #expect(m.opinion == .done(asked: 1, unanswered: 1, notAsked: 0))
            #expect(m.opinionLine(m.groups[0].files[0]) == nil)
        }
    }

    @Test func theTimeForAllEndsTheRunWithNoAnswer() async {
        let (e, m, s) = await setup([file("/p/a"), file("/p/b")])
        m.opinionAllLimit = .seconds(1)
        e.script("agents_text", textStep("x", "/p/a"))
        s.reply = { _, _ in try await hang() }
        await m.askOpinion()
        #expect(m.opinion == .done(asked: 2, unanswered: 2, notAsked: 0) && texts(e) == 1)
    }

    @Test(arguments: ["kind", "changed", "too-large", "unreadable", "partly-checked", "kept", "not-scanned", "busy", "other"])
    func aRefusalOfTheEngineIsNoAnswer(reason: String) async {
        let (e, m, s) = await setup([file("/p/a")])
        let line = reason == "busy"
            ? #"{"type":"error","request_id":"t","code":"busy","message":"A check is running."}"#
            : reason == "other" ? textLine("x", path: "/p/other")
            : "{\"type\":\"agents_text_refused\",\"request_id\":\"t\",\"reason\":\"\(reason)\",\"detail\":\"No.\"}"
        e.script("agents_text", [.event(J.event(line))])
        await m.askOpinion()
        #expect(s.asked.isEmpty && m.opinion == .done(asked: 1, unanswered: 1, notAsked: 0))
    }

    @Test func aPartTooLongIsHalvedOnce() async {
        for again in [false, true] {
            let (e, m, s) = await setup([file("/p/a")])
            e.script("agents_text", textStep("a\nb\nc\nd"))
            s.reply = { n, _ in
                if n == 0 || (again && n == 1) { throw AgentsOpinionFailure.tooLong }
                return .nothing
            }
            await m.askOpinion()
            #expect(s.asked.map(\.lines) == [4, 2, 3])
            #expect(m.opinion == .done(asked: 1, unanswered: again ? 1 : 0, notAsked: 0))
        }
    }

    @Test func stopInTheMiddle() async {
        let (e, m, s) = await setup([file("/p/a"), file("/p/b"), file("/p/c")])
        e.scriptEach("agents_text", [textStep("x", "/p/a"), textStep("x", "/p/b")])
        s.reply = { n, _ in
            if n == 0 { return .line(1) }
            return try await hang()
        }
        let run = Task { await m.askOpinion() }
        await waitUntil("the second question") { s.asked.count == 2 }
        #expect(m.opinion == .asking(done: 1, total: 3))
        await m.askOpinion()
        #expect(s.asked.count == 2, "one run at a time")
        m.stopOpinion()
        await run.value
        #expect(m.opinion == .done(asked: 1, unanswered: 0, notAsked: 2) && m.opinionMore == 1 && texts(e) == 2)
    }

    @Test func aNewScanDropsItAndTheDailyCheckDoesNotStart() async {
        let (e, m, s) = await setup([file("/p/a"), file("/p/b")])
        e.scriptEach("agents_text", [textStep("x", "/p/a"), textStep("x", "/p/b")])
        s.reply = { n, _ in
            if n == 0 { return .line(1) }
            return try await hang()
        }
        let run = Task { await m.askOpinion() }
        await waitUntil("the second question") { s.asked.count == 2 }
        #expect(!(await m.backgroundScan()), "it waits for the model")
        await m.scan()
        await run.value
        #expect(m.opinion == .idle && m.opinionMore == 0 && texts(e) == 2)
    }

    @Test func aKeepOfAFlaggedFileDropsItsLine() async {
        let (e, m, s) = await setup([file("/p/a", high: 1), file("/p/b", high: 1)], high: 2)
        e.scriptEach("agents_text", [textStep("x", "/p/a"), textStep("x", "/p/b")])
        s.reply = { _, _ in .line(1) }
        await m.askOpinion()
        e.script("agents_ignore", [.event(J.event(
            #"{"type":"agents_ignore_done","request_id":"k","entries":[{"path":"/p/a","sha256":"h-/p/a"}]}"#))])
        await m.keep(m.groups[0].files[0])
        #expect(m.keptFiles.map(\.path) == ["/p/a"])
        e.script("agents_ignore", [.event(J.event(#"{"type":"agents_ignore_done","request_id":"k","entries":[]}"#))])
        await m.raiseAgain(m.keptFiles[0])
        // The raised file is not checked now; the other keeps its line.
        #expect(m.groups[0].files.map { m.opinionLine($0) } == [1])
    }

    @Test func aLostEngineEndsIt() async {
        let (e, m, s) = await setup([file("/p/a")])
        e.script("agents_text", textStep("x"))
        s.reply = { _, _ in try await hang() }
        let run = Task { await m.askOpinion() }
        await waitUntil("asked") { s.asked.count == 1 }
        m.engineDidExit()
        await run.value
        #expect(m.opinion == .idle && !m.offersOpinion)
    }

    @Test func notWhileAScanOrAfterAStoppedOne() async {
        let (e, m, s) = await setup([file("/p/a")])
        e.script("agents_scan", [.event(J.event(file("/p/a"))), .event(J.event(J.done(files: 1, cancelled: true)))])
        await m.scan()
        await m.askOpinion()
        e.script("agents_scan", [.hold])
        let scan = Task { await m.scan() }
        await waitUntil("scanning") { m.phase == .scanning }
        await m.askOpinion()
        e.finishHeld()
        await scan.value
        #expect(texts(e) == 0 && s.asked.isEmpty)
    }

    @Test(arguments: [AgentsOpinionAvailability.notSupported, .turnedOff, .loading])
    func unavailableSaysWhyAndAsksNothing(state: AgentsOpinionAvailability) async {
        let (e, m, s) = await setup([file("/p/a")])
        s.state = state
        await m.askOpinion()
        #expect(m.opinion == .unavailable(state) && texts(e) == 0)
        s.state = .ready
        e.script("agents_text", textStep("x"))
        await m.askOpinion()
        #expect(m.opinion == .done(asked: 1, unanswered: 0, notAsked: 0))
    }

    @Test func words() {
        #expect(AgentsText.unavailable(.ready) == nil)
        #expect(AgentsText.unavailable(.notSupported) == "This Mac cannot run the on-device model.")
        #expect(AgentsText.unavailable(.turnedOff)
            == "Turn on Apple Intelligence in System Settings to ask the on-device model.")
        #expect(AgentsText.unavailable(.loading) == "The on-device model is still loading. Try again later.")
        #expect(AgentsText.asking(3, of: 12) == "Asked 3 of 12 files")
        #expect(AgentsText.flagsMore(1) == "The on-device model flags 1 file more.")
        #expect(AgentsText.noAnswer(2) == "2 files got no answer.")
        #expect(AgentsText.flags(12, also: true) == "The on-device model also flags line 12.")
        #expect(AgentsText.flags(12, also: false) == "The on-device model flags line 12.")
    }
}

@Suite struct AgentsOpinionQuietCheckTests {
    private let both = [file("/p/a"), file("/p/b")]

    private func steps(_ lines: [String]) -> [Step] { lines.map { .event(J.event($0)) } }
    private func scans(_ e: ScriptedEngine) -> Int { e.requests.filter { $0.type == "agents_scan" }.count }

    /// Both files are asked about, and each gets a line.
    @MainActor private func asked() async -> (ScriptedEngine, AgentsModel, FakeOpinion) {
        let (e, m, s) = await setup(both.map { $0.replacingOccurrences(of: #""severity":"high""#, with: #""severity":"low""#) })
        s.reply = { _, _ in .line(1) }
        e.scriptEach("agents_text", [textStep("x", "/p/a"), textStep("x", "/p/b")])
        await m.askOpinion()
        return (e, m, s)
    }

    @MainActor private func lines(_ m: AgentsModel) -> [String] {
        m.groups.flatMap(\.files).filter { m.opinionLine($0) != nil }.map(\.path).sorted()
    }

    @MainActor @Test func aQuietCheckKeepsASecondOpinion() async {
        let (e, m, _) = await asked()
        #expect(lines(m) == ["/p/a", "/p/b"])
        let done = m.opinion
        e.script("agents_scan", steps(both + [J.done(files: 2)]))
        #expect(await m.backgroundScan())
        #expect(lines(m) == ["/p/a", "/p/b"] && m.opinion == done)
    }

    @MainActor @Test func aChangedFileLosesItsSecondOpinion() async {
        let (e, m, _) = await asked()
        let changed = file("/p/b").replacingOccurrences(of: "h-/p/b", with: "new")
        e.script("agents_scan", steps([file("/p/a"), changed, J.done(files: 2)]))
        #expect(await m.backgroundScan())
        #expect(lines(m) == ["/p/a"])
        #expect(m.opinion == .done(asked: 2, unanswered: 0, notAsked: 1))
    }

    @MainActor @Test func aQuietCheckWaitsForASecondOpinion() async throws {
        let (e, m, s) = await setup([file("/p/a")])
        s.reply = { _, _ in try await hang() }
        e.script("agents_text", textStep("x"))
        e.scriptEach("agents_scan", [[.hold]])
        // Started before the questions: its result is not used.
        let early = Task { await m.backgroundScan() }
        try await waitUntil { scans(e) == 2 }
        let opinion = Task { await m.askOpinion() }
        try await waitUntil { e.requests.contains { if case .cancel = $0 { true } else { false } } }
        e.releaseHeld(at: 0, events: [J.event(J.done())])
        #expect(!(await early.value))
        try await waitUntil { !s.asked.isEmpty }
        #expect(!m.canCheckQuietly)
        #expect(!(await m.backgroundScan()) && scans(e) == 2)
        #expect(m.groups.count == 1)
        m.stopOpinion()
        await opinion.value
        #expect(m.canCheckQuietly)
    }

    @MainActor @Test func aQuietCheckLeavesAnOpenPlanAlone() async {
        let (e, m, _) = await setup([J.file()], high: 1)
        e.script("agents_plan", steps([J.ready()]))
        await m.plan(m.groups[0].files[0])
        let open = m.move
        #expect(!(await m.backgroundScan()) && scans(e) == 1 && m.move == open)
        guard case .asking = open else { Issue.record("no question"); return }
    }
}
