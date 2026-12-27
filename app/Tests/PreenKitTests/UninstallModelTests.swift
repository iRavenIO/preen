import Foundation
import Testing
@testable import PreenKit

// The quit to uninstall and the permissions in the model: the wire shapes from
// the engine's recorded streams (core/serve/testdata/uninstall), what is sent
// and when, and the words. The engine is a script; nothing is quit or reset.

private func repoRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/uninstall").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

private func uninstallFilled(_ line: String) -> String {
    var s = line
    s = s.replacingOccurrences(of: "\"$SIZE\"", with: "4096")
    s = s.replacingOccurrences(of: "\"$SECONDS\"", with: "110")
    s = s.replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-13T10:00:00Z\"")
    s = s.replacingOccurrences(of: "$HOME", with: "/Users/test")
    s = s.replacingOccurrences(of: "$SYS", with: "/Users/test/sys")
    s = s.replacingOccurrences(of: "$PLAN", with: "p1")
    s = s.replacingOccurrences(of: "$SNAP", with: "snap1")
    s = s.replacingOccurrences(of: "$SESSION", with: "s1")
    s = s.replacingOccurrences(of: "$APP[0]", with: "k1")
    var out = ""
    var rest = Substring(s)
    while let r = rest.range(of: "$ITEM[") {
        out += rest[..<r.lowerBound]
        rest = rest[r.upperBound...]
        let digits = rest.prefix { $0.isNumber }
        rest = rest.dropFirst(digits.count + 1)
        out += "item\(digits)"
    }
    return out + rest
}

private func recordedEvents(_ name: String) throws -> [EngineEvent] {
    let root = try #require(repoRoot(), "repo root not found")
    let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/uninstall/\(name).out.jsonl"), encoding: .utf8)
    return try text.split(separator: "\n").filter { !$0.isEmpty && !$0.hasPrefix("#") }
        .map { try EngineEvent.decode(line: Data(uninstallFilled(String($0)).utf8)) }
}

private struct NoList: Error {}

private let uninstallClock = Clock()

@MainActor
private func confirmNow(_ m: ModuleModel) async {
    uninstallClock.advance(1)
    await m.confirmPlan()
}

private func bundleItem(running: Bool, key: String = "k1", name: String = "Acme Foo", id: String = "com.acme.foo") -> ItemBody {
    ItemBody(id: "b-\(key)", path: "/Applications/\(name).app", rule: "apps.bundle", module: "applications", group: "installed-apps",
             title: "\(name).app", risk: "review", remove: "trash", sizeOnDisk: 100, nominalSize: 100,
             blocked: running ? "owner-running" : "", blockedBy: running ? name : "", appKey: key, app: id, appName: name,
             part: "bundle", match: "bundle", appDefault: true)
}

private func partItem(running: Bool, key: String = "k1", name: String = "Acme Foo", id: String = "com.acme.foo") -> ItemBody {
    ItemBody(id: "p-\(key)", path: "/Users/t/Library/Application Support/\(id)", rule: "apps.part", module: "applications",
             group: "installed-apps", title: id, risk: "review", remove: "trash", sizeOnDisk: 50, nominalSize: 50,
             blocked: running ? "owner-running" : "", blockedBy: running ? name : "", appKey: key, app: id, appName: name,
             part: "support", match: "id", appDefault: true)
}

private let appGroups = [GroupBody(id: "installed-apps", title: "Installed apps", items: 2, size: 150)]

@MainActor
private func appsModel(_ e: ScriptedEngine, running: Bool = true, capable: Bool = true, dev: Bool = false) async -> ModuleModel {
    e.script("scan", scanSteps([bundleItem(running: running), partItem(running: running)], groups: appGroups))
    let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                        groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps")],
                        client: e, now: { uninstallClock.date },
                        preferences: dev ? kitDevPrefs() : Preferences(store: MemoryPreferenceStore()))
    m.supportsQuitToUninstall = capable
    await m.scan()
    return m
}

private let quitBody = QuitPlanBody(appKey: "k1", name: "Acme Foo", bundleID: "com.acme.foo", running: ["Acme Foo"],
                                    ask: ["Acme Foo"], jobs: [JobBody(label: "com.acme.foo.helper", kind: "launch-agent")])
private let settingsBody = SettingsPlanBody(appKey: "k1", name: "Acme Foo", bundleID: "com.acme.foo",
                                            reset: [SettingsResetBody(key: "kTCCServiceCamera", service: "Camera", plain: "Camera"),
                                                    SettingsResetBody(key: "kTCCServiceScreenCapture", service: "ScreenCapture", plain: "Screen recording")],
                                            stop: [JobBody(label: "com.acme.foo.helper", kind: "launch-agent")],
                                            left: [SettingsLeftBody(plain: "Location Services", pane: "location"),
                                                   SettingsLeftBody(plain: "Local Network", pane: "local-network")])

private func quitPlan(quit: [QuitPlanBody] = [quitBody], settings: [SettingsPlanBody] = [settingsBody], needsQuit: Bool = true) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
        accepted: [AcceptedBody(item: "b-k1", action: "trash", needsQuit: needsQuit), AcceptedBody(item: "p-k1", action: "trash", needsQuit: needsQuit)],
        quits: quit, settings: settings)))
}

private func pending(_ n: Int = 1, force: Bool = true, again: Bool = true, seconds: Int = 110) -> EngineEvent {
    .quitPending(QuitPendingEvent(appKey: "k1", name: "Acme Foo", running: ["Acme Foo"], mainRunning: true, forceOK: force,
                                  tryAgainLeft: again, expiresInSeconds: seconds, pending: n))
}

private func executesApps(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { if case .executeApps = $0 { true } else { false } } }
private func plansApps(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { if case .planApps = $0 { true } else { false } } }
private func decisions(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { if case .quitDecision = $0 { true } else { false } } }

/// Ticks the app, asks, and answers the questions of the clean until the plan is shown.
@MainActor
private func toConfirmation(_ m: ModuleModel) async throws {
    let row = try #require(m.appRows.first)
    m.toggleUninstall(row)
    await m.clean()
}

