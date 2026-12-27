import Foundation

/// The capability an engine lists when it answers `net_live`, `net_history` and `net_history_clear`.
public let networkHistoryCapability = "network-history"

private extension KeyedDecodingContainer {
    func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }

    /// A time on the wire: Unix seconds as a number, or an ISO 8601 text. Nil when it is missing, zero or unreadable.
    func time(_ key: Key) -> Date? {
        if let n = try? decodeIfPresent(Double.self, forKey: key) {
            return n > 0 ? Date(timeIntervalSince1970: n) : nil
        }
        if let s = try? decodeIfPresent(String.self, forKey: key), !s.isEmpty {
            let f = ISO8601DateFormatter()
            if let d = f.date(from: s) { return d }
            f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            return f.date(from: s)
        }
        return nil
    }
}

/// One request: one connection of one app to one remote address and port, as the engine recorded it.
public struct NetRequest: Decodable, Equatable, Sendable, Identifiable {
    public var seq: Int
    public var at: Date
    public var ended: Date?
    public var host: String?
    public var ip: String
    public var port: Int
    public var proto: String
    /// "outgoing" or "incoming".
    public var direction: String
    public var country: String?
    public var countryName: String?
    /// The city or region of the address, when the engine knows it.
    public var place: String?
    public var lon: Double?
    public var lat: Double?
    public var bytesIn: Int64
    public var bytesOut: Int64
    /// True when the firewall blocked it; false when the answer does not say.
    public var blocked: Bool
    /// What blocked it, as the engine words it: "<host> (<list>)" for a list, the domain of a domain rule, else
    /// the rule's address, range or country code.
    public var blockedBy: String?
    /// The id of the list that blocked it; nil or empty for a rule.
    public var blockedList: String?
    /// The id of the rule that blocked it; nil or empty for a list.
    public var blockedRule: String?
    /// The agent whose network cut blocked it; nil for a record that keeps none.
    public var blockedAgent: String?
    /// The app's name, in the list of blocked requests of `net_live`.
    public var name: String?
    /// The key of the app, as `NetLiveApp.key`, in the list of blocked requests of `net_live`.
    public var app: String?

    public var id: Int { seq }

    enum CodingKeys: String, CodingKey {
        case seq, at, ended, host, ip, port, proto, direction, country, place, lon, lat, blocked, name, app
        case countryName = "country_name", bytesIn = "bytes_in", bytesOut = "bytes_out", blockedBy = "blocked_by"
        case blockedList = "blocked_list", blockedRule = "blocked_rule", blockedAgent = "blocked_agent"
    }

    public init(seq: Int, at: Date, ended: Date? = nil, host: String? = nil, ip: String, port: Int = 443,
                proto: String = "TCP", direction: String = "outgoing", country: String? = nil, countryName: String? = nil,
                place: String? = nil, lon: Double? = nil, lat: Double? = nil, bytesIn: Int64 = 0, bytesOut: Int64 = 0,
                blocked: Bool = false, blockedBy: String? = nil, name: String? = nil, app: String? = nil,
                blockedList: String? = nil, blockedRule: String? = nil, blockedAgent: String? = nil) {
        self.seq = seq; self.at = at; self.ended = ended; self.host = host; self.ip = ip; self.port = port
        self.proto = proto; self.direction = direction; self.country = country; self.countryName = countryName
        self.place = place; self.lon = lon; self.lat = lat; self.bytesIn = bytesIn; self.bytesOut = bytesOut
        self.blocked = blocked; self.blockedBy = blockedBy; self.name = name; self.app = app
        self.blockedList = blockedList; self.blockedRule = blockedRule; self.blockedAgent = blockedAgent
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        seq = try c.value(.seq, 0)
        at = c.time(.at) ?? Date(timeIntervalSince1970: 0)
        ended = c.time(.ended)
        host = try c.decodeIfPresent(String.self, forKey: .host)
        ip = try c.value(.ip, "")
        port = try c.value(.port, 0)
        proto = try c.value(.proto, "")
        direction = try c.value(.direction, "")
        country = try c.decodeIfPresent(String.self, forKey: .country)
        countryName = try c.decodeIfPresent(String.self, forKey: .countryName)
        place = try c.decodeIfPresent(String.self, forKey: .place)
        lon = try c.decodeIfPresent(Double.self, forKey: .lon)
        lat = try c.decodeIfPresent(Double.self, forKey: .lat)
        bytesIn = max(0, try c.value(.bytesIn, 0))
        bytesOut = max(0, try c.value(.bytesOut, 0))
        blocked = (try? c.decodeIfPresent(Bool.self, forKey: .blocked)) ?? false
        blockedBy = try? c.decodeIfPresent(String.self, forKey: .blockedBy)
        blockedList = try? c.decodeIfPresent(String.self, forKey: .blockedList)
        blockedRule = try? c.decodeIfPresent(String.self, forKey: .blockedRule)
        blockedAgent = try? c.decodeIfPresent(String.self, forKey: .blockedAgent)
        name = try? c.decodeIfPresent(String.self, forKey: .name)
        app = try? c.decodeIfPresent(String.self, forKey: .app)
    }

