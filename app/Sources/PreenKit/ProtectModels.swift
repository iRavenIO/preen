import Foundation

// Wire models of the Protection requests (core/serve/protect.go). Decoding
// tolerates unknown fields and missing optional ones, like the other events.

extension KeyedDecodingContainer {
    fileprivate func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

/// The capability an engine lists when it takes the Protection requests.
public let protectCapability = "protect"
/// The engine takes `protect_file`.
public let protectFileCapability = "protect-file"
/// The check of one file, folder or app the person names.
public let protectCheckCapability = "protect-check"
/// The engine takes `finding` in place of `picks` in `protect_root_plan`.
public let protectRootFileCapability = "protect-root-file"

/// The group the engine put a finding in. A group this app does not know is `unknown`.
public enum ProtectGroup: String, Codable, Sendable, Equatable, Hashable {
    case malware = "Malware"
    case adware = "Adware and unwanted"
    case suspicious = "Suspicious"
    case unknown

    public init(from decoder: Decoder) throws {
        let s = try decoder.singleValueContainer().decode(String.self)
        self = ProtectGroup(rawValue: s) ?? .unknown
    }
}

/// What a plan does to one finding.
public enum ProtectChoice: String, Codable, Sendable, Equatable, Hashable {
    case quarantine
    case deletePermanently = "delete-permanently"
    case keep
    /// A choice this version does not know. A plan that holds one is refused.
    case unknown

    public init(from decoder: Decoder) throws {
        let s = try decoder.singleValueContainer().decode(String.self)
        self = ProtectChoice(rawValue: s) ?? .unknown
    }
}

/// One thing a Protection scan raised.
public struct ProtectFinding: Codable, Sendable, Equatable, Identifiable {
    public var id: String
    public var path: String
    public var size: Int64
    public var sha256: String?
    public var group: ProtectGroup
    public var family: String?
    public var severity: String?
    public var source: String?
    public var ruleID: String?
    public var key: String?
    public var description: String?
    public var startedBy: String?
    public var running: Bool
    public var pids: [Int]
    public var user: String?
    public var parent: String?
    public var signature: String?
    public var reasons: [String]
    public var noFile: Bool

    enum CodingKeys: String, CodingKey {
        case id, path, size, sha256, group, family, severity, source, ruleID = "rule_id", key, description
        case startedBy = "started_by", running, pids, user, parent, signature, reasons, noFile = "no_file"
    }

    public init(id: String, path: String = "", size: Int64 = 0, sha256: String? = nil, group: ProtectGroup = .malware,
                family: String? = nil, severity: String? = nil, source: String? = nil, ruleID: String? = nil,
                key: String? = nil, description: String? = nil, startedBy: String? = nil, running: Bool = false,
                pids: [Int] = [], user: String? = nil, parent: String? = nil, signature: String? = nil,
                reasons: [String] = [], noFile: Bool = false) {
        self.id = id; self.path = path; self.size = size; self.sha256 = sha256; self.group = group
        self.family = family; self.severity = severity; self.source = source; self.ruleID = ruleID
        self.key = key; self.description = description; self.startedBy = startedBy; self.running = running
        self.pids = pids; self.user = user; self.parent = parent; self.signature = signature
        self.reasons = reasons; self.noFile = noFile
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, "")
        path = try c.value(.path, "")
        size = try c.value(.size, 0)
        sha256 = try c.decodeIfPresent(String.self, forKey: .sha256)
        group = try c.value(.group, .unknown)
        family = try c.decodeIfPresent(String.self, forKey: .family)
        severity = try c.decodeIfPresent(String.self, forKey: .severity)
        source = try c.decodeIfPresent(String.self, forKey: .source)
        ruleID = try c.decodeIfPresent(String.self, forKey: .ruleID)
        key = try c.decodeIfPresent(String.self, forKey: .key)
        description = try c.decodeIfPresent(String.self, forKey: .description)
        startedBy = try c.decodeIfPresent(String.self, forKey: .startedBy)
        running = try c.value(.running, false)
        pids = try c.value(.pids, [])
        user = try c.decodeIfPresent(String.self, forKey: .user)
        parent = try c.decodeIfPresent(String.self, forKey: .parent)
        signature = try c.decodeIfPresent(String.self, forKey: .signature)
        reasons = try c.value(.reasons, [])
        noFile = try c.value(.noFile, false)
    }
}

