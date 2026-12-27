import Foundation

// Wire models of the check of agent files (core/serve/agents.go). Decoding is strict: a missing field, a value
// this app does not know or a count or text over its limit fails the whole line, so half a result is never shown.
// Every text that reaches the screen has its hidden characters written as codes here, once. `path`, `sha256` and
// `key` stay as sent: they name what a request acts on and are never shown.

/// The capability an engine lists when it takes the agent check requests.
public let agentsCapability = "agents"
/// Listed by an engine that also tells what each agent may do, when a scan asks for it.
public let agentsAccessCapability = "agents-access"
/// The engine's error when its rules are missing: nothing was checked.
public let agentsRulesMissingCode = "agents_rules_missing"

/// The most this app takes of each thing. The engine stays far below every one.
public enum AgentsLimits {
    public static let files = 20_000
    public static let jobs = 5_000
    public static let findings = 100
    public static let entries = 20_000
    public static let notes = 20
    /// Agents with an entry of what they may do, and the entries of one list in it.
    public static let agents = 50
    public static let access = 1_000
    /// Bytes of a name, a kind, an id or a hash.
    public static let name = 1_024
    /// Bytes of a path, a line or a sentence.
    public static let text = 32_768
    public static let projects = 50
    /// Folders, files and patterns to watch.
    public static let watched = 256
    public static let patterns = 2_000
    /// Bytes of the text of one file, after decoding.
    public static let fileText = 2 << 20
}

private func bad(_ what: String) -> DecodingError {
    .dataCorrupted(.init(codingPath: [], debugDescription: "agent check: \(what)"))
}

extension KeyedDecodingContainer {
    fileprivate func raw(_ key: Key, _ limit: Int = AgentsLimits.text) throws -> String {
        let s = try decode(String.self, forKey: key)
        guard s.utf8.count <= limit else { throw bad("\(key.stringValue) is too long") }
        return s
    }

    fileprivate func optionalRaw(_ key: Key, _ limit: Int = AgentsLimits.text) throws -> String {
        contains(key) ? try raw(key, limit) : ""
    }

    fileprivate func shown(_ key: Key, _ limit: Int = AgentsLimits.text) throws -> String {
        AgentsText.visible(try raw(key, limit))
    }

    fileprivate func optionalShown(_ key: Key, _ limit: Int = AgentsLimits.text) throws -> String {
        AgentsText.visible(try optionalRaw(key, limit))
    }

    fileprivate func count(_ key: Key) throws -> Int {
        let n = try decode(Int.self, forKey: key)
        guard n >= 0 else { throw bad("\(key.stringValue) is below zero") }
        return n
    }

    fileprivate func flag(_ key: Key) throws -> Bool {
        contains(key) ? try decode(Bool.self, forKey: key) : false
    }

    fileprivate func texts(_ key: Key, _ limit: Int) throws -> [String] {
        let a: [String] = try list(key, limit)
        guard a.allSatisfy({ $0.utf8.count <= AgentsLimits.text }) else { throw bad("\(key.stringValue) is too long") }
        return a
    }

    fileprivate func list<T: Decodable>(_ key: Key, _ limit: Int) throws -> [T] {
        var a = try nestedUnkeyedContainer(forKey: key)
        var out: [T] = []
        while !a.isAtEnd {
            guard out.count < limit else { throw bad("\(key.stringValue) has too many entries") }
            out.append(try a.decode(T.self))
        }
        return out
    }

    /// A time as Go writes it. The zero time, sent for a file that was not read, is no time.
    fileprivate func time(_ key: Key) throws -> Date? {
        let s = try raw(key, AgentsLimits.name)
        let whole = s.replacingOccurrences(of: #"\.[0-9]+"#, with: "", options: .regularExpression)
        guard let d = ISO8601DateFormatter().date(from: whole) else { throw bad("\(key.stringValue) is not a time") }
        return s.hasPrefix("0001-") ? nil : d
    }
}

public enum AgentsSeverity: String, Decodable, Sendable, Equatable, Comparable, CaseIterable {
    case high, medium, low

    private var rank: Int { self == .high ? 0 : self == .medium ? 1 : 2 }
    /// The higher severity sorts first.
    public static func < (a: Self, b: Self) -> Bool { a.rank < b.rank }
}

public struct AgentsFinding: Decodable, Sendable, Equatable {
    public var ruleID: String
    public var severity: AgentsSeverity
    public var reason: String
    public var line: Int
    public var excerpt: String
    public var jsonPath: String
    /// Set on a finding of a job that its file already holds.
    public var inFile: Bool

