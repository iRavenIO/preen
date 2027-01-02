import Foundation
import Testing
@testable import PreenKit

// The Updates page, with a scripted engine and made apps. No test asks a server.

private func decode(_ object: [String: Any]) -> EngineEvent {
    try! EngineEvent.decode(line: try! JSONSerialization.data(withJSONObject: object))
}

private func app(_ id: String, _ state: String = "newer", name: String? = nil, new: String? = "2.0") -> [String: Any] {
    var o: [String: Any] = ["id": id, "name": name ?? "Name \(id)", "path": "/Applications/\(id).app", "bundle_id": "x.\(id)",
                            "version": "1.0", "source": "sparkle", "state": state, "size": 1000]
    if state == "newer", let new { o["new_version"] = new }
    return o
}

private func list(_ apps: [[String: Any]], cut: Bool = false) -> EngineEvent {
    decode(["type": "updates", "request_id": "x", "apps": apps, "cut": cut, "checked_at": "2026-12-23T10:00:00Z"])
}

private func done(_ id: String, _ state: String = "installed", reason: String = "", version: String = "2.0",
                  ran: Bool = false, reopened: Bool = false, noKey: Bool = false) -> EngineEvent {
    decode(["type": "update_done", "request_id": "x", "id": id, "state": state, "reason": reason, "version": version,
            "in_trash": state == "installed", "ran": ran, "reopened": reopened, "no_key": noKey])
}

private func step(_ id: String, _ step: String, _ done: Int = 0, _ total: Int = 0) -> EngineEvent {
    decode(["type": "update_progress", "request_id": "x", "id": id, "step": step, "done": done, "total": total])
}

private func leftover(_ path: String) -> EngineEvent {
    decode(["type": "leftover", "request_id": "x", "path": path, "name": "Old"])
}

private func failure(_ code: String, _ message: String = "INNER") -> Step {
    .event(.error(ErrorEvent(requestID: "x", code: code, message: message)))
}

@MainActor
private func rig(_ apps: [[String: Any]] = [app("a"), app("b"), app("c", "current")], canInstall: Bool = true)
    async -> (ScriptedEngine, UpdatesModel) {
    let e = ScriptedEngine()
    e.script("updates_check", [.event(list(apps))])
    let m = UpdatesModel(client: e, canInstall: canInstall)
    await m.check()
    return (e, m)
}

@MainActor
private func update(_ m: UpdatesModel, _ id: String) async {
    m.ask(id)
    await m.confirm()
}

private func installs(_ e: ScriptedEngine) -> Int { e.requests.filter { $0.type == "update_install" }.count }

private func until(_ cond: @MainActor () -> Bool) async {
    for _ in 0..<1000 where await !cond() { try? await Task.sleep(for: .milliseconds(5)) }
}

