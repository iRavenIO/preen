import Foundation
import Testing
@testable import PreenKit

private let t0 = Date(timeIntervalSince1970: 1_764_600_000)

private func request(_ seq: Int, host: String = "example.org") -> NetRequest {
    NetRequest(seq: seq, at: t0, host: host, ip: "93.184.216.34", country: "US", countryName: "United States")
}

private func app(_ key: String, bundle: String? = nil) -> NetLiveApp {
    NetLiveApp(key: key, name: key, bundleID: bundle, lastAt: t0, requests: 1, recent: [request(1)])
}

private func live(_ seq: Int, epoch: String = "e1", apps: [NetLiveApp] = [], events: [NetRequest] = []) -> Step {
    .event(.netLive(NetLiveEvent(requestID: "x", epoch: epoch, seq: seq, since: t0, totalIn: 10, totalOut: 5,
                                 apps: apps, events: events)))
}

private func page(_ seqs: ClosedRange<Int>, next: String) -> Step {
    .event(.netHistory(NetHistoryEvent(requestID: "x", requests: seqs.reversed().map { request($0) }, next: next)))
}

private func fwState(_ rules: [FwRule]) -> Step {
    .event(.fwState(FwState(requestID: "x", enabled: true, active: true, rules: rules, lists: [])))
}

private let safari = app("com.apple.Safari", bundle: "com.apple.Safari")
private let cutRule = FwRule(id: "00000000000000aa", action: "block", kind: "app", value: "",
                             direction: "both", app: FwApp(bundleID: "com.apple.Safari", name: "Safari"))

