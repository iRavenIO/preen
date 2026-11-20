import Foundation

// Wire models for the uninstall that the administrator helper finishes (capability `uninstall-root`):
// the app row's `administrator` block, the root part of `plan_ready`, and `app_done`. Like the others,
// decoding tolerates unknown fields and missing ones. Every decoder of this part is here.

extension KeyedDecodingContainer {
    fileprivate func got<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

/// The capability that lets the helper move an app that needs an administrator.
public let uninstallRootCapability = "uninstall-root"

/// The `administrator` block of an app's bundle row: what goes to the helper.
public struct AppAdminBody: Codable, Sendable, Equatable {
    /// How many files under /Library go with the app, and their size.
    public var files: Int
    public var bytes: Int64
    public var bundleBytes: Int64
    /// The labels of the jobs the helper stops first.
    public var stops: [String]
    public var signature: String
    public var signedBy: String
    /// The engine's sentence: "The app and 2 files are removed as administrator."
    public var text: String
    enum CodingKeys: String, CodingKey { case files, bytes, bundleBytes = "bundle_bytes", stops, signature, signedBy = "signed_by", text }
    public init(files: Int = 0, bytes: Int64 = 0, bundleBytes: Int64 = 0, stops: [String] = [], signature: String = "",
                signedBy: String = "", text: String = "") {
        self.files = files; self.bytes = bytes; self.bundleBytes = bundleBytes; self.stops = stops
        self.signature = signature; self.signedBy = signedBy; self.text = text
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        files = try c.got(.files, 0); bytes = try c.got(.bytes, 0); bundleBytes = try c.got(.bundleBytes, 0)
        stops = try c.got(.stops, []); signature = try c.got(.signature, ""); signedBy = try c.got(.signedBy, "")
        text = try c.got(.text, "")
    }
}

/// One app the root plan moves: `administrator.apps` of `plan_ready`.
public struct RootPlanAppBody: Codable, Sendable, Equatable {
    public var appKey: String
    public var name: String
    public var bundleID: String
    /// The row id of the bundle.
    public var item: String
    /// The ids of the root parts that come with the app. Empty when the engine does not say.
    public var parts: [String]
    enum CodingKeys: String, CodingKey { case appKey = "app_key", name, bundleID = "bundle_id", item, parts }
    public init(appKey: String, name: String = "", bundleID: String = "", item: String = "", parts: [String] = []) {
        self.appKey = appKey; self.name = name; self.bundleID = bundleID; self.item = item; self.parts = parts
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        appKey = try c.got(.appKey, ""); name = try c.got(.name, ""); bundleID = try c.got(.bundleID, ""); item = try c.got(.item, ""); parts = try c.got(.parts, [])
    }
}

/// The jobs the helper stops for one app: `administrator.stops` of `plan_ready`.
public struct RootStopBody: Codable, Sendable, Equatable {
    public var appKey: String
    public var name: String
    public var labels: [String]
    enum CodingKeys: String, CodingKey { case appKey = "app_key", name, labels }
    public init(appKey: String, name: String = "", labels: [String] = []) { self.appKey = appKey; self.name = name; self.labels = labels }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        appKey = try c.got(.appKey, ""); name = try c.got(.name, ""); labels = try c.got(.labels, [])
    }
}

/// `app_done`: how one app ended, after the results of a run. The words are the engine's.
public struct AppDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var appKey: String
    public var bundleID: String
    public var name: String
    public var item: String
    /// `uninstalled`, `would-uninstall` or `not-uninstalled`.
    public var state: String
    public var reason: String
    public var note: String
    public var dryRun: Bool
    /// The jobs Preen stopped before it found the app could not be removed, and the engine's sentence about them.
    public var stoppedJobs: [String]
    public var stoppedText: String
    /// For an uninstalled app of the helper after a real run: the paths that stayed on this Mac.
    public var left: [String]
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", appKey = "app_key", bundleID = "bundle_id", name, item, state, reason, note, dryRun = "dry_run"
        case stoppedJobs = "stopped_jobs", stoppedText = "stopped_text", left
    }
    public init(requestID: String = "x", appKey: String, bundleID: String = "", name: String = "", item: String = "",
                state: String = "", reason: String = "", note: String = "", dryRun: Bool = false,
                stoppedJobs: [String] = [], stoppedText: String = "", left: [String] = []) {
        self.left = left; self.stoppedJobs = stoppedJobs; self.stoppedText = stoppedText
        self.requestID = requestID; self.appKey = appKey; self.bundleID = bundleID; self.name = name; self.item = item
        self.state = state; self.reason = reason; self.note = note; self.dryRun = dryRun
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.got(.requestID, ""); appKey = try c.got(.appKey, ""); bundleID = try c.got(.bundleID, "")
        name = try c.got(.name, ""); item = try c.got(.item, ""); state = try c.got(.state, "")
        reason = try c.got(.reason, ""); note = try c.got(.note, ""); dryRun = try c.got(.dryRun, false)
        stoppedJobs = try c.got(.stoppedJobs, []); stoppedText = try c.got(.stoppedText, ""); left = try c.got(.left, [])
    }
}