@Suite(.timeLimit(.minutes(2))) @MainActor
struct UpdatesModelTests {
    @Test func aHostileListIsBoundedAndMadeSafe() async throws {
        var odd = app("o", "from-the-future", name: "A\u{202E}B\nC")
        odd["colour"] = "red"
        var noID = app("x"); noID["id"] = nil
        var long = app("l", name: String(repeating: "\u{6F22}", count: 400))
        long["path"] = "/Applications/" + String(repeating: "a", count: 2000)
        long["size"] = -5
        let noVersion = app("v", new: nil)
        var bare: [String: Any] = ["id": "bare"]
        bare["name"] = 7
        let (_, m) = await rig([odd, noID, long, noVersion, app("d"), app("d"), bare])
        #expect(m.rows.map(\.id) == ["o", "l", "v", "bare"] && m.dropped == 3)
        #expect(m.rows[0].state == .failed && !m.rows[0].name.contains("\n") && !m.rows[0].name.contains("\u{202E}"))
        #expect(m.rows[1].name.utf8.count <= 500 && m.rows[1].path.isEmpty && m.rows[1].size == nil)
        // Newer with nothing to name, and a row with nothing: neither counts as current.
        #expect(m.rows[2].state == .failed && m.rows[3].state == .failed && m.rows[3].name == "An app with no name")
        let (_, many) = await rig((0..<700).map { app("a\($0)") })
        #expect(many.rows.count == 500 && many.dropped == 200)
        // A list without its apps is no list.
        #expect(throws: (any Error).self) {
            try EngineEvent.decode(line: Data(#"{"type":"updates","request_id":"x"}"#.utf8))
        }
    }

    @Test func unknownWordsInTheEventsOfAnUpdate() throws {
        guard case .updateDone(let d) = decode(["type": "update_done", "request_id": "x", "id": "a", "state": "half"]),
              case .updateProgress(let p) = step("a", "polish", 9, 3) else { Issue.record("not decoded"); return }
        #expect(d.state == .unknown && d.reason.isEmpty && !d.inTrash)
        #expect(p.step == .unknown && p.done == 3)
    }

    @Test func anOpeningThatIsNotInTheLogIsSaidInOneLine() {
        let line = "Preen could not write in its log that it opened this app again."
        for state in ["installed", "unchanged"] {
            for (field, want) in [(true, line), (false, nil), (nil, nil)] as [(Bool?, String?)] {
                var event: [String: Any] = ["type": "update_done", "request_id": "x", "id": "a", "state": state, "ran": true,
                                            "reopened": true]
                event["unnoted"] = field
                guard case .updateDone(let d) = decode(event) else { Issue.record("not decoded"); return }
                #expect(d.unnoted == (field ?? false) && d.state.rawValue == state)
                #expect(UpdatesText.unnoted(d) == want)
            }
        }
    }

    @Test func everyReasonHasItsOwnWordsAndNoCode() {
        let texts = UpdatesText.reasons.map(UpdatesText.why)
        #expect(UpdatesText.reasons.count == 35 && Set(texts).count == texts.count)
        let fallback = UpdatesText.why("later-reason")
        #expect(fallback == "Preen could not update this app.")
        for (reason, text) in zip(UpdatesText.reasons, texts) {
            #expect(!text.isEmpty && text != fallback && text.hasSuffix("."), "\(reason)")
            if reason.contains("-") { #expect(!text.contains(reason), "\(reason): \(text)") }
            #expect(UpdatesText.unchanged(reason, name: "X").hasSuffix("X was not changed."))
        }
        for reason in ["team", "signature", "gatekeeper", "unsafe-content"] {
            #expect(UpdatesText.why(reason).hasPrefix("The download did not pass Preen's checks, so it was not used. "))
        }
        #expect(UpdatesText.why("app-management").contains("System Settings, Privacy & Security, App Management"))
        for state in UpdateState.allCases where state != .newer { #expect(!UpdatesText.groupReason(state).isEmpty) }
    }

    @Test func theWordsOfAnInstalledApp() {
        let plain = UpdateDone(id: "a", state: .installed, inTrash: true, ran: true, reopened: true)
        #expect(UpdatesText.installed(plain, name: "X", version: "2.0")
            == "X was updated to 2.0. The old version is in the Trash. To use it again, drag it to Applications.")
        let rest = UpdateDone(id: "a", state: .installed, inTrash: true, ran: true, noKey: true)
        let text = UpdatesText.installed(rest, name: "X", version: "2.0")
        #expect(text.contains("Open X yourself.") && text.contains("Preen cannot update it the next time; use the app itself."))
    }

    @Test func nothingIsAskedBeforeTheButton() async {
        let engine = ScriptedEngine()
        engine.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            capabilities: [updatesCheckCapability, updateInstallCapability, overviewCapability]))
        let a = AppModel(client: engine, preferences: Preferences(store: MemoryPreferenceStore()),
                         ownerCheck: FakeOwnerCheck(.approved))
        await a.start()
        #expect(a.hasUpdates && a.sidebarOrder.contains("updates"))
        #expect(a.chooseScreen("updates") && a.updatesSelected)
        await a.scanAgain()
        engine.script("overview", [])
        await a.overview?.scan()
        #expect(a.updates?.newerCount == nil)
        #expect(!engine.requests.contains { $0.type.hasPrefix("update") })
        engine.script("updates_check", [.event(list([app("a")]))])
        await a.updates?.check()
        #expect(engine.requests.filter { $0.type == "updates_check" }.count == 1)
        #expect(a.updates?.newerCount == 1)
    }

