import Foundation
import Testing
@testable import PreenKit

// What a quit asks while a change is under way, and what two models keep when a reading or a clearing fails.

@MainActor
private func waitUntil(_ what: String, _ condition: @MainActor () -> Bool) async throws {
    for _ in 0..<500 {
        if condition() { return }
        try await Task.sleep(for: .milliseconds(10))
    }
    Issue.record("waited for \(what) in vain")
}

@MainActor
private func startedApp(_ e: ScriptedEngine, caps: [String], preferences: Preferences) async -> AppModel {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    let app = AppModel(client: e, preferences: preferences)
    await app.start()
    return app
}

@MainActor
struct QuitQuestionTests {
    private func protectionRun(dry: Bool) async throws -> (ScriptedEngine, AppModel, Task<Void, Never>) {
        let e = ScriptedEngine()
        let preferences = Preferences(store: MemoryPreferenceStore())
        preferences.developerMode = dry
        let app = await startedApp(e, caps: ["protect"], preferences: preferences)
        let m = try #require(app.protection)
        m.dryRun = dry
        let finding = ProtectFinding(id: "f1")
        e.script("protect_scan", [.event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: "found",
                                                                              findings: [finding])))])
        await m.scan()
        #expect(m.ticked == ["f1"])
        e.script("protect_plan", [.event(.protectPlanDone(ProtectPlanDoneEvent(
            requestID: "x", plan: "pl1", expiresIn: 600, deletePermanently: false, deleteCount: 0, deleteSize: 0,
            items: [ProtectPlanItem(findingID: "f1", choice: .quarantine)])))])
        await m.makePlan()
        #expect(m.planDry == dry)
        e.script("protect_execute", [.hold])
        let run = Task { await m.confirm() }
        try await waitUntil("the run") { m.phase == .running }
        return (e, app, run)
    }

    @Test func aRealProtectionRunAsksToStop() async throws {
        let (_, app, run) = try await protectionRun(dry: false)
        #expect(app.quitDecision == .askToStop)
        #expect(app.quitAlertText == ExtensionsText.quitAlert)
        run.cancel()
    }

    @Test func aDryProtectionRunQuitsAtOnce() async throws {
        let (_, app, run) = try await protectionRun(dry: true)
        #expect(app.quitDecision == .quitNow)
        run.cancel()
    }

    @Test func aStartupChangeAsksToStop() async throws {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: ["startup"]))
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        let s = try #require(app.startup)
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "snap1", taken: "2026-11-15T10:00:00Z",
                                                         rows: [suAlpha])))])
        await s.screenAppeared()
        e.gateStartupChange()
        e.script("startup_change", [.event(.startupDone(StartupDoneEvent(
            requestID: "x", action: "disable", state: "done", reason: "", label: "com.example.alpha", kind: "agent",
            scope: "user", trashedTo: "")))])
        s.ask(.disable, suAlpha)
        clock.advance(1)
        let task = Task { await s.confirm() }
        try await waitUntil("the change") { s.activity == .changing(name: "Alpha", action: .disable) }
        #expect(app.quitDecision == .askToStop)
        #expect(app.quitAlertText == ExtensionsText.quitAlert)
        e.releaseStartupChange()
        await task.value
    }
}

private struct Unclearable: DataEngine {
    struct Refused: Error {}
    let clears: Bool
    func dataState() async throws -> DataState { DataState(incoming: "", kinds: []) }
    func dataIndex(_ index: String) async throws -> [DataIndexEntry] { [] }
    func dataInstall(kind: String, file: String) async throws {}
    func dataClear() async throws { if !clears { throw Refused() } }
}

private struct NoAccountConnector: ServerConnector {
    func facts(_ address: URL) async throws -> ServerFacts { ServerFacts(client: "c", space: "s") }
    @MainActor func account(_ address: URL, facts: ServerFacts) -> (service: AccountService, source: DataSource?)? { nil }
    func release(_ address: URL, client: String) async -> Bool { true }
}

@MainActor
struct KeptStateTests {
    @Test func aReadingWithoutTheDiskKeepsLowDiskOpen() async {
        let e = ScriptedEngine(), clock = MemoryClock(), poster = FakeAlertPoster()
        let app = await startedApp(e, caps: ["memory", "vitals"], preferences: Preferences(store: MemoryPreferenceStore()))
        let w = AlertWatcher(app: app, client: e, poster: poster, store: MemoryPreferenceStore(), ticker: clock,
                             now: { clock.date }, system: FixedSystemState())
        let gb: Int64 = 1_000_000_000
        await w.feed(VitalsEvent(requestID: "x", disk: VitalsEvent.Disk(total: 500 * gb, free: 5 * gb, freePurgeable: 0),
                                 pressure: "normal"))
        #expect(w.conditionsOn == [.lowDisk])
        await w.feed(VitalsEvent(requestID: "y", pressure: "normal"))
        #expect(w.conditionsOn == [.lowDisk])
    }

    private func address(after clears: Bool) async -> String? {
        let store = MemoryPreferenceStore()
        store.set("https://old.example", forKey: ServerModel.lastAddressKey)
        store.set("https://new.example", forKey: ServerSetting.chosenKey)
        let server = ServerModel(connector: NoAccountConnector(), store: store, engine: Unclearable(clears: clears),
                                 environment: [:], choosable: true)
        await server.look()
        return store.string(forKey: ServerModel.lastAddressKey)
    }

    @Test func theNewAddressIsKeptOnlyWhenTheFilesWereCleared() async {
        #expect(await address(after: false) == "https://old.example")
        #expect(await address(after: true) == "https://new.example")
    }
}
