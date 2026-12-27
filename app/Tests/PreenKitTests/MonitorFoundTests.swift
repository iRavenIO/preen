import Foundation
import Testing
@testable import PreenKit

// What real-time protection found, against a fake helper and a scripted engine. No request leaves the test.

private func entry(_ id: String = "0123456789abcdef", path: String = "/Users/t/Downloads/evil", family: String = "Evil",
                   group: String = "malware", held: Bool = true, kept: Bool = false, lasts: Bool = true,
                   found: Int = 100, sha: String = "aa", started: Bool = false) -> [String: Any] {
    ["id": id, "path": path, "family": family, "group": group, "severity": "malware", "source": "preen",
     "description": "", "sha256": sha, "started": started, "by": "file", "held": held, "kept": kept, "kept_lasts": lasts, "found": found,
     "last_stopped": 0, "stopped": 2]
}

/// A helper with one list: `monitor_status` carries its count, keep and unkeep are answered as told.
private final class FoundHelper: HelperClient, @unchecked Sendable {
    private let lock = NSLock()
    private var _ops: [[String: String]] = []
    var seq = 1
    var list: [[String: Any]] = []
    var change: [String: Any] = ["type": "ok"]
    var old = false
    /// A helper from before moved files: it knows monitor_found and no field "moved".
    var beforeMoved = false
    var askedMoved: [Bool] = []
    var more = 0
    var connected = true

    var ops: [[String: String]] { lock.withLock { _ops } }
    func count(_ op: String) -> Int { ops.filter { $0["op"] == op }.count }
    func ownTeam() -> String? { nil }
    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> {
        let sent = (try? JSONSerialization.jsonObject(with: request.json)) as? [String: Any] ?? [:]
        let asked = sent.compactMapValues { $0 as? String }
        lock.withLock {
            _ops.append(asked)
            if asked["op"] == "monitor_found" { askedMoved.append(sent["moved"] as? Bool == true) }
        }
        var o: [String: Any]
        switch asked["op"] {
        case _ where old: o = ["type": "error", "code": "bad-request", "message": "unknown op"]
        case "monitor_status":
            o = ["type": "monitor_status", "connected": connected, "build": "1", "state": "on", "gaps": 0, "missed": 0, "found_seq": seq]
        case "monitor_found" where beforeMoved && sent["moved"] != nil:
            // Byte for byte what the helper of v0.12.1 answers (handler.go: errOf("", derr)): no id. It reaches
            // the caller only if the client takes it for the reply, as XPCHelperClient decides it.
            let bytes = Data(#"{"type":"error","code":"bad-request","message":"json: unknown field \"moved\""}"#.utf8)
            guard HelperWire.isReply(bytes, to: request) else { return .failure(.badReply) }
            return .success(HelperReply(events: [], reply: bytes))
        case "monitor_found": o = ["type": "monitor_found", "seq": seq, "more": more, "items": list]
        default: o = change
        }
        o["id"] = request.id
        let data = (try? JSONSerialization.data(withJSONObject: o)) ?? Data()
        return .success(HelperReply(events: [], reply: data))
    }
}

@MainActor private var foundKeep: [AnyObject] = []
private let path = "/Users/t/Downloads/evil"
private let allCaps = ["protect", "protect-file", "protect-root", "protect-root-file"]

private func scanStep(_ p: String = path, found: Bool = true, incomplete: [String] = [], sha: String? = nil) -> [Step] {
    [.event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1",
        findings: found ? [ProtectFinding(id: "f1", path: p, size: 1, sha256: sha, group: .malware)] : [], incomplete: incomplete)))]
}
private func planStep(_ p: String = path, choice: ProtectChoice = .quarantine, refused: String? = nil,
                      delete: Bool = false) -> [Step] {
    [.event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "pl1", expiresIn: 600, deletePermanently: delete,
        deleteCount: delete ? 1 : 0, items: [ProtectPlanItem(findingID: "f1", path: p, choice: choice, refused: refused)])))]
}
private let runStep: [Step] = [.event(.protectExecuteDone(ProtectExecuteDoneEvent(requestID: "x", done: 1)))]
private func rootStep(_ p: String = path, plan: String = "PP1", refused: String? = nil) -> [Step] {
    [.event(.protectRootPlanDone(ProtectRootPlanDoneEvent(requestID: "x", plan: plan, expiresIn: 600,
        items: [ProtectRootPlanItem(findingID: "f9", path: p, refused: refused)])))]
}

@MainActor
private struct Rig {
    let engine = ScriptedEngine()
    let helper = FoundHelper()
    let poster = FakeAlertPoster()
    let owner = FakeOwnerCheck(.approved)
    let system = FixedSystemState()
    let clock = FakeClock()
    let service = FakeMonitorService()
    let app: AppModel
    let monitor: MonitorModel
    let model: MonitorFoundModel
    let front = Front()

    @MainActor final class Front { var on = false }

    init(caps: [String] = allCaps, list: [[String: Any]] = [entry()], bundled: Bool = true) async {
        service.isBundled = bundled
        helper.list = list
        engine.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                                 modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
        app = AppModel(client: engine, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: owner)
        await app.start()
        // The start's own look for an older monitor is over before there is one here.
        await app.monitorUpdate?.value
        app.protection?.helperReady = true
        service.install = .enabled(build: "00000010")
        let clock = self.clock, front = self.front
        monitor = MonitorModel(service: service, client: helper, ownerCheck: owner, helper: { .ready },
                               appBuild: "00000010", now: { clock.now }, limits: MemoryClock())
        app.monitor = monitor
        model = MonitorFoundModel(app: app, client: engine, poster: poster, system: system, now: { clock.now },
                                  inFront: { front.on })
        app.monitorFound = model
        foundKeep.append(app)
    }