    @Test func thePageNeedsTheCapabilityAndTheButtonAnother() async {
        let a = AppModel(client: ScriptedEngine(), preferences: Preferences(store: MemoryPreferenceStore()))
        await a.start()
        #expect(a.updates == nil && !a.sidebarOrder.contains("updates"))
        let (e, m) = await rig(canInstall: false)
        await update(m, "a")
        #expect(!m.offersUpdate(m.rows[0]) && m.question == nil && installs(e) == 0)
    }

    @Test func thePageSitsAfterMaintenance() {
        let speed = ModuleNames.sections.first { $0.title == "Speed" }
        #expect(speed?.ids == ["memory", "startup", "maintenance", "updates", "network"])
        #expect(ModuleNames.name(for: "updates", fallback: "") == "Updates")
    }

    @Test func nothingIsSentWithoutTheYes() async {
        let (e, m) = await rig()
        await m.confirm()
        m.ask("a")
        #expect(m.question?.id == "a" && installs(e) == 0)
        m.back()
        await m.confirm()
        #expect(installs(e) == 0)
        e.script("update_install", [.event(done("a"))])
        await update(m, "a")
        #expect(e.requests.contains(.updateInstall(id: "a", newVersion: "2.0", onlyClosed: false)) && installs(e) == 1)
    }

    @Test func theNumberGoesDownAfterAnInstallAndTheResultStaysUntilTheNextList() async {
        let (e, m) = await rig()
        #expect(m.newerCount == 2 && !m.allCurrent)
        e.script("update_install", [.event(step("a", "download", 5, 10)), .event(done("a"))])
        await update(m, "a")
        #expect(m.newerCount == 1 && m.results["a"]?.state == .installed && !m.offersUpdate(m.rows[0]))
        e.script("updates_check", [.event(list([app("b")]))])
        await m.check()
        #expect(m.results.isEmpty && m.rows.map(\.id) == ["b"])
    }

    @Test func allUpToDateNeedsEveryAppCheckedAndCurrent() async {
        let (_, good) = await rig([app("a", "current")])
        #expect(good.allCurrent)
        for state in ["failed", "not-secure", "store", "cannot-check", "needs-newer-macos", "newer-in-app", "not-for-this-mac"] {
            let (_, m) = await rig([app("a", "current"), app("b", state)])
            #expect(!m.allCurrent, "\(state)")
        }
        var noID = app("x"); noID["id"] = nil
        let (_, dropped) = await rig([app("a", "current"), noID])
        let (_, empty) = await rig([])
        #expect(!dropped.allCurrent && !empty.allCurrent)
        let e = ScriptedEngine()
        e.script("updates_check", [.event(list([app("a", "current")], cut: true))])
        let cut = UpdatesModel(client: e, canInstall: true)
        await cut.check()
        #expect(!cut.allCurrent)
    }

    @Test func aRunShowsItsStepsAndRefusesEverythingElse() async {
        let (e, m) = await rig()
        e.script("update_install", [.event(step("a", "download", 25, 100)), .hold])
        let t = Task { await update(m, "a") }
        await until { m.running?.share == 25 }
        #expect(m.running?.canCancel == true && !m.canCheck && !m.canUpdate(m.rows[1]))
        m.ask("b")
        await m.check()
        #expect(m.question == nil && installs(e) == 1 && e.requests.filter { $0.type == "updates_check" }.count == 1)
        e.push(step("a", "quit"))
        await until { m.running?.step == .quit }
        await m.cancelUpdate()
        #expect(m.running?.canCancel == false && !e.requests.contains { $0.type == "cancel" })
        e.push(done("a"))
        e.finishHeld()
        await t.value
        #expect(!m.isUpdating && m.canCheck)
    }

    @Test func cancelIsSentOnceAndTheAppIsAsItWas() async {
        let (e, m) = await rig()
        e.script("update_install", [.event(step("a", "download", 1, 9)), .hold])
        e.onCancel = [done("a", "unchanged", reason: "cancelled")]
        let t = Task { await update(m, "a") }
        await until { m.running?.share != nil }
        await m.cancelUpdate()
        await m.cancelUpdate()
        await t.value
        #expect(e.requests.filter { $0.type == "cancel" }.count == 1)
        #expect(m.results["a"]?.reason == "cancelled" && m.offersUpdate(m.rows[0]) && m.newerCount == 2)
    }

