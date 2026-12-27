import Foundation

// Read as Go's netip reads them, because the helper checks rules with it: the system's own reader
// takes forms it refuses.

private let mappedPrefix: [UInt8] = [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xFF, 0xFF]

func unmapped(_ a: [UInt8]) -> [UInt8] {
    a.count == 16 && a.starts(with: mappedPrefix) ? Array(a.suffix(4)) : a
}

/// Digits with no leading zero.
func plainNumber(_ text: some StringProtocol, max: Int) -> Int? {
    let bytes = Array(text.utf8)
    guard !bytes.isEmpty, bytes.count <= 5, bytes.allSatisfy({ (48...57).contains($0) }),
        bytes.count == 1 || bytes[0] != 48
    else { return nil }
    let n = bytes.reduce(0) { $0 * 10 + Int($1 - 48) }
    return n <= max ? n : nil
}

private func parseIPv4(_ text: some StringProtocol) -> [UInt8]? {
    let fields = text.split(separator: ".", omittingEmptySubsequences: false)
    guard fields.count == 4 else { return nil }
    let bytes = fields.compactMap { plainNumber($0, max: 255).map { UInt8($0) } }
    return bytes.count == 4 ? bytes : nil
}

private func parseGroups(_ text: String, v4Last: Bool) -> [UInt8]? {
    if text.isEmpty { return [] }
    let groups = text.split(separator: ":", omittingEmptySubsequences: false)
    var out: [UInt8] = []
    for (i, group) in groups.enumerated() {
        if v4Last, i == groups.count - 1, group.utf8.contains(UInt8(ascii: ".")) {
            guard let v4 = parseIPv4(group) else { return nil }
            out += v4
        } else {
            guard (1...4).contains(group.utf8.count), group.allSatisfy({ $0.isASCII && $0.isHexDigit }),
                let n = UInt16(group, radix: 16)
            else { return nil }
            out += [UInt8(n >> 8), UInt8(n & 0xFF)]
        }
    }
    return out
}

/// The bytes of an address as written, 4 or 16. Nil with a zone or anything else wrong.
func parseAddress(_ text: String) -> [UInt8]? {
    guard text.utf8.count <= 45 else { return nil }
    guard text.utf8.contains(UInt8(ascii: ":")) else { return parseIPv4(text) }
    let halves = text.components(separatedBy: "::")
    if halves.count == 1 {
        let all = parseGroups(text, v4Last: true)
        return all?.count == 16 ? all : nil
    }
    guard halves.count == 2, let head = parseGroups(halves[0], v4Last: false),
        let tail = parseGroups(halves[1], v4Last: true), head.count + tail.count <= 14
    else { return nil }
    return head + [UInt8](repeating: 0, count: 16 - head.count - tail.count) + tail
}

func addressText(_ a: [UInt8]) -> String {
    if a.count == 4 { return a.map { String($0) }.joined(separator: ".") }
    guard a.count == 16 else { return "" }
    let groups = stride(from: 0, to: 16, by: 2).map { UInt16(a[$0]) << 8 | UInt16(a[$0 + 1]) }
    var best = 0..<0
    var start = 0
    while start < 8 {
        var end = start
        while end < 8, groups[end] == 0 { end += 1 }
        if end - start > max(1, best.count) { best = start..<end }
        start = max(end, start + 1)
    }
    let hex = groups.map { String($0, radix: 16) }
    if best.isEmpty { return hex.joined(separator: ":") }
    return [hex[..<best.lowerBound], hex[best.upperBound...]].map { $0.joined(separator: ":") }
        .joined(separator: "::")
}

/// An address range with its host bits cleared.
struct AddressRange: Equatable, Sendable {
    let base: [UInt8]
    let bits: Int

    private static func masked(_ a: [UInt8], _ bits: Int) -> [UInt8] {
        a.enumerated().map { i, byte in
            let keep = min(8, max(0, bits - i * 8))
            return byte & UInt8(truncatingIfNeeded: 0xFF00 >> keep)
        }
    }

    init(_ address: [UInt8], bits: Int) {
        base = Self.masked(address, bits)
        self.bits = bits
    }

    func contains(_ a: [UInt8]) -> Bool { a.count == base.count && Self.masked(a, bits) == base }

    func overlaps(_ other: AddressRange) -> Bool {
        let shorter = min(bits, other.bits)
        return base.count == other.base.count && Self.masked(base, shorter) == Self.masked(other.base, shorter)
    }
}

private let loopback4 = AddressRange([127, 0, 0, 0], bits: 8)
private let thisNet4 = AddressRange([0, 0, 0, 0], bits: 8)
private let loopback6 = AddressRange([UInt8](repeating: 0, count: 15) + [1], bits: 128)
private let unspecified6 = AddressRange([UInt8](repeating: 0, count: 16), bits: 128)

/// The address of an ip rule: not loopback, not unspecified.
func ruleAddress(_ text: String) -> [UInt8]? {
    guard let parsed = parseAddress(text) else { return nil }
    let a = unmapped(parsed)
    if a.allSatisfy({ $0 == 0 }) || loopback4.contains(a) || loopback6.contains(a) { return nil }
    return a
}

/// The range of a range rule, with the widths the helper allows.
func ruleRange(_ text: String) -> AddressRange? {
    let halves = text.split(separator: "/", omittingEmptySubsequences: false)
    guard halves.count == 2, var a = parseAddress(String(halves[0])),
        var bits = plainNumber(halves[1], max: a.count * 8)
    else { return nil }
    if a.count == 16, a.starts(with: mappedPrefix) {
        guard bits >= 96 else { return nil }
        a = unmapped(a)
        bits -= 96
    }
    guard bits >= (a.count == 4 ? 8 : 16) else { return nil }
    let range = AddressRange(a, bits: bits)
    let banned = a.count == 4 ? [loopback4, thisNet4] : [loopback6, unspecified6]
    return banned.contains(where: range.overlaps) ? nil : range
}
