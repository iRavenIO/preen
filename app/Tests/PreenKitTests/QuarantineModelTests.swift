import Foundation
import Testing
@testable import PreenKit

// The Quarantine list. The engine is a script: nothing is read, moved or restored.

@MainActor private var quarKeep: [AnyObject] = []

private let idA = "aaaaaaaaaaaaaaaa"
private let idB = "bbbbbbbbbbbbbbbb"
private let idR = "cccccccccccccccc"

private func entry(_ id: String, path: String = "/Users/t/x/one", family: String = "Adload", root: Bool = false)
    -> ProtectQuarantineEntry {
    ProtectQuarantineEntry(id: id, time: "2026-12-03T10:20:30Z", family: family, path: path, size: 100, root: root)
}

private func list(_ entries: [ProtectQuarantineEntry]) -> [Step] {
    [.event(.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: entries)))]
}

private func restore(_ id: String, dry: Bool, done: Bool? = nil, reason: String? = nil, line: String = "",
                     left: [String] = [], restored: [String] = ["r"]) -> [Step] {
    [.event(.protectRestoreDone(ProtectRestoreDoneEvent(requestID: "x", record: id, dryRun: dry, done: done ?? !dry, reason: reason,
                                                       line: line, restored: restored, left: left)))]
}

@MainActor
private func make(_ e: ScriptedEngine, caps: [String] = ["protect", "protect-root"], ready: Bool = true,
                  owner: FakeOwnerCheck = FakeOwnerCheck(.approved)) async -> QuarantineModel {
    e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                        modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
    let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
    await app.start()
    let m = QuarantineModel(app: app, client: e)
    m.helperReady = ready
    m.ownerCheck = owner
    quarKeep.append(app); quarKeep.append(m)
    return m
}

private func restoreRequests(_ e: ScriptedEngine) -> [EngineRequest] {
    e.requests.filter { if case .protectRestore = $0 { true } else { false } }
}

private func listRequests(_ e: ScriptedEngine) -> [EngineRequest] {
    e.requests.filter { if case .protectQuarantine = $0 { true } else { false } }
}

private func text(_ r: EngineRequest) throws -> String { String(decoding: try r.encoded(id: "7"), as: UTF8.self) }

