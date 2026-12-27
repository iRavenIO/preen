import Foundation
import Testing
@testable import PreenKit

// The lines of the maintenance tasks.

struct MaintenanceModelsTests {
    private func decode(_ line: String) throws -> EngineEvent { try EngineEvent.decode(line: Data(line.utf8)) }

    private func state(_ rows: String, spotlight: String = "on") throws -> MaintenanceState {
        let line = #"{"type":"maintenance_state","request_id":"1","note":"","spotlight":"\#(spotlight)","snapshots":["# + rows + "]}"
        guard case .maintenanceState(let s) = try decode(line) else { throw CancellationError() }
        return s
    }
    private func row(_ id: String) -> String { #"{"id":"\#(id)","date":"2026-01-01-000001"}"# }

    @Test func aStateDecodesAndOneThatIsNotOneIsRefused() throws {
        let s = try state(row("a") + "," + row("b"), spotlight: "off")
        #expect(s.spotlight == .off && s.snapshots.map(\.id) == ["a", "b"])
        #expect(throws: (any Error).self) { try state(row("a") + "," + row("a")) }
        #expect(throws: (any Error).self) { try state(row("")) }
        #expect(throws: (any Error).self) { try state("", spotlight: "maybe") }
        #expect(throws: (any Error).self) { try state((0...1000).map { row("i\($0)") }.joined(separator: ",")) }
    }

    @Test func aDoneLineDecodesAndAnUnknownStateOrTaskIsRefused() throws {
        func line(_ task: String, _ state: String) -> String {
            #"{"type":"maintenance_done","request_id":"2","task":"\#(task)","state":"\#(state)","message":"m"}"#
        }
        guard case .maintenanceDone(let d) = try decode(line("launch-services", "unknown")) else { Issue.record("no answer"); return }
        #expect(d.task == .launchServices && d.state == .unknown)
        #expect(throws: (any Error).self) { try decode(line("dns", "gone")) }
        #expect(throws: (any Error).self) { try decode(line("shell", "done")) }
    }

    @Test func aDeletionDecodesAndAnUnknownStateOrTooManyRowsIsRefused() throws {
        func line(_ state: String, count: Int = 1) -> String {
            let rows = (0..<count).map { #"{"id":"\#($0)","date":"d","state":"\#(state)","message":""}"# }.joined(separator: ",")
            return #"{"type":"snapshots_delete_done","request_id":"3","results":["# + rows + "]}"
        }
        guard case .snapshotsDeleteDone(let d) = try decode(line("not_listed")) else { Issue.record("no answer"); return }
        #expect(d.results.first?.state == .notListed)
        #expect(throws: (any Error).self) { try decode(line("done")) }
        #expect(throws: (any Error).self) { try decode(line("gone", count: 51)) }
    }

    @Test func theRequestsSendATaskOrIdsAndNothingElse() throws {
        func object(_ r: EngineRequest) throws -> [String: Any] {
            try #require(JSONSerialization.jsonObject(with: r.encoded(id: "7")) as? [String: Any])
        }
        #expect(try object(.maintenanceState).count == 2)
        let run = try object(.maintenanceRun(task: .spotlight))
        #expect(run["type"] as? String == "maintenance_run" && run["task"] as? String == "spotlight" && run.count == 3)
        let delete = try object(.snapshotsDelete(ids: ["s1", "s2"]))
        #expect(delete["type"] as? String == "snapshots_delete" && delete["items"] as? [String] == ["s1", "s2"] && delete.count == 3)
    }

    @Test func theRelayWaitsLongEnoughForMaintenance() {
        let t = RootRelayTimeouts()
        // The engine's limits are 2 minutes for a task and 2 minutes a snapshot besides.
        #expect(t.silence(for: "maintenance_run") > .seconds(120))
        #expect(t.silence(for: "snapshots_delete") > .seconds(MaintenanceLimits.pick * 120 + 120))
        #expect(RootRelay.longOps.isSuperset(of: ["maintenance_run", "snapshots_delete", "wifi_forget"]))
    }
}