    enum CodingKeys: String, CodingKey {
        case ruleID = "rule_id", severity, reason, line, excerpt, jsonPath = "json_path", inFile = "in_file"
    }

    public init(ruleID: String = "r", severity: AgentsSeverity = .high, reason: String = "", line: Int = 1,
                excerpt: String = "", jsonPath: String = "", inFile: Bool = false) {
        self.ruleID = ruleID; self.severity = severity; self.reason = reason; self.line = line
        self.excerpt = excerpt; self.jsonPath = jsonPath; self.inFile = inFile
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ruleID = try c.raw(.ruleID, AgentsLimits.name); severity = try c.decode(AgentsSeverity.self, forKey: .severity)
        reason = try c.shown(.reason); line = try c.count(.line); excerpt = try c.shown(.excerpt)
        jsonPath = try c.optionalShown(.jsonPath); inFile = try c.flag(.inFile)
    }
}

/// One agent file (`agents_file`).
public struct AgentsFile: Decodable, Sendable, Equatable, Identifiable {
    public var requestID: String
    public var agent: String
    /// memory, instructions, settings, mcp, hook, prompt or task.
    public var kind: String
    public var path: String
    public var displayPath: String
    public var size: Int64
    public var modified: Date?
    public var sha256: String
    public var kept: Bool
    public var tooLarge: Bool
    public var unreadable: Bool
    public var errorKind: String
    public var incomplete: Bool
    public var findings: [AgentsFinding]
    public var moreFindings: Int
    public var high: Int
    public var medium: Int
    public var low: Int
    /// The file behind a link, and the file whose `@` line loads this one. Both are only shown.
    public var displayRealPath: String
    public var importedBy: String
    /// Set by the model after Raise Again. The engine sends a kept file without its findings, so nothing is known
    /// of it until the next scan.
    public var raised = false

    public var id: String { path.isEmpty ? displayPath : path }
    public var behindLink: Bool { !displayRealPath.isEmpty || !importedBy.isEmpty }
    public var hasFinding: Bool { !findings.isEmpty || high + medium + low > 0 }
    public var fullyChecked: Bool { !tooLarge && !unreadable && !incomplete }
    public var highestSeverity: AgentsSeverity? {
        high > 0 ? .high : medium > 0 ? .medium : low > 0 ? .low : findings.map(\.severity).min()
    }

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", agent, kind, path, displayPath = "display_path", size, modified, sha256, kept
        case tooLarge = "too_large", unreadable, errorKind = "error_kind", incomplete, findings
        case moreFindings = "more_findings", high, medium, low
        case displayRealPath = "display_real_path", importedBy = "imported_by"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name)
        agent = try c.shown(.agent, AgentsLimits.name); kind = try c.raw(.kind, AgentsLimits.name)
        path = try c.optionalRaw(.path); displayPath = try c.shown(.displayPath)
        size = Int64(try c.count(.size)); modified = try c.time(.modified)
        sha256 = try c.optionalRaw(.sha256, AgentsLimits.name); kept = try c.decode(Bool.self, forKey: .kept)
        tooLarge = try c.flag(.tooLarge); unreadable = try c.flag(.unreadable); incomplete = try c.flag(.incomplete)
        errorKind = try c.optionalRaw(.errorKind, AgentsLimits.name)
        findings = try c.list(.findings, AgentsLimits.findings)
        moreFindings = c.contains(.moreFindings) ? try c.count(.moreFindings) : 0
        high = try c.count(.high); medium = try c.count(.medium); low = try c.count(.low)
        displayRealPath = try c.optionalShown(.displayRealPath); importedBy = try c.optionalShown(.importedBy)
    }
}

public enum AgentsJobKind: String, Decodable, Sendable, Equatable {
    case hook, task, launchd, cron
}

/// One job that runs by itself (`agents_job`).
public struct AgentsJob: Decodable, Sendable, Equatable, Identifiable {
    public var requestID: String
    public var kind: AgentsJobKind
    public var agent: String
    public var path: String
    public var displayPath: String
    public var sha256: String
    /// Names a cron line, which has no path.
    public var key: String
    public var when: String
    public var command: String
    public var startsAgent: Bool
    public var startsScript: Bool
    public var kept: Bool
    public var unreadable: Bool
    public var errorKind: String
    public var findings: [AgentsFinding]
    /// As for a file: raised again, not yet scanned.
    public var raised = false

