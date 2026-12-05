import Foundation
import Testing
@testable import PreenKit

private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

private func req(_ seq: Int, app: String? = "com.apple.Safari", name: String? = "Safari", host: String? = nil,
                 ip: String = "203.0.113.1", by: String? = nil, list: String? = nil, rule: String? = nil,
                 country: String? = "US", countryName: String? = "United States", blocked: Bool = true) -> NetRequest {
    var r = NetRequest(seq: seq, at: t0.addingTimeInterval(TimeInterval(seq)), host: host, ip: ip, country: country,
                       countryName: countryName, blocked: blocked, blockedBy: by, name: name, app: app)
    r.blockedList = list
    r.blockedRule = rule
    return r
}

private func page(_ rs: [NetRequest], next: String = "") -> FwLogPage {
    FwLogPage(requestID: "x", requests: rs, next: next)
}

/// "Blocked" as cards (step I2): the groups by app and destination, their lines, and the log narrowed to one.
@Suite @MainActor
struct FirewallBlockedGroupsTests {
    @Test func testGroupsByAppAndDestination() {
        let rs = [
            req(1, host: "a.example", by: "a.example (malware)", list: "malware"),
            req(2, host: "a.example", by: "a.example (malware)", list: "malware"),
            req(3, app: "com.example.Chat", name: "Chat", host: "a.example", by: "a.example (malware)", list: "malware"),
            req(4, app: nil, name: nil, ip: "198.51.100.9"),
            req(5, app: "", name: nil, ip: "198.51.100.9"),
            req(6, host: "b.example", blocked: false),
        ]
        let gs = FirewallBlockedGroups.groups(from: rs, limit: nil) { $0 == "com.apple.Safari" ? "/Applications/Safari.app" : nil }
        #expect(gs.count == 3, "a request that went through is no card")
        let safari = gs.first { $0.appKey == "com.apple.Safari" }
        #expect(safari?.count == 2 && safari?.destination == "a.example")
        #expect(safari?.appPath == "/Applications/Safari.app")
        let chat = gs.first { $0.appKey == "com.example.Chat" }
        #expect(chat?.count == 1 && chat?.appName == "Chat" && chat?.appPath == "")
        let unknown = gs.first { $0.appKey == "" }
        #expect(unknown?.count == 2, "no app is its own group")
        #expect(unknown?.appName == "Unknown app" && unknown?.destination == "198.51.100.9")
    }

