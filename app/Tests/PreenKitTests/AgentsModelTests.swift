import Foundation
import Testing
@testable import PreenKit

private typealias J = AgentsJSON
private let home = "/Users/test"

@MainActor private var agentsKeep: [AnyObject] = []

@MainActor
private func setup(_ e: ScriptedEngine, developer: Bool = false) async -> (AppModel, AgentsModel, Preferences) {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")],
                                        capabilities: ["agents", "startup"]))
    let p = Preferences(store: MemoryPreferenceStore())
    p.developerMode = developer
    let app = AppModel(client: e, preferences: p, home: home)
    await app.start()
    let m = app.agents!
    agentsKeep.append(app)
    return (app, m, p)
}

private func steps(_ lines: [String]) -> [Step] { lines.map { .event(J.event($0)) } }

/// A scan of one flagged instructions file of a project.
private let oneFile = [J.file(), J.done(files: 1, high: 1)]

@MainActor
private func scanned(_ e: ScriptedEngine, _ lines: [String] = oneFile, developer: Bool = false) async -> (AppModel, AgentsModel, Preferences) {
    e.script("agents_scan", steps(lines))
    let s = await setup(e, developer: developer)
    await s.1.scan()
    return s
}

private func executes(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0.type == "agents_execute" } }
private func count(_ e: ScriptedEngine, _ type: String) -> Int { e.requests.filter { $0.type == type }.count }