/// How much a Protection scan looked at. Other keys the engine sends are not read.
public struct ProtectCounts: Codable, Sendable, Equatable {
    public var files: Int
    public var read: Int
    public var bytes: Int64
    public var processes: Int
    public var launchItems: Int
    public var extensions: Int
    public var loginItems: Int

    enum CodingKeys: String, CodingKey {
        case files, read, bytes, processes, launchItems = "launch_items", extensions, loginItems = "login_items"
    }

    public init(files: Int = 0, read: Int = 0, bytes: Int64 = 0, processes: Int = 0, launchItems: Int = 0,
                extensions: Int = 0, loginItems: Int = 0) {
        self.files = files; self.read = read; self.bytes = bytes; self.processes = processes
        self.launchItems = launchItems; self.extensions = extensions; self.loginItems = loginItems
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        files = try c.value(.files, 0); read = try c.value(.read, 0); bytes = try c.value(.bytes, 0)
        processes = try c.value(.processes, 0); launchItems = try c.value(.launchItems, 0)
        extensions = try c.value(.extensions, 0); loginItems = try c.value(.loginItems, 0)
    }
}

/// Where a Protection scan is (not terminal).
public struct ProtectProgressEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var place: String
    public var files: Int
    public var read: Int
    public var bytes: Int64
    public var findings: Int

    enum CodingKeys: String, CodingKey { case requestID = "request_id", place, files, read, bytes, findings }

    public init(requestID: String = "", place: String = "", files: Int = 0, read: Int = 0, bytes: Int64 = 0,
                findings: Int = 0) {
        self.requestID = requestID; self.place = place; self.files = files; self.read = read
        self.bytes = bytes; self.findings = findings
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); place = try c.value(.place, "")
        files = try c.value(.files, 0); read = try c.value(.read, 0); bytes = try c.value(.bytes, 0)
        findings = try c.value(.findings, 0)
    }
}

/// The answer to a protect_scan.
public struct ProtectScanDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    /// The scan's name on the engine: a plan names it.
    public var scan: String
    /// "clean", "found" or "incomplete".
    public var verdict: String
    public var summary: String
    public var findings: [ProtectFinding]
    public var notes: [String]
    public var notRead: [String]
    public var incomplete: [String]
    public var counts: ProtectCounts
    public var ignored: Int
    public var preenRules: Int
    public var xprotectRules: Int

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", scan, verdict, summary, findings, notes, notRead = "not_read", incomplete, counts
        case ignored, preenRules = "preen_rules", xprotectRules = "xprotect_rules"
    }

    public init(requestID: String = "", scan: String = "", verdict: String = "clean", summary: String = "",
                findings: [ProtectFinding] = [], notes: [String] = [], notRead: [String] = [],
                incomplete: [String] = [], counts: ProtectCounts = ProtectCounts(), ignored: Int = 0,
                preenRules: Int = 0, xprotectRules: Int = 0) {
        self.requestID = requestID; self.scan = scan; self.verdict = verdict; self.summary = summary
        self.findings = findings; self.notes = notes; self.notRead = notRead; self.incomplete = incomplete
        self.counts = counts; self.ignored = ignored; self.preenRules = preenRules; self.xprotectRules = xprotectRules
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); scan = try c.value(.scan, "")
        verdict = try c.value(.verdict, ""); summary = try c.value(.summary, "")
        findings = try c.value(.findings, []); notes = try c.value(.notes, [])
        notRead = try c.value(.notRead, []); incomplete = try c.value(.incomplete, [])
        counts = try c.value(.counts, ProtectCounts()); ignored = try c.value(.ignored, 0)
        preenRules = try c.value(.preenRules, 0); xprotectRules = try c.value(.xprotectRules, 0)
    }
}

