import Foundation
import Testing
@testable import PreenKit

// MARK: Builders

private let worldMap = NetMapEvent(requestID: "m", available: true, countries: [
    NetMapCountry(code: "DE", name: "Germany", lon: 10, lat: 51),
    NetMapCountry(code: "US", name: "United States", lon: -98, lat: 39),
    NetMapCountry(code: "JP", name: "Japan", lon: 138, lat: 36),
], land: [[[0, 0], [10, 0], [10, 10]]])

private func row(_ app: String, bundle: String? = nil, pid: Int = 1, ip: String = "1.2.3.4", country: String? = nil,
                 port: Int = 443, direction: String = "outgoing", proto: String = "TCP") -> NetRow {
    NetRow(app: app, bundleID: bundle, pid: pid, ip: ip, country: country, countryName: nil, port: port,
           service: port == 443 ? "HTTPS" : nil, proto: proto, direction: direction)
}

private func snap(_ rows: [NetRow]) -> Step {
    .event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: rows, geoData: true, notes: ["n1"])))
}

private let failure = Step.event(.error(ErrorEvent(requestID: "x", code: "net-failed", message: "the connections could not be read")))

@MainActor
private func model(_ e: ScriptedEngine, clock: MemoryClock, preferences: Preferences = Preferences()) -> NetworkModel {
    NetworkModel(client: e, now: { clock.date }, ticker: clock, preferences: preferences)
}

private func count(_ e: ScriptedEngine, _ r: EngineRequest) -> Int { e.requests.filter { $0 == r }.count }

