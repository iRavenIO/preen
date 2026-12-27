import Foundation
import Testing
@testable import PreenKit

/// A name that two or more lists block, and a queued ask card that waits for its turn. Pure: no engine.
@Suite struct FirewallAskManyListsTests {
    private let t0 = Date(timeIntervalSince1970: 1_800_000_000)
    private let lists = [FwList(id: "gambling", on: true, name: "Gambling", category: "content"),
                         FwList(id: "malware", on: true, name: "Malware", category: "security"),
                         FwList(id: "trackers", on: true, name: "Trackers", category: "ads"),
                         FwList(id: "adult", on: true, name: "Adult", category: "content"),
                         FwList(id: "phishing", on: true, name: "Phishing", category: "security")]

    private func state(enabled: Bool = true) -> FwState {
        FwState(requestID: "x", enabled: enabled, active: enabled, rules: [], lists: lists)
    }

    private func group(_ blockers: [String], destination: String = "bet.example") -> FwBlockedGroup {
        FwBlockedGroup(id: "k\u{1F}\(destination)", appKey: "com.apple.Safari", appName: "Safari", destination: destination,
                       countries: [], count: 1, newest: t0, newestSeq: 1, blockers: blockers,
                       recent: [NetRequest(seq: 1, at: t0, host: destination, ip: "203.0.113.9", direction: "outgoing",
                                           blocked: true, name: "Safari", app: "com.apple.Safari")])
    }

    private func card(_ g: FwBlockedGroup) -> FwAskCard {
        FwAskCard(id: g.id, group: g, title: "t", by: "b")
    }

    @Test func aNameInTwoListsNamesBoth() {
        let two = FirewallBlockedGroups.blockerNames(group: group(["list:gambling", "list:malware"]), state: state())
        #expect(two.contains("Gambling") && two.contains("Malware") && !two.contains("more"))
        let five = FirewallBlockedGroups.blockerNames(
            group: group(["list:gambling", "list:malware", "list:trackers", "list:adult", "list:phishing"]), state: state())
        #expect(five.contains("Gambling") && five.contains("Trackers") && !five.contains("Adult"))
        #expect(five.hasSuffix(" and 2 more"))
        // The card says it with the same words.
        var cards = FirewallAskCards(now: { self.t0 })
        _ = cards.take([], state: state(), settings: FirewallAskSettings(), firewallOn: true)
        let out = cards.take([group(["list:gambling", "list:malware"])], state: state(),
                             settings: FirewallAskSettings(), firewallOn: true)
        #expect(out.first?.by == "Blocked by \(two).")
    }

    @Test func allowLiftsANameInEveryListThatBlocksIt() {
        // One allow rule for the name: the engine lets an allow rule win over every list that holds the name.
        let one = group(["list:gambling"]), two = group(["list:gambling", "list:malware"])
        let a = FirewallTimedAllow.newRule(for: one, now: t0, stop: 1)
        let b = FirewallTimedAllow.newRule(for: two, now: t0, stop: 1)
        #expect(a != nil && a == b, "the rule names the destination, not the lists")
        #expect(b?.action == "allow" && b?.kind == "domain" && b?.value == "bet.example")
    }

    @Test func theCardShowsIfOneBlockingListAsks() {
        let g = group(["list:malware", "list:gambling"])
        var offBoth = FirewallAskSettings()
        offBoth.ask[FirewallAsk.listKey("gambling")] = false
        // Malware is Security: Ask is off for it by default. Gambling is off by the person.
        #expect(!FirewallAskCards.wants(g, state: state(), settings: offBoth, now: t0))
        var oneOn = offBoth
        oneOn.ask[FirewallAsk.listKey("malware")] = true
        #expect(FirewallAskCards.wants(g, state: state(), settings: oneOn, now: t0), "one asking list is enough")
        #expect(FirewallAskCards.wants(g, state: state(), settings: FirewallAskSettings(), now: t0),
                "Gambling asks by default")
    }

    @Test func theCountdownWaitsWhenThePointerIsAlreadyOverThePanel() {
        let frame = CGRect(x: 100, y: 100, width: 300, height: 120)
        #expect(AskPointer.isOver(CGPoint(x: 150, y: 150), frame: frame))
        #expect(!AskPointer.isOver(CGPoint(x: 50, y: 150), frame: frame))
        var held = AskCountdown(length: 10)
        // A pointer that rests inside the frame holds the countdown, with no enter event.
        for _ in 0..<100 {
            let over = AskPointer.isOver(CGPoint(x: 150, y: 150), frame: frame)
            let finished = held.tick(dt: 0.25, present: true, held: over)
            #expect(!finished)
        }
        #expect(held.elapsed == 0)
        var free = AskCountdown(length: 10)
        var done = false
        for _ in 0..<40 { done = free.tick(dt: 0.25, present: true, held: AskPointer.isOver(.zero, frame: frame)) }
        #expect(done)
    }

    @Test func aQueuedCardIsDroppedWhenAskWentOff() {
        let c = card(group(["list:gambling", "list:malware"]))
        #expect(FirewallAskCards.stillWanted(c, state: state(), settings: FirewallAskSettings(), firewallOn: true, now: t0))
        var off = FirewallAskSettings()
        off.ask[FirewallAsk.listKey("gambling")] = false
        off.ask[FirewallAsk.listKey("malware")] = false
        #expect(!FirewallAskCards.stillWanted(c, state: state(), settings: off, firewallOn: true, now: t0))
        var named = FirewallAskSettings()
        named.ask[FirewallAsk.nameKey("bet.example")] = false
        #expect(!FirewallAskCards.stillWanted(c, state: state(), settings: named, firewallOn: true, now: t0))
    }

    @Test func aQueuedCardIsDroppedWhenTheFirewallWentOff() {
        let c = card(group(["list:gambling"]))
        #expect(!FirewallAskCards.stillWanted(c, state: state(enabled: false), settings: FirewallAskSettings(),
                                              firewallOn: false, now: t0))
    }
}
