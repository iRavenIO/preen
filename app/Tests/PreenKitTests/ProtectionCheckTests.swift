import Foundation
import Testing
@testable import PreenKit

@MainActor private var checkKeep: [AnyObject] = []

/// "Check a File" on the Malware page: a check has a model of its own, and the last full scan stays.
@MainActor
struct ProtectionCheckTests {
    private let bad = ProtectFinding(id: "c1", path: "/Users/me/Downloads/tool", size: 2_000, group: .malware, family: "Evil",
                                     source: "Preen", description: "ESET malware-ioc, https://github.com/eset/malware-ioc/")

    private func done(_ scan: String, _ verdict: String, _ f: [ProtectFinding] = [], notes: [String] = [], notRead: [String] = [],
                      incomplete: [String] = []) -> Step {
        .event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: scan, verdict: verdict, findings: f, notes: notes,
                                                     notRead: notRead, incomplete: incomplete)))
    }

    private func setup(_ e: ScriptedEngine, caps: [String] = ["protect", "protect-check","self-update"]) async -> (AppModel, ProtectionModel) {
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        let m = app.protection!
        checkKeep.append(app); checkKeep.append(m)
        return (app, m)
    }

    private func checks(_ e: ScriptedEngine) -> [EngineRequest] {
        e.requests.filter { if case .protectCheck = $0 { true } else { false } }
    }

    @Test func withoutTheCapabilityNothingIsAsked() async {
        let e = ScriptedEngine()
        let (_, m) = await setup(e, caps: ["protect"])
        #expect(!m.offersCheck)
        await m.checkItems(["/tmp/a"])
        #expect(checks(e).isEmpty && m.check == nil && m.checkLine == nil)
    }

    @Test func aCheckKeepsTheLastFullScan() async throws {
        let e = ScriptedEngine()
        e.script("protect_scan", [done("p1", "found", [ProtectFinding(id: "f1", path: "/Users/me/evil", group: .malware)])])
        e.script("protect_check", [done("p2", "clean")])
        let (_, m) = await setup(e)
        var told = 0
        m.onThreats = { _ in told += 1 }
        await m.scan()
        let at = m.scannedAt, verdict = m.lastVerdict
        await m.checkItems(["/Users/me/Downloads/tool"])
        #expect(checks(e) == [.protectCheck(path: "/Users/me/Downloads/tool")])
        let c = try #require(m.check)
        #expect(m.active === c && c.phase == .results && c.checkedName == "tool")
        #expect(m.result?.scan == "p1" && m.scannedAt == at && m.lastVerdict == verdict && told == 1)
        m.closeCheck()
        #expect(m.active === m && m.phase == .results && m.ticked == ["f1"])
        // The engine keeps one answer: the older list says so and plans nothing.
        #expect(m.isOutdated && !m.canAct)
        await m.scan()
        #expect(!m.isOutdated && m.canAct)
    }

    @Test func stopBringsBackWhatWasShown() async throws {
        let e = ScriptedEngine()
        e.script("protect_check", [.event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "/a"))), .hold])
        e.onCancel = [.error(ErrorEvent(requestID: "x", code: "cancelled", message: "cancelled"))]
        let (app, m) = await setup(e)
        #expect(app.chooseScreen(AppModel.protectionID))
        let t = Task { await m.checkItems(["/a/b.app"]) }
        await waitUntil("the progress") { m.check?.progress != nil }
        #expect(m.active.phase == .scanning && m.active.checkedName == "b.app" && app.anyBusy && app.canStop)
        #expect(app.screenIsScanning(AppModel.protectionID))
        await app.stopCurrent()
        await t.value
        #expect(m.check == nil && m.phase == .idle && !m.isOutdated && !app.anyBusy)
    }

    @Test func aFullScanWaitsForTheCheck() async {
        let e = ScriptedEngine()
        e.script("protect_check", [.event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "/a"))), .hold])
        e.script("protect_scan", [done("p2", "clean")])
        let (_, m) = await setup(e)
        let t = Task { await m.checkItems(["/a/b"]) }
        await waitUntil("the check") { m.check?.progress != nil }
        let s = Task { await m.scan() }
        await waitUntil("it waits") { m.phase == .scanning }
        #expect(!e.requests.contains(.protectScan))
        await m.stop()
        await s.value
        #expect(m.phase == .idle && m.check?.phase == .scanning, "Stop of the waiting scan leaves the check alone")
        e.finishHeld()
        await t.value
    }

    @Test func twoItemsAtOnceAreRefused() async {
        let e = ScriptedEngine()
        let (_, m) = await setup(e)
        await m.checkItems(["/a", "/b"])
        #expect(checks(e).isEmpty && m.check == nil && m.checkLine == ProtectText.checkOne)
        await m.checkItems([""])
        #expect(checks(e).isEmpty && m.checkLine == ProtectText.checkNoFile)
    }

    @Test func onlyACleanVerdictSaysNoThreats() async throws {
        let e = ScriptedEngine()
        e.script("protect_check", [done("p1", "incomplete", notes: ["1 link was not followed."], notRead: ["/a/x (no permission)"],
                                        incomplete: ["/a/y (the file is too large)", "/a/x (no permission)"])])
        let (_, m) = await setup(e)
        await m.checkItems(["/a"])
        let r = try #require(m.check?.result)
        let head = ProtectText.checkVerdict(r, name: "a", at: nil)
        #expect(!head.contains("No threats") && head.contains("Not everything"))
        #expect(ProtectText.unreadLines(r) == ["/a/x (no permission)", "/a/y (the file is too large)"])
        #expect(ProtectText.noteLines(r) == ["1 link was not followed."])
        #expect(ProtectText.checkVerdict(ProtectScanDoneEvent(verdict: "clean"), name: "a", at: nil) == "No threats found in \u{201C}a\u{201D}.")
        #expect(!ProtectText.checkVerdict(ProtectScanDoneEvent(verdict: "new"), name: "a", at: nil).contains("No threats"))
        #expect(ProtectText.checkVerdict(ProtectScanDoneEvent(verdict: "found", findings: [bad], notRead: ["z"]), name: "a", at: nil)
                == "1 threat found in \u{201C}a\u{201D}. Not everything in it was checked.")
    }

    @Test func aFindingIsPlannedFromTheChecksOwnScan() async throws {
        let e = ScriptedEngine()
        e.script("protect_check", [done("p7", "found", [bad])])
        e.script("protect_plan", [.event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "pl1", expiresIn: 600,
            deletePermanently: false, deleteCount: 0, deleteSize: 0, items: [ProtectPlanItem(findingID: "c1", choice: .quarantine)])))])
        let (_, m) = await setup(e)
        await m.checkItems(["/Users/me/Downloads/tool"])
        let c = try #require(m.check)
        #expect(c.ticked == ["c1"] && ProtectText.rule(bad) == "ESET malware-ioc, https://github.com/eset/malware-ioc/")
        await c.makePlan()
        #expect(c.phase == .confirming && e.requests.contains(.protectPlan(scan: "p7", picks: ["c1"], keeps: [], deletePermanently: false)))
        m.closeCheck()
        #expect(m.check === c, "a question is answered first")
        c.cancelPlan(); m.closeCheck()
        #expect(m.check == nil)
    }

    @Test func aCheckThatFailsSaysSoAndLeadsBack() async {
        let e = ScriptedEngine()
        e.script("protect_check", [.event(.error(ErrorEvent(requestID: "x", code: "protect-failed", message: "no")))])
        let (_, m) = await setup(e)
        await m.checkItems(["/a"])
        #expect(m.check?.phase == .failed("no") && m.phase == .idle)
        m.closeCheck()
        #expect(m.active === m)
    }
}
