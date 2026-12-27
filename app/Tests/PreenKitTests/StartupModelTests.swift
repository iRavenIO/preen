import Foundation
import Testing
@testable import PreenKit

// MARK: Builders

let startupHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                              modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: ["memory", "startup"])

private func suRow(_ id: String, kind: String = "agent", scope: String = "user", label: String, app: String = "",
                   appName: String = "", program: String = "/usr/local/bin/tool", programState: String = "present",
                   enabled: String = "on", running: String = "no", broken: Bool = false, brokenWhy: String = "",
                   change: String = "you", whyNot: String = "") -> StartupRowBody {
    StartupRowBody(id: id, kind: kind, scope: scope, label: label, plist: "/Users/t/Library/LaunchAgents/\(label).plist",
                   app: app, appName: appName, program: program, programState: programState, starts: ["at load"],
                   enabled: enabled, loaded: enabled == "on" ? "yes" : "no", running: running, broken: broken,
                   brokenWhy: brokenWhy, change: change, whyNot: whyNot, locks: whyNot.isEmpty ? [] : [whyNot])
}

/// The rows of every test. The ids and shapes follow the engine's recorded
/// stream (core/serve/testdata/startup/list.out.jsonl) with a few more kinds.
let suApple = suRow("r1", label: "com.apple.thing", running: "yes", whyNot: "apple")
let suAlpha = suRow("r2", label: "com.example.alpha", app: "com.example.alpha.app", appName: "Alpha", running: "yes")
let suBeta = suRow("r3", label: "com.example.beta", enabled: "off")
let suShared = suRow("r4", scope: "all-users", label: "com.example.shared")
let suDaemon = suRow("r5", kind: "daemon", scope: "system", label: "com.example.daemon",
                     program: "/Library/Helper/daemon-bin", change: "administrator")
let suGamma = suRow("r6", kind: "app-service", label: "com.example.gamma.service", app: "com.example.gamma",
                    appName: "Gamma", change: "system-settings")
let suGone = suRow("r7", kind: "login-helper", label: "com.example.gone.helper", program: "", programState: "unknown",
                   enabled: "unknown", broken: true, brokenWhy: "its app is gone", change: "nobody")
let suMissing = suRow("r8", label: "com.example.missing", programState: "missing", broken: true,
                      brokenWhy: "its program is missing")
let suDelta = suRow("r9", kind: "app-service", label: "com.example.delta.service", app: "com.example.delta",
                    appName: "Delta", change: "with-app")
let suRows = [suApple, suAlpha, suBeta, suShared, suDaemon, suGamma, suGone, suMissing, suDelta]

private func suStep(_ snapshot: String = "snap1", rows: [StartupRowBody]? = nil) -> Step {
    .event(.startup(StartupEvent(requestID: "x", snapshot: snapshot, taken: "2026-11-15T10:00:00Z", rows: rows ?? suRows,
                                 notes: StartupNotes(appleJobs: 120, appleJobsKnown: true, staleOverrides: 2,
                                                     staleOverridesKnown: true,
                                                     openAtLogin: "Open at Login entries are kept by macOS where only an administrator can read them, so they are not listed here. Open System Settings, General, Login Items to see and change them."))))
}

private func suDone(_ action: String, state: String = "done", reason: String = "", detail: String = "",
                    label: String = "com.example.alpha", enabled: String = "", trashedTo: String = "") -> Step {
    .event(.startupDone(StartupDoneEvent(requestID: "x", action: action, state: state, reason: reason, detail: detail,
                                         label: label, kind: "agent", scope: "user", program: "/usr/local/bin/tool",
                                         enabled: enabled, trashedTo: trashedTo)))
}

@MainActor
private func suShown(_ e: ScriptedEngine, clock: MemoryClock = MemoryClock(), rows: [StartupRowBody]? = nil) async -> StartupModel {
    e.script("startup", [suStep(rows: rows)])
    let m = StartupModel(client: e, now: { clock.date })
    await m.screenAppeared()
    return m
}

private func changes(_ e: ScriptedEngine) -> [EngineRequest] {
    e.requests.filter { if case .startupChange = $0 { true } else { false } }
}

private func reads(_ e: ScriptedEngine) -> Int { e.requests.filter { $0 == .startup }.count }

// MARK: Requests and the sidebar

