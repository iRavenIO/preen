import Foundation
import Testing
@testable import PreenKit

// The "Wi-Fi networks" part of the Privacy page, with a scripted engine and made names.

private let inUseNote = "Preen cannot see which network this Mac is on. If you forget it, the Mac goes offline."
private let odd = "Cafe \u{202E} \n Guest"
private let long = "ABCDEFGHIJKLMNOPQRSTUVWXYZ012345"

private func decode(_ object: [String: Any]) -> EngineEvent {
    let data = try! JSONSerialization.data(withJSONObject: object)
    return try! EngineEvent.decode(line: data)
}

private func net(_ id: String, _ name: String, selectable: Bool = true, reason: String = "", current: String = "unknown") -> [String: Any] {
    ["id": id, "name": name, "selectable": selectable, "reason": reason, "current": current]
}

private func listEvent(_ rows: [[String: Any]], note: String = inUseNote, device: String = "en1") -> EngineEvent {
    decode(["type": "wifi_list", "request_id": "x", "device": device, "note": note, "networks": rows])
}

private func doneEvent(_ rows: [(String, String, String)]) -> EngineEvent {
    decode(["type": "wifi_forget_done", "request_id": "x",
            "results": rows.map { ["id": $0.0, "name": "other", "state": $0.1, "message": $0.2] }])
}

private func errorEvent(_ code: String, _ message: String) -> EngineEvent {
    .error(ErrorEvent(requestID: "x", code: code, message: message))
}

nonisolated(unsafe) private let three = [net("a", "Home"), net("b", odd), net("c", long)]
nonisolated(unsafe) private let mixed = [net("a", "Home", selectable: false, reason: "this Mac is on this network", current: "yes"),
                     net("b", "Broken", selectable: false, reason: "the name holds a control character", current: "no"),
                     net("c", "Cafe", current: "no")]

@MainActor
private struct Rig {
    let engine = ScriptedEngine()
    let clock = WifiClock()
    let owner: FakeOwnerCheck
    let model: WifiModel

    init(_ result: OwnerCheckResult = .approved, rows: [[String: Any]] = three, helper: Bool = true,
         minute: Bool = false) {
        let engine = engine, clock = clock
        let owner = FakeOwnerCheck(result, probe: { engine.requests.filter { $0.type == "wifi_forget" }.count })
        self.owner = owner
        let check: any OwnerCheck = minute
            ? OwnerLock(inner: owner, system: nil, time: .one, now: { clock.date.timeIntervalSince1970 }) : owner
        engine.script("wifi_list", [.event(listEvent(rows))])
        model = WifiModel(client: engine, ownerCheck: check, now: { clock.date })
        model.helperReady = helper
    }

    var forgets: [EngineRequest] { engine.requests.filter { $0.type == "wifi_forget" } }
    var reads: Int { engine.requests.filter { $0.type == "wifi_list" }.count }

