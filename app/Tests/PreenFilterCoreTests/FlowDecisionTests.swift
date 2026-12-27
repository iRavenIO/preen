import Testing

@testable import PreenFilterCore

private func answer(_ f: FlowFacts, _ rules: [FilterRule] = [], strict: Bool = false) -> FlowAnswer {
    decide(f, rules: FilterRules(rules)!, strict: strict, own: ownCode)
}

private let blocked = FlowAnswer.block(ruleID(1))

@Suite struct FlowDecisionTests {
    @Test func fitByIdentifier() {
        let rules = [rule(1, .block, "COM.Example.APP")]
        #expect(answer(flow(), rules) == blocked)
        #expect(answer(flow(app("com.example.other")), rules) == .allow(.notStrict))
        var helper = app("com.example.app")
        helper.identifier = "com.example.helper"
        #expect(answer(flow(helper), rules) == blocked)
        helper.bundleID = nil
        helper.identifier = "com.example.app"
        #expect(answer(flow(helper), rules) == blocked)
        // A Kelvin sign is not a k.
        #expect(answer(flow(app("com.\u{212A}it")), [rule(1, .block, "com.kit")]) == .allow(.notStrict))
    }

    @Test func allowNeedsProof() {
        let plain = [rule(1, .allow)]
        #expect(answer(flow(), plain, strict: true) == .ask)
        #expect(answer(flow(app(team: nil, apple: true)), plain, strict: true) == .allow(.rule(ruleID(1))))
        // A stranger, or a broken signature, claiming to be Apple's.
        #expect(answer(flow(app(team: nil, valid: false, apple: true)), plain, strict: true) == .ask)
        #expect(answer(flow(app(team: nil)), plain, strict: true) == .ask)
        let teamed = [rule(1, .allow, team: teamA)]
        #expect(answer(flow(), teamed, strict: true) == .allow(.rule(ruleID(1))))
        #expect(answer(flow(app(team: teamB)), teamed, strict: true) == .ask)
        #expect(answer(flow(app(valid: false)), teamed, strict: true) == .ask)
        #expect(answer(flow(app(team: nil, apple: true)), teamed) == .allow(.notStrict))
    }

    @Test func blockIsNotEscaped() {
        let teamed = [rule(1, .block, team: teamA)]
        #expect(answer(flow(), teamed) == blocked)
        #expect(answer(flow(app(valid: false)), teamed) == blocked)
        #expect(answer(flow(app(team: teamB, valid: false)), teamed) == blocked)
        #expect(answer(flow(app(team: nil)), teamed) == blocked)
        #expect(answer(flow(app(team: teamB)), teamed) == .allow(.notStrict))
    }

    @Test func blockWins() {
        let rules = [rule(2, .allow, team: teamA), rule(1, .block)]
        #expect(answer(flow(), rules) == blocked)
        #expect(answer(flow(), rules.reversed()) == blocked)
    }

    @Test func targetsAndDirection() {
        let port = [rule(1, .block, kind: .port, value: "udp 1900-1910")]
        #expect(answer(flow(port: 1900, proto: .udp), port) == blocked)
        #expect(answer(flow(port: 1910, proto: .udp), port) == blocked)
        #expect(answer(flow(port: 1899, proto: .udp), port) == .allow(.notStrict))
        #expect(answer(flow(port: 1911, proto: .udp), port) == .allow(.notStrict))
        #expect(answer(flow(port: 1900, proto: .tcp), port) == .allow(.notStrict))
        #expect(answer(flow(port: 1900, proto: .other), port) == .allow(.notStrict))
        let ip = [rule(1, .block, kind: .ip, value: "::ffff:93.184.216.34")]
        #expect(answer(flow(), ip) == blocked)
        #expect(answer(flow(to: "93.184.216.35"), ip) == .allow(.notStrict))
        let range = [rule(1, .block, kind: .range, value: "93.184.216.7/24")]
        #expect(answer(flow(), range) == blocked)
        #expect(answer(flow(to: "93.184.217.1"), range) == .allow(.notStrict))
        for (direction, way, hit) in [
            (FilterDirection.inbound, FlowWay.inbound, true), (.inbound, .out, false), (.out, .out, true),
            (.out, .inbound, false), (.both, .inbound, true),
        ] {
            let r = [rule(1, .block, direction: direction)]
            #expect((answer(flow(way: way), r) == blocked) == hit)
        }
    }