@MainActor
@Suite(.timeLimit(.minutes(2))) struct NetworkModelTests {
    @Test func testStartAsksMapOnceThenSnapshots() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_map", [.event(.netMap(worldMap))])
        e.script("net_snapshot", [snap([row("Safari", bundle: "com.apple.Safari", country: "DE")])])
        let m = model(e, clock: clock)
        m.start()
        #expect(m.phase == .loading)
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        #expect(m.phase == .shown && m.map == worldMap)
        #expect(e.requests == [.netMap, .netSnapshot])
        clock.advance(2)
        await waitUntil("the second list") { count(e, .netSnapshot) == 2 && clock.sleepers == 1 }
        // A second start while running asks nothing more.
        m.start()
        clock.advance(2)
        await waitUntil("the third list") { count(e, .netSnapshot) == 3 && clock.sleepers == 1 }
        #expect(count(e, .netMap) == 1)
        m.stop()
    }

    @Test func testStopEndsPolling() async throws {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_map", [.event(.netMap(worldMap))])
        e.script("net_snapshot", [snap([])])
        let m = model(e, clock: clock)
        m.start()
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        m.stop()
        await waitUntil("the loop ends") { clock.sleepers == 0 }
        let before = e.requests.count
        clock.advance(10)
        try await Task.sleep(for: .milliseconds(50))
        #expect(e.requests.count == before && !m.isRunning)
        // Opening the screen again does not ask for the map again.
        m.start()
        await waitUntil("the next sleep") { clock.sleepers == 1 }
        #expect(count(e, .netMap) == 1 && count(e, .netSnapshot) == 2)
        m.stop()
    }

    @Test func testGroupsByAppSortedByName() async {
        let e = ScriptedEngine()
        e.script("net_snapshot", [snap([
            row("zoom", bundle: "us.zoom", pid: 3, ip: "9.9.9.9"),
            row("Safari", bundle: "com.apple.Safari", pid: 1, ip: "1.1.1.1"),
            row("apple Mail", bundle: "com.apple.mail", pid: 2),
            row("Safari", bundle: "com.apple.Safari", pid: 1, ip: "2.2.2.2"),
        ])])
        let m = model(e, clock: MemoryClock())
        await m.refresh()
        #expect(m.groups.map(\.name) == ["apple Mail", "Safari", "zoom"])
        #expect(m.groups.map(\.key) == ["com.apple.mail", "com.apple.Safari", "us.zoom"])
        // Rows keep the engine's order.
        #expect(m.groups[1].rows.map(\.ip) == ["1.1.1.1", "2.2.2.2"])
        #expect(m.groups[1].bundleID == "com.apple.Safari")
    }

    @Test func testRowsWithoutBundleGroupByName() async {
        let e = ScriptedEngine()
        e.script("net_snapshot", [snap([
            row("mDNSResponder", pid: 10, ip: "224.0.0.251", port: 5353, direction: "listening", proto: "UDP"),
            row("curl", pid: 20),
            row("mDNSResponder", pid: 11, ip: "8.8.8.8", port: 53, proto: "UDP"),
        ])])
        let m = model(e, clock: MemoryClock())
        await m.refresh()
        #expect(m.groups.map(\.key) == ["curl", "mDNSResponder"])
        #expect(m.groups[1].rows.count == 2 && m.groups[1].bundleID == nil)
    }

    @Test func testPointsOnlyForRemoteRowsWithCountry() async {
        let e = ScriptedEngine()
        e.script("net_map", [.event(.netMap(worldMap))])
        e.script("net_snapshot", [snap([
            row("a", pid: 1, country: "DE"),
            row("b", pid: 2, ip: "5.5.5.5", country: "DE", direction: "incoming"),
            row("c", pid: 3, country: "US", direction: "listening"),   // listening: no point
            row("d", pid: 4, ip: "192.168.1.2"),                       // no country: no point
            row("e", pid: 5, country: "ZZ"),                           // not on the map: no point
            row("f", pid: 6, country: "JP"),
        ])])
        let m = model(e, clock: MemoryClock())
        await m.loadMap()
        await m.refresh()
        #expect(m.points.map(\.code) == ["DE", "JP"])
        #expect(m.points.map(\.count) == [2, 1])
        #expect(m.points.allSatisfy { $0.strength == 1 })
        #expect(m.points[0].name == "Germany" && m.points[0].lon == 10 && m.points[0].lat == 51)
    }

    @Test func testPointFadesOverThirtySeconds() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_map", [.event(.netMap(worldMap))])
        e.scriptEach("net_snapshot", [[snap([row("a", country: "DE")])], [snap([])], [snap([])]])
        let m = model(e, clock: clock)
        await m.loadMap()
        await m.refresh()
        #expect(m.points.first?.strength == 1)
        clock.advance(15)
        await m.refresh()
        #expect(m.points.count == 1)
        #expect(abs((m.points.first?.strength ?? 0) - 0.5) < 1e-9)
        #expect(m.points.first?.count == 1)
        clock.advance(14)
        m.updatePoints()
        #expect(abs((m.points.first?.strength ?? 0) - 1.0 / 30) < 1e-9)
        clock.advance(1)
        await m.refresh()
        #expect(m.points.isEmpty)
    }

    @Test func testPointReturnsToFullWhenCountryComesBack() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_map", [.event(.netMap(worldMap))])
        e.scriptEach("net_snapshot", [[snap([row("a", country: "US")])], [snap([])],
                                      [snap([row("a", country: "US"), row("b", pid: 2, country: "US")])]])
        let m = model(e, clock: clock)
        await m.loadMap()
        await m.refresh()
        clock.advance(20)
        await m.refresh()
        #expect((m.points.first?.strength ?? 1) < 0.5)
        clock.advance(2)
        await m.refresh()
        #expect(m.points.first?.strength == 1 && m.points.first?.count == 2)
    }

    @Test func testFailureKeepsLastList() async {
        let e = ScriptedEngine()
        e.scriptEach("net_snapshot", [[snap([row("Safari", bundle: "com.apple.Safari")])], [failure],
                                      [.fail(.engine(code: "net-failed", message: "x"))], [snap([])]])
        let m = model(e, clock: MemoryClock())
        await m.refresh()
        #expect(m.phase == .shown && !m.refreshFailed)
        await m.refresh()
        #expect(m.phase == .shown && m.refreshFailed && m.groups.map(\.name) == ["Safari"])
        await m.refresh()
        #expect(m.phase == .shown && m.refreshFailed && m.groups.count == 1)
        await m.refresh()
        #expect(m.phase == .shown && !m.refreshFailed && m.groups.isEmpty)
    }

    @Test func testFirstFailureShowsFailed() async {
        let e = ScriptedEngine()
        e.scriptEach("net_snapshot", [[failure], [snap([row("curl")])]])
        let m = model(e, clock: MemoryClock())
        await m.refresh()
        #expect(m.phase == .failed("Preen could not read the connections.") && m.groups.isEmpty && !m.refreshFailed)
        await m.refresh()
        #expect(m.phase == .shown && m.groups.count == 1)
    }

    @Test func testNoRequestWithoutCapability() async throws {
        func app(_ e: ScriptedEngine, _ caps: [String]) async -> AppModel {
            e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                                modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: caps))
            let a = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
            await a.start()
            return a
        }
        let without = ScriptedEngine()
        let a = await app(without, ["memory", "startup"])
        #expect(a.network == nil && !a.hasNetwork)
        #expect(!a.sidebarOrder.contains(AppModel.networkID))
        #expect(!a.selectNetwork() && !a.networkSelected)
        #expect(!without.requests.contains(.netSnapshot) && !without.requests.contains(.netMap))

        let with = ScriptedEngine()
        let b = await app(with, ["memory", "startup", "network"])
        #expect(b.hasNetwork && b.screenName(AppModel.networkID) == "Network")
        let order = b.sidebarOrder
        let s = try #require(order.firstIndex(of: AppModel.startupID))
        #expect(order.firstIndex(of: AppModel.networkID) == s + 1)
        #expect(b.selectNetwork() && b.networkSelected && b.selectedModule == nil)
        // Choosing the screen asks nothing by itself; the view's appearance starts the loop.
        #expect(!with.requests.contains(.netSnapshot))
        #expect(b.chooseScreen("cleanup") && !b.networkSelected)
    }

    @Test func testDecodesGoldenSnapshot() throws {
        let line = """
        {"type":"net_snapshot","request_id":"r7","rows":[{"app":"Safari","bundle_id":"com.apple.Safari","pid":412,\
        "host":"example.org","ip":"93.184.216.34","country":"US","country_name":"United States","port":443,\
        "service":"HTTPS","proto":"TCP","direction":"outgoing","state":"ESTABLISHED"},\
        {"app":"mDNSResponder","pid":201,"ip":"0.0.0.0","port":5353,"proto":"UDP","direction":"listening"}],\
        "geo_data":true,"helper":false,"unread":2,"truncated":true,"partial":3,\
        "notes":["IP geolocation by DB-IP (db-ip.com), CC BY 4.0."]}
        """
        let ev = try EngineEvent.decode(line: Data(line.utf8))
        guard case .netSnapshot(let s) = ev else { Issue.record("not a net_snapshot: \(ev)"); return }
        #expect(ev.isTerminal && ev.requestID == "r7")
        #expect(s.geoData && !s.helper && s.unread == 2 && s.truncated && s.partial == 3)
        #expect(s.notes == ["IP geolocation by DB-IP (db-ip.com), CC BY 4.0."])
        #expect(s.rows.count == 2)
        let r = s.rows[0]
        #expect(r == NetRow(app: "Safari", bundleID: "com.apple.Safari", pid: 412, host: "example.org", ip: "93.184.216.34",
                            country: "US", countryName: "United States", port: 443, service: "HTTPS", proto: "TCP",
                            direction: "outgoing", state: "ESTABLISHED"))
        #expect(r.id == "412|TCP|outgoing|93.184.216.34|443")
        let l = s.rows[1]
        #expect(l.bundleID == nil && l.host == nil && l.country == nil && l.service == nil && l.state == nil)
        #expect(NetworkText.host(l) == "no name" && NetworkText.place(l) == "local" && NetworkText.port(l) == "5353")
        #expect(NetworkText.kind(l) == "UDP listening" && NetworkText.port(r) == "443 HTTPS")
        #expect(NetworkText.place(r) == "🇺🇸 United States")

        let mapLine = """
        {"type":"net_map","request_id":"r8","available":true,\
        "countries":[{"code":"DE","name":"Germany","lon":10.5,"lat":51.2}],"land":[[[-10,35],[30,35],[30,60]]]}
        """
        let mv = try EngineEvent.decode(line: Data(mapLine.utf8))
        guard case .netMap(let map) = mv else { Issue.record("not a net_map: \(mv)"); return }
        #expect(mv.isTerminal && map.available && map.requestID == "r8")
        #expect(map.countries == [NetMapCountry(code: "DE", name: "Germany", lon: 10.5, lat: 51.2)])
        #expect(map.land == [[[-10, 35], [30, 35], [30, 60]]])
        // The requests carry only their type and id.
        let req = try JSONSerialization.jsonObject(with: EngineRequest.netSnapshot.encoded(id: "q")) as? [String: String]
        #expect(req == ["type": "net_snapshot", "request_id": "q"])
        #expect(EngineRequest.netMap.type == "net_map")
    }

    // MARK: Show host names

    @Test func testSnapshotAsksNamesByDefault() async {
        let e = ScriptedEngine()
        e.script("net_snapshot", [snap([])])
        let m = model(e, clock: MemoryClock(), preferences: Preferences(store: MemoryPreferenceStore()))
        await m.refresh()
        #expect(e.netSnapshotNames == [true])
    }

    @Test func testSnapshotLeavesNamesOutWhenOff() async {
        let e = ScriptedEngine()
        e.script("net_snapshot", [snap([])])
        let p = Preferences(store: MemoryPreferenceStore([Preferences.showHostNamesKey: false]))
        let m = model(e, clock: MemoryClock(), preferences: p)
        await m.refresh()
        #expect(e.netSnapshotNames == [false])
    }

    @Test func testSettingChangeAppliesOnNextRefresh() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_map", [.event(.netMap(worldMap))])
        e.script("net_snapshot", [snap([])])
        let p = Preferences(store: MemoryPreferenceStore())
        let m = model(e, clock: clock, preferences: p)
        m.start()
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        #expect(e.netSnapshotNames == [true])
        p.showHostNames = false
        // The change alone asks nothing.
        try? await Task.sleep(for: .milliseconds(50))
        #expect(count(e, .netSnapshot) == 1)
        clock.advance(2)
        await waitUntil("the second list") { count(e, .netSnapshot) == 2 && clock.sleepers == 1 }
        #expect(e.netSnapshotNames == [true, false])
        m.stop()
    }
}