@MainActor
@Suite(.timeLimit(.minutes(2))) struct StartupRequestTests {
    @Test func theTwoRequestsEncodeWithTheirFields() throws {
        func text(_ r: EngineRequest) throws -> String { String(decoding: try r.encoded(id: "5"), as: UTF8.self) }
        #expect(try text(.startup) == #"{"request_id":"5","type":"startup"}"#)
        #expect(try text(.startupChange(snapshot: "s1", row: "r2", action: .disable, dryRun: false))
                == #"{"action":"disable","dry_run":false,"request_id":"5","row":"r2","snapshot":"s1","type":"startup_change"}"#)
        #expect(try text(.startupChange(snapshot: "s1", row: "r3", action: .enable, dryRun: true))
                == #"{"action":"enable","dry_run":true,"request_id":"5","row":"r3","snapshot":"s1","type":"startup_change"}"#)
        #expect(try text(.startupChange(snapshot: "s1", row: "r4", action: .remove, dryRun: false)).contains(#""action":"remove""#))
    }

    @Test func aRequestNamesOnlyTheSnapshotAndTheRow() throws {
        let t = String(decoding: try EngineRequest.startupChange(snapshot: "s1", row: "r2", action: .disable, dryRun: false)
            .encoded(id: "5"), as: UTF8.self)
        let o = try #require(try JSONSerialization.jsonObject(with: Data(t.utf8)) as? [String: Any])
        #expect(Set(o.keys) == ["action", "dry_run", "request_id", "row", "snapshot", "type"])
    }

    @Test func theSidebarEntryIsThereOnlyWhenTheEngineOffersStartup() async {
        let without = ScriptedEngine()
        without.helloResult = .success(memoryHello)
        let a = AppModel(client: without)
        await a.start()
        #expect(!a.hasStartup && a.startup == nil)
        a.selectedModuleID = AppModel.startupID
        #expect(!a.startupSelected)

        let with = ScriptedEngine()
        with.helloResult = .success(startupHello)
        let b = AppModel(client: with)
        await b.start()
        #expect(b.hasStartup && b.hasMemory && b.capabilities == ["memory", "startup"])
        b.selectedModuleID = AppModel.startupID
        #expect(b.startupSelected && !b.memorySelected && b.selectedModule == nil)
        // Choosing the screen asks nothing of the engine by itself.
        #expect(!with.requests.contains(.startup))
    }

    @Test func startupAloneWithoutMemoryShowsOnlyStartup() async {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t", capabilities: ["startup"]))
        let a = AppModel(client: e)
        await a.start()
        #expect(a.hasStartup && !a.hasMemory)
    }
}

// MARK: Reading and showing the list

