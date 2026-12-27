import Foundation
import Testing

@testable import PreenFilterCore

private func releases(_ effects: [AskEffect]) -> [Release] {
    effects.compactMap { if case .release(let r) = $0 { r } else { nil } }
}

private func asked(_ effects: [AskEffect]) -> [Question] {
    effects.compactMap { if case .ask(let q) = $0 { q } else { nil } }
}

private func queue() -> AskQueue {
    var q = AskQueue()
    // Presence that does not run out during a test.
    _ = q.setSomebody(true, now: 1 << 62)
    return q
}

private func process(_ n: Int) -> Data { Data("p\(n)".utf8) }

@Suite struct AskQueueTests {
    @Test func oneQuestionPerSubject() {
        var q = queue()
        let first = q.add(flow: 1, facts: flow(), now: 0)
        #expect(asked(first).map(\.canAlways) == [true])
        #expect(q.add(flow: 2, facts: flow(), now: 1).isEmpty)
        #expect(q.add(flow: 2, facts: flow(), now: 1).isEmpty)
        // Another team, a broken signature, unsigned code twice and nobody known: each its own.
        let others = [
            app(team: teamB), app(valid: false), app(team: nil, valid: false, codeID: "u1"),
            app(team: nil, valid: false, codeID: "u2"), app(team: nil, codeID: "adhoc"),
            app(team: nil, valid: false, codeID: ""), app(team: nil, valid: false, codeID: ""),
        ]
        for (i, code) in others.enumerated() {
            let questions = asked(q.add(flow: UInt64(10 + i), facts: flow(code), now: 2))
            #expect(questions.count == 1)
            // A rule only for a proven team.
            #expect(questions.map(\.canAlways) == [i == 0])
        }
        let nobody = asked(q.add(flow: 30, facts: flow(nil), now: 2))
        #expect(nobody.map(\.name) == [unknownProgramName])
        #expect(nobody.map(\.canAlways) == [false])
        #expect(asked(q.add(flow: 31, facts: flow(nil), now: 2)).count == 1)
        let done = q.answer(question: asked(first)[0].id, allow: true, now: 3)
        #expect(releases(done).map(\.flow) == [1, 2])
        #expect(releases(done).allSatisfy { $0.allow })
        #expect(q.answer(question: asked(first)[0].id, allow: false, now: 3).isEmpty)
    }

    @Test func sixtySeconds() {
        var q = queue()
        let id = asked(q.add(flow: 1, facts: flow(), now: 100))[0].id
        _ = q.add(flow: 2, facts: flow(), now: 100 + 59 * second)
        #expect(q.nextDeadline == 100 + 60 * second)
        #expect(q.tick(now: 100 + 60 * second - 1).isEmpty)
        let end = q.tick(now: 100 + 60 * second)
        #expect(end.first == .askEnd(id))
        #expect(releases(end).map(\.flow) == [1, 2])
        #expect(releases(end).allSatisfy { !$0.allow && $0.why == .noAnswer })
        #expect(q.waiting == 0)
        // The next one asks again, and a late answer is not taken.
        #expect(asked(q.add(flow: 3, facts: flow(), now: 100 + 61 * second)).count == 1)
        let late = q.answer(question: id + 1, allow: true, now: 100 + 121 * second)
        #expect(releases(late).map(\.allow) == [false])
        #expect(q.waiting == 0)
        #expect(q.keptAnswers == 0)
    }

