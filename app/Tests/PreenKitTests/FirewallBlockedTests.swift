import Foundation
import Testing
@testable import PreenKit

/// Design section 16: blocked requests on the wire and on the map, the fade to nothing, the icon source, the
/// Firewall inside Protection, and one poller for the Network and Firewall screens.
@Suite struct FirewallBlockedTests {
    let t0 = Date(timeIntervalSince1970: 1_764_600_000)
    let countries = [NetMapCountry(code: "US", name: "United States", lon: -98, lat: 39),
                     NetMapCountry(code: "DE", name: "Germany", lon: 10.4, lat: 51.1)]

    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try JSONDecoder().decode(T.self, from: Data(json.utf8))
    }

    @Test func decodesBlockedFields() throws {
        let live = try decode(NetLiveEvent.self, """
        {"request_id":"x","epoch":"e1","seq":5,
         "apps":[{"key":"com.apple.Safari","name":"Safari","last_at":1764600000,"blocked":3,
                  "recent":[{"seq":5,"at":1764600000,"ip":"203.0.113.9","host":"ads.example","blocked":true,
                             "blocked_by":"malware"}]}],
         "blocked":[{"seq":5,"at":1764600000,"ip":"203.0.113.9","host":"ads.example","blocked":true,
                     "blocked_by":"ads.example (malware)","name":"Safari","app":"com.apple.Safari","country":"US","country_name":"United States"}]}
        """)
        #expect(live.apps.first?.blocked == 3)
        let r = try #require(live.apps.first?.recent.first)
        #expect(r.blocked && r.blockedBy == "malware")
        let b = try #require(live.blocked.first)
        #expect(live.blocked.count == 1 && b.blocked && b.blockedBy == "ads.example (malware)" && b.name == "Safari")
        #expect(b.app == "com.apple.Safari")
        #expect(b.countryName == "United States")
        // At most 200 are kept.
        let many = (1...250).map { #"{"seq":\#($0),"ip":"10.0.0.1","blocked":true}"# }.joined(separator: ",")
        let big = try decode(NetLiveEvent.self, #"{"epoch":"e","blocked":[\#(many)]}"#)
        #expect(big.blocked.count == 200 && big.blocked.first?.seq == 1)
    }

    @Test func oldAnswersDecodeAsNotBlocked() throws {
        let live = try decode(NetLiveEvent.self, """
        {"request_id":"x","epoch":"e1","seq":1,
         "apps":[{"key":"a","name":"A","recent":[{"seq":1,"at":1764600000,"ip":"10.0.0.1"}]}],
         "events":[{"seq":1,"at":1764600000,"ip":"10.0.0.1"}]}
        """)
        #expect(live.blocked.isEmpty)
        #expect(live.apps.first?.blocked == 0)
        let r = try #require(live.events.first)
        #expect(!r.blocked && r.blockedBy == nil && r.name == nil && r.app == nil)
        #expect(live.apps.first?.recent.first?.blocked == false)
    }

    private func req(_ seq: Int, at: Date, blocked: Bool = false, by: String? = nil, host: String? = nil,
                     name: String? = nil, country: String = "US") -> NetRequest {
        NetRequest(seq: seq, at: at, host: host, ip: "203.0.113.\(seq)", country: country, blocked: blocked,
                   blockedBy: by, name: name)
    }

    @Test func blockedPlaceIsRed() {
        var p = NetworkPlaces()
        let live = NetLiveEvent(epoch: "e1", seq: 2, events: [
            req(1, at: t0, blocked: true, by: "malware", name: "Safari"),
            req(2, at: t0, country: "DE"),
        ])
        p.take(live, countries: countries, now: t0, random: { 0.5 })
        let us = p.places[NetworkPlaces.key(lon: -98, lat: 39)]
        let de = p.places[NetworkPlaces.key(lon: 10.4, lat: 51.1)]
        #expect(us?.isRed == true && us?.blocked.count == 1)
        #expect(de?.isRed == false && de?.blocked.isEmpty == true)
        #expect(p.onlyBlocked.places.keys.sorted() == [NetworkPlaces.key(lon: -98, lat: 39)])
        // An hour later the place is no longer red: the blocked time fell out of the last hour.
        p.prune(now: t0.addingTimeInterval(3599))
        #expect(p.places[NetworkPlaces.key(lon: -98, lat: 39)]?.isRed == true)
        var later = p
        later.add(NetLiveEvent(epoch: "e1", seq: 3, events: [req(3, at: t0.addingTimeInterval(3000))]),
                  countries: countries, first: false, now: t0.addingTimeInterval(3601), random: { 0.5 })
        #expect(later.places[NetworkPlaces.key(lon: -98, lat: 39)]?.isRed == false)
    }

    @Test func blockedItemsNewestFirstAtMostFive() {
        var p = NetworkPlaces()
        // The first answer: the list of blocked requests fills the place too, with the app's name it carries.
        let blocked = (1...7).reversed().map { i in
            req(i, at: t0.addingTimeInterval(Double(i)), blocked: true, by: i == 7 ? nil : "rule\(i)",
                host: i == 7 ? "seven.example" : nil, name: "App\(i)")
        }
        p.take(NetLiveEvent(epoch: "e1", seq: 7, blocked: blocked), countries: countries,
               now: t0.addingTimeInterval(10), random: { 0.5 })
        let place = p.places[NetworkPlaces.key(lon: -98, lat: 39)]
        let at = { (i: Int) in self.t0.addingTimeInterval(Double(i)) }
        #expect(place?.blockedItems == [
            NetBlockedItem(what: "seven.example", app: "App7", at: at(7)),
            NetBlockedItem(what: "203.0.113.6", app: "App6", at: at(6)),
            NetBlockedItem(what: "203.0.113.5", app: "App5", at: at(5)),
            NetBlockedItem(what: "203.0.113.4", app: "App4", at: at(4)),
            NetBlockedItem(what: "203.0.113.3", app: "App3", at: at(3)),
        ], "the host, else the address; never the rule")
        #expect(place?.blocked.count == 7)
        let t = t0
        #expect(NetworkText.blockedItem(NetBlockedItem(what: "ads.example", app: "Safari", at: t)) == "ads.example · Safari")
        #expect(NetworkText.blockedItem(NetBlockedItem(what: "ads.example", app: "", at: t)) == "ads.example")
    }

    @Test func blockedWhatIsHostElseAddressAndByIsApart() {
        let list = req(1, at: t0, blocked: true, by: "ads.example (malware)", host: "ads.example")
        #expect(NetworkPlaces.blockedWhat(list) == "ads.example")
        #expect(NetworkPlaces.blockedBy(list) == "ads.example (malware)")
        #expect(FirewallText.blockedBy("ads.example (malware)") == "by ads.example (malware)")
        let domain = req(2, at: t0, blocked: true, by: "ads.example", host: "ads.example")
        #expect(NetworkPlaces.blockedBy(domain) == nil, "the same as what: not shown twice")
        let address = req(3, at: t0, blocked: true, by: "203.0.113.3")
        #expect(NetworkPlaces.blockedWhat(address) == "203.0.113.3" && NetworkPlaces.blockedBy(address) == nil)
        let country = req(4, at: t0, blocked: true, by: "RU")
        #expect(NetworkPlaces.blockedWhat(country) == "203.0.113.4" && NetworkPlaces.blockedBy(country) == "RU")
        #expect(NetworkPlaces.blockedBy(req(5, at: t0, blocked: true)) == nil)
    }

    @Test func blockedItemsOlderThanAnHourArePruned() {
        var p = NetworkPlaces()
        p.take(NetLiveEvent(epoch: "e1", seq: 2, blocked: [
            req(2, at: t0.addingTimeInterval(1_000), blocked: true, host: "new.example", name: "A"),
            req(1, at: t0, blocked: true, host: "old.example", name: "A"),
        ]), countries: countries, now: t0.addingTimeInterval(1_100), random: { 0.5 })
        let key = NetworkPlaces.key(lon: -98, lat: 39)
        #expect(p.places[key]?.blockedItems.map(\.what) == ["new.example", "old.example"])
        p.prune(now: t0.addingTimeInterval(3_700))
        #expect(p.places[key]?.blockedItems.map(\.what) == ["new.example"], "an hour old: gone")
        #expect(p.places[key]?.blocked.count == 1)
    }

    @Test func strengthFadesToZeroAtOneHour() {
        #expect(NetworkPlaces.strength(since: 0) == 1)
        #expect(NetworkPlaces.strength(since: -5) == 1)
        #expect(abs(NetworkPlaces.strength(since: 300) - 0.575) < 1e-9)
        #expect(abs(NetworkPlaces.strength(since: 600) - 0.15) < 1e-9)
        #expect(abs(NetworkPlaces.strength(since: 2100) - 0.075) < 1e-9)
        #expect(NetworkPlaces.strength(since: 3600) == 0)
        #expect(NetworkPlaces.strength(since: 99_999) == 0)
        var last = 1.0
        for s in stride(from: 0.0, through: 4000, by: 50) {
            let v = NetworkPlaces.strength(since: s)
            #expect(v <= last && v >= 0)
            last = v
        }
    }

    @Test func placeAtZeroIsPruned() {
        var p = NetworkPlaces()
        p.take(NetLiveEvent(epoch: "e1", seq: 2, events: [req(1, at: t0), req(2, at: t0, country: "DE")]),
               countries: countries, now: t0, random: { 0.5 })
        #expect(p.places.count == 2 && p.placeAlive(at: t0.addingTimeInterval(3599)))
        p.add(NetLiveEvent(epoch: "e1", seq: 3, events: [req(3, at: t0.addingTimeInterval(1800), country: "DE")]),
              countries: countries, first: false, now: t0.addingTimeInterval(1800), random: { 0.5 })
        p.prune(now: t0.addingTimeInterval(3600))
        #expect(p.places.keys.sorted() == [NetworkPlaces.key(lon: 10.4, lat: 51.1)], "the US place reached 0")
        p.prune(now: t0.addingTimeInterval(5400))
        #expect(p.places.isEmpty && !p.placeAlive(at: t0.addingTimeInterval(5400)))
        // A first answer with only requests older than an hour leaves no place.
        var old = NetworkPlaces()
        old.take(NetLiveEvent(epoch: "e1", seq: 1, events: [req(1, at: t0.addingTimeInterval(-4000))]),
                 countries: countries, now: t0, random: { 0.5 })
        #expect(old.places.isEmpty)
    }

    // MARK: The icon source

    private func exists(_ paths: Set<String>) -> (String) -> Bool { { paths.contains($0) } }

    @Test func iconSourceForBundle() {
        #expect(AppIconSource.choose(path: "/Applications/Safari.app", exists: exists(["/Applications/Safari.app"]))
                == .bundle("/Applications/Safari.app"))
        #expect(AppIconSource.choose(path: "/Applications/Safari.app/", exists: exists(["/Applications/Safari.app"]))
                == .bundle("/Applications/Safari.app"))
        #expect(AppIconSource.choose(path: "/Applications/Gone.app", exists: exists([])) == .letter)
    }

    @Test func iconSourceInsideBundle() {
        let helper = "/Applications/Chat.app/Contents/Frameworks/Helper.app/Contents/MacOS/Helper"
        #expect(AppIconSource.choose(path: helper, exists: exists(["/Applications/Chat.app", helper]))
                == .bundle("/Applications/Chat.app"), "the outermost bundle")
        let daemon = "/System/Library/CoreServices/Finder.app/Contents/MacOS/Finder"
        #expect(AppIconSource.choose(path: daemon, exists: exists(["/System/Library/CoreServices/Finder.app", daemon]))
                == .bundle("/System/Library/CoreServices/Finder.app"))
    }

    @Test func iconSourceForSystemPath() {
        for p in ["/usr/libexec/trustd", "/System/Library/PrivateFrameworks/X.framework/x", "/sbin/launchd"] {
            #expect(AppIconSource.choose(path: p, exists: exists([p])) == .system, "\(p)")
        }
        #expect(AppIconSource.choose(path: "/usr/libexec/gone", exists: exists([])) == .letter)
    }

    @Test func iconSourceForOtherFile() {
        let p = "/opt/homebrew/bin/node"
        #expect(AppIconSource.choose(path: p, exists: exists([p])) == .file(p))
        #expect(AppIconSource.choose(path: "/Users/someone/bin/tool", exists: exists(["/Users/someone/bin/tool"]))
                == .file("/Users/someone/bin/tool"))
        // "/usrlocal" is not "/usr/".
        #expect(AppIconSource.choose(path: "/usrlocal/x", exists: exists(["/usrlocal/x"])) == .file("/usrlocal/x"))
    }

    @Test func iconSourceForMissingFile() {
        #expect(AppIconSource.choose(path: "/opt/gone/tool", exists: exists([])) == .letter)
        #expect(AppIconSource.choose(path: "", exists: { _ in true }) == .letter)
        #expect(AppIconSource.choose(path: "relative/tool", exists: { _ in true }) == .letter)
        #expect(AppIconSource.choose(path: "/Applications/Gone.app/Contents/MacOS/Gone", exists: exists([])) == .letter)
    }

    // MARK: The sidebar

    @Test func firewallIsUnderProtectionInSidebar() throws {
        let all = ["overview", "cleanup", "memory", "startup", "network", "firewall", "protection", "developer"]
        let layout = ModuleNames.layout(available: all)
        let protection = try #require(layout.first { $0.title == "Protection" })
        #expect(protection.ids == ["protection", "firewall"])
        #expect(ModuleNames.isSubItem("firewall", in: protection))
        #expect(!ModuleNames.isSubItem("protection", in: protection))
        #expect(ModuleNames.parent(of: "firewall") == "protection")
        let speed = try #require(layout.first { $0.title == "Speed" })
        #expect(speed.ids == ["memory", "startup", "network"], "no Firewall of its own level")
        let order = layout.flatMap(\.ids)
        #expect(order.firstIndex(of: "firewall") == order.firstIndex(of: "protection").map { $0 + 1 })
        // Without Protection it is still shown, at the level of the section, not indented.
        let alone = ModuleNames.layout(available: ["network", "firewall"])
        let section = try #require(alone.first { $0.ids.contains("firewall") })
        #expect(!ModuleNames.isSubItem("firewall", in: section))
    }
}

