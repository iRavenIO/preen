import Foundation
import Testing
@testable import PreenKit

// The wait before the message's buttons and keys count, what each key does, and the order of the one panel.

private let start = Date(timeIntervalSince1970: 1_800_000_000)

private func message(_ phase: AgentWarningPhase = .ask, sessions: [String] = ["s1"]) -> AgentWarningMessage {
    var m = AgentWarningMessage(items: sessions.map { s in
        let ref = AgentLogSessionRef(agent: "Claude Code", session: s)
        return AgentWarningItem(id: s, key: AgentControlKey(ref), agent: "Claude Code", title: "", project: "shop",
                                command: "make", at: start, outcome: .ended, rule: "big-delete", reason: "", ref: ref,
                                projectHash: "p", hash: s)
    }, hashes: sessions)
    m.phase = phase
    return m
}

@Suite struct AgentWarningGateTests {
    private let deeds: [AgentWarningDeed] = [.pause, .resume, .stop, .confirmStop]

    @Test func nothingThatTouchesAProgramCountsInTheFirstSecond() {
        var gate = AgentWarningGate()
        #expect(!gate.allows(.pause, at: start), "not on the screen yet")
        gate.show(message(), at: start)
        for d in deeds { #expect(!gate.allows(d, at: start + 0.99), "\(d)") }
        for d in deeds { #expect(gate.allows(d, at: start + 1), "\(d)") }
        #expect(gate.allows(.skip, at: start) && gate.allows(.cancelStop, at: start))
        #expect(!gate.allows(.skip, byKey: true, at: start + 0.5), "no key counts")
        #expect(gate.allows(.skip, byKey: true, at: start + 1))
    }

    @Test func aChangeStartsTheSecondAgain() {
        var gate = AgentWarningGate()
        gate.show(message(), at: start)
        var ticked = message()
        ticked.dontAsk = true
        gate.show(ticked, at: start + 2)
        #expect(gate.allows(.pause, at: start + 2), "the box is the person's own change")
        gate.show(message(.confirmStop), at: start + 3)
        #expect(!gate.allows(.confirmStop, at: start + 3.9))
        gate.show(message(.confirmStop, sessions: ["s1", "s2"]), at: start + 10)
        #expect(!gate.allows(.confirmStop, at: start + 10.9) && gate.allows(.confirmStop, at: start + 11))
    }

    @Test func whatTheKeysDo() {
        let table: [(AgentWarningPhase, AgentWarningDeed?, AgentWarningDeed?)] = [
            (.ask, .pause, .skip), (.confirmStop, .cancelStop, .cancelStop), (.pausing, nil, nil), (.stopping, nil, nil),
            (.paused, .resume, .skip), (.done("x"), .skip, .skip), (.refused("x"), .skip, .skip),
        ]
        for (phase, enter, escape) in table {
            #expect(AgentWarningKey.enter.does(message(phase)) == enter, "\(phase)")
            #expect(AgentWarningKey.escape.does(message(phase)) == escape, "\(phase)")
        }
        #expect(AgentWarningKey.enter.does(message(sessions: ["s1", "s2"])) == nil, "no one session to pause")
        #expect(AgentWarningKey(keyCode: 36, modified: false) == .enter)
        #expect(AgentWarningKey(keyCode: 76, modified: false) == .enter)
        #expect(AgentWarningKey(keyCode: 53, modified: false) == .escape)
        #expect(AgentWarningKey(keyCode: 36, modified: true) == nil && AgentWarningKey(keyCode: 76, modified: true) == nil)
        #expect(AgentWarningKey(keyCode: 49, modified: false) == nil)
    }

    @Test func drawnOnlyOnAWakeScreenWithAPanel() {
        #expect(AgentWarningGate.canDraw(awake: true, screens: 1, panel: true))
        #expect(!AgentWarningGate.canDraw(awake: false, screens: 1, panel: true))
        #expect(!AgentWarningGate.canDraw(awake: true, screens: 0, panel: true))
        #expect(!AgentWarningGate.canDraw(awake: true, screens: 1, panel: false))
    }

    @Test func theOrderOfTheOnePanel() {
        typealias Shown = AskOrder.Shown
        typealias Next = AskOrder.Next
        // What is shown, a question waits, a message waits, cards wait, what is next.
        var table: [(Shown, Bool, Bool, Int, Next)] = []
        for question in [false, true] {
            for warning in [false, true] {
                for cards in [0, 2] {
                    table.append((.nothing, question, warning, cards,
                                  question ? .question : warning ? .warning : cards > 0 ? .card : .nothing))
                    table.append((.question, question, warning, cards, .keep))
                    // The message never takes a card's place; a question does, unless the owner check runs.
                    table.append((.card(checking: false), question, warning, cards, question ? .question : .keep))
                    table.append((.card(checking: true), question, warning, cards, .keep))
                    // A card never takes the message's place; a question does unless it is pausing or stopping.
                    table.append((.warning(busy: false), question, warning, cards, question ? .question : .keep))
                    table.append((.warning(busy: true), question, warning, cards, .keep))
                }
            }
        }
        for (shown, question, warning, cards, next) in table {
            #expect(AskOrder.next(shown: shown, question: question, warning: warning, cards: cards) == next,
                    "\(shown) \(question) \(warning) \(cards)")
        }
    }

    /// It can stand for hours, so it holds nothing else up, and it comes back when nothing waits.
    @Test func aPausedMessageStepsAside() {
        func next(_ shown: AskOrder.Shown, question: Bool = false, cards: Int = 0) -> AskOrder.Next {
            AskOrder.next(shown: shown, question: question, warning: true, paused: true, cards: cards)
        }
        #expect(next(.warning(busy: false), question: true, cards: 1) == .question)
        #expect(next(.warning(busy: false), cards: 1) == .card)
        #expect(next(.warning(busy: false)) == .keep)
        #expect(next(.nothing, question: true) == .question)
        #expect(next(.nothing, cards: 1) == .card)
        #expect(next(.nothing) == .warning)
        #expect(next(.card(checking: false), cards: 1) == .keep)
    }

    @Test func theAgeAndTheBox() {
        #expect(AgentWarningText.ago(start, now: start + 20) == "20 seconds ago")
        #expect(AgentWarningText.ago(start, now: start + 1) == "1 second ago")
        #expect(AgentWarningText.ago(start, now: start + 120) == "2 minutes ago")
        #expect(AgentWarningText.dontAsk(message()) == "Do not ask again for this in shop")
        var two = message(sessions: ["s1", "s2"])
        two.items[1].project = "site"
        #expect(AgentWarningText.dontAsk(two) == "Do not ask again for these")
        #expect(AgentWarningText.spoken(message()) == "Claude Code deleted a whole folder or disk. "
            + "Look whether something you need is gone; the Trash does not hold it.")
    }
}

