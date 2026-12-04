import Foundation

/// The words of the Network screen. The engine's own notes (the DB-IP line, the helper line) are not here:
/// the screen shows them as they come.
public enum NetworkText {
    public static let title = "Network"
    public static let subtitle = "Which apps are connected, and to where."
    public static let noName = "no name"
    public static let local = "local"
    public static let noMap = "The map is not installed."
    public static let empty = "No connections right now."
    public static let loading = "Reading connections…"
    public static let failed = "Preen could not read the connections."
    public static let tryAgain = "Try again"
    public static let refreshFailed = "The list could not be refreshed."
    public static let truncated = "The list is long and was cut."

    /// "1 connection" or "N connections".
    public static func connections(_ n: Int) -> String { n == 1 ? "1 connection" : "\(n) connections" }

    /// The host name, or "no name".
    public static func host(_ row: NetRow) -> String {
        guard let h = row.host, !h.isEmpty else { return noName }
        return h
    }

    /// The country with its flag ("🇩🇪 Germany"), or "local" when the row has no country.
    public static func place(_ row: NetRow) -> String {
        guard let code = row.country, !code.isEmpty else { return local }
        let name = (row.countryName?.isEmpty == false ? row.countryName : nil) ?? code
        let flag = flag(code)
        return flag.isEmpty ? name : "\(flag) \(name)"
    }

    /// "443 HTTPS", or just the port when there is no service name.
    public static func port(_ row: NetRow) -> String {
        guard let s = row.service, !s.isEmpty else { return "\(row.port)" }
        return "\(row.port) \(s)"
    }

    /// "TCP outgoing", "TCP incoming", "TCP listening", "UDP outgoing".
    public static func kind(_ row: NetRow) -> String { "\(row.proto) \(row.direction)" }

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
