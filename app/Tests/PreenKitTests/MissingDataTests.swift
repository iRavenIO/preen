import Foundation
import Testing
@testable import PreenKit

@Suite struct MissingDataTests {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try JSONDecoder().decode(type, from: Data(json.utf8))
    }

    @Test func aDamagedFileIsNotCalledWaiting() {
        let reason = FirewallText.damagedData
        #expect(FirewallText.waiting(reason, signedIn: false) == "The data file is damaged. Sign in to get it anew.")
        #expect(FirewallText.waiting(reason, signedIn: true) == "The data file is damaged. It comes anew with the next look.")
    }

    @Test func anOlderEngineMeansKnown() throws {
        #expect(try decode(NetSnapshotEvent.self, #"{"request_id":"x","rows":[]}"#).geoData)
        #expect(try decode(NetMapEvent.self, #"{"request_id":"x","available":true}"#).geoData)
        #expect(try decode(NetShapesPage.self, #"{"request_id":"x"}"#).available)
        #expect(try decode(GeoPlacesPage.self, #"{"request_id":"x"}"#).countriesAvailable)
        let list = try decode(FwList.self, #"{"id":"blocklist-phishing","on":true}"#)
        #expect(list.available && FirewallLists.waits(list) == nil)
    }

    @Test func aWaitingListSaysSoAndIsNotCounted() {
        var waiting = FwList(id: "blocklist-phishing", on: true, available: false, category: "security")
        waiting.reason = FirewallText.waitingData
        let there = FwList(id: "blocklist-malware", on: true, category: "security")
        #expect(FirewallLists.detail(waiting) == "No data yet. When you are signed in, Preen looks for it every day.")
        #expect(FirewallLists.categoryCount(FwListGroup(category: "security", heading: "", lists: [there, waiting]))
            == FirewallText.ofOn(1, 1))
    }

    @Test func aWaitingCountryRuleIsNotCounted() {
        let waiting = FwRule(id: "c", kind: "country", value: "IR", enforced: false, reason: FirewallText.waitingData)
        let working = FwRule(id: "d", kind: "domain", value: "a.example")
        #expect(FirewallLists.waits(waiting))
        #expect(!FirewallLists.waits(working))
        #expect(FirewallText.reason(waiting) == "No data yet. When you are signed in, Preen looks for it every day.")
        let group = FwListGroup(category: "custom", heading: "", lists: [], rules: [waiting, working])
        #expect(FirewallLists.customCount(group) == FirewallText.ofOn(1, 1))
    }

    @Test func aSignedInPersonIsNeverToldToSignIn() {
        let rule = FwRule(id: "c", kind: "country", value: "IR", reason: FirewallText.waitingData)
        #expect(FirewallText.reason(rule, signedIn: true) == "No data yet. Preen looks for it every day.")
        #expect(FirewallText.listsWait(signedIn: true) == "Some lists and rules wait for data. Preen looks for it every day.")
        for words in [NetworkText.countriesUnknown(signedIn: true), NetworkText.mapMissing(signedIn: true),
                      FirewallText.ruleWaits(signedIn: true)] {
            #expect(words.hasSuffix("It comes with the next look for newer data."))
            #expect(!words.contains("Sign in"))
        }
    }

    @Test func aCategoryWhereEverythingWaitsSaysSo() {
        var waiting = FwList(id: "blocklist-phishing", on: true, available: false, category: "security")
        waiting.reason = FirewallText.waitingData
        let group = FwListGroup(category: "security", heading: "", lists: [waiting])
        #expect(FirewallLists.categoryCount(group) == "Waiting for data.")
        #expect(FirewallLists.state(group) == .on)
        let own = FwListGroup(category: "custom", heading: "", lists: [],
                              rules: [FwRule(id: "c", kind: "country", value: "IR", reason: FirewallText.waitingData)])
        #expect(FirewallLists.customCount(own) == "Waiting for data.")
    }

    @MainActor @Test func theWindowNamesCountriesWithoutTheTable() {
        let found = GeoSearchModel.countries(matching: "germ")
        #expect(found.map(\.value) == ["DE"])
        #expect(found.first?.kind == "country")
    }

    @MainActor @Test func theMapIsAskedAgainWhileItLacksDataAndAfterNewData() async {
        let e = ScriptedEngine()
        let lacking = NetMapEvent(requestID: "m", available: false, countries: [], land: [])
        e.script("net_map", [.event(.netMap(lacking))])
        let clock = MapClock()
        let model = NetworkModel(client: e, now: { clock.time })
        func asked() -> Int { e.requests.filter { $0.type == "net_map" }.count }
        await model.loadMap()
        await model.loadMap()
        #expect(asked() == 1)
        clock.time += 60
        await model.loadMap()
        #expect(asked() == 2)
        clock.time += 60
        e.script("net_map", [.event(.netMap(NetMapEvent(requestID: "m", available: true, countries: [], land: [])))])
        await model.loadMap()
        await model.loadMap()
        #expect(asked() == 3)
        await model.dataInstalled("malware")
        #expect(asked() == 3)
        await model.dataInstalled("geomap")
        #expect(asked() == 4)
    }

    @MainActor @Test func theLiveAnswerDecidesWhileHistoryIsShown() async {
        let e = ScriptedEngine()
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "s", rows: [], geoData: true,
                                                                        notes: [])))])
        var live = NetLiveEvent()
        live.geoData = false
        e.script("net_live", [.event(.netLive(live))])
        let model = NetworkModel(client: e, history: true)
        for _ in 0..<2 {
            await model.refresh()
            #expect(model.geoData)
            await model.refreshLive()
            #expect(!model.countriesKnown)
        }
        await model.refresh()
        #expect(!model.countriesKnown)
    }

    @Test func theLiveAndHistoryAnswersSayWhetherCountriesAreKnown() throws {
        #expect(try !decode(NetLiveEvent.self, #"{"geo_data":false}"#).geoData)
        #expect(try !decode(NetHistoryEvent.self, #"{"geo_data":false,"requests":[],"next":""}"#).geoData)
    }
}

private final class MapClock: @unchecked Sendable { var time = Date(timeIntervalSince1970: 1000) }
