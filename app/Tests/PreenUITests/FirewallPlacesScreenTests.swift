import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Firewall screen in three parts (map, Lists, Blocked), the Custom group, the Place field and the red
/// layer of blocked places on both maps. The engine is a script: nothing is read or changed, and pf is never touched.
@MainActor
enum FirewallPlacesScenes {
    static let berlin = GeoPlace(kind: "city", value: "DE/Berlin", name: "Berlin", country: "DE", countryName: "Germany",
                                 lon: 13.4, lat: 52.5)
    static let geoBlocked = [FwGeoBlocked(kind: "country", code: "KP", name: "North Korea"),
                             FwGeoBlocked(kind: "city", value: "DE/Berlin", name: "Berlin", country: "DE",
                                          lon: 13.4, lat: 52.5)]
    /// A rough North Korea, enough to see the fill and its line.
    static let kp = NetShape(code: "KP", rings: [[124.3, 39.8, 125.2, 40.1, 127.0, 41.7, 128.3, 42.0, 130.6, 42.4,
                                                 129.7, 40.9, 128.6, 40.0, 127.5, 39.3, 128.3, 38.6, 126.7, 37.8,
                                                 125.3, 37.7, 124.7, 38.1]])
    static let lists: [FwList] = FirewallListsScenes.lists + [
        FwList(id: "geo-kp", on: true, available: true, name: "North Korea", domains: 0, category: "geography",
               country: "KP"),
    ]
    static let rules: [FwRule] = [
        FwRule(id: "d1", kind: "domain", value: "ads.example"),
        FwRule(id: "t1", kind: "city", value: "DE/Berlin", direction: "both", off: true),
    ]

    static func blocked(_ n: Int) -> [NetRequest] {
        (1...n).map {
            FirewallBlockedScenes.blockedRequest($0, host: "b\($0).example", by: "b\($0).example (malware)",
                                                 ip: "203.0.113.\($0)", country: "US", name: "United States",
                                                 place: "Ashburn", lon: -77.5, lat: 39.0, ago: Double(200 - $0),
                                                 app: "Safari", key: "com.apple.Safari")
        }
    }

    static func shown(blocked: [NetRequest] = [], places: Bool = true)
        async -> (AppModel, NetworkModel, FirewallModel, ScreenEngine) {
        let e = ScreenEngine()
        e.script("net_map", [.event(.netMap(NetworkScenes.map))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: NetworkScenes.rows,
                                                                        geoData: true, notes: [])))])
        e.script("net_live", [.event(.netLive(FirewallBlockedScenes.live(blocked: blocked)))])
        e.script("fw_list", [.event(.fwState(FwState(requestID: "x", enabled: true, active: true, rules: rules,
                                                     lists: lists, geoBlocked: geoBlocked)))])
        e.script("net_shapes", [.event(.netShapes(NetShapesPage(requestID: "n", shapes: [kp])))])
        e.script("geo_search", [.event(.geoPlaces(GeoPlacesPage(requestID: "g", places: [
            berlin,
            GeoPlace(kind: "city", value: "US/Berlin", name: "Berlin", country: "US", countryName: "United States"),
            GeoPlace(kind: "city", value: "DE/Bernau", name: "Bernau", country: "DE", countryName: "Germany"),
        ])))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")
        ], capabilities: ["memory", "startup", "network", "firewall", firewallListsCapability, networkHistoryCapability]
            + (places ? [geoPlacesCapability] : []))
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.firewallID
        let net = app.network!
        await net.loadMap()
        await net.refresh()
        await net.refreshLive()
        let fw = app.firewall!
        await fw.load()
        return (app, net, fw, e)
    }
}