@MainActor @Suite(.timeLimit(.minutes(2))) struct QuarantineModelTests {
    @Test func listsThePersonsEntriesThenTheHelpers() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA), entry(idB)]))
        e.script("protect_root_quarantine", list([entry(idR, path: "/Library/y/two")]))
        let m = await make(e)
        await m.load()
        #expect(m.entries.map(\.id) == [idA, idB, idR])
        #expect(m.entries.map(\.root) == [false, false, true])
        #expect(m.failure == nil && m.rootNotice == nil && !m.isLoading)
    }

    @Test func withoutTheHelperOnlyThePersonsListIsAsked() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        let notReady = await make(e, ready: false)
        await notReady.load()
        #expect(listRequests(e) == [.protectQuarantine(root: false)])
        let e2 = ScriptedEngine()
        e2.script("protect_quarantine", list([entry(idA)]))
        let noCap = await make(e2, caps: ["protect"])
        await noCap.load()
        #expect(listRequests(e2) == [.protectQuarantine(root: false)])
        #expect(noCap.entries.map(\.id) == [idA])
    }

    @Test func dryRunOpensTheQuestion() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        e.script("protect_restore", restore(idA, dry: true))
        let m = await make(e)
        await m.load()
        await m.begin(m.entries[0])
        #expect(restoreRequests(e) == [.protectRestore(record: idA, dryRun: true, root: false)])
        #expect(m.question?.title == "Put one back?")
        #expect(m.question?.body == "It goes back to /Users/t/x. Preen held it back as Adload. Once it is back, it may run again.")
        #expect(m.question?.canPutBack == true && m.working == nil)
        // A dry run that says no gives a question without a yes.
        m.cancel()
        e.script("protect_restore", restore(idA, dry: true, reason: "gone", line: "The folder is gone."))
        await m.begin(m.entries[0])
        #expect(m.question?.whyNot == "The folder is gone." && m.question?.canPutBack == false)
        #expect(m.question?.title == "one cannot be put back")
        #expect(m.question?.body == "It stays in quarantine. It came from /Users/t/x. Preen held it back as Adload.")
        await m.confirm()
        #expect(restoreRequests(e).count == 2)
    }

    private func dryQuestion(_ r: [Step]) async -> QuarantineModel.Question? {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        e.script("protect_restore", r)
        let m = await make(e)
        await m.load()
        await m.begin(m.entries[0])
        return m.question
    }

    @Test func aDryRunWithTheEnginesRealShapeOffersPutBack() async {
        let q = await dryQuestion(restore(idA, dry: true, done: false, left: [], restored: ["/Users/t/x"]))
        #expect(q?.canPutBack == true && q?.whyNot == nil)
    }

    @Test func aDryRunWithPartsLeftDoesNotOfferPutBack() async {
        let q = await dryQuestion(restore(idA, dry: true, done: false, left: ["p"]))
        #expect(q?.canPutBack == false && q?.whyNot != nil)
    }

    @Test func aDryRunWithNothingRestoredDoesNotOfferPutBack() async {
        let q = await dryQuestion(restore(idA, dry: true, done: false, left: [], restored: []))
        #expect(q?.canPutBack == false && q?.whyNot != nil)
    }

    @Test func aDryRunWithAReasonDoesNotOfferPutBack() async {
        let q = await dryQuestion(restore(idA, dry: true, done: false, reason: "exists"))
        #expect(q?.canPutBack == false && q?.whyNot != nil)
    }

    @Test func confirmPutsTheEntryBackAndReloads() async {
        let e = ScriptedEngine()
        e.scriptEach("protect_quarantine", [list([entry(idA)]), list([])])
        e.scriptEach("protect_restore", [restore(idA, dry: true), restore(idA, dry: false)])
        let m = await make(e)
        await m.load()
        await m.begin(m.entries[0])
        await m.confirm()
        #expect(restoreRequests(e) == [.protectRestore(record: idA, dryRun: true, root: false),
                                       .protectRestore(record: idA, dryRun: false, root: false)])
        #expect(m.outcomes[idA] == "one is back where it was.")
        #expect(m.entries.isEmpty && m.question == nil && m.working == nil)
    }

    @Test func partRestoreSaysHowManyPartsStayed() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        e.scriptEach("protect_restore", [restore(idA, dry: true), restore(idA, dry: false, left: ["p", "q"])])
        let m = await make(e)
        await m.load()
        await m.begin(m.entries[0])
        await m.confirm()
        #expect(m.outcomes[idA] == "one is back in part: 2 parts stayed in quarantine.")
    }

    @Test func rootFlagComesFromTheListNotTheReply() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA, root: true)]))
        e.script("protect_root_quarantine", list([entry(idR, root: false)]))
        let m = await make(e)
        await m.load()
        #expect(m.entries.first { $0.id == idA }?.root == false)
        #expect(m.entries.first { $0.id == idR }?.root == true)
    }

    @Test func aDuplicateIdIsKeptOnce() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA, path: "/first"), entry(idA, path: "/second"), entry(idB)]))
        let m = await make(e, ready: false)
        await m.load()
        #expect(m.entries.map(\.id) == [idA, idB])
        #expect(m.entries[0].path == "/first")
    }

    @Test func aFailedRootListKeepsThePersonsEntries() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        e.script("protect_root_quarantine", [.event(.error(ErrorEvent(requestID: "x", code: "root-failed", message: "no")))])
        let m = await make(e)
        await m.load()
        #expect(m.entries.map(\.id) == [idA])
        #expect(m.rootNotice == QuarantineText.rootUnread && m.failure == nil)
    }

    @Test func aFailedPersonsListSaysSoAndStillReadsTheHelpers() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", [.event(.error(ErrorEvent(requestID: "x", code: "bad-request", message: "bad\u{202E}")))])
        e.script("protect_root_quarantine", list([entry(idR)]))
        let m = await make(e)
        await m.load()
        #expect(m.failure == "The quarantine could not be read: bad?")
        #expect(m.entries.map(\.id) == [idR])
    }

    @Test func aReplyForAnotherRecordIsNotTrusted() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        e.script("protect_restore", restore(idB, dry: true))
        let m = await make(e)
        await m.load()
        await m.begin(m.entries[0])
        #expect(m.question?.whyNot == "It cannot be put back.")
        await m.confirm()
        #expect(restoreRequests(e).count == 1)
        // The real restore: a good dry run, then a reply that names another record.
        m.cancel()
        e.scriptEach("protect_restore", [restore(idA, dry: true), restore(idB, dry: false)])
        await m.begin(m.entries[0])
        #expect(m.question?.canPutBack == true)
        await m.confirm()
        #expect(m.outcomes[idA] == QuarantineText.unconfirmed)
    }

    @Test func aDryRunReplyToARealRestoreIsNotTrusted() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        e.scriptEach("protect_restore", [restore(idA, dry: true), restore(idA, dry: true)])
        let m = await make(e)
        await m.load()
        await m.begin(m.entries[0])
        await m.confirm()
        #expect(m.outcomes[idA] == QuarantineText.unconfirmed)
        // And a real reply to the dry run does not open a yes.
        let e2 = ScriptedEngine()
        e2.script("protect_quarantine", list([entry(idA)]))
        e2.script("protect_restore", restore(idA, dry: false))
        let m2 = await make(e2)
        await m2.load()
        await m2.begin(m2.entries[0])
        #expect(m2.question?.canPutBack == false)
    }

    @Test func confirmWithoutAQuestionSendsNothing() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        let m = await make(e)
        await m.load()
        await m.confirm()
        // An entry the list does not hold gets no dry run either.
        await m.begin(entry("dddddddddddddddd"))
        #expect(restoreRequests(e).isEmpty && m.question == nil)
    }

    @Test func aRefusedOwnerCheckSendsNoRestore() async {
        let e = ScriptedEngine()
        e.script("protect_root_quarantine", list([entry(idR, path: "/Library/y/two")]))
        e.script("protect_quarantine", list([]))
        e.script("protect_root_restore", restore(idR, dry: true))
        let owner = FakeOwnerCheck(.refused)
        let m = await make(e, owner: owner)
        await m.load()
        await m.begin(m.entries[0])
        #expect(m.question?.canPutBack == true)
        await m.confirm()
        #expect(owner.reasons == [OwnerText.restoreItem])
        #expect(m.notice == OwnerText.notApproved && m.question != nil && m.working == nil)
        #expect(restoreRequests(e) == [.protectRestore(record: idR, dryRun: true, root: true)])
        // After the person's yes at the check, the real restore goes out.
        owner.result = .approved
        e.script("protect_root_restore", restore(idR, dry: false))
        await m.confirm()
        #expect(restoreRequests(e).last == .protectRestore(record: idR, dryRun: false, root: true))
    }

    @Test func busyErrorGivesTheBusyLine() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        e.script("protect_restore", [.event(.error(ErrorEvent(requestID: "x", code: "busy", message: "busy")))])
        let m = await make(e)
        await m.load()
        await m.begin(m.entries[0])
        #expect(m.question?.whyNot == QuarantineText.busy)
    }

    @Test func withoutTheProtectCapabilityNothingIsSent() async {
        let e = ScriptedEngine()
        e.script("protect_quarantine", list([entry(idA)]))
        let m = await make(e, caps: ["cleanup"])
        await m.load()
        await m.confirm()
        #expect(listRequests(e).isEmpty && restoreRequests(e).isEmpty && m.entries.isEmpty)
    }

    @Test func decodesBothListTypesAndBothRestoreTypes() throws {
        let l = #"{"type":"protect_quarantine","request_id":"1","entries":[{"id":"aaaaaaaaaaaaaaaa","size":5,"root":false},{"id":"b"}]}"#
        let r = #"{"type":"protect_root_quarantine","request_id":"2","entries":[{"id":"c","path":"/p","family":"F","root":true}]}"#
        let a = try EngineEvent.decode(line: Data(l.utf8))
        let b = try EngineEvent.decode(line: Data(r.utf8))
        #expect(a == .protectQuarantine(ProtectQuarantineEvent(requestID: "1", entries: [
            ProtectQuarantineEntry(id: "aaaaaaaaaaaaaaaa", size: 5), ProtectQuarantineEntry(id: "b")])))
        #expect(b == .protectQuarantine(ProtectQuarantineEvent(requestID: "2", entries: [
            ProtectQuarantineEntry(id: "c", family: "F", path: "/p", root: true)])))
        let none = try EngineEvent.decode(line: Data(#"{"type":"protect_quarantine","request_id":"3"}"#.utf8))
        #expect(none == .protectQuarantine(ProtectQuarantineEvent(requestID: "3")))
        for t in ["protect_restore_done", "protect_root_restore_done"] {
            let s = #"{"type":"\#(t)","request_id":"4","record":"r","dry_run":true,"done":false,"reason":"gone","line":"L","restored":["a"],"left":["b"]}"#
            let ev = try EngineEvent.decode(line: Data(s.utf8))
            #expect(ev == .protectRestoreDone(ProtectRestoreDoneEvent(requestID: "4", record: "r", dryRun: true, done: false,
                                                                       reason: "gone", line: "L", restored: ["a"], left: ["b"])))
            #expect(ev.isTerminal)
        }
    }

    @Test func requestsEncodeTypeRecordAndDryRun() throws {
        #expect(try text(.protectQuarantine(root: false)) == #"{"request_id":"7","type":"protect_quarantine"}"#)
        #expect(try text(.protectQuarantine(root: true)) == #"{"request_id":"7","type":"protect_root_quarantine"}"#)
        #expect(try text(.protectRestore(record: idA, dryRun: true, root: false))
            == #"{"dry_run":true,"record":"aaaaaaaaaaaaaaaa","request_id":"7","type":"protect_restore"}"#)
        #expect(try text(.protectRestore(record: idA, dryRun: false, root: true))
            == #"{"dry_run":false,"record":"aaaaaaaaaaaaaaaa","request_id":"7","type":"protect_root_restore"}"#)
    }
}
