import Foundation

/// The words of the Network screen. The engine's own notes (the DB-IP line, the helper line) come from the
/// engine; the screen joins them into its one quiet line.
public enum NetworkText {
    public static let title = "Network"
    public static let subtitle = "Which apps are connected, and to where."
    public static let noName = "no name"
    public static let local = "local"
    public static let noMap = "The map is not installed."
    public static let noMapNoGeo = "No map or country data is installed."
    public static let empty = "No connections right now."
    public static let loading = "Reading connections…"
    public static let failed = "Preen could not read the connections."
    public static let tryAgain = "Try again"
    public static let refreshFailed = "The list could not be refreshed."
    public static let truncated = "Some connections are not shown."
    /// The engine's line when no country data is installed. The screen says it together with the map's line.
    public static let engineNoGeo = "No IP geolocation data is installed, so countries are not shown."

    /// The one quiet line under the header: the notes that apply, in one line. Without map and country data the
    /// two are said as one. The engine's other notes follow as they come (the DB-IP credit stays). Nil when no
    /// note applies.
    public static func notesLine(mapShown: Bool, geoData: Bool, notes: [String], truncated: Bool,
                                 refreshFailed: Bool) -> String? {
        var parts: [String] = []
        let joined = !mapShown && !geoData
        if joined { parts.append(noMapNoGeo) } else if !mapShown { parts.append(noMap) }
        for n in notes {
            let t = DisplayText.safe(n).trimmingCharacters(in: .whitespaces)
            if t.isEmpty || (joined && t == engineNoGeo) || parts.contains(t) { continue }
            parts.append(t)
        }
        if truncated { parts.append(Self.truncated) }
        if refreshFailed { parts.append(Self.refreshFailed) }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }

    /// "1 connection" or "N connections".
    public static func connections(_ n: Int) -> String { n == 1 ? "1 connection" : "\(n) connections" }

    /// "×5" on a line that stands for five connections; nil for one.
    public static func times(_ n: Int) -> String? { n > 1 ? "×\(n)" : nil }

    /// The host name, or "no name".
    public static func host(_ row: NetRow) -> String {
        guard let h = row.host, !h.isEmpty else { return noName }
        return h
    }

    /// The host name of a line, or "no name".
    public static func host(_ line: NetLine) -> String {
        guard let h = line.host, !h.isEmpty else { return noName }
        return h
    }

    /// The address line of a line: its one address, or "N addresses".
    public static func addresses(_ line: NetLine) -> String {
        line.ips.count == 1 ? DisplayText.safe(line.ips[0]) : "\(line.ips.count) addresses"
    }

    /// The country with its flag ("🇩🇪 Germany"). Without a country: "local" for a private, loopback or
    /// link-local address, and nothing for any other.
    public static func place(_ row: NetRow) -> String {
        place(country: row.country, name: row.countryName, ips: [row.ip])
    }

    /// The place of a line. "local" only when every address of the line is local.
    public static func place(_ line: NetLine) -> String {
        place(country: line.country, name: line.countryName, ips: line.ips)
    }

    private static func place(country: String?, name: String?, ips: [String]) -> String {
        guard let code = country, !code.isEmpty else {
            return !ips.isEmpty && ips.allSatisfy(NetAddress.isLocal) ? local : ""
        }
        let shown = (name?.isEmpty == false ? name : nil) ?? code
        let flag = flag(code)
        return flag.isEmpty ? shown : "\(flag) \(shown)"
    }

    /// "443 HTTPS", or just the port when there is no service name.
    public static func port(_ row: NetRow) -> String { port(row.port, row.service) }

    public static func port(_ line: NetLine) -> String { port(line.port, line.service) }

    private static func port(_ p: Int, _ service: String?) -> String {
        guard let s = service, !s.isEmpty else { return "\(p)" }
        return "\(p) \(s)"
    }

    /// "TCP outgoing", "TCP incoming", "TCP listening", "UDP outgoing".
    public static func kind(_ row: NetRow) -> String { "\(row.proto) \(row.direction)" }

    public static func kind(_ line: NetLine) -> String { "\(line.proto) \(line.direction)" }

    /// The map's accessibility label.
    public static func mapLabel(_ countries: Int) -> String { "World map, \(countries) countries" }

    /// The flag emoji of a two-letter country code, or "" for anything else.
    public static func flag(_ code: String) -> String {
        let upper = code.uppercased()
        guard upper.count == 2 else { return "" }
        var out = ""
        for u in upper.unicodeScalars {
            guard u.value >= 65, u.value <= 90, let s = Unicode.Scalar(0x1F1E6 + u.value - 65) else { return "" }
            out.unicodeScalars.append(s)
        }
        return out
    }
}