    @Test func testDestinationPrefersBlockedNameThenHostThenAddress() {
        #expect(FirewallBlockedGroups.destination(of: req(1, host: "ads.cdn.tracker.example", by: "tracker.example (trackers)",
                                                         list: "trackers")) == "tracker.example")
        #expect(FirewallBlockedGroups.destination(of: req(2, host: "x.example.org", by: "example.org", rule: "r1"))
                == "example.org", "a domain rule names its domain")
        #expect(FirewallBlockedGroups.destination(of: req(3, host: "h.example", ip: "203.0.113.7", by: "203.0.113.0/24",
                                                         rule: "r2")) == "h.example", "a range is no name: the host")
        #expect(FirewallBlockedGroups.destination(of: req(4, host: "h.example", by: "DE", rule: "r3")) == "h.example",
                "a country code is no name")
        #expect(FirewallBlockedGroups.destination(of: req(5, host: nil, ip: "203.0.113.8", by: "203.0.113.8")) == "203.0.113.8")
        #expect(FirewallBlockedGroups.destination(of: req(6, host: "  ", ip: "2001:db8::1", by: "2001:db8::1")) == "2001:db8::1")
    }

    @Test func testGroupCountsCountriesAndNewest() throws {
        let rs = [
            req(1, host: "a.example", country: "DE", countryName: "Germany"),
            req(2, host: "a.example", country: "US", countryName: "United States"),
            req(3, host: "a.example", country: "FR", countryName: "France"),
            req(4, host: "a.example", country: "DE", countryName: "Germany"),
            req(5, host: "a.example", country: "NL", countryName: "Netherlands"),
            req(6, host: "a.example", country: "JP", countryName: "Japan"),
            req(7, host: "a.example", country: nil, countryName: nil),
        ]
        let g = try #require(FirewallBlockedGroups.groups(from: rs).first)
        #expect(g.count == 7)
        #expect(g.countries == ["Japan", "Netherlands", "Germany", "France", "United States"], "newest first, each once")
        #expect(g.newestSeq == 7 && g.newest == t0.addingTimeInterval(7))
        #expect(g.recent.map(\.seq) == [7, 6, 5, 4, 3], "five newest")
        #expect(FirewallText.countries(g.countries) == "Japan, Netherlands, Germany and 2 more")
        #expect(FirewallText.countries(["Japan"]) == "Japan")
        #expect(FirewallBlockedGroups.summary(g, now: t0.addingTimeInterval(7 + 120))
                == "a.example · Japan, Netherlands, Germany and 2 more · 2 min ago")
        #expect(FirewallText.blockedCount(1) == "1 blocked" && FirewallText.blockedCount(7) == "7 blocked")
    }

    @Test func testGroupsNewestFirstAndLimit() {
        let rs = (1...13).map { req($0, host: "h\($0).example") } + [req(14, host: "h2.example")]
        let all = FirewallBlockedGroups.groups(from: rs.shuffled(), limit: nil)
        #expect(all.count == 13)
        #expect(all.first?.destination == "h2.example", "the group of the newest request comes first")
        #expect(all.map(\.newestSeq) == [14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 1])
        let ten = FirewallBlockedGroups.groups(from: rs)
        #expect(ten.count == 10 && ten.map(\.newestSeq) == Array(all.prefix(10).map(\.newestSeq)))
    }

    @Test func testBlockerLineForListRuleOwnAndGeography() {
        let state = FwState(rules: [FwRule(id: "r1", kind: "domain", value: "example.org")], lists: [
            FwList(id: "trackers", on: true, name: "Trackers", category: "ads"),
            FwList(id: "u-1", on: true, name: "Work blocks", category: "custom", builtin: false),
            FwList(id: "geo-kp", on: true, name: "North Korea", category: "geography", country: "KP"),
        ])
        func line(_ r: NetRequest) -> String {
            let g = FirewallBlockedGroups.groups(from: [r])[0]
            return FirewallBlockedGroups.blockerLine(group: g, state: state)
        }
        #expect(line(req(1, host: "t.example", list: "trackers")) == "Ads and trackers: Trackers")
        #expect(line(req(2, host: "w.example", list: "u-1")) == "Custom: Work blocks")
        #expect(line(req(3, host: "x.example.org", rule: "r1")) == "Custom: rule example.org")
        #expect(line(req(4, ip: "175.45.176.1", list: "geo-kp")) == "Geography: North Korea")
        #expect(line(req(5, host: "u.example")) == "Blocked by the firewall.")
        #expect(line(req(6, host: "m.example", list: "malware")) == "Security: Known malware hosts",
                "a built-in list the state does not hold is named by the catalogue")
    }

    @Test func testBlockerLineWithMoreThanOne() {
        let state = FwState(lists: [FwList(id: "malware", on: true, name: "Malware", category: "security"),
                                    FwList(id: "trackers", on: true, name: "Trackers", category: "ads")])
        let rs = [req(1, host: "a.example", list: "malware"), req(2, host: "a.example", list: "trackers"),
                  req(3, host: "a.example", list: "malware"), req(4, host: "a.example", rule: "r9"),
                  req(5, host: "a.example")]
        let g = FirewallBlockedGroups.groups(from: rs)[0]
        #expect(g.blockers == ["rule:r9", "list:malware", "list:trackers"], "newest first, each once; unknown is none")
        #expect(FirewallBlockedGroups.blockerLine(group: g, state: state) == "Custom: rule r9, and 2 more")
        #expect(g.logFilter == "", "more than one blocker: the whole log")
        let one = FirewallBlockedGroups.groups(from: [req(1, host: "a.example", list: "malware")])[0]
        #expect(one.logFilter == "list:malware")
        let rules = FirewallBlockedGroups.groups(from: [req(1, host: "a.example", rule: "r1"),
                                                        req(2, host: "a.example", rule: "r2")])[0]
        #expect(rules.logFilter == "rules")
    }

    @Test func testGroupLogKeepsOnlyItsRows() async {
        let group = FirewallBlockedGroups.groups(from: [req(1, host: "a.example", by: "a.example (malware)", list: "malware")])[0]
        let e = ScriptedEngine()
        e.scriptEach("fw_log", [
            [.event(.fwLog(page([req(9, host: "a.example", by: "a.example (malware)", list: "malware"),
                                 req(8, host: "b.example", by: "b.example (malware)", list: "malware"),
                                 req(7, app: "com.example.Chat", name: "Chat", host: "a.example", by: "a.example (malware)",
                                     list: "malware")], next: "c-7")))],
            [.event(.fwLog(page([req(6, host: "a.example", by: "a.example (malware)", list: "malware")])))],
            [.event(.fwLog(page([req(5, host: "z.example"), req(4, host: "a.example")])))],
        ])
        let fw = FirewallModel(client: e, lists: true)
        let log = fw.makeLog(group: group)
        #expect(log.filter == "list:malware" && log.group == group)
        await log.load()
        #expect(log.rows.map(\.seq) == [9], "only the group's rows")
        await log.loadMore()
        #expect(log.rows.map(\.seq) == [9, 6])
        #expect(e.requests == [.fwLog(filter: "list:malware", before: "", limit: 100),
                               .fwLog(filter: "list:malware", before: "c-7", limit: 100)])
        await log.showAll()
        #expect(log.group == nil && log.filter == "")
        #expect(log.rows.map(\.seq) == [5, 4], "Show All keeps every row")
        #expect(e.requests.last == .fwLog(filter: "", before: "", limit: 100))
    }

    @Test func testGroupLogLoadsOnThroughEmptyPages() async {
        let group = FirewallBlockedGroups.groups(from: [req(1, host: "a.example")])[0]
        let other = { (s: Int) in req(s, host: "b.example") }
        let e = ScriptedEngine()
        e.scriptEach("fw_log", (0..<7).map { i in
            [.event(.fwLog(page([other(100 - i)], next: "c-\(i)")))]
        } + [[.event(.fwLog(page([req(50, host: "a.example")])))]])
        let log = FirewallLogModel(client: e, lists: [], group: group)
        #expect(log.filter == "")
        await log.load()
        #expect(e.requests.count == 5, "at most five pages for one click")
        #expect(log.rows.isEmpty && log.next == "c-4" && log.phase == .ready, "Show More is offered again")
        await log.loadMore()
        #expect(e.requests.count == 8, "the next click reads on and stops at the page with a row")
        #expect(log.rows.map(\.seq) == [50] && log.next == "")
        #expect(e.requests[5] == .fwLog(filter: "", before: "c-4", limit: 100))
    }

    @Test func narrowedLogWithNoGroupRowShowsShowMore() async {
        let group = FirewallBlockedGroups.groups(from: [req(1, host: "a.example")])[0]
        let other = { (s: Int) in req(s, host: "b.example") }
        let e = ScriptedEngine()
        e.scriptEach("fw_log", [[.event(.fwLog(page([req(200, host: "a.example")], next: "c-a")))]]
            + (0..<12).map { i in [.event(.fwLog(page([other(100 - i)], next: "c-\(i)")))] })
        let log = FirewallLogModel(client: e, lists: [], group: group)
        await log.load()
        #expect(log.rows.map(\.seq) == [200] && !log.moreIdle)
        await log.loadMore()
        #expect(e.requests.count == 6, "five pages for one read")
        #expect(log.moreIdle && log.next == "c-4" && log.rows.map(\.seq) == [200], "only Show more reads on")
        await log.loadMore()
        #expect(e.requests.count == 11, "the button reads the next five")
        #expect(e.requests[6] == .fwLog(filter: "", before: "c-4", limit: 100))
        #expect(log.moreIdle && log.next == "c-9")
    }

    @Test func narrowedFirstReadEmptyKeepsCursor() async {
        let group = FirewallBlockedGroups.groups(from: [req(1, host: "a.example")])[0]
        let e = ScriptedEngine()
        e.scriptEach("fw_log", (0..<5).map { i in [.event(.fwLog(page([req(100 - i, host: "b.example")], next: "c-\(i)")))] })
        let log = FirewallLogModel(client: e, lists: [], group: group)
        await log.load()
        #expect(log.rows.isEmpty && log.next == "c-4" && log.moreIdle && log.phase == .ready)
        // A filter change starts again without it.
        await log.showAll()
        #expect(!log.moreIdle)
    }
}
