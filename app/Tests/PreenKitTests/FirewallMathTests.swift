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

    @Test func domainOfACoUkHostIsThreeLabels() {
        #expect(FirewallMath.domain(of: "www.example.co.uk") == "example.co.uk")
        #expect(FirewallMath.domain(of: "a.b.example.com.au") == "example.com.au")
        #expect(FirewallMath.domain(of: "cdn.example.co.jp") == "example.co.jp")
        #expect(FirewallMath.domain(of: "example.co.uk") == nil, "the host is the domain already")
        #expect(FirewallMath.domain(of: "www.example.org") == "example.org")
    }

    @Test func aPublicSuffixAloneGivesNoDomain() {
        #expect(FirewallMath.domain(of: "co.uk") == nil)
        #expect(FirewallMath.domain(of: "com.au") == nil)
        for suffix in FirewallPublicSuffix.twoLabel { #expect(FirewallMath.domain(of: suffix) == nil, "\(suffix)") }
        #expect(FirewallPublicSuffix.twoLabel.count >= 55)
    }

    @Test func anAddressOrSingleLabelGivesNoDomain() {
        #expect(FirewallMath.domain(of: "93.184.216.34") == nil)
        #expect(FirewallMath.domain(of: "2001:db8::1") == nil)
        #expect(FirewallMath.domain(of: "localhost") == nil)
        #expect(FirewallMath.domain(of: "") == nil)
    }

    @Test func domainIgnoresCaseAndATrailingDot() {
        #expect(FirewallMath.domain(of: "WWW.Example.CO.UK.") == "example.co.uk")
        #expect(FirewallMath.domain(of: "WWW.Example.Org.") == "example.org")
        #expect(FirewallMath.domain(of: "Co.UK.") == nil)
    }

    @Test func theBlockSheetOffersNoAppChoiceWithoutAFilter() {
        let group = NetGroup(key: "com.apple.Safari", name: "Safari", bundleID: "com.apple.Safari", rows: [])
        let line = NetLine(host: "www.example.co.uk", ips: ["93.184.216.34"], country: "us", port: 443,
                           proto: "tcp", direction: "outgoing", count: 1)
        let c = FirewallMath.choices(for: line, in: group)
        #expect(!c.contains { $0.rule.kind == "app" || $0.rule.app != nil })
        #expect(c.map(\.rule.value).contains("example.co.uk"))
        #expect(!c.map(\.rule.value).contains("co.uk"))
    }

    @Test func choicesForALine() {
        let group = NetGroup(key: "com.apple.Safari", name: "Safari", bundleID: "com.apple.Safari", rows: [])
        let line = NetLine(host: "www.example.org", ips: ["93.184.216.34"], country: "us", port: 443,
                           proto: "tcp", direction: "outgoing", count: 1)
        let c = FirewallMath.choices(for: line, in: group)
        #expect(c.map(\.id) == ["host", "domain", "ip", "range", "country"])
        #expect(c.map(\.rule.value) == ["www.example.org", "example.org", "93.184.216.34", "93.184.216.0/24", "US"])
        #expect(c.allSatisfy { $0.rule.direction == "out" && $0.rule.action == "block" })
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
