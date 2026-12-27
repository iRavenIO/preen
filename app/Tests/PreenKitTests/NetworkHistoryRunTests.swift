import Foundation
import Testing
@testable import PreenKit

private let t0 = Date(timeIntervalSince1970: 1_764_600_000)

private func request(_ seq: Int) -> NetRequest {
    NetRequest(seq: seq, at: t0, host: "example.org", ip: "93.184.216.34", country: "US", countryName: "United States")
}

private func app(_ key: String) -> NetLiveApp {
    NetLiveApp(key: key, name: key, bundleID: nil, lastAt: t0, requests: 1, recent: [request(1)])
}

private func page(_ seqs: [Int], next: String) -> Step {
    .event(.netHistory(NetHistoryEvent(requestID: "x", requests: seqs.reversed().map { request($0) }, next: next)))
}

private func pageEvent(_ seqs: [Int], next: String) -> EngineEvent {
    .netHistory(NetHistoryEvent(requestID: "x", requests: seqs.reversed().map { request($0) }, next: next))
}

private func live(_ seq: Int, epoch: String = "e1") -> Step {
    .event(.netLive(NetLiveEvent(requestID: "x", epoch: epoch, seq: seq, since: t0, totalIn: 10, totalOut: 5,
                                 apps: [], events: [])))
}

private func snapshotCount(_ e: ScriptedEngine) -> Int { e.requests.filter { $0 == .netSnapshot }.count }
private func liveCount(_ e: ScriptedEngine) -> Int { e.requests.filter { $0.type == "net_live" }.count }

@MainActor
private func make(_ e: ScriptedEngine, _ clock: MemoryClock) -> NetworkModel {
    NetworkModel(client: e, now: { clock.date }, ticker: clock, history: true, random: { 0.5 })
}