    @Test func atMost256Wait() {
        var q = queue()
        for i in 0..<askMaxWaiting { #expect(releases(q.add(flow: UInt64(i), facts: flow(), now: 0)).isEmpty) }
        for code in [app(), app("com.example.other")] {
            let over = q.add(flow: 1000, facts: flow(code), now: 0)
            #expect(releases(over).map(\.why) == [.tooMany])
            #expect(releases(over).map(\.allow) == [false])
            #expect(asked(over).isEmpty)
        }
        #expect(q.waiting == askMaxWaiting)
    }

    @Test func keptUntilQuit() {
        var q = queue()
        let id = asked(q.add(flow: 1, facts: flow(), process: process(1), now: 0))[0].id
        _ = q.answer(question: id, allow: false, now: 1)
        let again = releases(q.add(flow: 2, facts: flow(), now: 2))
        #expect(again.map(\.allow) == [false])
        #expect(asked(q.add(flow: 3, facts: flow(app(team: teamB)), now: 2)).count == 1)
        q.ended(processes: [process(1)])
        #expect(asked(q.add(flow: 4, facts: flow(), now: 3)).count == 1)
    }

    @Test func atMost4096Kept() {
        var q = queue()
        for i in 0...askMaxKept {
            let id = asked(q.add(flow: UInt64(i), facts: flow(app("a.n\(i)")), process: process(0), now: 0))[0].id
            _ = q.answer(question: id, allow: true, now: 0)
            if i == askMaxKept - 1 {
                #expect(releases(q.add(flow: 90_000, facts: flow(app("a.n0")), now: 0)).count == 1)
            }
        }
        #expect(q.keptAnswers == askMaxKept)
        #expect(releases(q.add(flow: 90_001, facts: flow(app("a.n1")), now: 0)).count == 1)
        #expect(asked(q.add(flow: 90_002, facts: flow(app("a.n0")), now: 0)).count == 1)
    }

    @Test func nobodyToAsk() {
        var q = AskQueue()
        #expect(releases(q.add(flow: 1, facts: flow(), now: 0)).map(\.why) == [.notAsked])
        _ = q.setSomebody(true, now: 0)
        let id = asked(q.add(flow: 2, facts: flow(), now: 0))[0].id
        let gone = q.setSomebody(false)
        #expect(gone.first == .askEnd(id))
        #expect(releases(gone).map(\.allow) == [true])
        #expect(releases(q.add(flow: 3, facts: flow(), now: 0)).map(\.allow) == [true])
        _ = q.setSomebody(true, now: 0)
        #expect(asked(q.add(flow: 4, facts: flow(), now: 0)).count == 1)
    }

    @Test func decideAgain() {
        var q = queue()
        let id = asked(q.add(flow: 1, facts: flow(), now: 0))[0].id
        _ = q.add(flow: 2, facts: flow(port: 80), now: 0)
        _ = q.add(flow: 3, facts: flow(app("com.example.other")), now: 0)
        let part = q.decideAgain { $0.port == 80 ? .block("r") : .ask }
        #expect(releases(part).map(\.flow) == [2])
        #expect(releases(part).map(\.allow) == [false])
        #expect(!part.contains(.askEnd(id)))
        let off = q.decideAgain { _ in .allow(.notStrict) }
        #expect(releases(off).map(\.flow) == [1, 3])
        #expect(releases(off).allSatisfy { $0.allow })
        #expect(off.contains(.askEnd(id)))
        #expect(q.waiting == 0 && q.nextDeadline == nil)
    }

    @Test func everyFlowComesOutOnce() {
        var state: UInt64 = 1
        func random(_ n: Int) -> Int {
            state = state &* 6_364_136_223_846_793_005 &+ 1_442_695_040_888_963_407
            return Int((state >> 33) % UInt64(n))
        }
        var q = queue()
        var now: UInt64 = 0
        var next: UInt64 = 0
        var questions: [UInt64] = []
        var out: [UInt64: Int] = [:]
        var reasons = Set<String>()
        func take(_ effects: [AskEffect]) {
            for effect in effects {
                switch effect {
                case .ask(let question): questions.append(question.id)
                case .askEnd: break
                case .release(let r):
                    out[r.flow, default: 0] += 1
                    reasons.insert("\(r.why)".components(separatedBy: "(")[0])
                }
            }
        }
        for step in 0..<6000 {
            now += UInt64(random(2)) * second / 4
            if q.somebody { _ = q.setSomebody(true, now: now) }
            // A burst without answers, so that the limit of waiting flows is reached.
            let burst = step % 2000 < 400
            switch burst ? 0 : random(12) {
            case 0...5:
                next += 1
                let code: CodeFacts? = random(8) == 0 ? nil : app("a.n\(random(30))", valid: random(5) != 0, codeID: "c\(random(9))")
                take(q.add(flow: next, facts: flow(code, port: UInt16(random(5))), process: process(random(30)), now: now))
            case 6, 7:
                if !questions.isEmpty { take(q.answer(question: questions[random(questions.count)], allow: random(2) == 0, now: now)) }
            case 8: q.ended(processes: [process(random(30))])
            case 9:
                if random(10) == 0 { take(q.setSomebody(random(2) == 0, now: now)) }
            case 10:
                let port = UInt16(random(5))
                take(q.decideAgain { $0.port == port ? .block("r") : .ask })
            default:
                now += UInt64(random(14)) * second
                take(q.tick(now: now))
            }
            #expect(q.waiting <= askMaxWaiting)
            #expect(q.waiting + out.count == Int(next))
        }
        take(q.setSomebody(false))
        #expect(out.count == Int(next))
        #expect(out.values.allSatisfy { $0 == 1 })
        #expect(reasons == ["answered", "noAnswer", "tooMany", "notAsked", "decided"])
    }

    private func askFor(_ q: inout AskQueue, _ flowID: UInt64, _ n: Int, _ facts: FlowFacts = flow()) -> UInt64 {
        asked(q.add(flow: flowID, facts: facts, process: process(n), now: 0))[0].id
    }

    @Test func quitBeforeTheAnswer() {
        var q = queue()
        let id = askFor(&q, 1, 1)
        q.ended(processes: [process(1)])
        #expect(releases(q.answer(question: id, allow: false, now: 1)).map(\.allow) == [false])
        #expect(q.keptAnswers == 0 && q.watched.isEmpty)
        #expect(asked(q.add(flow: 2, facts: flow(), process: process(2), now: 2)).count == 1)
    }

    // The look that reports ends comes late: the answer itself asks who still runs.
    @Test func quitNotYetReported() {
        var q = queue()
        let id = askFor(&q, 1, 1)
        _ = q.answer(question: id, allow: false, now: 1, lives: { _ in false })
        #expect(q.keptAnswers == 0)

        let other = askFor(&q, 2, 2)
        _ = q.answer(question: other, allow: false, now: 1)
        let next = q.add(flow: 3, facts: flow(), process: process(3), now: 2, lives: { $0 == process(3) })
        #expect(asked(next).count == 1 && q.keptAnswers == 0)
    }

    @Test func theLastProcessEndsTheAnswer() {
        var q = queue()
        let id = askFor(&q, 1, 1)
        _ = q.add(flow: 2, facts: flow(), process: process(2), now: 0)
        _ = q.answer(question: id, allow: false, now: 1)
        // A third one joins by the kept answer alone.
        #expect(releases(q.add(flow: 3, facts: flow(), process: process(3), now: 2)).map(\.why) == [.answered])
        q.ended(processes: [process(1), process(2)])
        #expect(q.keptAnswers == 1 && q.watched == [process(3)])
        q.ended(processes: [process(3)])
        #expect(q.keptAnswers == 0 && q.watched.isEmpty)
    }

    @Test func theProcessAfterTheBoundKeepsNothing() {
        var q = queue()
        for n in 0..<askMaxProcesses {
            let id = askFor(&q, UInt64(n), n, flow(app("a.n\(n)")))
            _ = q.answer(question: id, allow: true, now: 0)
        }
        #expect(q.watched.count == askMaxProcesses)
        let over = q.add(flow: 5000, facts: flow(app("a.over")), process: process(5000), now: 0)
        #expect(asked(over).count == 1 && releases(over).isEmpty)
        let done = q.answer(question: asked(over)[0].id, allow: false, now: 0)
        #expect(releases(done).map(\.allow) == [false])
        #expect(q.keptAnswers == askMaxProcesses && q.watched.count == askMaxProcesses)
        // A kept answer still decides a process that cannot be watched.
        let more = q.add(flow: 5001, facts: flow(app("a.n0")), process: process(5001), now: 0)
        #expect(releases(more).map(\.why) == [.answered])
    }

    @Test func eachDirectionIsItsOwn() {
        var q = queue()
        let out = q.add(flow: 1, facts: flow(), process: process(1), now: 0)
        let into = q.add(flow: 2, facts: flow(port: 8080, way: .inbound), process: process(1), now: 0)
        #expect(asked(out).map(\.way) == [.out])
        #expect(asked(into).map(\.way) == [.inbound])
        #expect(asked(into).map(\.port) == [8080])
        let done = q.answer(question: asked(into)[0].id, allow: true, now: 1)
        #expect(releases(done).map(\.flow) == [2])
        #expect(q.isWaiting(1))
        #expect(releases(q.add(flow: 3, facts: flow(way: .inbound), process: process(1), now: 1)).count == 1)
        #expect(q.add(flow: 4, facts: flow(), process: process(1), now: 1).isEmpty)
    }

    @Test func aWaitingFlowThatEnds() {
        var q = queue()
        let id = askFor(&q, 1, 1)
        _ = q.add(flow: 2, facts: flow(), process: process(1), now: 0)
        let first = q.drop(flow: 1)
        #expect(first.facts != nil && first.effects.isEmpty && q.waiting == 1)
        #expect(q.drop(flow: 2, lives: { _ in false }).effects == [.askEnd(id)])
        #expect(q.waiting == 0 && q.nextDeadline == nil && q.watched.isEmpty)
        #expect(q.drop(flow: 2).facts == nil)
        #expect(q.answer(question: id, allow: true, now: 1).isEmpty)
        #expect(asked(q.add(flow: 3, facts: flow(), now: 1)).count == 1)
    }

    @Test func aQuestionStaysWhileTheAppRunsAndEndsAfterItsTime() {
        var q = queue()
        let id = asked(q.add(flow: 1, facts: flow(), process: process(1), now: 0))[0].id
        #expect(q.drop(flow: 1).effects.isEmpty)
        #expect(q.asking && q.waiting == 0 && q.nextDeadline == 60 * second && q.watched == [process(1)])
        // A later flow of the same app and direction joins it and is answered with it.
        #expect(q.add(flow: 2, facts: flow(), process: process(1), now: second).isEmpty)
        #expect(releases(q.answer(question: id, allow: false, now: 2 * second)).map(\.flow) == [2])
        #expect(q.keptAnswers == 1)

        var alone = queue()
        let late = asked(alone.add(flow: 1, facts: flow(), process: process(1), now: 0))[0].id
        _ = alone.drop(flow: 1)
        #expect(alone.tick(now: 60 * second - 1).isEmpty)
        #expect(alone.tick(now: 60 * second) == [.askEnd(late)])
        #expect(!alone.asking && alone.watched.isEmpty)
    }

    @Test func aQuestionWithoutFlowsKeepsAnAnswer() {
        var q = queue()
        let id = asked(q.add(flow: 1, facts: flow(), process: process(1), now: 0))[0].id
        _ = q.drop(flow: 1)
        #expect(q.answer(question: id, allow: true, now: 1).isEmpty)
        #expect(releases(q.add(flow: 2, facts: flow(), now: 2)).map(\.allow) == [true])
    }

    @Test func aQuestionWithoutFlowsEndsWithItsAppAndWithARule() {
        var q = queue()
        let id = asked(q.add(flow: 1, facts: flow(), process: process(1), now: 0))[0].id
        _ = q.add(flow: 2, facts: flow(), process: process(2), now: 0)
        _ = q.drop(flow: 1)
        _ = q.drop(flow: 2)
        #expect(q.ended(processes: [process(1)]).isEmpty)
        #expect(q.ended(processes: [process(2)]) == [.askEnd(id)])
        #expect(!q.asking)

        let next = asked(q.add(flow: 3, facts: flow(), process: process(3), now: 0))[0].id
        _ = q.drop(flow: 3)
        #expect(q.decideAgain { _ in .ask }.isEmpty && q.asking)
        #expect(q.decideAgain { _ in .block("r") } == [.askEnd(next)])
        #expect(!q.asking)
    }

    @Test func presenceRunsOutUnlessRepeated() {
        var q = AskQueue()
        _ = q.setSomebody(true, now: 0)
        let id = asked(q.add(flow: 1, facts: flow(), now: 0))[0].id
        #expect(q.nextDeadline == 15 * second)
        for t: UInt64 in [5, 10, 15, 20] {
            #expect(q.tick(now: t * second).isEmpty)
            _ = q.setSomebody(true, now: t * second)
        }
        #expect(q.tick(now: 35 * second - 1).isEmpty)
        let gone = q.tick(now: 35 * second)
        #expect(gone.first == .askEnd(id))
        #expect(releases(gone).map(\.why) == [.notAsked])
        #expect(releases(gone).map(\.allow) == [true])
        #expect(!q.somebody)
        #expect(releases(q.add(flow: 2, facts: flow(), now: 36 * second)).map(\.why) == [.notAsked])
    }

    @Test func aRefusedQuestionIsNotAskedAgainForAMinute() {
        var q = queue()
        let id = askFor(&q, 1, 1)
        _ = q.add(flow: 2, facts: flow(), now: 0)
        let out = q.refuse(question: id, now: second)
        #expect(releases(out).map(\.flow) == [1, 2])
        #expect(releases(out).allSatisfy { $0.allow && $0.why == .notAsked })
        #expect(q.waiting == 0 && q.watched.isEmpty)
        #expect(releases(q.add(flow: 3, facts: flow(), now: 60 * second)).map(\.why) == [.notAsked])
        // The other direction and another app are asked about.
        #expect(asked(q.add(flow: 4, facts: flow(way: .inbound), now: 2 * second)).count == 1)
        #expect(asked(q.add(flow: 5, facts: flow(app("a.b")), now: 2 * second)).count == 1)
        #expect(asked(q.add(flow: 6, facts: flow(), now: 61 * second)).count == 1)
    }

    @Test func oneAppWithSeveralHelperPrograms() {
        func helper(_ name: String, team: String? = teamA, app: String? = "com.example.browser") -> FlowFacts {
            flow(CodeFacts(identifier: name, team: team, valid: true, bundleID: app, name: name, codeID: name))
        }
        var q = queue()
        let id = askFor(&q, 1, 1, helper("com.example.browser.helper"))
        #expect(q.add(flow: 2, facts: helper("com.example.browser.gpu"), process: process(2), now: 0).isEmpty)
        #expect(releases(q.answer(question: id, allow: true, now: 0)).map(\.flow) == [1, 2])
        #expect(releases(q.add(flow: 3, facts: helper("com.example.browser.net"), now: 0)).count == 1)
        // Another team or no outer app is its own, and without a team the programs stay apart.
        #expect(asked(q.add(flow: 4, facts: helper("com.example.browser.net", team: teamB), now: 0)).count == 1)
        #expect(asked(q.add(flow: 5, facts: helper("com.example.browser.net", app: nil), now: 0)).count == 1)
        #expect(asked(q.add(flow: 6, facts: helper("x.one", team: nil), now: 0)).count == 1)
        #expect(asked(q.add(flow: 7, facts: helper("x.two", team: nil), now: 0)).count == 1)
    }
}
