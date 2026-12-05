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

    public var id: Int { seq }

    enum CodingKeys: String, CodingKey {
        case seq, at, ended, host, ip, port, proto, direction, country, place, lon, lat
        case countryName = "country_name", bytesIn = "bytes_in", bytesOut = "bytes_out"
    }

    public init(seq: Int, at: Date, ended: Date? = nil, host: String? = nil, ip: String, port: Int = 443,
                proto: String = "TCP", direction: String = "outgoing", country: String? = nil, countryName: String? = nil,
                place: String? = nil, lon: Double? = nil, lat: Double? = nil, bytesIn: Int64 = 0, bytesOut: Int64 = 0) {
        self.seq = seq; self.at = at; self.ended = ended; self.host = host; self.ip = ip; self.port = port
        self.proto = proto; self.direction = direction; self.country = country; self.countryName = countryName
        self.place = place; self.lon = lon; self.lat = lat; self.bytesIn = bytesIn; self.bytesOut = bytesOut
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

    public var id: String { key }

    enum CodingKeys: String, CodingKey {
        case key, name, path, requests, open, recent
        case bundleID = "bundle_id", lastAt = "last_at", bytesIn = "bytes_in", bytesOut = "bytes_out"
    }

    public init(key: String, name: String, bundleID: String? = nil, path: String? = nil, lastAt: Date,
                requests: Int = 0, bytesIn: Int64 = 0, bytesOut: Int64 = 0, open: Int = 0, recent: [NetRequest] = []) {
        self.key = key; self.name = name; self.bundleID = bundleID; self.path = path; self.lastAt = lastAt
        self.requests = requests; self.bytesIn = bytesIn; self.bytesOut = bytesOut; self.open = open; self.recent = recent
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
    }

    /// Bytes received and sent together, since recording began.
    public var bytes: Int64 { bytesIn + bytesOut }

    /// The bundle id when there is one.
    public var bundle: String? { bundleID?.isEmpty == false ? bundleID : nil }
}

/// The answer to `net_live` (and to `net_history_clear`).
public struct NetLiveEvent: Decodable, Equatable, Sendable {
    public var requestID: String
    /// New each time the recorder starts: a new one means the window starts again from 0.
    public var epoch: String
    public var seq: Int
    /// When recording began on this Mac.
    public var since: Date?
    public var totalIn: Int64
    public var totalOut: Int64
    public var recording: Bool
    /// False when the system's socket table could not be read: no sizes.
    public var sizes: Bool
    /// Records that could not be read.
    public var unreadable: Int
    /// In the order of the last request, newest first.
    public var apps: [NetLiveApp]
    /// The requests that began after `after`, oldest first.
    public var events: [NetRequest]

    enum CodingKeys: String, CodingKey {
        case epoch, seq, since, recording, sizes, unreadable, apps, events
        case requestID = "request_id", totalIn = "total_in", totalOut = "total_out"
    }

    public init(requestID: String = "", epoch: String = "", seq: Int = 0, since: Date? = nil, totalIn: Int64 = 0,
                totalOut: Int64 = 0, recording: Bool = true, sizes: Bool = true, unreadable: Int = 0,
                apps: [NetLiveApp] = [], events: [NetRequest] = []) {
        self.requestID = requestID; self.epoch = epoch; self.seq = seq; self.since = since; self.totalIn = totalIn
        self.totalOut = totalOut; self.recording = recording; self.sizes = sizes; self.unreadable = unreadable
        self.apps = apps; self.events = events
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        epoch = try c.value(.epoch, "")
        seq = try c.value(.seq, 0)
        since = c.time(.since)
        totalIn = max(0, try c.value(.totalIn, 0))
        totalOut = max(0, try c.value(.totalOut, 0))
        recording = try c.value(.recording, false)
        sizes = try c.value(.sizes, false)
        unreadable = try c.value(.unreadable, 0)
        apps = try c.value(.apps, [])
        events = try c.value(.events, [])
    }

    /// Bytes received and sent together, since recording began.
    public var total: Int64 { totalIn + totalOut }
}

/// The answer to `net_history`: one page of an app's requests, newest first.
public struct NetHistoryEvent: Decodable, Equatable, Sendable {
    public var requestID: String
    public var requests: [NetRequest]
    /// The cursor of the next page; empty at the end.
    public var next: String
    /// Details before this time were dropped to save space.
    public var droppedBefore: Date?

    enum CodingKeys: String, CodingKey {
        case requests, next
        case requestID = "request_id", droppedBefore = "dropped_before"
    }

    public init(requestID: String = "", requests: [NetRequest] = [], next: String = "", droppedBefore: Date? = nil) {
        self.requestID = requestID; self.requests = requests; self.next = next; self.droppedBefore = droppedBefore
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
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
