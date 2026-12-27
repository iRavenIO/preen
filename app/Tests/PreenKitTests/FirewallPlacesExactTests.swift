import CoreGraphics
import Foundation
import Testing
@testable import PreenKit

/// The red layer is what the engine sends in `geo_blocked`; the window decides nothing itself.
@Suite @MainActor
struct FirewallPlacesExactTests {
    private let berlin = FwGeoBlocked(kind: "city", value: "DE/Berlin", name: "Berlin", country: "DE", lon: 13.4, lat: 52.5)
    private let iran = FwGeoBlocked(kind: "country", code: "IR", name: "Iran")

    private func model(_ state: FwState) async -> FirewallModel {
        let e = ScriptedEngine()
        e.script("fw_list", [.event(.fwState(state))])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved), lists: true, places: true)
        await m.load()
        return m
    }

    private func allow(_ country: String) -> FwRule {
        FwRule(id: "a\(country)", action: "allow", kind: "country", value: country, direction: "both")
    }

    @Test func theRedLayerIsExactlyWhatTheEngineSends() async {
        let sent = [berlin, iran]
        let m = await model(FwState(requestID: "x", enabled: true, active: true, geoBlocked: sent))
        #expect(m.geoBlocked == sent)
    }

    @Test func aCountryAllowDoesNotHideABlockedCity() async {
        let m = await model(FwState(requestID: "x", enabled: true, active: true, rules: [allow("DE")],
                                    geoBlocked: [berlin]))
        #expect(m.geoBlocked == [berlin], "pf lets the longest entry win; the engine decides, not the window")
    }

    @Test func theMapSaysWhenMorePlacesAreBlockedThanItDraws() async throws {
        let line = #"{"type":"fw_state","request_id":"s","enabled":true,"geo_blocked":[{"kind":"country","code":"IR","name":"Iran"}],"geo_blocked_more":true,"geo_blocked_total":523}"#
        guard case .fwState(let s) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("not fw_state"); return }
        #expect(s.geoBlockedMore && s.geoBlockedTotal == 523)
        let m = await model(s)
        #expect(m.geoBlockedMoreLine == "The map shows 1 of 523 blocked places.")
    }

    @Test func noLineWhenTheListIsWhole() async throws {
        let line = #"{"type":"fw_state","request_id":"s","enabled":true,"geo_blocked":[{"kind":"country","code":"IR","name":"Iran"}]}"#
        guard case .fwState(let s) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("not fw_state"); return }
        #expect(!s.geoBlockedMore && s.geoBlockedTotal == 0, "missing fields read as false and 0")
        #expect(await model(s).geoBlockedMoreLine == nil)
    }
}