    /// Bytes received and sent together.
    public var bytes: Int64 { bytesIn + bytesOut }
}

/// One app of the live answer: its totals since recording began and its last requests.
public struct NetLiveApp: Decodable, Equatable, Sendable, Identifiable {
    /// The engine's key of the app; `net_history` takes it back.
    public var key: String
    public var name: String
    public var bundleID: String?
    /// The app's bundle on disk, for its icon.
    public var path: String?
    public var lastAt: Date
    public var requests: Int
    public var bytesIn: Int64
    public var bytesOut: Int64
    /// Requests open now.
    public var open: Int
    /// The last requests, newest first, at most five.
    public var recent: [NetRequest]
    /// Its blocked requests since `since`; 0 when the answer does not say.
    public var blocked: Int

    public var id: String { key }

    enum CodingKeys: String, CodingKey {
        case key, name, path, requests, open, recent, blocked
        case bundleID = "bundle_id", lastAt = "last_at", bytesIn = "bytes_in", bytesOut = "bytes_out"
    }

    public init(key: String, name: String, bundleID: String? = nil, path: String? = nil, lastAt: Date,
                requests: Int = 0, bytesIn: Int64 = 0, bytesOut: Int64 = 0, open: Int = 0, recent: [NetRequest] = [],
                blocked: Int = 0) {
        self.key = key; self.name = name; self.bundleID = bundleID; self.path = path; self.lastAt = lastAt
        self.requests = requests; self.bytesIn = bytesIn; self.bytesOut = bytesOut; self.open = open; self.recent = recent
        self.blocked = blocked
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        key = try c.value(.key, "")
        name = try c.value(.name, "")
        bundleID = try c.decodeIfPresent(String.self, forKey: .bundleID)
        path = try c.decodeIfPresent(String.self, forKey: .path)
        lastAt = c.time(.lastAt) ?? Date(timeIntervalSince1970: 0)
        requests = try c.value(.requests, 0)
        bytesIn = max(0, try c.value(.bytesIn, 0))
        bytesOut = max(0, try c.value(.bytesOut, 0))
        open = try c.value(.open, 0)
        recent = Array(try c.value(.recent, [NetRequest]()).prefix(5))
        blocked = max(0, (try? c.decodeIfPresent(Int.self, forKey: .blocked)) ?? 0)
    }

    /// Bytes received and sent together, since recording began.
    public var bytes: Int64 { bytesIn + bytesOut }

    /// The bundle id when there is one.
    public var bundle: String? { bundleID?.isEmpty == false ? bundleID : nil }
}

/// The answer to `net_live` (and to `net_history_clear` and `net_history_record`).
public struct NetLiveEvent: Decodable, Equatable, Sendable {
    /// False: countries of addresses are not known. An older engine does not say.
    public var geoData = true
    public var requestID: String
    /// New each time the recorder starts: a new one means the window starts again from 0.
    public var epoch: String
    public var seq: Int
    /// When recording began on this Mac.
    public var since: Date?
    public var totalIn: Int64
    public var totalOut: Int64
    public var recording: Bool
    /// The setting "Record network history": "on", "off" or "unknown"; empty when the answer does not say.
    public var record: String
    /// When recording was turned off, when the engine knows it.
    public var recordOffSince: Date?
    /// False when the system's socket table could not be read: no sizes.
    public var sizes: Bool
    /// Records that could not be read.
    public var unreadable: Int
    /// In the order of the last request, newest first.
    public var apps: [NetLiveApp]
    /// The requests that began after `after`, oldest first.
    public var events: [NetRequest]
    /// The last blocked requests since the recorder started, newest first, at most 200. Each carries its app's name.
    public var blocked: [NetRequest]

