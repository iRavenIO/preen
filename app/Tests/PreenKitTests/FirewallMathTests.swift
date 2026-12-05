import Foundation
import Testing
@testable import PreenKit

@Suite struct FirewallMathTests {
    @Test func rangeOfIPv4() {
        #expect(FirewallMath.range(of: "93.184.216.34") == "93.184.216.0/24")
        #expect(FirewallMath.range(of: "10.0.0.1") == "10.0.0.0/24")
        #expect(FirewallMath.range(of: "example.org") == nil)
        #expect(FirewallMath.range(of: "") == nil)
    }

    @Test func rangeOfIPv6() {
        #expect(FirewallMath.range(of: "2606:2800:220:1:248:1893:25c8:1946") == "2606:2800:220::/48")
        #expect(FirewallMath.range(of: "2001:db8::1") == "2001:db8::/48")
        #expect(FirewallMath.range(of: "2001:db8:::1") == nil)
    }

    @Test func domainOfHost() {
        #expect(FirewallMath.domain(of: "www.example.org") == "example.org")
        #expect(FirewallMath.domain(of: "a.b.example.org") == "example.org")
        #expect(FirewallMath.domain(of: "example.org") == nil)
        #expect(FirewallMath.domain(of: "localhost") == nil)
    }

    @Test func choicesForALine() {
        let group = NetGroup(key: "com.apple.Safari", name: "Safari", bundleID: "com.apple.Safari", rows: [])
        let line = NetLine(host: "www.example.org", ips: ["93.184.216.34"], country: "us", port: 443,
                           proto: "tcp", direction: "outgoing", count: 1)
        let c = FirewallMath.choices(for: line, in: group)
        #expect(c.map(\.id) == ["host", "domain", "ip", "range", "country", "app"])
        #expect(c.map(\.rule.value) == ["www.example.org", "example.org", "93.184.216.34", "93.184.216.0/24", "US", ""])
        #expect(c.allSatisfy { $0.rule.direction == "out" && $0.rule.action == "block" })
        #expect(c.last?.rule.app == FwApp(bundleID: "com.apple.Safari", name: "Safari"))
        #expect(c.last?.note == FirewallText.needsFilter)
        #expect(c.first?.note == nil)

        // An incoming line with no host and no app: only the address, its range and nothing else.
        let bare = NetLine(host: nil, ips: ["10.0.0.7"], port: 22, proto: "tcp", direction: "incoming", count: 1)
        let b = FirewallMath.choices(for: bare, in: NetGroup(key: "x", name: "sshd", bundleID: nil, rows: []))
        #expect(b.map(\.id) == ["ip", "range"])
        #expect(b.allSatisfy { $0.rule.direction == "in" })
        #expect(FirewallMath.canBlock(line) && FirewallMath.canBlock(bare))
        #expect(!FirewallMath.canBlock(NetLine(host: nil, ips: [], port: 0, proto: "tcp", direction: "listening", count: 1)))
    }
}
