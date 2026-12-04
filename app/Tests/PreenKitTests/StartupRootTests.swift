import Foundation
import Testing
@testable import PreenKit

// The Startup screen's rows of the whole Mac, which the helper reads: the new fields of the engine's recorded
// streams (core/serve/testdata/rootrelay/st-*), what the model offers, the confirmations and the results. The engine
// is a script: nothing is read, switched or moved.

private enum StartupGoldenError: Error { case none(String) }

private func startupRoot(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        if FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/rootrelay").path) { return dir }
        dir.deleteLastPathComponent()
    }
    return nil
}

private func stGolden(_ name: String) throws -> [EngineEvent] {
    let root = try #require(startupRoot(), "repo root not found")
    let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/rootrelay/\(name).out.jsonl"), encoding: .utf8)
    return try text.split(separator: "\n").filter { !$0.isEmpty }.map { try EngineEvent.decode(line: Data($0.utf8)) }
}

private func stList(_ name: String) throws -> StartupEvent {
    for ev in try stGolden(name) { if case .startup(let s) = ev { return s } }
    throw StartupGoldenError.none(name)
}

private func stDones(_ name: String) throws -> [StartupDoneEvent] {
    try stGolden(name).compactMap { if case .startupDone(let d) = $0 { d } else { nil } }
}


private func rtRow(_ id: String, kind: String = "daemon", scope: String = "system", label: String, actions: [String] = ["disable"],
                   enabled: String = "on", broken: Bool = false, goneApp: String = "", programState: String = "present",
                   locks: [String] = [], noAction: String = "", change: String = "administrator") -> StartupRowBody {
    StartupRowBody(id: id, kind: kind, scope: scope, label: label, plist: "/Library/LaunchDaemons/\(label).plist", app: goneApp.isEmpty ? "com.example.app" : "",
                   appName: goneApp.isEmpty ? "Example" : "", goneApp: goneApp, program: "/Library/PrivilegedHelperTools/\(label)",
                   programState: programState, enabled: enabled, loaded: enabled == "on" ? "yes" : "no", broken: broken,
                   brokenWhy: broken ? "its program is missing" : "", change: change, whyNot: locks.first ?? "", locks: locks,
                   by: "administrator", signature: "developer-id", signedBy: "Example Ltd", actions: actions, noAction: noAction,
                   grants: [StartupGrant(from: "program", name: "Full Disk Access"), StartupGrant(from: "app", name: "Accessibility")],
                   grantsState: "ok")
}

private let rtDaemon = rtRow("rt1", label: "com.example.app.helper")
private let rtGone = rtRow("rt3", label: "com.gone.app.helper", actions: ["disable", "remove"], broken: true, goneApp: "com.gone.app", programState: "missing")
private let rtAgent = rtRow("rt2", kind: "agent", scope: "all-users", label: "com.example.agent", actions: ["disable", "remove"], change: "you")
private let rtOwn = StartupRowBody(id: "r1", kind: "agent", scope: "user", label: "com.me.agent", plist: "/Users/p/Library/LaunchAgents/com.me.agent.plist")

private func rtList(_ rows: [StartupRowBody], snapshot: String = "RS1", reason: String = "") -> StartupEvent {
    StartupEvent(requestID: "x", snapshot: snapshot, taken: "2026-11-17T10:00:00Z", rows: rows, notes: StartupNotes(rootReason: reason))
}

@MainActor
private func rtModel(_ e: ScriptedEngine, rows: [StartupRowBody], root: Bool = true, clock: MemoryClock = MemoryClock()) async -> StartupModel {
    e.script("startup", [.event(.startup(rtList(rows)))])
    let m = StartupModel(client: e, now: { clock.date })
    m.ownerCheck = FakeOwnerCheck(.approved)
    m.rootEnabled = root
    await m.screenAppeared()
    return m
}

private func rtDone(_ action: String, state: String = "done", reason: String = "", detail: String = "", label: String = "com.gone.app.helper",
                    moved: [String] = [], records: [String] = [], restore: RestoreFacts? = nil, refresh: Bool = true) -> Step {
    .event(.startupDone(StartupDoneEvent(requestID: "x", action: action, state: state, reason: reason, detail: detail, label: label,
                                         kind: "daemon", scope: "system", by: "administrator", running: "no", moved: moved, records: records,
                                         restore: restore, stopped: true, refresh: refresh)))
}