@MainActor
@Suite(.timeLimit(.minutes(2))) struct StartupListTests {
    @Test func theFirstReadFillsTheScreen() async {
        let e = ScriptedEngine()
        let m = await suShown(e)
        #expect(m.snapshot?.id == "snap1" && m.snapshot?.rows.count == 9 && m.total == 9)
        #expect(m.snapshot?.notes.appleJobs == 120)
        #expect(e.requests == [.startup])
        #expect(m.activity == .idle && m.readFailure == nil)
    }

    @Test func theThreeSectionsAreInOrder() async {
        let m = await suShown(ScriptedEngine())
        #expect(m.sections.map(\.section) == [.loginItems, .agents, .daemons])
        #expect(m.sections.map(\.section.title) == ["Login items", "Background items for you", "Background items for all users"])
        #expect(m.sections[0].rows.map(\.id).sorted() == ["r6", "r7", "r9"])
        #expect(m.sections[1].rows.map(\.id).sorted() == ["r1", "r2", "r3", "r4", "r8"])
        #expect(m.sections[2].rows.map(\.id) == ["r5"])
    }

    @Test func sortedByName() async {
        let m = await suShown(ScriptedEngine())
        m.sort = .name
        #expect(m.sections[0].rows.map(\.id) == ["r7", "r9", "r6"])
        #expect(m.sections[1].rows.map(\.id) == ["r2", "r1", "r3", "r8", "r4"])
    }

    @Test func sortedByAppPutsRowsWithAnAppFirst() async {
        let m = await suShown(ScriptedEngine())
        m.sort = .app
        #expect(m.sections[1].rows.map(\.id) == ["r2", "r1", "r3", "r8", "r4"])
        #expect(m.sections[0].rows.map(\.id) == ["r9", "r6", "r7"])
    }

    @Test func theFilters() async {
        let m = await suShown(ScriptedEngine())
        m.filter = .on
        #expect(m.sections.flatMap(\.rows).map(\.id).sorted() == ["r1", "r2", "r4", "r5", "r6", "r8", "r9"])
        m.filter = .off
        #expect(m.sections.flatMap(\.rows).map(\.id) == ["r3"])
        m.filter = .broken
        #expect(m.sections.flatMap(\.rows).map(\.id).sorted() == ["r7", "r8"])
        #expect(m.sections.map(\.section) == [.loginItems, .agents])
        m.filter = .all
        #expect(m.sections.flatMap(\.rows).count == 9)
    }

    @Test func aMissingProgramCountsAsBroken() {
        let r = suRow("r1", label: "x", programState: "missing")
        #expect(StartupModel.passes(r, filter: .broken))
        #expect(!StartupModel.passes(suAlpha, filter: .broken))
    }

    @Test func theSearchLooksAtNameLabelAppAndProgram() async {
        let m = await suShown(ScriptedEngine())
        m.search = "alpha"
        #expect(m.sections.flatMap(\.rows).map(\.id) == ["r2"])
        m.search = "DAEMON-BIN"
        #expect(m.sections.flatMap(\.rows).map(\.id) == ["r5"])
        m.search = "example beta"
        #expect(m.sections.flatMap(\.rows).map(\.id) == ["r3"])
        m.search = "com.example.gamma"
        #expect(m.sections.flatMap(\.rows).map(\.id) == ["r6"])
        m.search = "no such thing"
        #expect(m.sections.isEmpty)
        m.search = "  "
        #expect(m.sections.flatMap(\.rows).count == 9)
    }

    @Test func filterAndSearchWorkTogether() async {
        let m = await suShown(ScriptedEngine())
        m.filter = .on
        m.search = "example"
        #expect(!m.sections.flatMap(\.rows).contains { $0.id == "r3" })
        #expect(m.sections.flatMap(\.rows).contains { $0.id == "r2" })
    }

    @Test func aReadThatFailsKeepsTheLastList() async {
        let e = ScriptedEngine()
        let m = await suShown(e)
        e.script("startup", [engineError("startup-failed", "launchctl would not run")])
        await m.load()
        #expect(m.readFailure?.contains("launchctl would not run") == true)
        #expect(m.snapshot?.id == "snap1")
        e.script("startup", [suStep("snap2")])
        await m.load()
        #expect(m.readFailure == nil && m.snapshot?.id == "snap2")
    }

    @Test func aStreamWithoutAnAnswerIsSaid() async {
        let e = ScriptedEngine()
        e.script("startup", [])
        let m = StartupModel(client: e)
        await m.load()
        #expect(m.readFailure != nil && m.snapshot == nil)
    }

    @Test func anEngineThatCannotBeOpenedIsSaid() async {
        let e = ScriptedEngine()
        e.failOpen("startup", .engine(code: "x", message: "no engine"))
        let m = StartupModel(client: e)
        await m.load()
        #expect(m.readFailure?.contains("no engine") == true)
    }

    @Test func theEngineExitingStopsEveryRequest() async {
        let e = ScriptedEngine()
        let m = await suShown(e)
        m.ask(.disable, suAlpha)
        #expect(m.pending != nil)
        m.engineDidExit(EngineExit(status: 1, bySignal: false, requested: false))
        #expect(m.engineGone != nil && m.pending == nil)
        await m.load()
        #expect(reads(e) == 1)
        m.ask(.disable, suAlpha)
        #expect(m.pending == nil)
    }
}

// MARK: What the row offers