@Suite(.serialized) @MainActor
struct FirewallPlacesScreenTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View, size: NSSize = NSSize(width: 1000, height: 1600)) async throws -> NSWindow {
        _ = NSApplication.shared
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, recorder).preferredColorScheme(.dark))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        return w
    }

    private func waitFor(_ what: String, _ cond: () -> Bool) async throws {
        try await waitUntil(what) { cond() }
    }

    @Test func testListsOpenAtFirstAndClosedByAPress() async throws {
        let (app, net, fw, _) = await FirewallPlacesScenes.shown()
        defer { net.stop() }
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        try await waitFor("the list groups") { recorder.marks["fw-list-groups"] != nil }
        #expect(recorder.marks["fw-list-groups"] == "Security|Ads and trackers|Content|Geography|Custom")
        #expect(recorder.marks["fw-open-groups"] == "security|ads|content|geography|custom")
        #expect(recorder.marks["fw-list-row:malware"] != nil && recorder.marks["fw-custom"] != nil, "open rows")
        for cat in ["security", "ads", "content", "geography", "custom"] { fw.toggleOpen(cat) }
        try await waitFor("the closed groups") { recorder.marks["fw-open-groups"] == "" }
        for cat in ["security", "ads", "content", "geography", "custom"] {
            #expect(recorder.marks["fw-category-row:\(cat)"]?.hasSuffix("|closed") == true, "\(cat)")
        }
        #expect(recorder.marks["fw-category-row:custom"] == "Custom|2 of 3 on|closed", "one list and two rules, one off")
                net.stop()
        try await snapshot("firewall-places-01-lists-closed", ZStack { Backdrop(); FirewallView(model: fw, network: net) }
            .frame(width: ScreenPictures.page(NSSize(width: 1000, height: 1100)).width, height: 1100).environment(\.renderNow, Recorded.now).environment(\.staticRender, true),
                           tall: true)
        _ = app
    }

    @Test func testCustomOpenShowsListsRulesButtons() async throws {
        let (_, net, fw, e) = await FirewallPlacesScenes.shown()
        defer { net.stop() }
        if !fw.isOpen("security") { fw.toggleOpen("security") }
        if !fw.isOpen("custom") { fw.toggleOpen("custom") }
        #expect(fw.isOpen("ads"))
        fw.toggleOpen("ads")
        #expect(fw.isOpen("custom") && fw.isOpen("security") && !fw.isOpen("ads"))
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        try await waitFor("the custom rows") { recorder.marks["fw-custom"] != nil }
        #expect(recorder.marks["fw-custom"] == "list:u-0123456789ab|rule:d1|rule:t1", "lists, then rules")
        #expect(recorder.marks["fw-rule-row:t1"] == "Berlin, Germany|off")
        #expect(recorder.marks["fw-rule-row:d1"] == "ads.example|on")
        #expect(recorder.frames["firewall-rule:t1"] != nil, "each rule has its switch")
        #expect(recorder.frames["firewall-add-list"] != nil && recorder.frames["firewall-add"] != nil)
        #expect(recorder.marks["fw-list-row:malware"] != nil, "Security is open too")
        #expect(recorder.frames["firewall-list-menu:geo-kp"] == nil, "a geography list has no menu")
        #expect(recorder.marks["fw-category-row:custom"]?.hasSuffix("|open") == true)
        #expect(e.requestTypes.contains("net_shapes"))
        net.stop()
        try await snapshot("firewall-places-02-security-custom-open", ZStack { Backdrop(); FirewallView(model: fw, network: net) }
            .frame(width: ScreenPictures.page(NSSize(width: 1000, height: 1500)).width, height: 1500).environment(\.renderNow, Recorded.now).environment(\.staticRender, true),
                           tall: true)
    }

    @Test func testBlockedShowsTenAndTheLine() async throws {
        let (_, net, fw, _) = await FirewallPlacesScenes.shown(blocked: FirewallPlacesScenes.blocked(13))
        defer { net.stop() }
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        try await waitFor("the blocked list") { recorder.marks["fw-blocked-list"] != nil }
        #expect(recorder.marks["fw-blocked-list"] == (4...13).reversed().map(String.init).joined(separator: "|"))
        #expect(recorder.marks["fw-blocked-rest"] == "The log has the rest.")
    }

    @Test func testPlaceFieldWithMatches() async throws {
        let (_, net, fw, e) = await FirewallPlacesScenes.shown()
        net.stop()
        #expect(fw.hasPlaces)
        let search = GeoSearchModel(client: e, sleep: { _ in })
        search.setText("Ber")
        await search.search()
        let w = try await host(FirewallAddSheet(model: fw, kind: FirewallText.placeKind, search: search) {})
        defer { w.close() }
        try await waitFor("the matches") { recorder.marks["fw-place-results"]?.isEmpty == false }
        #expect(recorder.marks["fw-place-results"] == "Berlin, Germany|Berlin, United States|Bernau, Germany")
        #expect(recorder.marks["fw-place-highlight"] == "0")
        #expect(recorder.frames["firewall-place:city:DE/Berlin"] != nil)
        #expect(e.requestTypes.contains("geo_search"), "the field searches its text when it appears")
        try await snapshot("firewall-places-03-add-place-matches", ZStack {
            Backdrop()
            FirewallAddSheet(model: fw, kind: FirewallText.placeKind, search: search) {}
        }.environment(\.renderNow, Recorded.now).environment(\.staticRender, true))
        search.pick(FirewallPlacesScenes.berlin)
        try await waitFor("the chip") { recorder.marks["fw-place-picked"] == "Berlin, Germany" }
        #expect(recorder.frames["firewall-place-clear"] != nil)
    }

    @Test func testMapWithBlockedCountryAndCity() async throws {
        let (app, net, fw, e) = await FirewallPlacesScenes.shown()
        #expect(fw.shapes["KP"] == FirewallPlacesScenes.kp)
        #expect(e.requestTypes.filter { $0 == "net_shapes" }.count == 1, "asked once")
        let want = "shape:country:KP|disc:city:DE/Berlin"
        let w = try await host(FirewallView(model: fw, network: net))
        try await waitFor("the firewall layer") { recorder.marks["firewall-geo"] != nil }
        #expect(recorder.marks["firewall-geo"] == want)
        w.close()
        let w2 = try await host(NetworkView(model: net, firewall: fw))
        defer { w2.close() }
        try await waitFor("the network layer") { recorder.marks["network-geo"] != nil }
        #expect(recorder.marks["network-geo"] == want)
        net.stop()
        let map = NetMapEvent(requestID: "m", available: true, countries: [], land: NetworkMapScenes.land())
        for (name, red) in [("firewall", true), ("network", false)] {
            try await snapshot("firewall-places-0\(red ? 4 : 5)-\(name)-map-blocked", ZStack {
                Backdrop()
                NetworkMapView(map: map, places: NetworkMapScenes.places(), onlyBlocked: red,
                               geoBlocked: fw.geoBlocked, shapes: fw.shapes).padding(24)
            }
            .frame(width: ScreenPictures.page(NSSize(width: 1100, height: 720)).width, height: 720).environment(\.renderNow, Recorded.now))
        }
        app.selectedModuleID = AppModel.networkID
        try await snapshot("firewall-places-06-network-window", window(app), tall: true)
    }
}
