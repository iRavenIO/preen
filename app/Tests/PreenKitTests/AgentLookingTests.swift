import Foundation
import Testing
@testable import PreenKit

// What the window says about the page Activity. The engine is a script and the time moves only by the test.

private func answer(_ looking: Bool) -> [Step] {
    [.event(try! EngineEvent.decode(line: Data(#"{"type":"agent_watch_looking","request_id":"l","looking":\#(looking)}"#.utf8)))]
}

@MainActor @Suite(.timeLimit(.minutes(1))) struct AgentLookingTests {
    private let engine = ScriptedEngine()
    private let clock = TestClock()

    private func log() -> AgentLogModel {
        engine.script("agent_watch_looking", answer(true))
        return AgentLogModel(client: engine, now: clock.read, sleep: clock.sleep)
    }

    private var said: [Bool] {
        engine.requests.compactMap { if case .agentWatchLooking(let l) = $0 { l } else { nil } }
    }

    private func until(_ done: () -> Bool) async { while !done() { await Task.yield() } }
    /// Lets every task that can run do so.
    private func settle() async { for _ in 0..<200 { await Task.yield() } }

    @Test func itSaysYesAtOnceAgainEveryTwentySecondsAndNoOnce() async {
        let looking = log().looking
        looking.page(shown: true)
        await until { clock.sleeping == 1 }
        #expect(said == [true])
        clock.advance(19)
        await settle()
        #expect(said == [true])
        for n in 2...4 {
            clock.advance(n == 2 ? 1 : 20)
            await until { clock.sleeping == 1 && said.count == n }
        }
        #expect(said == [true, true, true, true])
        looking.page(shown: false)
        await until { said.last == false }
        looking.page(shown: false)
        looking.window(seen: false)
        clock.advance(60)
        await settle()
        #expect(said == [true, true, true, true, false] && clock.sleeping == 0)
    }

    @Test func aHiddenWindowAndASleepingMacEndItAndTheWayBackStartsIt() async {
        let looking = log().looking
        looking.page(shown: true)
        await until { clock.sleeping == 1 }
        for (off, on) in [({ looking.window(seen: false) }, { looking.window(seen: true) }),
                          ({ looking.mac(awake: false) }, { looking.mac(awake: true) })] as [(() -> Void, () -> Void)] {
            let before = said.count
            off()
            await until { said.count == before + 1 }
            await settle()
            #expect(said.last == false && clock.sleeping == 0)
            on()
            await until { clock.sleeping == 1 && said.count == before + 2 }
            #expect(said.last == true)
        }
        // Off and on in one moment: the words still arrive in order.
        looking.window(seen: false)
        looking.window(seen: true)
        await until { clock.sleeping == 1 && said.count == 7 }
        #expect(said.suffix(3) == [true, false, true])
    }

    @Test func aPageThatNoOneSeesSaysNothing() async {
        let looking = log().looking
        looking.window(seen: false)
        looking.page(shown: true)
        looking.page(shown: false)
        await settle()
        #expect(said.isEmpty)
    }

    @Test func anEngineThatDoesNotKnowItIsAskedOnceAndThePersonHearsNothing() async {
        let model = log()
        engine.script("agent_watch_looking", [.event(.error(ErrorEvent(requestID: "l", code: "unknown-request", message: "no")))])
        model.looking.page(shown: true)
        await until { !said.isEmpty }
        await settle()
        clock.advance(60)
        model.looking.page(shown: false)
        model.looking.page(shown: true)
        await settle()
        #expect(said == [true] && clock.sleeping == 0)
        #expect(model.failure == nil && model.line == nil && model.watchError.isEmpty)
    }

    @Test func anEngineThatEndedIsToldNothing() async {
        let model = log()
        model.looking.page(shown: true)
        await until { clock.sleeping == 1 }
        model.engineDidExit()
        model.looking.page(shown: false)
        await settle()
        #expect(said == [true] && clock.sleeping == 0)
    }

    @Test func theRequestCarriesItsField() throws {
        for looking in [true, false] {
            let data = try EngineRequest.agentWatchLooking(looking).encoded(id: "9")
            let o = try #require(try JSONSerialization.jsonObject(with: data) as? [String: Any])
            #expect(o["type"] as? String == "agent_watch_looking" && o["looking"] as? Bool == looking && o.count == 3)
        }
        #expect(!EngineRequest.agentWatchLooking(true).changesTheMac)
    }
}
