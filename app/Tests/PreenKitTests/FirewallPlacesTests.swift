import CoreGraphics
import Foundation
import Testing
@testable import PreenKit

/// Records the pauses a search asked for, and never sleeps.
private final class Pauses: @unchecked Sendable {
    private let lock = NSLock()
    private var items: [Duration] = []
    func add(_ d: Duration) { lock.withLock { items.append(d) } }
    var all: [Duration] { lock.withLock { items } }
}

private let berlin = GeoPlace(kind: "city", value: "DE/Berlin", name: "Berlin", country: "DE", countryName: "Germany",
                              lon: 13.4, lat: 52.5)
private let germany = GeoPlace(kind: "country", value: "DE", name: "Germany", country: "DE", countryName: "Germany",
                               lon: 10.4, lat: 51.1)

/// Places, geography lists, rules that can be off, the screen in three parts and the red layer.
@Suite @MainActor
struct FirewallPlacesTests {
    @Test func testFwStateDecodesGeoBlockedAndOffRule() throws {
        let line = #"{"type":"fw_state","request_id":"s1","enabled":true,"engine":"pf","active":true,"rules":[{"id":"r1","action":"block","kind":"city","value":"DE/Berlin","direction":"both","enforced":true,"off":true},{"id":"r2","action":"block","kind":"country","value":"KP","direction":"out","enforced":true}],"lists":[{"id":"geo-kp","on":true,"available":true,"name":"North Korea","category":"geography","country":"kp","builtin":true}],"geo_blocked":[{"kind":"country","code":"KP","name":"North Korea"},{"kind":"city","value":"DE/Berlin","name":"Berlin","country":"DE","lon":13.4,"lat":52.5}]}"#
        guard case .fwState(let s) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("not fw_state"); return }
        #expect(s.rules[0].off && !s.rules[1].off)
        #expect(s.lists[0].country == "KP" && s.lists[0].category == "geography")
        #expect(s.geoBlocked == [FwGeoBlocked(kind: "country", code: "KP", name: "North Korea"),
                                 FwGeoBlocked(kind: "city", value: "DE/Berlin", name: "Berlin", country: "DE",
                                              lon: 13.4, lat: 52.5)])
        #expect(s.geoBlocked.map(\.id) == ["country:KP", "city:DE/Berlin"])
        // An older engine: no geo_blocked, no off, no country.
        let old = #"{"type":"fw_state","request_id":"7","enabled":true,"rules":[{"id":"x","kind":"domain","value":"a.example"}],"lists":[{"id":"malware","on":true}]}"#
        guard case .fwState(let o) = try EngineEvent.decode(line: Data(old.utf8)) else { Issue.record("not fw_state"); return }
        #expect(o.geoBlocked.isEmpty && !o.rules[0].off && o.lists[0].country == nil)
        // A bad geo_blocked does not lose the state.
        let bad = #"{"type":"fw_state","request_id":"8","enabled":true,"geo_blocked":"nope"}"#
        guard case .fwState(let b) = try EngineEvent.decode(line: Data(bad.utf8)) else { Issue.record("not fw_state"); return }
        #expect(b.enabled && b.geoBlocked.isEmpty)
        // The two answers.
        let places = #"{"type":"geo_places","request_id":"g1","places":[{"kind":"country","value":"DE","name":"Germany","country":"DE","country_name":"Germany","lon":10.4,"lat":51.1},{"kind":"city","value":"DE/Berlin","name":"Berlin","country":"DE","country_name":"Germany","lon":13.4,"lat":52.5}]}"#
        let pe = try EngineEvent.decode(line: Data(places.utf8))
        guard case .geoPlaces(let p) = pe else { Issue.record("not geo_places"); return }
        #expect(pe.isTerminal && pe.requestID == "g1")
        #expect(p.places == [germany, berlin])
        let shapes = #"{"type":"net_shapes","request_id":"n1","shapes":[{"code":"KP","rings":[[124,40,130,40,130,43,124,43]]}]}"#
        let se = try EngineEvent.decode(line: Data(shapes.utf8))
        guard case .netShapes(let n) = se else { Issue.record("not net_shapes"); return }
        #expect(se.isTerminal && n.shapes == [NetShape(code: "KP", rings: [[124, 40, 130, 40, 130, 43, 124, 43]])])
    }

    @Test func testGeoRequestsEncodeFieldNames() throws {
        let cases: [(EngineRequest, String)] = [
            (.fwRuleSet(id: "0123456789abcdef", on: false),
             #"{"id":"0123456789abcdef","on":false,"request_id":"1","type":"fw_rule_set"}"#),
            (.geoSearch(query: "Ber", limit: 20), #"{"limit":20,"query":"Ber","request_id":"1","type":"geo_search"}"#),
            (.geoSearch(query: "Ber", limit: 900), #"{"limit":20,"query":"Ber","request_id":"1","type":"geo_search"}"#),
            (.netShapes(codes: ["KP"]), #"{"codes":["KP"],"request_id":"1","type":"net_shapes"}"#),
            (.fwCategory(category: "custom", on: true), #"{"category":"custom","on":true,"request_id":"1","type":"fw_category"}"#),
        ]
        for (req, want) in cases {
            #expect(String(decoding: try req.encoded(id: "1"), as: UTF8.self) == want)
        }
    }

    @Test func testGroupsIncludeGeographyAndCustomRules() {
        let lists = [FwList(id: "malware", on: true, category: "security"),
                     FwList(id: "geo-kp", on: false, name: "North Korea", category: "geography", country: "KP"),
                     FwList(id: "u-1", on: true, name: "Work", category: "custom", builtin: false)]
        let rules = [FwRule(id: "a", kind: "app", value: "", app: FwApp(bundleID: "x", name: "X")),
                     FwRule(id: "c", kind: "city", value: "DE/Berlin"), FwRule(id: "d", kind: "domain", value: "a.example")]
        let g = FirewallLists.groups(of: lists, rules: rules)
        #expect(g.map(\.heading) == ["Security", "Geography", "Custom"])
        #expect(g[1].lists.map(\.id) == ["geo-kp"])
        #expect(g[2].lists.map(\.id) == ["u-1"])
        #expect(g[2].rules.map(\.id) == ["d", "c", "a"], "rules in the order of their kinds")
        #expect(FirewallLists.detail(lists[1]) == "Blocks this country both ways.")
        // An older engine's geography list without a category is still placed by its id.
        #expect(FirewallLists.category(of: FwList(id: "geo-ir", on: true)) == "geography")
        #expect(FirewallLists.name(FwList(id: "geo-ir", on: true, country: "IR")) == "Iran")
        // Geography is left out of the lists section without its lists; the log filters by it.
        #expect(!FirewallLists.groups(of: [lists[0]]).map(\.category).contains("geography"))
        #expect(FirewallLists.logFilters(for: lists).map(\.id).contains("cat:geography"))
        #expect(FirewallText.value(rules[1]) == "Berlin, Germany")
        #expect(FirewallText.cityName("FR/Saint-Étienne") == "Saint-Étienne, France")
    }

    @Test func testCustomCountAndSwitch() async {
        let own = FwList(id: "u-1", on: true, name: "Work", category: "custom", builtin: false)
        let on = FwRule(id: "r1", kind: "domain", value: "a.example")
        let off = FwRule(id: "r2", kind: "domain", value: "b.example", off: true)
        let g = FwListGroup(category: "custom", heading: "Custom", lists: [own], rules: [on, off])
        #expect(FirewallLists.customCount(g) == "2 of 3 on")
        #expect(FirewallLists.count(g) == "2 of 3 on")
        #expect(FirewallLists.customState(g) == .mixed)
        let all = FwListGroup(category: "custom", heading: "Custom", lists: [own], rules: [on])
        #expect(FirewallLists.customState(all) == .on && FirewallLists.customCount(all) == "2 of 2 on")
        let empty = FwListGroup(category: "custom", heading: "Custom", lists: [])
        #expect(empty.isEmpty && FirewallLists.customState(empty) == .off && FirewallLists.customCount(empty) == "0 of 0 on")
        // The custom switch and a rule switch go to the engine through the owner check.
        let e = ScriptedEngine()
        let state = FwState(requestID: "x", enabled: true, active: true, rules: [on, off], lists: [own])
        e.script("fw_list", [.event(.fwState(state))])
        e.script("fw_category", [.event(.fwState(state))])
        e.script("fw_rule_set", [.event(.fwState(state))])
        let owner = FakeOwnerCheck(.approved)
        let m = FirewallModel(client: e, ownerCheck: owner, lists: true, places: true)
        await m.load()
        #expect(await m.setCategory("custom", on: true) == .done)
        #expect(await m.setRule(id: "r2", on: true) == .done)
        #expect(e.requests == [.fwList, .fwCategory(category: "custom", on: true), .fwRuleSet(id: "r2", on: true)])
        #expect(owner.reasons == [OwnerText.firewallCategory, OwnerText.firewallRule])
        let refused = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.cancelled), places: true)
        if case .notApproved = await refused.setRule(id: "r2", on: false) {} else { Issue.record("not refused") }
        #expect(e.requests.count == 3, "a refused owner check sends nothing")
    }

    @Test func testRecentBlockedKeepsTenNewest() {
        let reqs = (1...14).map { NetRequest(seq: $0, at: Date(timeIntervalSince1970: Double($0)), ip: "203.0.113.\($0)",
                                             blocked: true) }
        let recent = FirewallModel.recentBlocked(reqs.shuffled())
        #expect(recent.map(\.seq) == Array((5...14).reversed()))
        #expect(FirewallModel.recentBlocked(Array(reqs.prefix(3))).map(\.seq) == [3, 2, 1])
        var passed = reqs[0]; passed.blocked = false; passed.seq = 99
        #expect(!FirewallModel.recentBlocked([passed]).contains { $0.seq == 99 }, "only blocked requests")
    }

    @Test func testGeoSearchDropsStaleAnswer() async {
        let e = ScriptedEngine()
        e.scriptEach("geo_search", [[.hold], [.event(.geoPlaces(GeoPlacesPage(requestID: "b", places: [berlin])))]])
        let s = GeoSearchModel(client: e, sleep: { _ in })
        s.setText("Ber")
        let first = Task { await s.search() }
        await waitUntil("the search request") { e.requests.contains(.geoSearch(query: "Ber", limit: 20)) }
        s.setText("Berl")
        await s.search()
        #expect(s.results == [berlin])
        e.releaseHeld(at: 0, events: [.geoPlaces(GeoPlacesPage(requestID: "a", places: [germany]))])
        await first.value
        #expect(s.results == [berlin], "the answer for older text came late and is dropped")
        #expect(e.requests == [.geoSearch(query: "Ber", limit: 20), .geoSearch(query: "Berl", limit: 20)])
        // No match: the quiet line.
        e.script("geo_search", [.event(.geoPlaces(GeoPlacesPage(requestID: "c", places: [])))])
        s.setText("Zzzq")
        await s.search()
        #expect(s.results.isEmpty && s.noMatch)
        #expect(FirewallText.noPlace == "No place with this name.")
    }

    @Test func testGeoSearchWaitsForTwoCharacters() async {
        let e = ScriptedEngine()
        let many = (0..<12).map { GeoPlace(kind: "city", value: "DE/C\($0)", name: "C\($0)", country: "DE", countryName: "Germany") }
        e.script("geo_search", [.event(.geoPlaces(GeoPlacesPage(requestID: "x", places: many)))])
        let pauses = Pauses()
        let s = GeoSearchModel(client: e, sleep: { pauses.add($0) })
        s.setText("B")
        await s.search()
        #expect(e.requests.isEmpty && pauses.all.isEmpty, "one character: nothing sent, no wait")
        s.setText(" B ")
        await s.search()
        #expect(e.requests.isEmpty, "spaces do not count")
        s.setText("Be")
        await s.search()
        #expect(pauses.all == [.milliseconds(250)], "250 ms without a key first")
        #expect(e.requests == [.geoSearch(query: "Be", limit: 20)])
        #expect(s.results.count == 8, "at most eight under the field")
        s.move(by: 1); s.move(by: 1); s.move(by: -1)
        #expect(s.highlight == 1)
        s.move(by: -5)
        #expect(s.highlight == 0)
        // A search whose text changed during the pause sends nothing.
        let before = e.requests.count
        var changing: GeoSearchModel!
        changing = GeoSearchModel(client: e, sleep: { _ in await MainActor.run { changing.setText("Par") } })
        changing.setText("Pa")
        await changing.search()
        #expect(e.requests.count == before, "the text changed in the pause: nothing sent")
    }

    @Test func testPickedCityBuildsCityRule() {
        let s = GeoSearchModel(client: ScriptedEngine(), sleep: { _ in })
        #expect(s.rule(action: "block", direction: "both") == nil, "nothing is added without a pick")
        s.pick(berlin)
        #expect(s.picked == berlin && s.results.isEmpty)
        #expect(s.rule(action: "block", direction: "both") == FwNewRule(action: "block", kind: "city", value: "DE/Berlin",
                                                                          direction: "both"))
        #expect(FirewallText.placeTitle(berlin) == "Berlin, Germany")
        s.clear()
        #expect(s.picked == nil && s.rule(action: "block", direction: "both") == nil)
    }

    @Test func testPickedCountryBuildsCountryRule() async {
        let e = ScriptedEngine()
        e.script("geo_search", [.event(.geoPlaces(GeoPlacesPage(requestID: "x", places: [germany, berlin])))])
        let s = GeoSearchModel(client: e, sleep: { _ in })
        s.setText("Ger")
        await s.search()
        s.pickHighlighted()
        #expect(s.picked == germany)
        #expect(s.rule(action: "allow", direction: "out") == FwNewRule(action: "allow", kind: "country", value: "DE",
                                                                         direction: "out"))
        #expect(FirewallText.placeTitle(germany) == "Germany")
        s.setText("Gerx")
        #expect(s.picked == nil, "typing again drops the pick")
    }

    @Test func testBlockedLayerShapeDiscAndFallback() {
        let size = CGSize(width: 360, height: 142)
        let blocked = [FwGeoBlocked(kind: "country", code: "KP", name: "North Korea"),
                       FwGeoBlocked(kind: "city", value: "DE/Berlin", name: "Berlin", country: "DE", lon: 13.4, lat: 52.5),
                       FwGeoBlocked(kind: "country", code: "MC", name: "Monaco"),
                       FwGeoBlocked(kind: "country", code: "ZZ", name: "Nowhere"),
                       FwGeoBlocked(kind: "city", value: "AQ/Base", name: "Base", country: "AQ", lon: 0, lat: -80),
                       FwGeoBlocked(kind: "country", code: "KP", name: "North Korea")]
        let shapes = ["KP": NetShape(code: "KP", rings: [[124, 40, 130, 40, 130, 43, 124, 43, 125]])]
        let countries = [NetMapCountry(code: "MC", name: "Monaco", lon: 7.4, lat: 43.7)]
        let layer = NetworkMapMath.blockedLayer(geoBlocked: blocked, shapes: shapes, countries: countries, size: size)
        #expect(layer.map(\.key) == ["country:KP", "city:DE/Berlin", "country:MC"],
                "a place with no point, or south of the map, is left out; each place once")
        #expect(layer[0].kind == .shape && layer[0].rings.count == 1 && layer[0].rings[0].count == 4,
                "the odd last number is dropped")
        #expect(layer[0].rings[0][0] == NetworkMapMath.project(lon: 124, lat: 40, in: size))
        #expect(layer[1].kind == .disc && layer[1].radius == 9)
        #expect(layer[1].center == NetworkMapMath.project(lon: 13.4, lat: 52.5, in: size))
        #expect(layer[2].kind == .disc && layer[2].center == NetworkMapMath.project(lon: 7.4, lat: 43.7, in: size),
                "a country without a shape is a disc at its point")
        #expect(NetworkMapMath.blockedFill == 0.22 && NetworkMapMath.blockedLine == 0.55)
    }

    @Test func testShapesAskedOncePerCode() async {
        let e = ScriptedEngine()
        let kp = FwState(requestID: "x", enabled: true, active: true,
                         geoBlocked: [FwGeoBlocked(kind: "country", code: "KP", name: "North Korea"),
                                      FwGeoBlocked(kind: "city", value: "DE/Berlin", name: "Berlin", country: "DE",
                                                   lon: 13.4, lat: 52.5)])
        var both = kp
        both.geoBlocked.append(FwGeoBlocked(kind: "country", code: "IR", name: "Iran"))
        e.scriptEach("fw_list", [[.event(.fwState(kp))], [.event(.fwState(kp))], [.event(.fwState(both))]])
        e.scriptEach("net_shapes", [[.event(.netShapes(NetShapesPage(requestID: "n", shapes: [
            NetShape(code: "KP", rings: [[124, 40, 130, 40, 130, 43]])])))],
                                    [.event(.netShapes(NetShapesPage(requestID: "n", shapes: [])))]])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved), places: true)
        await m.load()
        await m.load()
        await m.load()
        #expect(e.requests.filter { $0.type == "net_shapes" } == [.netShapes(codes: ["KP"]), .netShapes(codes: ["IR"])],
                "each code once; a city needs no shape; IR without a shape is not asked again")
        #expect(m.shapes.keys.sorted() == ["KP"])
        await m.shapes(for: ["ir", "KP"])
        #expect(e.requests.filter { $0.type == "net_shapes" }.count == 2)
        #expect(m.geoBlocked.count == 3)
    }

    @Test func testNoCapabilityKeepsCountryField() async {
        let e = ScriptedEngine()
        let s = FwState(requestID: "x", enabled: true, active: true,
                        geoBlocked: [FwGeoBlocked(kind: "country", code: "KP", name: "North Korea")])
        e.script("fw_list", [.event(.fwState(s))])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved), lists: true)
        await m.load()
        #expect(!m.hasPlaces)
        let kinds = FirewallText.addKinds(places: m.hasPlaces)
        #expect(kinds.contains { $0.kind == "country" && $0.name == "Country" && $0.placeholder == "DE" })
        #expect(!kinds.contains { $0.kind == FirewallText.placeKind })
        let with = FirewallText.addKinds(places: true)
        #expect(with.contains { $0.kind == "place" && $0.name == "Place" && $0.placeholder == "Country or city" })
        #expect(!with.contains { $0.kind == "country" })
        #expect(m.geoBlocked.isEmpty, "no red layer without the capability")
        #expect(await m.setRule(id: "r", on: false) != .done)
        await m.shapes(for: ["KP"])
        #expect(e.requests == [.fwList], "no shapes and no rule switch are sent")
    }
}
