import Foundation

/// A JSON reader that refuses what the system's decoder lets pass, such as a key written twice.
/// Numbers are whole and not negative: no message holds another kind.
indirect enum JSONValue: Equatable {
    case object([String: JSONValue])
    case array([JSONValue])
    case string(String)
    case number(UInt64)
    case bool(Bool)

    private static let maxDepth = 4

    static func parse(_ bytes: [UInt8]) -> JSONValue? {
        var at = 0
        guard let value = read(bytes, &at, depth: 0) else { return nil }
        skip(bytes, &at)
        return at == bytes.count ? value : nil
    }

    private static func skip(_ b: [UInt8], _ at: inout Int) {
        while at < b.count, b[at] == 32 || b[at] == 9 || b[at] == 10 || b[at] == 13 { at += 1 }
    }

    private static func take(_ c: Character, _ b: [UInt8], _ at: inout Int) -> Bool {
        skip(b, &at)
        guard at < b.count, b[at] == c.asciiValue else { return false }
        at += 1
        return true
    }

    private static func read(_ b: [UInt8], _ at: inout Int, depth: Int) -> JSONValue? {
        skip(b, &at)
        guard at < b.count, depth < maxDepth else { return nil }
        if take("{", b, &at) {
            var object: [String: JSONValue] = [:]
            if take("}", b, &at) { return .object(object) }
            repeat {
                skip(b, &at)
                guard let key = text(b, &at), object[key] == nil, take(":", b, &at),
                    let value = read(b, &at, depth: depth + 1)
                else { return nil }
                object[key] = value
            } while take(",", b, &at)
            return take("}", b, &at) ? .object(object) : nil
        }
        if take("[", b, &at) {
            var array: [JSONValue] = []
            if take("]", b, &at) { return .array(array) }
            repeat {
                guard let value = read(b, &at, depth: depth + 1) else { return nil }
                array.append(value)
            } while take(",", b, &at)
            return take("]", b, &at) ? .array(array) : nil
        }
        if b[at] == UInt8(ascii: "\"") { return text(b, &at).map { .string($0) } }
        for (word, value) in [("true", true), ("false", false)] where b[at...].starts(with: Array(word.utf8)) {
            at += word.utf8.count
            return .bool(value)
        }
        let start = at
        while at < b.count, (48...57).contains(b[at]) { at += 1 }
        guard at > start, at - start == 1 || b[start] != 48,
            let n = UInt64(String(decoding: b[start..<at], as: UTF8.self))
        else { return nil }
        return .number(n)
    }

    private static func text(_ b: [UInt8], _ at: inout Int) -> String? {
        guard at < b.count, b[at] == UInt8(ascii: "\"") else { return nil }
        at += 1
        var out: [UInt8] = []
        while at < b.count {
            let c = b[at]
            at += 1
            if c == UInt8(ascii: "\"") { return String(bytes: out, encoding: .utf8) }
            if c < 32 { return nil }
            if c != UInt8(ascii: "\\") {
                out.append(c)
                continue
            }
            guard at < b.count else { return nil }
            let e = b[at]
            at += 1
            switch e {
            case UInt8(ascii: "\""), UInt8(ascii: "\\"), UInt8(ascii: "/"): out.append(e)
            case UInt8(ascii: "b"): out.append(8)
            case UInt8(ascii: "f"): out.append(12)
            case UInt8(ascii: "n"): out.append(10)
            case UInt8(ascii: "r"): out.append(13)
            case UInt8(ascii: "t"): out.append(9)
            case UInt8(ascii: "u"):
                guard var code = unit(b, &at) else { return nil }
                if (0xD800...0xDBFF).contains(code) {
                    guard at + 1 < b.count, b[at] == UInt8(ascii: "\\"), b[at + 1] == UInt8(ascii: "u") else {
                        return nil
                    }
                    at += 2
                    guard let low = unit(b, &at), (0xDC00...0xDFFF).contains(low) else { return nil }
                    code = 0x10000 + (code - 0xD800) * 0x400 + (low - 0xDC00)
                }
                // Half of a pair alone is no character.
                guard let scalar = Unicode.Scalar(code) else { return nil }
                out.append(contentsOf: String(Character(scalar)).utf8)
            default: return nil
            }
        }
        return nil
    }

    private static func unit(_ b: [UInt8], _ at: inout Int) -> UInt32? {
        guard at + 4 <= b.count else { return nil }
        let digits = String(decoding: b[at..<at + 4], as: UTF8.self)
        guard digits.utf8.count == 4, digits.allSatisfy({ $0.isASCII && $0.isHexDigit }) else { return nil }
        at += 4
        return UInt32(digits, radix: 16)
    }
}
