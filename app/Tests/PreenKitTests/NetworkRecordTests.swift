import Foundation
import Testing
@testable import PreenKit

private let t0 = Date(timeIntervalSince1970: 1_764_600_000)

private func live(_ record: String, recording: Bool = true) -> Step {
    .event(.netLive(NetLiveEvent(requestID: "x", epoch: "e1", since: t0, recording: recording, record: record)))
}

/// The setting "Record network history" in the Network model.
@MainActor
@Suite(.timeLimit(.minutes(2))) struct NetworkRecordTests {
    private func shown(helper: Bool, check: OwnerCheckResult) async -> (ScriptedEngine, NetworkModel, FakeOwnerCheck) {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: [], helper: helper)))])
        e.script("net_live", [live("on")])
        e.script("net_history_record", [live("off")])
        let m = NetworkModel(client: e, now: { clock.date }, ticker: clock, history: true, random: { 0.5 })
        let owner = FakeOwnerCheck(check)
        m.ownerCheck = owner
        await m.refresh()
        await m.refreshLive()
        return (e, m, owner)
    }

    @Test func refusedProofSendsNothingAndTheSwitchStays() async {
        let (e, m, owner) = await shown(helper: true, check: .refused)
        await m.setRecord(false)
        #expect(owner.reasons == [OwnerText.recordOff])
        #expect(!e.requests.contains(.netHistoryRecord(on: false)))
        #expect(m.recordState == "on" && m.recordLine == OwnerText.notApproved && !m.recordBusy)
    }

    @Test func approvedProofTurnsItOff() async {
        let (e, m, owner) = await shown(helper: true, check: .approved)
        await m.setRecord(false)
        #expect(owner.asked == 1 && e.requests.last == .netHistoryRecord(on: false))
        #expect(m.recordState == "off" && m.recordLine == nil)
        #expect(m.recordingLine?.hasPrefix("Recording is off.") == true)
    }

    @Test func withoutHelperNoProofIsAsked() async {
        let (e, m, owner) = await shown(helper: false, check: .refused)
        await m.setRecord(false)
        #expect(owner.asked == 0 && e.requests.last == .netHistoryRecord(on: false) && m.recordState == "off")
    }

    @Test(arguments: [EngineError.badEvent("net_history"), .engine(code: "internal", message: "")])
    func anAnswerWithoutASentenceSaysThatTheEngineGaveNone(_ error: EngineError) async {
        let (e, m, _) = await shown(helper: false, check: .approved)
        e.script("net_history_record", [.fail(error)])
        await m.setRecord(false)
        #expect(m.recordLine == "Preen got no answer from the engine.")
        e.script("net_history_clear", [.fail(error)])
        m.askClear()
        await m.confirmClear()
        #expect(m.clearLine == "Preen got no answer from the engine.")
        #expect(![m.recordLine, m.clearLine].contains { $0?.localizedCaseInsensitiveContains("firewall") == true })
    }

    @Test func clearHistoryAsksForProofFirst() async {
        let (e, m, owner) = await shown(helper: true, check: .refused)
        m.askClear()
        await m.confirmClear()
        #expect(owner.reasons == [OwnerText.clearHistory])
        #expect(!e.requests.contains(.netHistoryClear))
        #expect(m.clearLine == OwnerText.notApproved && !m.clearing)
        let (yes, ok, asked) = await shown(helper: true, check: .approved)
        ok.askClear()
        await ok.confirmClear()
        #expect(asked.asked == 1 && yes.requests.contains(.netHistoryClear))
    }

    @Test func clearHistoryWithoutHelperAsksNoProof() async {
        let (e, m, owner) = await shown(helper: false, check: .refused)
        m.askClear()
        await m.confirmClear()
        #expect(owner.asked == 0 && e.requests.contains(.netHistoryClear))
    }

    @Test func aStateThatIsNotKnownAsksForProof() async {
        // Never read, and read without success after a good answer without a helper.
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_history_record", [live("off")])
        let fresh = NetworkModel(client: e, now: { clock.date }, ticker: clock, history: true, random: { 0.5 })
        let owner = FakeOwnerCheck(.refused)
        fresh.ownerCheck = owner
        await fresh.setRecord(false)
        #expect(owner.asked == 1 && !e.requests.contains(.netHistoryRecord(on: false)))
        let (other, m, check) = await shown(helper: false, check: .refused)
        other.script("net_snapshot", [.event(.error(ErrorEvent(requestID: "x", code: "net-failed", message: "No.")))])
        await m.refresh()
        await m.setRecord(false)
        #expect(check.asked == 1 && !other.requests.contains(.netHistoryRecord(on: false)))
    }

    @Test func anOlderHelperLeavesTheSwitchAndSaysSo() async {
        let (e, m, _) = await shown(helper: true, check: .approved)
        e.script("net_history_record", [.event(.error(ErrorEvent(requestID: "x", code: "net-failed",
                                                                 message: "Update the helper of Preen to change this.")))])
        await m.setRecord(false)
        #expect(m.recordState == "on" && m.recordLine == "Update the helper of Preen to change this.")
    }

    @Test func words() {
        #expect(NetworkText.recordSwitch == "Record network history")
        #expect(NetworkText.recordNote("on", since: nil).hasPrefix("Preen keeps a list of the requests of your apps on this Mac."))
        #expect(NetworkText.date(Date(timeIntervalSince1970: 1_798_027_200)).hasSuffix(" December 2026"), "a date in words")
        let off = NetworkText.recordNote("off", since: nil)
        #expect(off.hasPrefix("Nothing new is recorded. The live map still works."))
        #expect(off.contains("Firewall Log"))
        #expect(NetworkText.recordNote("off", since: t0).contains("since \(NetworkText.date(t0))."))
        #expect(NetworkText.recordNote("unknown", since: nil) == "Preen cannot read this setting. Turn the switch to set it again.")
    }

    @Test func decodesTheSettingAndItsRequest() throws {
        let json = #"{"request_id":"1","epoch":"e","record":"off","record_off_since":1764600000,"recording":true}"#
        let ev = try JSONDecoder().decode(NetLiveEvent.self, from: Data(json.utf8))
        #expect(ev.record == "off" && ev.recordOffSince == t0)
        #expect(try JSONDecoder().decode(NetLiveEvent.self, from: Data(#"{"request_id":"1"}"#.utf8)).record == "")
    }
}