@Suite(.timeLimit(.minutes(2))) @MainActor struct UninstallWireTests {
    @Test func everyRecordedUninstallEventDecodes() throws {
        let root = try #require(repoRoot(), "repo root not found")
        let dir = root.appendingPathComponent("core/serve/testdata/uninstall")
        let files = try FileManager.default.contentsOfDirectory(atPath: dir.path).filter { $0.hasSuffix(".out.jsonl") }.sorted()
        #expect(files.count >= 20)
        var seen = Set<String>()
        for f in files {
            let name = String(f.dropLast(".out.jsonl".count))
            for ev in try recordedEvents(name) {
                if case .unknown(let t, _) = ev { Issue.record("\(f): unknown type \(t)") }
                seen.insert(String(describing: ev).prefix { $0 != "(" }.description)
            }
        }
        for t in ["appQuit", "quitPending", "settingsDone", "quitDecided", "permissions", "permissionsResetDone", "planReady", "runDone"] {
            #expect(seen.contains(t), "no recorded \(t) event")
        }
    }

    @Test func thePlanOfARunningAppCarriesWhatTheConfirmationNeeds() throws {
        let events = try recordedEvents("plan")
        guard case .planReady(let p)? = events.first(where: { if case .planReady = $0 { true } else { false } }) else { Issue.record("no plan"); return }
        #expect(p.accepted.count == 3 && p.accepted.allSatisfy(\.needsQuit))
        let q = try #require(p.quits.first)
        #expect(q.ask == ["Acme Foo"] && q.running == ["Acme Foo"] && q.jobs == [JobBody(label: "com.acme.foo.helper", kind: "launch-agent")])
        let s = try #require(p.settings.first)
        #expect(s.reset.map(\.plain) == ["Camera", "Screen recording"] && s.left.map(\.pane) == ["location", "privacy", "local-network"])
    }

    @Test func aRefusedQuitCarriesItsReason() throws {
        guard case .planReady(let p)? = try recordedEvents("refused").first(where: { if case .planReady = $0 { true } else { false } }) else { Issue.record("no plan"); return }
        let r = try #require(p.quits.first?.refused)
        #expect(r.reason == "quit-refused" && r.detail.contains("protected app"))
        #expect(p.accepted.isEmpty)
    }

    @Test func thePendingQuitCarriesTheNumberAndTheTimeLeft() throws {
        guard case .quitPending(let p)? = try recordedEvents("force").first(where: { if case .quitPending = $0 { true } else { false } }) else { Issue.record("no pending"); return }
        #expect(p.pending == 1 && p.forceOK && p.mainRunning && p.tryAgainLeft && p.expiresInSeconds == 110)
        guard case .quitPending(let late)? = try recordedEvents("tryagain-used").last(where: { if case .quitPending = $0 { true } else { false } }) else { Issue.record("wrong event"); return }
        #expect(late.pending == 2 && !late.tryAgainLeft)
        guard case .quitPending(let no)? = try recordedEvents("forcerefused").first(where: { if case .quitPending = $0 { true } else { false } }) else { Issue.record("wrong event"); return }
        #expect(!no.forceOK)
    }

    @Test func aQuitDoneOfARunDiffersFromTheMemoryOne() throws {
        let memory = #"{"type":"quit_done","request_id":"5","state":"quit","name":"Editor","force":false}"#
        if case .quitDone = try EngineEvent.decode(line: Data(memory.utf8)) {} else { Issue.record("a memory quit_done is not the memory event") }
        let run = #"{"type":"quit_done","request_id":"5","plan":"p","app_key":"k1","name":"Foo","state":"force-quit","force":true,"asked":["Foo"],"running":[],"jobs":[]}"#
        guard case .appQuit(let q) = try EngineEvent.decode(line: Data(run.utf8)) else { Issue.record("not an uninstall quit"); return }
        #expect(q.state == "force-quit" && q.force && !EngineEvent.appQuit(q).isTerminal)
        #expect(!EngineEvent.quitPending(QuitPendingEvent(appKey: "k", name: "n")).isTerminal && !EngineEvent.settingsDone(SettingsDoneEvent(appKey: "k", name: "n")).isTerminal)
        #expect(EngineEvent.quitDecided(QuitDecisionEvent(appKey: "k", decision: "skip", pending: 1)).isTerminal)
    }

    @Test func theSettingsOfARunDecode() throws {
        guard case .settingsDone(let s)? = try recordedEvents("unreadable").first(where: { if case .settingsDone = $0 { true } else { false } }) else { Issue.record("no settings"); return }
        #expect(s.resetAll && s.resets.first?.state == "unknown" && s.left.count == 3)
        guard case .runDone(let d)? = try recordedEvents("run").last else { Issue.record("no run done"); return }
        #expect(d.summary.quits == 1 && d.summary.settings == 1)
    }

    @Test func thePermissionsAndTheirResetDecode() throws {
        guard case .permissions(let p)? = try recordedEvents("permissions").first(where: { if case .permissions = $0 { true } else { false } }) else { Issue.record("no list"); return }
        #expect(p.snapshot == "snap1" && p.rows.count == 7 && p.gone == ["r5"] && !p.fullDiskAccessNeeded)
        // The recorded reading now also holds two rows of a program with a path, in the section of rows tied to no app.
        #expect(p.byService.map(\.group) == ["Accessibility", "Camera", "Location Services", "Microphone", "Screen and system audio recording"])
        guard case .permissions(let u)? = try recordedEvents("permissions-unreadable").first(where: { if case .permissions = $0 { true } else { false } }) else { Issue.record("wrong event"); return }
        #expect(u.fullDiskAccessNeeded && u.sources.filter { $0.state == "unknown" }.count == 2)
        let resets = try recordedEvents("permissions-reset").compactMap { ev -> PermissionsResetDoneEvent? in if case .permissionsResetDone(let r) = ev { r } else { nil } }
        #expect(resets.count == 3 && resets[0].dryRun && resets[0].items[0].would == "tccutil reset Camera com.acme.foo")
        #expect(resets[1].items[0].verified == "gone" && resets[2].items[0].state == "refused")
    }

    @Test func requestsEncodeTheNewFieldsAndOnlyWhenTheyHaveValues() throws {
        func obj(_ r: EngineRequest) throws -> [String: Any] {
            try #require(try JSONSerialization.jsonObject(with: r.encoded(id: "7")) as? [String: Any])
        }
        let plain = try obj(.planApps(session: "s", items: ["a"], confirmed: [:], removal: .trash, quitApps: [], settingsApps: []))
        #expect(plain["quit_apps"] == nil && plain["settings_apps"] == nil)
        let both = try obj(.planApps(session: "s", items: ["a"], confirmed: [:], removal: .trash, quitApps: ["k1"], settingsApps: ["k1", "k2"]))
        #expect(both["quit_apps"] as? [String] == ["k1"] && both["settings_apps"] as? [String] == ["k1", "k2"] && both["type"] as? String == "plan")
        let run = try obj(.executeApps(plan: "p", dryRun: false, removal: .trash, confirmedPermanent: nil, quitApps: ["k1"], settingsApps: []))
        #expect(run["quit_apps"] as? [String] == ["k1"] && run["settings_apps"] == nil && run["dry_run"] as? Bool == false)
        let d = try obj(.quitDecision(plan: "p", appKey: "k1", pending: 2, decision: .tryAgain))
        #expect(d["type"] as? String == "quit_decision" && d["pending"] as? Int == 2 && d["decision"] as? String == "try-again" && d["app_key"] as? String == "k1")
        let r = try obj(.permissionsReset(snapshot: "s", app: "k1", services: ["kTCCServiceCamera"], dryRun: true))
        #expect(r["type"] as? String == "permissions_reset" && r["dry_run"] as? Bool == true && r["services"] as? [String] == ["kTCCServiceCamera"])
        #expect(try obj(.permissions)["type"] as? String == "permissions")
    }
}

