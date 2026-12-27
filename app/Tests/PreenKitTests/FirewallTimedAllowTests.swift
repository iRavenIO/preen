import Foundation
import Testing
@testable import PreenKit

/// "Allow…" for a blocked destination and the blocked-site notices. The engine is a script.
private final class AllowClock: @unchecked Sendable {
    private let lock = NSLock()
    private var _date: Date
    init(_ d: Date) { _date = d }
    var date: Date {
        get { lock.withLock { _date } }
        set { lock.withLock { _date = newValue } }
    }
}

private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

private func request(_ seq: Int, host: String?, ip: String = "203.0.113.9", direction: String = "outgoing",
                     list: String? = nil, rule: String? = nil, app: String = "com.example.App") -> NetRequest {
    NetRequest(seq: seq, at: t0, host: host, ip: ip, direction: direction, blocked: true, name: "Example", app: app,
               blockedList: list, blockedRule: rule)
}

private func group(_ destination: String, seq: Int = 1, direction: String = "outgoing", blockers: [String] = ["list:malware"])
    -> FwBlockedGroup {
    FwBlockedGroup(id: "com.example.App\u{1F}\(destination)", appKey: "com.example.App", appName: "Example",
                   destination: destination, countries: [], count: 1, newest: t0, newestSeq: seq, blockers: blockers,
                   recent: [request(seq, host: destination, direction: direction)])
}

private let lists = [FwList(id: "malware", on: true, name: "Malware", category: "security"),
                     FwList(id: "trackers", on: true, name: "Trackers", category: "ads")]