    @Test func anUpdateThatWaitsForACleanCanBeCancelled() async {
        let (e, m) = await rig()
        e.script("update_install", [.event(step("a", "waiting")), .hold])
        e.onCancel = [done("a", "unchanged", reason: "cancelled")]
        let t = Task { await update(m, "a") }
        await until { m.running?.step == .waiting }
        #expect(m.running?.canCancel == true)
        #expect(UpdatesText.step(.waiting, name: "A", share: nil) == "Preen is cleaning. The update starts when that is done.")
        await m.cancelUpdate()
        await t.value
        #expect(e.requests.filter { $0.type == "cancel" }.count == 1 && m.results["a"]?.reason == "cancelled")
    }

    @Test func theNewStatesAreReadAndSayWhatToDo() async {
        var inApp = app("i", "newer-in-app"); inApp["new_version"] = "3.0"
        let (_, m) = await rig([inApp, app("n", "not-for-this-mac")])
        #expect(m.rows.map(\.state) == [.newerInApp, .notForThisMac] && m.rows[0].newVersion == "3.0")
        #expect(!m.offersUpdate(m.rows[0]) && !m.allCurrent && m.newerCount == 0)
        #expect(UpdatesText.groupReason(.newerInApp) == "A newer version exists. Look in the app itself.")
        #expect(UpdatesText.groupReason(.notForThisMac) == "A newer version exists, but not for this Mac.")
    }

    @Test func theDeveloperAndAMajorUpgradeAreRead() async {
        var row = app("a"); row["developer"] = "Example\u{202E} Ltd\n"; row["major"] = true
        let (_, m) = await rig([row, app("b")])
        #expect(m.rows[0].major && m.rows[0].developer.hasPrefix("Example"))
        #expect(!m.rows[0].developer.contains("\u{202E}") && !m.rows[0].developer.contains("\n"))
        #expect(!m.rows[1].major && m.rows[1].developer.isEmpty)
        #expect(UpdatesText.developer("Example Ltd") == "Developer: Example Ltd")
        #expect(UpdatesText.major == "This is a major upgrade. It may need a new licence.")
    }

    @Test func theHeadingNeverDeniesANewerVersion() async {
        for state in ["newer-in-app", "needs-newer-macos", "not-for-this-mac"] {
            let (_, m) = await rig([app("a", "current"), app("b", state)])
            #expect(m.emptySummary == "Nothing that Preen can install.", "\(state)")
        }
        let (_, failed) = await rig([app("a", "current"), app("b", "failed")])
        #expect(failed.emptySummary == "No newer versions were found.")
        let (_, none) = await rig([])
        #expect(none.emptySummary == UpdatesText.noApps)
    }

    @Test func aProxyIsSaidForACheckAndForAnUpdate() async {
        let sentence = "This Mac uses a proxy, and Preen does not use it, so Preen stopped. Look for updates in the apps themselves."
        let (e, m) = await rig()
        e.script("updates_check", [failure("updates-proxy")])
        await m.check()
        #expect(m.problem == sentence && m.rows.count == 3)
        #expect(UpdatesText.why("proxy") == sentence)
    }

    @Test func everyOtherResultSaysToOpenTheAppThatStayedClosed() {
        for state in [UpdateDone.State.unchanged, .unknown] {
            let closed = UpdateDone(id: "a", state: state, ran: true)
            #expect(UpdatesText.openYourself(closed, name: "X") == " Open X yourself.")
        }
        #expect(UpdatesText.openYourself(UpdateDone(id: "a", state: .unchanged, ran: true, reopened: true), name: "X").isEmpty)
        #expect(UpdatesText.openYourself(UpdateDone(id: "a", state: .unchanged), name: "X").isEmpty)
    }

    @Test func aBrokenSignatureLeavesTheButtonForANewTry() async {
        for reason in ["broken", "wrong-file", "locked", "background", "other-copy", "proxy"] {
            let (e, m) = await rig()
            e.script("update_install", [.event(done("a", "unchanged", reason: reason))])
            await update(m, "a")
            #expect(m.offersUpdate(m.rows[0]), "\(reason)")
        }
    }