@Suite(.timeLimit(.minutes(2))) @MainActor struct QuitToUninstallModelTests {
    @Test func aRunningAppCanBeTickedOnlyWhenTheEngineCanQuitIt() async throws {
        let off = try await appsModel(ScriptedEngine(), capable: false)
        let row = try #require(off.appRows.first)
        #expect(!off.uninstallTick(row).enabled, "without the capability the app stays blocked")
        #expect(off.uninstallTick(row).reason?.contains("is open") == true)
        off.toggleUninstall(row)
        #expect(off.selected.isEmpty)
        let on = try await appsModel(ScriptedEngine())
        let t = on.uninstallTick(try #require(on.appRows.first))
        #expect(t.enabled && t.opensFirst && t.reason == ModuleModel.opensFirstNote)
        on.toggleUninstall(try #require(on.appRows.first))
        #expect(on.selected.contains("b-k1"))
        // A reset of a running app is not offered: the person quits it.
        #expect(!on.canReset(try #require(on.appRows.first)))
    }

    @Test func aBundleThatIsBlockedForAnotherReasonStaysBlocked() async throws {
        let e = ScriptedEngine()
        var b = bundleItem(running: false)
        b.blocked = "needs-admin"
        e.script("scan", scanSteps([b, partItem(running: false)], groups: appGroups))
        let m = ModuleModel(id: "applications", title: "Applications", client: e, now: { uninstallClock.date })
        m.supportsQuitToUninstall = true
        await m.scan()
        #expect(!m.uninstallTick(try #require(m.appRows.first)).enabled)
    }

    @Test func withoutTheCapabilityNothingNewIsSent() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e, running: false, capable: false)
        e.script("plan", [planReady(accepted: ["b-k1", "p-k1"])])
        e.script("execute", [runDone(SummaryBody(trashed: 2, dryRun: false))])
        try await toConfirmation(m)
        await confirmNow(m)
        let plain = e.requests.filter { if case .plan = $0 { true } else { false } }
        #expect(plain == [.plan(session: "s1", items: ["b-k1", "p-k1"], confirmed: [:], removal: .trash)], "the plain plan, and no other: \(plain)")
        #expect(e.requests.contains { if case .execute(_, false, .trash, nil) = $0 { true } else { false } }, "the plain execute")
        #expect(plansApps(e).isEmpty && executesApps(e).isEmpty && decisions(e).isEmpty)
        #expect(!e.requests.contains { if case .permissions = $0 { true } else { false } })
    }

    @Test func thePlanNamesTheRunningAppAndTheRunStatesTheSameListsAgain() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        e.script("plan", [quitPlan()])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, quits: 1, settings: 1))))])
        try await toConfirmation(m)
        let plan = try #require(plansApps(e).first)
        guard case .planApps(_, _, _, _, let pq, let ps) = plan else { Issue.record("wrong event"); return }
        #expect(pq == ["k1"] && ps == ["k1"])
        await confirmNow(m)
        guard case .executeApps(_, let dry, _, _, let rq, let rs)? = executesApps(e).first else { Issue.record("no execute"); return }
        #expect(!dry && rq == pq && rs == ps, "execute states exactly what the plan was made with")
        guard case .done(let r) = m.state else { Issue.record("not done"); return }
        #expect(r.quits == 1 && r.settings == 1)
    }

    @Test func theConfirmationIsBuiltFromThePlan() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        e.script("plan", [quitPlan()])
        try await toConfirmation(m)
        guard case .confirmPlan(let p) = m.state else { Issue.record("no confirmation"); return }
        let app = try #require(p.apps.first)
        #expect(app.willQuit && p.quitting.count == 1)
        #expect(p.actionLabel == "Quit and Uninstall")
        #expect(p.sheetTitle == "Quit and uninstall Acme Foo?")
        let texts = app.planLines.map(\.text)
        #expect(texts.contains(UninstallText.openLine("Acme Foo")))
        #expect(texts.contains("Its login item com.acme.foo.helper will be stopped."))
        #expect(texts.filter { $0.contains("login item") }.count == 1, "one job is said once")
        #expect(texts.contains("Reset: Camera, Screen recording"))
        #expect(texts.contains("Left for you in System Settings: Location Services, Local Network"))
        #expect(app.leftPanes.map(\.pane) == ["location", "local-network"])
        #expect(app.settingsTickable && app.settingsOn)
        #expect(p.quitApps == ["k1"] && p.settingsApps == ["k1"])
    }

    @Test func theResetAllSentenceAndItsReasonAreShown() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let s = SettingsPlanBody(appKey: "k1", name: "Acme Foo", reset: [], resetAll: true,
                                 resetAllText: "all permissions macOS holds for com.acme.foo", why: "Give Preen Full Disk Access to see them",
                                 left: [SettingsLeftBody(plain: "Local Network", pane: "local-network")])
        e.script("plan", [quitPlan(settings: [s])])
        try await toConfirmation(m)
        guard case .confirmPlan(let p) = m.state else { Issue.record("no confirmation"); return }
        let reset = try #require(p.apps.first?.planLines.first { $0.id == "reset" })
        #expect(reset.text == "Reset: all permissions macOS holds for com.acme.foo. Preen cannot list them (give Preen Full Disk Access to see them).")
    }

    @Test func aRefusedQuitIsShownAsAReasonAndTheAppStaysInstalled() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let q = QuitPlanBody(appKey: "k1", name: "Acme Foo", refused: RefusedBody(reason: "quit-refused", detail: "Acme Foo is a protected app: quit it yourself"))
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [],
            rejected: [RejectedBody(item: "b-k1", reason: "quit-refused", detail: "Acme Foo is a protected app: quit it yourself"),
                       RejectedBody(item: "p-k1", reason: "quit-refused", detail: "Acme Foo is a protected app: quit it yourself")],
            quits: [q])))])
        try await toConfirmation(m)
        // Nothing accepted: the run does not start, and says why.
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.leftAlone.contains { $0.text.contains("protected app: quit it yourself") })
        #expect(executesApps(e).isEmpty)
    }

    @Test func turningThePermissionsTickOffMakesTheSamePlanWithoutThem() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        e.script("plan", [quitPlan(settings: [])])
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, quits: 1))))])
        try await toConfirmation(m)
        await m.setSettings(false, appKey: "k1")
        guard case .confirmPlan(let p) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(!p.apps[0].settingsOn && p.apps[0].planLines.map(\.text).contains(UninstallText.settingsOffLine))
        let plans = plansApps(e)
        #expect(plans.count == 2)
        guard case .planApps(_, _, _, _, let q2, let s2) = plans[1] else { Issue.record("wrong event"); return }
        #expect(q2 == ["k1"] && s2.isEmpty)
        await confirmNow(m)
        guard case .executeApps(_, _, _, _, let rq, let rs)? = executesApps(e).first else { Issue.record("no execute"); return }
        #expect(rq == ["k1"] && rs.isEmpty)
    }

    @Test func aPlanForAnAppThatWasNotAskedForIsNeverShown() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let other = QuitPlanBody(appKey: "k9", name: "Other", ask: ["Other"])
        e.script("plan", [quitPlan(quit: [quitBody, other])])
        try await toConfirmation(m)
        guard case .failed = m.state else { Issue.record("a plan for another app was shown: \(m.state)"); return }
        #expect(executesApps(e).isEmpty)
    }

    // MARK: The app that stayed open

    private func running(_ e: ScriptedEngine, _ m: ModuleModel) async throws -> Task<Void, Never> {
        e.script("plan", [quitPlan()])
        e.script("execute", [.hold])
        e.script("quit_decision", [.event(.quitDecided(QuitDecisionEvent(appKey: "k1", decision: "skip", pending: 1)))])
        try await toConfirmation(m)
        let run = Task { await confirmNow(m) }
        await waitUntil("the run") { !executesApps(e).isEmpty }
        return run
    }

    @Test func theCardNamesTheAppAndEachAnswerCarriesTheNumberOfItsQuestion() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(7))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        let card = try #require(m.uninstallRun.card)
        #expect(card.name == "Acme Foo" && card.pending == 7 && card.forceOK && card.tryAgainLeft)
        // The clock is shared by parallel tests, so count from the time the card says it was made.
        #expect(card.secondsLeft(now: card.expiresAt.addingTimeInterval(-110)) == 110)
        await m.answerQuit(.skip)
        #expect(decisions(e) == [.quitDecision(plan: "p1", appKey: "k1", pending: 7, decision: .skip)])
        #expect(m.uninstallRun.card == nil)
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(skipped: 2))))
        e.finishHeld()
        await run.value
    }

    @Test func noAnswerIsNeverSentByTheWindowAndTheCardSaysSo() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(1, seconds: 5))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        uninstallClock.advance(600)
        #expect(m.uninstallRun.card?.secondsLeft(now: uninstallClock.date) == 0)
        #expect(UninstallText.timeUp(name: "Acme Foo").contains("skips Acme Foo"))
        #expect(UninstallText.timeLeft(95, name: "Acme Foo").contains("1:35") && UninstallText.timeLeft(95, name: "Acme Foo").contains("skips Acme Foo"))
        #expect(decisions(e).isEmpty, "a timeout is the engine's skip, not an answer of the window")
        e.push(.appQuit(UninstallQuitEvent(appKey: "k1", name: "Acme Foo", state: "skipped", reason: "owner-running",
                                           detail: "Acme Foo is still running (Acme Foo) and was left alone")))
        await waitUntil("the card goes") { m.uninstallRun.card == nil }
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(skipped: 2, quits: 1))))
        e.finishHeld()
        await run.value
        guard case .done(let r) = m.state else { Issue.record("not done"); return }
        let app = try #require(r.apps.first)
        #expect(app.leftWhole && !app.done)
        #expect(app.afterLine.contains("left whole"))
        #expect(app.lines.contains { $0.text.contains("still open, so Preen left it whole") })
    }

    @Test func forceQuitIsNeverSentUntilItsOwnConfirmationIsArmedAndAnswered() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(3))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        #expect(m.uninstallRun.forceDialog == nil)
        // Asking opens the confirmation and sends nothing.
        m.askToForceQuit()
        #expect(m.uninstallRun.forceDialog?.pending == 3)
        #expect(decisions(e).isEmpty)
        // Not armed yet: a yes does nothing.
        #expect(!m.canConfirmForceQuit)
        await m.confirmForceQuit()
        #expect(decisions(e).isEmpty && m.uninstallRun.forceDialog != nil)
        // Cancel sends nothing and the question stays.
        m.cancelForceQuit()
        #expect(decisions(e).isEmpty && m.uninstallRun.card?.pending == 3)
        m.askToForceQuit()
        uninstallClock.advance(1)
        #expect(m.canConfirmForceQuit)
        await m.confirmForceQuit()
        #expect(decisions(e) == [.quitDecision(plan: "p1", appKey: "k1", pending: 3, decision: .force)])
        // A second yes sends nothing more.
        await m.confirmForceQuit()
        #expect(decisions(e).count == 1)
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await run.value
    }

    @Test func forceQuitIsNotOfferedOrSentWhenTheEngineDoesNotOfferIt() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(1, force: false))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        m.askToForceQuit()
        #expect(m.uninstallRun.forceDialog == nil && decisions(e).isEmpty)
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await run.value
    }

    @Test func aNewQuestionClosesTheForceConfirmationOfTheOldOne() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(1))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        m.askToForceQuit()
        uninstallClock.advance(1)
        e.push(pending(2))
        await waitUntil("the second question") { m.uninstallRun.card?.pending == 2 }
        #expect(m.uninstallRun.forceDialog == nil, "the yes was for question 1")
        await m.confirmForceQuit()
        #expect(decisions(e).isEmpty)
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await run.value
    }

    @Test func anErrorAnswerIsShownAsASentenceAndNeverRetried() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.script("quit_decision", [.event(.error(ErrorEvent(requestID: "x", code: "try-again-used", message: "engine: used")))])
        e.push(pending(2, again: true))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        await m.answerQuit(.tryAgain)
        #expect(decisions(e).count == 1, "one request, no retry as something else")
        #expect(m.uninstallRun.notice == "Try Again was already used for this app.")
        #expect(m.uninstallRun.card?.tryAgainLeft == false && m.uninstallRun.card?.pending == 2)
        // Try Again is no longer sent from the model either.
        await m.answerQuit(.tryAgain)
        #expect(decisions(e).count == 1)
        e.script("quit_decision", [.event(.error(ErrorEvent(requestID: "x", code: "no-pending-quit", message: "engine: no")))])
        await m.answerQuit(.skip)
        #expect(decisions(e).count == 2 && m.uninstallRun.card == nil)
        #expect(m.uninstallRun.notice?.contains("already answered or has run out of time") == true)
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await run.value
    }

    @Test func forceNotAllowedTakesTheButtonAway() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(1))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        e.script("quit_decision", [.event(.error(ErrorEvent(requestID: "x", code: "force-not-allowed", message: "no")))])
        m.askToForceQuit()
        uninstallClock.advance(1)
        await m.confirmForceQuit()
        #expect(m.uninstallRun.card?.forceOK == false && m.uninstallRun.notice == "Force Quit is not offered for this app, so it was not used.")
        #expect(decisions(e).count == 1)
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await run.value
    }

    @Test func theEnginesFirstQuitLineIsShownWhileItAsks() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        #expect(m.uninstallRun.asking.map(\.text) == ["Asking Acme Foo to quit\u{2026}"])
        e.push(.appQuit(UninstallQuitEvent(appKey: "k1", name: "Acme Foo", state: "quit", asked: ["Acme Foo"],
                                           jobs: [JobReportBody(label: "com.acme.foo.helper", state: "done", ran: true)])))
        e.push(.settingsDone(SettingsDoneEvent(appKey: "k1", name: "Acme Foo",
            resets: [ResetReportBody(key: "kTCCServiceCamera", plain: "Camera", state: "gone"),
                     ResetReportBody(key: "kTCCServiceMicrophone", plain: "Microphone", state: "unknown"),
                     ResetReportBody(key: "kTCCServiceScreenCapture", plain: "Screen recording", state: "still-there", pane: "screen-recording")],
            left: [SettingsLeftBody(plain: "Location Services", pane: "location")])))
        await waitUntil("the lines") { m.uninstallRun.done.count == 2 }
        #expect(m.uninstallRun.asking.isEmpty && m.uninstallRun.done[0] == "Acme Foo quit.")
        e.push(.result(ResultEvent(requestID: "x", item: "p-k1", state: "trashed", dryRun: false)))
        e.push(.result(ResultEvent(requestID: "x", item: "b-k1", state: "trashed", dryRun: false)))
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, quits: 1, settings: 1))))
        e.finishHeld()
        await run.value
        guard case .done(let r) = m.state else { Issue.record("not done"); return }
        let app = try #require(r.apps.first)
        #expect(app.done && !app.leftWhole)
        let texts = app.lines.map(\.text)
        #expect(texts.contains("Acme Foo quit when asked."))
        #expect(texts.contains("Stopped its login item com.acme.foo.helper."))
        #expect(texts.contains("Permissions reset: Camera."))
        #expect(texts.contains("Microphone: macOS took the reset; Preen could not check it."))
        let still = try #require(app.lines.first { $0.text.hasPrefix("Still listed after the reset: Screen recording") })
        #expect(still.pane == "screen-recording")
        #expect(app.lines.contains { $0.pane == "location" && $0.text == "Left for you in System Settings: Location Services." })
        #expect(texts.allSatisfy { !$0.contains("kTCC") && !$0.contains("still-there") && !$0.contains("force-quit") })
        #expect(m.uninstallRun.isEmpty)
    }

    @Test func aDryRunSaysWouldAndSendsNoDecision() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e, dev: true)
        e.script("plan", [quitPlan()])
        e.script("execute", [
            .event(.appQuit(UninstallQuitEvent(appKey: "k1", name: "Acme Foo", state: "would-quit", detail: "would first ask Acme Foo to quit", dryRun: true,
                                               asked: ["Acme Foo"], jobs: [JobReportBody(label: "com.acme.foo.helper", state: "would-stop")]))),
            .event(.settingsDone(SettingsDoneEvent(appKey: "k1", name: "Acme Foo", dryRun: true,
                resets: [ResetReportBody(key: "kTCCServiceCamera", plain: "Camera", state: "would-reset")]))),
            .event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, dryRun: true)))),
        ])
        try await toConfirmation(m)
        guard case .confirmPlan(let p) = m.state else { Issue.record("no confirmation"); return }
        #expect(p.dryRun && p.actionLabel == "Run Dry Run")
        await confirmNow(m)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        let texts = try #require(r.apps.first).lines.map(\.text)
        #expect(texts.contains("Preen would ask Acme Foo to quit first."))
        #expect(texts.contains("Would stop its login item com.acme.foo.helper."))
        #expect(texts.contains("Would reset: Camera."))
        #expect(decisions(e).isEmpty)
        #expect(m.uninstallRun.asking.isEmpty)
    }

    @Test func theButtonOfAPermanentRunSaysQuitFirst() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        var plan = PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "b-k1", action: "trash", needsQuit: true)],
                                  removal: "delete-permanently", totals: [PlanTotal(action: "delete-permanently", items: 1, bytes: 1_030_000_000)],
                                  apps: [PlanAppTotal(key: "k1", name: "Acme Foo", deleteItems: 1, deleteBytes: 1_030_000_000)],
                                  quits: [quitBody], settings: [settingsBody])
        plan.removal = "delete-permanently"
        let p = AppPlan.preview(items: m.items, requested: ["b-k1"], accepted: ["b-k1"], rejected: [], dryRun: false, plan: plan,
                                quitApps: ["k1"], settingsApps: ["k1"], uninstallCapable: true)
        #expect(p.actionLabel.hasPrefix("Quit and "))
    }
}

