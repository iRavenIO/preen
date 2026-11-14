import Foundation

// Wire models for the engine's JSON-line protocol (core/serve/protocol.go).
// Decoding tolerates unknown fields and missing optional ones: the engine
// only ever adds fields within one protocol version.

/// The protocol version this app speaks.
public let appProtocolVersion = 1

extension KeyedDecodingContainer {
    fileprivate func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

// MARK: Events

public struct HelloModuleGroup: Codable, Sendable, Equatable {
    public var id: String
    public var title: String
    public init(id: String, title: String) { self.id = id; self.title = title }
}

public struct HelloModule: Codable, Sendable, Equatable {
    public var id: String
    public var title: String
    public var summary: String
    public var groups: [HelloModuleGroup]

    enum CodingKeys: String, CodingKey { case id, title, summary, groups }
    public init(id: String, title: String = "", summary: String = "", groups: [HelloModuleGroup] = []) {
        self.id = id; self.title = title; self.summary = summary; self.groups = groups
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        title = try c.value(.title, "")
        summary = try c.value(.summary, "")
        groups = try c.value(.groups, [])
    }
}

public struct HelloEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var protocolVersion: Int
    public var version: String
    /// Not sent by older engines.
    public var modules: [HelloModule]?
    /// The engine's operations log. Empty from older engines or when it keeps none.
    public var logPath: String
    /// What the engine offers besides its modules, such as "memory". Empty
    /// from older engines.
    public var capabilities: [String]

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", protocolVersion = "protocol", version, modules, logPath = "log_path", capabilities
    }
    public init(requestID: String, protocolVersion: Int, version: String, modules: [HelloModule]? = nil,
                logPath: String = "", capabilities: [String] = []) {
        self.requestID = requestID; self.protocolVersion = protocolVersion
        self.version = version; self.modules = modules; self.logPath = logPath; self.capabilities = capabilities
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        protocolVersion = try c.value(.protocolVersion, 0)
        version = try c.value(.version, "")
        modules = try c.decodeIfPresent([HelloModule].self, forKey: .modules)
        logPath = try c.value(.logPath, "")
        capabilities = try c.value(.capabilities, [])
    }
}

public struct ProgressEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var items: Int
    public var bytes: Int64
    /// The stage a module's scan has reached (app-index, matching or
    /// measuring). Empty in the events that only count.
    public var stage: String

    enum CodingKeys: String, CodingKey { case requestID = "request_id", items, bytes, stage }
    public init(requestID: String, items: Int, bytes: Int64, stage: String = "") {
        self.requestID = requestID; self.items = items; self.bytes = bytes; self.stage = stage
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        items = try c.value(.items, 0)
        bytes = try c.value(.bytes, 0)
        stage = try c.value(.stage, "")
    }
}

public struct ItemBody: Codable, Sendable, Equatable {
    public var id: String
    public var path: String
    public var rule: String
    public var module: String
    public var group: String
    public var title: String
    public var risk: String
    public var remove: String
    public var preselected: Bool
    public var sizeOnDisk: Int64
    public var nominalSize: Int64
    /// RFC 3339 text, or nil when the engine does not know.
    public var lastUsed: String?
    public var partial: Bool
    /// "", "owner-running" or "owner-unknown".
    public var blocked: String
    public var blockedBy: String
    /// The argument list of the owner command, only for items removed by command.
    public var command: [String]?
    /// The id of the tool that owns the command (xcrun, go, ollama). Empty when
    /// the engine does not say.
    public var tool: String
    /// The name of the listed thing the item stands for (a simulator, a model).
    public var label: String
    /// True when the sizes are what the owner's tool reported.
    public var sizeFromTool: Bool
    /// True when the tool says it will not remove the item.
    public var toolRefuses: Bool

    // The fields below belong to the applications module and are empty for
    // every other item.

