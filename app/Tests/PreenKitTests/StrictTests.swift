import Foundation
import Testing
@testable import PreenKit

private final class StrictClock: @unchecked Sendable {
    private let lock = NSLock()
    private var t = Date(timeIntervalSince1970: 1_800_000_000)
    var date: Date { lock.withLock { t } }
    func pass(_ seconds: TimeInterval) { lock.withLock { t = t.addingTimeInterval(seconds) } }
}

private func state(enabled: Bool = true, strict: Bool? = true, rules: [FwRule] = []) -> Step {
    .event(.fwState(FwState(enabled: enabled, rules: rules, strict: strict)))
}

private func asks(_ list: [FwAsk], strict: Bool = true) -> Step { .event(.fwAsks(FwAsksEvent(strict: strict, asks: list))) }

private func ask(_ id: UInt64, name: String = "Mail", team: String? = "ABCDE12345", canAlways: Bool = true,
                 seconds: Int = 60, direction: String = "out") -> FwAsk {
    FwAsk(id: id, name: name, bundleID: "com.example.mail", team: team, host: "mail.example", address: "192.0.2.1",
          canAlways: canAlways, secondsLeft: seconds, direction: direction)
}

private func failure(_ code: String, _ words: String) -> Step {
    .event(.error(ErrorEvent(requestID: "", code: code, message: words)))
}

@MainActor private struct Rig {
    let engine = ScriptedEngine()
    let owner = FakeOwnerCheck(.approved)
    let service = FakeFilterService()
    let clock = StrictClock()
    let fw: FirewallModel
    let model: StrictModel

    init(enabled: Bool = true, strict: Bool? = true, filterOn: Bool = true, rules: [FwRule] = [],
         read: Bool = true) async {
        engine.script("fw_list", [state(enabled: enabled, strict: strict, rules: rules)])
        engine.script("fw_answer", [.event(.fwAnswered(FwAnsweredEvent(question: 1)))])
        engine.script("fw_change", [state()])
        if filterOn { service.install = .enabled(build: "10"); service.config = .on }
        let fw = FirewallModel(client: engine, ownerCheck: owner)
        fw.filter = FilterModel(service: service, ownerCheck: owner, helper: { .ready },
                                answer: { .filter(FwFilter(connected: true)) }, appBuild: "10", limits: MemoryClock())
        if read {
            await fw.load()
            await fw.filter?.refresh()
        }
        self.fw = fw
        let clock = self.clock
        model = StrictModel(client: engine, firewall: { fw }, ticker: MemoryClock(), now: { clock.date })
    }

    var sent: [String] { engine.requests.map(\.type).filter { $0 != "fw_list" } }
    var reads: Int { engine.requests.filter { $0 == .fwList }.count }
    var polls: Int { sent.filter { $0 == "fw_asks" }.count }

    /// A question on the screen whose first half second has passed.
    func show(_ list: [FwAsk] = [ask(1)]) async {
        engine.script("fw_asks", [asks(list)])
        await model.step()
        if let id = model.current?.id { model.presented(id) }
        clock.pass(0.6)
    }
}

