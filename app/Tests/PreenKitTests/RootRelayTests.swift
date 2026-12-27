import Foundation
import Testing
@testable import PreenKit

// The relay between the engine and the helper, with a fake engine side and a fake
// helper. Nothing here connects to the real helper.

/// The engine's side: the calls it asks for, and what the app sends back.
final class FakeRelayTransport: RootRelayTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var states: [String] = []
    private var out: [EngineRequest] = []
    private var feed: AsyncStream<RootCall>.Continuation

    init() { (_, feed) = AsyncStream.makeStream(of: RootCall.self, bufferingPolicy: .unbounded) }

    /// A new stream for each read, as the engine client gives one after each restart.
    var rootCalls: AsyncStream<RootCall> {
        lock.withLock {
            let (s, c) = AsyncStream.makeStream(of: RootCall.self, bufferingPolicy: .unbounded)
            feed = c
            return s
        }
    }
    var helperStates: [String] { lock.withLock { states } }
    var sent: [EngineRequest] { lock.withLock { out } }

    func helperState(ready: Bool, questions: Bool, build: String) async throws -> EngineCall {
        lock.withLock { states.append("\(ready ? "ready" : questions ? "questions" : "none"):\(build)") }
        let (events, cont) = AsyncThrowingStream<EngineEvent, Error>.makeStream()
        cont.finish()
        return EngineCall(id: "hs", events: events)
    }

    func sendRoot(_ request: EngineRequest) async throws { lock.withLock { out.append(request) } }

    /// The engine asks for a call, as the line `root_call`.
    func ask(_ json: String) {
        guard let c = RootCall(line: Data(json.utf8)) else { Issue.record("not a root_call: \(json)"); return }
        hand(c)
    }

    /// Hands over a call as it is, also one that no line could give.
    func hand(_ c: RootCall) { lock.withLock { feed }.yield(c) }
}

/// The helper: answers each request from a closure, which may send events first.
final class FakeRelayHelper: HelperClient, @unchecked Sendable {
    typealias Handler = @Sendable (HelperRequest, @Sendable (Data) -> Void) async -> Result<HelperReply, HelperFailure>
    private let lock = NSLock()
    private var seen: [HelperRequest] = []
    private var limits: [Duration] = []
    private var closes = 0
    private let handler: Handler

    init(_ handler: @escaping Handler) { self.handler = handler }

    var requests: [HelperRequest] { lock.withLock { seen } }
    var timeouts: [Duration] { lock.withLock { limits } }
    var closed: Int { lock.withLock { closes } }

    func ownTeam() -> String? { "AAAAAAAAAA" }
    func close() { lock.withLock { closes += 1 } }
    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> {
        lock.withLock { seen.append(request); limits.append(timeout) }
        return await handler(request, { onEvent?($0) })
    }
}

private func reply(_ json: String) -> Result<HelperReply, HelperFailure> {
    .success(HelperReply(events: [], reply: Data(json.utf8)))
}

