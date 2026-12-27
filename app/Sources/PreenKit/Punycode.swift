import Foundation

/// The readable form of names with letters outside ASCII (RFC 3492), for display only: rules and lists keep the
/// "xn--" form, and it is always shown too, since two different letters can look the same.
public enum Punycode {
    /// "bücher.de (xn--bcher-kva.de)"; the name as it is when no label can be read.
    public static func shown(_ name: String) -> String {
        var read = false
        let labels = name.split(separator: ".", omittingEmptySubsequences: false).map { label -> String in
            guard label.hasPrefix("xn--"), let u = decode(String(label.dropFirst(4))) else { return String(label) }
            read = true
            return u
        }
        return read ? "\(labels.joined(separator: ".")) (\(name))" : name
    }

    /// One label without its "xn--"; nil when it is not well formed or holds anything but letters, marks,
    /// digits and hyphens, so that no control or direction mark reaches the screen.
    static func decode(_ input: String) -> String? {
        let bytes = Array(input.utf8)
        guard !bytes.isEmpty, bytes.count <= 59, bytes.allSatisfy({ $0 < 0x80 }) else { return nil }
        var out: [Unicode.Scalar] = []
        var from = 0
        if let dash = bytes.lastIndex(of: UInt8(ascii: "-")) {
            out = bytes[..<dash].map { Unicode.Scalar($0) }
            from = dash + 1
        }
        var n = 128, i = 0, bias = 72
        while from < bytes.count {
            let old = i
            var weight = 1, k = 36
            while true {
                guard from < bytes.count, let d = digit(bytes[from]), d <= (Int(Int32.max) - i) / weight else { return nil }
                from += 1
                i += d * weight
                let t = min(26, max(1, k - bias))
                if d < t { break }
                guard weight <= Int(Int32.max) / (36 - t) else { return nil }
                weight *= 36 - t
                k += 36
            }
            let count = out.count + 1
            var delta = (i - old) / (old == 0 ? 700 : 2)
            delta += delta / count
            var shift = 0
            while delta > 455 { delta /= 35; shift += 36 }
            bias = shift + 36 * delta / (delta + 38)
            n += i / count
            i %= count
            guard let scalar = Unicode.Scalar(n) else { return nil }
            out.insert(scalar, at: i)
            i += 1
        }
        let allowed = out.allSatisfy { s in
            s == "-" || CharacterSet.alphanumerics.contains(s) && !s.properties.isDefaultIgnorableCodePoint
        }
        return allowed && out.contains(where: { $0.value >= 128 }) ? String(String.UnicodeScalarView(out)) : nil
    }

    private static func digit(_ b: UInt8) -> Int? {
        switch b {
        case UInt8(ascii: "a")...UInt8(ascii: "z"): Int(b - UInt8(ascii: "a"))
        case UInt8(ascii: "A")...UInt8(ascii: "Z"): Int(b - UInt8(ascii: "A"))
        case UInt8(ascii: "0")...UInt8(ascii: "9"): Int(b - UInt8(ascii: "0")) + 26
        default: nil
        }
    }
}