    public var id: String { [kind.rawValue, path, key, when, command].joined(separator: "\u{1f}") }
    public var highestSeverity: AgentsSeverity? { findings.map(\.severity).min() }

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", kind, agent, path, displayPath = "display_path", sha256, key, when, command
        case startsAgent = "starts_agent", startsScript = "starts_script", kept, unreadable
        case errorKind = "error_kind", findings
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name); kind = try c.decode(AgentsJobKind.self, forKey: .kind)
        agent = try c.optionalShown(.agent, AgentsLimits.name)
        path = try c.optionalRaw(.path); displayPath = try c.optionalShown(.displayPath)
        sha256 = try c.optionalRaw(.sha256, AgentsLimits.name); key = try c.optionalRaw(.key, AgentsLimits.name)
        when = try c.optionalShown(.when); command = try c.optionalShown(.command)
        startsAgent = try c.decode(Bool.self, forKey: .startsAgent)
        startsScript = try c.decode(Bool.self, forKey: .startsScript)
        kept = try c.decode(Bool.self, forKey: .kept); unreadable = try c.flag(.unreadable)
        errorKind = try c.optionalRaw(.errorKind, AgentsLimits.name)
        findings = try c.list(.findings, AgentsLimits.findings)
    }
}

public struct AgentsNotCheckedCounts: Decodable, Sendable, Equatable {
    public var tooLarge: Int
    public var unreadable: Int
    public var incomplete: Int

    enum CodingKeys: String, CodingKey { case tooLarge = "too_large", unreadable, incomplete }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tooLarge = try c.count(.tooLarge); unreadable = try c.count(.unreadable); incomplete = try c.count(.incomplete)
    }
}

/// What the engine says to watch so that a changed agent file is checked soon (core/agentcheck/watch.go). The
/// paths are resolved. They are only compared and watched, never shown.
public struct AgentsWatch: Sendable, Equatable {
    public var folders: [String]
    public var files: [String]
    public var cut: Bool
    public var home: [String]
    public var projects: [String]
    public var inside: [String]
    public var skip: [String]

    public init(folders: [String], files: [String] = [], cut: Bool = false, home: [String] = [],
                projects: [String] = [], inside: [String] = [], skip: [String] = []) {
        self.folders = folders; self.files = files; self.cut = cut; self.home = home
        self.projects = projects; self.inside = inside; self.skip = skip
    }
}

private struct WatchMatch: Decodable {
    var home, projects, inside, skip: [String]

    enum CodingKeys: String, CodingKey { case home, projects, inside, skip }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        home = try c.texts(.home, AgentsLimits.patterns)
        projects = try c.texts(.projects, AgentsLimits.projects)
        inside = try c.texts(.inside, AgentsLimits.patterns)
        skip = try c.texts(.skip, AgentsLimits.patterns)
    }
}

/// The summary that ends a scan (`agents_scan_done`).
public struct AgentsScanDone: Decodable, Sendable, Equatable {
    public var requestID: String
    public var files: Int
    public var kept: Int
    public var high: Int
    public var medium: Int
    public var low: Int
    public var notChecked: AgentsNotCheckedCounts
    public var truncated: Bool
    public var cancelled: Bool
    public var rulesVersion: Int64
    public var notes: [String]
    public var jobs: Int
    public var jobsNotChecked: Int
    /// Nil from an engine that names nothing to watch.
    public var watch: AgentsWatch?