    var item: MonitorFoundItem { model.items[0] }
    /// The requests to the engine that are about Protection.
    var asked: [String] { engine.requests.map(\.type).filter { $0.hasPrefix("protect") } }
    /// One look after the fresh reading has grown old.
    func look() async { clock.move(6); await model.look() }
}

/// An app as it is before its start.
@MainActor
private struct StartRig {
    final class Helper { var ready: Bool; init(_ r: Bool) { ready = r } }
    let service = FakeMonitorService()
    let helper: Helper
    let app: AppModel
    let model: MonitorFoundModel

    init(build: String, ready: Bool) async {
        let engine = ScriptedEngine()
        engine.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                                 modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: allCaps))
        let preferences = Preferences(store: MemoryPreferenceStore())
        preferences.setupDone = true
        app = AppModel(client: engine, preferences: preferences)
        app.setupAvailable = true
        service.install = .enabled(build: build)
        let helper = Helper(ready)
        self.helper = helper
        app.monitor = MonitorModel(service: service, client: FoundHelper(), ownerCheck: FakeOwnerCheck(.approved),
                                   helper: { helper.ready ? .ready : .starting }, appBuild: "00000010", limits: MemoryClock())
        model = MonitorFoundModel(app: app, client: engine, poster: FakeAlertPoster(), system: FixedSystemState())
        foundKeep.append(app)
    }
}

private func text(_ r: EngineRequest) throws -> String { String(decoding: try r.encoded(id: "7"), as: UTF8.self) }