/// One finding of a Protection plan.
public struct ProtectPlanItem: Codable, Sendable, Equatable {
    public var findingID: String
    public var path: String
    public var group: ProtectGroup
    public var family: String?
    public var choice: ProtectChoice
    /// The choices the engine offers for this finding. A choice this app does not know is left out.
    public var offers: [ProtectChoice]
    /// The reason code when the finding cannot be acted on.
    public var refused: String?
    public var line: String?
    public var target: String?
    public var size: Int64
    public var note: String?

    enum CodingKeys: String, CodingKey {
        case findingID = "finding_id", path, group, family, choice, offers, refused, line, target, size, note
    }

    public init(findingID: String, path: String = "", group: ProtectGroup = .malware, family: String? = nil,
                choice: ProtectChoice = .quarantine, offers: [ProtectChoice] = [], refused: String? = nil,
                line: String? = nil, target: String? = nil, size: Int64 = 0, note: String? = nil) {
        self.findingID = findingID; self.path = path; self.group = group; self.family = family
        self.choice = choice; self.offers = offers; self.refused = refused; self.line = line
        self.target = target; self.size = size; self.note = note
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        findingID = try c.value(.findingID, ""); path = try c.value(.path, "")
        group = try c.value(.group, .unknown); family = try c.decodeIfPresent(String.self, forKey: .family)
        choice = try c.value(.choice, ProtectChoice.unknown)
        offers = try c.value(.offers, [String]()).compactMap(ProtectChoice.init(rawValue:))
        refused = try c.decodeIfPresent(String.self, forKey: .refused)
        line = try c.decodeIfPresent(String.self, forKey: .line)
        target = try c.decodeIfPresent(String.self, forKey: .target)
        size = try c.value(.size, 0)
        note = try c.decodeIfPresent(String.self, forKey: .note)
    }
}

/// The answer to a protect_plan.
public struct ProtectPlanDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var expiresIn: Int
    public var deletePermanently: Bool
    /// The engine's count of the findings the plan deletes for good. A real run of such a plan states it again.
    public var deleteCount: Int
    public var deleteSize: Int64
    public var items: [ProtectPlanItem]

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", plan, expiresIn = "expires_in", deletePermanently = "delete_permanently"
        case deleteCount = "delete_count", deleteSize = "delete_size", items
    }

    public init(requestID: String = "", plan: String = "", expiresIn: Int = 0, deletePermanently: Bool = false,
                deleteCount: Int = 0, deleteSize: Int64 = 0, items: [ProtectPlanItem] = []) {
        self.requestID = requestID; self.plan = plan; self.expiresIn = expiresIn
        self.deletePermanently = deletePermanently; self.deleteCount = deleteCount; self.deleteSize = deleteSize
        self.items = items
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); plan = try c.value(.plan, "")
        expiresIn = try c.value(.expiresIn, 0); deletePermanently = try c.value(.deletePermanently, false)
        deleteCount = try c.value(.deleteCount, 0); deleteSize = try c.value(.deleteSize, 0)
        items = try c.value(.items, [])
    }
}