@MainActor
@Suite(.timeLimit(.minutes(2))) struct StartupControlTests {
    @Test func eachRowOffersWhatTheEngineSays() {
        #expect(StartupText.control(suApple) == .locked("apple"))
        #expect(StartupText.control(suAlpha) == .person(toggle: .disable, remove: true))
        #expect(StartupText.control(suBeta) == .person(toggle: .enable, remove: true))
        // An agent for all users can be switched off for yourself only; Remove is an administrator's.
        #expect(StartupText.control(suShared) == .person(toggle: .disable, remove: false))
        #expect(StartupText.control(suDaemon)
                == .administrator(command: EngineCommand.sudo("root disable-daemon com.example.daemon"), action: .disable))
        #expect(StartupText.control(suGamma) == .settings)
        #expect(StartupText.control(suDelta) == .info("Part of Delta. Uninstall Delta to remove it."))
        #expect(StartupText.control(suGone) == .info("It does nothing. You can turn it off in System Settings, Login Items."))
    }

    @Test func aLockWinsOverWhatTheRowSaysItCanDo() {
        // The recorded row is "change: you" with the lock "apple".
        #expect(suApple.change == "you")
        #expect(StartupText.control(suApple) == .locked("apple"))
        let sys = suRow("r1", kind: "app-service", label: "x", change: "system-settings", whyNot: "protected")
        #expect(StartupText.control(sys) == .locked("protected"))
    }

    @Test func aStateThatIsNotKnownOffersNoSwitch() {
        let r = suRow("r1", label: "x", enabled: "unknown")
        #expect(StartupText.control(r) == .locked("state-unknown"))
    }

    @Test func aDaemonThatIsOffOffersTheEnableLine() {
        let r = suRow("r1", kind: "daemon", scope: "system", label: "com.example.d", enabled: "off", change: "administrator")
        #expect(StartupText.control(r) == .administrator(command: EngineCommand.sudo("root enable-daemon com.example.d"), action: .enable))
    }

    @Test func aLabelThatNeedsQuotingGivesNoCommand() {
        for label in ["com.example.a b", "a;rm", "a$(x)", "-x", "", "a\nb", "é", "a'b"] {
            let r = suRow("r1", kind: "daemon", scope: "system", label: label, change: "administrator")
            #expect(StartupText.control(r) == .administrator(command: nil, action: .disable), "\(label.debugDescription)")
        }
        #expect(StartupText.isShellSafe("com.example-1_x.Daemon"))
    }

    @Test func theSwitchAndRemoveAreOnlyAskedWhereTheyAreOffered() async {
        let e = ScriptedEngine()
        let m = await suShown(e)
        // Locked, administrator, settings, with-app and gone rows open nothing.
        for r in [suApple, suDaemon, suGamma, suDelta, suGone] {
            m.ask(.disable, r); #expect(m.pending == nil, "\(r.id)")
            m.ask(.remove, r); #expect(m.pending == nil, "\(r.id)")
        }
        // An all-users agent cannot be removed here.
        m.ask(.remove, suShared)
        #expect(m.pending == nil)
        // The wrong switch direction is not taken.
        m.ask(.enable, suAlpha)
        #expect(m.pending == nil)
        m.ask(.disable, suBeta)
        #expect(m.pending == nil)
        // A row that is not on the list opens nothing.
        m.ask(.disable, suRow("r99", label: "x"))
        #expect(m.pending == nil)
        m.ask(.disable, suAlpha)
        #expect(m.pending == StartupPending(row: suAlpha, action: .disable))
        #expect(e.requests == [.startup])
    }

    @Test func chipsFollowTheRow() {
        #expect(StartupText.chips(suAlpha) == [.running])
        #expect(StartupText.chips(suBeta) == [.off])
        #expect(StartupText.chips(suMissing) == [.broken, .missing])
        #expect(StartupText.chips(suGone) == [.unknown, .broken])
        #expect(StartupText.chips(suShared).isEmpty)
        // One label; what it does not say stands as text, unless the reason of the row says it.
        #expect(StartupText.stateChip(suMissing) == .broken && StartupText.otherStates(suMissing) == nil)
        #expect(StartupText.stateChip(suGone) == .broken && StartupText.otherStates(suGone) == "Status unknown")
        #expect(StartupText.stateChip(suAlpha) == .running && StartupText.otherStates(suAlpha) == nil && StartupText.stateChip(suShared) == nil)
    }

    @Test func namesProgramsAndNotesAreShownAsTheEngineSendsThem() {
        #expect(StartupText.name(suAlpha) == "Alpha" && StartupText.name(suBeta) == "com.example.beta")
        #expect(StartupText.program(suAlpha) == "/usr/local/bin/tool")
        #expect(StartupText.program(suGone) == "no program")
        var script = suAlpha; script.script = "/Users/t/run.sh"
        #expect(StartupText.program(script) == "/usr/local/bin/tool /Users/t/run.sh")
        var hidden = suAlpha; hidden.programHidden = true; hidden.program = ""
        #expect(StartupText.program(hidden) == "program not shown")
        var odd = suAlpha; odd.label = "a\nb"; odd.appName = ""
        #expect(StartupText.name(odd) == "a b")
        let notes = StartupText.notes(StartupNotes(appleJobs: 3, appleJobsKnown: true, staleOverrides: 1, staleOverridesKnown: true,
                                                    openAtLogin: "Open at Login: see System Settings.",
                                                    indexIncomplete: ["a"], loginRecordsUnread: 2, lines: ["x"]))
        #expect(notes.count == 5 && notes[0] == "3 parts of macOS and 1 old setting that does nothing are not shown." && notes[1] == "Open at Login: see System Settings." && notes.last == "x")
        #expect(StartupText.notes(StartupNotes()).isEmpty)
    }
}