    /// Every file and job was checked and nothing was cut.
    public var complete: Bool {
        notChecked.tooLarge == 0 && notChecked.unreadable == 0 && notChecked.incomplete == 0
            && jobsNotChecked == 0 && !truncated && !cancelled
    }
    public var nothingFound: Bool { high == 0 && medium == 0 && low == 0 }

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", files, kept, high, medium, low, notChecked = "not_checked", truncated, cancelled
        case rulesVersion = "rules_version", notes, jobs, jobsNotChecked = "jobs_not_checked"
        case watch, watchFiles = "watch_files", watchCut = "watch_cut", watchMatch = "watch_match"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name)
        files = try c.count(.files); kept = try c.count(.kept)
        high = try c.count(.high); medium = try c.count(.medium); low = try c.count(.low)
        notChecked = try c.decode(AgentsNotCheckedCounts.self, forKey: .notChecked)
        truncated = try c.decode(Bool.self, forKey: .truncated); cancelled = try c.decode(Bool.self, forKey: .cancelled)
        rulesVersion = try c.decode(Int64.self, forKey: .rulesVersion)
        let n: [String] = c.contains(.notes) ? try c.list(.notes, AgentsLimits.notes) : []
        guard n.allSatisfy({ $0.utf8.count <= AgentsLimits.text }) else { throw bad("a note is too long") }
        notes = n.map { AgentsText.visible($0) }
        jobs = try c.count(.jobs); jobsNotChecked = try c.count(.jobsNotChecked)
        if c.contains(.watch) {
            let m = try c.decode(WatchMatch.self, forKey: .watchMatch)
            let folders = try c.texts(.watch, AgentsLimits.watched)
            let files = try c.texts(.watchFiles, AgentsLimits.watched)
            guard (folders + files).allSatisfy({ $0.hasPrefix("/") }) else { throw bad("a watched path is not full") }
            watch = AgentsWatch(folders: folders, files: files, cut: try c.decode(Bool.self, forKey: .watchCut),
                                home: m.home, projects: m.projects, inside: m.inside, skip: m.skip)
        }
    }
}

/// The answer to `agents_plan` that can be run.
public struct AgentsPlanReady: Decodable, Sendable, Equatable {
    public var requestID: String
    public var planID: String
    public var displayPath: String
    public var agent: String
    public var size: Int64
    public var modified: Date?

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", planID = "plan_id", displayPath = "display_path", agent, size, modified
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name); planID = try c.raw(.planID, AgentsLimits.name)
        guard !planID.isEmpty else { throw bad("a plan without an id") }
        displayPath = try c.shown(.displayPath); agent = try c.shown(.agent, AgentsLimits.name)
        size = Int64(try c.count(.size)); modified = try c.time(.modified)
    }
}

public struct AgentsPlanRefused: Decodable, Sendable, Equatable {
    public var requestID: String
    public var reason: String
    public var detail: String

    enum CodingKeys: String, CodingKey { case requestID = "request_id", reason, detail }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name); reason = try c.raw(.reason, AgentsLimits.name)
        detail = try c.shown(.detail)
    }
}

public enum AgentsRunState: String, Decodable, Sendable, Equatable {
    case trashed, wouldMove = "would_move", refused, failed
}

public struct AgentsExecuteDone: Decodable, Sendable, Equatable {
    public var requestID: String
    public var state: AgentsRunState
    public var reason: String
    public var detail: String

    enum CodingKeys: String, CodingKey { case requestID = "request_id", state, reason, detail }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name); state = try c.decode(AgentsRunState.self, forKey: .state)
        reason = try c.raw(.reason, AgentsLimits.name); detail = try c.shown(.detail)
    }
}

/// One entry of the keep list: a file or launchd job by path and hash, or a cron line by key.
public struct AgentsKeepEntry: Decodable, Sendable, Equatable, Hashable {
    public var path: String
    public var displayPath: String
    public var sha256: String
    public var key: String

    enum CodingKeys: String, CodingKey { case path, displayPath = "display_path", sha256, key }

    public init(path: String = "", displayPath: String = "", sha256: String = "", key: String = "") {
        self.path = path; self.displayPath = displayPath; self.sha256 = sha256; self.key = key
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        path = try c.optionalRaw(.path); displayPath = try c.optionalShown(.displayPath)
        sha256 = try c.optionalRaw(.sha256, AgentsLimits.name); key = try c.optionalRaw(.key, AgentsLimits.name)
        guard !key.isEmpty || (!path.isEmpty && !sha256.isEmpty) else { throw bad("an entry that names nothing") }
    }
}

public struct AgentsIgnoreDone: Decodable, Sendable, Equatable {
    public var requestID: String
    public var entries: [AgentsKeepEntry]

    enum CodingKeys: String, CodingKey { case requestID = "request_id", entries }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name)
        entries = try c.list(.entries, AgentsLimits.entries)
    }
}

public enum AgentsIgnoreAction: String, Sendable, Equatable {
    case add, list
    case raise = "remove"
}