/// How one finding of a Protection run ended (not terminal).
public struct ProtectResultEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var findingID: String
    public var path: String
    public var choice: ProtectChoice
    /// "done", "refused", "failed" or "dry-run".
    public var state: String
    public var reason: String?
    public var line: String
    public var steps: [String]
    public var quarantineID: String?
    public var bytes: Int64?

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", findingID = "finding_id", path, choice, state, reason, line, steps
        case quarantineID = "quarantine_id", bytes
    }

    public init(requestID: String = "", findingID: String, path: String = "", choice: ProtectChoice = .quarantine,
                state: String = "done", reason: String? = nil, line: String = "", steps: [String] = [],
                quarantineID: String? = nil, bytes: Int64? = nil) {
        self.requestID = requestID; self.findingID = findingID; self.path = path; self.choice = choice
        self.state = state; self.reason = reason; self.line = line; self.steps = steps
        self.quarantineID = quarantineID; self.bytes = bytes
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); findingID = try c.value(.findingID, "")
        path = try c.value(.path, ""); choice = try c.value(.choice, ProtectChoice.unknown)
        state = try c.value(.state, ""); reason = try c.decodeIfPresent(String.self, forKey: .reason)
        line = try c.value(.line, ""); steps = try c.value(.steps, [])
        quarantineID = try c.decodeIfPresent(String.self, forKey: .quarantineID)
        bytes = try c.decodeIfPresent(Int64.self, forKey: .bytes)
    }
}

/// The end of a Protection run.
public struct ProtectExecuteDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var dryRun: Bool
    public var done: Int
    public var refused: Int
    public var failed: Int
    public var bytes: Int64

    enum CodingKeys: String, CodingKey { case requestID = "request_id", dryRun = "dry_run", done, refused, failed, bytes }

    public init(requestID: String = "", dryRun: Bool = false, done: Int = 0, refused: Int = 0, failed: Int = 0,
                bytes: Int64 = 0) {
        self.requestID = requestID; self.dryRun = dryRun; self.done = done; self.refused = refused
        self.failed = failed; self.bytes = bytes
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); dryRun = try c.value(.dryRun, false)
        done = try c.value(.done, 0); refused = try c.value(.refused, 0); failed = try c.value(.failed, 0)
        bytes = try c.value(.bytes, 0)
    }
}

/// One entry of the keep list: a file by hash and path, or a finding with no file by its key.
public struct ProtectKeepEntry: Codable, Sendable, Equatable, Hashable {
    public var sha256: String
    public var path: String
    public var key: String

    public init(sha256: String = "", path: String = "", key: String = "") {
        self.sha256 = sha256; self.path = path; self.key = key
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sha256 = try c.value(.sha256, ""); path = try c.value(.path, ""); key = try c.value(.key, "")
    }
}

/// The answer to a protect_ignore.
public struct ProtectIgnoreDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    /// Set only for a remove: whether the entry was on the list.
    public var removed: Bool?
    public var entries: [ProtectKeepEntry]

    enum CodingKeys: String, CodingKey { case requestID = "request_id", removed, entries }

    public init(requestID: String = "", removed: Bool? = nil, entries: [ProtectKeepEntry] = []) {
        self.requestID = requestID; self.removed = removed; self.entries = entries
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        removed = try c.decodeIfPresent(Bool.self, forKey: .removed)
        entries = try c.value(.entries, [])
    }
}

// MARK: Removal with the helper

/// The capability an engine lists when it takes `protect_root_plan` and `protect_root_execute`.
public let protectRootCapability = "protect-root"

extension KeyedDecodingContainer {
    /// A text field that an engine may also send as a flag: true becomes `whenTrue`, false and empty become nil.
    fileprivate func looseText(_ key: Key, whenTrue: String) throws -> String? {
        guard contains(key), try !decodeNil(forKey: key) else { return nil }
        if let s = try? decode(String.self, forKey: key) { return s.isEmpty ? nil : s }
        if let b = try? decode(Bool.self, forKey: key) { return b ? whenTrue : nil }
        return nil
    }

    /// A flag that an engine may also send as text: any non-empty text is true.
    fileprivate func looseFlag(_ key: Key) throws -> Bool {
        guard contains(key), try !decodeNil(forKey: key) else { return false }
        if let b = try? decode(Bool.self, forKey: key) { return b }
        if let s = try? decode(String.self, forKey: key) { return !s.isEmpty }
        return false
    }
}

