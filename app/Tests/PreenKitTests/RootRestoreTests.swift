import Foundation
import Testing
@testable import PreenKit

// Putting back what the helper moved: the dry run first, the real restore only on the yes. The engine is a script.

private func moved(_ record: String = "m-1", path: String = "/Library/Caches/com.example.r1", attributes: Bool = false) -> ItemOutcome {
    ItemOutcome(itemID: "r1", path: path, state: "trashed", reason: "", bytes: 8192, trashedTo: "/Users/p/.Trash/com.example.r1",
                by: "administrator", record: record, restore: RestoreFacts(available: true, entries: 3, bytes: 8192, attributes: attributes))
}

private func restoreDone(_ record: String = "m-1", dry: Bool, state: String, reason: String = "", restorable: Bool = true,
                         steps: [String] = [], left: Int = 0) -> Step {
    .event(.rootRestoreDone(RootRestoreDoneEvent(record: record, dryRun: dry, state: state, reason: reason, restorable: restorable,
                                                 left: left, steps: steps)))
}

private func restoreFailed(_ message: String) -> Step {
    .event(.error(ErrorEvent(requestID: "x", code: "root-failed", message: message)))
}

private func restoreRequests(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0.type == "root_restore" } }

@MainActor
private func restoreScene(_ answers: [[Step]], ready: Bool = true) -> (RootRestoreModel, ScriptedEngine) {
    let e = ScriptedEngine()
    e.scriptEach("root_restore", answers)
    let m = RootRestoreModel(client: e)
    m.ownerCheck = FakeOwnerCheck(.approved)
    m.helperReady = ready
    return (m, e)
}

@MainActor
struct RootRestoreTests {
    @Test func aDryRunComesFirstAndTheRealRestoreOnlyAfterTheYes() async {
        let (m, e) = restoreScene([
            [restoreDone(dry: true, state: "would", steps: ["Move it out of the Trash", "Give it back to the system"])],
            [restoreDone(dry: false, state: "done")],
        ])
        let o = moved()
        #expect(m.canOffer(o))
        await m.begin(o)
        guard let q = m.question else { Issue.record("no question"); return }
        #expect(q.title == "Put com.example.r1 back in /Library/Caches?")
        #expect(q.steps == ["Move it out of the Trash", "Give it back to the system"] && q.canRestore && q.notes.isEmpty)
        #expect(restoreRequests(e) == [.rootRestore(record: "m-1", dryRun: true)], "only the dry run went before the yes")
        #expect(m.outcome(for: "m-1") == nil)
        await m.confirm()
        #expect(restoreRequests(e) == [.rootRestore(record: "m-1", dryRun: true), .rootRestore(record: "m-1", dryRun: false)])
        #expect(m.outcome(for: "m-1") == .putBack && m.outcome(for: "m-1")?.text == "Put back")
        #expect(m.question == nil && m.working == nil)
        #expect(!m.canOffer(o), "the button is gone after a restore")
    }

    @Test func aCancelSendsNoRealRestore() async {
        let (m, e) = restoreScene([[restoreDone(dry: true, state: "would", steps: ["x"])]])
        await m.begin(moved())
        m.cancel()
        await m.confirm()
        #expect(m.question == nil && restoreRequests(e).count == 1 && m.outcome(for: "m-1") == nil)
        #expect(m.canOffer(moved()), "a cancel leaves the button")
    }

    @Test func whatARestoreDoesNotPutBackIsSaid() async {
        let (m, _) = restoreScene([[restoreDone(dry: true, state: "would", left: 2)]])
        await m.begin(moved(attributes: true))
        #expect(m.question?.notes == ["Its extended attributes are not put back.", "Some of its files stay owned by the system."])
    }

    @Test func aDryRunThatSaysNoIsExplainedAndOffersNoYes() async {
        let (m, e) = restoreScene([[restoreDone(dry: true, state: "refused", reason: "place-taken", restorable: false)]])
        await m.begin(moved())
        guard let q = m.question else { Issue.record("no question"); return }
        #expect(!q.canRestore && q.whyNot == "Something is already in its old place, so it was not put back.")
        await m.confirm()
        #expect(restoreRequests(e).count == 1, "no real restore without a yes to ask")
        #expect(m.outcome(for: "m-1") == nil)
    }

    @Test func aBusyHelperSaysSoAtTheDryRunAndAtTheRestore() async {
        let (m, e) = restoreScene([[restoreFailed("the helper is not available (busy)")]])
        await m.begin(moved())
        #expect(m.question?.whyNot == "Preen's helper is busy. Try again in a moment." && m.question?.canRestore == false)
        m.cancel()
        #expect(m.canOffer(moved()), "the person can try again")
        let (m2, _) = restoreScene([
            [restoreDone(dry: true, state: "would", steps: ["x"])],
            [restoreFailed("the helper is not available (busy)")],
        ])
        await m2.begin(moved())
        await m2.confirm()
        #expect(m2.outcome(for: "m-1") == .failed("Preen's helper is busy. Try again in a moment."))
        _ = e
    }