/// The masked text of one checked file (`agents_text_ready`). It goes to the on-device model and is never shown,
/// so it stays as sent: its line numbers are those of the file.
public struct AgentsTextReady: Decodable, Sendable, Equatable {
    public var requestID: String
    public var displayPath: String
    public var text: String
    public var lines: Int

    enum CodingKeys: String, CodingKey { case requestID = "request_id", displayPath = "display_path", text, lines }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name); displayPath = try c.shown(.displayPath)
        text = try c.raw(.text, AgentsLimits.fileText); lines = try c.count(.lines)
        guard lines == Self.count(text) else { throw bad("the line count is not that of the text") }
    }

    /// The engine's rule: each line feed ends a line, and a text that does not end in one has one line more.
    static func count(_ text: String) -> Int {
        let u = text.utf8
        return u.reduce(0) { $1 == 10 ? $0 + 1 : $0 } + (u.isEmpty || u.last == 10 ? 0 : 1)
    }
}

public struct AgentsTextRefused: Decodable, Sendable, Equatable {
    public var requestID: String
    public var reason: String
    public var detail: String

    enum CodingKeys: String, CodingKey { case requestID = "request_id", reason, detail }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name); reason = try c.raw(.reason, AgentsLimits.name)
        detail = try c.shown(.detail)
    }
}

// MARK: What an agent may do

/// Where a file that says something stands: the person's own settings, a project or a plugin.
public enum AgentsScope: String, Decodable, Sendable, Equatable {
    case user, project, plugin
}

/// What an agent may do without asking. `sandbox` is whether it has none or can leave it.
public enum AgentsPermission: String, Decodable, Sendable, Equatable, CaseIterable {
    case commands, edits, network, sandbox
}

public enum AgentsAnswer: String, Decodable, Sendable, Equatable {
    case yes, no, unknown
}

/// The worst finding of the file an entry comes from.
private struct AccessFinding: Decodable {
    var level: AgentsSeverity

    enum CodingKeys: String, CodingKey { case id, level }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        _ = try c.raw(.id, AgentsLimits.name)
        level = try c.decode(AgentsSeverity.self, forKey: .level)
    }
}

/// One tool server. The engine sends no arguments, variables or addresses beyond the host.
public struct AgentsServer: Decodable, Sendable, Equatable {
    public var name: String
    public var program: String
    public var host: String
    public var file: String
    public var scope: AgentsScope
    public var off: Bool
    public var finding: AgentsSeverity?

    enum CodingKeys: String, CodingKey { case name, program, host, file, scope, off, finding }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.shown(.name); program = try c.optionalShown(.program); host = try c.optionalShown(.host)
        file = try c.shown(.file); scope = try c.decode(AgentsScope.self, forKey: .scope); off = try c.flag(.off)
        finding = c.contains(.finding) ? try c.decode(AccessFinding.self, forKey: .finding).level : nil
    }
}

/// The hooks of one file. `unknown`: a part of them could not be read.
public struct AgentsHooks: Decodable, Sendable, Equatable {
    public var file: String
    public var scope: AgentsScope
    public var count: Int
    public var events: [String]
    public var unknown: Bool
    public var finding: AgentsSeverity?

    enum CodingKeys: String, CodingKey { case file, scope, count, events, unknown, finding }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        file = try c.shown(.file); scope = try c.decode(AgentsScope.self, forKey: .scope); count = try c.count(.count)
        events = try c.texts(.events, AgentsLimits.access).map { AgentsText.visible($0) }
        unknown = try c.flag(.unknown)
        finding = c.contains(.finding) ? try c.decode(AccessFinding.self, forKey: .finding).level : nil
    }
}

/// What one file, or the agent's own default, says of one permission.
public struct AgentsFact: Decodable, Sendable, Equatable {
    public var permission: AgentsPermission
    public var answer: AgentsAnswer
    public var isDefault: Bool
    /// Empty for a default and for an answer nobody knows.
    public var file: String
    public var scope: AgentsScope?
    /// A profile of settings that counts only when the person chooses it.
    public var profile: String
    public var finding: AgentsSeverity?

    enum CodingKeys: String, CodingKey { case permission, answer, isDefault = "default", file, scope, profile, finding }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        permission = try c.decode(AgentsPermission.self, forKey: .permission)
        answer = try c.decode(AgentsAnswer.self, forKey: .answer); isDefault = try c.flag(.isDefault)
        file = try c.optionalShown(.file); profile = try c.optionalShown(.profile)
        scope = c.contains(.scope) ? try c.decode(AgentsScope.self, forKey: .scope) : nil
        finding = c.contains(.finding) ? try c.decode(AccessFinding.self, forKey: .finding).level : nil
        guard file.isEmpty == (scope == nil) else { throw bad("a permission with half a source") }
        guard !file.isEmpty || isDefault || answer == .unknown else { throw bad("a permission nobody states") }
    }
}

