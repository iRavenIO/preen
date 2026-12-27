import Foundation
import Testing
@testable import PreenKit

// What the page says after Raise Again, Keep and Move, for links, for what was not read, and after a restart.
// The engine and the model are scripts, the clock is ours and each test has its own defaults.

private typealias J = AgentsJSON
private let home = "/Users/test"
private let path = "/Users/test/code/app/AGENTS.md"
private let settingsPath = "/Users/test/code/app/.claude/settings.json"

@MainActor private var reviewKeep: [AnyObject] = []

private struct Rig {
    let e: ScriptedEngine
    let app: AppModel
    let m: AgentsModel
    let w: AlertWatcher
    let poster: FakeAlertPoster
    let d: MemoryPreferenceStore
    let clock: MemoryClock


    /// A watcher as a new start of the app makes it, over the same defaults.
    @MainActor func restarted() -> (AlertWatcher, FakeAlertPoster) {
        let poster = FakeAlertPoster(), clock = clock
        let w = AlertWatcher(app: app, client: e, poster: poster, store: d, ticker: clock,
                             now: { clock.date }, system: FixedSystemState())
        reviewKeep.append(w)
        return (w, poster)
    }
}

@MainActor
private func rig() async throws -> Rig {
    let e = ScriptedEngine(), clock = MemoryClock()
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")],
                                        capabilities: ["agents"]))
    let store = MemoryPreferenceStore()
    let app = AppModel(client: e, now: { clock.date }, memoryTicker: clock, preferences: Preferences(store: store),
                       home: home)
    await app.start()
    let poster = FakeAlertPoster()
    let w = AlertWatcher(app: app, client: e, poster: poster, store: store, ticker: clock, now: { clock.date },
                         system: FixedSystemState())
    let m = try #require(app.agents)
    w.follow(m)
    reviewKeep.append(app); reviewKeep.append(w)
    return Rig(e: e, app: app, m: m, w: w, poster: poster, d: store, clock: clock)
}

private func steps(_ lines: [String]) -> [Step] { lines.map { .event(J.event($0)) } }
private func entry(_ p: String) -> String { "{\"path\":\"\(p)\",\"sha256\":\"h-\(p)\"}" }

@MainActor
private func scan(_ r: Rig, _ lines: [String]) async {
    r.e.script("agents_scan", steps(lines))
    await r.m.scan()
    await rest()
}

/// The keys reach the watcher in a task of their own.
@MainActor private func rest() async { for _ in 0..<50 { await Task.yield() } }

@MainActor
private func answer(_ r: Rig, _ entries: String) {
    r.e.script("agents_ignore", steps([J.ignored(entries)]))
}

private final class SlowOpinion: AgentsOpinionSource, @unchecked Sendable {
    func availability() -> AgentsOpinionAvailability { .ready }
    func ask(_ part: String, lines: Int) async throws -> AgentsOpinionAnswer {
        try await Task.sleep(for: .seconds(30))
        return .nothing
    }
}

@MainActor
@Suite struct AgentsReviewTests {
    @Test func aRaisedFileIsNotCheckedUntilTheNextScan() async throws {
        let r = try await rig()
        await scan(r, [J.file(high: 0, kept: true), J.done(files: 1)])
        #expect(r.m.allClean)
        answer(r, "")
        await r.m.raiseAgain(r.m.keptFiles[0])
        await rest()
        #expect(r.m.notChecked == [.init(place: "~/code/app/AGENTS.md", reason: AgentsText.raised)])
        #expect(!r.m.allClean && r.m.skippedNote == nil)
        #expect(r.m.groups.isEmpty && r.m.keptFiles.isEmpty, "it is no file with nothing found")
        #expect(r.poster.posted.isEmpty)
        await scan(r, [J.file(), J.done(files: 1, high: 1)])
        #expect(r.m.notChecked.isEmpty && r.m.toLookAt == 1 && r.poster.posted.count == 1)
    }

    @Test func aRaisedFileThatWasKeptHereGetsNoKeyBeforeTheScan() async throws {
        let r = try await rig()
        await scan(r, [J.file(), J.done(files: 1, high: 1)])
        answer(r, entry(path))
        await r.m.keep(r.m.groups[0].files[0])
        answer(r, "")
        await r.m.raiseAgain(r.m.keptFiles[0])
        await rest()
        #expect(r.m.highKeys == [] && !r.w.conditionsOn.contains(.agentFlagged))
        #expect(r.m.toLookAt == 0 && !r.m.allClean)
        // A second list from the engine does not bring it back as checked.
        answer(r, "")
        await r.m.loadKept()
        #expect(r.m.notChecked.map(\.reason) == [AgentsText.raised])
    }