/// One finding of a root plan: what the helper would move to the Trash, and what it stops and switches off first.
public struct ProtectRootPlanItem: Codable, Sendable, Equatable {
    public var findingID: String
    public var path: String
    public var target: String
    public var size: Int64
    public var bundle: Bool
    /// The programs the helper stops before the move.
    public var stops: [String]
    /// The background item the helper switches off, if any.
    public var turnOff: String?
    /// The reason code when the helper will not act on it. Kept as text: a code this app does not know still counts.
    public var refused: String?
    public var line: String

    enum CodingKeys: String, CodingKey {
        case findingID = "finding_id", path, target, size, bundle, stops, turnOff = "turn_off", refused, line
    }

    public init(findingID: String, path: String = "", target: String = "", size: Int64 = 0, bundle: Bool = false,
                stops: [String] = [], turnOff: String? = nil, refused: String? = nil, line: String = "") {
        self.findingID = findingID; self.path = path; self.target = target; self.size = size; self.bundle = bundle
        self.stops = stops; self.turnOff = turnOff; self.refused = refused; self.line = line
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        findingID = try c.value(.findingID, ""); path = try c.value(.path, ""); target = try c.value(.target, "")
        size = (try? c.value(.size, Int64(0))) ?? 0
        bundle = try c.looseFlag(.bundle)
        stops = (try? c.value(.stops, [String]())) ?? []
        turnOff = try c.looseText(.turnOff, whenTrue: "yes")
        refused = try c.looseText(.refused, whenTrue: "refused")
        line = (try? c.value(.line, "")) ?? ""
    }
}

/// The answer to a protect_root_plan. `plan` is empty when nothing can run.
public struct ProtectRootPlanDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var plan: String
    public var expiresIn: Int
    public var items: [ProtectRootPlanItem]

    enum CodingKeys: String, CodingKey { case requestID = "request_id", plan, expiresIn = "expires_in", items }

    public init(requestID: String = "", plan: String = "", expiresIn: Int = 0, items: [ProtectRootPlanItem] = []) {
        self.requestID = requestID; self.plan = plan; self.expiresIn = expiresIn; self.items = items
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); plan = try c.value(.plan, "")
        expiresIn = try c.value(.expiresIn, 0); items = try c.value(.items, [])
    }

    /// The items the helper will act on.
    public var runs: [ProtectRootPlanItem] { items.filter { $0.refused == nil } }
    /// The items the helper will not act on.
    public var refusedItems: [ProtectRootPlanItem] { items.filter { $0.refused != nil } }
}

/// How one finding of a root run ended (not terminal).
public struct ProtectRootResultEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var findingID: String
    public var path: String
    /// "done", "refused", "failed" or "dry-run". Kept as text: a state this app does not know still decodes.
    public var state: String
    public var reason: String?
    public var line: String
    public var steps: [String]
    public var record: String?

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", findingID = "finding_id", path, state, reason, line, steps, record
    }

    public init(requestID: String = "", findingID: String, path: String = "", state: String = "done",
                reason: String? = nil, line: String = "", steps: [String] = [], record: String? = nil) {
        self.requestID = requestID; self.findingID = findingID; self.path = path; self.state = state
        self.reason = reason; self.line = line; self.steps = steps; self.record = record
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); findingID = try c.value(.findingID, "")
        path = try c.value(.path, ""); state = try c.value(.state, "")
        reason = try c.decodeIfPresent(String.self, forKey: .reason)
        line = try c.value(.line, ""); steps = (try? c.value(.steps, [String]())) ?? []
        record = try? c.decodeIfPresent(String.self, forKey: .record)
    }
}