// MARK: The confirmation

@MainActor
@Suite(.timeLimit(.minutes(2))) struct StartupConfirmationTests {
    @Test func theConfirmationNamesTheItemTheAppAndTheProgram() {
        let lines = StartupText.confirmLines(suAlpha, .disable)
        #expect(lines == ["It stops /usr/local/bin/tool.", "Part of Alpha."])
        #expect(StartupText.confirmLines(suBeta, .enable) == ["It starts /usr/local/bin/tool."])
        #expect(StartupText.confirmLines(suBeta, .remove) == ["It stops /usr/local/bin/tool. Its file goes to the Trash, so you can put it back."])
        #expect(StartupText.confirmTitle(.disable, name: "Alpha") == "Switch off Alpha?")
        #expect(StartupText.confirmTitle(.enable, name: "Alpha") == "Switch on Alpha?")
        #expect(StartupText.confirmTitle(.remove, name: "Alpha") == "Remove Alpha?")
    }

    @Test func anItemOfAnAppSaysSomeAppsNeedTheirItems() {
        let w = StartupText.confirmWarnings(suAlpha, .disable)
        #expect(w.contains { $0.contains("Some apps need their items to work") })
        #expect(w.contains("It is running now and will be stopped."))
        // A plain agent has no app, and enabling has no such warning.
        #expect(!StartupText.confirmWarnings(suBeta, .remove).contains { $0.contains("Some apps need") })
        #expect(!StartupText.confirmWarnings(suAlpha, .enable).contains { $0.contains("Some apps need") })
    }

    @Test func anAgentForAllUsersSaysOnlyForYou() {
        #expect(StartupText.confirmWarnings(suShared, .disable).contains { $0.contains("only for you") })
        #expect(!StartupText.confirmWarnings(suAlpha, .disable).contains { $0.contains("only for you") })
        #expect(StartupText.confirmWarnings(suShared, .enable).contains { $0.contains("only for you") })
    }

    @Test func aRemovalSaysTheFileGoesToTheTrash() {
        #expect(StartupText.confirmLines(suBeta, .remove).contains { $0.contains("Trash") })
    }

    @Test func theConfirmationIsNotArmedAtOnce() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        m.ask(.disable, suAlpha)
        #expect(!m.canConfirm)
        await m.confirm()
        #expect(changes(e).isEmpty && m.pending != nil)
        clock.advance(ModuleModel.armAfter)
        #expect(m.canConfirm)
    }

    @Test func cancellingSendsNothing() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        m.ask(.disable, suAlpha)
        clock.advance(1)
        m.cancelPending()
        #expect(m.pending == nil && !m.canConfirm)
        await m.confirm()
        #expect(changes(e).isEmpty && e.requests == [.startup])
    }

    @Test func leavingTheScreenKeepsTheConfirmation() async {
        let m = await suShown(ScriptedEngine())
        m.ask(.disable, suAlpha)
        m.screenLeft()
        #expect(m.pending != nil && !m.visible)
    }

    @Test func aListReadWaitsWhileAConfirmationIsOpen() async {
        let e = ScriptedEngine()
        let m = await suShown(e)
        m.ask(.disable, suAlpha)
        e.script("startup", [suStep("snap2")])
        await m.load()
        #expect(reads(e) == 1 && m.snapshot?.id == "snap1")
    }
}

// MARK: The change