    @Test func order() {
        let block = [rule(1, .block), rule(2, .block, "dev.koushamad.preen")]
        let preen = app("dev.koushamad.preen", team: teamB)
        #expect(answer(flow(preen), block, strict: true) == .allow(.own))
        // Somebody else's program with Preen's identifier is not Preen.
        for fake in [app("dev.koushamad.preen"), app("dev.koushamad.preen", team: teamB, valid: false)] {
            #expect(answer(flow(fake), block, strict: true) == .block(ruleID(2)))
        }
        #expect(answer(flow(app("dev.koushamad.other", team: teamB)), strict: true) == .ask)
        #expect(answer(flow(to: "127.0.0.1"), block, strict: true) == .allow(.loopback))
        #expect(answer(flow(to: "::1"), block, strict: true) == .allow(.loopback))
        #expect(answer(flow(to: "192.168.1.2"), block, strict: true) == blocked)
        #expect(answer(flow(to: "192.168.1.2"), strict: true) == .allow(.local))
        #expect(answer(flow(app(team: nil, apple: true)), strict: true) == .allow(.apple))
        #expect(answer(flow(app(team: nil, valid: false, apple: true)), strict: true) == .ask)
        #expect(answer(flow(nil), block, strict: true) == .ask)
        #expect(answer(flow(nil), block) == .allow(.notStrict))
    }

    @Test func refusedTables() {
        let bad: [FilterRule] = [
            rule(1, .block, ""), rule(1, .block, "a b"), rule(1, .block, String(repeating: "a", count: 256)),
            rule(1, .block, team: "short"), rule(1, .block, team: "abcde12345"), rule(1, .block, value: "x"),
        ]
        for r in bad { #expect(FilterRules([rule(9, .block), r]) == nil, "\(r)") }
        var id = rule(1, .block)
        id.id = "ABC"
        #expect(FilterRules([id]) == nil)
        #expect(FilterRules([rule(1, .block), rule(1, .allow)]) == nil)
        let values: [(FilterKind, [String], [String])] = [
            (
                .port, ["tcp 1", "udp 65535", "tcp 5-5", "tcp 1-2"],
                ["tcp 0", "tcp 65536", "tcp 01", "icmp 1", "tcp  1", "tcp 2-1", "tcp 1-", "tcp -1", "tcp 1-2-3", "tcp", "TCP 1"]
            ),
            (.ip, ["1.2.3.4", "2001:db8::1"], ["127.0.0.1", "::1", "0.0.0.0", "::", "::ffff:127.0.0.1", "1.2.3", "a.com"]),
            (
                .range, ["10.0.0.0/8", "1.2.3.4/32", "2001::/16", "::ffff:10.0.0.0/104"],
                ["10.0.0.0/7", "1.2.3.4/33", "127.0.0.0/8", "0.0.0.0/8", "2001::/15", "::/64", "::ffff:1.0.0.0/95", "1.2.3.4", "1.2.3.4/08", "1.2.3.4/+8"]
            ),
        ]
        for (kind, good, wrong) in values {
            for v in good { #expect(FilterRules([rule(1, .block, kind: kind, value: v)]) != nil, "\(v)") }
            for v in wrong { #expect(FilterRules([rule(1, .block, kind: kind, value: v)]) == nil, "\(v)") }
        }
        let many = (0..<filterMaxRules).map { rule($0, .block) }
        #expect(FilterRules(many)?.count == filterMaxRules)
        #expect(FilterRules(many + [rule(filterMaxRules, .block)]) == nil)
    }
}
