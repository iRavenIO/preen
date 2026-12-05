import Foundation

/// The capability an engine lists when it answers `fw_list`, `fw_change`, `fw_enable` and `fw_lists`.
public let firewallCapability = "firewall"

private extension KeyedDecodingContainer {
    func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

/// The app a rule is for: its bundle id, its Team ID when it has one, and its name.
public struct FwApp: Codable, Equatable, Sendable {
    public var bundleID: String
    public var teamID: String?
    public var name: String

    enum CodingKeys: String, CodingKey { case name, bundleID = "bundle_id", teamID = "team_id" }

    public init(bundleID: String, teamID: String? = nil, name: String) {
        self.bundleID = bundleID; self.teamID = teamID; self.name = name
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        bundleID = try c.value(.bundleID, "")
        teamID = try c.decodeIfPresent(String.self, forKey: .teamID)
        name = try c.value(.name, "")
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(bundleID, forKey: .bundleID)
        if let teamID, !teamID.isEmpty { try c.encode(teamID, forKey: .teamID) }
        try c.encode(name, forKey: .name)
    }
}

/// One rule as the engine sends it: what pf made of it is in `enforced` and `reason`.
public struct FwRule: Decodable, Equatable, Sendable, Identifiable {
    public var id: String
    /// "block" or "allow".
    public var action: String
    /// "domain", "host", "ip", "range", "port", "country" or "app".
    public var kind: String
    public var value: String
    /// "out", "in" or "both".
    public var direction: String
    public var app: FwApp?
    public var note: String?
    public var enforced: Bool
    /// Why pf does not carry the rule out, in the engine's words.
    public var reason: String?
    /// True for a rule the person turned off: it stays in the list and enforces nothing (design 18.3).
    public var off: Bool
    /// The time the helper removes a timed allow, in whole seconds since 1970; 0 for a rule without one (design 21).
    public var until: Int64

    enum CodingKeys: String, CodingKey { case id, action, kind, value, direction, app, note, enforced, reason, off, until }

    public init(id: String, action: String = "block", kind: String, value: String, direction: String = "out",
                app: FwApp? = nil, note: String? = nil, enforced: Bool = true, reason: String? = nil, off: Bool = false,
                until: Int64 = 0) {
        self.id = id; self.action = action; self.kind = kind; self.value = value; self.direction = direction
        self.app = app; self.note = note; self.enforced = enforced; self.reason = reason; self.off = off
        self.until = until
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        action = try c.value(.action, "")
        kind = try c.value(.kind, "")
        value = try c.value(.value, "")
        direction = try c.value(.direction, "")
        app = try c.decodeIfPresent(FwApp.self, forKey: .app)
        note = try c.decodeIfPresent(String.self, forKey: .note)
        enforced = try c.value(.enforced, false)
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
        off = (try? c.decodeIfPresent(Bool.self, forKey: .off)) ?? false
        until = max(0, (try? c.decodeIfPresent(Int64.self, forKey: .until)) ?? 0)
    }
}

/// The capability an engine lists when it answers the list requests: `fw_list_import`, `fw_list_remove`,
/// `fw_list_export`, `fw_category` and `fw_log`.
public let firewallListsCapability = "firewall-lists"

/// One list, built in or the person's own, and whether it is on. An older engine sends only `id` and `on`: the rest
/// falls back to a built-in block list that is there.
public struct FwList: Decodable, Equatable, Sendable, Identifiable {
    public var id: String
    public var on: Bool
    /// False for a built-in list whose data is not in this build.
    public var available: Bool
    public var name: String
    public var source: String
    public var licence: String
    /// How many names the list holds.
    public var domains: Int
    /// "security", "ads", "content", "geography" or "custom"; empty from an older engine.
    public var category: String
    /// The country a geography list blocks, two letters; nil for every other list.
    public var country: String?
    /// "block" or "allow".
    public var action: String
    public var builtin: Bool
    /// True when a built-in list is on unless the person turned it off.
    public var isDefault: Bool

    enum CodingKeys: String, CodingKey {
        case id, on, available, name, source, licence, domains, category, action, builtin, country
        case isDefault = "default"
    }