    func confirm(_ ids: [String]) async {
        if model.state != .list { await model.load() }
        for id in ids { model.toggle(id) }
        model.ask()
        clock.advance(1)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct WifiModelTests {
    @Test func nothingIsReadOrPickedUntilAsked() async {
        let r = Rig()
        #expect(r.model.state == .notLoaded && r.engine.requests.isEmpty)
        await r.model.load()
        #expect(r.model.state == .list && r.model.picked.isEmpty && r.model.note == inUseNote)
        r.model.ask()
        #expect(r.model.state == .list, "nothing picked asks nothing")
    }

    @Test func loadingNoWifiAndFailure() async {
        let r = Rig()
        r.engine.script("wifi_list", [.hold])
        let t = Task { await r.model.load() }
        await waitUntil { r.model.state == .loading }
        r.engine.push(listEvent([], note: "This Mac has no Wi-Fi.", device: ""))
        r.engine.finishHeld()
        await t.value
        #expect(r.model.state == .noWifi)
        r.engine.script("wifi_list", [.event(errorEvent("wifi-failed", "the Wi-Fi networks could not be read: x"))])
        await r.model.load()
        #expect(r.model.state == .failed("the Wi-Fi networks could not be read: x"))
    }

    @Test func rowsThatCannotBePickedAndOddNames() async {
        let r = Rig(rows: mixed)
        await r.model.load()
        r.model.toggle("a"); r.model.toggle("b")
        #expect(r.model.picked.isEmpty)
        #expect(WifiText.reason(r.model.networks[0]) == "This Mac is on this network.")
        #expect(WifiText.reason(r.model.networks[1]) == "The name holds a control character.")
        #expect(WifiText.reason(r.model.networks[2]) == nil)
        let o = Rig()
        await o.model.load()
        #expect(o.model.networks.map(\.name) == ["Home", DisplayText.safe(odd), long])
        #expect(!o.model.networks[1].name.unicodeScalars.contains("\u{202E}"))
    }

    @Test func theHundredAndFirstPickIsRefused() async {
        let r = Rig(rows: (0..<101).map { net("n\($0)", "Net \($0)") })
        await r.model.load()
        for i in 0..<101 { r.model.toggle("n\(i)") }
        #expect(r.model.picked.count == 100 && !r.model.picked.contains("n100"))
    }

    @Test func anOldListDropsThePicks() async {
        let r = Rig()
        await r.confirm(["a"])
        r.clock.advance(wifiListLife)
        await r.model.forget()
        #expect(r.model.state == .list && r.model.stale && r.model.picked.isEmpty)
        #expect(r.owner.asked == 0 && r.forgets.isEmpty)
        r.model.toggle("a")
        #expect(r.model.picked.isEmpty)
        await r.model.load()
        #expect(!r.model.stale)
    }

    @Test func aProofThatOutlivesTheListSendsNothing() async {
        let engine = ScriptedEngine(), clock = WifiClock()
        engine.script("wifi_list", [.event(listEvent(three))])
        let model = WifiModel(client: engine, ownerCheck: SlowProof { clock.advance(wifiListLife) }, now: { clock.date })
        model.helperReady = true
        await model.load(); model.toggle("a"); model.ask(); clock.advance(1)
        await model.forget()
        #expect(model.state == .list && model.stale && !engine.requests.contains { $0.type == "wifi_forget" })
    }

    @Test func aListThatComesAfterTheResultWasLeftIsIgnored() async {
        let r = Rig()
        r.engine.scriptEach("wifi_list", [[.event(listEvent(three))], [.hold], [.event(listEvent([net("new", "New")]))]])
        r.engine.script("wifi_forget", [.event(doneEvent([("a", "gone", "")]))])
        await r.confirm(["a"])
        let t = Task { await r.model.forget() }
        await waitUntil { r.reads == 2 }
        await r.model.closeReport()
        #expect(r.model.networks.map(\.id) == ["new"])
        r.engine.push(listEvent([net("old", "Old")])); r.engine.finishHeld()
        await t.value
        #expect(r.model.state == .list && r.model.networks.map(\.id) == ["new"])
    }

    // MARK: The proof comes first

    @Test func nothingIsSentBeforeTheProofAndOnlyThePickedIdsOnce() async {
        let r = Rig()
        r.engine.script("wifi_forget", [.event(doneEvent([("a", "gone", ""), ("c", "gone", "")]))])
        await r.confirm(["c", "a"])
        #expect(r.forgets.isEmpty)
        await r.model.forget()
        #expect(r.owner.probes == [0], "the proof was asked before anything was sent")
        #expect(r.forgets == [.wifiForget(ids: ["a", "c"])])
        #expect(r.owner.reasons == ["forget 2 Wi-Fi networks as administrator"])
    }

    @Test(arguments: [OwnerCheckResult.refused, .cancelled, .unavailable])
    func withoutProofNothingIsSentAndThePicksStay(_ result: OwnerCheckResult) async {
        let r = Rig(result)
        await r.confirm(["a"])
        await r.model.forget()
        #expect(r.forgets.isEmpty && r.model.state == .list && r.model.picked == ["a"] && r.model.line == result.line)
    }

    @Test func aProofLessThanAMinuteOldIsNotAskedAgain() async {
        let r = Rig(minute: true)
        r.engine.script("wifi_forget", [.event(doneEvent([("a", "gone", "")]))])
        await r.confirm(["a"]); await r.model.forget()
        await r.model.closeReport()
        await r.confirm(["a"]); await r.model.forget()
        #expect(r.owner.asked == 1 && r.forgets.count == 2)
    }

    @Test func aSecondClickSendsNothingMore() async {
        let r = Rig()
        r.engine.script("wifi_forget", [.hold])
        await r.confirm(["a"])
        let first = Task { await r.model.forget() }
        let second = Task { await r.model.forget() }
        await waitUntil { r.forgets.count == 1 }
        await r.model.forget()
        r.engine.push(doneEvent([("a", "gone", "")])); r.engine.finishHeld()
        await first.value; await second.value
        #expect(r.forgets.count == 1 && r.owner.asked == 1)
    }

    @Test func theButtonWaitsBeforeItWorks() async {
        let r = Rig()
        await r.model.load(); r.model.toggle("a"); r.model.ask()
        await r.model.forget()
        #expect(r.owner.asked == 0 && r.model.state == .confirm)
    }

    // MARK: The helper

    @Test func withoutAHelperTheListIsReadAndNothingCanBeForgotten() async {
        let r = Rig(helper: false)
        await r.model.load(); r.model.toggle("a"); r.model.ask()
        #expect(r.model.state == .list && !r.model.canForget && r.owner.asked == 0)
    }

    @Test func aHelperThatWentAwayKeepsThePicks() async {
        let r = Rig()
        r.engine.script("wifi_forget", [.event(errorEvent("no-helper", "the helper is not available"))])
        await r.confirm(["a"]); await r.model.forget()
        #expect(r.model.state == .list && r.model.picked == ["a"] && r.model.line == WifiText.noHelper)
    }

    @Test(arguments: [("busy", "The helper is busy with another job. Nothing was forgotten."),
                      ("wifi-refused", "The helper could not forget the networks. Nothing was forgotten.")])
    func aBusyOrRefusingHelperKeepsThePicks(code: String, words: String) async {
        let r = Rig()
        r.engine.script("wifi_forget", [.event(errorEvent(code, words))])
        await r.confirm(["a"]); await r.model.forget()
        #expect(r.model.state == .list && r.model.picked == ["a"] && r.model.line == words)
    }

    @Test(arguments: ["The helper is older than this Preen and cannot forget networks.",
                      "The answer of the helper was lost, so some networks may be forgotten. List them again."])
    func theEnginesWordsForAnOldOrSilentHelper(_ words: String) async {
        let r = Rig()
        r.engine.script("wifi_forget", [.event(errorEvent("wifi-failed", words))])
        await r.confirm(["a"]); await r.model.forget()
        #expect(r.model.state == .failed(words) && r.model.picked.isEmpty)
    }

    @Test func aLostAnswerSaysToLookAgain() async {
        let r = Rig()
        r.engine.script("wifi_forget", [])
        await r.confirm(["a"]); await r.model.forget()
        #expect(r.model.state == .failed(WifiText.lost))
        await r.confirm(["a"])
        r.engine.script("wifi_forget", [.fail(.engineExited(EngineExit(status: 1)))])
        await r.model.forget()
        #expect(r.model.state == .failed(WifiText.lost))
    }

    @Test func eachResultStateAndAMixedResult() async {
        let r = Rig(rows: ["a", "b", "c", "d", "e", "f"].map { net($0, "Net \($0)") })
        r.engine.script("wifi_forget", [.event(doneEvent([
            ("a", "gone", ""), ("b", "still_there", "It is still there. It may have come back."),
            ("c", "not_listed", "It was not in the list any more."), ("d", "in_use", ""), ("e", "unknown", "")]))])
        await r.confirm(["a", "b", "c", "d", "e", "f"])
        await r.model.forget()
        guard case .done(let rows) = r.model.state else { Issue.record("\(r.model.state)"); return }
        #expect(rows.map(\.name) == ["Net a", "Net b", "Net c", "Net d", "Net e", "Net f"])
        #expect(rows.map(\.state) == [.gone, .stillThere, .notListed, .inUse, .unknown, .unknown])
        #expect(rows.map(WifiText.result) == ["Forgotten.", "It is still there. It may have come back.",
            "It was not in the list any more.", "It was kept.", "Look at the list again.", "Look at the list again."])
        for row in rows where row.state != .gone { #expect(!WifiText.result(row).contains("Forgotten")) }
        #expect(WifiText.summary(gone: 1, of: 6) == "Forgot 1 of 6 networks.")
        #expect(r.reads == 2, "the list is read again")
        await r.model.closeReport()
        #expect(r.model.state == .list && r.model.picked.isEmpty && r.reads == 2)
    }

    @Test func theWords() {
        #expect(WifiText.confirmTitle(1) == "Forget 1 network?")
        #expect(WifiText.forgetButton(3) == "Forget 3 networks")
        #expect(WifiText.noUndo == "This cannot be undone.")
        #expect(WifiText.keychain == "The saved password in the keychain stays, and you need it to join again. A network may come back from iCloud or from a profile of an organization.")
    }

    @Test func theNoteOfAnUnknownNetworkInUseIsForTheConfirmation() async {
        let r = Rig()
        await r.model.load()
        #expect(r.model.unknownInUse && r.model.note == inUseNote)
        let k = Rig(rows: mixed)
        k.engine.script("wifi_list", [.event(listEvent(mixed, note: ""))])
        await k.model.load()
        #expect(!k.model.unknownInUse && k.model.note.isEmpty)
    }

    // MARK: The window

    private func window(_ r: ScriptedEngine) async throws -> (AppModel, ModuleModel, FakeOwnerCheck) {
        r.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "s"), HelloModule(id: "privacy", title: "Privacy", summary: "s")],
            capabilities: [wifiNetworksCapability]))
        r.script("wifi_list", [.event(listEvent(three))])
        let owner = FakeOwnerCheck(.approved)
        let app = AppModel(client: r, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: owner)
        await app.start()
        app.chooseScreen("privacy")
        let m = try #require(app.modules.first { $0.isPrivacy })
        return (app, m, owner)
    }

    @Test func startingTheAppReadsNoNetworkAndAModuleWithoutTheCapabilityHasNone() async throws {
        let e = ScriptedEngine()
        let (app, m, _) = try await window(e)
        #expect(m.wifi?.state == .notLoaded && app.wifi === m.wifi)
        #expect(!e.requests.contains { $0.type == "wifi_list" })
        let plain = ScriptedEngine()
        plain.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            modules: [HelloModule(id: "privacy", title: "Privacy", summary: "s")]))
        let other = AppModel(client: plain, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: FakeOwnerCheck(.approved))
        await other.start()
        #expect(other.wifi == nil)
    }

    @Test func theCleanOfTheModuleNeverHoldsANetwork() async throws {
        let e = ScriptedEngine()
        let (_, m, _) = try await window(e)
        let w = try #require(m.wifi)
        await w.load(); w.toggle("a")
        #expect(m.selected.isEmpty && m.selectedCount == 0 && m.items.isEmpty)
        await m.clean()
        #expect(!e.requests.contains { $0.type == "plan" || $0.type == "wifi_forget" })
    }

    @Test func quittingAndChangingThePageWhileForgetting() async throws {
        let e = ScriptedEngine()
        let (app, m, _) = try await window(e)
        let w = try #require(m.wifi)
        w.helperReady = true
        e.script("wifi_forget", [.hold])
        await w.load(); w.toggle("a"); w.ask()
        #expect(!app.canSwitchScreen, "a question is waiting")
        try await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 30))
        let t = Task { await w.forget() }
        await waitUntil { w.isForgetting }
        #expect(app.quitDecision == .askToStop && app.anyBusy && app.quitAlertText == WifiText.quitAlert)
        #expect(app.chooseScreen("cleanup") && app.chooseScreen("privacy") && w.isForgetting)
        app.beginQuit()
        let stopped = Task { await app.stopForQuit() }
        await waitUntil { e.requests.contains { $0.type == "cancel" } }
        #expect(w.isForgetting, "the quit waits for the answer")
        await w.cancel()
        #expect(e.requests.filter { $0.type == "cancel" } == [.cancel(target: e.id(of: "wifi_forget") ?? "")])
        e.push(doneEvent([("a", "gone", "")])); e.finishHeld()
        await t.value; await stopped.value
        #expect(!w.isForgetting)
    }

    @Test func aQuitWhileTheProofIsOpenSendsNothing() async throws {
        let engine = ScriptedEngine()
        engine.script("wifi_list", [.event(listEvent(three))])
        let clock = WifiClock()
        let box = Box()
        let model = WifiModel(client: engine, ownerCheck: SlowProof { @MainActor in box.model?.withdraw() }, now: { clock.date })
        box.model = model
        model.helperReady = true
        await model.load(); model.toggle("a"); model.ask(); clock.advance(1)
        await model.forget()
        #expect(model.state == .list && !engine.requests.contains { $0.type == "wifi_forget" })
    }

    // MARK: No name is written down

    @Test func noNameReachesTheAppsLog() async throws {
        let name = "Zzz-Secret-Network"
        let list = #"{"type":"wifi_list","request_id":"%s","device":"en1","note":"","networks":[{"id":"a","name":"NAME","selectable":true,"reason":"","current":"no"}]}"#
            .replacingOccurrences(of: "NAME", with: name)
        let done = #"{"type":"wifi_forget_done","request_id":"%s","results":[{"id":"a","name":"NAME","state":"maybe","message":""}]}"#
            .replacingOccurrences(of: "NAME", with: name)
        let fake = try FakeEngine(arms: """
        hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"fake","capabilities":["wifi-networks"]}\\n' "$id";;
        wifi_list) printf '\(list)\\n' "$id";;
        wifi_forget) printf '\(done)\\n' "$id";;
        """)
        defer { fake.cleanup() }
        let client = fake.client()
        _ = try await client.hello()
        let model = WifiModel(client: client, ownerCheck: FakeOwnerCheck(.approved))
        model.helperReady = true
        await model.load()
        #expect(model.networks.map(\.name) == [name])
        model.toggle("a"); model.ask()
        try await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 30))
        // The answer cannot be read, which is the case in which the client writes a line to its log.
        await model.forget()
        let log = await client.recentLog()
        #expect(!log.isEmpty, "the client did log the broken answer")
        #expect(!log.joined().contains(name))
        if case .failed(let words) = model.state { #expect(!words.contains(name)) } else { Issue.record("\(model.state)") }
        try await stop(client)
    }
}

@MainActor private final class Box { weak var model: WifiModel? }

private struct SlowProof: OwnerCheck {
    let meanwhile: @Sendable @MainActor () -> Void
    init(_ meanwhile: @escaping @Sendable @MainActor () -> Void) { self.meanwhile = meanwhile }
    func confirm(reason: String) async -> OwnerCheckResult {
        await meanwhile()
        return .approved
    }
}

private final class WifiClock: @unchecked Sendable {
    private let lock = NSLock()
    private var time = Date(timeIntervalSince1970: 1_700_000_000)
    var date: Date { lock.withLock { time } }
    func advance(_ seconds: TimeInterval) { lock.withLock { time += seconds } }
}