@MainActor
@Suite(.timeLimit(.minutes(2))) struct StartupChangeTests {
    @Test func aConfirmedSwitchOffNamesTheSnapshotAndTheRowAndReadsTheListAgain() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("disable", detail: "Switched off, and stopped now.", enabled: "off")])
        var off = suAlpha; off.enabled = "off"; off.running = "no"
        e.script("startup", [suStep("snap2", rows: suRows.map { $0.id == "r2" ? off : $0 })])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(changes(e) == [.startupChange(snapshot: "snap1", row: "r2", action: .disable, dryRun: false)])
        #expect(e.requests.last == .startup && reads(e) == 2)
        #expect(m.snapshot?.id == "snap2" && m.snapshot?.rows.first { $0.id == "r2" }?.enabled == "off")
        #expect(m.outcome?.state == "done" && m.outcome?.text == "Alpha is switched off.")
        #expect(m.outcome?.detail == "Switched off, and stopped now.")
        #expect(m.pending == nil && m.activity == .idle && m.notice == nil)
        #expect(StartupText.control(m.snapshot!.rows[1]) == .person(toggle: .enable, remove: true))
    }

    @Test func noRequestEverCarriesALabelOrAPath() async throws {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("disable")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        for r in e.requests {
            let t = String(decoding: try r.encoded(id: "1"), as: UTF8.self)
            #expect(!t.contains("com.example") && !t.contains("/Users") && !t.contains("/usr/local"), "\(t)")
        }
    }

    @Test func aRealChangeIsNeverSentAsADryRunOrTheOtherWayRound() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("enable", label: "com.example.beta")])
        m.ask(.enable, suBeta)
        clock.advance(1)
        await m.confirm()
        guard case .startupChange(_, _, _, let dry)? = changes(e).first else { Issue.record("no change sent"); return }
        #expect(!dry)
    }

    @Test func aRemovalKeepsTheTrashPlace() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("remove", detail: "the plist is in your Trash", label: "com.example.beta",
                                           trashedTo: "/Users/t/.Trash/com.example.beta.plist")])
        e.script("startup", [suStep("snap2", rows: suRows.filter { $0.id != "r3" })])
        m.ask(.remove, suBeta)
        clock.advance(1)
        await m.confirm()
        #expect(changes(e) == [.startupChange(snapshot: "snap1", row: "r3", action: .remove, dryRun: false)])
        #expect(m.outcome?.text == "com.example.beta was moved to your Trash.")
        #expect(m.outcome?.trashedTo == "/Users/t/.Trash/com.example.beta.plist")
        #expect(m.snapshot?.rows.count == 8)
    }

    @Test func aRefusalBecauseTheItemChangedTakesAFreshListAndSaysSo() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("disable", state: "refused", reason: "changed",
                                           detail: "this item was already acted on in this list: look again")])
        e.script("startup", [suStep("snap2")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.notice == StartupText.outOfDateRead)
        #expect(m.outcome == nil)
        #expect(m.snapshot?.id == "snap2" && reads(e) == 2)
    }

    @Test func anUnknownSnapshotTakesAFreshListAndSaysSo() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [engineError("unknown-snapshot", "engine: no such startup list, look again")])
        e.script("startup", [suStep("snap2")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.notice == StartupText.outOfDateRead && m.outcome == nil)
        #expect(m.snapshot?.id == "snap2")
    }

    @Test func anUnknownRowTakesAFreshListAndSaysSo() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [engineError("unknown-row", "the snapshot has no such row")])
        e.script("startup", [suStep("snap2")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.notice == StartupText.outOfDateRead && m.snapshot?.id == "snap2")
    }

    @Test func aRefusalForALockIsAnOutcomeInWords() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("disable", state: "refused", reason: "protected", detail: "locked: protected")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome?.state == "refused")
        #expect(m.outcome?.text.contains("security tool") == true)
        #expect(m.notice == nil)
    }

    @Test func aFailureIsAnOutcomeAndTheListIsReadAgain() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("disable", state: "failed", reason: "stop-failed", detail: "bootout failed")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome?.state == "failed" && m.outcome?.text.contains("not fully") == false)
        #expect(m.outcome?.text.contains("could not be stopped") == true)
        #expect(reads(e) == 2)
    }

    @Test func anErrorOfTheEngineIsSaidAndNothingIsClaimedDone() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [engineError("startup-change-failed", "launchctl did not run")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome == nil)
        #expect(m.notice == StartupText.changeFailed(code: "startup-change-failed", message: "launchctl did not run"))
    }

    @Test func aRequestThatCannotBeSentIsSaid() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.failOpen("startup_change", .engine(code: "x", message: "pipe closed"))
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.notice?.contains("pipe closed") == true && m.outcome == nil)
    }

    @Test func aStreamThatEndsWithoutAnAnswerIsNotTakenAsDone() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome == nil && m.notice == StartupText.noAnswer)
    }

    @Test func nothingElseStartsWhileAChangeWaits() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.gateStartupChange()
        e.script("startup_change", [suDone("disable")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        let task = Task { await m.confirm() }
        await waitUntil("the change waits") { m.activity == .changing(name: "Alpha", action: .disable) }
        #expect(m.busy && !m.canAsk)
        m.ask(.disable, suBeta)
        #expect(m.pending == nil)
        await m.load()
        #expect(reads(e) == 1)
        e.releaseStartupChange()
        await task.value
        #expect(m.activity == .idle && changes(e).count == 1)
    }

    @Test func aSecondConfirmationDoesNotSendTwice() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("disable")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        await m.confirm()
        #expect(changes(e).count == 1)
    }

    @Test func dismissingClearsTheMessages() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        e.script("startup_change", [suDone("disable")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        m.dismissMessages()
        #expect(m.outcome == nil && m.notice == nil)
    }
}