    public init(id: String, on: Bool, available: Bool = true, name: String = "", source: String = "",
                licence: String = "", domains: Int = 0, category: String = "", action: String = "block",
                builtin: Bool = true, isDefault: Bool = false, country: String? = nil) {
        self.id = id; self.on = on; self.available = available; self.name = name; self.source = source
        self.licence = licence; self.domains = domains; self.category = category; self.action = action
        self.builtin = builtin; self.isDefault = isDefault; self.country = country
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        on = try c.value(.on, false)
        available = (try? c.decodeIfPresent(Bool.self, forKey: .available)) ?? true
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? ""
        source = (try? c.decodeIfPresent(String.self, forKey: .source)) ?? ""
        licence = (try? c.decodeIfPresent(String.self, forKey: .licence)) ?? ""
        domains = max(0, (try? c.decodeIfPresent(Int.self, forKey: .domains)) ?? 0)
        category = (try? c.decodeIfPresent(String.self, forKey: .category)) ?? ""
        action = (try? c.decodeIfPresent(String.self, forKey: .action)) ?? "block"
        builtin = (try? c.decodeIfPresent(Bool.self, forKey: .builtin)) ?? true
        isDefault = (try? c.decodeIfPresent(Bool.self, forKey: .isDefault)) ?? false
        let cc = ((try? c.decodeIfPresent(String.self, forKey: .country)) ?? nil)?.trimmingCharacters(in: .whitespaces)
        country = (cc?.isEmpty ?? true) ? nil : cc?.uppercased()
    }

    /// True for a list that lets its names through instead of blocking them.
    public var allows: Bool { action == "allow" }
}

/// One page of the firewall's log: blocked requests, newest first, and the cursor of the next page ("" at the end).
public struct FwLogPage: Decodable, Equatable, Sendable {
    public var requestID: String
    public var requests: [NetRequest]
    public var next: String

    enum CodingKeys: String, CodingKey { case requests, next, requestID = "request_id" }

    public init(requestID: String = "", requests: [NetRequest] = [], next: String = "") {
        self.requestID = requestID; self.requests = requests; self.next = next
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        requests = try c.value(.requests, [])
        next = try c.value(.next, "")
    }
}

/// The answer to `fw_list_export`: how many names were written.
public struct FwExported: Decodable, Equatable, Sendable {
    public var requestID: String
    public var count: Int

    enum CodingKeys: String, CodingKey { case count, requestID = "request_id" }

    public init(requestID: String = "", count: Int) { self.requestID = requestID; self.count = count }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        count = try c.value(.count, 0)
    }
}

/// The answer to `fw_list_search` (`fw_list_found`, design 22 and 23): the names of one list that match, from the
/// match at `offset` on, at most 200, in the list's order, how many the list holds and how many match.
public struct FwListFound: Decodable, Equatable, Sendable {
    public var requestID: String
    public var list: String
    public var count: Int
    public var matched: Int
    /// The place of the first name among all matches; 0 when the engine did not say.
    public var offset: Int
    public var names: [String]

    /// The most names one answer holds.
    public static let limit = 200

    enum CodingKeys: String, CodingKey { case list, count, matched, offset, names, requestID = "request_id" }

    public init(requestID: String = "", list: String, count: Int, matched: Int, offset: Int = 0, names: [String]) {
        self.requestID = requestID; self.list = list; self.count = count; self.matched = matched
        self.offset = offset; self.names = names
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        list = try c.value(.list, "")
        count = max(0, try c.value(.count, 0))
        matched = max(0, try c.value(.matched, 0))
        offset = max(0, try c.value(.offset, 0))
        names = Array(try c.value(.names, [String]()).prefix(Self.limit))
    }
}

/// The answer to each of the four firewall requests.
public struct FwState: Decodable, Equatable, Sendable {
    public var requestID: String
    public var enabled: Bool
    public var engine: String
    /// True when Preen holds pf on.
    public var active: Bool
    public var rules: [FwRule]
    public var lists: [FwList]
    /// True when a pf table reached its limit, so some addresses of the rules are not blocked.
    public var cut: Bool
    /// True when the reply was too large and only part of the rules came.
    public var truncated: Bool
    /// The last failure to apply the rules; nil or empty when there is none.
    public var error: String?
    /// The answer to `fw_list_import`: the names kept and the lines that were not names.
    public var kept: Int?
    public var skipped: Int?
    /// The places blocked now, each once (design 18.3). Empty when the firewall is off or the engine is older.
    public var geoBlocked: [FwGeoBlocked]

    enum CodingKeys: String, CodingKey {
        case enabled, engine, active, rules, lists, cut, truncated, error, kept, skipped
        case requestID = "request_id", geoBlocked = "geo_blocked"
    }