@MainActor
private func scripted() -> ScriptedEngine {
    let e = ScriptedEngine()
    e.script("net_map", [.event(.netMap(NetMapEvent(requestID: "m", available: true, countries: [], land: [])))])
    e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: [])))])
    e.script("net_live", [live(1)])
    return e
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct NetworkHistoryRunTests {
    @Test func testOpenHistoryOfTheOtherRowDoesNothing() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        let m = make(e, clock)
        await m.openHistory(app(NetworkModel.otherKey))
        #expect(m.sheet == nil)
        #expect(!e.requests.contains { if case .netHistory = $0 { return true } else { return false } })
        await m.openHistory(app("com.apple.Safari"))
        #expect(m.sheet != nil, "every other row still opens")
    }
    @Test func testTheFirewallScreenAloneAsksNoSnapshot() async {
        let e = scripted(), clock = MemoryClock()
        let m = make(e, clock)
        m.start(for: NetworkModel.firewallScreen)
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        for n in 2...3 {
            clock.advance(2)
            await waitUntil("round \(n)") { clock.sleepers == 1 && liveCount(e) == n }
        }
        m.stop()
        #expect(snapshotCount(e) == 0)
        #expect(e.requests.filter { $0.type == "net_map" }.count == 1, "the map is still loaded once")
    }

    @Test func testTheNetworkScreenAsksTheSnapshot() async {
        let e = scripted(), clock = MemoryClock()
        let m = make(e, clock)
        m.start()
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("round 2") { clock.sleepers == 1 && liveCount(e) == 2 }
        m.stop()
        #expect(snapshotCount(e) == 2)
    }

    @Test func testBothScreensAskTheSnapshotAndStopItWhenNetworkLeaves() async {
        let e = scripted(), clock = MemoryClock()
        let m = make(e, clock)
        m.start(for: NetworkModel.firewallScreen)
        await waitUntil("the first sleep") { clock.sleepers == 1 }
        #expect(snapshotCount(e) == 0)
        m.start(for: NetworkModel.networkScreen)
        clock.advance(2)
        await waitUntil("round 2") { clock.sleepers == 1 && liveCount(e) == 2 }
        #expect(snapshotCount(e) == 1, "the next turn asks the snapshot again")
        m.stop(for: NetworkModel.networkScreen)
        #expect(m.isRunning, "the Firewall screen still holds the loop")
        clock.advance(2)
        await waitUntil("round 3") { clock.sleepers == 1 && liveCount(e) == 3 }
        #expect(snapshotCount(e) == 1, "no snapshot once the Network screen left")
        m.stop()
    }
    @Test func testAnEmptyPageWithACursorReadsOn() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_history", [[page([], next: "c-1")], [page([], next: "c-2")], [page([5, 6], next: "")]])
        let m = make(e, clock)
        await m.openHistory(app("a"))
        #expect(m.sheet?.rows.count == 2 && m.sheet?.stalled == false && m.sheet?.loading == false)
        #expect(e.requests.count == 3)
        #expect(e.requests.last == .netHistory(app: "a", before: "c-2", limit: 200))
    }

    @Test func testFiveEmptyPagesStopAndOfferShowMore() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_history", (1...8).map { [page([], next: "c-\($0)")] })
        let m = make(e, clock)
        await m.openHistory(app("a"))
        #expect(e.requests.count == 5, "never more than five in a row")
        #expect(m.sheet?.stalled == true && m.sheet?.loading == false && m.sheet?.next == "c-5")
        await m.loadMoreHistory()
        #expect(e.requests.count == 5, "the last row appearing does not read on from a stall")
    }

    @Test func testShowMoreAfterEmptyPagesReadsFromTheCursor() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        var answers: [[Step]] = (1...5).map { [page([], next: "c-\($0)")] }
        answers.append([page([9], next: "")])
        e.scriptEach("net_history", answers)
        let m = make(e, clock)
        await m.openHistory(app("a"))
        await m.showMoreHistory()
        #expect(e.requests.count == 6)
        #expect(e.requests.last == .netHistory(app: "a", before: "c-5", limit: 200))
        #expect(m.sheet?.rows.map(\.seq) == [9] && m.sheet?.stalled == false && m.sheet?.more == false)
    }
    @Test func testReopeningTheSameAppDropsTheOlderRead() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_history", [[.hold], [.hold]])
        let m = make(e, clock)
        let first = Task { await m.openHistory(app("a")) }
        await waitUntil("the first read") { e.requests.count == 1 }
        let second = Task { await m.openHistory(app("a")) }
        await waitUntil("the second read") { e.requests.count == 2 }
        e.releaseHeld(at: 1, events: [pageEvent([21, 22], next: "")])
        await second.value
        e.releaseHeld(at: 0, events: [pageEvent([11, 12, 13], next: "c-9")])
        await first.value
        #expect(m.sheet?.rows.map(\.seq) == [22, 21])
        #expect(m.sheet?.next == "" && m.sheet?.loading == false)
    }

    @Test func testALateFailureOfTheOlderReadDoesNotMarkTheNewSheet() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_history", [[.hold], [.hold]])
        let m = make(e, clock)
        let first = Task { await m.openHistory(app("a")) }
        await waitUntil("the first read") { e.requests.count == 1 }
        let second = Task { await m.openHistory(app("a")) }
        await waitUntil("the second read") { e.requests.count == 2 }
        e.releaseHeld(at: 0, events: [.error(ErrorEvent(requestID: "x", code: "engine-error", message: "No answer."))])
        await first.value
        #expect(m.sheet?.failed == nil && m.sheet?.loading == true, "the late failure left the new sheet alone")
        e.releaseHeld(at: 1, events: [pageEvent([4], next: "")])
        await second.value
        #expect(m.sheet?.rows.map(\.seq) == [4] && m.sheet?.failed == nil && m.sheet?.loading == false)
    }

    private func failedPage() -> Step {
        .event(.error(ErrorEvent(requestID: "x", code: "engine-error", message: "No answer.")))
    }

    @Test func testRetryAfterAFailedLaterPageStartsFromTheFirstPage() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_history", [[page([5, 6], next: "c-1")], [failedPage()], [page([8, 9], next: "")]])
        let m = make(e, clock)
        await m.openHistory(app("a"))
        await m.loadMoreHistory()
        #expect(m.sheet?.failed != nil && m.sheet?.rows.map(\.seq) == [6, 5] && m.sheet?.next == "c-1")
        await m.retryMoreHistory()
        #expect(e.requests.count == 3)
        #expect(e.requests.last == .netHistory(app: "a", before: "", limit: 200))
        #expect(m.sheet?.rows.map(\.seq) == [9, 8], "the old rows are gone and the new rows are listed once")
        #expect(m.sheet?.failed == nil && m.sheet?.loading == false && m.sheet?.loaded == true && m.sheet?.next == "")
    }

    @Test func testRetryAfterAFailedFirstPageAsksNothing() async {
        let e = ScriptedEngine(), clock = MemoryClock()
        e.scriptEach("net_history", [[failedPage()]])
        let m = make(e, clock)
        await m.openHistory(app("a"))
        #expect(m.sheet?.failed != nil)
        await m.retryMoreHistory()
        #expect(e.requests.count == 1, "a failed first page has no cursor: this button asks nothing")
        #expect(m.sheet?.failed != nil)
    }
}
