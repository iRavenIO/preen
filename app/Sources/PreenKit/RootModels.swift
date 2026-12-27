import Foundation

extension KeyedDecodingContainer {
    fileprivate func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

/// The value of `by` for what the root helper did or found. An item without
/// `by` belongs to the person's own engine.
public let administratorBy = "administrator"

/// What the helper says about putting a moved item back.
public struct RestoreFacts: Codable, Sendable, Equatable {
    public var available: Bool
    public var entries: Int
    public var bytes: Int64
    public var attributes: Bool
    public var why: String
    enum CodingKeys: String, CodingKey { case available, entries, bytes, attributes, why }
    public init(available: Bool = false, entries: Int = 0, bytes: Int64 = 0, attributes: Bool = false, why: String = "") {
        self.available = available; self.entries = entries; self.bytes = bytes; self.attributes = attributes; self.why = why
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        available = try c.value(.available, false)
        entries = try c.value(.entries, 0)
        bytes = try c.value(.bytes, 0)
        attributes = try c.value(.attributes, false)
        why = try c.value(.why, "")
    }
}

/// One line of the root plan's dry run: what would happen to one item, and where it would go.
public struct RootDryLine: Codable, Sendable, Equatable {
    public var item: String
    public var path: String
    public var state: String
    public var reason: String
    public var detail: String
    public var bytes: Int64
    public var trashedTo: String
    public var restore: RestoreFacts?
    enum CodingKeys: String, CodingKey { case item, path, state, reason, detail, bytes, trashedTo = "trashed_to", restore }
    public init(item: String, path: String = "", state: String = "", reason: String = "", detail: String = "",
                bytes: Int64 = 0, trashedTo: String = "", restore: RestoreFacts? = nil) {
        self.item = item; self.path = path; self.state = state; self.reason = reason; self.detail = detail
        self.bytes = bytes; self.trashedTo = trashedTo; self.restore = restore
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        item = try c.value(.item, "")
        path = try c.value(.path, "")
        state = try c.value(.state, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        bytes = try c.value(.bytes, 0)
        trashedTo = try c.value(.trashedTo, "")
        restore = try c.decodeIfPresent(RestoreFacts.self, forKey: .restore)
    }
}

/// The `administrator` block of `plan_ready`: the root totals and the root dry run's lines.
public struct RootPlanPart: Codable, Sendable, Equatable {
    public var items: Int
    public var bytes: Int64
    public var dry: [RootDryLine]
    /// For a plan with apps: the apps the helper moves, and the jobs it stops first.
    public var apps: [RootPlanAppBody]
    public var stops: [RootStopBody]
    enum CodingKeys: String, CodingKey { case items, bytes, dry, apps, stops }
    public init(items: Int = 0, bytes: Int64 = 0, dry: [RootDryLine] = [], apps: [RootPlanAppBody] = [], stops: [RootStopBody] = []) {
        self.items = items; self.bytes = bytes; self.dry = dry; self.apps = apps; self.stops = stops
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.value(.items, 0)
        bytes = try c.value(.bytes, 0)
        dry = try c.value(.dry, [])
        apps = try c.value(.apps, [])
        stops = try c.value(.stops, [])
    }
}

/// The `person` block of `plan_ready`: the person's own totals.
public struct PersonPlanPart: Codable, Sendable, Equatable {
    public var items: Int
    public var bytes: Int64
    enum CodingKeys: String, CodingKey { case items, bytes }
    public init(items: Int = 0, bytes: Int64 = 0) { self.items = items; self.bytes = bytes }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        items = try c.value(.items, 0)
        bytes = try c.value(.bytes, 0)
    }
}

/// The `administrator` block of `run_done`: the root part of the run on its own.
public struct RootRunPart: Codable, Sendable, Equatable {
    public var trashed: Int
    public var skipped: Int
    public var failed: Int
    public var trashedBytes: Int64
    public var error: ErrorBody?
    enum CodingKeys: String, CodingKey { case trashed, skipped, failed, trashedBytes = "trashed_bytes", error }
    public init(trashed: Int = 0, skipped: Int = 0, failed: Int = 0, trashedBytes: Int64 = 0, error: ErrorBody? = nil) {
        self.trashed = trashed; self.skipped = skipped; self.failed = failed; self.trashedBytes = trashedBytes; self.error = error
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        trashed = try c.value(.trashed, 0)
        skipped = try c.value(.skipped, 0)
        failed = try c.value(.failed, 0)
        trashedBytes = try c.value(.trashedBytes, 0)
        error = try c.decodeIfPresent(ErrorBody.self, forKey: .error)
    }
}

/// The answer of `helper_state`.
public struct HelperStateEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var state: String
    public var build: String
    enum CodingKeys: String, CodingKey { case requestID = "request_id", state, build }
    public init(requestID: String, state: String = "", build: String = "") {
        self.requestID = requestID; self.state = state; self.build = build
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        state = try c.value(.state, "")
        build = try c.value(.build, "")
    }
}

/// The answer of `root_restore`: what a restore of one moved item would do (a dry run) or did.
public struct RootRestoreDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var record: String
    public var dryRun: Bool
    /// "would" for a dry run that can go on, "done", "refused" or "failed".
    public var state: String
    public var reason: String
    public var detail: String
    public var path: String
    public var trashedTo: String
    public var entries: Int
    public var restorable: Bool
    /// How many entries stay as they were, owned by someone else.
    public var left: Int
    /// In words, what the restore does, in order.
    public var steps: [String]
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", record, dryRun = "dry_run", state, reason, detail, path
        case trashedTo = "trashed_to", entries, restorable, left, steps
    }
    public init(requestID: String = "x", record: String, dryRun: Bool, state: String, reason: String = "", detail: String = "",
                path: String = "", trashedTo: String = "", entries: Int = 0, restorable: Bool = true, left: Int = 0, steps: [String] = []) {
        self.requestID = requestID; self.record = record; self.dryRun = dryRun; self.state = state; self.reason = reason
        self.detail = detail; self.path = path; self.trashedTo = trashedTo; self.entries = entries; self.restorable = restorable
        self.left = left; self.steps = steps
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        record = try c.value(.record, "")
        dryRun = try c.value(.dryRun, false)
        state = try c.value(.state, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        path = try c.value(.path, "")
        trashedTo = try c.value(.trashedTo, "")
        entries = try c.value(.entries, 0)
        restorable = try c.value(.restorable, false)
        left = try c.value(.left, 0)
        steps = try c.value(.steps, [])
    }
}