    public init(requestID: String = "", enabled: Bool = false, engine: String = "pf", active: Bool = false,
                rules: [FwRule] = [], lists: [FwList] = [], cut: Bool = false, truncated: Bool = false,
                error: String? = nil, kept: Int? = nil, skipped: Int? = nil, geoBlocked: [FwGeoBlocked] = []) {
        self.requestID = requestID; self.enabled = enabled; self.engine = engine; self.active = active
        self.rules = rules; self.lists = lists; self.cut = cut; self.truncated = truncated; self.error = error
        self.kept = kept; self.skipped = skipped; self.geoBlocked = geoBlocked
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        enabled = try c.value(.enabled, false)
        engine = try c.value(.engine, "")
        active = try c.value(.active, false)
        rules = try c.value(.rules, [])
        lists = try c.value(.lists, [])
        cut = try c.value(.cut, false)
        truncated = try c.value(.truncated, false)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        kept = try? c.decodeIfPresent(Int.self, forKey: .kept)
        skipped = try? c.decodeIfPresent(Int.self, forKey: .skipped)
        geoBlocked = ((try? c.decodeIfPresent([FwGeoBlocked].self, forKey: .geoBlocked)) ?? nil) ?? []
    }
}

/// The capability an engine lists when it answers `fw_rule_set`, `geo_search` and `net_shapes` and sends the
/// geography lists, `off` rules and `geo_blocked` (design 18).
public let geoPlacesCapability = "geo-places"

/// One place blocked now: a country (`code`) or a city (`value` "CC/Name", its country and its point).
public struct FwGeoBlocked: Decodable, Equatable, Sendable, Identifiable {
    /// "country" or "city".
    public var kind: String
    /// The country's two letters; empty for a city.
    public var code: String
    /// The city's "CC/Name"; empty for a country.
    public var value: String
    public var name: String
    /// The city's country, two letters; empty for a country.
    public var country: String
    public var lon: Double?
    public var lat: Double?

    public var id: String { kind == "city" ? "city:\(value)" : "country:\(code)" }

    enum CodingKeys: String, CodingKey { case kind, code, value, name, country, lon, lat }

    public init(kind: String, code: String = "", value: String = "", name: String = "", country: String = "",
                lon: Double? = nil, lat: Double? = nil) {
        self.kind = kind; self.code = code; self.value = value; self.name = name; self.country = country
        self.lon = lon; self.lat = lat
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = ((try? c.decodeIfPresent(String.self, forKey: .kind)) ?? nil) ?? ""
        code = (((try? c.decodeIfPresent(String.self, forKey: .code)) ?? nil) ?? "").uppercased()
        value = ((try? c.decodeIfPresent(String.self, forKey: .value)) ?? nil) ?? ""
        name = ((try? c.decodeIfPresent(String.self, forKey: .name)) ?? nil) ?? ""
        country = (((try? c.decodeIfPresent(String.self, forKey: .country)) ?? nil) ?? "").uppercased()
        lon = (try? c.decodeIfPresent(Double.self, forKey: .lon)) ?? nil
        lat = (try? c.decodeIfPresent(Double.self, forKey: .lat)) ?? nil
    }
}

/// One match of `geo_search`: a country (`value` the code) or a city (`value` "CC/Name").
public struct GeoPlace: Decodable, Equatable, Sendable, Identifiable {
    /// "country" or "city".
    public var kind: String
    public var value: String
    public var name: String
    public var country: String
    public var countryName: String
    public var lon: Double?
    public var lat: Double?

    public var id: String { "\(kind):\(value)" }

    enum CodingKeys: String, CodingKey { case kind, value, name, country, lon, lat, countryName = "country_name" }

    public init(kind: String, value: String, name: String, country: String, countryName: String = "",
                lon: Double? = nil, lat: Double? = nil) {
        self.kind = kind; self.value = value; self.name = name; self.country = country; self.countryName = countryName
        self.lon = lon; self.lat = lat
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = ((try? c.decodeIfPresent(String.self, forKey: .kind)) ?? nil) ?? ""
        value = ((try? c.decodeIfPresent(String.self, forKey: .value)) ?? nil) ?? ""
        name = ((try? c.decodeIfPresent(String.self, forKey: .name)) ?? nil) ?? ""
        country = (((try? c.decodeIfPresent(String.self, forKey: .country)) ?? nil) ?? "").uppercased()
        countryName = ((try? c.decodeIfPresent(String.self, forKey: .countryName)) ?? nil) ?? ""
        lon = (try? c.decodeIfPresent(Double.self, forKey: .lon)) ?? nil
        lat = (try? c.decodeIfPresent(Double.self, forKey: .lat)) ?? nil
    }

    /// True for a city; every other kind is taken as a country.
    public var isCity: Bool { kind == "city" }
}

/// The answer to `geo_search` (`geo_places`): countries first, then cities.
public struct GeoPlacesPage: Decodable, Equatable, Sendable {
    public var requestID: String
    public var places: [GeoPlace]

    enum CodingKeys: String, CodingKey { case places, requestID = "request_id" }