struct StartupRootDecodeTests {
    @Test func theRecordedRowsCarryTheNewFields() throws {
        let s = try stList("st-rows")
        let d = try #require(s.rows.first { $0.id == "rt1" })
        #expect(d.by == "administrator" && d.kind == "daemon" && d.signature == "developer-id" && d.signedBy == "Example Ltd")
        #expect(d.actions == ["disable"] && d.grantsState == "ok" && d.grants.count == 2 && d.grants[0].from == "program")
        let g = try #require(s.rows.first { $0.id == "rt3" })
        #expect(g.broken && g.goneApp == "com.gone.app" && g.signature == "unsigned" && g.actions == ["disable", "remove"])
        let own = try #require(s.rows.first { $0.id == "r1" })
        #expect(own.by == "" && own.actions.isEmpty)
        #expect(s.notes.lines.contains { $0.contains("The administrator's rows are not complete.") })
    }

    @Test func theLocksAndTheNoActionWordOfTheRecordedRowsAreRead() throws {
        let s = try stList("st-locks")
        let apple = try #require(s.rows.first { $0.id == "rt1" })
        #expect(apple.locks == ["apple"] && apple.whyNot == "apple" && apple.actions.isEmpty)
        let named = try #require(s.rows.first { $0.id == "rt3" })
        #expect(named.noAction == "name" && named.actions.isEmpty)
    }

    @Test func whenTheHelperFailedTheNoteHasItsReason() throws {
        let s = try stList("st-helper-fails")
        #expect(s.notes.rootReason == "busy" && s.rows.allSatisfy { $0.by.isEmpty })
    }

    @Test func theResultsOfTheRecordedChangesAreRead() throws {
        let dones = try stDones("st-disable")
        #expect(dones.count == 3)
        #expect(dones[0].dryRun && dones[0].by == "administrator" && dones[0].would.count == 2)
        #expect(!dones[1].dryRun && dones[1].state == "done" && dones[1].refresh)
        #expect(dones[2].state == "refused" && dones[2].reason == "changed" && dones[2].refresh)
        let bad = try stDones("st-bad-reply")
        #expect(bad[0].state == "failed" && bad[0].reason == "bad-reply" && bad[0].refresh)
        #expect(try stDones("st-app-known").map(\.reason) == ["app-known", "app-known"])
        #expect(try stDones("st-failures")[0].reason == "no-answer")
    }

    @Test func everyRecordedStartupStreamDecodes() throws {
        let root = try #require(startupRoot())
        let names = try FileManager.default.contentsOfDirectory(atPath: root.appendingPathComponent("core/serve/testdata/rootrelay").path)
            .filter { $0.hasPrefix("st-") && $0.hasSuffix(".out.jsonl") }.sorted()
        #expect(names.count >= 10)
        for n in names {
            for ev in try stGolden(String(n.dropLast(".out.jsonl".count))) {
                if case .unknown(let t, _) = ev, t != "root_call" { Issue.record("\(n): unknown type \(t)") }
            }
        }
    }

    @Test func anOlderEngineWithNoneOfTheNewFieldsStillDecodes() throws {
        let line = #"{"notes":{"lines":[]},"request_id":"2","rows":[{"broken":false,"change":"administrator","enabled":"on","id":"r5","kind":"daemon","label":"com.x.y","loaded":"yes","program_state":"present","running":"no","scope":"system","state":"ok"}],"snapshot":"s","taken":"t","type":"startup"}"#
        guard case .startup(let s) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("no list"); return }
        let r = s.rows[0]
        #expect(r.by == "" && r.signature == "" && r.actions.isEmpty && r.grants.isEmpty && s.notes.rootReason == "")
        #expect(!StartupText.isRoot(r))
    }
}

