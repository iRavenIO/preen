import Foundation
import Testing
@testable import PreenKit

/// Ask and the names of a list. The engine is a script: nothing is read or changed on the Mac.
private let lists = [
    FwList(id: "malware", on: true, name: "Malware", category: "security"),
    FwList(id: "phishing", on: true, name: "Phishing", category: "security"),
    FwList(id: "trackers", on: true, name: "Trackers", category: "ads"),
    FwList(id: "gambling", on: false, name: "Gambling", category: "content"),
]

private func fwState(enabled: Bool = true, rules: [FwRule] = [], lists: [FwList] = lists) -> FwState {
    FwState(requestID: "x", enabled: enabled, active: true, rules: rules, lists: lists)
}

private func reply(_ s: FwState) -> Step { .event(.fwState(s)) }

@MainActor
private func loaded(_ s: FwState, owner: FakeOwnerCheck = FakeOwnerCheck(.approved),
                    prefs: Preferences = Preferences()) async -> (FirewallModel, ScriptedEngine) {
    let e = ScriptedEngine()
    e.script("fw_list", [reply(s)])
    let m = FirewallModel(client: e, ownerCheck: owner, lists: true, preferences: prefs)
    await m.load()
    return (m, e)
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FirewallAskTests {
    @Test func testAskDefaultsOnForContentOnly() {
        let none = FirewallAskSettings()
        #expect(FirewallAsk.isOn(name: nil, blocker: nil, category: "content", in: none))
        for c in ["security", "ads", "geography", "custom", ""] {
            #expect(!FirewallAsk.isOn(name: nil, blocker: nil, category: c, in: none), "\(c) is off")
            #expect(FirewallAsk.needsWarning(category: c))
        }
        #expect(!FirewallAsk.needsWarning(category: "content"))
        #expect(FirewallAsk.categoryKey("ads") == "cat:ads")
        #expect(FirewallAsk.nameKey("Bad.Example") == "name:bad.example")
        #expect(FirewallAsk.quietFor == 86_400)
    }

    @Test func testAskForANameHoldsForTheNamesUnderIt() {
        let s = FirewallAskSettings(ask: ["name:tracker.example": false, "name:a.b.casino.example": true])
        #expect(!FirewallAsk.isOn(name: "A.Tracker.example.", blocker: nil, category: "content", in: s))
        #expect(!FirewallAsk.isOn(name: "tracker.example", blocker: nil, category: "content", in: s))
        #expect(FirewallAsk.isOn(name: "a.b.casino.example", blocker: nil, category: "security", in: s))
        #expect(!FirewallAsk.isOn(name: "b.casino.example", blocker: nil, category: "security", in: s),
                "a choice for a name says nothing of the name above it")
        #expect(FirewallAsk.isOn(name: "othertracker.example", blocker: nil, category: "content", in: s))
        #expect(FirewallAsk.nameKey(" Bad.Example. ") == "name:bad.example")
        #expect(FirewallAsk.nameAndParents("10.2.3.4") == ["10.2.3.4"])
    }

    @Test func testDeniedNamesAreListedAndAskAgainForgetsOne() async {
        let prefs = Preferences()
        prefs.firewallAsk = FirewallAskSettings(ask: ["name:b.example": false, "name:a.example": false,
                                                      "name:c.example": true, "cat:ads": false],
                                                quiet: ["a.example": 9_999_999_999])
        let (m, _) = await loaded(fwState(), prefs: prefs)
        #expect(m.deniedNames == ["a.example", "b.example"])
        m.askAgain("A.example")
        #expect(m.deniedNames == ["b.example"])
        #expect(prefs.firewallAsk.quiet.isEmpty)
        #expect(prefs.firewallAsk.ask["cat:ads"] == false)
    }

    @Test func testAskActiveForOneNameAlone() async {
        let prefs = Preferences()
        prefs.firewallAsk = FirewallAskSettings(ask: ["cat:content": false])
        let (m, _) = await loaded(fwState(), prefs: prefs)
        #expect(!m.askActive)
        m.setAsk(FirewallAsk.nameKey("bad.example"), on: true)
        #expect(m.askActive)
    }

    @Test func testAskNarrowestLevelWins() {
        var s = FirewallAskSettings()
        s.ask["cat:security"] = true
        #expect(FirewallAsk.isOn(name: "a.example", blocker: "list:malware", category: "security", in: s))
        s.ask["list:malware"] = false
        #expect(!FirewallAsk.isOn(name: "a.example", blocker: "list:malware", category: "security", in: s))
        #expect(FirewallAsk.isOn(name: "a.example", blocker: "list:phishing", category: "security", in: s))
        s.ask["name:a.example"] = true
        #expect(FirewallAsk.isOn(name: "A.Example", blocker: "list:malware", category: "security", in: s))
        s.ask["cat:content"] = false
        #expect(!FirewallAsk.isOn(name: nil, blocker: nil, category: "content", in: s))
        s.ask["rule:7"] = true
        #expect(FirewallAsk.isOn(name: nil, blocker: "rule:7", category: "custom", in: s))
    }

    @Test func testAskCategoryChangeClearsItsLists() async {
        let (m, _) = await loaded(fwState())
        m.setAsk("list:malware", on: true)
        m.setAsk("list:trackers", on: true)
        m.setAsk(FirewallAsk.nameKey("evil.example"), on: true)
        #expect(m.askOn(list: lists[0]))
        m.setAsk(FirewallAsk.categoryKey("security"), on: false)
        let s = m.preferences.firewallAsk
        #expect(s.ask["list:malware"] == nil, "the category decides for its lists")
        #expect(s.ask["list:trackers"] == true, "another category's list is kept")
        #expect(s.ask["name:evil.example"] == true, "names are left alone")
        #expect(!m.askOn(list: lists[0]))
        m.setAsk("list:malware", on: true)
        #expect(m.preferences.firewallAsk.ask["name:evil.example"] == true, "a list leaves names alone")
        #expect(m.askOn(name: "evil.example", list: lists[1]))
    }

    @Test func testAskSettingsSurviveBadJSON() {
        let store = MemoryPreferenceStore()
        store.set("{not json", forKey: Preferences.firewallAskKey)
        let bad = Preferences(store: store)
        #expect(bad.firewallAsk == FirewallAskSettings())
        var told = 0
        bad.addAskObserver { told += 1 }
        var devTold = 0
        bad.addObserver { devTold += 1 }
        bad.firewallAsk = FirewallAskSettings(ask: ["cat:ads": true], quiet: ["a.example": 5])
        #expect(told == 1)
        #expect(devTold == 0, "a developer mode observer is not told")
        let again = Preferences(store: store)
        #expect(again.firewallAsk.ask == ["cat:ads": true])
        #expect(again.firewallAsk.quiet == ["a.example": 5])
        #expect(Preferences().firewallAsk == FirewallAskSettings())
    }

    @Test func testQuietPrunesPastEntries() {
        let now = Date(timeIntervalSince1970: 1_000)
        let s = FirewallAskSettings(quiet: ["old.example": 999, "new.example": 1_001, "edge.example": 1_000])
        #expect(FirewallAsk.isQuiet(name: "new.example", now: now, in: s))
        #expect(!FirewallAsk.isQuiet(name: "old.example", now: now, in: s))
        #expect(!FirewallAsk.isQuiet(name: "edge.example", now: now, in: s))
        #expect(!FirewallAsk.isQuiet(name: "other.example", now: now, in: s))
        #expect(FirewallAsk.pruned(s, now: now).quiet == ["new.example": 1_001])
    }

    @Test func testNameBlockedReadsLastingAllowRuleOnly() async {
        let rules = [
            FwRule(id: "1", action: "allow", kind: "domain", value: "lasting.example"),
            FwRule(id: "2", action: "allow", kind: "domain", value: "timed.example", until: 2_000_000_000),
            FwRule(id: "3", action: "allow", kind: "domain", value: "off.example", off: true),
            FwRule(id: "4", action: "block", kind: "domain", value: "block.example"),
            FwRule(id: "5", action: "allow", kind: "host", value: "host.example"),
        ]
        let (m, _) = await loaded(fwState(rules: rules))
        #expect(!m.nameBlocked("lasting.example"))
        #expect(!m.nameBlocked("Lasting.Example"))
        #expect(m.nameBlocked("timed.example"), "a timed rule does not count")
        #expect(m.nameBlocked("off.example"), "a rule that is off does not count")
        #expect(m.nameBlocked("block.example"))
        #expect(m.nameBlocked("host.example"), "only the kind domain")
        #expect(m.nameBlocked("none.example"))
    }

    @Test func testSetNameBlockedOffAddsAllowRuleAfterOwnerCheck() async {
        let after = fwState(rules: [FwRule(id: "9", action: "allow", kind: "domain", value: "evil.example")])
        let owner = FakeOwnerCheck(.approved)
        let (m, e) = await loaded(fwState(), owner: owner)
        e.script("fw_change", [reply(after)])
        #expect(await m.setNameBlocked("evil.example", on: false, in: lists[0]) == .done)
        #expect(owner.reasons == [OwnerText.firewallAdd], "the owner check of Add Rule…")
        let sent = FwNewRule(action: "allow", kind: "domain", value: "evil.example", direction: "out",
                             note: "Allowed from the list Malware")
        #expect(e.requests.last == .fwChange(change: "add", rule: sent, ruleID: nil))
        #expect(!m.nameBlocked("evil.example"))
    }

    @Test func testSetNameBlockedNotApprovedChangesNothing() async {
        let (m, e) = await loaded(fwState(), owner: FakeOwnerCheck(.cancelled))
        #expect(await m.setNameBlocked("evil.example", on: false, in: lists[0])
            == .notApproved(OwnerCheckResult.cancelled.line!))
        #expect(e.requests == [.fwList], "nothing was sent")
        #expect(m.nameBlocked("evil.example"))
        #expect(m.preferences.firewallAsk == FirewallAskSettings(), "no setting changed either")
    }

    @Test func testSetNameBlockedOnRemovesTheRule() async {
        let rules = [FwRule(id: "9", action: "allow", kind: "domain", value: "evil.example"),
                     FwRule(id: "10", action: "allow", kind: "domain", value: "Evil.example"),
                     FwRule(id: "11", action: "allow", kind: "domain", value: "evil.example", until: 2_000_000_000)]
        let owner = FakeOwnerCheck(.approved)
        let (m, e) = await loaded(fwState(rules: rules), owner: owner)
        e.script("fw_change", [reply(fwState(rules: [rules[2]]))])
        #expect(await m.setNameBlocked("evil.example", on: true, in: lists[0]) == .done)
        #expect(owner.asked == 1, "one owner check for every such rule")
        #expect(e.requests.dropFirst() == [.fwChange(change: "remove", rule: nil, ruleID: "9"),
                                           .fwChange(change: "remove", rule: nil, ruleID: "10")],
                "the timed allow is left alone")
        #expect(m.nameBlocked("evil.example"))
    }

    @Test func testSearchListDecodesReply() async throws {
        let line = #"{"type":"fw_list_found","request_id":"s1","list":"malware","count":12400,"matched":2,"names":["a.example","b.example"]}"#
        let ev = try EngineEvent.decode(line: Data(line.utf8))
        guard case .fwListFound(let f) = ev else { Issue.record("not fw_list_found: \(ev)"); return }
        #expect(f == FwListFound(requestID: "s1", list: "malware", count: 12_400, matched: 2,
                                 names: ["a.example", "b.example"]))
        #expect(ev.isTerminal)
        let wire = try EngineRequest.fwListSearch(id: "malware", query: "Bad").encoded(id: "1")
        #expect(String(decoding: wire, as: UTF8.self)
            == #"{"id":"malware","query":"bad","request_id":"1","type":"fw_list_search"}"#)
        let paged = try EngineRequest.fwListSearch(id: "malware", query: "a", offset: 200).encoded(id: "2")
        #expect(String(decoding: paged, as: UTF8.self)
            == #"{"id":"malware","offset":200,"query":"a","request_id":"2","type":"fw_list_search"}"#)
        #expect(f.offset == 0, "a missing offset is 0")
        let second = #"{"type":"fw_list_found","request_id":"s2","list":"malware","count":12400,"matched":450,"offset":200,"names":["c.example"]}"#
        guard case .fwListFound(let g) = try EngineEvent.decode(line: Data(second.utf8)) else { Issue.record("not found"); return }
        #expect(g.offset == 200 && g.names == ["c.example"])

        let (m, e) = await loaded(fwState())
        e.script("fw_list_search", [.event(.fwListFound(f))])
        #expect(try await m.searchList(id: "malware", query: "a").get() == f)
        #expect(e.requests.last == .fwListSearch(id: "malware", query: "a"))
        _ = await m.searchList(id: "malware", query: "a", offset: 400)
        #expect(e.requests.last == .fwListSearch(id: "malware", query: "a", offset: 400))
        e.script("fw_list_search", [.event(.error(ErrorEvent(requestID: "x", code: "bad-request", message: "No such list.")))])
        guard case .failure(let w) = await m.searchList(id: "nope", query: "") else { Issue.record("not a failure"); return }
        #expect(w.text == "No such list.")
    }

    @Test func testAskActiveNeedsFirewallOn() async {
        let (off, _) = await loaded(fwState(enabled: false, lists: lists + [FwList(id: "adult", on: true, category: "content")]))
        #expect(!off.askActive, "the firewall is off")
        let (m, _) = await loaded(fwState())
        #expect(!m.askActive, "the only Content list is off")
        m.setAsk("list:trackers", on: true)
        #expect(m.askActive)
        m.setAsk("cat:ads", on: false)
        #expect(!m.askActive)
        let (c, _) = await loaded(fwState(lists: lists + [FwList(id: "adult", on: true, category: "content")]))
        #expect(c.askActive, "Content asks by default")
        let rule = FwRule(id: "r1", kind: "domain", value: "x.example")
        let (r, _) = await loaded(fwState(rules: [rule], lists: []))
        #expect(!r.askActive)
        r.setAsk(FirewallAsk.ruleKey("r1"), on: true)
        #expect(r.askActive)
    }

    // MARK: Group Ask

    private func askList(_ id: String, _ category: String, on: Bool = true, available: Bool = true,
                         action: String = "block") -> FwList {
        FwList(id: id, on: on, available: available, name: id, domains: 10, category: category, action: action)
    }

    @Test func groupAskStateFollowsCategoryDefault() {
        let none = FirewallAskSettings()
        let content = FwListGroup(category: "content", heading: "Content", lists: [askList("social", "content")])
        let security = FwListGroup(category: "security", heading: "Security", lists: [askList("malware", "security")])
        #expect(FirewallAsk.groupAskState(content, in: none) == .on, "Content asks by default")
        #expect(FirewallAsk.groupAskState(security, in: none) == .off)
        let rules = FwListGroup(category: "custom", heading: "Custom", lists: [],
                                rules: [FwRule(id: "r1", kind: "domain", value: "a.example")])
        #expect(FirewallAsk.groupAskState(rules, in: none) == .off)
        #expect(FirewallAsk.groupAskState(rules, in: FirewallAskSettings(ask: ["cat:custom": true])) == .on)
    }

    @Test func groupAskStateMixedWhenOneListDiffers() {
        let g = FwListGroup(category: "security", heading: "Security",
                            lists: [askList("malware", "security"), askList("phishing", "security")])
        let s = FirewallAskSettings(ask: ["list:malware": true])
        #expect(FirewallAsk.groupAskState(g, in: s) == .mixed)
        let all = FirewallAskSettings(ask: ["cat:security": true, "list:phishing": false])
        #expect(FirewallAsk.groupAskState(g, in: all) == .mixed)
        #expect(FirewallAsk.groupAskState(g, in: FirewallAskSettings(ask: ["cat:security": true])) == .on)
        // A choice for one name does not count.
        #expect(FirewallAsk.groupAskState(g, in: FirewallAskSettings(ask: ["name:a.example": true])) == .off)
    }

    @Test func groupAskStateIgnoresOffAndGeographyRows() {
        let s = FirewallAskSettings(ask: ["list:malware": true])
        let g = FwListGroup(category: "security", heading: "Security", lists: [
            askList("malware", "security"), askList("phishing", "security", on: false),
            askList("cryptomining", "security", available: false), askList("ok", "security", action: "allow"),
        ], rules: [FwRule(id: "r1", kind: "domain", value: "a.example", off: true),
                   FwRule(id: "r2", action: "allow", kind: "domain", value: "b.example")])
        #expect(FirewallAsk.groupAskState(g, in: s) == .on, "off, missing, allow rows and off rules do not count")
        let geo = FwListGroup(category: "geography", heading: "Geography",
                              lists: [askList("geo-kp", "geography")])
        #expect(FirewallAsk.groupAskState(geo, in: FirewallAskSettings(ask: ["cat:geography": true])) == .off,
                "a geography list offers no Ask")
        #expect(!FirewallAsk.offersAsk(geo))
    }

    @Test func settingGroupClearsListAndRuleKeysKeepsNames() {
        let s = FirewallAskSettings(ask: ["list:malware": false, "list:trackers": true, "rule:r1": true,
                                          "name:a.example": false, "cat:security": false],
                                    quiet: ["b.example": 99])
        let out = FirewallAsk.settingGroup(s, category: "security",
                                           lists: [askList("malware", "security"), askList("phishing", "security")],
                                           ruleIDs: ["r1"], on: true)
        #expect(out.ask == ["cat:security": true, "list:trackers": true, "name:a.example": false])
        #expect(out.quiet == s.quiet)
        let off = FirewallAsk.settingGroup(out, category: "security", lists: [askList("malware", "security")],
                                           ruleIDs: [], on: false)
        #expect(off.ask["cat:security"] == false && off.ask["name:a.example"] == false)
    }

    @Test func groupAskFollowsAListOfAnotherCategory() {
        // The group is "Other lists" (category ""), the list's own category is "content": rows resolve by the own one.
        let g = FwListGroup(category: "", heading: "Other lists", lists: [askList("odd", "content")])
        #expect(FirewallAsk.groupAskState(g, in: FirewallAskSettings()) == .on, "content asks by default")
        let off = FirewallAsk.settingGroup(FirewallAskSettings(), category: "", lists: g.lists, ruleIDs: [], on: false)
        #expect(off.ask["list:odd"] == false)
        #expect(FirewallAsk.groupAskState(g, in: off) == .off)
        let on = FirewallAsk.settingGroup(off, category: "", lists: g.lists, ruleIDs: [], on: true)
        #expect(FirewallAsk.groupAskState(g, in: on) == .on)
    }
}