private func object(_ data: Data) -> [String: Any] {
    (try? JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
}

/// A gate that a handler waits at until the test opens it.
final class RelayGate: @unchecked Sendable {
    private let lock = NSLock()
    private var open = false
    func release() { lock.withLock { open = true } }
    func wait() async {
        await waitUntil("the relay gate opens") { self.lock.withLock { self.open } }
    }
}

private let scanCall = #"{"call":"c1","modules":["cleanup"],"op":"scan","request_id":"s1","type":"root_call"}"#
private let itemEvent = #"{"id":"c1","type":"item","session":"R1","item":"h1","path":"/Library/Caches/com.example.a","rule":"cleanup.system-caches","module":"cleanup","group":"system-caches","title":"System caches","risk":"review","size":8192,"nominal_size":100,"preselected":false}"#
private let scanDoneReply = #"{"id":"c1","type":"scan_done","session":"R1","items":1,"bytes":8192,"notes":[]}"#

@MainActor
private func relayScene(_ helper: FakeRelayHelper, ready: Bool = true, offers: Bool = true,
                        timeouts: RootRelayTimeouts = RootRelayTimeouts()) async -> (RootRelay, FakeRelayTransport) {
    let t = FakeRelayTransport()
    let relay = RootRelay(transport: t, helper: helper, timeouts: timeouts)
    await relay.engineStarted(capabilities: offers ? ["memory", "root-helper"] : ["memory"])
    if ready { await relay.helperChanged(ready: true, build: "00000100") }
    return (relay, t)
}

@MainActor
struct RootRelayTests {
    @Test func aScanIsCarriedWithItsEventsInOrderAndItsOneReply() async {
        let helper = FakeRelayHelper { _, event in
            event(Data(itemEvent.utf8))
            event(Data(itemEvent.replacingOccurrences(of: "h1", with: "h2").utf8))
            return reply(scanDoneReply)
        }
        let (relay, t) = await relayScene(helper)
        t.ask(scanCall)
        await waitUntil("the reply") { t.sent.count == 3 }
        _ = relay
        // The helper's request: no type, no request_id, no call; the id is the call.
        #expect(object(helper.requests[0].json) as NSDictionary == ["id": "c1", "op": "scan", "modules": ["cleanup"]] as NSDictionary)
        #expect(helper.requests[0].id == "c1")
        guard case .rootEvent(let c1, let e1) = t.sent[0], case .rootEvent(let c2, let e2) = t.sent[1],
              case .rootReply(let c3, let r, let err) = t.sent[2] else { Issue.record("wrong messages \(t.sent)"); return }
        #expect(c1 == "c1" && c2 == "c1" && c3 == "c1")
        #expect(object(e1)["item"] as? String == "h1" && object(e2)["item"] as? String == "h2")
        #expect(r == Data(scanDoneReply.utf8) && err == nil)
    }

    @Test func aPlanAndARunKeepEveryFieldAsTheEngineSentIt() async {
        let helper = FakeRelayHelper { req, _ in reply(#"{"id":"\#(req.id)","type":"ok"}"#) }
        let (_, t) = await relayScene(helper)
        t.ask(#"{"call":"c2","confirmed":{"h1":true},"items":["h1","h2"],"op":"plan","request_id":"p1","session":"R1","type":"root_call"}"#)
        t.ask(#"{"call":"c3","confirm":"abab","dry_run":false,"op":"execute","plan":"Q1","request_id":"x1","type":"root_call"}"#)
        await waitUntil("both replies") { t.sent.count == 2 }
        let byID = Dictionary(uniqueKeysWithValues: helper.requests.map { ($0.id, object($0.json)) })
        #expect(byID["c2"] as NSDictionary? == ["id": "c2", "op": "plan", "session": "R1", "items": ["h1", "h2"], "confirmed": ["h1": true]] as NSDictionary)
        #expect(byID["c3"] as NSDictionary? == ["id": "c3", "op": "execute", "plan": "Q1", "dry_run": false, "confirm": "abab"] as NSDictionary)
    }

    @Test func noRequestCarriesAPathACommandOrAUserID() async {
        let helper = FakeRelayHelper { req, _ in reply(#"{"id":"\#(req.id)","type":"ok"}"#) }
        let (_, t) = await relayScene(helper)
        t.ask(scanCall)
        t.ask(#"{"call":"c2","op":"free","request_id":"f1","type":"root_call"}"#)
        t.ask(#"{"call":"c3","op":"moves","request_id":"m1","type":"root_call"}"#)
        await waitUntil("replies") { t.sent.count == 3 }
        let allowed: Set<String> = ["id", "op", "modules", "session", "items", "confirmed", "plan", "dry_run", "confirm", "request", "record"]
        for r in helper.requests { #expect(Set(object(r.json).keys).isSubset(of: allowed), "\(object(r.json).keys)") }
    }

    @Test func eachOpHasItsOwnSilenceLimit() async {
        let helper = FakeRelayHelper { req, _ in reply(#"{"id":"\#(req.id)","type":"ok"}"#) }
        let (_, t) = await relayScene(helper)
        for (i, op) in ["scan", "plan", "execute", "restore", "free", "moves", "cancel"].enumerated() {
            t.ask(#"{"call":"k\#(i)","op":"\#(op)","request_id":"q","type":"root_call"}"#)
        }
        await waitUntil("replies") { t.sent.count == 7 }
        let limits = Dictionary(uniqueKeysWithValues: zip(helper.requests.map(\.id), helper.timeouts))
        #expect(limits["k0"] == .seconds(180) && limits["k1"] == .seconds(360))
        #expect(limits["k2"] == .seconds(660) && limits["k3"] == .seconds(660))
        #expect(limits["k4"] == .seconds(40) && limits["k5"] == .seconds(40) && limits["k6"] == .seconds(40))
    }

    @Test func aCancelGoesWhileTheScanIsStillRunningAndNamesItsCall() async {
        let gate = RelayGate()
        let helper = FakeRelayHelper { req, _ in
            if req.id == "c1" { await gate.wait(); return reply(#"{"id":"c1","type":"error","code":"cancelled","message":"m"}"#) }
            return reply(#"{"id":"\#(req.id)","type":"ok"}"#)
        }
        let (_, t) = await relayScene(helper)
        t.ask(scanCall)
        await waitUntil("the scan reached the helper") { helper.requests.count == 1 }
        t.ask(#"{"call":"c2","op":"cancel","request":"c1","request_id":"s1","type":"root_call"}"#)
        await waitUntil("the cancel was answered") { t.sent.count == 1 }
        #expect(object(helper.requests[1].json) as NSDictionary == ["id": "c2", "op": "cancel", "request": "c1"] as NSDictionary)
        gate.release()
        await waitUntil("the scan was answered") { t.sent.count == 2 }
        // The helper's error inside the reply is carried as a reply, not turned into something else.
        guard case .rootReply("c1", let r?, nil) = t.sent[1] else { Issue.record("\(t.sent)"); return }
        #expect(object(r)["code"] as? String == "cancelled")
    }

    @Test func aHelperThatIsNotReadyIsNeverAsked() async {
        let helper = FakeRelayHelper { _, _ in reply(scanDoneReply) }
        let (_, t) = await relayScene(helper, ready: false)
        t.ask(scanCall)
        await waitUntil("the answer") { t.sent.count == 1 }
        #expect(t.sent == [.rootReply(call: "c1", reply: nil, error: "no-helper")])
        #expect(helper.requests.isEmpty)
    }

    @Test func aConnectionThatFailsMidRunEndsTheCallAsNoHelperAfterTheEventsItGave() async {
        let helper = FakeRelayHelper { _, event in
            event(Data(itemEvent.utf8))
            return .failure(.connection("the connection ended"))
        }
        let (_, t) = await relayScene(helper)
        t.ask(scanCall)
        await waitUntil("the answer") { t.sent.count == 2 }
        guard case .rootEvent("c1", _) = t.sent[0] else { Issue.record("\(t.sent)"); return }
        #expect(t.sent[1] == .rootReply(call: "c1", reply: nil, error: "no-helper"))
    }

    @Test func silenceIsNoAnswerAndOtherFailuresAreNotThat() async {
        for (failure, code) in [(HelperFailure.timedOut, "no-answer"), (.badReply, "bad-reply"), (.noTeam, "no-helper")] {
            let helper = FakeRelayHelper { _, _ in .failure(failure) }
            let (_, t) = await relayScene(helper)
            t.ask(scanCall)
            await waitUntil("the answer") { t.sent.count == 1 }
            #expect(t.sent == [.rootReply(call: "c1", reply: nil, error: code)])
        }
    }

    @Test func aHelperMessageThatIsNotAnObjectOrIsTooLargeIsNotCarried() async {
        let big = #"{"id":"c1","type":"item","pad":""#+String(repeating: "a", count: RootRelay.maxMessage)+#""}"#
        let helper = FakeRelayHelper { _, event in
            event(Data("[1,2]".utf8))
            event(Data("not json".utf8))
            event(Data(big.utf8))
            event(Data(itemEvent.utf8))
            return reply(scanDoneReply)
        }
        let (relay, t) = await relayScene(helper)
        t.ask(scanCall)
        await waitUntil("the reply") { t.sent.count == 2 }
        #expect(relay.dropped == 3)
        guard case .rootEvent("c1", let e) = t.sent[0] else { Issue.record("\(t.sent)"); return }
        #expect(object(e)["item"] as? String == "h1")
    }

    @Test func aReplyThatIsNotOneObjectIsBadReply() async {
        for raw in ["[]", "x", ""] {
            let helper = FakeRelayHelper { _, _ in .success(HelperReply(events: [], reply: Data(raw.utf8))) }
            let (relay, t) = await relayScene(helper)
            t.ask(scanCall)
            await waitUntil("the answer") { t.sent.count == 1 }
            #expect(t.sent == [.rootReply(call: "c1", reply: nil, error: "bad-reply")])
            #expect(relay.dropped == 1)
        }
    }

    @Test func aCallThatCannotBeMadeIntoARequestIsBadRequest() async {
        // A line that is a root_call but whose body is not an object cannot be built; the call id is still answered.
        let helper = FakeRelayHelper { _, _ in reply(scanDoneReply) }
        let (_, t) = await relayScene(helper)
        let call = RootCall(requestID: "s1", call: "c9", op: "scan", line: Data("[1]".utf8))
        #expect(RootRelay.helperRequest(from: call) == nil)
        t.hand(call)
        await waitUntil("the refusal") { !t.sent.isEmpty }
        #expect(t.sent == [.rootReply(call: "c9", reply: nil, error: "bad-request")])
        #expect(helper.requests.isEmpty)
    }

    // MARK: The state

    @Test func theHelpersStateGoesToTheEngineAtStartAndWhenItChanges() async {
        let helper = FakeRelayHelper { _, _ in reply(scanDoneReply) }
        let t = FakeRelayTransport()
        let relay = RootRelay(transport: t, helper: helper)
        await relay.engineStarted(capabilities: ["root-helper"])
        #expect(t.helperStates == ["none:"])
        await relay.helperChanged(ready: true, build: "00000100")
        await relay.helperChanged(ready: true, build: "00000100")
        #expect(t.helperStates == ["none:", "ready:00000100"], "the same state is not sent twice")
        await relay.helperChanged(ready: false, build: "")
        #expect(t.helperStates.last == "none:")
        // A restart of the engine tells it the state again, even though it did not change.
        await relay.engineStarted(capabilities: ["root-helper"])
        #expect(t.helperStates.last == "none:" && t.helperStates.count == 4)
    }

    /// Every op the engine can ask for, read from its code.
    private static func engineOps(file: String = #filePath) throws -> [String] {
        var root = URL(fileURLWithPath: file)
        for _ in 0..<4 { root.deleteLastPathComponent() }
        let folder = root.appendingPathComponent("core/serve")
        var ops: Set<String> = []
        for name in try FileManager.default.contentsOfDirectory(atPath: folder.path)
        where name.hasSuffix(".go") && !name.hasSuffix("_test.go") {
            let text = try String(contentsOf: folder.appendingPathComponent(name), encoding: .utf8)
            for match in text.matches(of: /\bop[A-Z]\w*\s*=\s*"([a-z_]+)"/) { ops.insert(String(match.1)) }
        }
        return ops.sorted()
    }

    @Test func aPollForAgentEventsHasMoreTimeThanTheHelperHoldsIt() {
        #expect(RootRelayTimeouts().silence(for: "agent_events") > .seconds(25))
        #expect(!RootRelay.longOps.contains("agent_events"))
    }

    @Test func aWaitingPollHoldsUpNoOtherCall() async throws {
        let (gate, open) = AsyncStream.makeStream(of: Void.self)
        let helper = FakeRelayHelper { req, _ in
            if object(req.json)["op"] as? String == "agent_events" { for await _ in gate {} }
            return reply(#"{"id":"\#(req.id)","type":"ok"}"#)
        }
        let (_, t) = await relayScene(helper)
        t.ask(#"{"call":"c1","op":"agent_events","request_id":"t1","type":"root_call","after":0,"wait":20}"#)
        t.ask(#"{"call":"c2","op":"agent_follow","request_id":"t2","type":"root_call","procs":[]}"#)
        await waitUntil("the second call is answered while the first waits") { t.sent.count == 1 }
        if case .rootReply("c2", _?, nil)? = t.sent.first {} else { Issue.record("not the answer of the second call: \(t.sent)") }
        open.finish()
        await waitUntil("the poll is answered") { t.sent.count == 2 }
    }

    @Test func aPersonWhoIsNoAdministratorSendsTheQuestionAndCutOpsAndNothingElse() async throws {
        let ops = try Set(Self.engineOps()).union(["agent_follow", "agent_events"]).sorted()
        #expect(ops.count >= 30 && ops.contains("fw_asks") && ops.contains("execute"))
        let helper = FakeRelayHelper { req, _ in reply(#"{"id":"\#(req.id)","type":"ok"}"#) }
        let (relay, t) = await relayScene(helper, ready: false)
        await relay.helperChanged(ready: false, questions: true, build: "")
        #expect(t.helperStates.last == "questions:")
        for (i, op) in ops.enumerated() {
            t.ask(#"{"call":"c\#(i)","op":"\#(op)","request_id":"t\#(i)","type":"root_call"}"#)
        }
        await waitUntil("every call answered") { t.sent.count == ops.count }
        #expect(Set(helper.requests.compactMap { object($0.json)["op"] as? String }) == ["agent_events", "agent_follow", "fw_answer", "fw_asks", "net_cut", "net_cuts", "net_uncut"])
        #expect(helper.requests.count == 7)
        let refused = t.sent.filter { if case .rootReply(_, _, let e) = $0 { e == "no-helper" } else { false } }
        #expect(refused.count == ops.count - 7)
        // Back to none, these are gone as well.
        await relay.helperChanged(ready: false, build: "")
        t.ask(#"{"call":"z","op":"fw_asks","request_id":"z","type":"root_call"}"#)
        await waitUntil("the refusal") { t.sent.count == ops.count + 1 }
        #expect(helper.requests.count == 7)
    }

    @Test func aCallThatIsOpenWhenOnlyTheQuestionsAreLeftEndsAsNoHelper() async {
        let (gate, open) = AsyncStream.makeStream(of: Void.self)
        let helper = FakeRelayHelper { _, event in
            for await _ in gate {}
            event(Data(itemEvent.utf8))
            return reply(scanDoneReply)
        }
        let (relay, t) = await relayScene(helper)
        t.ask(scanCall)
        await waitUntil("the request") { helper.requests.count == 1 }
        await relay.helperChanged(ready: false, questions: true, build: "")
        open.finish()
        await waitUntil("the end") { !t.sent.isEmpty && relay.openCalls == 0 }
        #expect(t.sent == [.rootReply(call: "c1", reply: nil, error: "no-helper")])
    }

    @Test func anEngineWithoutTheCapabilityIsLeftAlone() async {
        let helper = FakeRelayHelper { _, _ in reply(scanDoneReply) }
        let (relay, t) = await relayScene(helper, ready: false, offers: false)
        await relay.helperChanged(ready: true, build: "00000100")
        t.ask(scanCall)
        for _ in 0..<50 { await Task.yield() }
        #expect(t.helperStates.isEmpty)
        #expect(helper.requests.isEmpty && t.sent.isEmpty)
    }

    @Test func aNewEngineClosesTheConnectionTheOldOneUsed() async {
        let helper = FakeRelayHelper { _, _ in reply(scanDoneReply) }
        let (relay, _) = await relayScene(helper)
        let before = helper.closed
        await relay.engineStarted(capabilities: ["root-helper"])
        #expect(helper.closed == before + 1, "a scan of the old engine ends with the connection")
    }

    @Test func theRequestOfACallDropsOnlyTheThreeEnvelopeFields() {
        let call = RootCall(line: Data(#"{"call":"c7","dry_run":true,"op":"restore","record":"m-1","request_id":"t1","type":"root_call"}"#.utf8))!
        let req = RootRelay.helperRequest(from: call)
        #expect(req.map { object($0.json) as NSDictionary } == ["id": "c7", "op": "restore", "record": "m-1", "dry_run": true] as NSDictionary)
    }

    @Test func helperRequestPassesTheKeepListUnchanged() {
        let keep = ["a b", "caf\u{E9}", ""]
        let obj: [String: Any] = ["type": "root_call", "request_id": "t1", "call": "c8", "op": "protect_scan", "keep": keep]
        let line = try! JSONSerialization.data(withJSONObject: obj)
        let req = RootRelay.helperRequest(from: RootCall(line: line)!)
        let o = req.map { object($0.json) }
        #expect(o?["keep"] as? [String] == keep)
        #expect(o?["type"] == nil && o?["request_id"] == nil && o?["call"] == nil)
        #expect(o?["id"] as? String == "c8")
    }

    @Test func helperRequestWithoutKeepHasNoKeepKey() {
        let call = RootCall(line: Data(#"{"call":"c8","op":"protect_scan","request_id":"t1","type":"root_call"}"#.utf8))!
        let o = RootRelay.helperRequest(from: call).map { object($0.json) }
        #expect(o != nil && o?["keep"] == nil)
    }

    // MARK: Engine generations, giving up, failures

    @Test func aCallOfAnOldEngineNeverReachesTheNewOneUnderTheSameCallID() async {
        let gate = RelayGate(), done = RelayGate()
        let helper = FakeRelayHelper { _, event in
            event(Data(itemEvent.utf8))
            await gate.wait()
            event(Data(itemEvent.replacingOccurrences(of: "h1", with: "late").utf8))
            done.release()
            return reply(scanDoneReply)
        }
        let (relay, t) = await relayScene(helper)
        t.ask(scanCall)
        await waitUntil("the first event") { t.sent.count == 1 }
        // The engine restarts while the scan streams. The new engine numbers its calls from c1 again.
        await relay.engineStarted(capabilities: ["root-helper"])
        #expect(relay.openCalls == 0, "the old calls are forgotten")
        gate.release()
        await done.wait()
        // The same call id on the new engine works, and gets only its own answers.
        await relay.helperChanged(ready: true, build: "00000100")
        t.ask(scanCall)
        await waitUntil("the new call's answers") { t.sent.count >= 4 }
        #expect(t.sent.count == 4, "no late event or reply of the old call was sent: \(t.sent)")
        guard t.sent.count >= 4, case .rootReply("c1", _?, nil) = t.sent[3] else { Issue.record("\(t.sent)"); return }
    }

    @Test func whenTheRelayGivesUpOnAScanItAsksTheHelperToCancelItOnTheSameConnection() async {
        let helper = FakeRelayHelper { req, _ in
            req.id == "c1" ? .failure(.timedOut) : reply(#"{"id":"\#(req.id)","type":"ok"}"#)
        }
        let (_, t) = await relayScene(helper)
        t.ask(scanCall)
        await waitUntil("the answer") { t.sent.count == 1 }
        #expect(t.sent == [.rootReply(call: "c1", reply: nil, error: "no-answer")])
        let ids = helper.requests.map(\.id)
        #expect(ids == ["c1", "z-c1"])
        #expect(object(helper.requests[1].json) as NSDictionary == ["id": "z-c1", "op": "cancel", "request": "c1"] as NSDictionary)
        // A short call that falls silent has no slot to give back: no cancel.
        let h2 = FakeRelayHelper { _, _ in .failure(.timedOut) }
        let (_, t2) = await relayScene(h2)
        t2.ask(#"{"call":"c5","op":"free","request_id":"f","type":"root_call"}"#)
        await waitUntil("the answer") { t2.sent.count == 1 }
        #expect(h2.requests.map(\.id) == ["c5"])
    }

    @Test func aFailedConnectionAsksTheWindowToLookAtTheHelperAgain() async {
        let helper = FakeRelayHelper { _, _ in .failure(.connection("down")) }
        let t = FakeRelayTransport()
        let relay = RootRelay(transport: t, helper: helper)
        let looked = RelayGate()
        relay.onConnectionFailure = { looked.release() }
        await relay.engineStarted(capabilities: ["root-helper"])
        await relay.helperChanged(ready: true, build: "00000100")
        t.ask(scanCall)
        await looked.wait()
        await waitUntil("the answer") { t.sent.count == 1 }
        #expect(t.sent == [.rootReply(call: "c1", reply: nil, error: "no-helper")])
    }

    @Test func theOpenCallsAreCountedWhileTheyRun() async {
        let gate = RelayGate()
        let helper = FakeRelayHelper { _, _ in await gate.wait(); return reply(scanDoneReply) }
        let (relay, t) = await relayScene(helper)
        #expect(relay.openCalls == 0)
        t.ask(scanCall)
        await waitUntil("the call is open") { relay.openCalls == 1 }
        gate.release()
        await waitUntil("the call ended") { relay.openCalls == 0 }
    }
}
