import Foundation
import Testing
@testable import PreenKit

private let t0 = Date(timeIntervalSince1970: 1_800_000_000)

private func card(_ destination: String, seq: Int = 1) -> FwBlockedGroup {
    FwBlockedGroup(id: "com.example.App\u{1F}\(destination)", appKey: "com.example.App", appName: "Example",
                   destination: destination, countries: [], count: 1, newest: t0, newestSeq: seq, blockers: ["list:malware"],
                   recent: [NetRequest(seq: seq, at: t0, host: destination, ip: "203.0.113.9", direction: "outgoing",
                                       blocked: true, name: "Example", app: "com.example.App")])
}

private let noticeLists = [FwList(id: "malware", on: true, name: "Malware", category: "security")]
private func noticeState() -> FwState { FwState(requestID: "x", enabled: true, active: true, rules: [], lists: noticeLists) }

struct FirewallBlockNoticesTests {
    private func notices() -> FirewallBlockNotices {
        // The clock stands still, so at most one notice comes in a test.
        FirewallBlockNotices(now: { t0 })
    }

    @Test func testACallWithoutAStateDoesNotPrime() {
        var n = notices()
        #expect(n.take([card("old.example")], state: nil, enabled: true, firewallInFront: false).isEmpty)
        // The next call with a state is the one that primes: still nothing.
        #expect(n.take([card("old.example")], state: noticeState(), enabled: true, firewallInFront: false).isEmpty)
        #expect(n.take([card("old.example")], state: noticeState(), enabled: true, firewallInFront: false).isEmpty)
    }

    @Test func testTheFirstCallWithAStateAnnouncesNothing() {
        var n = notices()
        #expect(n.take([card("a.example"), card("b.example")], state: noticeState(), enabled: true, firewallInFront: false).isEmpty)
    }

    @Test func testOldBlocksAreNotAnnouncedAfterAnEmptyFirstRead() {
        var n = notices()
        #expect(n.take([], state: nil, enabled: true, firewallInFront: false).isEmpty)
        // The blocked requests were not read yet: the old card must not count as new later.
        #expect(n.take([], state: noticeState(), enabled: true, firewallInFront: false, loaded: false).isEmpty)
        #expect(n.take([card("old.example")], state: noticeState(), enabled: true, firewallInFront: false).isEmpty,
                "the first read that holds data primes")
        #expect(n.take([card("old.example")], state: noticeState(), enabled: true, firewallInFront: false).isEmpty)
    }

    @Test func testANewBlockAfterPrimingIsAnnouncedOnce() {
        var n = notices()
        _ = n.take([card("old.example")], state: noticeState(), enabled: true, firewallInFront: false)
        let fresh = card("new.example", seq: 2)
        let out = n.take([fresh, card("old.example")], state: noticeState(), enabled: true, firewallInFront: false)
        #expect(out.map(\.groupID) == [fresh.id])
        #expect(n.take([fresh, card("old.example")], state: noticeState(), enabled: true, firewallInFront: false).isEmpty)
    }

    @Test func testSeenHoldsOnlyTheIdsStillListed() {
        var n = notices()
        _ = n.take([card("a.example")], state: noticeState(), enabled: true, firewallInFront: false)
        for i in 0..<50 {
            _ = n.take([card("h\(i).example", seq: i + 2)], state: noticeState(), enabled: false, firewallInFront: false)
        }
        #expect(n.seenCount == 1)
    }

    @Test func testABlockThatLeftAndCameBackIsAnnouncedAgain() {
        var n = FirewallBlockNotices(now: { Date() })
        _ = n.take([card("a.example")], state: noticeState(), enabled: true, firewallInFront: false)
        _ = n.take([], state: noticeState(), enabled: true, firewallInFront: false)
        let back = n.take([card("a.example", seq: 5)], state: noticeState(), enabled: true, firewallInFront: false)
        #expect(back.count == 1)
    }
}
