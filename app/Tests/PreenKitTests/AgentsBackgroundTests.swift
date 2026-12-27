import Foundation
import Testing
@testable import PreenKit

private typealias J = AgentsJSON
private let home = "/Users/test"

@MainActor private var backgroundKeep: [AnyObject] = []

private struct Rig {
    let e: ScriptedEngine
    let app: AppModel
    let m: AgentsModel
    let w: AlertWatcher
    let poster: FakeAlertPoster
    let d: MemoryPreferenceStore

}

/// Engine, app, agent model and alert watcher, joined as the app joins them.
@MainActor
private func rig() async throws -> Rig {
    let e = ScriptedEngine(), clock = MemoryClock()
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")],
                                        capabilities: ["agents", "protect"]))
    let store = MemoryPreferenceStore()
    let app = AppModel(client: e, now: { clock.date }, memoryTicker: clock, preferences: Preferences(store: store), home: home)
    await app.start()
    let poster = FakeAlertPoster()
    let w = AlertWatcher(app: app, client: e, poster: poster, store: store, ticker: clock, now: { clock.date },
                         system: FixedSystemState())
    let m = try #require(app.agents)
    w.follow(m)
    backgroundKeep.append(app); backgroundKeep.append(w)
    return Rig(e: e, app: app, m: m, w: w, poster: poster, d: store)
}

private func steps(_ lines: [String]) -> [Step] { lines.map { .event(J.event($0)) } }
private func count(_ e: ScriptedEngine, _ type: String) -> Int { e.requests.filter { $0.type == type }.count }
private func cancels(_ e: ScriptedEngine) -> Int {
    e.requests.filter { if case .cancel = $0 { true } else { false } }.count
}

