import Foundation
import Testing
@testable import PreenKit

// MARK: A stopped helper can be started again

@MainActor
private func readyApp(_ e: ScriptedEngine) async -> AppModel {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")],
                                        capabilities: ["memory", "startup", "overview"]))
    e.script("scan", scanSteps([item("a", size: 100)], groups: [group("g1", items: 1, size: 100)]))
    let app = AppModel(client: e, preferences: kitDevPrefs())
    await app.start()
    return app
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct RestartTests {
    @Test func afterTheHelperStoppedRestartMakesAScanWorkAgain() async {
        let e = ScriptedEngine()
        let app = await readyApp(e)
        let old = app.modules[0]
        e.exitEngine(EngineExit(status: 7))
        await waitUntil("the module to fail") { if case .failed = app.modules[0].state { true } else { false } }
        #expect(old.engineStopped && old.canRestart)
        #expect(app.memory?.engineGone == EngineText.stopped && app.startup?.engineGone == EngineText.stopped)
        await waitUntil("the Overview to fail") { if case .failed = app.overview?.state { true } else { false } }
        #expect(app.overview?.engineStopped == true && app.overview?.canRestart == true)
        // Every "Try Again" fails for good while the process is gone.
        await old.scan()
        guard case .failed = old.state else { Issue.record("a scan on a stopped helper must fail"); return }

        await old.restart()
        #expect(e.restarts == 1)
        #expect(app.state == .ready)
        let fresh = app.modules[0]
        #expect(fresh !== old, "the models are made again")
        #expect(fresh.state == .start && !fresh.engineStopped)
        #expect(app.memory?.engineGone == nil && app.startup?.engineGone == nil)
        #expect(app.overview?.state == .start)
        e.script("scan", scanSteps([item("a", size: 100)], groups: [group("g1", items: 1, size: 100)]))
        await fresh.scan()
        #expect(fresh.state == .results)
        #expect(fresh.items.map(\.id) == ["a"])
    }

    @Test func aSecondExitIsHandledAndCanBeRestartedAgain() async {
        let e = ScriptedEngine()
        let app = await readyApp(e)
        e.exitEngine(EngineExit(status: 1))
        await waitUntil("the first failure") { if case .failed = app.modules[0].state { true } else { false } }
        await app.modules[0].restart()
        #expect(app.modules[0].state == .start)
        e.exitEngine(EngineExit(status: 2, bySignal: true))
        await waitUntil("the second failure") { if case .failed = app.modules[0].state { true } else { false } }
        guard case .failed(let message, _) = app.modules[0].state else { return }
        #expect(message == "Preen's helper was stopped by the system. Restart it to go on.")
        #expect(app.modules[0].engineStopped && app.modules[0].canRestart)
        await app.modules[0].restart()
        #expect(e.restarts == 2 && app.state == .ready && app.modules[0].state == .start)
    }

    @Test func memoryAndStartupRestartToo() async {
        let e = ScriptedEngine()
        let app = await readyApp(e)
        e.exitEngine(EngineExit(status: 4))
        await waitUntil("memory to notice") { app.memory?.engineGone != nil }
        let memory = app.memory
        #expect(memory?.canRestart == true && app.startup?.canRestart == true)
        await memory?.restart()
        #expect(app.memory !== memory && app.memory?.engineGone == nil && e.restarts == 1)
        e.exitEngine(EngineExit(status: 4))
        await waitUntil("startup to notice again") { app.startup?.engineGone != nil }
        await app.startup?.restart()
        #expect(app.startup?.engineGone == nil && e.restarts == 2)
    }

    @Test func aFailedLaunchCanBeTriedAgain() async {
        let e = ScriptedEngine()
        e.helloResult = .failure(.launchFailed("no engine"))
        let app = AppModel(client: e, preferences: kitDevPrefs())
        await app.start()
        guard case .failed = app.state else { Issue.record("not failed: \(app.state)"); return }
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")]))
        await app.restartEngine()
        #expect(app.state == .ready && app.modules.count == 1)
    }

    @Test func theDoneScreenAfterAStopOffersARestartAndNoWordEngine() async {
        let e = ScriptedEngine()
        let clock = Clock()
        e.script("scan", scanSteps([item("a", size: 100)], groups: [group("g1", items: 1, size: 100)]))
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", bytes: 100, dry: false), runDone(SummaryBody(deleted: 1, freedBytes: 100, dryRun: false))])
        let m = makeModel(e, clock: clock, developerMode: false)
        await m.scan()
        await cleanReal(m, clock)
        guard case .done = m.state else { Issue.record("not done: \(m.state)"); return }
        await m.engineDidExit(EngineExit(status: 2))
        #expect(m.engineStopped)
        #expect(m.notice == "This report is complete. Preen's helper stopped: restart it to scan again.")
        #expect(!(m.notice ?? "").localizedCaseInsensitiveContains("engine"))
    }
}
