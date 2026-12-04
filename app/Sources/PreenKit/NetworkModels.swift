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
        case bundleID = "bundle_id", countryName = "country_name"
    }

    public init(app: String, bundleID: String? = nil, pid: Int, host: String? = nil, ip: String, country: String? = nil,
                countryName: String? = nil, port: Int, service: String? = nil, proto: String = "TCP",
                direction: String = "outgoing", state: String? = nil) {
        self.app = app; self.bundleID = bundleID; self.pid = pid; self.host = host; self.ip = ip
        self.country = country; self.countryName = countryName; self.port = port; self.service = service
        self.proto = proto; self.direction = direction; self.state = state
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        app = try c.value(.app, "")
        bundleID = try c.decodeIfPresent(String.self, forKey: .bundleID)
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
        geoData = try c.value(.geoData, false)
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

    enum CodingKeys: String, CodingKey { case available, countries, land, requestID = "request_id" }

    public init(requestID: String, available: Bool, countries: [NetMapCountry] = [], land: [[[Double]]] = []) {
        self.requestID = requestID; self.available = available; self.countries = countries; self.land = land
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        available = try c.value(.available, false)
        countries = try c.value(.countries, [])
        land = try c.value(.land, [])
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
    public var id: String { key }

    public init(key: String, name: String, bundleID: String?, rows: [NetRow]) {
        self.key = key; self.name = name; self.bundleID = bundleID; self.rows = rows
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