extension AgentWarningGateTests {
    @Test func aQuestionTakesThePlaceOfAFinishedMessage() {
        for phase in [AgentWarningPhase.ask, .confirmStop, .done(""), .refused("")] {
            #expect(AskOrder.next(shown: AskOrder.message(phase), question: true, warning: true, cards: 0) == .question,
                    "\(phase)")
        }
        for phase in [AgentWarningPhase.pausing, .stopping] {
            #expect(AskOrder.next(shown: AskOrder.message(phase), question: true, warning: true, cards: 0) == .keep,
                    "\(phase)")
        }
    }

    @Test func skipTakesNoSecondPressRightAfterTheNextMessageCame() {
        var gate = AgentWarningGate()
        let start = Date(timeIntervalSince1970: 1_800_000_000)
        gate.show(AgentWarningMessage(items: [], hashes: ["a"]), at: start)
        #expect(gate.allows(.skip, at: start))
        // The same message grew.
        gate.show(AgentWarningMessage(items: [], hashes: ["a", "b"]), at: start + 5)
        #expect(gate.allows(.skip, at: start + 5.1))
        gate.show(AgentWarningMessage(items: [], hashes: ["c"]), at: start + 10)
        #expect(!gate.allows(.skip, at: start + 10.4))
        #expect(gate.allows(.skip, at: start + 10.6))
    }
}