    /// Ties the items of one bundle together for this scan. Empty for a
    /// leftover and for a part that several bundles claim.
    public var appKey: String
    /// For a shared part: the keys of every bundle that claims it.
    public var appKeys: [String]
    /// The bundle id. For a leftover: the id its name carries.
    public var app: String
    /// The name of the app to show. For a leftover: the id.
    public var appName: String
    /// bundle, support, caches, container, scripts, saved-state, logs,
    /// web-data, preferences or launch-agent.
    public var part: String
    /// How the path was tied to the app: bundle, id, container or name.
    public var match: String
    /// Why a part is not ticked with its app: documents, large, or the title
    /// of another module's item inside it.
    public var holds: String
    /// True for an item that is ticked together with its app.
    public var appDefault: Bool

    enum CodingKeys: String, CodingKey {
        case id, path, rule, module, group, title, risk, remove, preselected
        case sizeOnDisk = "size_on_disk", nominalSize = "nominal_size", lastUsed = "last_used"
        case partial, blocked, blockedBy = "blocked_by"
        case command, tool, label, sizeFromTool = "size_from_tool", toolRefuses = "tool_refuses"
        case appKey = "app_key", appKeys = "app_keys", app, appName = "app_name", part, match, holds
        case appDefault = "app_default"
    }
    public init(id: String, path: String = "", rule: String = "", module: String = "", group: String = "",
                title: String = "", risk: String = "", remove: String = "", preselected: Bool = false,
                sizeOnDisk: Int64 = 0, nominalSize: Int64 = 0, lastUsed: String? = nil,
                partial: Bool = false, blocked: String = "", blockedBy: String = "",
                command: [String]? = nil, tool: String = "", label: String = "", sizeFromTool: Bool = false,
                toolRefuses: Bool = false, appKey: String = "", appKeys: [String] = [], app: String = "",
                appName: String = "", part: String = "", match: String = "", holds: String = "",
                appDefault: Bool = false) {
        self.id = id; self.path = path; self.rule = rule; self.module = module; self.group = group
        self.title = title; self.risk = risk; self.remove = remove; self.preselected = preselected
        self.sizeOnDisk = sizeOnDisk; self.nominalSize = nominalSize; self.lastUsed = lastUsed
        self.partial = partial; self.blocked = blocked; self.blockedBy = blockedBy
        self.command = command; self.tool = tool; self.label = label; self.sizeFromTool = sizeFromTool; self.toolRefuses = toolRefuses
        self.appKey = appKey; self.appKeys = appKeys; self.app = app; self.appName = appName
        self.part = part; self.match = match; self.holds = holds; self.appDefault = appDefault
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        path = try c.value(.path, "")
        rule = try c.value(.rule, "")
        module = try c.value(.module, "")
        group = try c.value(.group, "")
        title = try c.value(.title, "")
        risk = try c.value(.risk, "")
        remove = try c.value(.remove, "")
        preselected = try c.value(.preselected, false)
        sizeOnDisk = try c.value(.sizeOnDisk, 0)
        nominalSize = try c.value(.nominalSize, 0)
        lastUsed = try c.decodeIfPresent(String.self, forKey: .lastUsed)
        partial = try c.value(.partial, false)
        blocked = try c.value(.blocked, "")
        blockedBy = try c.value(.blockedBy, "")
        command = try c.decodeIfPresent([String].self, forKey: .command)
        tool = try c.value(.tool, "")
        label = try c.value(.label, "")
        sizeFromTool = try c.value(.sizeFromTool, false)
        toolRefuses = try c.value(.toolRefuses, false)
        appKey = try c.value(.appKey, "")
        appKeys = try c.value(.appKeys, [])
        app = try c.value(.app, "")
        appName = try c.value(.appName, "")
        part = try c.value(.part, "")
        match = try c.value(.match, "")
        holds = try c.value(.holds, "")
        appDefault = try c.value(.appDefault, false)
    }
}