private let one = [J.file(), J.done(files: 1, high: 1)]
private let other = [J.file(path: "/Users/test/code/b/AGENTS.md", display: "~/code/b/AGENTS.md"), J.done(files: 1, high: 1)]
private let nothing = [J.done()]
private let partly = [J.done(unreadable: 1)]
private let rulesMissing = [#"{"type":"error","request_id":"a","code":"agents_rules_missing","message":"m"}"#]

/// Runs one background check that is answered at once, and waits for the rules to hear of it.
@MainActor
@discardableResult
private func check(_ r: Rig, _ lines: [String]) async -> Bool {
    r.e.script("agents_scan", steps(lines))
    let ran = await r.m.backgroundScan()
    for _ in 0..<50 { await Task.yield() }
    return ran
}

@MainActor
@Suite struct AgentsBackgroundTests {
    @Test func theScreenWaitsForTheWholeResult() async throws {
        let r = try await rig()
        r.e.scriptEach("agents_scan", [[.hold]])
        let first = Task { await r.m.backgroundScan() }
        try await waitUntil { count(r.e, "agents_scan") == 1 }
        #expect(r.m.phase == .idle)
        r.e.releaseHeld(at: 0, events: one.map(J.event))
        #expect(await first.value && r.m.phase == .results && r.m.finishedAt != nil)

        r.e.scriptEach("agents_scan", [[.hold]])
        let second = Task { await r.m.backgroundScan() }
        try await waitUntil { count(r.e, "agents_scan") == 2 }
        r.e.releaseHeld(at: 1, events: [J.event(other[0])])
        await Task.yield()
        #expect(r.m.phase == .results && r.m.groups[0].files[0].displayPath == "~/code/app/AGENTS.md")
        #expect(!(await second.value), "a stream that ends early is no result")
        #expect(r.m.phase == .results && r.m.groups[0].files[0].displayPath == "~/code/app/AGENTS.md")
        #expect(await check(r, other))
        #expect(r.m.groups[0].files[0].displayPath == "~/code/b/AGENTS.md")
    }

    @Test func aFailureOrMissingRulesChangeNothingAndTellNothing() async throws {
        let r = try await rig()
        #expect(!(await check(r, rulesMissing)))
        #expect(r.m.phase == .idle && r.m.highKeys == nil && r.poster.posted.isEmpty && r.w.conditionsOn.isEmpty)
        await check(r, one)
        for bad in [rulesMissing, [#"{"type":"error","request_id":"a","code":"busy","message":"m"}"#]] {
            #expect(!(await check(r, bad)))
            #expect(r.m.phase == .results && r.m.counts?.files == 1 && r.w.conditionsOn.contains(.agentFlagged))
        }
        #expect(r.poster.posted.count == 1)
    }

    @Test func anEngineLostDuringTheCheckTellsNothing() async throws {
        let r = try await rig()
        r.e.scriptEach("agents_scan", [[.hold]])
        let bg = Task { await r.m.backgroundScan() }
        try await waitUntil { count(r.e, "agents_scan") == 1 }
        r.e.exitEngine(EngineExit(status: 1, requested: false))
        #expect(!(await bg.value) && r.m.highKeys == nil && r.poster.posted.isEmpty)
    }

    @Test func itDoesNotStartWhileAScanOrAQuestionIsOpen() async throws {
        let r = try await rig()
        r.e.scriptEach("agents_scan", [[.hold]])
        let manual = Task { await r.m.scan() }
        try await waitUntil { count(r.e, "agents_scan") == 1 }
        #expect(!(await r.m.backgroundScan()) && count(r.e, "agents_scan") == 1)
        r.e.releaseHeld(at: 0, events: one.map(J.event))
        await manual.value
        r.e.script("agents_plan", steps([J.ready()]))
        await r.m.plan(r.m.groups[0].files[0])
        #expect(!(await r.m.backgroundScan()) && count(r.e, "agents_scan") == 1)
    }

    @Test func aResultThatArrivesUnderAQuestionOnlyGivesKeys() async throws {
        let r = try await rig()
        await check(r, one)
        r.e.script("agents_plan", steps([J.ready()]))
        r.e.scriptEach("agents_scan", [[.hold]])
        let bg = Task { await r.m.backgroundScan() }
        try await waitUntil { count(r.e, "agents_scan") == 2 }
        let file = r.m.groups[0].files[0]
        let plan = Task { await r.m.plan(file) }
        try await waitUntil { cancels(r.e) == 1 }
        r.e.releaseHeld(at: 0, events: other.map(J.event))
        await plan.value
        #expect(await bg.value)
        guard case .asking = r.m.move else { Issue.record("the question is gone"); return }
        #expect(r.m.groups[0].files[0] == file)
        try await waitUntil { r.poster.posted.count == 2 }
    }

    @Test func thePersonsCheckWinsOverTheBackgroundOne() async throws {
        let r = try await rig()
        r.e.onCancel = [J.event(#"{"type":"error","request_id":"a","code":"cancelled","message":"m"}"#)]
        r.e.scriptEach("agents_scan", [[.hold], steps(one)])
        let bg = Task { await r.m.backgroundScan() }
        try await waitUntil { count(r.e, "agents_scan") == 1 }
        await r.m.scan()
        #expect(!(await bg.value) && r.m.phase == .results && r.m.counts?.files == 1)
        #expect(r.e.requests.map(\.type).filter { $0 == "agents_scan" || $0 == "cancel" }
            == ["agents_scan", "cancel", "agents_scan"])
    }

    @Test func oneKeyPerHighFindingAndNoneForAnIncompleteCheck() async throws {
        let r = try await rig()
        #expect(r.m.highKeys == nil)
        await check(r, one)
        let first = try #require(r.m.highKeys)
        #expect(first.count == 1 && first.allSatisfy { $0.count == 64 && !$0.contains("/") })
        await check(r, one)
        #expect(r.m.highKeys == first)
        let changed = one.map { $0.replacingOccurrences(of: "h-/Users/test/code/app/AGENTS.md", with: "h2") }
        await check(r, changed)
        #expect(r.m.highKeys?.count == 1 && r.m.highKeys != first)
        await check(r, [J.file(high: 0, medium: 1), J.done(files: 1, medium: 1)])
        #expect(r.m.highKeys == [])
        await check(r, [J.file(kept: true), J.done(files: 1, high: 1)])
        #expect(r.m.highKeys == [])
        // The job's finding is marked as already in its file.
        await check(r, [J.file(), J.job(kind: "hook", path: "/Users/test/code/app/AGENTS.md"),
                        J.done(files: 1, jobs: 1, high: 1)])
        #expect(r.m.highKeys == first)
        let own = J.job(kind: "cron", key: "cron:ab").replacingOccurrences(of: #""in_file":true"#, with: #""in_file":false"#)
        await check(r, [own, J.done(jobs: 1, high: 1)])
        #expect(r.m.highKeys?.count == 1)
        await check(r, partly)
        #expect(r.m.highKeys == nil)
    }

    @Test func theSameFindingIsToldOnceAndAChangedFileAgain() async throws {
        let r = try await rig()
        await check(r, one)
        await check(r, one)
        #expect(r.poster.posted.map(\.kind) == [.agentFlagged] && r.poster.posted[0].target == .agentCheck)
        await check(r, one.map { $0.replacingOccurrences(of: "h-/Users", with: "h2-/Users") })
        #expect(r.poster.posted.count == 2)
    }

    @Test func mediumAndKeptFindingsTellNothing() async throws {
        let r = try await rig()
        await check(r, [J.file(high: 0, medium: 1), J.done(files: 1, medium: 1)])
        await check(r, [J.file(kept: true), J.done(files: 1, high: 1)])
        #expect(r.poster.posted.isEmpty && !r.w.conditionsOn.contains(.agentFlagged))
    }

    @Test func anIncompleteCheckTakesNothingAwayButStillTellsNewFindings() async throws {
        let r = try await rig()
        await check(r, one)
        await check(r, partly)
        #expect(r.w.conditionsOn.contains(.agentFlagged))
        await check(r, [other[0], J.done(files: 1, high: 1, unreadable: 1)])
        #expect(r.poster.posted.count == 2)
        await check(r, one.dropLast() + [J.done(files: 1, high: 1, unreadable: 1)])
        #expect(r.poster.posted.count == 2)
        await check(r, nothing)
        #expect(!r.w.conditionsOn.contains(.agentFlagged))
    }

    @Test func keepAndAMoveEndTheKeyAtOnce() async throws {
        let r = try await rig()
        await check(r, one)
        let f = r.m.groups[0].files[0]
        r.e.script("agents_ignore", steps([J.ignored(#"{"path":"\#(f.path)","display_path":"a","sha256":"\#(f.sha256)"}"#)]))
        await r.m.keep(f)
        try await waitUntil { !r.w.conditionsOn.contains(.agentFlagged) }
        #expect(r.m.highKeys == [])

        await check(r, other)
        r.e.script("agents_plan", steps([J.ready(display: "~/code/b/AGENTS.md")]))
        r.e.script("agents_execute", steps([J.ran("trashed")]))
        await r.m.plan(r.m.groups[0].files[0])
        await r.m.confirm()
        try await waitUntil { !r.w.conditionsOn.contains(.agentFlagged) }
        #expect(r.m.highKeys == [])
    }

    @Test func noPathAndNoExcerptInANoticeOrInWhatIsStored() async throws {
        let r = try await rig()
        let own = J.job(kind: "cron", key: "cron:ab").replacingOccurrences(of: #""in_file":true"#, with: #""in_file":false"#)
        await check(r, [J.file(), own, J.done(files: 1, jobs: 1, high: 2)])
        let posted = try #require(r.poster.posted.first)
        let stored = try #require(r.d.string(forKey: AlertWatcher.stateKey))
        for text in [posted.title, posted.body, posted.detail, stored] {
            for secret in ["/Users", "AGENTS.md", "curl", "claude -p", "cron:ab"] { #expect(!text.contains(secret)) }
        }
    }

    @Test func aClickOpensThePageOnce() async throws {
        let r = try await rig()
        await check(r, one)
        let menu = MenuBarModel(app: r.app, client: r.e)
        menu.alerts = r.w
        let line = try #require(menu.alertItems.first { $0.target == .agentCheck })
        #expect(line.text == MenuBarText.alertAgentFlagged && !r.m.pageAsked)
        menu.chooseAlert(.agentCheck)
        #expect(r.app.agentsSelected && r.m.pageAsked)
        #expect(r.m.takePage() && !r.m.takePage())
        menu.choose(.agentCheck)
        #expect(r.m.takePage())
    }
}

private let withWatch = J.done(files: 1, high: 1).dropLast()
    + #","watch":["/Users/test/.claude"],"watch_files":[],"watch_cut":false,"watch_match":{"home":["/Users/test/.claude/CLAUDE.md"],"projects":[],"inside":[],"skip":[]}}"#

@MainActor
private final class QuietWatching: FolderWatching {
    var changed: (@Sendable ([FolderChange]) -> Void)?
    func start(_ paths: [String], changed: @escaping @Sendable ([FolderChange]) -> Void) { self.changed = changed }
    func stop() {}
}

/// The watcher joined to the model as the app joins them.
@MainActor
private func watch(_ r: Rig, _ clock: MemoryClock, _ watching: QuietWatching) -> AgentFileWatch {
    let w = AgentFileWatch(watcher: watching, ticker: clock, now: { clock.date },
                           busy: { !r.m.canCheckQuietly }, check: { await r.m.backgroundScan() })
    w.setEnabled(true)
    r.m.onWatch = { w.take($0) }
    return w
}

@MainActor private func pass(_ clock: MemoryClock, _ seconds: Int) async {
    for _ in 0..<seconds {
        clock.advance(1)
        for _ in 0..<100 { await Task.yield() }
    }
}

extension AgentsBackgroundTests {
    @Test func aNewHighFindingAlertsOnce() async throws {
        let r = try await rig()
        let clock = MemoryClock(), watching = QuietWatching()
        let w = watch(r, clock, watching)
        await check(r, [J.done().dropLast() + #","watch":["/Users/test/.claude"],"watch_files":[],"watch_cut":false,"watch_match":{"home":["/Users/test/.claude/CLAUDE.md"],"projects":[],"inside":[],"skip":[]}}"#])
        #expect(r.poster.posted.isEmpty)
        for scans in [2, 3] {
            r.e.script("agents_scan", steps([J.file(), String(withWatch)]))
            watching.changed?([FolderChange("/Users/test/.claude/CLAUDE.md")])
            await pass(clock, 310)
            try await waitUntil { count(r.e, "agents_scan") == scans }
            for _ in 0..<100 { await Task.yield() }
        }
        #expect(r.poster.posted.count == 1)
        w.stop()
    }

    @Test func thePersonsCheckGoesOn() async throws {
        let r = try await rig()
        let clock = MemoryClock(), watching = QuietWatching()
        let w = watch(r, clock, watching)
        await check(r, [J.file(), String(withWatch)])
        r.e.scriptEach("agents_scan", [[.hold]])
        let manual = Task { await r.m.scan() }
        try await waitUntil { count(r.e, "agents_scan") == 2 }
        watching.changed?([FolderChange("/Users/test/.claude/CLAUDE.md")])
        await pass(clock, 100)
        #expect(count(r.e, "agents_scan") == 2 && cancels(r.e) == 0 && r.m.phase == .scanning)
        r.e.releaseHeld(at: 0, events: one.map(J.event))
        await manual.value
        r.e.script("agents_scan", steps([J.file(), String(withWatch)]))
        await pass(clock, 10)
        try await waitUntil { count(r.e, "agents_scan") == 3 }
        #expect(cancels(r.e) == 0)
        w.stop()
    }
}