extension QuitToUninstallModelTests {
    // MARK: The plan

    @Test func aPlanWhoseSettingsNameAnAppThatWasNotAskedForIsNeverShown() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let other = SettingsPlanBody(appKey: "k9", name: "Other", reset: [SettingsResetBody(key: "kTCCServiceCamera", plain: "Camera")])
        e.script("plan", [quitPlan(settings: [settingsBody, other])])
        try await toConfirmation(m)
        guard case .failed = m.state else { Issue.record("a settings plan for another app was shown: \(m.state)"); return }
        #expect(executesApps(e).isEmpty)
    }

    @Test func theSheetSaysThatResettingCannotBeUndoneWheneverAResetIsPartOfTheRun() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        e.script("plan", [quitPlan()])
        try await toConfirmation(m)
        guard case .confirmPlan(let on) = m.state else { Issue.record("no confirmation"); return }
        #expect(on.introLines.contains("Resetting permissions cannot be undone."))
        #expect(!on.introLines.contains("Everything goes to the Trash, so you can put it back."), "no promise of a way back next to a reset")
        #expect(on.introLines.contains("Files go to the Trash, so you can put them back."))
        // With the permissions part off there is no reset, and only the line of a plain uninstall stands.
        e.script("plan", [quitPlan(settings: [])])
        await m.setSettings(false, appKey: "k1")
        guard case .confirmPlan(let off) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(off.introLines == ["Everything goes to the Trash, so you can put it back."])
        // A reset of "all permissions" counts too.
        let all = SettingsPlanBody(appKey: "k1", name: "Acme Foo", reset: [], resetAll: true, resetAllText: "all permissions macOS holds for com.acme.foo")
        let p = AppPlan.preview(items: m.items, requested: ["b-k1", "p-k1"], accepted: ["b-k1", "p-k1"], rejected: [], dryRun: false,
                                plan: PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "b-k1", action: "trash"), AcceptedBody(item: "p-k1", action: "trash")],
                                                     quits: [quitBody], settings: [all]),
                                quitApps: ["k1"], settingsApps: ["k1"], uninstallCapable: true)
        #expect(p.introLines.last == "Resetting permissions cannot be undone.")
    }

    @Test func theSheetDoesNotSayNothingIsLeftNextToWhatIsLeftInSystemSettings() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        e.script("plan", [quitPlan()])
        try await toConfirmation(m)
        guard case .confirmPlan(let withLeft) = m.state else { Issue.record("no confirmation"); return }
        #expect(withLeft.apps[0].nothingLeftLine == nil, "System Settings still holds something of it")
        let noLeft = SettingsPlanBody(appKey: "k1", name: "Acme Foo", reset: [SettingsResetBody(key: "kTCCServiceCamera", plain: "Camera")])
        e.script("plan", [quitPlan(settings: [noLeft])])
        await m.setSettings(true, appKey: "k1")
        guard case .confirmPlan(let clean) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(clean.apps[0].nothingLeftLine == "No file of it is left.")
        // With its permissions and settings switched off they stay where they are.
        e.script("plan", [quitPlan(settings: [])])
        await m.setSettings(false, appKey: "k1")
        guard case .confirmPlan(let off) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(off.apps[0].nothingLeftLine == nil)
    }

    @Test func anUnreadablePermissionListIsNeverSaidToBeEmpty() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let s = SettingsPlanBody(appKey: "k1", name: "Acme Foo", reset: [], why: "Give Preen Full Disk Access to see them")
        e.script("plan", [quitPlan(settings: [s])])
        try await toConfirmation(m)
        guard case .confirmPlan(let p) = m.state else { Issue.record("no confirmation"); return }
        let line = try #require(p.apps[0].planLines.first { $0.id == "reset" }).text
        #expect(!line.contains("holds no permission"), Comment(rawValue: line))
        #expect(line == "Preen could not read which permissions this app holds, so it will reset none (give Preen Full Disk Access to see them).")
        // With the list read and nothing found, the plain sentence stays.
        e.script("plan", [quitPlan(settings: [])])
        await m.setSettings(false, appKey: "k1")
        e.script("plan", [quitPlan(settings: [SettingsPlanBody(appKey: "k1", name: "Acme Foo", reset: [])])])
        await m.setSettings(true, appKey: "k1")
        guard case .confirmPlan(let q) = m.state else { Issue.record("no confirmation: \(m.state)"); return }
        #expect(q.apps[0].planLines.first { $0.id == "reset" }?.text == UninstallText.noneToReset)
    }

    @Test func theLoginItemsAreNamedEvenWhenTheAppIsNotOpenAndItsSettingsAreOff() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e, running: false)
        let q = QuitPlanBody(appKey: "k1", name: "Acme Foo", bundleID: "com.acme.foo", running: [], ask: [],
                             jobs: [JobBody(label: "com.acme.foo.helper", kind: "launch-agent")])
        let plan = PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "b-k1", action: "trash"), AcceptedBody(item: "p-k1", action: "trash")],
                                  quits: [q], settings: [])
        let p = AppPlan.preview(items: m.items, requested: ["b-k1", "p-k1"], accepted: ["b-k1", "p-k1"], rejected: [], dryRun: false, plan: plan,
                                quitApps: ["k1"], settingsApps: [], uninstallCapable: true)
        let app = try #require(p.apps.first)
        #expect(!app.willQuit)
        #expect(app.planLines.map(\.text).contains("Its login item com.acme.foo.helper will be stopped."))
    }

    // MARK: A question that is open when the run ends

    @Test func anEngineExitWithTheCardOrTheForceDialogOpenClearsBoth() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(4))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        m.askToForceQuit()
        #expect(m.uninstallRun.forceDialog != nil)
        await m.engineDidExit(EngineExit(status: 1))
        e.exitEngine(EngineExit(status: 1))
        await run.value
        guard case .interrupted = m.state else { Issue.record("not interrupted: \(m.state)"); return }
        #expect(m.uninstallRun.isEmpty && m.uninstallRun.forceDialog == nil && m.uninstallRun.card == nil)
        #expect(!m.canConfirmForceQuit, "no yes is left for a question that is gone")
        await m.confirmForceQuit()
        #expect(decisions(e).isEmpty)
    }

    @Test func aRunErrorWithTheCardOrTheForceDialogOpenClearsBoth() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(2))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        m.askToForceQuit()
        uninstallClock.advance(1)
        e.push(.error(ErrorEvent(requestID: "x", code: "internal", message: "engine: boom")))
        await run.value
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(m.uninstallRun.isEmpty && m.uninstallRun.forceDialog == nil)
        await m.confirmForceQuit()
        #expect(decisions(e).isEmpty, "the yes of a dead question sends nothing")
    }

    @Test func stopWithTheCardOpenEndsTheRunAndClearsTheCard() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(pending(5))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        m.askToForceQuit()
        e.onCancel = [.appQuit(UninstallQuitEvent(appKey: "k1", name: "Acme Foo", state: "skipped", reason: "cancelled", detail: "the run was stopped while the person was asked")),
                      .runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(skipped: 2, quits: 1)))]
        await m.cancel()
        await run.value
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(e.requests.contains { $0.type == "cancel" })
        #expect(m.uninstallRun.isEmpty && m.uninstallRun.forceDialog == nil)
        #expect(decisions(e).isEmpty, "Stop is not an answer to the question")
        let app = try #require(r.apps.first)
        #expect(app.lines.map(\.text).contains { $0.contains("The run was stopped before Acme Foo quit, so Preen left it whole.") }, "\(app.lines.map(\.text))")
    }

    @Test func aLateErrorOfAnAnswerNeverTouchesTheStateAfterTheRunEnded() async throws {
        for byEvent in [false, true] {
            let e = ScriptedEngine()
            let m = await appsModel(e)
            let run = try await running(e, m)
            e.push(pending(1))
            await waitUntil("the card") { m.uninstallRun.card != nil }
            // The answer is out and the engine has not replied yet.
            e.script("quit_decision", [.hold])
            let answer = Task { await m.answerQuit(.skip) }
            await waitUntil("the answer is sent") { !decisions(e).isEmpty }
            // The run ends meanwhile (the engine stops).
            await m.engineDidExit(EngineExit(status: 1))
            _ = run
            #expect(m.uninstallRun.isEmpty)
            // Then the engine's late reply comes: it belongs to the run that ended.
            if byEvent { e.push(.error(ErrorEvent(requestID: "x", code: "no-pending-quit", message: "late"))); e.finishHeld() }
            else { e.failHeld(EngineError.engine(code: "late", message: "late")) }
            await answer.value
            #expect(m.uninstallRun.notice == nil && m.uninstallRun.isEmpty, "a late \(byEvent ? "error event" : "failure") set a notice: \(String(describing: m.uninstallRun.notice))")
        }
    }

    @Test func answeringOneAppLeavesTheLineOfTheOtherAppThatIsBeingAsked() async throws {
        let e = ScriptedEngine()
        var items = [bundleItem(running: true), partItem(running: true)]
        items += [bundleItem(running: true, key: "k2", name: "Other App", id: "com.other.app"), partItem(running: true, key: "k2", name: "Other App", id: "com.other.app")]
        e.script("scan", scanSteps(items, groups: appGroups))
        let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                            groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps")], client: e, now: { uninstallClock.date })
        m.supportsQuitToUninstall = true
        await m.scan()
        for row in m.appRows { m.toggleUninstall(row) }
        let q2 = QuitPlanBody(appKey: "k2", name: "Other App", bundleID: "com.other.app", running: ["Other App"], ask: ["Other App"])
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: ["b-k1", "p-k1", "b-k2", "p-k2"].map { AcceptedBody(item: $0, action: "trash", needsQuit: true) }, quits: [quitBody, q2], settings: [])))])
        e.script("execute", [.hold])
        e.script("quit_decision", [.event(.quitDecided(QuitDecisionEvent(appKey: "k1", decision: "skip", pending: 1)))])
        await m.clean()
        let run = Task { await confirmNow(m) }
        await waitUntil("the run") { !executesApps(e).isEmpty }
        #expect(Set(m.uninstallRun.asking.map(\.appKey)) == ["k1", "k2"])
        e.push(pending(1))
        await waitUntil("the card") { m.uninstallRun.card != nil }
        await m.answerQuit(.skip)
        #expect(Set(m.uninstallRun.asking.map(\.appKey)) == ["k1", "k2"], "the line of Other App was dropped: \(m.uninstallRun.asking)")
        #expect(m.uninstallRun.asking.first { $0.appKey == "k1" }?.text == UninstallText.skipping("Acme Foo"))
        #expect(m.uninstallRun.asking.first { $0.appKey == "k2" }?.text == UninstallText.asking("Other App"))
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody())))
        e.finishHeld()
        await run.value
    }

    @Test func aQuitDoneWithAnAppKeyIsAnUninstallQuitAndOneWithoutIsLeftToTheMemoryScreen() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        let withKey = #"{"type":"quit_done","request_id":"5","plan":"p1","app_key":"k1","name":"Acme Foo","state":"quit","asked":["Acme Foo"],"running":[],"jobs":[]}"#
        let withoutKey = #"{"type":"quit_done","request_id":"5","state":"quit","name":"Editor","force":false}"#
        let first = try EngineEvent.decode(line: Data(withKey.utf8)), second = try EngineEvent.decode(line: Data(withoutKey.utf8))
        guard case .appQuit = first, case .quitDone = second else { Issue.record("decoded as \(first) and \(second)"); return }
        e.push(second)
        e.push(first)
        await waitUntil("the step") { m.uninstallRun.steps.count == 1 }
        #expect(m.uninstallRun.done == ["Acme Foo quit."], "only the quit with an app key is a step: \(m.uninstallRun.done)")
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, quits: 1))))
        e.finishHeld()
        await run.value
    }

    // MARK: The words of the Done screen

    @Test func aSkippedAppIsWordedFromItsReasonNotFromTheWordSkipped() throws {
        func line(_ reason: String) -> String {
            UninstallText.lines(UninstallQuitEvent(appKey: "k1", name: "Mail Plus", state: "skipped", reason: reason)).map(\.text).joined(separator: " | ")
        }
        #expect(line("owner-running").contains("Mail Plus was still open, so Preen left it whole."))
        #expect(line("cancelled").contains("The run was stopped before Mail Plus quit, so Preen left it whole.") && !line("cancelled").contains("still open"), Comment(rawValue: line("cancelled")))
        #expect(line("owner-unknown").contains("could not tell whether Mail Plus is still open") && !line("owner-unknown").contains("was still open"), Comment(rawValue: line("owner-unknown")))
        #expect(!line("somethingnew").contains("somethingnew") && line("somethingnew").contains("left Mail Plus whole"), Comment(rawValue: line("somethingnew")))
        func progress(_ reason: String) -> String { UninstallText.progress(UninstallQuitEvent(appKey: "k1", name: "Mail Plus", state: "skipped", reason: reason)) }
        #expect(progress("cancelled").contains("The run was stopped") && !progress("cancelled").contains("still open"))
        #expect(progress("owner-running").contains("is still open"))
    }

    @Test func aRefusedAppThatWasAskedToQuitIsNotSaidToHaveNotBeenAsked() throws {
        let never = UninstallQuitEvent(appKey: "k1", name: "Mail Plus", state: "refused", reason: "quit-refused", detail: "Mail Plus is a protected app: quit it yourself")
        let asked = UninstallQuitEvent(appKey: "k1", name: "Mail Plus", state: "refused", reason: "owner-running", detail: "quit Mail Plus to clean (Mail Plus is running)", asked: ["Mail Plus"])
        #expect(UninstallText.lines(never)[0].text.hasPrefix("Preen did not ask Mail Plus to quit, so it was left whole."))
        let t = UninstallText.lines(asked)[0].text
        #expect(t.hasPrefix("Preen asked Mail Plus to quit, but it was left whole.") && !t.contains("did not ask"), Comment(rawValue: t))
        #expect(UninstallText.progress(never) == "Preen did not ask Mail Plus to quit.")
        #expect(UninstallText.progress(asked) == "Mail Plus was asked to quit and was left whole.")
    }

    @Test func aJobThatCouldNotBeStoppedDoesNotClaimThatNothingWasMoved() throws {
        let q = UninstallQuitEvent(appKey: "k1", name: "Mail Plus", state: "quit-incomplete", asked: ["Mail Plus"],
                                   jobs: [JobReportBody(label: "com.example.helper", state: "failed", reason: "job-not-stopped", detail: "the job could not be stopped")])
        let t = UninstallText.lines(q).map(\.text)
        #expect(t.allSatisfy { !$0.contains("Nothing of it was moved") && !$0.contains("nothing of the app was moved") }, "\(t)")
        #expect(t[0] == "Mail Plus quit, but one of its login items could not be stopped, so the app stays installed.")
        #expect(t[1] == "Could not stop its login item com.example.helper, so the app stays installed.")
        let s = UninstallText.lines(SettingsDoneEvent(appKey: "k1", name: "Mail Plus", stops: [JobReportBody(label: "com.example.helper", state: "refused")])).map(\.text)
        #expect(s == ["Could not stop its login item com.example.helper, so the app stays installed."])
    }

    @Test func aJobThatWasNotRunningIsNotSaidToHaveBeenStopped() throws {
        let q = UninstallQuitEvent(appKey: "k1", name: "Mail Plus", state: "quit", asked: ["Mail Plus"], jobs: [
            JobReportBody(label: "ran.job", state: "done", ran: true),
            JobReportBody(label: "idle.job", state: "done", detail: "the job is not loaded")])
        let t = UninstallText.lines(q).map(\.text)
        #expect(t.contains("Stopped its login item ran.job."))
        #expect(t.contains("Its login item idle.job was not running, so nothing was stopped.") && !t.contains("Stopped its login item idle.job."))
    }

    @Test func anUnknownStateOfAResetOrAJobIsSaidNotDropped() throws {
        let s = SettingsDoneEvent(appKey: "k1", name: "Mail Plus",
                                  resets: [ResetReportBody(key: "kTCCServiceCamera", plain: "Camera", state: "gone"),
                                           ResetReportBody(key: "kTCCServiceMicrophone", plain: "Microphone", state: "brand-new-state")],
                                  stops: [JobReportBody(label: "odd.job", state: "weird")])
        let t = UninstallText.lines(s)
        #expect(t.contains { $0.text.contains("Microphone") && $0.text.contains("no words") && $0.tier == .warn }, "\(t.map(\.text))")
        #expect(t.contains { $0.text.contains("odd.job") && $0.text.contains("no words") })
        #expect(t.allSatisfy { !$0.text.contains("brand-new-state") && !$0.text.contains("weird") })
        let q = UninstallText.lines(UninstallQuitEvent(appKey: "k1", name: "Mail Plus", state: "gone", jobs: [JobReportBody(label: "odd.job", state: "weird")]))
        #expect(q.contains { $0.text.contains("odd.job") && $0.text.contains("no words") })
    }

    @Test func theProgressLineIsOnlyHandledWhenNothingFailedAndKnowsHowTheStepWent() throws {
        func line(_ resets: [ResetReportBody], stops: [JobReportBody] = []) -> UninstallLine {
            UninstallText.progressLine(SettingsDoneEvent(appKey: "k1", name: "Mail Plus", resets: resets, stops: stops))
        }
        let ok = ResetReportBody(key: "a", plain: "Camera", state: "gone"), bad = ResetReportBody(key: "b", plain: "Microphone", state: "failed")
        #expect(line([ok]).text == "Permissions and settings of Mail Plus handled." && line([ok]).tier == .good)
        #expect(line([bad]).text == "Permissions and settings of Mail Plus could not be handled." && line([bad]).tier == .warn)
        #expect(line([ok, bad]).text.contains("some could not be reset or stopped") && line([ok, bad]).tier == .warn)
        #expect(line([ok], stops: [JobReportBody(label: "j", state: "failed")]).tier == .warn)
        // The quit steps: a green check only for what went well.
        func tier(_ state: String, reason: String = "", asked: [String] = []) -> LineTier {
            UninstallText.progressLine(UninstallQuitEvent(appKey: "k1", name: "Mail Plus", state: state, reason: reason, asked: asked)).tier
        }
        #expect(tier("quit") == .good && tier("gone") == .good)
        #expect(tier("skipped", reason: "owner-running") == .warn && tier("refused") == .warn && tier("quit-incomplete") == .warn)
        #expect(tier("force-quit") != .good)
    }

    @Test func aRunKeepsTheTierOfEachStepForTheWindow() async throws {
        let e = ScriptedEngine()
        let m = await appsModel(e)
        let run = try await running(e, m)
        e.push(.appQuit(UninstallQuitEvent(appKey: "k1", name: "Acme Foo", state: "skipped", reason: "owner-running")))
        await waitUntil("the step") { m.uninstallRun.steps.count == 1 }
        #expect(m.uninstallRun.steps[0].tier == .warn && m.uninstallRun.done == ["Acme Foo is still open, so Preen is leaving it whole."])
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(skipped: 2, quits: 1))))
        e.finishHeld()
        await run.value
    }

    @Test func theOwnerOfAFileIsNamedWhenItsNameHoldsBrackets() throws {
        #expect(ResultText.ownerName("quit Foo (Beta) to clean (Mail is running)") == "Foo (Beta)")
        #expect(ResultText.ownerName("quit Xcode (running)") == "Xcode")
        #expect(ResultText.ownerName("Mail is running") == "Mail")
        #expect(ResultText.ownerName("something else") == nil)
        #expect(ResultText.text(reason: "owner-running", detail: "quit Foo (Beta) to clean (Mail is running)")
                == "Foo (Beta) is open, so this was left alone. Quit Foo (Beta) and clean again.")
    }

    @Test func theQuitQuestionNamesTheAppThatIsWaitingForAnAnswer() throws {
        let base = "A clean is running. Preen finishes the item it is on, stops, and then quits. Items already removed stay removed."
        #expect(UninstallText.quitAlertText(waiting: nil) == base)
        let text = UninstallText.quitAlertText(waiting: "Mail Plus")
        #expect(text.hasPrefix("Mail Plus is still open and Preen is waiting for your answer.") && text.hasSuffix(base), Comment(rawValue: text))
    }
}