public struct ItemEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var item: ItemBody
    enum CodingKeys: String, CodingKey { case requestID = "request_id", item }
    public init(requestID: String, item: ItemBody) { self.requestID = requestID; self.item = item }
}

public struct NoteBody: Codable, Sendable, Equatable {
    public var rule: String
    public var path: String
    public var reason: String
    /// A short plain-text remark, for the reasons that have one.
    public var detail: String
    /// A size, for the reasons that have one.
    public var bytes: Int64
    public init(rule: String = "", path: String = "", reason: String = "", detail: String = "", bytes: Int64 = 0) {
        self.rule = rule; self.path = path; self.reason = reason; self.detail = detail; self.bytes = bytes
    }
    enum CodingKeys: String, CodingKey { case rule, path, reason, detail, bytes }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        rule = try c.value(.rule, "")
        path = try c.value(.path, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
        bytes = try c.value(.bytes, 0)
    }
}

public struct FreeBody: Codable, Sendable, Equatable {
    public var raw: Int64
    /// Nil when the engine did not send it, as for the free space around a run.
    /// Then no purgeable figure is shown.
    public var withPurgeable: Int64?
    enum CodingKeys: String, CodingKey { case raw, withPurgeable = "with_purgeable" }
    public init(raw: Int64 = 0, withPurgeable: Int64? = nil) { self.raw = raw; self.withPurgeable = withPurgeable }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        raw = try c.value(.raw, 0)
        withPurgeable = try c.decodeIfPresent(Int64.self, forKey: .withPurgeable)
    }
}

public struct GroupBody: Codable, Sendable, Equatable {
    public var id: String
    /// Not sent by older engines.
    public var title: String?
    public var rules: [String]
    public var items: Int
    public var size: Int64
    public var selected: Int
    public var selectedSize: Int64
    /// "ok", "empty" or "no-access".
    public var state: String

    enum CodingKeys: String, CodingKey {
        case id, title, rules, items, size, selected, selectedSize = "selected_size", state
    }
    public init(id: String, title: String? = nil, rules: [String] = [], items: Int = 0, size: Int64 = 0,
                selected: Int = 0, selectedSize: Int64 = 0, state: String = "ok") {
        self.id = id; self.title = title; self.rules = rules; self.items = items; self.size = size
        self.selected = selected; self.selectedSize = selectedSize; self.state = state
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        title = try c.decodeIfPresent(String.self, forKey: .title)
        rules = try c.value(.rules, [])
        items = try c.value(.items, 0)
        size = try c.value(.size, 0)
        selected = try c.value(.selected, 0)
        selectedSize = try c.value(.selectedSize, 0)
        state = try c.value(.state, "")
    }
}

public struct ScanDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var session: String
    /// "finished" or "cancelled".
    public var state: String
    public var notes: [NoteBody]
    public var groups: [GroupBody]
    public var free: FreeBody

    enum CodingKeys: String, CodingKey { case requestID = "request_id", session, state, notes, groups, free }
    public init(requestID: String, session: String = "", state: String = "finished", notes: [NoteBody] = [],
                groups: [GroupBody] = [], free: FreeBody = FreeBody()) {
        self.requestID = requestID; self.session = session; self.state = state
        self.notes = notes; self.groups = groups; self.free = free
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        session = try c.value(.session, "")
        state = try c.value(.state, "")
        notes = try c.value(.notes, [])
        groups = try c.value(.groups, [])
        free = try c.value(.free, FreeBody())
    }
}

public struct AcceptedBody: Codable, Sendable, Equatable {
    public var item: String
    public var action: String
    public init(item: String, action: String) { self.item = item; self.action = action }
    enum CodingKeys: String, CodingKey { case item, action }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        item = try c.value(.item, "")
        action = try c.value(.action, "")
    }
}