    @Test func aReasonThatNoRetryChangesTakesTheButtonAway() async {
        let (e, m) = await rig()
        e.script("update_install", [.event(done("a", "unchanged", reason: "needs-admin"))])
        await update(m, "a")
        #expect(!m.offersUpdate(m.rows[0]) && m.offersUpdate(m.rows[1]) && m.newerCount == 2)
    }

    @Test func aLostAnswerSaysWhatCanBeKnown() async {
        for (name, unknown) in [("download", false), ("check", false), ("quit", true), ("replace", true)] {
            let (e, m) = await rig()
            e.script("update_install", [.event(step("a", name))])
            await update(m, "a")
            #expect(m.results["a"]?.state == (unknown ? .unknown : .unchanged), "\(name)")
            #expect(m.lost == (unknown ? ["Name a"] : []), "\(name)")
        }
    }

    @Test func theEndOfTheEngineInsideTheChangeIsUnknown() async {
        let (e, m) = await rig()
        e.script("update_install", [.event(step("a", "replace")), .hold])
        let t = Task { await update(m, "a") }
        await until { m.running?.step == .replace }
        m.engineDidExit()
        e.exitEngine(EngineExit(status: 1, requested: false))
        await t.value
        #expect(m.results["a"]?.state == .unknown && m.lost == ["Name a"] && !m.canCheck)
    }

    @Test func refusalsAreAQuietLine() async {
        for (code, line) in [("busy", "Something else is running: update when it has ended."),
                             ("updates-busy", UpdatesText.checkBusy), ("update-changed", UpdatesText.notCurrent)] {
            let (e, m) = await rig()
            e.script("update_install", [failure(code, "something else is running: update when it has ended")])
            await update(m, "a")
            #expect(m.lines["a"] == line && m.results.isEmpty, "\(code)")
        }
    }

    @Test func aCheckThatFailsOrIsCancelledKeepsTheList() async {
        let (e, m) = await rig()
        e.script("updates_check", [failure("updates-failed")])
        await m.check()
        #expect(m.problem == UpdatesText.checkFailed && m.rows.count == 3)
        e.script("updates_check", [.event(leftover("/tmp/made/one")), .hold])
        e.onCancel = [.error(ErrorEvent(requestID: "x", code: "cancelled", message: "m"))]
        let t = Task { await m.check() }
        await until { m.leftovers.count == 1 }
        #expect(m.isChecking && !m.canCheck && !m.canUpdate(m.rows[0]))
        await m.cancelCheck()
        await t.value
        #expect(m.problem == UpdatesText.cancelled && m.rows.count == 3 && m.leftovers.map(\.path) == ["/tmp/made/one"])
        // The next list says what is left now.
        e.script("updates_check", [.event(list([app("a")]))])
        await m.check()
        #expect(m.leftovers.isEmpty && m.problem == nil)
    }

    @Test func aQuitDuringAnUpdateAsksFirstAndWaits() async {
        let engine = ScriptedEngine()
        engine.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
            capabilities: [updatesCheckCapability, updateInstallCapability]))
        engine.script("updates_check", [.event(list([app("a")]))])
        let a = AppModel(client: engine, preferences: Preferences(store: MemoryPreferenceStore()))
        await a.start()
        guard let m = a.updates else { Issue.record("no page"); return }
        await m.check()
        m.ask("a")
        #expect(a.switchBlockedReason != nil && a.quitDecision == .quitNow)
        engine.script("update_install", [.event(step("a", "replace")), .hold])
        let t = Task { await m.confirm() }
        await until { m.running?.step == .replace }
        #expect(a.anyBusy && a.quitDecision == .askToStop && !a.closingLastWindowQuits)
        #expect(a.quitAlertText == UpdatesText.quitAlert && a.switchBlockedReason == nil)
        a.beginQuit()
        let stop = Task { await a.stopForQuit() }
        try? await Task.sleep(for: .milliseconds(100))
        #expect(m.isUpdating)
        engine.push(done("a"))
        engine.finishHeld()
        await t.value
        await stop.value
        #expect(m.results["a"]?.state == .installed && !m.canCheck)
    }
}
