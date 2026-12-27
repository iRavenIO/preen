import Foundation

/// The capability an engine lists when it answers `net_snapshot` and `net_map`.
public let networkCapability = "network"

private extension KeyedDecodingContainer {
    func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

/// One open connection or listening socket, as the engine lists it.
public struct NetRow: Decodable, Equatable, Sendable, Identifiable {
    public var app: String
    public var bundleID: String?
    /// The app's bundle on disk, for its icon only.
    public var appPath: String?
    public var pid: Int
    public var host: String?
    public var ip: String
    public var country: String?
    public var countryName: String?
    public var port: Int
    public var service: String?
    /// "TCP" or "UDP".
    public var proto: String
    /// "outgoing", "incoming" or "listening".
    public var direction: String
    public var state: String?

    public var id: String { "\(pid)|\(proto)|\(direction)|\(ip)|\(port)" }

    enum CodingKeys: String, CodingKey {
        case app, pid, host, ip, country, port, service, proto, direction, state
        case bundleID = "bundle_id", appPath = "app_path", countryName = "country_name"
    }

    public init(app: String, bundleID: String? = nil, pid: Int, host: String? = nil, ip: String, country: String? = nil,
                countryName: String? = nil, port: Int, service: String? = nil, proto: String = "TCP",
                direction: String = "outgoing", state: String? = nil, appPath: String? = nil) {
        self.appPath = appPath
        self.app = app; self.bundleID = bundleID; self.pid = pid; self.host = host; self.ip = ip
        self.country = country; self.countryName = countryName; self.port = port; self.service = service
        self.proto = proto; self.direction = direction; self.state = state
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        app = try c.value(.app, "")
        bundleID = try c.decodeIfPresent(String.self, forKey: .bundleID)
        appPath = try c.decodeIfPresent(String.self, forKey: .appPath)
        pid = try c.value(.pid, 0)
        host = try c.decodeIfPresent(String.self, forKey: .host)
        ip = try c.value(.ip, "")
        country = try c.decodeIfPresent(String.self, forKey: .country)
        countryName = try c.decodeIfPresent(String.self, forKey: .countryName)
        port = try c.value(.port, 0)
        service = try c.decodeIfPresent(String.self, forKey: .service)
        proto = try c.value(.proto, "")
        direction = try c.value(.direction, "")
        state = try c.decodeIfPresent(String.self, forKey: .state)
    }

    /// True for a row that talks to another machine: outgoing or incoming, not listening.
    public var isRemote: Bool { direction == "outgoing" || direction == "incoming" }
}

/// The answer to `net_snapshot`.
public struct NetSnapshotEvent: Decodable, Equatable, Sendable {
    public var requestID: String
    public var rows: [NetRow]
    public var geoData: Bool
    public var helper: Bool
    public var unread: Int
    public var truncated: Bool
    public var partial: Int
    /// Quiet lines the engine writes (the DB-IP line, the helper line). Shown as they come.
    public var notes: [String]

    enum CodingKeys: String, CodingKey {
        case rows, helper, unread, truncated, partial, notes
        case requestID = "request_id", geoData = "geo_data"
    }

    public init(requestID: String, rows: [NetRow] = [], geoData: Bool = false, helper: Bool = false, unread: Int = 0,
                truncated: Bool = false, partial: Int = 0, notes: [String] = []) {
        self.requestID = requestID; self.rows = rows; self.geoData = geoData; self.helper = helper
        self.unread = unread; self.truncated = truncated; self.partial = partial; self.notes = notes
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        rows = try c.value(.rows, [])
        geoData = try c.value(.geoData, true)
        helper = try c.value(.helper, false)
        unread = try c.value(.unread, 0)
        truncated = try c.value(.truncated, false)
        partial = try c.value(.partial, 0)
        notes = try c.value(.notes, [])
    }
}

/// One country of the map: its code, its name and its label point, in degrees.
public struct NetMapCountry: Decodable, Equatable, Sendable {
    public var code: String
    public var name: String
    public var lon: Double
    public var lat: Double

    public init(code: String, name: String, lon: Double, lat: Double) {
        self.code = code; self.name = name; self.lon = lon; self.lat = lat
    }
}

/// The answer to `net_map`: the country table and the land outlines, in degrees.
public struct NetMapEvent: Decodable, Equatable, Sendable {
    public var requestID: String
    /// False when no map data is installed.
    public var available: Bool
    public var countries: [NetMapCountry]
    /// Rings of `[lon, lat]` pairs.
    public var land: [[[Double]]]
    /// False: countries of addresses are not known. An older engine does not say.
    public var geoData = true

    enum CodingKeys: String, CodingKey { case available, countries, land, requestID = "request_id", geoData = "geo_data" }

    public init(requestID: String, available: Bool, countries: [NetMapCountry] = [], land: [[[Double]]] = []) {
        self.requestID = requestID; self.available = available; self.countries = countries; self.land = land
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        available = try c.value(.available, false)
        countries = try c.value(.countries, [])
        land = try c.value(.land, [])
        geoData = try c.value(.geoData, true)
    }
}

/// The connections of one app.
public struct NetGroup: Equatable, Identifiable, Sendable {
    /// The bundle id, else the app's name.
    public var key: String
    public var name: String
    public var bundleID: String?
    /// In the engine's order.
    public var rows: [NetRow]
    /// The rows as the screen shows them: equal connections merged into one line.
    public var lines: [NetLine]
    public var id: String { key }
    /// The bundle of the first connection that names one; "" when none does.
    public var appPath: String { rows.lazy.compactMap(\.appPath).first ?? "" }