public struct RejectedBody: Codable, Sendable, Equatable {
    public var item: String
    public var reason: String
    public var detail: String
    public init(item: String, reason: String, detail: String = "") {
        self.item = item; self.reason = reason; self.detail = detail
    }
    enum CodingKeys: String, CodingKey { case item, reason, detail }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        item = try c.value(.item, "")
        reason = try c.value(.reason, "")
        detail = try c.value(.detail, "")
    }
}

public struct PlanReadyEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var accepted: [AcceptedBody]
    public var rejected: [RejectedBody]
    enum CodingKeys: String, CodingKey { case requestID = "request_id", plan, accepted, rejected }
    public init(requestID: String, plan: String, accepted: [AcceptedBody] = [], rejected: [RejectedBody] = []) {
        self.requestID = requestID; self.plan = plan; self.accepted = accepted; self.rejected = rejected
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        plan = try c.value(.plan, "")
        accepted = try c.value(.accepted, [])
        rejected = try c.value(.rejected, [])
    }
}

public struct ResultEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var item: String
    public var path: String
    public var state: String
    public var reason: String
    public var bytes: Int64
    public var dryRun: Bool
    public var trashedTo: String
    /// Why a command item failed, in plain words, when the engine says.
    public var detail: String

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", item, path, state, reason, bytes
        case dryRun = "dry_run", trashedTo = "trashed_to", detail
    }
    public init(requestID: String, item: String, path: String = "", state: String = "", reason: String = "",
                bytes: Int64 = 0, dryRun: Bool = false, trashedTo: String = "", detail: String = "") {
        self.requestID = requestID; self.item = item; self.path = path; self.state = state
        self.reason = reason; self.bytes = bytes; self.dryRun = dryRun; self.trashedTo = trashedTo
        self.detail = detail
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        item = try c.value(.item, "")
        path = try c.value(.path, "")
        state = try c.value(.state, "")
        reason = try c.value(.reason, "")
        bytes = try c.value(.bytes, 0)
        dryRun = try c.value(.dryRun, false)
        trashedTo = try c.value(.trashedTo, "")
        detail = try c.value(.detail, "")
    }
}

public struct SummaryBody: Codable, Sendable, Equatable {
    public var deleted: Int
    public var trashed: Int
    public var skipped: Int
    public var failed: Int
    public var freedBytes: Int64
    public var trashedBytes: Int64
    public var dryRun: Bool

    enum CodingKeys: String, CodingKey {
        case deleted, trashed, skipped, failed
        case freedBytes = "freed_bytes", trashedBytes = "trashed_bytes", dryRun = "dry_run"
    }
    public init(deleted: Int = 0, trashed: Int = 0, skipped: Int = 0, failed: Int = 0,
                freedBytes: Int64 = 0, trashedBytes: Int64 = 0, dryRun: Bool = false) {
        self.deleted = deleted; self.trashed = trashed; self.skipped = skipped; self.failed = failed
        self.freedBytes = freedBytes; self.trashedBytes = trashedBytes; self.dryRun = dryRun
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        deleted = try c.value(.deleted, 0)
        trashed = try c.value(.trashed, 0)
        skipped = try c.value(.skipped, 0)
        failed = try c.value(.failed, 0)
        freedBytes = try c.value(.freedBytes, 0)
        trashedBytes = try c.value(.trashedBytes, 0)
        dryRun = try c.value(.dryRun, false)
    }
}

/// The code and message of a failure reported inside another event.
public struct ErrorBody: Codable, Sendable, Equatable {
    public var code: String
    public var message: String
    public init(code: String, message: String = "") { self.code = code; self.message = message }
    enum CodingKeys: String, CodingKey { case code, message }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        code = try c.value(.code, "")
        message = try c.value(.message, "")
    }
}