@MainActor
private func model(_ e: ScriptedEngine, clock: MemoryClock, history: Bool = true) -> NetworkModel {
    let m = NetworkModel(client: e, now: { clock.date }, ticker: clock, history: history, random: { 0.5 })
    // Clear History asks who the person is: no test may reach the real check.
    m.ownerCheck = FakeOwnerCheck(.approved)
    return m
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct NetworkLiveModelTests {
    @Test func pollsWithLastSeq() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_map", [.event(.netMap(NetMapEvent(requestID: "m", available: true, countries: [], land: [])))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: [])))])
        e.scriptEach("net_live", [[live(7)], [live(9)], [live(3, epoch: "e2")], [live(4, epoch: "e2")]])
        let m = model(e, clock: clock)
        m.start()
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        for n in 2...4 {
            clock.advance(2)
            await waitUntil("round \(n)") { clock.sleepers == 1 && e.requests.filter(\.isLive).count == n }
        }
        m.stop()
        // After the last seq; a new epoch starts again from 0.
        #expect(e.requests.filter(\.isLive) == [.netLive(after: 0), .netLive(after: 7), .netLive(after: 9),
                                                  .netLive(after: 0)])
        #expect(e.requests.contains(.netSnapshot), "the snapshot is still asked")
        #expect(m.places.epoch == "e2" && m.places.after == 4)
    }

    @Test func withoutTheCapabilityNoHistoryIsAsked() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("net_map", [.event(.netMap(NetMapEvent(requestID: "m", available: true, countries: [], land: [])))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: [])))])
        e.script("net_live", [live(1)])
        let m = model(e, clock: clock, history: false)
        m.start()
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the second list") { e.requests.filter { $0 == .netSnapshot }.count == 2 && clock.sleepers == 1 }
        m.stop()
        await m.refreshLive()
        m.askClear()
        await m.confirmClear()
        #expect(!e.requests.contains { $0.isLive || $0 == .netHistoryClear })
        #expect(m.live == nil && m.recordingLine == nil && !m.clearAsked)
    }

    @Test func appsKeepEngineOrder() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_live", [[live(2, apps: [app("b"), app("a"), app("c")])],
                                  [live(3, apps: [app("c"), app("b"), app("a")])]])
        let m = model(e, clock: clock)
        await m.refreshLive()
        #expect(m.order == ["b", "a", "c"])
        await m.refreshLive()
        #expect(m.order == ["c", "b", "a"])
    }

    @Test func historyPagesWithCursor() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_history", [[page(201...400, next: "c-201")], [page(1...200, next: "")]])
        let m = model(e, clock: clock)
        await m.openHistory(safari)
        #expect(m.sheet?.rows.count == 200 && m.sheet?.more == true)
        await m.loadMoreHistory()
        #expect(m.sheet?.rows.count == 400 && m.sheet?.more == false)
        #expect(m.sheet?.rows.first?.seq == 400 && m.sheet?.rows.last?.seq == 1)
        // No page past the end.
        await m.loadMoreHistory()
        #expect(e.requests == [.netHistory(app: "com.apple.Safari", before: "", limit: 200),
                               .netHistory(app: "com.apple.Safari", before: "c-201", limit: 200)])
        m.closeHistory()
        #expect(m.sheet == nil)
    }

    @Test func historyFailedPageAsksAgainOnlyFromShowMore() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let failure: Step = .event(.error(ErrorEvent(requestID: "x", code: "engine-error", message: "No answer.")))
        e.scriptEach("net_history", [[page(201...400, next: "c-201")], [failure], [page(1...200, next: "")]])
        let m = model(e, clock: clock)
        await m.openHistory(safari)
        await m.loadMoreHistory()
        #expect(m.sheet?.failed == "No answer." && m.sheet?.rows.count == 200 && m.sheet?.next == "c-201")
        // The last row appearing again asks nothing after a failure.
        await m.loadMoreHistory()
        #expect(e.requests.count == 2)
        await m.retryMoreHistory()
        // The retry starts the history again from the first page.
        #expect(m.sheet?.failed == nil && m.sheet?.rows.count == 200 && m.sheet?.more == false)
        #expect(e.requests.last == .netHistory(app: "com.apple.Safari", before: "", limit: 200))
        // Nothing to ask again once there is no failure.
        await m.retryMoreHistory()
        #expect(e.requests.count == 3)
    }

    @Test func clearAsksFirstAndSendsOnce() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_live", [[live(5, apps: [safari], events: [request(5)])]])
        e.script("net_history_clear", [live(0, epoch: "e1")])
        let m = model(e, clock: clock)
        await m.refreshLive()
        #expect(m.apps.count == 1)
        m.askClear()
        #expect(m.clearAsked && !e.requests.contains(.netHistoryClear), "nothing is sent before the yes")
        m.cancelClear()
        await m.confirmClear()
        #expect(!e.requests.contains(.netHistoryClear), "a cancelled question sends nothing")
        m.askClear()
        await m.confirmClear()
        await m.confirmClear()
        #expect(e.requests.filter { $0 == .netHistoryClear }.count == 1)
        #expect(m.apps.isEmpty && m.places.places.isEmpty && m.places.after == 0 && !m.clearAsked)
    }

    @Test func internetSwitchOffAddsAppRule() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("fw_list", [fwState([])])
        e.script("fw_change", [fwState([cutRule])])
        let owner = FakeOwnerCheck(.approved)
        let fw = FirewallModel(client: e, ownerCheck: owner)
        await fw.load()
        let m = model(e, clock: clock)
        #expect(NetworkModel.internetShown(safari, firewall: fw))
        #expect(!NetworkModel.internetShown(app("curl"), firewall: fw), "no switch without a bundle id")
        #expect(NetworkModel.internetOn(safari, firewall: fw))
        #expect(await m.setInternet(false, for: safari, firewall: fw) == .done)
        let want = FwNewRule(action: "block", kind: "app", value: "", direction: "both",
                             app: FwApp(bundleID: "com.apple.Safari", name: "com.apple.Safari"))
        #expect(e.requests.last == .fwChange(change: "add", rule: want, ruleID: nil))
        #expect(owner.reasons.count == 1)
        #expect(!NetworkModel.internetOn(safari, firewall: fw))
        #expect(m.internetLine(safari, firewall: fw) == NetworkText.cutOff)
    }

    @Test func internetSwitchOnRemovesTheRule() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("fw_list", [fwState([cutRule])])
        e.script("fw_change", [fwState([])])
        let fw = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        await fw.load()
        let m = model(e, clock: clock)
        #expect(!NetworkModel.internetOn(safari, firewall: fw))
        #expect(await m.setInternet(true, for: safari, firewall: fw) == .done)
        #expect(e.requests.last == .fwChange(change: "remove", rule: nil, ruleID: "00000000000000aa"))
        #expect(NetworkModel.internetOn(safari, firewall: fw))
        #expect(m.internetLine(safari, firewall: fw) == nil)
    }

    @Test func switchShowsRealStateAfterRefusal() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.script("fw_list", [fwState([])])
        e.script("fw_change", [.event(.error(ErrorEvent(requestID: "x", code: "bad-request", message: "Not now.")))])
        // A refused owner check: nothing is sent, the switch stays on.
        let refused = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.cancelled))
        await refused.load()
        let m = model(e, clock: clock)
        #expect(await m.setInternet(false, for: safari, firewall: refused) == .notApproved(OwnerText.notApproved))
        #expect(NetworkModel.internetOn(safari, firewall: refused))
        #expect(!e.requests.contains { if case .fwChange = $0 { return true } else { return false } })
        #expect(m.internetLine(safari, firewall: refused) == OwnerText.notApproved)
        // A refusal from the engine: the switch stays on and its words are shown.
        let fw = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        await fw.load()
        #expect(await m.setInternet(false, for: safari, firewall: fw) == .badRequest("Not now."))
        #expect(NetworkModel.internetOn(safari, firewall: fw))
        #expect(m.internetLine(safari, firewall: fw) == "Not now.")
        // A rule that is not carried out never says "cut off".
        let idle = FwRule(id: "00000000000000bb", action: "block", kind: "app", value: "",
                          direction: "both", app: FwApp(bundleID: "com.apple.Safari", name: "Safari"), enforced: false)
        e.script("fw_list", [fwState([idle])])
        let other = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        await other.load()
        let fresh = model(e, clock: clock)
        #expect(!NetworkModel.internetOn(safari, firewall: other))
        #expect(fresh.internetLine(safari, firewall: other) == FirewallText.needsFilter)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct InternetSwitchTests {
    private func rule(_ id: String, _ direction: String = "both", off: Bool = false) -> FwRule {
        FwRule(id: id, action: "block", kind: "app", value: "", direction: direction,
               app: FwApp(bundleID: "com.apple.Safari", name: "Safari"), off: off)
    }

    private func rig(_ rules: [FwRule]) async -> (ScriptedEngine, FirewallModel, FakeOwnerCheck, NetworkModel) {
        let e = ScriptedEngine()
        e.script("fw_list", [fwState(rules)])
        e.script("fw_change", [fwState([])])
        e.script("fw_rule_set", [fwState([rule("a")])])
        let owner = FakeOwnerCheck(.approved)
        let fw = FirewallModel(client: e, ownerCheck: owner, places: true)
        await fw.load()
        return (e, fw, owner, model(e, clock: MemoryClock()))
    }

    private func sent(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0 != .fwList } }

    @Test func aRuleThatIsOffBlocksNothingAndIsNotRemoved() async {
        let (e, fw, _, m) = await rig([rule("a", off: true)])
        #expect(NetworkModel.internetOn(safari, firewall: fw) && m.internetLine(safari, firewall: fw) == nil)
        #expect(await m.setInternet(true, for: safari, firewall: fw) == .done)
        #expect(sent(e).isEmpty)
        #expect(await m.setInternet(false, for: safari, firewall: fw) == .done)
        #expect(sent(e) == [.fwRuleSet(id: "a", on: true)])
        #expect(!NetworkModel.internetOn(safari, firewall: fw))
    }

    @Test func aTurnedOffRuleOfOneDirectionIsNotTheSwitchs() async {
        let (e, fw, _, m) = await rig([rule("a", "out", off: true)])
        await m.setInternet(false, for: safari, firewall: fw)
        #expect(sent(e).first?.type == "fw_change")
    }

    @Test func turningItOnRemovesEveryBlockAfterOneCheck() async {
        let (e, fw, owner, m) = await rig([rule("a", "out"), rule("b", "in"), rule("c", off: true)])
        #expect(await m.setInternet(true, for: safari, firewall: fw) == .done)
        #expect(sent(e) == [.fwChange(change: "remove", rule: nil, ruleID: "a"),
                            .fwChange(change: "remove", rule: nil, ruleID: "b")])
        #expect(owner.asked == 1)
    }

    @Test func aFailureInTheMiddleShowsTheStateAsItIs() async {
        let (e, fw, _, m) = await rig([rule("a", "out"), rule("b", "in")])
        e.scriptEach("fw_change", [[fwState([rule("b", "in")])],
                                   [.event(.error(ErrorEvent(requestID: "x", code: "bad-request", message: "Not now.")))]])
        e.script("fw_list", [fwState([rule("b", "in")])])
        #expect(await m.setInternet(true, for: safari, firewall: fw) == .badRequest("Not now."))
        #expect(fw.current?.rules.map(\.id) == ["b"])
        #expect(m.internetLine(safari, firewall: fw) == "Not now.")
    }

    @Test func theLineSaysWhatIsBlocked() async {
        let cases: [([FwRule], String)] = [
            ([rule("a")], NetworkText.cutOff), ([rule("a", "out")], NetworkText.blockedOut),
            ([rule("a", "in")], NetworkText.blockedIn), ([rule("a", "out"), rule("b", "in")], NetworkText.cutOff),
            ([rule("a", "out"), rule("b", "in", off: true)], NetworkText.blockedOut),
        ]
        for (rules, line) in cases {
            let (_, fw, _, m) = await rig(rules)
            #expect(m.internetLine(safari, firewall: fw) == line, "\(rules.map(\.direction))")
        }
    }
}

private extension EngineRequest {
    var isLive: Bool { if case .netLive = self { return true } else { return false } }
}