private func liveStep(_ seq: Int) -> Step {
    .event(.netLive(NetLiveEvent(requestID: "x", epoch: "e1", seq: seq)))
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FirewallPollerTests {
    @Test func onePollerAcrossTwoScreens() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_map", [.event(.netMap(NetMapEvent(requestID: "m", available: true, countries: [], land: [])))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: [])))])
        e.script("net_live", [liveStep(1)])
        let m = NetworkModel(client: e, now: { clock.date }, ticker: clock, history: true, random: { 0.5 })
        // The Network screen is open; the person opens the Firewall screen, and the Network screen goes after.
        m.start(for: NetworkModel.networkScreen)
        m.start(for: NetworkModel.firewallScreen)
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        #expect(e.requests.filter(\.isFwLive).count == 1, "one loop asks once")
        m.stop(for: NetworkModel.networkScreen)
        #expect(m.isRunning, "the Firewall screen still holds the loop")
        clock.advance(2)
        await waitUntil("the second round") { clock.sleepers == 1 && e.requests.filter(\.isFwLive).count == 2 }
        #expect(e.requests.filter { $0 == .netMap }.count == 1, "the map is asked once")
        m.stop(for: NetworkModel.firewallScreen)
        #expect(!m.isRunning)
        let asked = e.requests.count
        clock.advance(2)
        try? await Task.sleep(for: .milliseconds(100))
        #expect(e.requests.count == asked, "no request after the last screen went")
        // A screen that goes twice, or that never came, does not stop the other.
        m.start(for: NetworkModel.firewallScreen)
        m.stop(for: NetworkModel.networkScreen)
        #expect(m.isRunning)
        m.stop()
        #expect(!m.isRunning)
    }

    @Test func appPathByTheRequestsAppKey() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let apps = [NetLiveApp(key: "com.one.Chat", name: "Chat", path: "/Applications/Chat One.app", lastAt: clock.date),
                    NetLiveApp(key: "com.two.Chat", name: "Chat", path: "/Applications/Chat Two.app", lastAt: clock.date)]
        e.script("net_live", [.event(.netLive(NetLiveEvent(requestID: "x", epoch: "e1", seq: 1, apps: apps)))])
        let m = NetworkModel(client: e, now: { clock.date }, ticker: clock, history: true, random: { 0.5 })
        await m.refreshLive()
        #expect(m.appPath(key: "com.two.Chat") == "/Applications/Chat Two.app", "the key, not the shared name")
        #expect(m.appPath(key: "Chat") == nil && m.appPath(key: nil) == nil && m.appPath(key: "") == nil)
    }
}

private extension EngineRequest {
    var isFwLive: Bool { if case .netLive = self { return true } else { return false } }
}