@MainActor
struct StartupRootRowTests {
    @Test func rowsOfTheHelperCountOnlyWhenTheEngineOffersTheCapability() async {
        let on = await rtModel(ScriptedEngine(), rows: [rtOwn, rtDaemon])
        #expect(on.snapshot?.rows.map(\.id) == ["r1", "rt1"])
        let off = await rtModel(ScriptedEngine(), rows: [rtOwn, rtDaemon], root: false)
        #expect(off.snapshot?.rows.map(\.id) == ["r1"])
    }

    @Test func aRootRowOffersOnlyWhatItsActionsList() {
        #expect(StartupText.control(rtDaemon) == .root(toggle: .disable, remove: false))
        #expect(StartupText.control(rtGone) == .root(toggle: .disable, remove: true))
        #expect(StartupText.control(rtRow("x", label: "a", actions: ["remove"])) == .root(toggle: nil, remove: true))
        #expect(StartupText.control(rtRow("x", label: "a", actions: ["enable"], enabled: "off")) == .root(toggle: .enable, remove: false))
        if case .info(let t) = StartupText.control(rtRow("x", label: "a", actions: [], noAction: "name")) { #expect(!t.isEmpty) } else { Issue.record("no control expected") }
        #expect(StartupText.control(rtRow("x", label: "a", actions: [], locks: ["apple"])) == .locked("apple"))
        #expect(StartupText.control(rtRow("x", label: "a", actions: [], locks: ["managed"])) == .locked("managed"))
    }

    @Test func aMergedAgentWithALockOffersNoSwitch() {
        // The engine lists no action for it; the window adds none of its own.
        let locked = rtRow("rt2", kind: "agent", scope: "all-users", label: "com.example.agent", actions: [], locks: ["apple"], change: "you")
        #expect(StartupText.control(locked) == .locked("apple"))
    }

    @Test func theModelAsksOnlyForWhatTheRowOffers() async {
        let m = await rtModel(ScriptedEngine(), rows: [rtOwn, rtDaemon])
        m.ask(.remove, rtDaemon)
        #expect(m.pending == nil)
        m.ask(.disable, rtDaemon)
        #expect(m.pending?.action == .disable)
    }

    @Test func signedByTheGrantsAndTheChipAreInTheWordsOfTheDesign() {
        #expect(StartupText.signedLine(rtDaemon) == "Signed by Example Ltd")
        #expect(StartupText.signedLine(rtOwn) == nil)
        #expect(StartupText.chips(rtDaemon).first == .administrator)
        #expect(!StartupText.chips(rtOwn).contains(.administrator))
        let line = StartupText.grantsLine(rtDaemon) ?? ""
        #expect(line.contains("Full Disk Access") && line.contains("Accessibility"))
        var unread = rtDaemon; unread.grants = []; unread.grantsState = "unknown"
        #expect(StartupText.grantsLine(unread) != nil)
        var none = rtDaemon; none.grants = []
        #expect(StartupText.grantsLine(none) == nil)
    }

    @Test func aBrokenRowThatOffersNoRemoveSaysWhy() {
        var r = rtGone; r.actions = ["disable"]; r.programState = "present"
        #expect(StartupText.removeNote(r) != nil)
        #expect(StartupText.removeNote(rtGone) == nil)
        #expect(StartupText.removeNote(rtDaemon) == nil)
    }

    @Test func theConfirmationsNameTheProgramAndWhereTheFileGoes() {
        let off = StartupText.confirmLines(rtDaemon, .disable) + StartupText.confirmWarnings(rtDaemon, .disable)
        #expect(off.contains { $0.contains("com.example.app.helper") })
        let rm = StartupText.confirmLines(rtGone, .remove).joined(separator: " ")
        #expect(rm.contains("Trash"))
        #expect(StartupText.confirmTitle(.remove, name: "X") == "Remove X?")
    }
}

@MainActor
struct StartupRootChangeTests {
    @Test func aRemovalGoesOutOnceAndTheListIsReadAgain() async throws {
        let e = ScriptedEngine(); let clock = MemoryClock()
        let m = await rtModel(e, rows: [rtOwn, rtGone], clock: clock)
        e.script("startup_change", [rtDone("remove", detail: "Moved to the Trash.", moved: ["/Library/LaunchDaemons/com.gone.app.helper.plist"],
                                            records: ["m-7"], restore: RestoreFacts(available: true, entries: 1, bytes: 1004, attributes: false))])
        e.script("startup", [.event(.startup(rtList([rtOwn], snapshot: "RS2")))])
        m.ask(.remove, rtGone)
        clock.advance(1)
        await m.confirm()
        let sent = e.requests.filter { if case .startupChange = $0 { true } else { false } }
        #expect(sent == [.startupChange(snapshot: "RS1", row: "rt3", action: .remove, dryRun: false)])
        #expect(e.requests.filter { $0 == .startup }.count == 2)
        #expect(m.snapshot?.id == "RS2")
        let o = try #require(m.outcome)
        #expect(o.state == "done" && o.by == "administrator" && o.records == ["m-7"] && o.moved.count == 1)
        #expect(o.restorable.count == 1 && o.restorable[0].record == "m-7")
    }