@Suite(.timeLimit(.minutes(2))) @MainActor struct PermissionsModelTests {
    private func listEvent() throws -> PermissionsEvent {
        guard case .permissions(let p)? = try recordedEvents("permissions").first(where: { if case .permissions = $0 { true } else { false } }) else {
            throw NoList()
        }
        return p
    }

    private func model(_ e: ScriptedEngine) -> PermissionsModel { PermissionsModel(client: e, now: { uninstallClock.date }) }

    @Test func theReadingIsSortedByPermissionWithGoneAndUntiedApartAndKnowsItsAge() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.event(.permissions(try listEvent()))])
        let m = model(e)
        await m.refresh()
        #expect(m.phase == .ready)
        #expect(m.sections.map(\.title) == ["Camera", "Location Services", "Microphone", "Screen and system audio recording"])
        #expect(m.sections[0].rows.map(\.id) == ["r1"], "the gone row is not in the permission's list")
        #expect(m.sections[0].appCount == 1)
        #expect(m.goneRows.map(\.client) == ["com.gone.old.app"] && m.untiedRows.map(\.id) == ["r6", "r7"])
        #expect(m.age == "Read just now")
        uninstallClock.advance(150)
        #expect(m.age == "Read 2 minutes ago")
        #expect(e.requests.filter { $0 == .permissions }.count == 1)
        await m.refresh()
        #expect(e.requests.filter { $0 == .permissions }.count == 2, "Refresh asks again")
    }

    @Test func anAppsRowsAreFoundByItsBundleId() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.event(.permissions(try listEvent()))])
        let m = model(e)
        await m.refresh()
        let rows = m.rows(forBundleID: "com.acme.foo")
        #expect(rows.map(\.id) == ["r1", "r2", "r3", "r4"])
        #expect(m.rows(forBundleID: "").isEmpty && m.rows(forBundleID: "com.nobody").isEmpty)
        #expect(m.resettable(bundleID: "com.acme.foo").map(\.service) == ["kTCCServiceCamera", "kTCCServiceScreenCapture"])
        #expect(PermissionsText.name(rows[3]).contains("a program inside the app"))
        #expect(PermissionsText.removal(rows[0]) == "Preen can reset this" && PermissionsText.removal(rows[2]) == "Change it in System Settings")
        #expect(PermissionsText.state("has-settings") == "See System Settings" && PermissionsText.state("nonsense") == "Unknown")
    }

    @Test func anUnreadableSourceIsUnknownWithItsReasonInWordsNeverNone() async throws {
        let e = ScriptedEngine()
        guard case .permissions(let p)? = try recordedEvents("permissions-unreadable").first(where: { if case .permissions = $0 { true } else { false } }) else { Issue.record("wrong event"); return }
        e.script("permissions", [.event(.permissions(p))])
        let m = model(e)
        await m.refresh()
        #expect(m.fullDiskAccessNeeded && m.unreadSources.count == 2)
        #expect(m.unreadSources.map(PermissionsText.sourceLine) == [
            "Your privacy settings: Give Preen Full Disk Access to see them.",
            "The privacy settings of this Mac: Give Preen Full Disk Access to see them."])
        #expect(m.isUnknown(bundleID: "com.acme.foo"))
        #expect(m.sections.map(\.title) == ["Location Services"])
    }

    @Test func aFailedReadingIsASentenceAndItsRowsAreNotInventedByAnEngineError() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.event(.error(ErrorEvent(requestID: "x", code: "permissions-failed", message: "engine: boom")))])
        let m = model(e)
        await m.refresh()
        #expect(m.phase == .failed("Preen could not read the permissions.") && m.rows.isEmpty)
    }

    @Test func resetAsksWithADryRunFirstAndSendsOneRealRequestAfterOneArmedYes() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.event(.permissions(try listEvent()))])
        let items = [ResetItemBody(key: "kTCCServiceCamera", service: "Camera", bundleID: "com.acme.foo", state: "done", would: "tccutil reset Camera com.acme.foo"),
                     ResetItemBody(key: "kTCCServiceScreenCapture", service: "ScreenCapture", state: "refused", reason: "protected")]
        e.scriptEach("permissions_reset", [
            [.event(.permissionsResetDone(PermissionsResetDoneEvent(dryRun: true, app: "Acme Foo", appKey: "k1", items: items)))],
            [.event(.permissionsResetDone(PermissionsResetDoneEvent(app: "Acme Foo", appKey: "k1",
                items: [ResetItemBody(key: "kTCCServiceCamera", service: "Camera", state: "done", ran: true, verified: "gone")])))],
        ])
        let m = model(e)
        await m.refresh()
        await m.beginReset(bundleID: "com.acme.foo")
        let sent = e.requests.compactMap { r -> (Bool, [String])? in if case .permissionsReset(_, _, let s, let d) = r { (d, s) } else { nil } }
        #expect(sent.count == 1 && sent[0].0 && sent[0].1 == ["kTCCServiceCamera", "kTCCServiceScreenCapture"])
        guard case .confirm(let p)? = m.reset else { Issue.record("no confirmation: \(String(describing: m.reset))"); return }
        #expect(p.wouldReset.map(\.plain) == ["Camera"] && p.refused.count == 1 && p.refused[0].contains("does not change the permissions"))
        // Not armed: nothing is sent.
        await m.confirmReset()
        #expect(e.requests.filter { if case .permissionsReset = $0 { true } else { false } }.count == 1)
        uninstallClock.advance(1)
        await m.confirmReset()
        let all = e.requests.compactMap { r -> (Bool, [String])? in if case .permissionsReset(_, _, let s, let d) = r { (d, s) } else { nil } }
        #expect(all.count == 2 && !all[1].0 && all[1].1 == ["kTCCServiceCamera"], "the real request holds exactly what the confirmation showed")
        guard case .done(let r)? = m.reset else { Issue.record("not done"); return }
        #expect(r.lines == ["Camera: reset, and gone from the list."])
        #expect(r.worked == [true], "a line that is gone has the sign of a thing that worked")
        #expect(e.requests.filter { $0 == .permissions }.count == 2, "the list is read again after a reset")
    }

    @Test func onlyARowPreenCanResetNamesItsAppForTheButton() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.event(.permissions(try listEvent()))])
        let m = model(e)
        await m.refresh()
        for row in m.rows {
            let app = m.resetApp(of: row)
            #expect((app != nil) == (row.remove == "tccutil" && row.section == "app" && !row.appKey.isEmpty))
            if let app { #expect(!m.resettable(bundleID: app.id, path: app.path).isEmpty) }
        }
        #expect(m.rows.contains { m.resetApp(of: $0) != nil })
    }

    @Test func cancellingTheResetSendsNothingMoreAndAnUnknownAppSendsNothingAtAll() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.event(.permissions(try listEvent()))])
        e.script("permissions_reset", [.event(.permissionsResetDone(PermissionsResetDoneEvent(dryRun: true, app: "Acme Foo", appKey: "k1",
            items: [ResetItemBody(key: "kTCCServiceCamera", service: "Camera", state: "done")])))])
        let m = model(e)
        await m.refresh()
        await m.beginReset(bundleID: "com.nobody")
        #expect(m.reset == nil && !e.requests.contains { if case .permissionsReset = $0 { true } else { false } })
        await m.beginReset(bundleID: "com.acme.foo")
        m.cancelReset()
        uninstallClock.advance(5)
        await m.confirmReset()
        #expect(e.requests.filter { if case .permissionsReset = $0 { true } else { false } }.count == 1, "only the dry run was sent")
    }

    @Test func theModelsExistOnlyWithTheirCapabilities() async throws {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "applications", title: "Applications")], capabilities: ["memory"]))
        let a = AppModel(client: e)
        await a.start()
        #expect(a.permissions == nil && a.modules.first?.permissions == nil && a.modules.first?.supportsQuitToUninstall == false)
        let e2 = ScriptedEngine()
        e2.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                             modules: [HelloModule(id: "applications", title: "Applications")],
                                             capabilities: [quitToUninstallCapability, permissionsCapability]))
        let b = AppModel(client: e2)
        await b.start()
        #expect(b.permissions != nil && b.modules.first?.permissions === b.permissions && b.modules.first?.supportsQuitToUninstall == true)
    }

    @Test func noWordOfTheEngineReachesTheScreenAsACode() {
        for r in ["no-access", "not-found", "link", "untested-version", "wrong-columns", "too-many-rows", "too-slow", "changed", "odd-new-code"] {
            let t = PermissionsText.reason(r)
            #expect(t.hasSuffix(".") && !t.contains("-") || r == "odd-new-code", "\(r): \(t)")
            #expect(!t.contains(r) || r == "changed", "\(r) shown as a code")
        }
        for s in ["tcc-person", "tcc-system", "location", "notifications", "startup", "system-extensions", "vpn", "profiles"] {
            #expect(!PermissionsText.source(s).contains("-"), Comment(rawValue: s))
        }
        for r in ["not-in-snapshot", "stale", "root", "changed", "reset-failed", "reset-left", "protected", "unverified", "brand-new"] {
            #expect(!PermissionsText.resetReason(r, detail: "").contains(r) || r == "changed" || r == "protected" || r == "root" || r == "stale")
        }
    }

    // MARK: Two copies and refused resets

    private func twoCopies() throws -> PermissionsEvent {
        let rows = [PermRowBody(id: "x1", service: "kTCCServiceCamera", plain: "Camera", appKey: "a1", app: "Twin", appID: "com.twin.app"),
                    PermRowBody(id: "x2", service: "kTCCServiceMicrophone", plain: "Microphone", appKey: "a2", app: "Twin", appID: "com.twin.app"),
                    PermRowBody(id: "x3", service: "kTCCServiceScreenCapture", plain: "Screen recording", appKey: "a2", app: "Twin", appID: "com.twin.app")]
        return PermissionsEvent(requestID: "x", snapshot: "snapT",
                                apps: [PermAppBody(appKey: "a1", name: "Twin", id: "com.twin.app", path: "/Applications/Twin.app"),
                                       PermAppBody(appKey: "a2", name: "Twin", id: "com.twin.app", path: "/Volumes/Spare/Twin.app")],
                                rows: rows, byService: [PermGroupBody(group: "Camera", rows: ["x1"]), PermGroupBody(group: "Microphone", rows: ["x2"]),
                                                        PermGroupBody(group: "Screen recording", rows: ["x3"])])
    }

    @Test func twoCopiesOfOneAppEachGetTheirOwnPermissionsAndResetTheirOwn() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.event(.permissions(try twoCopies()))])
        e.script("permissions_reset", [.event(.permissionsResetDone(PermissionsResetDoneEvent(dryRun: true, app: "Twin", appKey: "a2",
            items: [ResetItemBody(key: "kTCCServiceMicrophone", service: "Microphone", state: "done"),
                    ResetItemBody(key: "kTCCServiceScreenCapture", service: "ScreenCapture", state: "done")])))])
        let m = model(e)
        await m.refresh()
        #expect(m.rows(forBundleID: "com.twin.app", path: "/Applications/Twin.app").map(\.id) == ["x1"])
        #expect(m.rows(forBundleID: "com.twin.app", path: "/Volumes/Spare/Twin.app").map(\.id) == ["x2", "x3"])
        #expect(m.rows(forBundleID: "com.twin.app").isEmpty, "with no folder to go by, no copy is chosen")
        #expect(m.resettable(bundleID: "com.twin.app", path: "/Volumes/Spare/Twin.app").map(\.service) == ["kTCCServiceMicrophone", "kTCCServiceScreenCapture"])
        await m.beginReset(bundleID: "com.twin.app", path: "/Volumes/Spare/Twin.app")
        let asks = e.requests.compactMap { r -> (String, String, [String])? in if case .permissionsReset(let s, let a, let sv, _) = r { (s, a, sv) } else { nil } }
        #expect(asks.count == 1 && asks[0].1 == "a2" && asks[0].2 == ["kTCCServiceMicrophone", "kTCCServiceScreenCapture"], "the second copy sent \(asks)")
        m.cancelReset()
        await m.beginReset(bundleID: "com.twin.app")
        #expect(m.reset == nil && e.requests.filter { if case .permissionsReset = $0 { true } else { false } }.count == 1, "an ambiguous app sends nothing")
    }

    @Test func aRefusedOrStaleRealResetIsFailedNeverReset() async throws {
        for (reason, words) in [("stale", "The list is out of date. Refresh it."), ("root", "Preen is running as an administrator, and does not reset permissions that way."),
                                ("not-in-snapshot", "This app does not hold it in this list any more. Refresh the list.")] {
            let e = ScriptedEngine()
            e.script("permissions", [.event(.permissions(try listEvent()))])
            e.scriptEach("permissions_reset", [
                [.event(.permissionsResetDone(PermissionsResetDoneEvent(dryRun: true, app: "Acme Foo", appKey: "k1",
                    items: [ResetItemBody(key: "kTCCServiceCamera", service: "Camera", state: "done")])))],
                [.event(.permissionsResetDone(PermissionsResetDoneEvent(state: "refused", reason: reason, app: "Acme Foo", appKey: "k1", items: [])))],
            ])
            let m = model(e)
            await m.refresh()
            await m.beginReset(bundleID: "com.acme.foo")
            uninstallClock.advance(1)
            await m.confirmReset()
            guard case .failed(let name, let text)? = m.reset else { Issue.record("\(reason): not failed: \(String(describing: m.reset))"); continue }
            #expect(name == "Acme Foo" && text == words, "\(reason): \(text)")
        }
    }

    @Test func aResetIsOnlyCalledResetWhenEveryPermissionIsGoneFromTheList() async throws {
        func run(_ verified: String) async throws -> ResetResult {
            let e = ScriptedEngine()
            e.script("permissions", [.event(.permissions(try listEvent()))])
            e.scriptEach("permissions_reset", [
                [.event(.permissionsResetDone(PermissionsResetDoneEvent(dryRun: true, app: "Acme Foo", appKey: "k1",
                    items: [ResetItemBody(key: "kTCCServiceCamera", service: "Camera", state: "done")])))],
                [.event(.permissionsResetDone(PermissionsResetDoneEvent(app: "Acme Foo", appKey: "k1",
                    items: [ResetItemBody(key: "kTCCServiceCamera", service: "Camera", state: "done", ran: true, verified: verified)])))],
            ])
            let m = model(e)
            await m.refresh()
            await m.beginReset(bundleID: "com.acme.foo")
            uninstallClock.advance(1)
            await m.confirmReset()
            guard case .done(let r)? = m.reset else { throw NoList() }
            return r
        }
        let gone = try await run("gone"), unknown = try await run("unknown"), still = try await run("still-there"), none = try await run("")
        #expect(gone.title == "Permissions of Acme Foo reset" && gone.allGone)
        #expect(unknown.title == "Result for Acme Foo" && !unknown.allGone)
        #expect(still.title == "Result for Acme Foo" && none.title == "Result for Acme Foo")
        #expect(unknown.lines == ["Camera: macOS took the reset; Preen could not check it."], "\(unknown.lines)")
        #expect(still.lines == ["Camera: macOS took the request, but it is still listed."] && still.stillThere.count == 1)
    }

    @Test func theRealRequestSendsTheSnapshotOfTheDryRunEvenIfTheListWasReadAgain() async throws {
        let e = ScriptedEngine()
        e.script("permissions", [.event(.permissions(try listEvent()))])
        e.scriptEach("permissions_reset", [
            [.event(.permissionsResetDone(PermissionsResetDoneEvent(dryRun: true, app: "Acme Foo", appKey: "k1",
                items: [ResetItemBody(key: "kTCCServiceCamera", service: "Camera", state: "done")])))],
            [.event(.permissionsResetDone(PermissionsResetDoneEvent(app: "Acme Foo", appKey: "k1",
                items: [ResetItemBody(key: "kTCCServiceCamera", service: "Camera", state: "done", ran: true, verified: "gone")])))],
        ])
        let m = model(e)
        await m.refresh()
        await m.beginReset(bundleID: "com.acme.foo")
        // The list is read again while the confirmation is open: it has a new snapshot.
        var newer = try listEvent(); newer.snapshot = "snap-newer"
        e.script("permissions", [.event(.permissions(newer))])
        await m.refresh()
        #expect(m.snapshot?.snapshot == "snap-newer")
        uninstallClock.advance(1)
        await m.confirmReset()
        let snaps = e.requests.compactMap { r -> String? in if case .permissionsReset(let s, _, _, _) = r { s } else { nil } }
        #expect(snaps == ["snap1", "snap1"], "the yes is for the list the dry run was made against: \(snaps)")
    }

    @Test func anUndescribedServiceIsNeverShownAsItsRawKeyAndNamesAreMadeSafe() throws {
        let raw = PermRowBody(id: "z", service: "kTCCServiceFoo", plain: "kTCCServiceFoo (not described)", remove: "none")
        #expect(PermissionsText.name(raw) == "A permission macOS does not describe")
        #expect(PermissionsText.shown("Camera") == "Camera")
        let sneaky = PermRowBody(id: "y", service: "s", plain: "Cam\u{202E}era")
        #expect(PermissionsText.name(sneaky) == "Cam?era")
        #expect(UninstallText.resetLine(["kTCCServiceFoo (not described)", "Camera"]) == "Reset: A permission macOS does not describe, Camera")
        #expect(UninstallText.lines(SettingsDoneEvent(appKey: "k", name: "n", resets: [ResetReportBody(key: "k", plain: "kTCCServiceFoo (not described)", state: "gone")]))
                    .allSatisfy { !$0.text.contains("kTCC") })
    }
}