    public init(key: String, name: String, bundleID: String?, rows: [NetRow]) {
        self.key = key; self.name = name; self.bundleID = bundleID; self.rows = rows
        self.lines = NetLine.merge(rows)
    }
}

/// One line of the screen: the connections of one app to one host, on one port, protocol and direction. A row
/// without a host name has its address as its host, so two unnamed addresses stay two lines.
public struct NetLine: Equatable, Identifiable, Sendable {
    public var host: String?
    /// The addresses of the line, in the engine's order, each once.
    public var ips: [String]
    public var country: String?
    public var countryName: String?
    public var port: Int
    public var service: String?
    public var proto: String
    public var direction: String
    /// How many connections the line stands for.
    public var count: Int

    /// Unique within one app: what the line is merged on.
    public var id: String { "\(proto)|\(direction)|\(Self.hostKey(host: host, ip: ips.first ?? ""))|\(port)" }

    public init(host: String?, ips: [String], country: String? = nil, countryName: String? = nil, port: Int,
                service: String? = nil, proto: String, direction: String, count: Int) {
        self.host = host; self.ips = ips; self.country = country; self.countryName = countryName; self.port = port
        self.service = service; self.proto = proto; self.direction = direction; self.count = count
    }

    static func hostKey(host: String?, ip: String) -> String {
        if let h = host, !h.isEmpty { return "h:" + h }
        return "a:" + ip
    }

    /// Merges equal connections, in the order the first of each came. The first row with a country gives the
    /// line its country.
    public static func merge(_ rows: [NetRow]) -> [NetLine] {
        var order: [String] = []
        var byKey: [String: NetLine] = [:]
        for r in rows {
            let key = "\(r.proto)|\(r.direction)|\(hostKey(host: r.host, ip: r.ip))|\(r.port)"
            if var l = byKey[key] {
                l.count += 1
                if !l.ips.contains(r.ip) { l.ips.append(r.ip) }
                if (l.country ?? "").isEmpty, let c = r.country, !c.isEmpty { l.country = c; l.countryName = r.countryName }
                if (l.service ?? "").isEmpty { l.service = r.service }
                byKey[key] = l
            } else {
                order.append(key)
                byKey[key] = NetLine(host: r.host?.isEmpty == false ? r.host : nil, ips: [r.ip], country: r.country,
                                     countryName: r.countryName, port: r.port, service: r.service, proto: r.proto,
                                     direction: r.direction, count: 1)
            }
        }
        return order.compactMap { byKey[$0] }
    }
}

/// What kind of address a connection has, decided in the window from the address alone.
public enum NetAddress {
    /// True for a private, loopback, link-local or unspecified address (IPv4 or IPv6), and for link-local
    /// multicast. Such an address never leaves this Mac's own network. Anything that is not an address is false.
    public static func isLocal(_ ip: String) -> Bool {
        var s = ip.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("["), s.hasSuffix("]") { s = String(s.dropFirst().dropLast()) }
        if let zone = s.firstIndex(of: "%") { s = String(s[..<zone]) }
        if let v4 = v4Bytes(s) { return localV4(v4) }
        if let v6 = v6Bytes(s) { return localV6(v6) }
        return false
    }

    private static func localV4(_ b: [UInt8]) -> Bool {
        switch b[0] {
        case 0, 10, 127: return true
        case 169: return b[1] == 254
        case 172: return (16...31).contains(b[1])
        case 192: return b[1] == 168
        case 224: return b[1] == 0 && b[2] == 0
        default: return false
        }
    }

    private static func localV6(_ b: [UInt8]) -> Bool {
        if b.allSatisfy({ $0 == 0 }) { return true }                              // ::
        if b[0..<15].allSatisfy({ $0 == 0 }) && b[15] == 1 { return true }        // ::1
        if b[0..<10].allSatisfy({ $0 == 0 }) && b[10] == 0xFF && b[11] == 0xFF {  // ::ffff:a.b.c.d
            return localV4(Array(b[12..<16]))
        }
        if b[0] == 0xFE && (b[1] & 0xC0) == 0x80 { return true }                  // fe80::/10
        if (b[0] & 0xFE) == 0xFC { return true }                                  // fc00::/7
        if b[0] == 0xFF && (b[1] & 0x0F) <= 2 { return true }                     // ff01::, ff02:: multicast
        return false
    }

    private static func v4Bytes(_ s: String) -> [UInt8]? {
        let parts = s.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 4 else { return nil }
        var out: [UInt8] = []
        for p in parts {
            guard !p.isEmpty, p.count <= 3, p.allSatisfy(\.isASCII), let n = UInt8(p) else { return nil }
            out.append(n)
        }
        return out
    }

    private static func v6Bytes(_ s: String) -> [UInt8]? {
        guard s.contains(":") else { return nil }
        var a = in6_addr()
        guard inet_pton(AF_INET6, s, &a) == 1 else { return nil }
        return withUnsafeBytes(of: &a) { Array($0) }
    }
}

/// One lit country of the map.
public struct NetPoint: Equatable, Identifiable, Sendable {
    public var code: String
    public var name: String
    public var lon: Double
    public var lat: Double
    /// 1 while the country is in the latest list, then falling to 0 over 30 seconds.
    public var strength: Double
    /// The connections to the country in the last list that had it; kept while it fades.
    public var count: Int
    public var id: String { code }

    public init(code: String, name: String, lon: Double, lat: Double, strength: Double, count: Int) {
        self.code = code; self.name = name; self.lon = lon; self.lat = lat; self.strength = strength; self.count = count
    }
}