@Suite(.timeLimit(.minutes(2))) @MainActor struct StrictTests {
    @Test func asksWhateverTheWindowKnows() async {
        // Never read, off, strict off, filter off: the helper's answer alone says whether there is a question.
        for (enabled, strict, filterOn, read) in [(true, true, true, false), (false, true, true, true),
                                                  (true, false, true, true), (true, true, false, true)] {
            let r = await Rig(enabled: enabled, strict: strict, filterOn: filterOn, read: read)
            let reads = r.reads
            r.engine.script("fw_asks", [asks([ask(1, canAlways: false)])])
            await r.model.step()
            #expect(r.polls == 1 && r.model.current?.id == 1 && r.reads == reads, "\(enabled) \(strict) \(filterOn) \(read)")
        }
        let engine = ScriptedEngine()
        engine.script("fw_asks", [asks([ask(1)])])
        let alone = StrictModel(client: engine, firewall: { nil }, ticker: MemoryClock())
        await alone.step()
        #expect(alone.current?.id == 1 && !alone.offersAlways(ask(1)))
    }

    @Test func thePauseIsShortOnlyWhenAQuestionCanCome() async {
        let off = await Rig(strict: false)
        off.engine.script("fw_asks", [asks([], strict: false)])
        #expect(await off.model.step() == StrictModel.slowPause)
        off.engine.script("fw_asks", [asks([])])
        #expect(await off.model.step() == StrictModel.pause)
        // The window says on, whatever the reply says.
        let on = await Rig()
        on.engine.script("fw_asks", [asks([ask(1)], strict: false)])
        #expect(await on.model.step() == StrictModel.pause)
        #expect(on.model.current == nil, "no question while the helper says strict mode is off")
    }

    @Test func neitherTheStateNorTheFilterIsReadByThePoll() async {
        let r = await Rig(read: false)
        r.engine.script("fw_asks", [asks([])])
        for _ in 0..<3 { await r.model.step() }
        await r.model.ruleRead?.value
        #expect(r.engine.requests.map(\.type) == ["fw_asks", "fw_asks", "fw_asks"])
        #expect(r.fw.filter?.switchOn == false, "the filter was not looked at")
    }

    @Test func theRulesAreReadOnceForAlways() async {
        let r = await Rig(read: false)
        r.engine.script("fw_asks", [asks([ask(1)])])
        #expect(!r.model.offersAlways(ask(1)))
        await r.model.step()
        await r.model.ruleRead?.value
        await r.model.step()
        #expect(r.reads == 1 && r.model.offersAlways(ask(1)))
    }

    @Test func noAlwaysWhenTheRulesCannotBeRead() async {
        let r = await Rig(read: false)
        r.engine.script("fw_list", [failure("fw-failed", "Only an administrator.")])
        await r.show()
        await r.model.ruleRead?.value
        await r.model.step()
        r.model.setAlways(true, for: 1)
        #expect(r.reads == 1 && !r.model.offersAlways(ask(1)) && !r.model.always)
    }

    @Test func aPollWithoutAnAnswerIsGivenUp() async {
        let engine = ScriptedEngine(), clock = MemoryClock()
        engine.script("fw_asks", [.hold])
        let model = StrictModel(client: engine, firewall: { nil }, ticker: clock)
        let turn = Task { await model.step() }
        await waitUntil("the limit runs") { clock.sleepers == 1 }
        clock.advance(5)
        #expect(await turn.value == StrictModel.slowPause)
        engine.script("fw_asks", [asks([ask(2)])])
        await model.step()
        #expect(model.current?.id == 2)
    }

    /// The helper takes a silent window as gone after 3 seconds, so strict mode does not wait out the slow pause.
    @Test func aFailedPollIsTriedAgainAtOnceUnderStrictMode() async {
        let engine = ScriptedEngine()
        let model = StrictModel(client: engine, firewall: { nil }, ticker: MemoryClock())
        engine.script("fw_asks", [failure("fw-failed", "x")])
        #expect(await model.step() == StrictModel.slowPause, "nothing was said yet")
        engine.script("fw_asks", [asks([])])
        #expect(await model.step() == StrictModel.pause)
        engine.script("fw_asks", [failure("fw-failed", "x")])
        for _ in 1..<6 { #expect(await model.step() == StrictModel.pause) }
        #expect(await model.step() == StrictModel.slowPause)
        engine.script("fw_asks", [asks([])])
        await model.step()
        engine.script("fw_asks", [failure("fw-failed", "x")])
        #expect(await model.step() == StrictModel.pause, "a good answer starts the count again")
        engine.script("fw_asks", [asks([], strict: false)])
        await model.step()
        engine.script("fw_asks", [failure("fw-failed", "x")])
        #expect(await model.step() == StrictModel.slowPause)
    }

    @Test func rulesThatCouldNotBeReadAreReadAgainAfterAWhile() async {
        let r = await Rig(read: false)
        r.engine.script("fw_list", [failure("fw-failed", "x")])
        await r.show()
        await r.model.ruleRead?.value
        r.engine.script("fw_list", [state(enabled: true, strict: true, rules: [])])
        r.clock.pass(4)
        await r.model.step()
        await r.model.ruleRead?.value
        #expect(r.reads == 1 && !r.model.offersAlways(ask(1)))
        r.clock.pass(1)
        await r.model.step()
        await r.model.ruleRead?.value
        #expect(r.reads == 2 && r.model.offersAlways(ask(1)))
    }

    @Test func aChangeStopsItAndClosesTheQuestion() async {
        let r = await Rig()
        await r.show()
        r.engine.script("fw_asks", [asks([], strict: false)])
        await r.model.step()
        #expect(r.model.current == nil)
    }

    @Test func alwaysForAnIncomingConnectionMakesAnIncomingRule() async {
        let r = await Rig()
        await r.show([ask(1, direction: "in")])
        r.model.setAlways(true, for: 1)
        await r.model.answer(1, allow: true)
        #expect(r.engine.requests.contains(.fwChange(change: "add", rule: FwNewRule(
            action: "allow", kind: "app", value: "", direction: "in",
            app: FwApp(bundleID: "com.example.mail", teamID: "ABCDE12345", name: "Mail")), ruleID: nil)))
    }

    @Test func aRuleStandsOnlyForItsOwnDirection() {
        let app = FwApp(bundleID: "b", teamID: "t", name: "n")
        for (stands, asked, counts) in [("out", "out", true), ("out", "in", false), ("in", "in", true),
                                        ("in", "out", false), ("both", "in", true), ("both", "out", true)] {
            let state = FwState(enabled: true, rules: [FwRule(id: "r", action: "block", kind: "app", value: "",
                                                              direction: stands, app: app)])
            #expect(StrictModel.hasRule("block", direction: asked, bundle: "b", team: "t", in: state) == counts,
                    "\(stands) \(asked)")
        }
    }

    @Test func oneQuestionToTheEngineAtATimeAndNoneAfterStop() async {
        let r = await Rig()
        let clock = MemoryClock()
        let fw = r.fw
        let model = StrictModel(client: r.engine, firewall: { fw }, ticker: clock)
        r.engine.script("fw_asks", [.hold])
        model.start()
        model.start()
        await wait { r.polls == 1 }
        clock.advance(3)
        for _ in 0..<50 { await Task.yield() }
        #expect(r.polls == 1)
        model.stop()
        r.engine.push(.fwAsks(FwAsksEvent(asks: [ask(1)])))
        r.engine.finishHeld()
        clock.advance(3)
        for _ in 0..<50 { await Task.yield() }
        #expect(r.polls == 1 && model.current == nil, "an answer that comes after the stop is dropped")
    }

    private func wait(_ done: () -> Bool) async {
        for _ in 0..<500 where !done() { try? await Task.sleep(for: .milliseconds(10)) }
        #expect(done())
    }

    @Test func errorsGiveTheSlowPauseAndSayNothing() async {
        let r = await Rig()
        r.engine.script("fw_asks", [failure("busy", "Busy.")])
        for _ in 0..<2 { #expect(await r.model.step() == StrictModel.slowPause) }
        #expect(r.model.line == nil && r.fw.line == nil)
        r.engine.script("fw_asks", [asks([])])
        #expect(await r.model.step() == StrictModel.pause)
    }

    @Test func aQuestionThatIsGoneFromTheAnswerIsOver() async {
        let r = await Rig()
        var changes = 0
        r.model.onChange = { changes += 1 }
        await r.show([ask(1), ask(2)])
        r.engine.script("fw_asks", [asks([ask(1), ask(2)])])
        await r.model.step()
        #expect(r.model.current?.id == 1 && changes == 1)
        r.engine.script("fw_asks", [asks([ask(2)])])
        await r.model.step()
        #expect(r.model.current?.id == 2 && changes == 2)
        r.engine.script("fw_asks", [asks([])])
        await r.model.step()
        #expect(r.model.current == nil)
    }

    @Test func clicksCountOnlyAfterHalfASecond() async {
        let r = await Rig()
        r.engine.script("fw_asks", [asks([ask(1)])])
        await r.model.step()
        await r.model.answer(1, allow: true)
        r.model.presented(1)
        r.clock.pass(0.4)
        r.model.setAlways(true, for: 1)
        await r.model.answer(1, allow: true)
        #expect(!r.sent.contains("fw_answer") && !r.model.always)
        r.clock.pass(0.2)
        await r.model.answer(1, allow: true)
        #expect(r.engine.requests.last == .fwAnswer(question: 1, allow: true))
        #expect(r.owner.asked == 0, "an answer until the app quits needs no owner check")
        #expect(r.model.current == nil)
    }

    @Test func theEndOfTheTimeSendsNothing() async {
        let r = await Rig()
        await r.show([ask(1, seconds: 10)])
        #expect(r.model.secondsLeft(1) == 10)
        r.clock.pass(5)
        r.model.expire()
        #expect(r.model.current != nil)
        r.clock.pass(6)
        r.model.expire()
        // A send would run in its own task: give it time to show.
        try? await Task.sleep(for: .milliseconds(100))
        #expect(r.model.current == nil && !r.sent.contains("fw_answer") && !r.sent.contains("fw_change"))
        r.engine.script("fw_asks", [asks([ask(1, seconds: 0)])])
        await r.model.step()
        #expect(r.model.current == nil)
    }

    @Test func alwaysIsOffForEachNewQuestion() async {
        let r = await Rig()
        await r.show([ask(1), ask(2)])
        r.model.setAlways(true, for: 1)
        #expect(r.model.always)
        r.engine.script("fw_asks", [asks([ask(2)])])
        await r.model.step()
        #expect(!r.model.always && !r.model.armed, "the next question starts over")
    }

    @Test func alwaysWithACancelledCheckChangesNothing() async {
        let r = await Rig()
        await r.show()
        r.owner.result = .cancelled
        r.model.setAlways(true, for: 1)
        await r.model.answer(1, allow: true)
        #expect(r.owner.asked == 1 && r.sent == ["fw_asks"])
        #expect(r.model.current?.id == 1 && r.model.line == OwnerCheckResult.cancelled.line)
    }

    @Test func alwaysWithARefusedRuleSendsNoAnswer() async {
        let r = await Rig()
        await r.show()
        r.engine.script("fw_change", [failure("bad-request", "No.")])
        r.model.setAlways(true, for: 1)
        await r.model.answer(1, allow: false)
        #expect(r.sent == ["fw_asks", "fw_change"])
        #expect(r.model.current?.id == 1 && r.model.line == "No.")
    }

    @Test func alwaysMakesTheRuleAndThenAnswers() async {
        for allow in [true, false] {
            let r = await Rig()
            await r.show()
            // "gone" after the rule is fine: the rule ended the question first.
            r.engine.script("fw_answer", [failure("gone", "That question has ended.")])
            r.model.setAlways(true, for: 1)
            await r.model.answer(1, allow: allow)
            #expect(r.sent == ["fw_asks", "fw_change", "fw_answer"])
            #expect(r.engine.requests.contains(.fwChange(change: "add", rule: FwNewRule(
                action: allow ? "allow" : "block", kind: "app", value: "", direction: "out",
                app: FwApp(bundleID: "com.example.mail", teamID: "ABCDE12345", name: "Mail")), ruleID: nil)))
            #expect(r.model.current == nil && r.model.line == nil && r.owner.asked == 1)
        }
    }

    @Test func aRuleThatStandsIsNotMadeTwice() async {
        let rule = FwRule(id: "r1", action: "block", kind: "app", value: "", direction: "both",
                          app: FwApp(bundleID: "com.example.mail", teamID: "ABCDE12345", name: "Mail"))
        let r = await Rig(rules: [rule])
        await r.show()
        r.model.setAlways(true, for: 1)
        await r.model.answer(1, allow: false)
        #expect(r.sent == ["fw_asks", "fw_answer"] && r.owner.asked == 0)
    }

    /// The rules the window makes, one on each line of a file that the firewall's own test reads: a rule that the
    /// engine refuses must not pass here because the engine of these tests takes anything.
    @Test func theFirewallTakesTheRulesOfTheWindow() throws {
        let mail = FwApp(bundleID: "com.example.mail", teamID: "ABCDE12345", name: "Mail")
        let rules: [FwNewRule] = [
            .about(FwApp(bundleID: "com.example.mail", name: "Mail"), action: "block", direction: "both"),
            .about(mail, action: "allow", direction: "out"),
            .about(mail, action: "block", direction: "out"),
            .about(mail, action: "allow", direction: "in"),
            .about(mail, action: "block", direction: "in"),
            FwNewRule(kind: "domain", value: "ads.example"),
            FwNewRule(action: "allow", kind: "domain", value: "www.example.org", note: "work", until: 1_893_456_000, scope: "host"),
            FwNewRule(kind: "country", value: "KP", direction: "both"),
            FwNewRule(kind: "domain", value: "example.com", app: mail),
            FwNewRule(action: "allow", kind: "ip", value: "9.9.9.9", app: mail),
        ]
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        let made = try rules.map { String(decoding: try encoder.encode($0), as: UTF8.self) }
        var dir = URL(fileURLWithPath: #filePath)
        let file = "core/firewall/testdata/rules_from_window.jsonl"
        repeat { dir.deleteLastPathComponent() }
        while dir.path != "/" && !FileManager.default.fileExists(atPath: dir.appendingPathComponent(file).path)
        let kept = try String(contentsOf: dir.appendingPathComponent(file), encoding: .utf8)
        #expect(made == kept.split(separator: "\n").map(String.init))
    }

    @Test func aRuleOfAnotherTeamDoesNotCount() async {
        let rule = FwRule(id: "r1", action: "allow", kind: "app", value: "", direction: "out",
                          app: FwApp(bundleID: "com.example.mail", teamID: "ZZZZZ99999", name: "Mail"))
        let r = await Rig(rules: [rule])
        await r.show()
        r.model.setAlways(true, for: 1)
        await r.model.answer(1, allow: true)
        #expect(r.sent.contains("fw_change") && r.sent.contains("fw_answer"))
    }

    @Test func noAlwaysWhenNoRuleCanBeMade() async {
        let r = await Rig()
        await r.show([ask(1, team: nil, canAlways: false)])
        r.model.setAlways(true, for: 1)
        await r.model.answer(1, allow: true)
        #expect(!r.sent.contains("fw_change") && r.sent.last == "fw_answer")
    }

    @Test func goneClosesQuietlyAndOtherErrorsStay() async {
        let r = await Rig()
        await r.show()
        r.engine.script("fw_answer", [failure("not-at-screen", "Only the person at the screen can answer.")])
        await r.model.answer(1, allow: true)
        #expect(r.model.current?.id == 1 && r.model.line == "Only the person at the screen can answer.")
        r.engine.script("fw_answer", [failure("gone", "That question has ended.")])
        await r.model.answer(1, allow: true)
        #expect(r.model.current == nil && r.model.line == nil)
        r.engine.script("fw_asks", [asks([ask(1)])])
        await r.model.step()
        #expect(r.model.current == nil, "an answered question does not come back")
    }

    @Test func aQuestionTakesTheCardsPlaceUnlessItsOwnerCheckRuns() {
        #expect(AskOrder.next(shown: .card(checking: false), question: true, cards: 2) == .question)
        #expect(AskOrder.next(shown: .card(checking: true), question: true, cards: 2) == .keep)
        #expect(AskOrder.next(shown: .card(checking: false), question: false, cards: 2) == .keep)
        #expect(AskOrder.next(shown: .question, question: true, cards: 2) == .keep)
        #expect(AskOrder.next(shown: .nothing, question: true, cards: 2) == .question)
        #expect(AskOrder.next(shown: .nothing, question: false, cards: 2) == .card)
        #expect(AskOrder.next(shown: .nothing, question: false, cards: 0) == .nothing)
    }

    @Test func thePanelStandsUnderTheItemOrInTheCorner() {
        let size = CGSize(width: 340, height: 200), screen = CGRect(x: 0, y: 0, width: 1440, height: 870)
        #expect(AskPlace.frame(size: size, item: nil, visible: screen) == CGRect(x: 1088, y: 658, width: 340, height: 200))
        let item = CGRect(x: 1000, y: 870, width: 30, height: 30)
        #expect(AskPlace.frame(size: size, item: item, visible: screen) == CGRect(x: 690, y: 664, width: 340, height: 200))
    }

    @Test func theSwitchAsksTheOwnerAndShowsARefusal() async {
        let r = await Rig(strict: false)
        r.engine.script("fw_strict", [failure("filter-off", "Turn on the network filter first.")])
        await r.fw.setStrict(true)
        #expect(r.owner.reasons == [OwnerText.strictOn] && r.fw.line == "Turn on the network filter first.")
        r.owner.result = .cancelled
        await r.fw.setStrict(true)
        #expect(r.sent == ["fw_strict"])
    }

    @Test func theLinesOfTheSwitch() {
        #expect(StrictText.lines(strict: false, filterOn: false, firewallOn: false) == [StrictText.note])
        #expect(StrictText.lines(strict: true, filterOn: true, firewallOn: true) == [StrictText.note])
        #expect(StrictText.lines(strict: true, filterOn: false, firewallOn: true) == [StrictText.note, StrictText.filterNotOn])
        #expect(StrictText.lines(strict: true, filterOn: true, firewallOn: false) == [StrictText.note, StrictText.firewallOff])
    }

    @Test func theWordsOfAQuestion() {
        var q = ask(1)
        #expect(StrictText.title(q) == "Mail wants to connect")
        #expect(StrictText.to(q) == "to mail.example")
        q.country = "DE"
        #expect(StrictText.to(q) == "to mail.example (DE)")
        q.countryName = "Germany"; q.host = nil
        #expect(StrictText.to(q) == "to 192.0.2.1 (Germany)")
        for port in [UInt16(80), 443] { q.port = port; #expect(StrictText.port(q) == nil) }
        q.port = 8443
        #expect(StrictText.port(q) == "port 8443")
    }

    @Test func theWordsOfAnIncomingConnectionAndOfTheQuestionsBehind() {
        var q = ask(1, direction: "in")
        q.countryName = "Germany"; q.port = 443
        #expect(StrictText.title(q) == "Mail wants to accept a connection")
        #expect(StrictText.to(q) == "from mail.example (Germany)")
        #expect(StrictText.port(q) == "on port 443")
        #expect(StrictText.more(0) == nil && StrictText.more(1) == "1 more app waits.")
        #expect(StrictText.more(3) == "3 more apps wait.")
        #expect(StrictText.note.hasSuffix("Apple's own programs and your local network are not asked about."))
    }

    @Test func hostileNamesStayShortAndInOrder() {
        let q = ask(1, name: "Bank\u{202E}\n" + String(repeating: "x", count: 4000) + "end")
        let title = StrictText.title(q)
        #expect(title.count < 80 && title.contains("…") && title.hasPrefix("Bank??") && title.contains("end wants"))
        #expect(!title.unicodeScalars.contains { $0.value == 0x202E || $0.value == 10 })
        // The marks of right-to-left writing are text, and stay.
        #expect(StrictText.name("\u{200F}بانک") == "\u{200F}بانک")
        #expect(StrictText.name("") == "An app")
    }

    @Test func decodingIsStrictAndAnOlderHelperHasNoChoice() throws {
        func line(_ s: String) throws -> EngineEvent { try EngineEvent.decode(line: Data(s.utf8)) }
        let good = #"{"type":"fw_asks","request_id":"1","strict":true,"asks":[{"id":7,"name":"A","address":"","port":443,"can_always":false,"seconds_left":60}]}"#
        guard case .fwAsks(let e) = try line(good) else { Issue.record("not fw_asks"); return }
        #expect(e.asks.first?.id == 7 && e.asks.first?.direction == "out")
        func with(_ way: String) -> String { good.replacingOccurrences(of: #""port":443"#, with: #""port":443,"direction":\#(way)"#) }
        guard case .fwAsks(let into) = try line(with(#""in""#)) else { Issue.record("not fw_asks"); return }
        #expect(into.asks.first?.direction == "in")
        for bad in [#""both""#, #""""#, "1"] { #expect(throws: (any Error).self) { try line(with(bad)) } }
        #expect(throws: (any Error).self) { try line(#"{"type":"fw_asks","request_id":"1","asks":[]}"#) }
        #expect(throws: (any Error).self) { try line(good.replacingOccurrences(of: #""seconds_left":60"#, with: #""x":1"#)) }
        guard case .fwState(let old) = try line(#"{"type":"fw_state","request_id":"1","enabled":true}"#) else { Issue.record("wrong event"); return }
        #expect(old.strict == nil)
        #expect(throws: (any Error).self) { try line(#"{"type":"fw_state","request_id":"1","strict":"yes"}"#) }
        let sent = try EngineRequest.fwAnswer(question: 9, allow: false).encoded(id: "3")
        #expect(String(decoding: sent, as: UTF8.self) == #"{"answer":"block","question":9,"request_id":"3","type":"fw_answer"}"#)
    }
}