public struct RunDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var summary: SummaryBody
    /// Set when the run failed after items were reported; the summary holds the totals so far.
    public var error: ErrorBody?
    /// Free space before and after a real run, raw only. Absent for a dry run
    /// and when the engine could not measure it.
    public var freeBefore: FreeBody?
    public var freeAfter: FreeBody?
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", summary, error, freeBefore = "free_before", freeAfter = "free_after"
    }
    public init(requestID: String, summary: SummaryBody, error: ErrorBody? = nil,
                freeBefore: FreeBody? = nil, freeAfter: FreeBody? = nil) {
        self.requestID = requestID; self.summary = summary; self.error = error
        self.freeBefore = freeBefore; self.freeAfter = freeAfter
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        summary = try c.value(.summary, SummaryBody())
        error = try c.decodeIfPresent(ErrorBody.self, forKey: .error)
        freeBefore = try c.decodeIfPresent(FreeBody.self, forKey: .freeBefore)
        freeAfter = try c.decodeIfPresent(FreeBody.self, forKey: .freeAfter)
    }
}

public struct IgnoreEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var module: String
    public var paths: [String]
    enum CodingKeys: String, CodingKey { case requestID = "request_id", module, paths }
    public init(requestID: String, module: String, paths: [String] = []) {
        self.requestID = requestID; self.module = module; self.paths = paths
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        module = try c.value(.module, "")
        paths = try c.value(.paths, [])
    }
}

/// The answer to a roots request: the folders searched for a module.
public struct RootsEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var module: String
    public var paths: [String]
    enum CodingKeys: String, CodingKey { case requestID = "request_id", module, paths }
    public init(requestID: String, module: String, paths: [String] = []) {
        self.requestID = requestID; self.module = module; self.paths = paths
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        module = try c.value(.module, "")
        paths = try c.value(.paths, [])
    }
}

public struct StatusLocation: Codable, Sendable, Equatable {
    public var id: String
    public var title: String
    /// "readable", "not readable" or "not present".
    public var state: String
    public init(id: String, title: String = "", state: String = "") {
        self.id = id; self.title = title; self.state = state
    }
    enum CodingKeys: String, CodingKey { case id, title, state }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        title = try c.value(.title, "")
        state = try c.value(.state, "")
    }
}

public struct StatusEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var version: String
    /// "granted", "denied" or "unknown".
    public var fullDiskAccess: String
    public var locations: [StatusLocation]
    /// The engine's operations log. Empty from older engines or when it keeps none.
    public var logPath: String
    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", version, fullDiskAccess = "full_disk_access", locations, logPath = "log_path"
    }
    public init(requestID: String, version: String = "", fullDiskAccess: String = "unknown",
                locations: [StatusLocation] = [], logPath: String = "") {
        self.requestID = requestID; self.version = version
        self.fullDiskAccess = fullDiskAccess; self.locations = locations; self.logPath = logPath
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        version = try c.value(.version, "")
        fullDiskAccess = try c.value(.fullDiskAccess, "unknown")
        locations = try c.value(.locations, [])
        logPath = try c.value(.logPath, "")
    }
}

public struct ErrorEvent: Codable, Sendable, Equatable {
    /// Empty when the engine could not tell which request was meant.
    public var requestID: String
    public var code: String
    public var message: String
    enum CodingKeys: String, CodingKey { case requestID = "request_id", code, message }
    public init(requestID: String = "", code: String, message: String = "") {
        self.requestID = requestID; self.code = code; self.message = message
    }
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        code = try c.value(.code, "")
        message = try c.value(.message, "")
    }
}

/// One line from the engine.
public enum EngineEvent: Sendable, Equatable {
    case hello(HelloEvent)
    case progress(ProgressEvent)
    case item(ItemEvent)
    case scanDone(ScanDoneEvent)
    case planReady(PlanReadyEvent)
    case result(ResultEvent)
    case runDone(RunDoneEvent)
    case ignore(IgnoreEvent)
    case roots(RootsEvent)
    case status(StatusEvent)
    case error(ErrorEvent)
    /// A type this app does not know yet (a later additive engine).
    case unknown(type: String, requestID: String)