@MainActor
@Suite(.timeLimit(.minutes(2))) struct MonitorFoundTests {
    private func movedEntry() -> [String: Any] {
        var e = entry("a", path: "/Users/t/Downloads/evil")
        e["moved"] = true
        e["moved_to"] = "/Users/t/Desktop/evil"
        return e
    }

    @Test func theWireAsksForMovedFilesAndReadsTheKeyStrictly() {
        func json(_ r: HelperRequest) -> String { String(decoding: r.json, as: UTF8.self) }
        #expect(json(MonitorWire.foundRequest(id: "a", moved: true)) == #"{"id":"a","moved":true,"op":"monitor_found"}"#)
        #expect(json(MonitorWire.forgetRequest(id: "a", finding: "f")) == #"{"finding":"f","id":"a","op":"monitor_forget"}"#)
        func decode(_ value: Any) -> [MonitorFoundEntry]? {
            var item = entry()
            item["moved"] = value
            let o: [String: Any] = ["type": "monitor_found", "id": "a", "seq": 1, "more": 0, "items": [item]]
            return MonitorWire.decodeFound((try? JSONSerialization.data(withJSONObject: o)) ?? Data(), id: "a")?.entries
        }
        #expect(decode(true)?.first?.moved == true)
        #expect(decode(false) == nil && decode(1) == nil && decode("true") == nil)
        func decodeTo(_ moved: Bool, _ to: Any) -> [MonitorFoundEntry]? {
            var item = entry()
            if moved { item["moved"] = true }
            item["moved_to"] = to
            let o: [String: Any] = ["type": "monitor_found", "id": "a", "seq": 1, "more": 0, "items": [item]]
            return MonitorWire.decodeFound((try? JSONSerialization.data(withJSONObject: o)) ?? Data(), id: "a")?.entries
        }
        #expect(decodeTo(true, "/x")?.first?.movedTo == "/x")
        #expect(decodeTo(false, "/x") == nil && decodeTo(true, "x") == nil && decodeTo(true, 1) == nil)
    }

    @Test func onlyOneFormOfReplyWithoutAnIdIsTaken() {
        let asked = MonitorWire.foundRequest(id: "a", moved: true)
        func taken(_ json: String, _ request: HelperRequest) -> Bool {
            HelperWire.isReply(Data(json.utf8), to: request)
        }
        let refusal = #"{"type":"error","code":"bad-request","message":"x"}"#
        #expect(taken(refusal, asked))
        #expect(!taken(refusal, MonitorWire.foundRequest(id: "a")))
        #expect(!taken(#"{"type":"error","code":"failed","message":"x"}"#, asked))
        #expect(!taken(#"{"type":"monitor_found"}"#, asked))
        #expect(!taken(#"{"id":"b","type":"error","code":"bad-request","message":"x"}"#, asked))
        #expect(taken(#"{"id":"a","type":"ok"}"#, asked))
    }

    @MainActor @Test func aMovedFileCanOnlyBeKeptOrTakenOff() async throws {
        let r = await Rig(list: [movedEntry()])
        await r.look()
        #expect(r.helper.askedMoved.last == true)
        let item = r.item
        #expect(item.moved && item.located && item.path == "/Users/t/Desktop/evil" && item.folder == "/Users/t/Desktop")
        await r.model.quarantine(item)
        await r.model.delete(item)
        await r.model.holdAgain(item)
        #expect(r.asked.isEmpty && r.helper.count("monitor_unkeep") == 0)
        r.model.askForget(item)
        #expect(r.model.forgetting == item && r.helper.count("monitor_forget") == 0)
        await r.model.forget(item)
        #expect(r.helper.count("monitor_forget") == 1 && r.model.message == nil && r.model.forgetting == nil)
    }

    @MainActor @Test func keepOfAMovedFileNamesItsPresentPath() async throws {
        let here = "/Users/t/Desktop/evil"
        let r = await Rig(list: [movedEntry()])
        r.engine.script("protect_file", scanStep(here, sha: "aa"))
        r.engine.script("protect_plan", planStep(here, choice: .keep))
        r.engine.script("protect_execute", runStep)
        await r.look()
        await r.model.keep(r.item)
        let asked = try r.engine.requests.map(text).joined().replacingOccurrences(of: "\\/", with: "/")
        #expect(r.asked == ["protect_file", "protect_plan", "protect_execute"])
        #expect(asked.contains(here))
        #expect(!asked.contains("Downloads") && r.model.message == nil)
    }

    @MainActor @Test func aMovedFileWithoutAKnownPlaceIsNotKept() async throws {
        var e = movedEntry()
        e["moved_to"] = nil
        let r = await Rig(list: [e])
        await r.look()
        #expect(r.item.moved && !r.item.located && r.item.folder.isEmpty)
        await r.model.keep(r.item)
        #expect(r.helper.count("monitor_keep") == 0 && r.asked.isEmpty)
    }

    @MainActor @Test(arguments: [("changed", MonitorText.changedSinceShown), ("unknown-finding", MonitorText.notListed),
                                 ("failed", MonitorText.saveFailed)])
    func aRefusedForgetIsSaid(code: String, line: String) async throws {
        let r = await Rig(list: [movedEntry()])
        await r.look()
        r.helper.change = ["type": "error", "code": code, "message": "no"]
        await r.model.forget(r.item)
        #expect(r.model.message == line && r.model.items.count == 1)
    }

    @MainActor @Test func aFileThatDidNotMoveIsNotTakenOff() async throws {
        let r = await Rig()
        await r.look()
        r.model.askForget(r.item)
        await r.model.forget(r.item)
        #expect(r.model.forgetting == nil && r.helper.count("monitor_forget") == 0)
    }

    @MainActor @Test func anOlderHelperIsAskedAgainWithoutMovedFiles() async throws {
        let r = await Rig()
        r.helper.beforeMoved = true
        r.helper.askedMoved = []
        r.helper.seq = 2
        await r.look()
        #expect(r.helper.askedMoved == [true, false])
        #expect(r.model.items.count == 1 && !r.item.moved)
    }

    @Test func theRelayTreatsTheOneFileCheckAsAScan() {
        #expect(RootRelayTimeouts().silence(for: "monitor_session") == RootRelayTimeouts().scan)
        #expect(RootRelay.longOps.contains("monitor_session") && !RootRelay.longOps.contains("monitor_keep"))
    }

    @Test func requestsAreExact() throws {
        #expect(try text(.protectFile(path: "/a")) == #"{"path":"/a","request_id":"7","type":"protect_file"}"#)
        #expect(try text(.protectRootPlanFinding(finding: "0123456789abcdef"))
            == #"{"finding":"0123456789abcdef","request_id":"7","type":"protect_root_plan"}"#)
        func json(_ r: HelperRequest) -> String { String(decoding: r.json, as: UTF8.self) }
        #expect(json(MonitorWire.foundRequest(id: "a")) == #"{"id":"a","op":"monitor_found"}"#)
        #expect(json(MonitorWire.keepRequest(id: "a", finding: "f", sha256: "ab", group: "malware"))
            == #"{"finding":"f","group":"malware","id":"a","op":"monitor_keep","sha256":"ab"}"#)
        #expect(json(MonitorWire.unkeepRequest(id: "a", finding: "f")) == #"{"finding":"f","id":"a","op":"monitor_unkeep"}"#)
    }

    @Test func decodingIsStrict() throws {
        func decode(_ items: [[String: Any]], _ extra: [String: Any] = [:]) throws -> Bool {
            var o: [String: Any] = ["type": "monitor_found", "id": "a", "seq": 1, "more": 0, "items": items]
            o.merge(extra) { $1 }
            return MonitorWire.decodeFound(try JSONSerialization.data(withJSONObject: o), id: "a") != nil
        }
        #expect(try decode([entry()]))
        for key in entry().keys {
            var e = entry()
            e[key] = nil
            #expect(try !decode([e]), "missing \(key)")
            e[key] = [1]
            #expect(try !decode([e]), "wrong \(key)")
        }
        var more = entry()
        more["extra"] = 1
        #expect(try !decode([more]))
        #expect(try !decode([entry(path: "relative")]))
        #expect(try !decode([], ["id": "b"]))
        #expect(try !decode([], ["seq": -1]))
        #expect(try !decode([], ["more": -1]))
        #expect(try !decode([], ["more": NSNull()]))
        #expect(try !decode([], ["other": 1]))
    }

    @Test func theListHoldsWhatHasNoChoiceNewestFirst() async {
        let r = await Rig(list: [entry("a", path: "/x/old", found: 1), entry("b", path: "/x/new\u{202E}", found: 9),
                                 entry("c", held: false, kept: true),
                                 entry("d", path: "/x/ad", group: "unwanted", held: false, found: 5)])
        await r.look()
        #expect(r.model.items.map(\.id) == ["b", "d", "a"])
        #expect(r.model.items[0].name == "new?" && r.model.items[0].folder == "/x")
        #expect(r.model.items[1].words == MonitorText.foundBy && r.item.words == MonitorText.stoppedBy)
        #expect(r.model.threatsHeld == 2 && r.app.threatsHeld == 2)
    }

    @Test func theListIsReadOnlyOnANewCountAlsoAfterARestart() async {
        let r = await Rig()
        r.helper.seq = 5
        await r.look()
        await r.look()
        #expect(r.helper.count("monitor_found") == 1 && r.helper.count("monitor_status") == 2)
        r.helper.seq = 1
        await r.look()
        #expect(r.helper.count("monitor_found") == 2)
    }

    @Test func aFreshReadingIsShared() async {
        let r = await Rig()
        await r.monitor.refresh()
        await r.model.look()
        await r.model.look()
        #expect(r.helper.count("monitor_status") == 1)
    }

    @Test func nothingWhileTheMacSleeps() async {
        let r = await Rig()
        r.system.set(false)
        await r.look()
        #expect(r.helper.ops.isEmpty && r.service.calls.isEmpty)
    }

    @Test func turnedOffTheListStaysWithoutAMarkAndOnAgain() async {
        let r = await Rig(list: [entry(), entry("s", path: "/x/s", started: true)])
        r.service.install = MonitorInstall.none
        await r.monitor.refresh()
        await r.look()
        let menu = MenuBarModel(app: r.app, client: r.engine)
        #expect(r.model.off && r.model.items.count == 2)
        #expect(r.model.threatsHeld == 0 && r.model.threatsStarted == 0 && menu.alertItems.isEmpty && menu.statusIcon == .brand)
        #expect(r.poster.posted.isEmpty)
        r.service.install = .enabled(build: "00000010")
        await r.monitor.refresh()
        await r.look()
        #expect(!r.model.off && r.model.threatsHeld == 2 && r.model.threatsStarted == 1)
        #expect(menu.statusIcon == .warning(symbol: "exclamationmark.triangle"))
    }

    @Test func offWithTheHelperGoneTheListGoes() async {
        let r = await Rig()
        r.service.install = MonitorInstall.none
        await r.monitor.refresh()
        await r.look()
        #expect(!r.model.items.isEmpty)
        r.helper.old = true
        await r.monitor.refresh()
        await r.look()
        #expect(r.model.items.isEmpty && r.model.kept.isEmpty)
    }

    @Test func aStartedProgramIsNeverCalledStopped() async {
        let r = await Rig(list: [entry("s", path: "/x/s", started: true)])
        let menu = MenuBarModel(app: r.app, client: r.engine)
        await r.look()
        #expect(r.item.words == MonitorText.startedBy)
        #expect(r.poster.posted.map(\.body) == ["s is known malware (Evil). It started before the check ended. Quarantine it now."])
        #expect(menu.alertLines == ["Preen found 1 harmful file that started."])
        #expect(menu.alertItems.map(\.button) == ["Review"])
        #expect(!(r.poster.posted.map(\.body) + menu.alertLines + [r.item.words]).contains { $0.lowercased().contains("stopped") })
        await r.model.keep(r.item)
        #expect(r.owner.reasons == [MonitorText.keepHarmfulReason])
    }

    @Test func oneMoreNoticeWhenAStoppedFileTurnsOutToHaveStarted() async {
        let r = await Rig()
        await r.look()
        r.helper.list = [entry(started: true)]
        r.helper.seq = 2
        await r.look()
        r.helper.seq = 3
        await r.look()
        #expect(r.poster.posted.map(\.body) == [MonitorText.stopped("evil", family: "Evil"), MonitorText.started("evil", family: "Evil")])
    }

    @Test func manyThatStartedGiveOneNotice() async {
        let list = (1...4).map { entry("s\($0)", path: "/x/s\($0)", started: true) }
        let r = await Rig(list: list + [entry()])
        await r.look()
        #expect(r.poster.posted.map(\.body) == ["Preen found 4 harmful files that started. Quarantine them now.",
                                               MonitorText.stopped("evil", family: "Evil")])
    }

    @Test func keepSendsWhatWasShownAndSaysThatItChanged() async {
        let r = await Rig(list: [entry(group: "unwanted", held: false)])
        await r.look()
        let shown = r.item
        r.helper.list = [entry(sha: "bb")]
        r.helper.seq = 2
        await r.look()
        #expect(r.item.sha256 == "bb")
        r.helper.change = ["type": "error", "code": "changed", "message": "x"]
        let reads = r.helper.count("monitor_found")
        await r.model.keep(shown)
        let sent = r.helper.ops.first { $0["op"] == "monitor_keep" }
        #expect(sent?["sha256"] == "aa" && sent?["group"] == "unwanted")
        // The shown file was unwanted: the newer reading must not turn the check on by itself.
        #expect(r.owner.asked == 0)
        #expect(r.model.message == "The file changed since it was shown. Look at it again.")
        #expect(r.model.lastKept == nil && r.asked.isEmpty && r.helper.count("monitor_found") == reads + 1)
    }

    @Test func aFailedKeepOfAnUnwantedFileDoesNotSayItIsHeld() async {
        let r = await Rig(list: [entry(group: "unwanted", held: false)])
        r.helper.change = ["type": "error", "code": "failed", "message": "x"]
        await r.look()
        await r.model.keep(r.item)
        #expect(r.model.message == "Preen could not save the choice.")
    }

    @Test(arguments: ["malware", "unwanted"]) func aKeptFileIsListedAndCanBeTakenBack(group: String) async {
        let r = await Rig(list: [entry(group: group, held: false, kept: true)])
        r.engine.script("protect_ignore", [.event(.protectIgnoreDone(ProtectIgnoreDoneEvent(requestID: "x", removed: true)))])
        await r.look()
        #expect(r.model.items.isEmpty && r.model.kept.map(\.name) == ["evil"] && r.poster.posted.isEmpty)
        let file = r.model.kept[0]
        r.helper.list = [entry(group: group, held: group == "malware")]
        await r.model.holdAgain(file)
        #expect(r.helper.count("monitor_unkeep") == 1 && r.model.message == nil && r.model.kept.isEmpty)
        #expect(r.model.items.count == 1 && r.owner.asked == 0)
        #expect(r.engine.requests.contains(.protectIgnoreRemove(entry: ProtectKeepEntry(sha256: "aa", path: path))))
    }

    @Test func aRefusedHoldAgainIsSaid() async {
        let r = await Rig(list: [entry(held: false, kept: true)])
        await r.look()
        r.helper.change = ["type": "error", "code": "unknown-finding", "message": "x"]
        await r.model.holdAgain(r.model.kept[0])
        #expect(r.model.message == MonitorText.notListed && r.asked.isEmpty)
    }

    @Test func moreIsCounted() async {
        let r = await Rig()
        r.helper.more = 3
        await r.look()
        #expect(r.model.more == 3)
        #expect(MonitorText.more(3) == "3 more files are not listed.")
        #expect(MonitorText.more(1) == "1 more file is not listed.")
    }

    @Test func macOSIsAskedAtMostEveryThirtySecondsByTheBackgroundLook() async {
        let r = await Rig()
        // A minute of looks, one every five seconds, from 0 to 60.
        await r.model.look()
        for _ in 1...12 { r.clock.move(5); await r.model.look() }
        #expect(r.helper.count("monitor_status") == 13)
        // Three of the looks, and the one look for an older monitor.
        #expect(r.service.count("installed") == 4)
        await r.monitor.refresh()
        #expect(r.service.count("installed") == 5)
    }

    @Test func anAppWithoutTheMonitorNeverAsksMacOS() async {
        let r = await Rig(bundled: false)
        await r.model.look()
        for _ in 1...12 { r.clock.move(5); await r.model.look() }
        await r.monitor.refresh()
        await r.monitor.updateIfNeeded()
        await r.app.cameToFront()
        #expect(r.service.calls.isEmpty)
    }

    @Test func comingToTheFrontAsksOnlyWithThePageShown() async {
        let r = await Rig()
        r.app.selectedModuleID = AppModel.overviewID
        await r.app.cameToFront()
        #expect(r.service.calls.isEmpty)
        r.app.selectedModuleID = AppModel.protectionID
        await r.app.cameToFront()
        #expect(r.service.count("installed") == 1)
    }

    /// The start of the app itself replaces an older monitor, with the setup done and not shown.
    @Test(arguments: ["00000009", "00000010"]) func theStartOfTheAppUpdatesAnOlderMonitor(build: String) async {
        let r = await StartRig(build: build, ready: true)
        await r.app.start()
        await r.app.monitorUpdate?.value
        #expect(!r.app.setupShown && r.service.count("activate") == (build == "00000009" ? 1 : 0))
    }

    @Test func theUpdateWaitsForTheHelper() async {
        let r = await StartRig(build: "00000009", ready: false)
        await r.app.start()
        await r.app.monitorUpdate?.value
        #expect(r.service.count("activate") == 0)
        r.helper.ready = true
        await r.model.look()
        await r.model.look()
        #expect(r.service.count("activate") == 1)
    }

    @Test func anOldHelperGetsNoRequestForTheList() async {
        let r = await Rig()
        r.helper.old = true
        await r.look()
        #expect(r.helper.count("monitor_found") == 0 && r.model.items.isEmpty)
    }

    @Test func noticeRules() {
        func item(_ id: String, held: Bool = true) -> MonitorFoundItem {
            MonitorFoundItem(MonitorFoundEntry(id: id, path: "/x/n\(id)", family: "Evil", group: "malware", severity: "",
                                               source: "", description: "", sha256: "", held: held, kept: false,
                                               keptLasts: true, found: 1, lastStopped: 0, stopped: 0, started: false, by: "file"))
        }
        var n = MonitorFoundNotices()
        #expect(n.take([item("1"), item("2"), item("3")], enabled: true, pageInFront: false) == ["Preen stopped 3 harmful files."])
        #expect(n.take([item("1"), item("4")], enabled: true, pageInFront: false)
            == ["Preen stopped n4. It is known malware (Evil)."])
        #expect(n.take([item("4")], enabled: true, pageInFront: false).isEmpty)
        #expect(n.take([item("5")], enabled: true, pageInFront: true).isEmpty)
        #expect(n.take([item("5")], enabled: true, pageInFront: false).isEmpty)
        #expect(n.take([item("6")], enabled: false, pageInFront: false).isEmpty)
        #expect(n.take([item("u", held: false)], enabled: true, pageInFront: false).isEmpty)
        #expect(n.take((10...13).map { item("\($0)") }, enabled: true, pageInFront: false) == ["Preen stopped 4 harmful files."])
        var one = MonitorFoundNotices()
        #expect(one.take([item("1")], enabled: true, pageInFront: false).first?.hasPrefix("Preen stopped n1.") == true)
        var none = MonitorFoundNotices()
        #expect(none.take([], enabled: true, pageInFront: false).isEmpty)
        #expect(none.take([item("1"), item("2")], enabled: true, pageInFront: false).count == 2)
    }

    @Test func aNoticeOpensProtection() async {
        let r = await Rig()
        await r.look()
        #expect(r.poster.posted.map(\.target) == [.protection])
    }

    @Test func thePersonsFileIsQuarantinedAfterTheOwnerCheck() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep())
        r.engine.script("protect_plan", planStep())
        r.engine.script("protect_execute", runStep)
        await r.look()
        await r.model.quarantine(r.item)
        #expect(r.model.action?.phase == .confirming && r.model.busy && r.app.anyBusy)
        r.owner.result = .refused
        await r.model.confirm()
        #expect(!r.asked.contains("protect_execute") && r.model.message == OwnerCheckResult.refused.line)
        r.owner.result = .approved
        await r.model.confirm()
        #expect(r.asked == ["protect_file", "protect_plan", "protect_execute"])
        #expect(r.model.action?.phase == .done && !r.model.busy)
    }

    @Test func theLastScanOfThePageStaysAsItIs() async {
        let r = await Rig()
        r.engine.script("protect_scan", scanStep("/other"))
        await r.app.protection?.scan()
        let before = (r.app.protection?.result, r.app.protection?.ticked, r.app.protection?.phase)
        r.engine.script("protect_file", scanStep())
        r.engine.script("protect_plan", planStep())
        r.engine.script("protect_execute", runStep)
        await r.look()
        await r.model.quarantine(r.item)
        await r.model.confirm()
        #expect(r.app.protection?.result == before.0 && r.app.protection?.ticked == before.1)
        #expect(r.app.protection?.phase == before.2)
    }

    @Test(arguments: [false, true]) func theHelperTakesItsFileAndAnUnreadableOne(unreadable: Bool) async {
        let r = await Rig()
        r.engine.script("protect_file", unreadable ? scanStep(found: false, incomplete: ["x"]) : scanStep())
        r.engine.script("protect_plan", planStep(refused: "needs-helper"))
        r.engine.script("protect_root_plan", rootStep())
        await r.look()
        await r.model.quarantine(r.item)
        #expect(r.model.action?.rootPlan?.plan == "PP1" && r.model.action?.phase == .confirming)
        #expect(r.engine.requests.contains(.protectRootPlanFinding(finding: r.item.id)))
        r.engine.script("protect_root_execute", [.event(.protectRootExecuteDone(ProtectRootExecuteDoneEvent(requestID: "x", done: 1)))])
        await r.model.confirm()
        #expect(r.owner.reasons == [OwnerText.removalOf(1)] && r.model.action?.phase == .done)
    }

    @Test func aRefusedOwnerCheckRunsNothingAtTheHelper() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep(found: false, incomplete: ["x"]))
        r.engine.script("protect_root_plan", rootStep())
        await r.look()
        await r.model.quarantine(r.item)
        r.owner.result = .refused
        await r.model.confirm()
        #expect(!r.asked.contains("protect_root_execute") && r.owner.reasons == [OwnerText.removalOf(1)])
        #expect(r.model.message == OwnerCheckResult.refused.line && r.model.action?.phase == .confirming)
    }

    @Test func aPlanOfAnotherPathIsNeverConfirmed() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep())
        r.engine.script("protect_plan", planStep("/Users/t/Documents/mine"))
        await r.look()
        await r.model.quarantine(r.item)
        await r.model.confirm()
        #expect(r.model.action == nil && r.model.message == ProtectText.filePlanOtherPath)
        #expect(!r.asked.contains("protect_execute") && r.owner.asked == 0)
    }

    @Test func aHelperPlanOfAnotherPathIsNeverConfirmed() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep(found: false, incomplete: ["x"]))
        r.engine.script("protect_root_plan", rootStep("/Library/other"))
        await r.look()
        await r.model.quarantine(r.item)
        await r.model.confirm()
        #expect(r.model.action == nil && r.model.message == ProtectText.filePlanOtherPath)
        #expect(!r.asked.contains("protect_root_execute") && r.owner.asked == 0)
    }

    @Test func deleteNeverBecomesAQuarantine() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep())
        r.engine.script("protect_plan", planStep(choice: .quarantine, delete: true))
        await r.look()
        await r.model.delete(r.item)
        #expect(r.model.action == nil && r.model.message == ProtectText.fileNoDelete)
        r.engine.script("protect_plan", planStep(refused: "needs-helper", delete: true))
        await r.model.delete(r.item)
        #expect(r.model.message == ProtectText.fileNoDelete && !r.asked.contains("protect_root_plan"))
    }

    @Test func deleteWaitsForTheArmingTime() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep())
        r.engine.script("protect_plan", planStep(choice: .deletePermanently, delete: true))
        r.engine.script("protect_execute", runStep)
        await r.look()
        await r.model.delete(r.item)
        await r.model.confirm()
        #expect(!r.asked.contains("protect_execute"))
        r.clock.move(60)
        await r.model.confirm()
        #expect(r.engine.requests.contains(.protectExecute(plan: "pl1", dryRun: false, confirmedCount: 1)))
    }

    @Test(arguments: [0, 1]) func aGoneFileIsSaidAndTheListReadAgain(way: Int) async {
        let r = await Rig()
        r.engine.script("protect_file", way == 0 ? scanStep(found: false) : scanStep(found: false, incomplete: ["x"]))
        r.engine.script("protect_root_plan", rootStep(plan: "", refused: "changed"))
        await r.look()
        r.helper.list = []
        await r.model.quarantine(r.item)
        #expect(r.model.message == ProtectText.lost(way == 0 ? .noMatch : .changed, path: path) && r.model.items.isEmpty)
        #expect(!r.asked.contains("protect_plan") && !r.asked.contains("protect_execute"))
    }

    // MARK: A listed file that is not at its path any more

    @Test func aFileMovedAndRenamedIsSaidWithBoth() {
        #expect(ProtectText.moved("a", to: "b", in: "/x", from: "/y")
            == "a was moved to /x and now has the name b. Preen did nothing.")
        #expect(ProtectText.moved("a", to: "a", in: "/x", from: "/y") == "a was moved to /x. Preen did nothing.")
    }

    @Test(arguments: [true, false]) func aFileTheHelperFindsAgainIsSaidMovedOrRenamed(renamed: Bool) async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep(found: false, incomplete: ["x (gone)"]))
        await r.look()
        let folder = r.item.folder
        var there = entry(r.item.id, path: r.item.path)
        there["moved"] = true
        there["moved_to"] = renamed ? folder + "/other" : "/Users/t/Elsewhere/evil"
        r.helper.list = [there]
        await r.model.quarantine(r.item)
        #expect(r.model.message == (renamed ? "evil now has the name other. Preen did nothing."
                                           : "evil was moved to /Users/t/Elsewhere. Preen did nothing."))
        #expect(!r.asked.contains("protect_plan"))
    }

    @Test(arguments: [false, true]) func aGoneFileIsNeitherPlannedNorRun(delete: Bool) async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep(found: false, incomplete: ["\(path) (gone)"]))
        await r.look()
        if delete { await r.model.delete(r.item) } else { await r.model.quarantine(r.item) }
        #expect(r.model.message == "evil is no longer there. It was moved, deleted or given a new name. Preen did nothing.")
        #expect(r.asked == ["protect_file"] && r.model.action == nil && r.model.lost?.how == .gone)
        #expect(r.model.isLost(r.item))
        r.model.looked()
        #expect(r.model.lost == nil && r.model.message == nil && !r.model.isLost(r.item))
    }

    @Test(arguments: [false, true]) func anotherFileAtThePathIsNeitherPlannedNorRun(delete: Bool) async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep(sha: "bb"))
        r.engine.script("protect_plan", planStep(delete: delete))
        await r.look()
        if delete { await r.model.delete(r.item) } else { await r.model.quarantine(r.item) }
        #expect(r.model.message
            == "Another file named evil is there now. It is not the file Preen listed, so Preen did nothing.")
        #expect(r.asked == ["protect_file"] && r.model.action == nil && r.model.lost?.how == .replaced)
    }

    @Test func aNewListingOfThePathCanBeActedOnAgain() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep(sha: "bb"))
        await r.look()
        r.helper.list = [entry(sha: "bb")]
        await r.model.quarantine(r.item)
        #expect(r.item.sha256 == "bb" && !r.model.isLost(r.item))
    }

    @Test func theSameHashGoesOnAsBefore() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep(sha: "AA"))
        r.engine.script("protect_plan", planStep())
        await r.look()
        await r.model.quarantine(r.item)
        #expect(r.model.action?.phase == .confirming && r.model.action?.sameFileUnknown == false)
        #expect(r.model.lost == nil && r.model.message == nil)
    }

    @Test(arguments: [true, false]) func withoutAHashNothingSaysItIsTheSameFile(listed: Bool) async {
        let r = await Rig(list: [entry(sha: listed ? "aa" : "")])
        r.engine.script("protect_file", scanStep(sha: listed ? nil : "aa"))
        r.engine.script("protect_plan", planStep())
        await r.look()
        await r.model.quarantine(r.item)
        #expect(r.model.action?.phase == .confirming && r.model.action?.sameFileUnknown == true && r.model.lost == nil)
    }

    /// The helper kept the file that was shown. Another one at its path does not come on the person's list.
    @Test func keepNeverListsAnotherFile() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep(sha: "bb"))
        await r.look()
        await r.model.keep(r.item)
        #expect(r.model.message == MonitorText.keptOnlyHere && !r.asked.contains("protect_plan"))
    }

    @Test func aChangedItemOfAPlanSaysWhatTheEngineSaw() {
        #expect(ProtectText.refusal("changed", line: "It is gone.") == "It is gone. Scan again.")
        let during = "It changed during the scan, so nothing was planned. Scan again."
        #expect(ProtectText.refusal("changed", line: during) == during, "the engine's own next step is not said twice")
        #expect(ProtectText.refusal("changed", line: nil) == ProtectText.reason("changed"))
        #expect(ProtectText.refusal("needs-helper", line: "x") == "Needs the Preen helper")
    }

    @Test func keepDoesBothSteps() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep())
        r.engine.script("protect_plan", planStep(choice: .keep))
        r.engine.script("protect_execute", runStep)
        await r.look()
        await r.model.keep(r.item)
        #expect(r.helper.count("monitor_keep") == 1 && r.model.message == nil && r.model.keepNote == nil)
        #expect(r.engine.requests.contains(.protectPlan(scan: "p1", picks: [], keeps: ["f1"], deletePermanently: false)))
        #expect(r.asked.contains("protect_execute") && r.model.lastKept != nil)

        r.engine.script("protect_ignore", [.event(.protectIgnoreDone(ProtectIgnoreDoneEvent(requestID: "x", removed: true)))])
        await r.model.undoKeep()
        #expect(r.helper.count("monitor_unkeep") == 1 && r.model.lastKept == nil && r.model.message == nil)
        #expect(r.engine.requests.contains(.protectIgnoreRemove(entry: ProtectKeepEntry(sha256: "aa", path: path))))
    }

    @Test func keepSaysWhenOnlyTheHelperKeeps() async {
        let r = await Rig(list: [entry(lasts: false)])
        r.engine.script("protect_file", scanStep(found: false))
        await r.look()
        await r.model.keep(r.item)
        #expect(r.model.message == MonitorText.keptOnlyHere && r.model.keepNote == MonitorText.keptUntilRestart)
        r.helper.list = []
        r.helper.seq = 2
        await r.look()
        await r.model.undoKeep()
        #expect(r.helper.count("monitor_unkeep") == 0 && r.model.message == MonitorText.notListed)
    }

    @Test func aRefusedKeepLeavesThePersonsListAlone() async {
        let r = await Rig()
        r.helper.change = ["type": "error", "code": "failed", "message": "x"]
        await r.look()
        await r.model.keep(r.item)
        #expect(r.model.message == MonitorText.keepFailed && r.asked.isEmpty && r.model.lastKept == nil)
    }

    @Test func oneActionAtATime() async {
        let r = await Rig()
        r.engine.script("protect_file", scanStep())
        r.engine.script("protect_plan", planStep())
        await r.look()
        await r.model.quarantine(r.item)
        let before = r.asked
        await r.model.quarantine(r.item)
        await r.model.keep(r.item)
        #expect(r.asked == before && r.helper.count("monitor_keep") == 0)
        r.model.dismiss()
        #expect(!r.model.busy && r.model.action == nil)
    }

    @Test(arguments: [["protect"], ["protect", "protect-file"]]) func anOlderEngineGetsNoRequestItDoesNotKnow(caps: [String]) async {
        let r = await Rig(caps: caps)
        r.engine.script("protect_file", scanStep())
        r.engine.script("protect_plan", planStep(refused: "needs-helper"))
        await r.look()
        await r.model.quarantine(r.item)
        if caps.count == 1 {
            #expect(r.asked.isEmpty && r.model.message == ProtectText.fileUnsupported)
        } else {
            #expect(!r.asked.contains("protect_root_plan") && r.model.message == ProtectText.fileNeedsHelper)
        }
    }

    @Test func keepOfAHeldFileAsksTheOwnerFirst() async {
        let r = await Rig()
        await r.look()
        r.owner.result = .refused
        await r.model.keep(r.item)
        #expect(r.helper.count("monitor_keep") == 0 && r.asked.isEmpty && r.model.lastKept == nil)
        #expect(r.model.message == OwnerCheckResult.refused.line && !r.model.busy)
        r.owner.result = .approved
        await r.model.keep(r.item)
        #expect(r.helper.count("monitor_keep") == 1 && r.model.lastKept != nil)
        #expect(r.owner.reasons == [MonitorText.keepReason, MonitorText.keepReason])
        await r.model.undoKeep()
        #expect(r.helper.count("monitor_unkeep") == 1 && r.owner.asked == 2)
    }

    @Test func keepOfAnUnwantedFileAsksNobody() async {
        let r = await Rig(list: [entry(group: "unwanted", held: false)])
        await r.look()
        await r.model.keep(r.item)
        #expect(r.helper.count("monitor_keep") == 1 && r.owner.asked == 0)
    }

    @Test func eachNoticeHasItsOwnIdentifier() async {
        let r = await Rig()
        await r.look()
        r.helper.list = [entry(), entry("b", path: "/x/b")]
        r.helper.seq = 2
        await r.look()
        let ids = r.poster.posted.map(\.identifier)
        #expect(ids.count == 2 && Set(ids).count == 2 && ids.allSatisfy { $0.hasPrefix("preen.monitor.") })
        let other = PostedAlert(kind: .lowDisk, title: "t", body: "b", target: .cleanup)
        #expect(other.identifier == "preen.lowDisk")
    }

    @Test func theMenuBarSaysWhatIsHeld() async {
        let r = await Rig(list: [entry(), entry("u", path: "/x/u", group: "unwanted", held: false)])
        let menu = MenuBarModel(app: r.app, client: r.engine)
        #expect(menu.alertItems.isEmpty && menu.statusIcon == .brand)
        await r.look()
        #expect(menu.alertItems == [MenuAlertLine(text: "Preen stopped 1 harmful file.", target: .protection, button: "Review")])
        #expect(menu.statusIcon == .warning(symbol: "exclamationmark.triangle"))
        r.helper.list = [entry(), entry("b", path: "/x/b")]
        r.helper.seq = 2
        await r.look()
        #expect(menu.alertLines == ["Preen stopped 2 harmful files."])
        r.app.selectedModuleID = AppModel.overviewID
        menu.chooseAlert(.protection)
        #expect(r.app.protectionSelected)
        r.app.selectedModuleID = AppModel.overviewID
        menu.choose(.protection)
        #expect(r.app.protectionSelected)
    }

    @Test func theMenuBarSaysThatTheMonitorStopped() async {
        let r = await Rig()
        let monitor = MonitorModel(service: r.service, client: FakeMonitorClient(), ownerCheck: r.owner, helper: { .ready },
                                   appBuild: "00000010", now: { [clock = r.clock] in clock.now }, limits: MemoryClock())
        r.app.monitor = monitor
        let menu = MenuBarModel(app: r.app, client: r.engine)
        await monitor.refresh()
        #expect(menu.alertItems.isEmpty)
        r.clock.move(MonitorState.connectLimit)
        await monitor.refresh()
        #expect(menu.alertItems == [MenuAlertLine(text: MonitorText.line(.stopped), target: .protection, button: "Review")])
        #expect(menu.statusIcon == .brand)
    }
}
