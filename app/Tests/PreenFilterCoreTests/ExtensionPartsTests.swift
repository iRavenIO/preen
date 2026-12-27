import Foundation
import Testing

@testable import PreenFilterCore

@Suite struct ExtensionPartsTests {
    @Test func endsFromText() {
        #expect(FlowEnd(host: "93.184.216.34", port: "443") == FlowEnd(address: [93, 184, 216, 34], port: 443))
        #expect(FlowEnd(host: "fe80::1%en0", port: "80").address.count == 16)
        let named = FlowEnd(host: "example.com", port: "80")
        #expect(named.address.isEmpty && named.name == "example.com")
        #expect(FlowEnd(host: "0.0.0.0", port: "0").address.isEmpty)
        #expect(FlowEnd(host: "::", port: "70000").port == 0)
    }

    @Test func factsUseThePortTheRulesMean() {
        let far = FlowEnd(address: [1, 2, 3, 4], port: 443)
        let out = flowFacts(
            app: app(), program: nil, inbound: false, socketProtocol: 6, remote: far, localPort: 50000, hostname: "a.b")
        #expect(out.port == 443 && out.proto == .tcp && out.way == .out && out.host == "a.b")
        let into = flowFacts(
            app: nil, program: nil, inbound: true, socketProtocol: 17, remote: far, localPort: 22, hostname: "")
        #expect(into.port == 22 && into.proto == .udp && into.way == .inbound && into.host == nil)
    }

    @Test func aFlowWithNoKnownEndKeepsItsApp() {
        let facts = flowFacts(
            app: app(), program: nil, inbound: false, socketProtocol: 1, remote: nil, localPort: nil, hostname: nil)
        #expect(facts.address.isEmpty && facts.proto == .other && !facts.isLoopback && !facts.isLocal)
        let rules = FilterRules([rule(1, .block)])!
        #expect(decide(facts, rules: rules, strict: false, own: .nobody) == .block(ruleID(1)))
    }

    @Test func udpThatMacOSDroppedIsNotResumed() {
        #expect(mayResume(.udp, waited: 9 * second))
        #expect(!mayResume(.udp, waited: 10 * second))
        #expect(mayResume(.tcp, waited: 60 * second))
        #expect(resumeDelay(waited: 0) == 100_000_000)
        #expect(resumeDelay(waited: second) == 0)
    }

    @Test func theTableFindsBothWaysAndForgets() {
        var table = FlowTable<Int>(limit: 4)
        let uuid = UUID()
        let (id, out) = table.add(uuid, 7, proto: .tcp)
        #expect(out.isEmpty && table.id(uuid) == id && table.entry(id)?.value == 7)
        #expect(table.add(uuid, 8, proto: .tcp).id == id && table.count == 1)
        table.remove(id)
        #expect(table.count == 0 && table.id(uuid) == nil && table.entry(id) == nil)
    }

    @Test func theOldestGoesButNeverAPausedOne() {
        var table = FlowTable<Int>(limit: 3)
        let first = table.add(UUID(), 1, proto: .tcp).id
        table.pause(first, at: 5)
        let second = table.add(UUID(), 2, proto: .tcp).id
        _ = table.add(UUID(), 3, proto: .tcp)
        var put: [UInt64] = []
        for n in 4...20 { put += table.add(UUID(), n, proto: .tcp).out }
        #expect(table.count == 3)
        #expect(put.first == second && !put.contains(first))
        #expect(table.paused == [first])
        #expect(table.resume(first)?.pausedAt == 5)
        // Resumed once; a second answer finds nothing to resume.
        #expect(table.resume(first) == nil)
    }

    @Test func theCacheIsBounded() {
        var cache = BoundedCache<Int, Int>(limit: 2)
        for n in 1...5 { cache.keep(n, n) }
        cache.keep(5, 50)
        #expect(cache.count == 2 && cache[3] == nil && cache[4] == 4 && cache[5] == 50)
    }

    @Test func pausesGrowToHalfAMinute() {
        var pauses = Pauses()
        #expect((0..<7).map { _ in pauses.take() } == [1, 2, 4, 8, 16, 30, 30])
        pauses.reset()
        #expect(pauses.take() == 1)
    }

    private func signed(intact: Bool, teamProven: Bool, apple: Bool = false, team: String? = teamA) -> CodeFacts {
        codeFacts(
            SigningRead(
                identifier: "com.example.app", claimedTeam: team, hash: [0x0A, 0xFF], path: "/x/tool",
                intact: intact, teamProven: teamProven, apple: apple),
            claim: nil)
    }

    @Test func aTeamNeedsAWholeSignatureThatApplesChainVouchesFor() {
        #expect(signed(intact: true, teamProven: true).validTeam == teamA)
        // Signed by its own maker and naming somebody's team.
        #expect(signed(intact: true, teamProven: false).team == nil)
        // Changed after it was signed.
        #expect(signed(intact: false, teamProven: true).team == nil)
        #expect(signed(intact: true, teamProven: true, team: "x\" or anchor").team == nil)
        #expect(!signed(intact: false, teamProven: true, apple: true).validApple)
        let forged = signed(intact: true, teamProven: false)
        #expect(FilterRules([rule(1, .allow, team: teamA)])!.match(flow(forged)) == nil)
        #expect(forged.codeID == "0aff" && forged.name == "tool")
    }

    @Test func theTeamRequirementHoldsTheChainAndTheTeam() {
        #expect(
            teamRequirement(teamA)
                == "anchor apple generic and (certificate leaf[field.1.2.840.113635.100.6.1.9] exists"
                + " or certificate leaf[subject.OU] = \"ABCDE12345\")")
        #expect(teamRequirement("\" or anchor apple") == nil)
        #expect(teamRequirement("") == nil)
    }

    @Test func theClaimOfAnApp() throws {
        let plist = try PropertyListSerialization.data(
            fromPropertyList: ["CFBundleIdentifier": "com.example.app", "CFBundleName": "Example"], format: .binary,
            options: 0)
        #expect(appClaim(plist)?.bundleID == "com.example.app")
        #expect(appClaim(plist)?.name == "Example")
        let bad = try PropertyListSerialization.data(
            fromPropertyList: ["CFBundleIdentifier": "not an identifier"], format: .xml, options: 0)
        #expect(appClaim(bad)?.bundleID == nil)
        #expect(appClaim(Data("nonsense {".utf8)) == nil)
        #expect(appClaim(Data(count: infoPlistMaxBytes + 1)) == nil)
    }

    @Test func theEngineSaysWhetherATickIsNeeded() {
        let line = Line()
        let engine = FilterEngine(build: "1", line: line, flows: line)
        #expect(!engine.hasWork)
        _ = engine.newFlow(1, flow(), now: 0, time: 0)
        #expect(!engine.hasWork)
        engine.ended(1, bytesIn: 1, bytesOut: 2, time: 0)
        #expect(engine.hasWork)
    }
}