// MARK: Review points

private let suSeveral: StartupRowBody = {
    var r = suRow("r20", label: "com.example.shared.helper")
    r.match = "declared-several"; r.apps = ["Alpha", "Beta"]
    return r
}()

@MainActor
@Suite(.timeLimit(.minutes(2))) struct StartupEdgeTests {
    @Test func aRowDeclaredForSeveralAppsShowsAllOfThem() {
        #expect(StartupText.appLine(suSeveral) == "Apps: Alpha, Beta")
        #expect(StartupText.confirmLines(suSeveral, .disable).contains("Part of Alpha, Beta."))
        #expect(StartupText.confirmWarnings(suSeveral, .disable).contains { $0.contains("Some apps need their items to work") })
        #expect(StartupText.appLine(suBeta) == "App: none")
        #expect(StartupText.appLine(suAlpha) == "App: Alpha")
        #expect(StartupModel.matches(suSeveral, words: ["beta"]))
    }

    @Test func aRemovalSaysTheAppMayWriteTheFileAgain() {
        #expect(StartupText.confirmWarnings(suAlpha, .remove).contains { $0.contains("may write the file again") })
        #expect(StartupText.confirmWarnings(suSeveral, .remove).contains { $0.contains("may write the file again") })
        #expect(!StartupText.confirmWarnings(suBeta, .remove).contains { $0.contains("may write the file again") })
        #expect(!StartupText.confirmWarnings(suAlpha, .disable).contains { $0.contains("may write the file again") })
    }

    @Test func anUnknownKindScopeOrChangeOffersNoAction() async {
        let kind = suRow("r21", kind: "future-kind", label: "com.example.k")
        let scope = suRow("r22", scope: "planet", label: "com.example.s")
        let change = suRow("r23", label: "com.example.c", change: "somebody")
        let daemonYou = suRow("r24", kind: "daemon", scope: "system", label: "com.example.dy")
        let settingsAgent = suRow("r25", label: "com.example.sa", change: "system-settings")
        let adminAgent = suRow("r26", label: "com.example.aa", change: "administrator")
        let systemAgent = suRow("r27", scope: "system", label: "com.example.sy")
        let rows = [kind, scope, change, daemonYou, settingsAgent, adminAgent, systemAgent]
        for r in rows { #expect(StartupText.control(r) == .info(StartupText.unknownItem), "\(r.id)") }
        // An unknown kind is not filed under the login items.
        #expect(StartupText.section(of: kind) == .other && StartupText.Section.other.title == "Other")
        #expect(StartupText.section(of: suGamma) == .loginItems)
        let e = ScriptedEngine()
        let m = await suShown(e, rows: suRows + rows)
        #expect(m.sections.last?.section == .other && m.sections.last?.rows.map(\.id) == ["r21"])
        for r in rows { m.ask(.disable, r); #expect(m.pending == nil, "\(r.id)") }
    }

    @Test func aLockStillWinsForAnUnknownKind() {
        let r = suRow("r21", kind: "future-kind", label: "x", whyNot: "apple")
        #expect(StartupText.control(r) == .locked("apple"))
    }

    @Test func aRowWithTheSameIdButAnotherStateOpensNothing() async {
        let m = await suShown(ScriptedEngine())
        var changed = suAlpha; changed.enabled = "off"
        m.ask(.enable, changed)
        #expect(m.pending == nil)
        var other = suAlpha; other.program = "/somewhere/else"
        m.ask(.disable, other)
        #expect(m.pending == nil)
        m.ask(.disable, suAlpha)
        #expect(m.pending != nil)
    }

    @Test func aRowThatIsNotWholeShowsTheEnginesDetail() {
        var r = suAlpha; r.state = "unreadable"; r.detail = "the plist could not be parsed"
        #expect(StartupText.stateNote(r) == "the plist could not be parsed")
        r.detail = ""
        #expect(StartupText.stateNote(r) == "State of its file: unreadable.")
        #expect(StartupText.stateNote(suAlpha).isEmpty)
    }

    @Test func failuresAreWordedByTheirReason() {
        func text(_ action: String, _ reason: String) -> String {
            StartupText.outcome(StartupDoneEvent(requestID: "x", action: action, state: "failed", reason: reason), name: "Alpha")
        }
        for (a, r) in [("disable", "disable-failed"), ("enable", "enable-failed"), ("disable", "stop-failed"),
                       ("remove", "stop-failed"), ("enable", "load-failed"), ("remove", "trash-failed"),
                       ("disable", "unverified"), ("remove", "changed-during-trash"), ("remove", "log-failed")] {
            #expect(!text(a, r).contains("not fully"), "\(a) \(r)")
        }
        #expect(text("disable", "disable-failed").hasPrefix("Alpha was not switched off."))
        #expect(text("enable", "enable-failed").hasPrefix("Alpha was not switched on."))
        #expect(text("disable", "stop-failed").contains("off from the next login"))
        #expect(text("remove", "trash-failed").contains("where it was"))
        #expect(text("remove", "log-failed").hasPrefix("Alpha was not moved to the Trash."))
    }

    @Test func theOutOfDateMessageDoesNotPromiseARead() async {
        let clock = MemoryClock()
        let e = ScriptedEngine()
        let m = await suShown(e, clock: clock)
        #expect(!StartupText.outOfDate.contains("read again"))
        e.script("startup_change", [engineError("unknown-snapshot", "x")])
        e.script("startup", [engineError("startup-failed", "launchctl would not run")])
        m.ask(.disable, suAlpha)
        clock.advance(1)
        await m.confirm()
        // The read after it failed, so the message does not say the list was read.
        #expect(m.notice == StartupText.outOfDate && m.readFailure != nil)
    }
}

@MainActor
@Suite struct StartupPreenOwnTests {
    @Test func preenOwnStartupItemIsLocked() {
        let own = suRow("p1", kind: "app-service", scope: "user", label: StartupText.preenBundleID, app: StartupText.preenBundleID,
                        appName: "Whatever", change: "system-settings")
        #expect(StartupText.isPreenOwn(own))
        #expect(StartupText.control(own) == .locked(StartupText.preenLoginLock))
        #expect(StartupText.lock(StartupText.preenLoginLock) == "Preen starts itself at login. Turn this off in Settings.")
    }

    @Test func preenOwnStartupItemIsNeverInAPlan() {
        var own = suRow("p1", kind: "login-helper", scope: "user", label: StartupText.preenBundleID, broken: true,
                        brokenWhy: "missing", change: "you")
        own.app = ""
        #expect(!StartupModel.isBatchRemovable(own))
        let broken = OverviewBrokenRow(row: "p1", label: StartupText.preenBundleID, kind: "app-service")
        let row = OverviewStartupRow(broken: broken, ticked: true)
        #expect(row.ownItem && !row.removable)
    }

    @Test func otherStartupItemsAreNotLocked() {
        let other = suRow("o1", label: "com.example.alpha", app: "com.example.alpha.app", appName: "Preen")
        #expect(!StartupText.isPreenOwn(other))
        let nameOnly = suRow("o2", kind: "app-service", label: "com.example.preen-like", appName: "Preen")
        #expect(!StartupText.isPreenOwn(nameOnly))
        // The helper daemon has its own label and kind.
        let helper = suRow("o3", kind: "daemon", scope: "system", label: "dev.koushamad.preen.helper")
        #expect(!StartupText.isPreenOwn(helper))
        #expect(StartupText.control(other) != .locked(StartupText.preenLoginLock))
    }
}
