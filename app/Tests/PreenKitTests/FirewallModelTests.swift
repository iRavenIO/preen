import Foundation
import Testing
@testable import PreenKit

private let rule1 = FwRule(id: "0123456789abcdef", kind: "domain", value: "example.org")

private func state(enabled: Bool = false, rules: [FwRule] = [rule1]) -> FwState {
    FwState(requestID: "x", enabled: enabled, active: enabled, rules: rules,
            lists: [FwList(id: "trackers", on: false), FwList(id: "malware", on: false)])
}

private func reply(_ s: FwState) -> Step { .event(.fwState(s)) }
private func failure(_ code: String, _ message: String) -> Step {
    .event(.error(ErrorEvent(requestID: "x", code: code, message: message)))
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct FirewallModelTests {
    /// Remove Helper must not leave the rules loaded.
    @Test func theFirewallIsTurnedOffBeforeTheHelperGoes() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state(enabled: true))])
        e.script("fw_enable", [reply(state())])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        #expect(await m.turnOffForRemoval() == nil)
        #expect(e.requests.contains(.fwEnable(on: false)))

        let e2 = ScriptedEngine()
        e2.script("fw_list", [reply(state(enabled: true))])
        e2.script("fw_enable", [failure("fw-failed", "no")])
        let kept = FirewallModel(client: e2, ownerCheck: FakeOwnerCheck(.approved))
        #expect(await kept.turnOffForRemoval() == HelperText.firewallStays)
    }

    @Test func loadsState() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state(enabled: true))])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        #expect(m.state == .loading)
        await m.screenAppeared()
        #expect(m.state == .ready(state(enabled: true)))
        #expect(m.isOn)
        #expect(m.line == nil)
        #expect(e.requests == [.fwList])
    }

    @Test func noHelperState() async {
        let e = ScriptedEngine()
        e.script("fw_list", [failure("fw-no-helper", "The firewall needs Preen's helper. Switch it on in Settings.")])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        await m.load()
        #expect(m.state == .noHelper)
        #expect(m.line == nil)
    }

    @Test func enableAsksOwnerFirst() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state())])
        e.script("fw_enable", [reply(state(enabled: true))])
        let owner = FakeOwnerCheck(.approved)
        let m = FirewallModel(client: e, ownerCheck: owner)
        await m.load()
        let out = await m.setOn(true)
        #expect(out == .done)
        #expect(owner.reasons == [OwnerText.firewallOn])
        #expect(e.requests == [.fwList, .fwEnable(on: true)])
        #expect(m.isOn)
        _ = await m.setOn(false)
        #expect(owner.reasons == [OwnerText.firewallOn, OwnerText.firewallOff])
    }

    @Test func notApprovedSendsNothing() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state())])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.cancelled))
        await m.load()
        #expect(await m.setOn(true) == .notApproved(OwnerText.notApproved))
        #expect(await m.add(FwNewRule(kind: "host", value: "a.example.org")) == .notApproved(OwnerText.notApproved))
        #expect(await m.remove(id: rule1.id) == .notApproved(OwnerText.notApproved))
        #expect(await m.setList("trackers", on: true) == .notApproved(OwnerText.notApproved))
        #expect(e.requests == [.fwList])
        #expect(m.line == OwnerText.notApproved)
        #expect(m.state == .ready(state()))
    }

    @Test func addSendsRuleAndTakesReply() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state(rules: []))])
        e.script("fw_change", [reply(state())])
        let owner = FakeOwnerCheck(.approved)
        let m = FirewallModel(client: e, ownerCheck: owner)
        await m.load()
        let r = FwNewRule(kind: "domain", value: "example.org")
        #expect(await m.add(r) == .done)
        #expect(owner.reasons == [OwnerText.firewallAdd])
        #expect(e.requests.last == .fwChange(change: "add", rule: r, ruleID: nil))
        #expect(m.current?.rules == [rule1])
        #expect(!m.busy)
    }

    @Test func badRequestKeepsStateAndSaysWhy() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state())])
        e.script("fw_change", [failure("bad-request", "A country is two letters, such as DE.")])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        await m.load()
        let out = await m.add(FwNewRule(kind: "country", value: "Germany"))
        #expect(out == .badRequest("A country is two letters, such as DE."))
        #expect(m.line == "A country is two letters, such as DE.")
        #expect(m.state == .ready(state()))
    }

    @Test func removeSendsRuleID() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state())])
        e.script("fw_change", [reply(state(rules: []))])
        let owner = FakeOwnerCheck(.approved)
        let m = FirewallModel(client: e, ownerCheck: owner)
        await m.load()
        #expect(await m.remove(id: rule1.id) == .done)
        #expect(owner.reasons == [OwnerText.firewallRemove])
        #expect(e.requests.last == .fwChange(change: "remove", rule: nil, ruleID: "0123456789abcdef"))
        #expect(m.current?.rules == [])
    }

    @Test func listSwitchSendsListAndOn() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state())])
        var on = state(); on.lists[0].on = true
        e.script("fw_lists", [reply(on)])
        let owner = FakeOwnerCheck(.approved)
        let m = FirewallModel(client: e, ownerCheck: owner)
        await m.load()
        #expect(await m.setList("trackers", on: true) == .done)
        #expect(owner.reasons == [OwnerText.firewallList])
        #expect(e.requests.last == .fwLists(list: "trackers", on: true))
        #expect(m.current?.lists.first == FwList(id: "trackers", on: true))
    }

    @Test func oneChangeAtATime() async {
        let e = ScriptedEngine()
        e.script("fw_list", [reply(state())])
        e.script("fw_enable", [.hold])
        let m = FirewallModel(client: e, ownerCheck: FakeOwnerCheck(.approved))
        await m.load()
        let first = Task { await m.setOn(true) }
        await waitUntil("the switch is being set") { m.busy && e.requests.contains(.fwEnable(on: true)) }
        #expect(await m.add(FwNewRule(kind: "host", value: "a.example.org")) == .busy)
        #expect(await m.setList("malware", on: true) == .busy)
        e.push(.fwState(state(enabled: true)))
        #expect(await first.value == .done)
        #expect(!m.busy)
        #expect(e.requests == [.fwList, .fwEnable(on: true)])
    }

    @Test func clientRefusesWithoutCapability() async throws {
        for caps in ["[]", #"["firewall"]"#] {
            let log = #"printf '%s\n' "$line" >> "$0.log""#
            let state = #"printf '{"type":"fw_state","request_id":"%s","enabled":false,"engine":"pf","active":false,"rules":[],"lists":[],"cut":false,"truncated":false}\n' "$id""#
            let arms = """
            hello) printf '{"type":"hello","request_id":"%s","protocol":1,"version":"fake","capabilities":\(caps)}\n' "$id"; \(log);;
            fw_list) \(log); \(state);;
            fw_change) \(log); \(state);;
            fw_enable) \(log); \(state);;
            fw_lists) \(log); \(state);;
            """
            let fake = try FakeEngine(arms: arms)
            defer { fake.cleanup() }
            let client = fake.client()
            try await hello(client)
            func refused(_ op: () async throws -> FwState) async -> Bool {
                do { _ = try await op(); return false } catch EngineError.engine(let code, _) { return code == "unsupported" } catch { return false }
            }
            let has = caps != "[]"
            let r = [
                await refused { try await client.firewallState() },
                await refused { try await client.firewallAdd(FwNewRule(kind: "host", value: "a.example.org")) },
                await refused { try await client.firewallRemove(id: "0123456789abcdef") },
                await refused { try await client.firewallEnable(true) },
                await refused { try await client.firewallList("trackers", on: true) },
            ]
            #expect(r.allSatisfy { $0 == !has }, "firewall requests with \(caps): \(r)")
            try await stop(client)
            let written = try String(contentsOf: fake.script.appendingPathExtension("log"), encoding: .utf8)
                .split(separator: "\n").map(String.init)
            let types = written.compactMap { l -> String? in
                guard let r = l.range(of: #""type":""#) else { return nil }
                return String(l[r.upperBound...].prefix { $0 != "\"" })
            }
            let want = ["hello"] + (has ? ["fw_list", "fw_change", "fw_change", "fw_enable", "fw_lists"] : [])
            #expect(types == want, "what reached the engine with \(caps): \(types)")
        }
    }
}