/// The end of a root run.
public struct ProtectRootExecuteDoneEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var dryRun: Bool
    public var done: Int
    public var refused: Int
    public var failed: Int

    enum CodingKeys: String, CodingKey { case requestID = "request_id", dryRun = "dry_run", done, refused, failed }

    public init(requestID: String = "", dryRun: Bool = false, done: Int = 0, refused: Int = 0, failed: Int = 0) {
        self.requestID = requestID; self.dryRun = dryRun; self.done = done; self.refused = refused; self.failed = failed
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); dryRun = try c.value(.dryRun, false)
        done = try c.value(.done, 0); refused = try c.value(.refused, 0); failed = try c.value(.failed, 0)
    }
}

// MARK: Quarantine

/// One item in a quarantine (core/serve/protectquar.go). Absent keys decode to empty values.
public struct ProtectQuarantineEntry: Decodable, Equatable, Sendable, Identifiable {
    public var id: String
    public var time: String
    public var family: String
    public var group: String
    public var path: String
    public var size: Int64
    public var damaged: String
    public var note: String
    /// Set by the model from the list the entry came from, not from the engine's reply.
    public var root: Bool
    /// Set when the entry is a file of an agent's session, not a finding of a scan.
    public var origin: AgentQuarantineOrigin?

    enum CodingKeys: String, CodingKey { case id, time, family, group, path, size, damaged, note, root, origin }

    public init(id: String, time: String = "", family: String = "", group: String = "", path: String = "",
                size: Int64 = 0, damaged: String = "", note: String = "", root: Bool = false,
                origin: AgentQuarantineOrigin? = nil) {
        self.id = id; self.time = time; self.family = family; self.group = group; self.path = path
        self.size = size; self.damaged = damaged; self.note = note; self.root = root
        self.origin = origin
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); time = try c.value(.time, ""); family = try c.value(.family, "")
        group = try c.value(.group, ""); path = try c.value(.path, ""); size = try c.value(.size, 0)
        damaged = try c.value(.damaged, ""); note = try c.value(.note, ""); root = try c.value(.root, false)
        // An origin of a kind this app does not know, or one it cannot read, leaves the entry a plain one.
        origin = (try? c.decodeIfPresent(AgentQuarantineOrigin.self, forKey: .origin)).flatMap { $0 }
        if origin?.kind != "agent" { origin = nil }
    }
}

/// The answer to protect_quarantine and protect_root_quarantine.
public struct ProtectQuarantineEvent: Decodable, Equatable, Sendable {
    public var requestID: String
    public var entries: [ProtectQuarantineEntry]
    /// How many entries the helper left out of a long list.
    public var more: Int

    enum CodingKeys: String, CodingKey { case requestID = "request_id", entries, more }

    public init(requestID: String = "", entries: [ProtectQuarantineEntry] = [], more: Int = 0) {
        self.requestID = requestID; self.entries = entries; self.more = more
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); entries = try c.value(.entries, []); more = try c.value(.more, 0)
    }
}

/// The answer to protect_restore and protect_root_restore.
public struct ProtectRestoreDoneEvent: Decodable, Equatable, Sendable {
    public var requestID: String
    public var record: String
    public var dryRun: Bool
    public var done: Bool
    public var reason: String?
    public var line: String
    public var restored: [String]
    public var left: [String]

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", record, dryRun = "dry_run", done, reason, line, restored, left
    }

    public init(requestID: String = "", record: String = "", dryRun: Bool = false, done: Bool = false,
                reason: String? = nil, line: String = "", restored: [String] = [], left: [String] = []) {
        self.requestID = requestID; self.record = record; self.dryRun = dryRun; self.done = done
        self.reason = reason; self.line = line; self.restored = restored; self.left = left
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); record = try c.value(.record, "")
        dryRun = try c.value(.dryRun, false); done = try c.value(.done, false)
        reason = try c.decodeIfPresent(String.self, forKey: .reason); line = try c.value(.line, "")
        restored = try c.value(.restored, []); left = try c.value(.left, [])
    }
}
