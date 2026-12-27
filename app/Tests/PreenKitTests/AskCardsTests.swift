import Foundation
import Testing
@testable import PreenKit

private func card(_ id: String, seq: Int) -> FwAskCard {
    let group = FwBlockedGroup(id: id, appKey: "a", appName: "A", destination: "\(id).example", countries: [], count: 1,
                               newest: Date(timeIntervalSince1970: 0), newestSeq: seq, blockers: [], recent: [])
    return FwAskCard(id: id, group: group, title: id, by: "")
}

struct AskCardsTests {
    @Test func aCardSetAsideComesBackFirstWithItsTime() {
        var cards = AskCards()
        let shown = card("a", seq: 1)
        var countdown = AskCountdown()
        _ = countdown.tick(dt: 3, present: true, held: false)
        cards.setAside(shown, countdown: countdown, refusal: "No.")
        // Newer cards neither pass it nor push it out, and it is not taken twice.
        cards.offer([card("b", seq: 2), card("c", seq: 3), card("d", seq: 4), card("e", seq: 5), shown], shown: nil)
        #expect(cards.count == AskCards.waiting + 1)
        let first = cards.next()
        #expect(first?.card.id == shown.id && first?.refusal == "No.")
        #expect(first?.countdown.fraction == countdown.fraction && countdown.fraction < 1)
        #expect(cards.next()?.card.group.newestSeq == 5)
    }
}
