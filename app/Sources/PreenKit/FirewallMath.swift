import Foundation

/// One choice of the Block sheet: what it says and the rule it adds.
public struct FirewallChoice: Equatable, Identifiable, Sendable {
    /// The kind of the rule; one choice per kind.
    public var id: String { rule.kind }
    public var title: String
    /// A quiet line under the choice, or nil.
    public var note: String?
    public var rule: FwNewRule

    public init(title: String, note: String? = nil, rule: FwNewRule) {
        self.title = title; self.note = note; self.rule = rule
    }
}

/// The address arithmetic and the choices of the Block sheet, decided from the connection alone.
public enum FirewallMath {
    /// True when a connection line can be blocked: it talks to another machine.
    public static func canBlock(_ line: NetLine) -> Bool {
        line.direction == "outgoing" || line.direction == "incoming"
    }

    /// The range around an address: its /24 for IPv4, its /48 for IPv6, as the network address and the length.
    /// Nil for anything that is not an address.
    public static func range(of ip: String) -> String? {
        var s = ip.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("["), s.hasSuffix("]") { s = String(s.dropFirst().dropLast()) }
        if let zone = s.firstIndex(of: "%") { s = String(s[..<zone]) }
        if !s.contains(":") {
            var a = in_addr()
            guard inet_pton(AF_INET, s, &a) == 1 else { return nil }
            let b = withUnsafeBytes(of: &a) { Array($0) }
            return "\(b[0]).\(b[1]).\(b[2]).0/24"
        }
        var a = in6_addr()
        guard inet_pton(AF_INET6, s, &a) == 1 else { return nil }
        var b = withUnsafeBytes(of: &a) { Array($0) }
        for i in 6..<16 { b[i] = 0 }
        var masked = in6_addr()
        withUnsafeMutableBytes(of: &masked) { raw in for i in 0..<16 { raw[i] = b[i] } }
        var buf = [CChar](repeating: 0, count: Int(INET6_ADDRSTRLEN))
        guard inet_ntop(AF_INET6, &masked, &buf, socklen_t(buf.count)) != nil else { return nil }
        let text = buf.withUnsafeBufferPointer { String(cString: $0.baseAddress!) }
        return "\(text)/48"
    }

    /// The registrable domain of a host name: its last two labels, or its last three when the host ends in a two-label
    /// public suffix such as `co.uk`. Nil for an address, a single label, a host that is itself a public suffix, and a
    /// host that is already the domain. Case and a dot at the end do not matter.
    public static func domain(of host: String) -> String? {
        var h = host.trimmingCharacters(in: .whitespaces).lowercased()
        if h.hasSuffix(".") { h.removeLast() }
        if FirewallTimedAllow.isAddress(h) { return nil }
        let labels = h.split(separator: ".", omittingEmptySubsequences: false)
        guard labels.count > 2, labels.allSatisfy({ !$0.isEmpty }) else { return nil }
        if FirewallPublicSuffix.endsInSuffix(labels) {
            guard labels.count > 3 else { return nil }
            return labels.suffix(3).joined(separator: ".")
        }
        return labels.suffix(2).joined(separator: ".")
    }

    /// The rule's direction for a connection line: `in` for an incoming line, else `out`.
    public static func direction(of line: NetLine) -> String { line.direction == "incoming" ? "in" : "out" }

    /// The choices for one connection line of one app, in the sheet's order: the host, the domain, the address, the
    /// range, the country. Only the ones that apply; the first is picked.
    public static func choices(for line: NetLine, in group: NetGroup) -> [FirewallChoice] {
        let dir = direction(of: line)
        func rule(_ kind: String, _ value: String) -> FwNewRule {
            FwNewRule(action: "block", kind: kind, value: value, direction: dir)
        }
        var out: [FirewallChoice] = []
        if let host = line.host?.trimmingCharacters(in: .whitespaces), !host.isEmpty {
            out.append(FirewallChoice(title: FirewallText.choiceHost(host), rule: rule("host", host)))
            if let d = domain(of: host) {
                out.append(FirewallChoice(title: FirewallText.choiceDomain(d), rule: rule("domain", d)))
            }
        }
        if let ip = line.ips.first, !ip.isEmpty {
            out.append(FirewallChoice(title: FirewallText.choiceAddress(ip), rule: rule("ip", ip)))
            if let r = range(of: ip) {
                out.append(FirewallChoice(title: FirewallText.choiceRange(r), rule: rule("range", r)))
            }
        }
        if let code = line.country?.uppercased(), code.count == 2 {
            let name = FirewallText.countryName(code, given: line.countryName)
            out.append(FirewallChoice(title: FirewallText.choiceCountry(name), rule: rule("country", code)))
        }
        return out
    }
}