    public init(requestID: String = "", places: [GeoPlace] = []) { self.requestID = requestID; self.places = places }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = ((try? c.decodeIfPresent(String.self, forKey: .requestID)) ?? nil) ?? ""
        places = ((try? c.decodeIfPresent([GeoPlace].self, forKey: .places)) ?? nil) ?? []
    }
}

/// The outline of one country: rings as flat lists `lon, lat, lon, lat, ...` in degrees.
public struct NetShape: Decodable, Equatable, Sendable {
    public var code: String
    public var rings: [[Double]]

    enum CodingKeys: String, CodingKey { case code, rings }

    public init(code: String, rings: [[Double]]) { self.code = code; self.rings = rings }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        code = (((try? c.decodeIfPresent(String.self, forKey: .code)) ?? nil) ?? "").uppercased()
        rings = ((try? c.decodeIfPresent([[Double]].self, forKey: .rings)) ?? nil) ?? []
    }
}

/// The answer to `net_shapes`.
public struct NetShapesPage: Decodable, Equatable, Sendable {
    public var requestID: String
    public var shapes: [NetShape]

    enum CodingKeys: String, CodingKey { case shapes, requestID = "request_id" }

    public init(requestID: String = "", shapes: [NetShape] = []) { self.requestID = requestID; self.shapes = shapes }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = ((try? c.decodeIfPresent(String.self, forKey: .requestID)) ?? nil) ?? ""
        shapes = ((try? c.decodeIfPresent([NetShape].self, forKey: .shapes)) ?? nil) ?? []
    }
}

/// A new rule as the window sends it. It has no id: the helper gives it one.
public struct FwNewRule: Encodable, Equatable, Sendable {
    public var action: String
    public var kind: String
    public var value: String
    public var direction: String
    public var app: FwApp?
    public var note: String?
    /// The time the helper removes the rule, in whole seconds since 1970; 0 for none. Sent only when above 0.
    public var until: Int64

    enum CodingKeys: String, CodingKey { case action, kind, value, direction, app, note, until }

    public init(action: String = "block", kind: String, value: String, direction: String = "out", app: FwApp? = nil,
                note: String? = nil, until: Int64 = 0) {
        self.action = action; self.kind = kind; self.value = value; self.direction = direction
        self.app = app; self.note = note; self.until = until
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(action, forKey: .action)
        try c.encode(kind, forKey: .kind)
        try c.encode(value, forKey: .value)
        try c.encode(direction, forKey: .direction)
        if let app { try c.encode(app, forKey: .app) }
        if let note, !note.isEmpty { try c.encode(note, forKey: .note) }
        if until > 0 { try c.encode(until, forKey: .until) }
    }
}

/// Reads the one answer of a firewall request: its `fw_state`, or the engine's error.
public enum FirewallReply {
    public static func state(of call: EngineCall) async throws -> FwState {
        for try await ev in call.events {
            switch ev {
            case .fwState(let s): return s
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: continue
            }
        }
        throw EngineError.engine(code: "no-answer", message: FirewallText.noAnswer)
    }

    /// The one answer of `fw_log`.
    public static func log(of call: EngineCall) async throws -> FwLogPage {
        for try await ev in call.events {
            switch ev {
            case .fwLog(let p): return p
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: continue
            }
        }
        throw EngineError.engine(code: "no-answer", message: FirewallText.noAnswer)
    }

    /// The one answer of `geo_search`.
    public static func places(of call: EngineCall) async throws -> GeoPlacesPage {
        for try await ev in call.events {
            switch ev {
            case .geoPlaces(let p): return p
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: continue
            }
        }
        throw EngineError.engine(code: "no-answer", message: FirewallText.noAnswer)
    }

    /// The one answer of `net_shapes`.
    public static func shapes(of call: EngineCall) async throws -> NetShapesPage {
        for try await ev in call.events {
            switch ev {
            case .netShapes(let p): return p
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: continue
            }
        }
        throw EngineError.engine(code: "no-answer", message: FirewallText.noAnswer)
    }

    /// The one answer of `fw_list_export`.
    public static func exported(of call: EngineCall) async throws -> FwExported {
        for try await ev in call.events {
            switch ev {
            case .fwExported(let x): return x
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: continue
            }
        }
        throw EngineError.engine(code: "no-answer", message: FirewallText.noAnswer)
    }

    /// The one answer of `fw_list_search`.
    public static func found(of call: EngineCall) async throws -> FwListFound {
        for try await ev in call.events {
            switch ev {
            case .fwListFound(let x): return x
            case .error(let e): throw EngineError.engine(code: e.code, message: e.message)
            default: continue
            }
        }
        throw EngineError.engine(code: "no-answer", message: FirewallText.noAnswer)
    }
}
