import Foundation
import Testing
@testable import PreenKit

@MainActor
struct AccessGateTests {
    let locs = [
        StatusLocation(id: "trash", title: "Trash", state: "not readable"),
        StatusLocation(id: "downloads", title: "Downloads", state: "not readable"),
        StatusLocation(id: "caches", title: "Caches", state: "readable"),
        StatusLocation(id: "x", title: "Other", state: "not present"),
    ]

    @Test func deniedShowsFirstLaunchWithUnreadableTitles() {
        #expect(AccessGate.screen(access: .denied, locations: locs, continued: false)
                == .firstLaunch(unreadable: ["Trash", "Downloads"]))
    }

    @Test func grantedAndUnknownShowNothing() {
        #expect(AccessGate.screen(access: .granted, locations: locs, continued: false) == .none)
        #expect(AccessGate.screen(access: .unknown, locations: locs, continued: false) == .none)
    }

    @Test func continuingHidesIt() {
        #expect(AccessGate.screen(access: .denied, locations: locs, continued: true) == .none)
    }

    @Test func deniedWithoutLocationsStillShows() {
        #expect(AccessGate.screen(access: .denied, locations: [], continued: false) == .firstLaunch(unreadable: []))
    }

    @Test func emptyTitleFallsBackToId() {
        let l = [StatusLocation(id: "trash", title: "", state: "not readable")]
        #expect(AccessGate.screen(access: .denied, locations: l, continued: false) == .firstLaunch(unreadable: ["trash"]))
    }

    @Test func appModelFlowDeniedContinueThenGranted() async {
        let e = ScriptedEngine()
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "denied", locations: locs)))])
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        #expect(app.accessScreen == .firstLaunch(unreadable: ["Trash", "Downloads"]))
        app.continueWithoutAccess()
        #expect(app.accessScreen == .none)
        // Coming back to the front asks again; granted keeps it hidden.
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted", locations: locs)))])
        await app.recheckAccess()
        #expect(app.access == .granted)
        #expect(app.accessScreen == .none)
        await app.shutdown()
    }

    @Test func screenGoesAwayWhenAccessTurnsGranted() async {
        let e = ScriptedEngine()
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "denied", locations: locs)))])
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        #expect(app.accessScreen != .none)
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        await app.recheckAccess()
        #expect(app.accessScreen == .none)
        await app.shutdown()
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ScanStallTests {
    @Test func stallsAfterFiveQuietSecondsAndClearsOnEvent() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let clock = Clock()
        let m = makeModel(e, clock: clock)
        let t = Task { await m.scan() }
        await waitUntil("scanning") { if case .scanning = m.state { true } else { false } }
        m.refreshStall()
        #expect(!m.scanLooksStalled)
        clock.advance(4)
        m.refreshStall()
        #expect(!m.scanLooksStalled)
        clock.advance(1)
        m.refreshStall()
        #expect(m.scanLooksStalled)
        e.push(.progress(ProgressEvent(requestID: "x", items: 1, bytes: 1)))
        await waitUntil("event seen") { !m.scanLooksStalled }
        clock.advance(6)
        m.refreshStall()
        #expect(m.scanLooksStalled)
        e.push(.item(ItemEvent(requestID: "x", item: item("a", size: 7))))
        await waitUntil("item seen") { !m.scanLooksStalled }
        e.finishHeld()
        await finish(t)
        clock.advance(60)
        m.refreshStall()
        #expect(!m.scanLooksStalled)
    }

    @Test func notStalledOutsideScanning() async {
        let (m, _, clock) = await scanned()
        clock.advance(60)
        m.refreshStall()
        #expect(!m.scanLooksStalled)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct StepSevenTests {
    /// A scan with two never-auto items, so two questions are asked.
    private func asking() async -> (ModuleModel, ScriptedEngine, Clock) {
        let e = ScriptedEngine()
        e.script("scan", scanSteps([item("a"), item("n1", group: "g2", risk: "never-auto", size: 500, pre: false),
                                    item("n2", group: "g2", risk: "never-auto", size: 700, pre: false)],
                                   groups: [group("g1", items: 1, size: 100), group("g2", items: 2, size: 1200)]))
        let clock = Clock()
        let m = makeModel(e, clock: clock)
        await m.scan()
        m.toggleGroup("g2")
        await m.clean()
        return (m, e, clock)
    }

    @Test func answerForAnotherItemIsRefused() async {
        let (m, _, clock) = await asking()
        clock.advance(1)
        await m.answerConfirmation(itemID: "n2", yes: true)
        #expect(m.pendingConfirmations.map(\.itemID) == ["n1", "n2"])
        #expect(m.confirmed.isEmpty)
    }

    @Test func doubleClickOnYesConfirmsOnlyOneItem() async {
        let (m, _, clock) = await asking()
        clock.advance(1)
        // The card for n1 is clicked twice; both clicks carry n1.
        await m.answerConfirmation(itemID: "n1", yes: true)
        await m.answerConfirmation(itemID: "n1", yes: true)
        #expect(m.confirmed == ["n1": true])
        #expect(m.currentConfirmation?.itemID == "n2")
    }

    @Test func yesWaitsHalfASecondForEachNewItem() async {
        let (m, e, clock) = await asking()
        #expect(!m.canAnswerYes)
        await m.answerConfirmation(itemID: "n1", yes: true)
        #expect(m.pendingConfirmations.count == 2, "too early")
        clock.advance(0.4)
        #expect(!m.canAnswerYes)
        clock.advance(0.1)
        #expect(m.canAnswerYes)
        await m.answerConfirmation(itemID: "n1", yes: true)
        // The next item starts unarmed again, even with the same clock.
        #expect(m.currentConfirmation?.itemID == "n2")
        #expect(!m.canAnswerYes)
        await m.answerConfirmation(itemID: "n2", yes: true)
        #expect(m.confirmed == ["n1": true])
        clock.advance(0.5)
        e.script("plan", [planReady(accepted: ["a", "n1", "n2"])])
        e.script("execute", [runDone(SummaryBody(deleted: 3, dryRun: true))])
        await m.answerConfirmation(itemID: "n2", yes: true)
        #expect(m.confirmed == ["n1": true, "n2": true])
    }

    @Test func noAndCancelWorkAtOnce() async {
        let (m, _, _) = await asking()
        await m.answerConfirmation(itemID: "n1", yes: false)
        #expect(m.currentConfirmation?.itemID == "n2")
        m.cancelConfirmations()
        #expect(m.pendingConfirmations.isEmpty)
    }

    @Test func ignoreIsRefusedWhileAsking() async {
        let (m, e, _) = await asking()
        e.script("ignore", [.event(.ignore(IgnoreEvent(requestID: "x", module: "cleanup", paths: ["/Users/t/a"])))])
        let a = m.items.first { $0.id == "a" }!
        await m.addToIgnore(a)
        #expect(!e.requests.contains { $0.type == "ignore" })
        #expect(m.items.contains { $0.id == "a" })
    }

    @Test func interruptedDryRunSaysNothingWasRemoved() async {
        let (m, e, _) = await scanned()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", dry: true), .fail(.badEvent("x"))])
        await m.clean()
        guard case .interrupted(let msg, _, _, let dry) = m.state else { Issue.record("\(m.state)"); return }
        #expect(dry)
        #expect(msg.contains("dry run was interrupted") && msg.contains("Nothing was removed."))
        #expect(!msg.contains("removed. The operations") || msg.contains("Nothing was removed."))
        #expect(!msg.contains("may already have been removed"))
    }

    @Test func interruptedRealRunKeepsTheWarning() async {
        let (m, e, clock) = await scanned()
        m.dryRun = false
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", dry: false), .fail(.badEvent("x"))])
        await cleanReal(m, clock)
        guard case .interrupted(let msg, _, _, let dry) = m.state else { Issue.record("\(m.state)"); return }
        #expect(!dry)
        #expect(msg.contains("may already have been removed"))
    }

    private func appWithRun(dry: Bool) async -> (AppModel, ScriptedEngine) {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "s")], logPath: "/x/operations.jsonl"))
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        e.script("scan", scanSteps([item("a", size: 100)], groups: [group("g1", items: 1, size: 100)]))
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", dry: dry), .hold])
        e.onCancel = [.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, dryRun: dry)))]
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        let m = app.modules[0]
        await m.scan()
        m.dryRun = dry
        let t = Task { @MainActor in
            if dry { await m.clean() } else { await cleanRealWaiting(m) }
        }
        await waitUntil("running") { if case .running(1, _, _, _) = m.state { true } else { false } }
        _ = t
        return (app, e)
    }

    @Test func quitAsksOnlyDuringARealRun() async {
        let (real, er) = await appWithRun(dry: false)
        #expect(real.quitDecision == .askToStop)
        er.finishHeld()
        await real.shutdown()
        let (dry, ed) = await appWithRun(dry: true)
        #expect(dry.quitDecision == .quitNow)
        ed.finishHeld()
        await dry.shutdown()
    }

    @Test func quitWithNothingRunningDoesNotAsk() async {
        let e = ScriptedEngine()
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        #expect(app.quitDecision == .quitNow)
        await app.shutdown()
    }

    @Test func stopForQuitCancelsTheRunAndWaitsForIt() async {
        let (app, e) = await appWithRun(dry: false)
        let t = Task { await app.stopForQuit() }
        await waitUntil("quitting") { app.quitting }
        await finish(t)
        #expect(e.requests.contains { if case .cancel = $0 { true } else { false } })
        #expect(!app.modules[0].isBusy)
        await app.shutdown()
    }

    @Test func busyModuleHidesFirstLaunchAndFreezesTheSidebar() async {
        let (app, e) = await appWithRun(dry: false)
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "denied",
            locations: [StatusLocation(id: "trash", title: "Trash", state: "not readable")])))])
        await app.recheckAccess()
        #expect(app.access == .denied)
        #expect(app.anyBusy)
        #expect(app.accessScreen == .none)
        e.finishHeld()
        await waitUntil("not busy") { !app.anyBusy }
        // The report is showing, so still no first-launch screen; back at Start it appears.
        #expect(app.accessScreen == .none)
        app.modules[0].startOver()
        #expect(app.accessScreen == .firstLaunch(unreadable: ["Trash"]))
        await app.shutdown()
    }

    @Test func confirmingCountsAsBusy() async {
        let (m, _, _) = await asking()
        #expect(m.isBusy)
        m.cancelConfirmations()
        #expect(!m.isBusy)
    }

    @Test func logPathComesFromHelloAndStatus() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t", logPath: "/a/log.jsonl"))
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        #expect(app.logPath == "/a/log.jsonl")
        #expect(app.modules[0].logPath == "/a/log.jsonl")
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted", logPath: "/b/log.jsonl")))])
        await app.recheckAccess()
        #expect(app.logPath == "/b/log.jsonl")
        #expect(app.modules[0].logPath == "/b/log.jsonl")
        await app.shutdown()
    }

    @Test func logURLUsesTheReportedPathAndFallsBack() {
        let home = URL(fileURLWithPath: "/h")
        #expect(PreenKit.operationsLogURL(reported: "/r/ops.jsonl", home: home).path == "/r/ops.jsonl")
        #expect(PreenKit.operationsLogURL(reported: nil, home: home).path == "/h/Library/Application Support/preen/operations.jsonl")
        #expect(PreenKit.operationsLogURL(reported: "", home: home).path == "/h/Library/Application Support/preen/operations.jsonl")
    }

    @Test func logPathDecodes() throws {
        let hello = #"{"type":"hello","request_id":"1","protocol":1,"version":"x","log_path":"/p/o.jsonl"}"#
        guard case .hello(let h) = try EngineEvent.decode(line: Data(hello.utf8)) else { Issue.record("not hello"); return }
        #expect(h.logPath == "/p/o.jsonl")
        let st = #"{"type":"status","request_id":"3","full_disk_access":"granted","locations":[],"log_path":"/p/o.jsonl"}"#
        guard case .status(let s) = try EngineEvent.decode(line: Data(st.utf8)) else { Issue.record("not status"); return }
        #expect(s.logPath == "/p/o.jsonl")
        let old = #"{"type":"hello","request_id":"1","protocol":1,"version":"x"}"#
        guard case .hello(let h2) = try EngineEvent.decode(line: Data(old.utf8)) else { return }
        #expect(h2.logPath == "")
    }

    @Test func startTwiceKeepsModulesAndTheRun() async {
        let (app, e) = await appWithRun(dry: false)
        let m = app.modules[0]
        await app.start()   // a window opened again runs this
        #expect(app.modules.count == 1 && app.modules[0] === m)
        #expect(app.state == .ready)
        if case .running = m.state {} else { Issue.record("run lost: \(m.state)") }
        #expect(app.quitDecision == .askToStop)
        #expect(!app.closingLastWindowQuits)
        e.finishHeld()
        await app.shutdown()
    }

    @Test func startAgainAfterAFailureStillRetries() async {
        let e = ScriptedEngine()
        e.helloResult = .failure(.protocolMismatch(app: 1, engine: 9))
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        guard case .failed = app.state else { Issue.record("\(app.state)"); return }
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t"))
        await app.start()
        #expect(app.state == .ready)
        await app.shutdown()
    }

    @Test func closingTheLastWindowQuitsOnlyWithoutARealRun() async {
        let e = ScriptedEngine()
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        #expect(app.closingLastWindowQuits)
        await app.shutdown()
        let (dry, ed) = await appWithRun(dry: true)
        #expect(dry.closingLastWindowQuits)
        ed.finishHeld()
        await dry.shutdown()
    }

    @Test func secondQuitIsRecognised() async {
        let (app, e) = await appWithRun(dry: false)
        #expect(app.quitDecision == .askToStop)
        app.beginQuit()
        #expect(app.quitDecision == .alreadyQuitting)
        #expect(app.closingLastWindowQuits)
        e.finishHeld()
        await app.shutdown()
    }

    @Test func firstLaunchWaitsForStartAfterARun() async {
        let (app, e) = await appWithRun(dry: false)
        let m = app.modules[0]
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "denied",
            locations: [StatusLocation(id: "trash", title: "Trash", state: "not readable")])))])
        e.finishHeld()
        await waitUntil("not running") { if case .running = m.state { false } else { true } }
        await app.recheckAccess()
        // The report is on screen: no first-launch screen over it.
        #expect(app.access == .denied)
        #expect(app.accessScreen == .none)
        m.startOver()
        #expect(app.accessScreen == .firstLaunch(unreadable: ["Trash"]))
        await app.shutdown()
    }
}