    @Test func aRefusalSaysWhyAndOffersNoRestore() async throws {
        let e = ScriptedEngine(); let clock = MemoryClock()
        let m = await rtModel(e, rows: [rtOwn, rtGone], clock: clock)
        e.script("startup_change", [rtDone("remove", state: "refused", reason: "app-known", detail: "Its app is known.", refresh: false)])
        m.ask(.remove, rtGone)
        clock.advance(1)
        await m.confirm()
        let o = try #require(m.outcome)
        #expect(o.state == "refused" && !o.text.isEmpty && o.restorable.isEmpty)
    }

    @Test func aFailureWithARefreshReadsTheListAgain() async throws {
        let e = ScriptedEngine(); let clock = MemoryClock()
        let m = await rtModel(e, rows: [rtOwn, rtDaemon], clock: clock)
        e.script("startup_change", [rtDone("disable", state: "failed", reason: "bad-reply", detail: "The change did not end well.", label: "com.example.app.helper")])
        e.script("startup", [.event(.startup(rtList([rtOwn, rtDaemon], snapshot: "RS2")))])
        m.ask(.disable, rtDaemon)
        clock.advance(1)
        await m.confirm()
        #expect(e.requests.filter { $0 == .startup }.count == 2)
        let o = try #require(m.outcome)
        #expect(o.state == "failed" && !o.text.isEmpty)
    }

    @Test func rowsOfTheHelperAreNotInTheBatchOfBrokenItems() async {
        let m = await rtModel(ScriptedEngine(), rows: [rtOwn, rtGone])
        #expect(m.removableBrokenRows.allSatisfy { !StartupText.isRoot($0) })
    }
}

struct StartupRootTextTests {
    @Test func theManagedLockHasItsSentence() {
        #expect(StartupText.lock("managed").contains("organisation"))
    }

    @Test func everyReasonOfTheEngineHasASentenceAndEveryWordedReasonIsTheEngines() throws {
        let root = try #require(startupRoot())
        let text = try String(contentsOf: root.appendingPathComponent("core/serve/testdata/startup-reasons.txt"), encoding: .utf8)
        let known = Set(text.split(separator: "\n").map(String.init).filter { !$0.isEmpty })
        #expect(known.count >= 40)
        for code in known.sorted() {
            #expect(StartupText.reason(code) != ResultText.unknownReason, "\(code) has no sentence in the window")
        }
        for code in StartupText.lockCodes + StartupText.answerCodes {
            #expect(known.contains(code), "\(code) is worded but is not in startup-reasons.txt")
        }
        for code in StartupText.relayCodes { #expect(StartupText.reason(code) != ResultText.unknownReason, Comment(rawValue: code)) }
    }

    @Test func theHelperNotBeingReadSaysSoInOneQuietLine() {
        let lines = StartupText.notes(StartupNotes(lines: ["The administrator's rows are not complete."], rootReason: "busy"))
        #expect(lines.contains("The administrator's rows are not complete."))
        #expect(lines.contains { $0.contains("helper is busy") })
        #expect(StartupText.notes(StartupNotes()).isEmpty)
        for code in ["no-answer", "no-helper", "bad-reply", "not-admin", "older-than-before", "brand-new"] {
            #expect(!StartupText.rootReasonLine(code).contains(code), "\(code) is shown as a code")
        }
    }
}