    @Test func aRaisedCronLineAndAHookFileEachStandOnce() async throws {
        let r = try await rig()
        await scan(r, [J.file(path: settingsPath, display: "s", kind: "settings", high: 0, kept: true),
                       J.job(kind: "hook", path: settingsPath, display: "s", findings: 0, extra: "").replacingOccurrences(of: "\"kept\":false", with: "\"kept\":true"),
                       J.job(kind: "cron", key: "cron:ab", findings: 0).replacingOccurrences(of: "\"kept\":false", with: "\"kept\":true"),
                       J.done(files: 1, jobs: 2)])
        answer(r, "")
        await r.m.raiseAgain(r.m.keptFiles[0])
        #expect(r.m.notChecked.map(\.place) == ["s", "Your cron table"])
        #expect(r.m.jobs.isEmpty && !r.m.allClean)
    }

    @Test func theSummaryCountsWhatIsOnThePage() async throws {
        let r = try await rig()
        // The job repeats a line of its file, so it is counted once.
        await scan(r, [J.file(medium: 1), J.job(kind: "hook", path: path, display: "s"),
                       J.job(kind: "cron", key: "cron:ab", findings: 1).replacingOccurrences(of: ",\"in_file\":true", with: ""),
                       J.done(files: 1, jobs: 2, high: 2, medium: 1, low: 0)])
        #expect(r.m.toLookAt == 3)
        answer(r, entry(path))
        await r.m.keep(r.m.groups[0].files[0])
        #expect(r.m.toLookAt == 1)
        answer(r, entry(path) + #",{"key":"cron:ab"}"#)
        await r.m.keep(r.m.jobs[0])
        #expect(r.m.toLookAt == 0 && r.m.allClean)
    }

    @Test func aKeptFileMakesItNothingNew() async throws {
        let r = try await rig()
        await scan(r, [J.file(high: 0), J.done(files: 1)])
        #expect(r.m.allClean && r.m.cleanLine == AgentsText.allClean)
        await scan(r, [J.file(path: settingsPath, display: "s", kind: "settings", high: 0, kept: true), J.done(files: 1)])
        #expect(r.m.allClean && r.m.cleanLine == AgentsText.nothingNew)
        await scan(r, [J.job(kind: "cron", key: "cron:ab", findings: 0).replacingOccurrences(of: "\"kept\":false", with: "\"kept\":true"),
                       J.done(files: 0, jobs: 1)])
        #expect(r.m.cleanLine == AgentsText.nothingNew)
    }

    @Test func aMovedFileLeavesTheSummary() async throws {
        let r = try await rig()
        r.app.preferences.developerMode = false
        await scan(r, [J.file(), J.done(files: 1, high: 1)])
        r.e.script("agents_plan", steps([J.ready()]))
        r.e.script("agents_execute", steps([J.ran("trashed")]))
        await r.m.plan(r.m.groups[0].files[0])
        await r.m.confirm()
        #expect(r.m.toLookAt == 0 && r.m.allClean)
    }

    @Test func aHookFlaggedOnlyAsAJobCanBeKeptAndRaised() async throws {
        let r = try await rig()
        await scan(r, [J.file(path: settingsPath, display: "s", kind: "hook", high: 0),
                       J.job(kind: "hook", path: settingsPath, display: "s").replacingOccurrences(of: ",\"in_file\":true", with: ""),
                       J.done(files: 1, jobs: 1)])
        let file = r.m.groups[0].files[0], job = r.m.jobs[0]
        #expect(r.w.conditionsOn.contains(.agentFlagged))
        #expect(r.m.choices(job) == [.showInFinder, .keep])
        #expect(r.m.choices(file) == [.showInFinder, .keep], "no move: the file itself has no finding")
        #expect(!r.m.isClean(file) && !r.m.allClean, "the hook in it was flagged")
        answer(r, entry(settingsPath))
        await r.m.keep(job)
        await rest()
        let sent = try #require(r.e.requests.last { $0.type == "agents_ignore" })
        let json = String(decoding: try sent.encoded(id: "x"), as: UTF8.self).replacingOccurrences(of: "\\/", with: "/")
        #expect(json.contains(settingsPath) && json.contains("h-" + settingsPath))
        #expect(r.m.keptFiles.count == 1 && r.m.keptJobs.count == 1 && r.m.jobs.isEmpty)
        #expect(r.m.highKeys == [] && !r.w.conditionsOn.contains(.agentFlagged))
        answer(r, "")
        await r.m.raiseAgain(r.m.keptJobs[0])
        #expect(r.m.keptFiles.isEmpty && r.m.notChecked.map(\.place) == ["s"])
    }

    @Test func theDailyCheckWaitsForTheModel() async throws {
        let r = try await rig()
        await scan(r, [J.file(), J.done(files: 1, high: 1)])
        r.m.opinionSource = SlowOpinion()
        r.e.script("agents_text", [.event(J.event(#"{"type":"agents_text_ready","request_id":"t","display_path":"~/code/app/AGENTS.md","text":"one","lines":1}"#))])
        let asking = Task { await r.m.askOpinion() }
        await waitUntil { r.m.opinion == .asking(done: 0, total: 1) }
        let scans = r.e.requests.filter { $0.type == "agents_scan" }.count
        #expect(!(await r.m.backgroundScan()))
        #expect(r.e.requests.filter { $0.type == "agents_scan" }.count == scans)
        r.m.stopOpinion()
        await finish(asking)
        r.e.script("agents_scan", steps([J.done()]))
        #expect(await r.m.backgroundScan())
    }

    @Test func aLinkedOrImportedFileIsNeverMovedOrAsked() async throws {
        let r = try await rig()
        await scan(r, [J.file(extra: #","display_real_path":"~/dotfiles/AGENTS.md""#),
                       J.file(path: "/Users/test/x.md", display: "~/x.md", kind: "memory", extra: #","imported_by":"~/CLAUDE.md""#),
                       J.done(files: 2, high: 2)])
        let files = r.m.groups.flatMap(\.files)
        #expect(Set(files.map(\.displayRealPath)) == ["~/dotfiles/AGENTS.md", ""])
        #expect(Set(files.map(\.importedBy)) == ["~/CLAUDE.md", ""])
        for f in files {
            #expect(r.m.choices(f) == [.showInFinder, .keep])
            #expect(r.m.hint(f) == AgentsText.editFile)
        }
        #expect(!r.m.offersOpinion)
        // Beside a plain file they are counted neither as asked nor as not asked.
        await scan(r, [J.file(extra: #","display_real_path":"~/dotfiles/AGENTS.md""#),
                       J.file(path: "/Users/test/y.md", display: "~/y.md", high: 0), J.done(files: 2, high: 1)])
        r.m.opinionSource = SlowOpinion()
        r.m.opinionPartLimit = .milliseconds(10)
        r.e.script("agents_text", [.event(J.event(#"{"type":"agents_text_ready","request_id":"t","display_path":"~/y.md","text":"one","lines":1}"#))])
        await r.m.askOpinion()
        #expect(r.m.opinion == .done(asked: 1, unanswered: 1, notAsked: 0))
    }

    @Test func theNewFieldsAreHeldToTheLimits() {
        let long = String(repeating: "a", count: AgentsLimits.text + 1)
        for key in ["display_real_path", "imported_by"] {
            let line = J.file(extra: ",\"\(key)\":\"\(long)\"")
            #expect(throws: (any Error).self) { try EngineEvent.decode(line: Data(line.utf8)) }
        }
    }

    @Test func eachKindOfErrorHasWords() {
        let general = AgentsText.unread("something new")
        #expect(general == "Preen could not read it.")
        for kind in ["link", "permission", "parse", "too-large", "time", "missing", "not-regular", "secret", "refused",
                     "outside"] {
            #expect(AgentsText.unread(kind) != general, "\(kind)")
        }
        #expect(AgentsText.unread("io") == general)
    }

    @Test func theNewRefusalsSayTheEnginesSentence() async throws {
        let r = try await rig()
        await scan(r, [J.file(), J.done(files: 1, high: 1)])
        for (reason, detail) in [("imported", "Another file loads this one with an @ line."), ("keep-list", "The list could not be read.")] {
            r.e.script("agents_plan", steps([J.refused(reason, detail)]))
            await r.m.plan(r.m.groups[0].files[0])
            #expect(r.m.moveLines.last?.text == detail && !r.m.needsScan)
        }
    }

    @Test func theFixedSkipsAreSaidOnlyForACompleteCheckWithAProject() async throws {
        let r = try await rig()
        await scan(r, [J.done()])
        #expect(r.m.skippedNote == nil)
        #expect(r.m.addProject("/Users/test/code/app"))
        #expect(r.m.skippedNote == AgentsText.skipped)
        await scan(r, [J.done(truncated: true)])
        #expect(r.m.skippedNote == nil)
    }

    @Test func theLineIsBackAfterARestartAndSaysNothingNew() async throws {
        let r = try await rig()
        await scan(r, [J.file(), J.done(files: 1, high: 1)])
        let keys = try #require(r.m.highKeys)
        #expect(r.poster.posted.count == 1)
        let stored = try #require(r.d.string(forKey: AlertWatcher.stateKey))
        #expect(keys.allSatisfy(stored.contains) && !stored.contains("AGENTS"), "hashes only")

        let (w, poster) = r.restarted()
        #expect(w.conditionsOn == [.agentFlagged])
        await w.feed(VitalsEvent(requestID: "v", pressure: "normal"))
        await w.feedAgents(keys, complete: true)
        // A notice sent from a task of its own would be there by now.
        await rest()
        #expect(poster.posted.isEmpty && w.conditionsOn.contains(.agentFlagged))
        // A check that did not reach everything keeps the line; a complete one corrects it.
        await w.feedAgents([], complete: false)
        #expect(w.conditionsOn.contains(.agentFlagged))
        await w.feedAgents([], complete: true)
        #expect(!w.conditionsOn.contains(.agentFlagged))
        #expect(!r.restarted().0.conditionsOn.contains(.agentFlagged))
    }
}