    public var requestID: String {
        switch self {
        case .hello(let e): e.requestID
        case .progress(let e): e.requestID
        case .item(let e): e.requestID
        case .scanDone(let e): e.requestID
        case .planReady(let e): e.requestID
        case .result(let e): e.requestID
        case .runDone(let e): e.requestID
        case .ignore(let e): e.requestID
        case .roots(let e): e.requestID
        case .status(let e): e.requestID
        case .error(let e): e.requestID
        case .unknown(_, let id): id
        }
    }

    /// True for the event that ends a request's stream.
    public var isTerminal: Bool {
        switch self {
        case .hello, .scanDone, .planReady, .runDone, .ignore, .roots, .status, .error: true
        case .progress, .item, .result, .unknown: false
        }
    }

    /// Decodes one engine line.
    public static func decode(line: Data, decoder: JSONDecoder = JSONDecoder()) throws -> EngineEvent {
        struct Envelope: Decodable { var type: String; var request_id: String? }
        let env = try decoder.decode(Envelope.self, from: line)
        switch env.type {
        case "hello": return .hello(try decoder.decode(HelloEvent.self, from: line))
        case "progress": return .progress(try decoder.decode(ProgressEvent.self, from: line))
        case "item": return .item(try decoder.decode(ItemEvent.self, from: line))
        case "scan_done": return .scanDone(try decoder.decode(ScanDoneEvent.self, from: line))
        case "plan_ready": return .planReady(try decoder.decode(PlanReadyEvent.self, from: line))
        case "result": return .result(try decoder.decode(ResultEvent.self, from: line))
        case "run_done": return .runDone(try decoder.decode(RunDoneEvent.self, from: line))
        case "ignore": return .ignore(try decoder.decode(IgnoreEvent.self, from: line))
        case "roots": return .roots(try decoder.decode(RootsEvent.self, from: line))
        case "status": return .status(try decoder.decode(StatusEvent.self, from: line))
        case "error": return .error(try decoder.decode(ErrorEvent.self, from: line))
        default: return .unknown(type: env.type, requestID: env.request_id ?? "")
        }
    }
}

// MARK: Requests

public enum IgnoreOp: String, Sendable { case add, remove, list }

/// What a roots request does to the list of search folders.
public enum RootsOp: String, Sendable { case add, remove, list }

/// Every request the engine takes. The client adds the request id.
public enum EngineRequest: Sendable, Equatable {
    case hello(protocolVersion: Int)
    case scan(modules: [String])
    case cancel(target: String)
    case plan(session: String, items: [String], confirmed: [String: Bool])
    case execute(plan: String, dryRun: Bool)
    case ignore(op: IgnoreOp, module: String, path: String?)
    case roots(op: RootsOp, module: String, path: String?)
    case status

    public var type: String {
        switch self {
        case .hello: "hello"
        case .scan: "scan"
        case .cancel: "cancel"
        case .plan: "plan"
        case .execute: "execute"
        case .ignore: "ignore"
        case .roots: "roots"
        case .status: "status"
        }
    }

    /// The JSON line (without the newline) for this request.
    public func encoded(id: String) throws -> Data {
        var o: [String: any Sendable] = ["type": type, "request_id": id]
        switch self {
        case .hello(let v): o["protocol"] = v
        case .scan(let m): o["modules"] = m
        case .cancel(let t): o["target"] = t
        case .plan(let s, let items, let confirmed):
            o["session"] = s; o["items"] = items; o["confirmed"] = confirmed
        case .execute(let p, let dry): o["plan"] = p; o["dry_run"] = dry
        case .ignore(let op, let module, let path):
            o["op"] = op.rawValue; o["module"] = module
            if let path { o["path"] = path }
        case .roots(let op, let module, let path):
            o["op"] = op.rawValue; o["module"] = module
            if let path { o["path"] = path }
        case .status: break
        }
        return try JSONSerialization.data(withJSONObject: o, options: [.sortedKeys, .withoutEscapingSlashes])
    }
}