    /// The most blocked requests one answer carries.
    public static let maxBlocked = 200

    enum CodingKeys: String, CodingKey {
        case geoData = "geo_data"
        case epoch, seq, since, recording, record, sizes, unreadable, apps, events, blocked
        case recordOffSince = "record_off_since"
        case requestID = "request_id", totalIn = "total_in", totalOut = "total_out"
    }

    public init(requestID: String = "", epoch: String = "", seq: Int = 0, since: Date? = nil, totalIn: Int64 = 0,
                totalOut: Int64 = 0, recording: Bool = true, sizes: Bool = true, unreadable: Int = 0,
                apps: [NetLiveApp] = [], events: [NetRequest] = [], blocked: [NetRequest] = [], record: String = "",
                recordOffSince: Date? = nil) {
        self.record = record; self.recordOffSince = recordOffSince
        self.requestID = requestID; self.epoch = epoch; self.seq = seq; self.since = since; self.totalIn = totalIn
        self.totalOut = totalOut; self.recording = recording; self.sizes = sizes; self.unreadable = unreadable
        self.apps = apps; self.events = events; self.blocked = Array(blocked.prefix(Self.maxBlocked))
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        geoData = try c.decodeIfPresent(Bool.self, forKey: .geoData) ?? true
        requestID = try c.value(.requestID, "")
        epoch = try c.value(.epoch, "")
        seq = try c.value(.seq, 0)
        since = c.time(.since)
        totalIn = max(0, try c.value(.totalIn, 0))
        totalOut = max(0, try c.value(.totalOut, 0))
        recording = try c.value(.recording, false)
        record = try c.value(.record, "")
        recordOffSince = c.time(.recordOffSince)
        sizes = try c.value(.sizes, false)
        unreadable = try c.value(.unreadable, 0)
        apps = try c.value(.apps, [])
        events = try c.value(.events, [])
        blocked = Array(try c.value(.blocked, [NetRequest]()).prefix(Self.maxBlocked))
    }

    /// Bytes received and sent together, since recording began.
    public var total: Int64 { totalIn + totalOut }
}

/// The answer to `net_history`: one page of an app's requests, newest first.
public struct NetHistoryEvent: Decodable, Equatable, Sendable {
    /// False: countries of addresses are not known. An older engine does not say.
    public var geoData = true
    public var requestID: String
    public var requests: [NetRequest]
    /// The cursor of the next page; empty at the end.
    public var next: String
    /// Details before this time were dropped to save space.
    public var droppedBefore: Date?

    enum CodingKeys: String, CodingKey {
        case geoData = "geo_data"
        case requests, next
        case requestID = "request_id", droppedBefore = "dropped_before"
    }

    public init(requestID: String = "", requests: [NetRequest] = [], next: String = "", droppedBefore: Date? = nil) {
        self.requestID = requestID; self.requests = requests; self.next = next; self.droppedBefore = droppedBefore
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        geoData = try c.decodeIfPresent(Bool.self, forKey: .geoData) ?? true
        requestID = try c.value(.requestID, "")
        requests = try c.value(.requests, [])
        next = try c.value(.next, "")
        droppedBefore = c.time(.droppedBefore)
    }
}

/// Reads the one answer of a history request: its event, or the engine's error.
public enum NetHistoryReply {
    public static func live(of call: EngineCall) async throws -> NetLiveEvent {
        for try await ev in call.events {
            switch ev {
            case .netLive(let e): return e
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: continue
            }
        }
        throw EngineError.engine(code: "no-answer", message: NetworkText.noAnswer)
    }

    public static func history(of call: EngineCall) async throws -> NetHistoryEvent {
        for try await ev in call.events {
            switch ev {
            case .netHistory(let e): return e
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: continue
            }
        }
        throw EngineError.engine(code: "no-answer", message: NetworkText.noAnswer)
    }
}
