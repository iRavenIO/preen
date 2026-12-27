import Foundation
import Testing
@testable import PreenKit

/// A reply of the helper can overtake the events sent before it.
@Suite struct ReplyGateTests {
    private let answer = HelperReply(events: [], reply: Data("done".utf8))

    @Test func aReplyAfterAllItsEventsGoesOnAtOnce() {
        var g = ReplyGate()
        #expect(g.event() == nil && g.event() == nil)
        #expect(g.reply(answer, sent: 2)?.reply == answer.reply)
        #expect(g.giveUp() == nil)
    }

    @Test func aReplyThatOvertookItsEventsWaitsForTheLastOne() {
        var g = ReplyGate()
        #expect(g.event() == nil)
        #expect(g.reply(answer, sent: 3) == nil)
        #expect(g.event() == nil)
        #expect(g.event()?.reply == answer.reply)
        #expect(g.event() == nil && g.giveUp() == nil)
    }

    @Test func aReplyWithoutANumberNeverWaits() {
        var g = ReplyGate()
        #expect(g.reply(answer, sent: 0)?.reply == answer.reply)
    }

    @Test func anEventThatNeverComesDoesNotHoldTheReplyForGood() {
        var g = ReplyGate()
        #expect(g.reply(answer, sent: 1) == nil)
        #expect(g.giveUp()?.reply == answer.reply)
        #expect(g.giveUp() == nil)
    }
}