@MainActor
@Suite struct AgentsModelTests {
    @Test func theModelExistsOnlyWithTheCapability() async {
        let e = ScriptedEngine()
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), home: home)
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: []))
        await app.start()
        #expect(app.agents == nil && !app.hasAgents)
    }

    @Test func filesAreGroupedByAgentAndOrdered() async {
        let e = ScriptedEngine()
        let (_, m, _) = await scanned(e, [
            J.file(path: "/a/clean", display: "a", agent: "Codex", high: 0),
            J.file(path: "/a/low", display: "b", agent: "Codex", high: 0, low: 1),
            J.file(path: "/a/z", display: "z", agent: "Gemini"),
            J.file(path: "/a/y", display: "y", agent: "Codex", high: 0, medium: 1),
            J.file(path: "/a/kept", display: "k", agent: "Codex", kept: true),
            J.done(files: 5, high: 2, medium: 1, low: 1),
        ])
        #expect(m.groups.map(\.agent) == ["Gemini", "Codex"])
        #expect(m.groups.last?.files.map(\.displayPath) == ["y", "b", "a"])
        #expect(m.keptFiles.map(\.displayPath) == ["k"])
        #expect(m.finishedAt != nil && m.counts?.files == 5 && !m.allClean)
    }

    @Test func choicesOfAFile() async {
        let e = ScriptedEngine()
        let (_, m, _) = await scanned(e, [J.done()])
        let cases: [(String, String, [AgentsChoice], Bool)] = [
            ("instructions", "/Users/test/code/app/AGENTS.md", [.showInFinder, .keep, .moveToTrash], false),
            ("prompt", "/Users/test/code/app/.claude/commands/x.md", [.showInFinder, .keep, .moveToTrash], false),
            ("memory", "/Users/test/.claude/CLAUDE.md", [.showInFinder, .keep], true),
            ("memory", "/Users/test/.Claude/CLAUDE.md", [.showInFinder, .keep], true),
            ("memory", "/users/TEST/.CLAUDE/x.md", [.showInFinder, .keep], true),
            ("memory", "/System/Volumes/Data/Users/test/.claude/x.md", [.showInFinder, .keep], true),
            ("memory", "/Users/test/code/../.claude/x.md", [.showInFinder, .keep], true),
            ("settings", "/Users/test/code/app/settings.json", [.showInFinder, .keep], true),
            ("mcp", "/Users/test/code/app/.mcp.json", [.showInFinder, .keep], true),
            ("new-kind", "/Users/test/code/app/x", [.showInFinder, .keep], true),
        ]
        for (kind, path, want, hinted) in cases {
            e.script("agents_scan", steps([J.file(path: path, kind: kind), J.done(files: 1, high: 1)]))
            await m.scan()
            let f = m.groups[0].files[0]
            #expect(m.choices(f) == want, "\(kind) \(path)")
            #expect((m.hint(f) == AgentsText.editFile) == hinted, "\(path)")
        }
        // Nothing found, or not fully checked: only Finder.
        for line in [J.file(high: 0), J.file(extra: ",\"incomplete\":true"), J.file(extra: ",\"too_large\":true"),
                     J.file(extra: ",\"unreadable\":true")] {
            e.script("agents_scan", steps([line, J.done(files: 1)]))
            await m.scan()
            #expect(m.choices(m.groups[0].files[0]) == [.showInFinder])
        }
    }

    @Test func choicesOfAJob() async {
        let e = ScriptedEngine()
        let mine = "/Users/test/Library/LaunchAgents/a.plist"
        let hook = "/Users/test/code/app/hooks.json"
        let (app, m, _) = await scanned(e, [
            J.file(path: hook, kind: "hook"),
            J.job(kind: "launchd", path: mine, display: "1"),
            J.job(kind: "launchd", path: "/Library/LaunchDaemons/b.plist", display: "2"),
            J.job(kind: "cron", key: "cron:ab"),
            J.job(kind: "hook", path: hook, display: "3"),
            J.job(kind: "task", path: "/Users/test/x/SKILL.md", display: "4", findings: 0),
            J.done(files: 1, jobs: 5, high: 3),
        ])
        func job(_ kind: AgentsJobKind, _ display: String = "") -> AgentsJob {
            m.jobs.first { $0.kind == kind && $0.displayPath == display }!
        }
        #expect(app.hasStartup)
        #expect(m.choices(job(.launchd, "1")) == [.showInFinder, .openStartup, .keep])
        #expect(m.choices(job(.launchd, "2")) == [.showInFinder, .keep])
        #expect(m.choices(job(.cron)) == [.keep])
        #expect(m.hint(job(.cron)) == AgentsText.cronHow)
        #expect(m.choices(job(.hook, "3")) == [.showInFinder, .keep])
        #expect(m.choices(job(.task, "4")) == [.showInFinder])
        m.openStartup()
        #expect(app.selectedModuleID == AppModel.startupID)
    }

    @Test func allCleanNeedsEverythingChecked() async {
        let e = ScriptedEngine()
        let (_, m, _) = await scanned(e, [J.file(high: 0), J.done(files: 1)])
        #expect(m.allClean)
        let not = [J.done(tooLarge: 1), J.done(unreadable: 1), J.done(incomplete: 1), J.done(truncated: true),
                   J.done(cancelled: true), J.done(jobsNotChecked: 1)]
        for done in not {
            e.script("agents_scan", steps([done]))
            await m.scan()
            #expect(m.phase == .results && !m.allClean, "\(done)")
        }
        // A finding on the page, of any severity.
        for found in [J.file(high: 1), J.file(high: 0, medium: 1), J.file(high: 0, low: 1)] {
            e.script("agents_scan", steps([found, J.done(files: 1)]))
            await m.scan()
            #expect(m.phase == .results && !m.allClean, "\(found)")
        }
    }

    @Test func whatWasNotCheckedIsListedWithItsReason() async {
        let e = ScriptedEngine()
        let (_, m, _) = await scanned(e, [
            J.file(display: "a", high: 0, extra: ",\"unreadable\":true,\"error_kind\":\"link\""),
            J.job(kind: "cron", findings: 0, extra: ",\"unreadable\":true,\"error_kind\":\"io\""),
            J.done(files: 1, jobs: 1, unreadable: 1, jobsNotChecked: 1),
        ])
        #expect(m.notChecked == [.init(place: "a", reason: AgentsText.unread("link")),
                                 .init(place: "Your cron table", reason: AgentsText.unread("io"))])
    }

    @Test func aStopInTheMiddleIsNeverClean() async {
        let e = ScriptedEngine()
        e.script("agents_scan", [.hold])
        let (_, m, _) = await setup(e)
        let t = Task { await m.scan() }
        await waitUntil { count(e, "agents_scan") == 1 }
        e.push(J.event(J.file(high: 0)))
        await m.stop()
        await m.stop()
        #expect(m.groups.isEmpty, "half a list is not shown")
        e.push(J.event(J.done(files: 1, cancelled: true)))
        e.finishHeld()
        await t.value
        #expect(count(e, "cancel") == 1 && m.phase == .results && !m.allClean && m.finishedAt == nil)
        #expect(m.choices(m.groups[0].files[0]) == [.showInFinder])
    }

    @Test func aFaultIsNeverHalfAResult() async {
        let e = ScriptedEngine()
        let (_, m, _) = await setup(e)
        let bad: [[Step]] = [
            steps([J.file()]),                                   // no last event
            steps([J.file(), J.done(files: 2, high: 1)]),        // a file is missing
            steps([J.file(), J.ran("trashed")]),                 // another request's event
            [.event(J.event(J.file())), .fail(.badEvent("x"))],  // a line that did not decode
            [.event(.unknown(type: "agents_new", requestID: "a"))],
        ]
        for s in bad {
            e.script("agents_scan", s)
            await m.scan()
            #expect(m.phase == .failed(AgentsText.fault) && m.groups.isEmpty && !m.allClean)
        }
    }

    @Test func missingRulesAreSaid() async {
        let e = ScriptedEngine()
        let (_, m, _) = await scanned(e, [#"{"type":"error","request_id":"a","code":"agents_rules_missing","message":"m"}"#])
        #expect(m.phase == .rulesMissing && !m.allClean)
    }

    @Test func projectFoldersAreSentKeptLimitedAndARefusalIsShown() async throws {
        let e = ScriptedEngine()
        let (_, m, p) = await scanned(e)
        #expect(m.addProject("/p/a") && !m.addProject("/p/a") && !m.addProject("relative"))
        for i in 0..<60 { m.addProject("/p/\(i)") }
        #expect(m.projects.count == 50)
        e.script("agents_scan", steps([#"{"type":"error","request_id":"a","code":"bad-request","message":"/p/a is a link."}"#]))
        await m.scan()
        #expect(m.phase == .failed("/p/a is a link.") && !m.allClean && m.projects.contains("/p/a"))
        #expect(e.requests.last == .agentsScan(projects: p.agentProjects))
        m.dropProject("/p/a")
        #expect(!m.projects.contains("/p/a"))
    }

    @Test func projectFoldersOutliveTheApp() throws {
        let d = MemoryPreferenceStore()
        Preferences(store: d).addAgentProject("/p/a")
        #expect(Preferences(store: d).agentProjects == ["/p/a"])
        d.set("not a list", forKey: Preferences.agentProjectsKey)
        #expect(Preferences(store: d).agentProjects.isEmpty)
    }

    @Test func aMoveIsAskedAndRunOnlyAfterTheYes() async {
        let e = ScriptedEngine()
        e.script("agents_plan", steps([J.ready()]))
        e.script("agents_execute", steps([J.ran("trashed")]))
        let (_, m, _) = await scanned(e)
        let f = m.groups[0].files[0]
        await m.confirm()
        #expect(executes(e).isEmpty)
        await m.plan(f)
        guard case .asking(let q) = m.move else { Issue.record("no question"); return }
        #expect(executes(e).isEmpty && !q.dryRun && q.displayPath == f.displayPath)
        #expect(AgentsText.moveFacts(q).contains(AgentsText.trashNote))
        m.cancel()
        await m.confirm()
        #expect(executes(e).isEmpty && m.move == .none)
        await m.plan(f)
        await m.confirm()
        #expect(executes(e) == [.agentsExecute(plan: "p1", dryRun: false)])
        #expect(m.groups.isEmpty && m.moveLines.map(\.text) == [AgentsText.moved] && m.move == .none)
    }

    @Test func aDryRunSaysSoAndKeepsTheRow() async {
        let e = ScriptedEngine()
        e.script("agents_plan", steps([J.ready()]))
        e.script("agents_execute", steps([J.ran("would_move")]))
        let (_, m, p) = await scanned(e, developer: true)
        await m.plan(m.groups[0].files[0])
        guard case .asking(let q) = m.move else { Issue.record("no question"); return }
        #expect(q.dryRun && AgentsText.moveFacts(q).contains(AgentsText.dryNote))
        // Another setting ends the question made under this one.
        p.developerMode = false
        #expect(m.move == .none)
        p.developerMode = true
        await m.plan(m.groups[0].files[0])
        await m.confirm()
        #expect(executes(e) == [.agentsExecute(plan: "p1", dryRun: true)])
        #expect(m.groups.count == 1 && m.moveLines.map(\.text) == [AgentsText.wouldMove])
    }

    @Test func refusalsAndFailuresShowTheEnginesSentence() async {
        let e = ScriptedEngine()
        let (_, m, _) = await scanned(e)
        e.script("agents_plan", steps([J.refused("hard-link", "Two names.")]))
        await m.plan(m.groups[0].files[0])
        #expect(m.move == .none && m.moveLines.last?.text == "Two names." && !m.needsScan)
        e.script("agents_plan", steps([J.ready()]))
        e.script("agents_execute", steps([J.ran("failed", reason: "trash-failed", detail: "Nothing was deleted.")]))
        await m.plan(m.groups[0].files[0])
        await m.confirm()
        #expect(m.groups.count == 1 && m.moveLines.last?.text == "Nothing was deleted.")
        for reason in ["changed", "expired"] {
            await m.scan()
            e.script("agents_execute", steps([J.ran("refused", reason: reason, detail: "Scan again.")]))
            await m.plan(m.groups[0].files[0])
            let plans = count(e, "agents_plan"), scans = count(e, "agents_scan")
            await m.confirm()
            // It asks for a new scan and tries nothing by itself.
            #expect(m.needsScan && m.choices(m.groups[0].files[0]) == [.showInFinder])
            #expect(count(e, "agents_plan") == plans && count(e, "agents_scan") == scans)
        }
    }

    @Test func aPlanForAnotherFileMakesNoQuestion() async {
        let e = ScriptedEngine()
        e.script("agents_plan", steps([J.ready(display: "~/other")]))
        let (_, m, _) = await scanned(e)
        await m.plan(m.groups[0].files[0])
        #expect(m.move == .none && m.moveLines.last?.text == AgentsText.unplanned)
    }

    @Test func twoPressesAreOneRequestAndAMoveIsBusy() async {
        let e = ScriptedEngine()
        e.script("agents_plan", [.hold])
        e.script("agents_execute", [.hold])
        let (app, m, _) = await scanned(e)
        let f = m.groups[0].files[0]
        let a = Task { await m.plan(f) }, b = Task { await m.plan(f) }
        await waitUntil { count(e, "agents_plan") == 1 }
        #expect(!app.anyBusy)
        e.push(J.event(J.ready()))
        e.finishHeld()
        await a.value; await b.value
        let c = Task { await m.confirm() }, d = Task { await m.confirm() }
        await waitUntil { executes(e).count == 1 }
        #expect(m.isMoving && app.anyBusy)
        await m.scan()
        #expect(count(e, "agents_scan") == 1)
        e.push(J.event(J.ran("trashed")))
        e.finishHeld()
        await c.value; await d.value
        #expect(count(e, "agents_plan") == 1 && executes(e).count == 1 && !app.anyBusy)
    }

    @Test func keepAndRaiseFollowTheEnginesList() async {
        let e = ScriptedEngine()
        let (_, m, _) = await scanned(e, [J.file(), J.job(kind: "cron", key: "cron:ab"), J.done(files: 1, jobs: 1, high: 2)])
        let path = "/Users/test/code/app/AGENTS.md"
        let entry = "{\"path\":\"\(path)\",\"display_path\":\"d\",\"sha256\":\"h-\(path)\"}"
        e.script("agents_ignore", steps([J.ignored(entry)]))
        await m.keep(m.groups[0].files[0])
        #expect(e.requests.last == .agentsIgnore(action: .add, entry: .init(path: path, sha256: "h-\(path)")))
        #expect(m.groups.isEmpty && m.keptFiles.count == 1 && m.keptEntries.count == 1 && !m.allClean)
        e.script("agents_ignore", steps([J.ignored(entry + #",{"key":"cron:ab"}"#)]))
        await m.keep(m.jobs[0])
        #expect(m.jobs.isEmpty && m.keptJobs.count == 1)
        e.script("agents_ignore", steps([J.ignored("")]))
        await m.raiseAgain(m.keptFiles[0])
        #expect(e.requests.last == .agentsIgnore(action: .raise, entry: .init(path: path, sha256: "h-\(path)")))
        #expect(m.groups.isEmpty && m.jobs.isEmpty && m.keptEntries.isEmpty)
        #expect(m.notChecked.map(\.reason) == [AgentsText.raised, AgentsText.raised])
        // A refusal keeps nothing.
        await m.scan()
        e.script("agents_ignore", steps([#"{"type":"error","request_id":"b","code":"unknown-session","message":"Scan again."}"#]))
        await m.keep(m.groups[0].files[0])
        #expect(m.keepNote == "Scan again." && m.keptFiles.isEmpty)
    }

    @Test func engineLostWhileScanning() async {
        let e = ScriptedEngine()
        e.script("agents_scan", [.hold])
        let (app, m, _) = await setup(e)
        let t = Task { await m.scan() }
        await waitUntil { count(e, "agents_scan") == 1 }
        e.push(J.event(J.file()))
        e.exitEngine(EngineExit(status: 1))
        await t.value
        await app.engineExited(EngineExit(status: 1))
        #expect(m.phase == .failed(EngineText.stopped) && m.groups.isEmpty && !m.allClean)
    }

    @Test func engineLostWithAListOrAQuestion() async {
        let e = ScriptedEngine()
        e.script("agents_plan", steps([J.ready()]))
        let (app, m, _) = await scanned(e)
        await m.plan(m.groups[0].files[0])
        await app.engineExited(EngineExit(status: 1))
        #expect(m.move == .none && m.phase == .failed(EngineText.stopped) && !m.allClean)
        await m.confirm()
        #expect(executes(e).isEmpty)
    }

    @Test func engineLostWhilePlanningOrMoving() async {
        for during in ["agents_plan", "agents_execute"] {
            let e = ScriptedEngine()
            e.script("agents_plan", during == "agents_plan" ? [.hold] : steps([J.ready()]))
            e.script("agents_execute", [.hold])
            let (app, m, _) = await scanned(e)
            let f = m.groups[0].files[0]
            if during == "agents_execute" { await m.plan(f) }
            let t = Task { if during == "agents_plan" { await m.plan(f) } else { await m.confirm() } }
            await waitUntil { count(e, during) == 1 }
            e.exitEngine(EngineExit(status: 1))
            await t.value
            await app.engineExited(EngineExit(status: 1))
            #expect(m.move == .none && !app.anyBusy && m.phase == .failed(EngineText.stopped))
            // A move that was under way is never called done or undone.
            #expect(m.moveLines.last?.text == (during == "agents_plan" ? EngineText.stopped : AgentsText.unknownMove))
        }
    }
}