    @Test func anUnclearAnswerSaysLookInTheLog() async {
        let (m, _) = restoreScene([
            [restoreDone(dry: true, state: "would", steps: ["x"])],
            [restoreFailed("the helper did not answer (no-answer)")],
        ])
        await m.begin(moved())
        await m.confirm()
        #expect(m.outcome(for: "m-1") == .failed("Preen could not confirm this. Look in the log."))
        // A stream that ends with no answer is unclear too, and so is an answer for another record.
        let (m2, _) = restoreScene([[]])
        await m2.begin(moved())
        #expect(m2.question?.whyNot == SystemText.restoreUnclear)
        let (m3, _) = restoreScene([[restoreDone("m-9", dry: true, state: "would")]])
        await m3.begin(moved())
        #expect(m3.question?.whyNot == SystemText.restoreUnclear)
    }

    @Test func aRestoreThatTheHelperFailedIsWordedFromItsReason() async {
        let (m, _) = restoreScene([
            [restoreDone(dry: true, state: "would", steps: ["x"])],
            [restoreDone(dry: false, state: "failed", reason: "no-space")],
        ])
        await m.begin(moved())
        await m.confirm()
        #expect(m.outcome(for: "m-1") == .failed("There is not enough free space to put it back."))
    }

    @Test func whenTheHelperIsNotReadyThereIsNoButtonAndNoRequest() async {
        let (m, e) = restoreScene([[restoreDone(dry: true, state: "would", steps: ["x"])]], ready: false)
        #expect(!m.canOffer(moved()))
        await m.begin(moved())
        #expect(m.question == nil && restoreRequests(e).isEmpty)
        // A question that is open when the helper goes is closed, and no yes can reach it.
        m.helperReady = true
        await m.begin(moved())
        #expect(m.question != nil)
        m.helperReady = false
        #expect(m.question == nil)
        await m.confirm()
        #expect(restoreRequests(e).count == 1)
    }

    @Test func aRestoreInFlightHoldsTheOtherButtons() async {
        let (m, e) = restoreScene([[.hold]])
        let t = Task { await m.begin(moved()) }
        await waitUntil("the dry run is asked") { m.working == "m-1" }
        #expect(!m.isFree, "the other Restore buttons are disabled")
        // `working` is set before the request leaves the main actor, so the count waits for it.
        await waitUntil("the request is recorded") { restoreRequests(e).count == 1 }
        let other = moved("m-2", path: "/Library/Logs/x")
        await m.begin(other)
        #expect(restoreRequests(e).count == 1, "a second restore does not start while one goes")
        e.push(.rootRestoreDone(RootRestoreDoneEvent(record: "m-1", dryRun: true, state: "would", steps: ["x"])))
        e.finishHeld()
        await finish(t)
        #expect(m.question?.record == "m-1" && !m.isFree)
        m.cancel()
        #expect(m.isFree)
    }

    @Test func onlyAMovedSystemItemWithARecordAndTheHelpersWordGetsTheButton() {
        let (m, _) = restoreScene([])
        #expect(m.canOffer(moved()))
        var own = moved(); own.by = ""
        #expect(!m.canOffer(own))
        var dry = moved(); dry.record = ""
        #expect(!m.canOffer(dry), "a dry run leaves no record")
        var gone = moved(); gone.restore = RestoreFacts(available: false)
        #expect(!m.canOffer(gone))
        var failed = moved(); failed.state = "failed"
        #expect(!m.canOffer(failed))
    }

    @Test func theRestoreRequestAndItsAnswerDecode() throws {
        let line = #"{"dry_run":true,"entries":3,"left":0,"record":"m-1","request_id":"t1","restorable":true,"state":"would","steps":["a"],"type":"root_restore_done"}"#
        guard case .rootRestoreDone(let e) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("no event"); return }
        #expect(e.record == "m-1" && e.dryRun && e.restorable && e.steps == ["a"] && e.entries == 3 && EngineEvent.rootRestoreDone(e).isTerminal)
        let req = try JSONSerialization.jsonObject(with: EngineRequest.rootRestore(record: "m-1", dryRun: false).encoded(id: "t2")) as? NSDictionary
        #expect(req == ["type": "root_restore", "request_id": "t2", "record": "m-1", "dry_run": false] as NSDictionary)
    }
}