private func fwState(rules: [FwRule] = []) -> FwState {
    FwState(requestID: "x", enabled: true, active: true, rules: rules, lists: lists)
}
private func reply(_ s: FwState) -> Step { .event(.fwState(s)) }

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FirewallTimedAllowTests {
    @Test func testStopsAndDefaultThirtyMinutes() {
        #expect(FirewallTimedAllow.stops.map(\.words) == ["30 minutes", "1 hour", "2 hours", "4 hours", "8 hours", "24 hours"])
        #expect(FirewallTimedAllow.stops.map(\.seconds) == [1800, 3600, 7200, 14_400, 28_800, 86_400])
        #expect(FirewallTimedAllow.startStop == 0)
        #expect(FirewallTimedAllow.until(now: t0, stop: FirewallTimedAllow.startStop) == 1_800_000_000 + 1800)
        #expect(FirewallTimedAllow.until(now: t0, stop: 99) == 1_800_000_000 + 86_400, "kept inside the stops")
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(identifier: "UTC")!
        let en = Locale(identifier: "en_US")
        // 1_800_000_000 is 2027-01-15 08:00 UTC, a Friday.
        #expect(FirewallTimedAllow.untilLine(now: t0, stop: 0, calendar: cal, locale: en)
            == "Preen allows it until 8:30\u{202F}AM, then blocks it again.")
        #expect(FirewallTimedAllow.untilLine(now: t0, stop: 5, calendar: cal, locale: en)
            == "Preen allows it until Saturday 8:00\u{202F}AM, then blocks it again.")
        #expect(FirewallTimedAllow.title("evil.example") == "Allow evil.example?")
        #expect(FirewallTimedAllow.blockedBy("Security: Malware") == "Blocked by Security: Malware.")
        #expect(FirewallTimedAllow.blockedBy(FirewallText.blockedByFirewall) == "Blocked by the firewall.")
    }

    @Test func testNewRuleDomainForHostAddressForAddress() throws {
        let host = try #require(FirewallTimedAllow.newRule(for: group("evil.example"), now: t0, stop: 1))
        #expect(host == FwNewRule(action: "allow", kind: "domain", value: "evil.example", direction: "out",
                                  note: "Allowed for a while", until: 1_800_003_600, scope: "host"))
        let v4 = try #require(FirewallTimedAllow.newRule(for: group("203.0.113.9", direction: "incoming"), now: t0, stop: 0))
        #expect(v4.kind == "ip" && v4.value == "203.0.113.9" && v4.direction == "in" && v4.action == "allow")
        let v6 = try #require(FirewallTimedAllow.newRule(for: group("2001:db8::1"), now: t0, stop: 0))
        #expect(v6.kind == "ip")
        #expect(FirewallTimedAllow.newRule(for: group("203.0.113.0/24"), now: t0, stop: 0) == nil)
        #expect(FirewallTimedAllow.newRule(for: group("Germany"), now: t0, stop: 0) == nil)
        #expect(!FirewallTimedAllow.canAllow(group("DE")))
        #expect(!FirewallTimedAllow.canAllow(group("")))
        #expect(FirewallTimedAllow.canAllow(group("a.b.example")))
        // The wire: `until` is sent above 0 only.
        let data = try JSONEncoder().encode(host)
        let obj = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(obj["until"] as? Int == 1_800_003_600)
        let plain = try JSONEncoder().encode(FwNewRule(kind: "domain", value: "a.example"))
        #expect(!String(decoding: plain, as: UTF8.self).contains("until"))
    }

    @Test func testUntilComputedAtAllow() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(fwState())])
        e.script("fw_change", [reply(fwState())])
        let clock = AllowClock(t0)
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        m.now = { clock.date }
        await m.load()
        let g = group("evil.example")
        m.openAllow(g)
        #expect(m.allowing == g)
        // The sheet stays open ten minutes before "Allow" is pressed.
        clock.date = t0.addingTimeInterval(600)
        #expect(await m.allow(g, stop: 0) == .done)
        let sent = FwNewRule(action: "allow", kind: "domain", value: "evil.example", direction: "out",
                             note: "Allowed for a while", until: 1_800_000_000 + 600 + 1800, scope: "host")
        #expect(e.requests.last == .fwChange(change: "add", rule: sent, ruleID: nil))
        #expect(m.allowing == nil, "success closes the sheet")
    }

    @Test func testAllowNeedsOwnerCheck() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(fwState())])
        e.script("fw_change", [reply(fwState())])
        let owner = FakeOwnerCheck(.approved)
        let m = FirewallModel(client: e, ownerCheck: owner)
        m.now = { t0 }
        await m.load()
        #expect(await m.allow(group("evil.example"), stop: 2) == .done)
        #expect(owner.reasons == [OwnerText.firewallAllowFor])
        #expect(OwnerText.firewallAllowFor == "allow a blocked site for a while")
    }

    @Test func testRefusedOwnerCheckAddsNothing() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(fwState())])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.cancelled))
        await m.load()
        let g = group("evil.example")
        m.openAllow(g)
        #expect(await m.allow(g, stop: 0) == .notApproved(OwnerCheckResult.cancelled.line!))
        #expect(e.requests == [.fwList], "nothing was sent")
        #expect(m.allowing == g, "the sheet stays")
    }

    @Test func testEngineRefusalShownAsLine() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(fwState())])
        e.script("fw_change", [.event(.error(ErrorEvent(requestID: "x", code: "bad-request",
                                                        message: "The end of an allow is at most 24 hours ahead.")))])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        await m.load()
        let g = group("evil.example")
        m.openAllow(g)
        #expect(await m.allow(g, stop: 5) == .badRequest("The end of an allow is at most 24 hours ahead."))
        #expect(m.line == "The end of an allow is at most 24 hours ahead.")
        #expect(m.allowing == g)
        #expect(m.state == .ready(fwState()))
    }

    @Test func testRuleDecodesUntil() throws {
        let line = #"{"type":"fw_state","request_id":"7","enabled":true,"engine":"pf","active":true,"rules":[{"id":"a","action":"allow","kind":"domain","value":"evil.example","direction":"out","note":"Allowed for a while","enforced":true,"until":1800001800},{"id":"b","action":"block","kind":"ip","value":"203.0.113.9","direction":"out","enforced":true}],"lists":[]}"#
        let e = try EngineEvent.decode(line: Data(line.utf8))
        guard case .fwState(let s) = e else { Issue.record("not fw_state"); return }
        #expect(s.rules[0].until == 1_800_001_800)
        #expect(s.rules[1].until == 0, "absent: none")
        #expect(FirewallTimedAllow.shown(s.rules, now: t0).map(\.id) == ["a", "b"])
        #expect(FirewallTimedAllow.shown(s.rules, now: t0.addingTimeInterval(1800)).map(\.id) == ["b"],
                "a rule whose time has passed is not shown")
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = TimeZone(identifier: "UTC")!
        #expect(FirewallTimedAllow.allowedUntil(s.rules[0], now: t0, calendar: cal, locale: Locale(identifier: "en_US"))
            == "Allowed until 8:30\u{202F}AM")
    }

    @Test func testNoticeSkipsAdsAndKnownGroups() {
        var n = FirewallBlockNotices(now: { t0 })
        let known = group("known.example", seq: 1)
        #expect(n.take([known], state: fwState(), enabled: true, firewallInFront: false).isEmpty,
                "groups present at the first reading are not announced")
        let ads = group("pixel.tracker.example", seq: 2, blockers: ["list:trackers"])
        let bad = group("evil.example", seq: 3)
        let out = n.take([bad, ads, known], state: fwState(), enabled: true, firewallInFront: false)
        #expect(out == [FwBlockNotice(groupID: bad.id, destination: "evil.example", title: "evil.example was blocked",
                                      body: "Security: Malware. Open Preen to allow it for a while.")])
        #expect(n.take([bad, ads, known], state: fwState(), enabled: true, firewallInFront: false).isEmpty, "once")
        let unknownBlocker = FirewallBlockNotices.body(FirewallText.blockedByFirewall)
        #expect(unknownBlocker == "Blocked by the firewall. Open Preen to allow it for a while.")
    }

    @Test func testNoticeLimitsPerDestinationAndPerMinute() {
        let clock = AllowClock(t0)
        var n = FirewallBlockNotices(now: { clock.date })
        _ = n.take([], state: fwState(), enabled: true, firewallInFront: false)
        let a1 = group("evil.example", seq: 2)
        let b = group("bad.example", seq: 1)
        #expect(n.take([b, a1], state: fwState(), enabled: true, firewallInFront: false).map(\.destination)
            == ["evil.example"], "one in a minute in all, the newest")
        clock.date = t0.addingTimeInterval(120)
        var a2 = group("evil.example", seq: 3)
        a2.id = "com.other.App\u{1F}evil.example"
        #expect(n.take([a2], state: fwState(), enabled: true, firewallInFront: false).isEmpty,
                "one per destination in an hour")
        clock.date = t0.addingTimeInterval(3700)
        var a3 = group("evil.example", seq: 4)
        a3.id = "com.third.App\u{1F}evil.example"
        #expect(n.take([a3], state: fwState(), enabled: true, firewallInFront: false).map(\.destination) == ["evil.example"])
        clock.date = t0.addingTimeInterval(3730)
        let c = group("worse.example", seq: 5)
        #expect(n.take([c], state: fwState(), enabled: true, firewallInFront: false).isEmpty, "within the minute")
    }

    @Test func testNoticeOffBySetting() async {
        var n = FirewallBlockNotices(now: { t0 })
        _ = n.take([], state: fwState(), enabled: true, firewallInFront: false)
        #expect(n.take([group("evil.example")], state: fwState(), enabled: false, firewallInFront: false).isEmpty)
        #expect(n.take([group("evil.example"), group("bad.example", seq: 2)], state: fwState(), enabled: true,
                       firewallInFront: true).isEmpty,
                "none while the Firewall screen is in front")
        #expect(n.take([group("evil.example"), group("bad.example", seq: 2)], state: fwState(), enabled: true,
                       firewallInFront: false).isEmpty, "a group not announced counts as seen")
        // The setting: on at the start, kept with the other switches, a saved value without it reads as on.
        #expect(AlertSettings().siteBlocked)
        let store = MemoryPreferenceStore()
        store.set(#"{"agentFlagged":true,"firewallStopped":true,"lowDisk":false,"memoryPressure":true,"thresholdGB":20,"threatFound":true}"#,
                  forKey: AlertSettings.storeKey)
        let old = AlertSettings.load(from: store)
        #expect(old.siteBlocked && !old.lowDisk && old.diskThresholdGB == 20, "older settings are kept")
        var s = AlertSettings(); s.siteBlocked = false
        s.save(to: store)
        #expect(!AlertSettings.load(from: store).siteBlocked)
        #expect(!s.isEnabled(.siteBlocked))
    }
}

@Suite struct FirewallTimedAllowScopeTests {
    private func json(_ r: FwNewRule) throws -> String {
        String(decoding: try JSONEncoder().encode(r), as: UTF8.self)
    }

    @Test func newRuleForAHostNameSendsScopeHost() throws {
        let r = try #require(FirewallTimedAllow.newRule(for: group("evil.example"), now: t0, stop: 1))
        #expect(try json(r).contains(#""scope":"host""#))
    }

    @Test func newRuleForAnAddressSendsNoScope() throws {
        let r = try #require(FirewallTimedAllow.newRule(for: group("203.0.113.9"), now: t0, stop: 1))
        #expect(!(try json(r)).contains("scope"))
    }
}