/// What one settings file lists.
public struct AgentsSettings: Decodable, Sendable, Equatable {
    public var file: String
    public var scope: AgentsScope
    public var allow: Int
    public var ask: Int
    public var deny: Int
    public var trusted: Int
    public var skipsWarning: Bool

    enum CodingKeys: String, CodingKey {
        case file, scope, allow, ask, deny, trusted = "trusted_projects", skipsWarning = "skips_warning"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        file = try c.shown(.file); scope = try c.decode(AgentsScope.self, forKey: .scope)
        allow = try c.count(.allow); ask = try c.count(.ask); deny = try c.count(.deny)
        trusted = try c.count(.trusted); skipsWarning = try c.flag(.skipsWarning)
    }
}

/// What one agent may do, as its files say it (`agents_access`). The name of an agent this app does not know is
/// shown as sent. Every permission has an answer, so that a missing one is a fault and never reads as "no".
public struct AgentsAccess: Decodable, Sendable, Equatable, Identifiable {
    public var requestID: String
    public var agent: String
    public var servers: [AgentsServer]
    public var hooks: [AgentsHooks]
    public var permissions: [AgentsFact]
    public var settings: [AgentsSettings]
    /// Files that were not read, or not in full.
    public var notRead: [String]
    public var cut: Bool

    public var id: String { agent }

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", agent, servers, hooks, permissions, settings, notRead = "not_read", cut
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.raw(.requestID, AgentsLimits.name); agent = try c.shown(.agent, AgentsLimits.name)
        servers = try c.list(.servers, AgentsLimits.access); hooks = try c.list(.hooks, AgentsLimits.access)
        permissions = try c.list(.permissions, AgentsLimits.access); settings = try c.list(.settings, AgentsLimits.access)
        var seen = Set<String>()
        notRead = try c.texts(.notRead, AgentsLimits.files).map { AgentsText.visible($0) }.filter { seen.insert($0).inserted }
        cut = try c.decode(Bool.self, forKey: .cut)
        guard !agent.isEmpty else { throw bad("an agent without a name") }
        guard AgentsPermission.allCases.allSatisfy({ p in permissions.contains { $0.permission == p } }) else {
            throw bad("a permission without an answer")
        }
    }
}

extension AgentsAccess {
    /// Preen reads no keys from the settings of this agent, whose file has another form (YAML).
    public var formUnread: Bool { agent == "aider" }
    /// Something may be missing here, so an empty list proves nothing.
    public var incomplete: Bool { cut || !notRead.isEmpty || formUnread }

    /// No file and no default says anything of what it may do without asking.
    public var nothingKnown: Bool { permissions.allSatisfy { $0.answer == .unknown && $0.file.isEmpty } }

    /// An agent that runs any command with no question and no sandbox around it, now. A profile counts only when
    /// it is chosen, and a sandbox of the same file or of the person's own settings holds the command.
    public func runsFreely(_ f: AgentsFact) -> Bool {
        guard f.permission == .commands, f.answer == .yes, f.profile.isEmpty else { return false }
        let sandbox = permissions.filter { $0.permission == .sandbox && $0.profile.isEmpty }
        let own = sandbox.filter { !f.file.isEmpty && $0.file == f.file }
        let used = own.isEmpty ? sandbox.filter { $0.file.isEmpty || $0.scope == .user } : own
        return used.contains { $0.answer == .yes }
    }

    /// Every file an entry comes from, in the order of the lists, each once.
    public var files: [String] {
        var seen = Set<String>()
        return (permissions.map(\.file) + settings.map(\.file) + servers.map(\.file) + hooks.map(\.file) + notRead)
            .filter { !$0.isEmpty && seen.insert($0).inserted }
    }

    func finding(of file: String) -> AgentsSeverity? {
        (permissions.filter { $0.file == file }.compactMap(\.finding) + servers.filter { $0.file == file }.compactMap(\.finding)
            + hooks.filter { $0.file == file }.compactMap(\.finding)).min()
    }
}
