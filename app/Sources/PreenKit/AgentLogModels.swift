import Foundation

/// The capability an engine lists when it answers the `agentlog_*` requests.
public let agentLogCapability = "agentlog"

// The wire types of the agent log. Kinds, results, agents and rules stay texts, so a newer engine's new word never
// fails the decoding. A missing field is its empty value.

/// Read only, which the formatter allows from any thread.
private nonisolated(unsafe) let agentLogTimes = ISO8601DateFormatter()

private extension KeyedDecodingContainer {
    func value<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }

    /// An RFC 3339 time, with or without a fraction. Nil when missing or unreadable.
    func time(_ key: Key) -> Date? {
        guard let s = try? decodeIfPresent(String.self, forKey: key), !s.isEmpty else { return nil }
        // One formatter for all: a session has thousands of times.
        if let d = agentLogTimes.date(from: s) { return d }
        // The engine writes up to nine digits of a second; the formatter does not read them, so they are added.
        guard let dot = s.firstIndex(of: ".") else { return nil }
        let after = s[s.index(after: dot)...]
        let digits = after.prefix { $0.isNumber }
        guard let d = agentLogTimes.date(from: String(s[..<dot]) + String(after.dropFirst(digits.count))) else { return nil }
        return d.addingTimeInterval(Double("0." + digits) ?? 0)
    }
}

/// How much the log keeps.
public enum AgentLogKeep: String, Sendable, Equatable { case everything, actions }

/// Why an action needs a look.
public struct AgentLogLook: Decodable, Equatable, Sendable {
    public var rule: String
    public var high: Bool
    public var why: String

    enum CodingKeys: String, CodingKey { case rule, high, why }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        rule = try c.value(.rule, ""); high = try c.value(.high, false); why = try c.value(.why, "")
    }
}

/// One action of an agent.
public struct AgentLogAction: Decodable, Equatable, Sendable, Identifiable {
    public var id, agent, session, parentSession, project, version, kind, tool, target, result: String
    public var start, end: Date?
    public var look: [AgentLogLook]

    enum CodingKeys: String, CodingKey {
        case id, agent, session, project, version, kind, tool, target, result, start, end, look
        case parentSession = "parent_session"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); agent = try c.value(.agent, ""); session = try c.value(.session, "")
        parentSession = try c.value(.parentSession, ""); project = try c.value(.project, "")
        version = try c.value(.version, ""); kind = try c.value(.kind, ""); tool = try c.value(.tool, "")
        target = try c.value(.target, ""); result = try c.value(.result, "")
        start = c.time(.start); end = c.time(.end); look = try c.value(.look, [])
    }

    /// The last moment of the action.
    public var last: Date? { end ?? start }
}

/// One stored piece of an action or of the words around it.
public struct AgentLogEntry: Decodable, Equatable, Sendable, Identifiable {
    public var id, agent, session, parentSession, kind, action, by, text, path, removed, added: String
    public var time: Date?
    public var length: Int64
    public var cut, masked: Bool

    enum CodingKeys: String, CodingKey {
        case id, agent, session, kind, action, by, text, path, removed, added, time, length, cut, masked
        case parentSession = "parent_session"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); agent = try c.value(.agent, ""); session = try c.value(.session, "")
        parentSession = try c.value(.parentSession, ""); kind = try c.value(.kind, "")
        action = try c.value(.action, ""); by = try c.value(.by, ""); text = try c.value(.text, "")
        path = try c.value(.path, ""); removed = try c.value(.removed, ""); added = try c.value(.added, "")
        time = c.time(.time); length = try c.value(.length, 0)
        cut = try c.value(.cut, false); masked = try c.value(.masked, false)
    }
}

public struct AgentLogAgent: Decodable, Equatable, Sendable {
    public var name: String
    public var last: Date?
    public var unreadable: Int
    public var error: String

    enum CodingKeys: String, CodingKey { case name, last, unreadable, error }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        name = try c.value(.name, ""); last = c.time(.last)
        unreadable = try c.value(.unreadable, 0); error = try c.value(.error, "")
    }
}

public struct AgentLogGap: Decodable, Equatable, Sendable {
    public var from, to: Date?

    enum CodingKeys: String, CodingKey { case from, to }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        from = c.time(.from); to = c.time(.to)
    }
}

/// `agentlog_state`: the setting and the state of the log.
public struct AgentLogState: Decodable, Equatable, Sendable {
    public var requestID: String
    public var on: Bool
    public var keep: String
    public var since, lastRun: Date?
    public var damaged, noRoom, full: Bool
    public var size, limit: Int64
    public var agents: [AgentLogAgent]
    public var gaps: [AgentLogGap]
    public var readable: [String]

    enum CodingKeys: String, CodingKey {
        case on, keep, since, damaged, size, limit, full, agents, gaps, readable
        case requestID = "request_id", noRoom = "no_room", lastRun = "last_run"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); on = try c.value(.on, false); keep = try c.value(.keep, "")
        since = c.time(.since); lastRun = c.time(.lastRun)
        damaged = try c.value(.damaged, false); noRoom = try c.value(.noRoom, false); full = try c.value(.full, false)
        size = try c.value(.size, 0); limit = try c.value(.limit, 0)
        agents = try c.value(.agents, []); gaps = try c.value(.gaps, []); readable = try c.value(.readable, [])
    }
}

/// `agentlog_list`. A long answer comes in parts; `more` is true on all but the last.
public struct AgentLogList: Decodable, Equatable, Sendable {
    public var requestID: String
    public var actions: [AgentLogAction]
    public var more, cut: Bool
    public var next: String
    public var unreadable: Int

    enum CodingKeys: String, CodingKey { case actions, more, cut, next, unreadable, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); actions = try c.value(.actions, []); more = try c.value(.more, false)
        cut = try c.value(.cut, false); next = try c.value(.next, ""); unreadable = try c.value(.unreadable, 0)
    }
}

/// `agentlog_entries`, in parts as `agentlog_list`.
public struct AgentLogEntries: Decodable, Equatable, Sendable {
    public var requestID: String
    public var entries: [AgentLogEntry]
    public var more: Bool
    public var next: String

    enum CodingKeys: String, CodingKey { case entries, more, next, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); entries = try c.value(.entries, [])
        more = try c.value(.more, false); next = try c.value(.next, "")
    }
}

public struct AgentLogSession: Decodable, Equatable, Sendable {
    public var agent, session, parentSession, project: String
    public var first, last: Date?
    public var kinds, results: [String: Int]
    public var tokens: AgentLogTokens
    public var models: [AgentLogModelTokens]
    /// Only in the list with runs.
    public var title, state: String
    public var helpers, failed, marked, high: Int
    public var shape: AgentLogShape

    enum CodingKeys: String, CodingKey {
        case agent, session, project, first, last, kinds, results, parentSession = "parent_session"
        case tokens, models, title, state, helpers, failed, marked, high, shape
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        agent = try c.value(.agent, ""); session = try c.value(.session, "")
        parentSession = try c.value(.parentSession, ""); project = try c.value(.project, "")
        first = c.time(.first); last = c.time(.last)
        kinds = try c.value(.kinds, [:]); results = try c.value(.results, [:])
        tokens = try c.value(.tokens, AgentLogTokens()); models = try c.value(.models, [])
        title = try c.value(.title, ""); state = try c.value(.state, "")
        helpers = try c.value(.helpers, 0); failed = try c.value(.failed, 0)
        marked = try c.value(.marked, 0); high = try c.value(.high, 0)
        shape = try c.value(.shape, AgentLogShape())
    }
}

/// `agentlog_sessions`, in parts as `agentlog_list`.
public struct AgentLogSessions: Decodable, Equatable, Sendable {
    public var requestID: String
    public var sessions: [AgentLogSession]
    public var more: Bool
    /// On the last part of the list with runs: asks for the older ones.
    public var next, pricesReadOn: String

    enum CodingKeys: String, CodingKey {
        case sessions, more, next, requestID = "request_id", pricesReadOn = "prices_read_on"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); sessions = try c.value(.sessions, []); more = try c.value(.more, false)
        next = try c.value(.next, ""); pricesReadOn = try c.value(.pricesReadOn, "")
    }
}

/// What one agent did last and today.
public struct AgentLogAgentActivity: Decodable, Equatable, Sendable {
    public var agent: String
    public var last: AgentLogAction?
    public var today, marked, high: Int
    public var open: [AgentLogAction]
    /// "paused" while one of its sessions is held.
    public var state: String

    enum CodingKeys: String, CodingKey { case agent, last, today, marked, high, open, state }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        agent = try c.value(.agent, ""); last = try c.decodeIfPresent(AgentLogAction.self, forKey: .last)
        today = try c.value(.today, 0); marked = try c.value(.marked, 0); high = try c.value(.high, 0)
        open = try c.value(.open, []); state = try c.value(.state, "")
    }
}

/// `agentlog_activity`: the answer of the request and the watch's news.
public struct AgentLogActivity: Decodable, Equatable, Sendable {
    public var requestID: String
    public var agents: [AgentLogAgentActivity]

    enum CodingKeys: String, CodingKey { case agents, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); agents = try c.value(.agents, [])
    }
}

public struct AgentLogExported: Decodable, Equatable, Sendable {
    public var requestID: String
    public var count: Int

    enum CodingKeys: String, CodingKey { case count, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); count = try c.value(.count, 0)
    }
}

/// `agentlog_progress`, only for the first collection of a run of "on".
public struct AgentLogProgress: Decodable, Equatable, Sendable {
    public var requestID, agent: String
    public var filesDone, filesTotal: Int
    public var bytesDone, bytesTotal: Int64

    enum CodingKeys: String, CodingKey {
        case agent, requestID = "request_id", filesDone = "files_done", filesTotal = "files_total"
        case bytesDone = "bytes_done", bytesTotal = "bytes_total"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); agent = try c.value(.agent, "")
        filesDone = try c.value(.filesDone, 0); filesTotal = try c.value(.filesTotal, 0)
        bytesDone = try c.value(.bytesDone, 0); bytesTotal = try c.value(.bytesTotal, 0)
    }
}

/// The event `agentlog_watch`: "on", "off" or "busy", and the error of a pass.
public struct AgentLogWatchState: Decodable, Equatable, Sendable {
    public var requestID, state, error: String
    /// Of Apple's kind of monitor: "on", "off" or "lost".
    public var monitor: String

    enum CodingKeys: String, CodingKey { case state, error, monitor, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); state = try c.value(.state, ""); error = try c.value(.error, "")
        monitor = try c.value(.monitor, "")
    }
}

/// `agentlog_changes`: actions that began or ended. `reset` says the log was cleared.
public struct AgentLogChanges: Decodable, Equatable, Sendable {
    public var requestID: String
    public var actions: [AgentLogAction]
    /// The sessions something was written for, also words and calls of a model.
    public var sessions: [AgentLogSessionRef]
    public var reset: Bool
    /// Programs started, ended or reached a new host. It names no session.
    public var programs: Bool
    /// The paused sessions changed: they are asked with `agentlog_held`.
    public var held: Bool
    /// What is cut changed: it is asked with `agentlog_cuts`.
    public var cut: Bool

    enum CodingKeys: String, CodingKey { case actions, sessions, reset, programs, held, cut, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); actions = try c.value(.actions, []); reset = try c.value(.reset, false)
        sessions = try c.value(.sessions, []); programs = try c.value(.programs, false); held = try c.value(.held, false)
        cut = try c.value(.cut, false)
    }
}

/// The filter of `agentlog_list`, `agentlog_sessions` and `agentlog_export`. An empty field is not sent.
public struct AgentLogFilter: Sendable, Equatable {
    public var agent = "", project = "", session = "", kind = "", result = "", text = ""
    public var from: Date?, to: Date?
    public var inEntries = false, needsLook = false

    public init() {}

    func add(to o: inout [String: Any]) {
        for (key, value) in [("agent", agent), ("project", project), ("session", session), ("kind", kind),
                             ("result", result), ("text", text)] where !value.isEmpty { o[key] = value }
        let f = ISO8601DateFormatter()
        if let from { o["from"] = f.string(from: from) }
        if let to { o["to"] = f.string(from: to) }
        if inEntries { o["in_entries"] = true }
        if needsLook { o["needs_look"] = true }
    }
}

/// The one-shot requests read their answer here.
public enum AgentLogReply {
    private static func failed(_ e: ErrorEvent) -> EngineError { .engine(code: e.code, message: e.message) }
    private static var noAnswer: EngineError { .engine(code: "no-answer", message: AgentLogText.engineNoAnswer) }

    private static func first<T>(_ call: EngineCall, _ take: (EngineEvent) -> T?) async throws -> T {
        for try await ev in call.events {
            if case .error(let e) = ev { throw failed(e) }
            if let v = take(ev) { return v }
        }
        throw noAnswer
    }

    public static func state(of call: EngineCall) async throws -> AgentLogState {
        try await first(call) { if case .agentlogState(let s) = $0 { s } else { nil } }
    }
    public static func control(of call: EngineCall) async throws -> AgentLogControlResult {
        try await first(call) { if case .agentlogControl(let r) = $0 { r } else { nil } }
    }
    public static func looking(of call: EngineCall) async throws -> AgentWatchLooking {
        try await first(call) { if case .agentWatchLooking(let l) = $0 { l } else { nil } }
    }
    public static func cuts(of call: EngineCall) async throws -> AgentLogCuts {
        try await first(call) { if case .agentlogCuts(let c) = $0 { c } else { nil } }
    }
    public static func held(of call: EngineCall) async throws -> AgentLogHeld {
        try await first(call) { if case .agentlogHeld(let h) = $0 { h } else { nil } }
    }
    public static func hold(of call: EngineCall) async throws -> AgentLogHoldResult {
        try await first(call) { if case .agentlogHold(let r) = $0 { r } else { nil } }
    }
    public static func holdList(of call: EngineCall) async throws -> AgentLogHoldList {
        var files: [AgentLogHoldFile] = []
        var last: AgentLogHoldList = try await first(call) {
            if case .agentlogHoldList(let l) = $0 { files += l.files; return l.more ? nil : l }
            return nil
        }
        last.files = files
        return last
    }
    public static func activity(of call: EngineCall) async throws -> AgentLogActivity {
        try await first(call) { if case .agentlogActivity(let a) = $0 { a } else { nil } }
    }
    public static func exported(of call: EngineCall) async throws -> AgentLogExported {
        try await first(call) { if case .agentlogExported(let a) = $0 { a } else { nil } }
    }

    /// The parts of one answer joined; the last one's other fields stand.
    public static func session(of call: EngineCall) async throws -> AgentLogSessionInfo {
        var requests: [AgentLogRequest] = [], helpers: [AgentLogHelper] = []
        var last: AgentLogSessionInfo = try await first(call) {
            if case .agentlogSession(let s) = $0 {
                requests += s.requests; helpers += s.helperList
                return s.more ? nil : s
            }
            return nil
        }
        last.requests = requests; last.helperList = helpers
        return last
    }
    /// A lane can go on in the next part under the same name.
    public static func lanes(of call: EngineCall) async throws -> AgentLogLanes {
        var lanes: [AgentLogLane] = []
        var at: [String: Int] = [:]
        var last: AgentLogLanes = try await first(call) {
            guard case .agentlogLanes(let part) = $0 else { return nil }
            for lane in part.lanes {
                if let i = at[lane.lane] { lanes[i].marks += lane.marks } else { at[lane.lane] = lanes.count; lanes.append(lane) }
            }
            return part.more ? nil : part
        }
        last.lanes = lanes
        return last
    }
    public static func steps(of call: EngineCall) async throws -> AgentLogSteps {
        var steps: [AgentLogStepRow] = []
        var last: AgentLogSteps = try await first(call) {
            if case .agentlogSteps(let s) = $0 { steps += s.steps; return s.more ? nil : s }
            return nil
        }
        last.steps = steps
        return last
    }
    public static func files(of call: EngineCall) async throws -> AgentLogFiles {
        var files: [AgentLogFile] = []
        var last: AgentLogFiles = try await first(call) {
            if case .agentlogFiles(let f) = $0 { files += f.files; return f.more ? nil : f }
            return nil
        }
        last.files = files
        return last
    }
    public static func programs(of call: EngineCall) async throws -> AgentLogPrograms {
        var programs: [AgentLogProgram] = [], hosts: [AgentLogHost] = []
        var last: AgentLogPrograms = try await first(call) {
            if case .agentlogPrograms(let p) = $0 { programs += p.programs; hosts += p.hosts; return p.more ? nil : p }
            return nil
        }
        last.programs = programs
        last.hosts = hosts
        return last
    }
    public static func context(of call: EngineCall) async throws -> AgentLogContext {
        var points: [AgentLogContextPoint] = []
        var last: AgentLogContext = try await first(call) {
            if case .agentlogContext(let c) = $0 { points += c.points; return c.more ? nil : c }
            return nil
        }
        last.points = points
        return last
    }
    public static func step(of call: EngineCall) async throws -> AgentLogStepDetail {
        try await first(call) { if case .agentlogStep(let s) = $0 { s.step } else { nil } }
    }

    public static func list(of call: EngineCall) async throws -> AgentLogList {
        var actions: [AgentLogAction] = []
        var last: AgentLogList = try await first(call) {
            if case .agentlogList(let l) = $0 { actions += l.actions; return l.more ? nil : l }
            return nil
        }
        last.actions = actions
        return last
    }
    public static func entries(of call: EngineCall) async throws -> AgentLogEntries {
        var entries: [AgentLogEntry] = []
        var last: AgentLogEntries = try await first(call) {
            if case .agentlogEntries(let l) = $0 { entries += l.entries; return l.more ? nil : l }
            return nil
        }
        last.entries = entries
        return last
    }
    public static func sessions(of call: EngineCall) async throws -> AgentLogSessions {
        var sessions: [AgentLogSession] = []
        var last: AgentLogSessions = try await first(call) {
            if case .agentlogSessions(let l) = $0 { sessions += l.sessions; return l.more ? nil : l }
            return nil
        }
        last.sessions = sessions
        return last
    }
}

// MARK: One session

/// What the calls of a model took. `recorded` false means not recorded, which is not zero.
public struct AgentLogTokens: Decodable, Equatable, Sendable {
    public var input = 0, cacheRead = 0, cacheWrite = 0, output = 0, calls = 0, unpriced = 0
    /// Dollars at API prices, of the calls with a price.
    public var cost = 0.0
    public var recorded = false

    public var total: Int { input + cacheRead + cacheWrite + output }

    public init() {}
    enum CodingKeys: String, CodingKey {
        case input, output, calls, unpriced, cost, recorded, cacheRead = "cache_read", cacheWrite = "cache_write"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        input = try c.value(.input, 0); cacheRead = try c.value(.cacheRead, 0)
        cacheWrite = try c.value(.cacheWrite, 0); output = try c.value(.output, 0)
        calls = try c.value(.calls, 0); unpriced = try c.value(.unpriced, 0)
        cost = try c.value(.cost, 0); recorded = try c.value(.recorded, false)
    }
}

/// The tokens of one model.
public struct AgentLogModelTokens: Decodable, Equatable, Sendable {
    public var model: String
    public var tokens: AgentLogTokens

    enum CodingKeys: String, CodingKey { case model }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        model = try c.value(.model, "")
        tokens = try AgentLogTokens(from: d)
    }
}

/// The small picture of a run: four lanes, a digit for each of 40 parts of its time.
public struct AgentLogShape: Decodable, Equatable, Sendable {
    public var model = "", commands = "", files = "", look = ""

    public init() {}
    enum CodingKeys: String, CodingKey { case model, commands, files, look }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        model = try c.value(.model, ""); commands = try c.value(.commands, "")
        files = try c.value(.files, ""); look = try c.value(.look, "")
    }
}

/// A session named by its agent and id.
public struct AgentLogSessionRef: Decodable, Equatable, Hashable, Sendable {
    public var agent, session, parentSession: String

    public init(agent: String, session: String, parentSession: String = "") {
        self.agent = agent; self.session = session; self.parentSession = parentSession
    }
    enum CodingKeys: String, CodingKey { case agent, session, parentSession = "parent_session" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        agent = try c.value(.agent, ""); session = try c.value(.session, "")
        parentSession = try c.value(.parentSession, "")
    }
}

public struct AgentLogFigures: Decodable, Equatable, Sendable {
    public var actions = 0, marked = 0, high = 0, helpers = 0
    public var durationMS: Int64 = 0
    public var kinds: [String: Int] = [:], results: [String: Int] = [:]
    public var tokens = AgentLogTokens()
    public var models: [AgentLogModelTokens] = []

    public init() {}
    enum CodingKeys: String, CodingKey {
        case actions, marked, high, helpers, kinds, results, tokens, models, durationMS = "duration_ms"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        actions = try c.value(.actions, 0); marked = try c.value(.marked, 0); high = try c.value(.high, 0)
        helpers = try c.value(.helpers, 0); durationMS = try c.value(.durationMS, 0)
        kinds = try c.value(.kinds, [:]); results = try c.value(.results, [:])
        tokens = try c.value(.tokens, AgentLogTokens()); models = try c.value(.models, [])
    }
}

/// One request of the person. The one with the empty id holds what came before the first.
public struct AgentLogRequest: Decodable, Equatable, Sendable, Identifiable {
    public var id, text: String
    public var start, end: Date?
    public var actions, failed, marked: Int
    public var tokens: AgentLogTokens

    enum CodingKeys: String, CodingKey { case id, text, start, end, actions, failed, marked, tokens }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); text = try c.value(.text, ""); start = c.time(.start); end = c.time(.end)
        actions = try c.value(.actions, 0); failed = try c.value(.failed, 0); marked = try c.value(.marked, 0)
        tokens = try c.value(.tokens, AgentLogTokens())
    }
}

/// `agentlog_session`: the head, the figures and the requests.
public struct AgentLogSessionInfo: Decodable, Equatable, Sendable {
    public var requestID, agent, session, parentSession, title, version, project, state, pricesReadOn: String
    /// Whether Pause can work. Nil from an engine that does not say.
    public var control: AgentLogCanControl?
    public var first, last: Date?
    public var figures, own: AgentLogFigures
    public var requests: [AgentLogRequest]
    /// At most 200, newest first as the engine gives them; `figures.helpers` says how many there are.
    public var helperList: [AgentLogHelper]
    public var helpersCut, more: Bool

    enum CodingKeys: String, CodingKey {
        case agent, session, title, version, project, state, first, last, figures, own, requests, more
        case requestID = "request_id", parentSession = "parent_session", helpersCut = "helpers_cut"
        case helperList = "helper_list", control
        case pricesReadOn = "prices_read_on"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); agent = try c.value(.agent, "")
        session = try c.value(.session, ""); parentSession = try c.value(.parentSession, "")
        title = try c.value(.title, ""); version = try c.value(.version, ""); project = try c.value(.project, "")
        state = try c.value(.state, ""); pricesReadOn = try c.value(.pricesReadOn, "")
        first = c.time(.first); last = c.time(.last)
        figures = try c.value(.figures, AgentLogFigures()); own = try c.value(.own, AgentLogFigures())
        requests = try c.value(.requests, []); helperList = try c.value(.helperList, [])
        helpersCut = try c.value(.helpersCut, false); more = try c.value(.more, false)
        control = try c.decodeIfPresent(AgentLogCanControl.self, forKey: .control)
    }
}

/// One helper of a session.
public struct AgentLogHelper: Decodable, Equatable, Sendable, Identifiable {
    public var id: String { session }
    public var session, title, state, model: String
    public var start, end: Date?
    public var actions, failed, marked: Int
    public var tokens: AgentLogTokens

    enum CodingKeys: String, CodingKey { case session, title, state, model, start, end, actions, failed, marked, tokens }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        session = try c.value(.session, ""); title = try c.value(.title, ""); state = try c.value(.state, "")
        model = try c.value(.model, ""); start = c.time(.start); end = c.time(.end)
        actions = try c.value(.actions, 0); failed = try c.value(.failed, 0); marked = try c.value(.marked, 0)
        tokens = try c.value(.tokens, AgentLogTokens())
    }
}

/// One file a session read or changed. `path` is relative to the project unless `outside`.
public struct AgentLogFile: Decodable, Equatable, Sendable {
    public var path = ""
    public var outside = false, atLeast = false
    public var reads = 0, changes = 0, failed = 0, added = 0, removed = 0, high = 0, marked = 0
    public var first, last: Date?
    /// A program of the session that the monitor saw change the file. `state` is "seen_by_mac" when no action
    /// of the agent's log names it. `counted` says that `path` is a folder whose files are only counted.
    public var byProgram = "", state = ""
    public var counted = false
    public var macOnly: Bool { state == "seen_by_mac" }

    public init(
        path: String = "", outside: Bool = false, reads: Int = 0, changes: Int = 0, byProgram: String = "",
        state: String = "", counted: Bool = false
    ) {
        self.path = path; self.outside = outside; self.reads = reads; self.changes = changes
        self.byProgram = byProgram; self.state = state; self.counted = counted
    }
    enum CodingKeys: String, CodingKey {
        case path, outside, reads, changes, failed, added, removed, high, marked, first, last, atLeast = "at_least"
        case byProgram = "by_program", state, counted
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        path = try c.value(.path, ""); outside = try c.value(.outside, false); atLeast = try c.value(.atLeast, false)
        reads = try c.value(.reads, 0); changes = try c.value(.changes, 0); failed = try c.value(.failed, 0)
        added = try c.value(.added, 0); removed = try c.value(.removed, 0)
        high = try c.value(.high, 0); marked = try c.value(.marked, 0)
        first = c.time(.first); last = c.time(.last)
        byProgram = try c.value(.byProgram, ""); state = try c.value(.state, "")
        counted = try c.value(.counted, false)
    }
}

/// `agentlog_files`, in parts.
public struct AgentLogFiles: Decodable, Equatable, Sendable {
    public var requestID: String
    public var files: [AgentLogFile]
    public var cut, helpersCut, more: Bool

    enum CodingKeys: String, CodingKey { case files, cut, more, requestID = "request_id", helpersCut = "helpers_cut" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); files = try c.value(.files, []); cut = try c.value(.cut, false)
        helpersCut = try c.value(.helpersCut, false); more = try c.value(.more, false)
    }
}

/// One remote end of a program; in the list of a session also how many programs reached it.
public struct AgentLogHost: Decodable, Equatable, Sendable {
    public var host = "", address = "", proto = ""
    public var port = 0, programs = 0
    public var first, last: Date?

    enum CodingKeys: String, CodingKey { case host, address, port, proto, first, last, programs }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        host = try c.value(.host, ""); address = try c.value(.address, ""); port = try c.value(.port, 0)
        proto = try c.value(.proto, ""); programs = try c.value(.programs, 0)
        first = c.time(.first); last = c.time(.last)
    }
}

/// One program that ran for a session.
public struct AgentLogProgram: Decodable, Equatable, Sendable, Identifiable {
    public var id = "", parent = "", name = "", path = "", args = "", folder = "", agent = "", action = ""
    public var pid = 0, moreHosts = 0
    public var start, end: Date?
    public var running = false, endUnknown = false, early = false, unlogged = false, masked = false, cut = false
    public var shared: [String] = []
    public var hosts: [AgentLogHost] = []
    /// The exit code, when the monitor told it.
    public var exit: Int?

    enum CodingKeys: String, CodingKey {
        case id, parent, name, path, args, folder, agent, action, pid, start, end, running, early, unlogged, shared
        case exit, masked, cut, hosts, endUnknown = "end_unknown", moreHosts = "more_hosts"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); parent = try c.value(.parent, ""); name = try c.value(.name, "")
        path = try c.value(.path, ""); args = try c.value(.args, ""); folder = try c.value(.folder, "")
        agent = try c.value(.agent, ""); action = try c.value(.action, ""); pid = try c.value(.pid, 0)
        moreHosts = try c.value(.moreHosts, 0); start = c.time(.start); end = c.time(.end)
        running = try c.value(.running, false); endUnknown = try c.value(.endUnknown, false)
        early = try c.value(.early, false); unlogged = try c.value(.unlogged, false)
        masked = try c.value(.masked, false); cut = try c.value(.cut, false)
        shared = try c.value(.shared, []); hosts = try c.value(.hosts, [])
        exit = try c.decodeIfPresent(Int.self, forKey: .exit)
    }
}

/// `agentlog_programs`, in parts. `since`, `leftOut` and `cut` come with the last one.
public struct AgentLogPrograms: Decodable, Equatable, Sendable {
    public var requestID, source: String
    public var programs: [AgentLogProgram]
    public var hosts: [AgentLogHost]
    public var since: Date?
    /// Since when the monitor recorded every program, of the source "both". Absent when it is not known.
    public var monitorSince: Date?
    public var leftOut: Int
    public var cut, more: Bool

    enum CodingKeys: String, CodingKey {
        case programs, hosts, source, since, monitorSince = "monitor_since", cut, more, requestID = "request_id", leftOut = "left_out"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); source = try c.value(.source, "")
        programs = try c.value(.programs, []); hosts = try c.value(.hosts, []); since = c.time(.since)
        monitorSince = c.time(.monitorSince)
        leftOut = try c.value(.leftOut, 0); cut = try c.value(.cut, false); more = try c.value(.more, false)
    }
}

/// How full the context was at one call. `window` 0 and `model` empty mean: as at the point before.
public struct AgentLogContextPoint: Decodable, Equatable, Sendable {
    public var id, model: String
    public var time: Date?
    public var used, window: Int
    public var compacted: Bool

    enum CodingKeys: String, CodingKey { case id, time, used, window, model, compacted }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); time = c.time(.time); used = try c.value(.used, 0)
        window = try c.value(.window, 0); model = try c.value(.model, "")
        compacted = try c.value(.compacted, false)
    }
}

/// `agentlog_context`, in parts. `calls` counts before thinning.
public struct AgentLogContext: Decodable, Equatable, Sendable {
    public var requestID: String
    public var calls: Int
    public var points: [AgentLogContextPoint]
    public var recorded, more: Bool

    enum CodingKeys: String, CodingKey { case calls, points, recorded, more, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); calls = try c.value(.calls, 0); points = try c.value(.points, [])
        recorded = try c.value(.recorded, false); more = try c.value(.more, false)
    }
}

/// One mark of a lane. It holds no text.
public struct AgentLogMark: Decodable, Equatable, Sendable {
    public var id = "", kind = "", result = ""
    public var start, end: Date?
    public var high = false
    /// How many marks were joined into this one; 0 for a single one.
    public var n = 0

    public init(id: String = "", kind: String = "", result: String = "", start: Date? = nil, end: Date? = nil,
                high: Bool = false, n: Int = 0) {
        self.id = id; self.kind = kind; self.result = result; self.start = start; self.end = end
        self.high = high; self.n = n
    }
    enum CodingKeys: String, CodingKey { case id, kind, result, start, end, high, n }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); kind = try c.value(.kind, ""); result = try c.value(.result, "")
        start = c.time(.start); end = c.time(.end); high = try c.value(.high, false); n = try c.value(.n, 0)
    }
}

public struct AgentLogLane: Decodable, Equatable, Sendable {
    public var lane: String
    public var marks: [AgentLogMark]

    public init(lane: String, marks: [AgentLogMark]) { self.lane = lane; self.marks = marks }
    enum CodingKeys: String, CodingKey { case lane, marks }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        lane = try c.value(.lane, ""); marks = try c.value(.marks, [])
    }
}

/// `agentlog_lanes`.
public struct AgentLogLanes: Decodable, Equatable, Sendable {
    public var requestID: String
    public var lanes: [AgentLogLane]
    public var helpersCut, more: Bool

    enum CodingKeys: String, CodingKey { case lanes, more, requestID = "request_id", helpersCut = "helpers_cut" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); lanes = try c.value(.lanes, [])
        helpersCut = try c.value(.helpersCut, false); more = try c.value(.more, false)
    }
}

/// One row of the list of steps.
public struct AgentLogStepRow: Decodable, Equatable, Sendable, Identifiable {
    /// `group` is the id of the request the step belongs to.
    public var id, group, session, kind, by, tool, result, line: String
    public var time, end: Date?
    public var look: [AgentLogLook]
    public var cut: Bool

    enum CodingKeys: String, CodingKey {
        case id, session, kind, by, tool, result, line, time, end, look, cut, group = "request_id"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); group = try c.value(.group, ""); session = try c.value(.session, "")
        kind = try c.value(.kind, ""); by = try c.value(.by, ""); tool = try c.value(.tool, "")
        result = try c.value(.result, ""); line = try c.value(.line, "")
        time = c.time(.time); end = c.time(.end); look = try c.value(.look, []); cut = try c.value(.cut, false)
    }
}

/// `agentlog_steps`, newest first. The `request_id` of the event is not kept: a step has one of its own.
public struct AgentLogSteps: Decodable, Equatable, Sendable {
    public var requestID, next: String
    public var steps: [AgentLogStepRow]
    public var cut, more: Bool

    enum CodingKeys: String, CodingKey { case steps, next, cut, more, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); steps = try c.value(.steps, [])
        next = try c.value(.next, ""); cut = try c.value(.cut, false); more = try c.value(.more, false)
    }
}

/// A long text of a step, with its full length in bytes when it was cut.
public struct AgentLogBody: Decodable, Equatable, Sendable {
    public var text: String
    public var length: Int64
    public var cut, masked: Bool

    enum CodingKeys: String, CodingKey { case text, length, cut, masked }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        text = try c.value(.text, ""); length = try c.value(.length, 0)
        cut = try c.value(.cut, false); masked = try c.value(.masked, false)
    }
}

public struct AgentLogFileChange: Decodable, Equatable, Sendable {
    public var path, removed, added: String
    public var length: Int64
    public var cut, masked: Bool

    enum CodingKeys: String, CodingKey { case path, removed, added, length, cut, masked }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        path = try c.value(.path, ""); removed = try c.value(.removed, ""); added = try c.value(.added, "")
        length = try c.value(.length, 0); cut = try c.value(.cut, false); masked = try c.value(.masked, false)
    }
}

public struct AgentLogStepTokens: Decodable, Equatable, Sendable {
    public var model: String
    public var input, cacheRead, cacheWrite, output: Int
    public var cost: Double?

    enum CodingKeys: String, CodingKey {
        case model, input, output, cost, cacheRead = "cache_read", cacheWrite = "cache_write"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        model = try c.value(.model, ""); input = try c.value(.input, 0); output = try c.value(.output, 0)
        cacheRead = try c.value(.cacheRead, 0); cacheWrite = try c.value(.cacheWrite, 0)
        cost = try c.decodeIfPresent(Double.self, forKey: .cost)
    }
}

/// One step in full.
public struct AgentLogStepDetail: Decodable, Equatable, Sendable, Identifiable {
    public var id, group, session, kind, by, tool, result, refusedBy, folder, version, text, detail: String
    public var previous, next: String
    public var time, end: Date?
    public var length: Int64
    public var cut, masked: Bool
    public var command, output: AgentLogBody?
    public var changes: [AgentLogFileChange]
    public var changesLeft: Int
    public var look: [AgentLogLook]
    public var tokens: AgentLogStepTokens?

    public init() {
        id = ""; group = ""; session = ""; kind = ""; by = ""; tool = ""; result = ""; refusedBy = ""; folder = ""
        version = ""; text = ""; detail = ""; previous = ""; next = ""; length = 0; cut = false; masked = false
        changes = []; changesLeft = 0; look = []
    }
    enum CodingKeys: String, CodingKey {
        case id, session, kind, by, tool, result, folder, version, text, detail, previous, next, time, end, length
        case cut, masked, command, output, changes, look, tokens
        case group = "request_id", refusedBy = "refused_by", changesLeft = "changes_left"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); group = try c.value(.group, ""); session = try c.value(.session, "")
        kind = try c.value(.kind, ""); by = try c.value(.by, ""); tool = try c.value(.tool, "")
        result = try c.value(.result, ""); refusedBy = try c.value(.refusedBy, ""); folder = try c.value(.folder, "")
        version = try c.value(.version, ""); text = try c.value(.text, ""); detail = try c.value(.detail, "")
        previous = try c.value(.previous, ""); next = try c.value(.next, "")
        time = c.time(.time); end = c.time(.end); length = try c.value(.length, 0)
        cut = try c.value(.cut, false); masked = try c.value(.masked, false)
        command = try c.decodeIfPresent(AgentLogBody.self, forKey: .command)
        output = try c.decodeIfPresent(AgentLogBody.self, forKey: .output)
        changes = try c.value(.changes, []); changesLeft = try c.value(.changesLeft, 0)
        look = try c.value(.look, []); tokens = try c.decodeIfPresent(AgentLogStepTokens.self, forKey: .tokens)
    }
}

/// `agentlog_step`.
public struct AgentLogStepEvent: Decodable, Equatable, Sendable {
    public var requestID: String
    public var step: AgentLogStepDetail

    enum CodingKeys: String, CodingKey { case step, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); step = try c.value(.step, AgentLogStepDetail())
    }
}

/// The part of a run's time that is asked for. `to` is not included.
public struct AgentLogSpan: Equatable, Sendable {
    public var from, to: Date

    public init(_ a: Date, _ b: Date) {
        // The engine takes years 1971 to 2200, and `from` before `to`.
        let low = Date(timeIntervalSince1970: 31_536_000), high = Date(timeIntervalSince1970: 7_258_118_400)
        from = min(max(min(a, b), low), high.addingTimeInterval(-1))
        to = min(max(max(a, b), from.addingTimeInterval(0.001)), high)
    }

    func add(to o: inout [String: Any]) {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        o["from"] = f.string(from: from); o["to"] = f.string(from: to)
    }
}

/// The fields of `agentlog_steps` beside the session. An empty one is not sent.
public struct AgentLogStepQuery: Equatable, Sendable {
    public var limit = 200
    public var page = "", text = "", path = ""
    public var span: AgentLogSpan?
    public var kinds: [String] = []
    public var failed = false, look = false, inOutput = false, helpers = false

    public init() {}

    func add(to o: inout [String: Any]) {
        o["limit"] = min(200, max(1, limit))
        for (key, value) in [("page", page), ("text", text), ("path", path)] where !value.isEmpty { o[key] = value }
        span?.add(to: &o)
        if !kinds.isEmpty { o["kinds"] = kinds }
        for (key, on) in [("failed", failed), ("look", look), ("in_output", inOutput), ("helpers", helpers)] where on {
            o[key] = true
        }
    }
}

/// One call of a model. `window` is how much the model could hold, 0 when unknown.
public struct AgentLogUsage: Decodable, Equatable, Sendable, Identifiable {
    public var id, model: String
    public var start, end: Date?
    public var input, cacheRead, cacheWrite, output, window: Int
    public var cost: Double?

    enum CodingKeys: String, CodingKey {
        case id, model, start, end, input, output, window, cost, cacheRead = "cache_read", cacheWrite = "cache_write"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); model = try c.value(.model, ""); start = c.time(.start); end = c.time(.end)
        input = try c.value(.input, 0); output = try c.value(.output, 0); window = try c.value(.window, 0)
        cacheRead = try c.value(.cacheRead, 0); cacheWrite = try c.value(.cacheWrite, 0)
        cost = try c.decodeIfPresent(Double.self, forKey: .cost)
    }
}

/// `agentlog_usage`, oldest first, in parts as `agentlog_list`. Nothing asks for it yet.
public struct AgentLogUsages: Decodable, Equatable, Sendable {
    public var requestID, next: String
    public var usages: [AgentLogUsage]
    public var more: Bool

    enum CodingKeys: String, CodingKey { case usages, more, next, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); usages = try c.value(.usages, [])
        more = try c.value(.more, false); next = try c.value(.next, "")
    }
}

// MARK: Pause, Continue and Stop

/// The words the engine uses are kept as they come: one that is new here must not break the answer.
public struct AgentLogCanControl: Decodable, Equatable, Sendable {
    public var pause: Bool
    public var reason: String
    /// The network can be cut now, and it is cut now.
    public var cut, isCut: Bool

    enum CodingKeys: String, CodingKey { case pause, reason, cut, isCut = "is_cut" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        pause = try c.value(.pause, false); reason = try c.value(.reason, "")
        cut = try c.value(.cut, false); isCut = try c.value(.isCut, false)
    }
}

public struct AgentLogControlCounts: Decodable, Equatable, Sendable {
    public var paused = 0, continued = 0, ended = 0, forced = 0, stillThere = 0, gone = 0, spared = 0, failed = 0
    /// Of a cut: the programs found and those the helper holds cut.
    public var planned = 0, cut = 0

    enum CodingKeys: String, CodingKey {
        case planned, cut, paused, continued, ended, forced, gone, spared, failed, stillThere = "still_there"
    }
    public init() {}
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        paused = try c.value(.paused, 0); continued = try c.value(.continued, 0); ended = try c.value(.ended, 0)
        forced = try c.value(.forced, 0); stillThere = try c.value(.stillThere, 0); gone = try c.value(.gone, 0)
        spared = try c.value(.spared, 0); failed = try c.value(.failed, 0)
        planned = try c.value(.planned, 0); cut = try c.value(.cut, 0)
    }
}

public struct AgentLogControlProgram: Decodable, Equatable, Sendable {
    public var name, outcome, reason: String
    public var pid: Int

    enum CodingKeys: String, CodingKey { case name, pid, outcome, reason }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        name = try c.value(.name, ""); pid = try c.value(.pid, 0)
        outcome = try c.value(.outcome, ""); reason = try c.value(.reason, "")
    }
}

/// `agentlog_control`: the answer of Pause, Continue and Stop.
public struct AgentLogControlResult: Decodable, Equatable, Sendable {
    public var requestID, action, state, reason: String
    public var sessions: [String]
    public var counts: AgentLogControlCounts
    public var names: [AgentLogControlProgram]
    public var needsFg, incomplete, damaged: Bool

    enum CodingKeys: String, CodingKey {
        case action, state, reason, sessions, counts, names, incomplete, damaged
        case requestID = "request_id", needsFg = "needs_fg"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); action = try c.value(.action, "")
        state = try c.value(.state, ""); reason = try c.value(.reason, "")
        sessions = try c.value(.sessions, []); counts = try c.value(.counts, AgentLogControlCounts())
        names = try c.value(.names, []); needsFg = try c.value(.needsFg, false)
        incomplete = try c.value(.incomplete, false); damaged = try c.value(.damaged, false)
    }
}

/// One paused session.
public struct AgentLogHeldSession: Decodable, Equatable, Sendable {
    public var agent, session, title, project: String
    public var since: Date?
    public var programs, alive: Int

    enum CodingKeys: String, CodingKey { case agent, session, title, project, since, programs, alive }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        agent = try c.value(.agent, ""); session = try c.value(.session, "")
        title = try c.value(.title, ""); project = try c.value(.project, ""); since = c.time(.since)
        programs = try c.value(.programs, 0); alive = try c.value(.alive, 0)
    }
}

/// `agentlog_held`.
public struct AgentLogHeld: Decodable, Equatable, Sendable {
    public var requestID: String
    public var sessions: [AgentLogHeldSession]
    public var damaged: Bool

    enum CodingKeys: String, CodingKey { case sessions, damaged, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); sessions = try c.value(.sessions, [])
        damaged = try c.value(.damaged, false)
    }
}

public enum AgentControlAction: String, Sendable, Equatable {
    case pause, resume = "continue", stop, cut, uncut
}

/// One session whose network is cut.
public struct AgentLogCutSession: Decodable, Equatable, Sendable {
    public var agent, session, title, project: String
    public var since: Date?
    public var programs: Int

    enum CodingKeys: String, CodingKey { case agent, session, title, project, since, programs }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        agent = try c.value(.agent, ""); session = try c.value(.session, "")
        title = try c.value(.title, ""); project = try c.value(.project, ""); since = c.time(.since)
        programs = try c.value(.programs, 0)
    }
}

/// `agentlog_cuts`. `reason` is "no_helper" or "no_filter" when nothing can be cut.
/// The engine's answer to what the window says about the page Activity.
public struct AgentWatchLooking: Decodable, Equatable, Sendable {
    public var requestID: String
    public var looking: Bool

    enum CodingKeys: String, CodingKey { case looking, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); looking = try c.value(.looking, false)
    }
}

public struct AgentLogCuts: Decodable, Equatable, Sendable {
    public var requestID, reason: String
    public var available: Bool
    public var cuts: [AgentLogCutSession]

    enum CodingKeys: String, CodingKey { case available, reason, cuts, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); reason = try c.value(.reason, "")
        available = try c.value(.available, false); cuts = try c.value(.cuts, [])
    }
}

// MARK: Holding files

// The wire types of holding the files of a session: `agentlog_hold_list`, `agentlog_hold`, and the origin of a
// quarantine entry. A state, kind or reason this app does not know decodes like any other.

/// One file the session wrote.
public struct AgentLogHoldFile: Decodable, Equatable, Sendable, Identifiable {
    public var id, path, name, state, kind, reason: String
    public var size: Int64
    public var can, ticked: Bool
    public var made: Date?

    enum CodingKeys: String, CodingKey { case id, path, name, size, state, kind, can, ticked, reason, made }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); path = try c.value(.path, ""); name = try c.value(.name, "")
        size = try c.value(.size, 0); state = try c.value(.state, ""); kind = try c.value(.kind, "")
        can = try c.value(.can, false); ticked = try c.value(.ticked, false)
        reason = try c.value(.reason, ""); made = c.time(.made)
    }
}

/// `agentlog_hold_list`. The plan and what follows it are on the last part.
public struct AgentLogHoldList: Decodable, Equatable, Sendable {
    public var requestID, plan: String
    public var files: [AgentLogHoldFile]
    public var more, running, cut: Bool
    public var expires: Date?

    enum CodingKeys: String, CodingKey { case files, more, plan, expires, running, cut, requestID = "request_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, ""); files = try c.value(.files, [])
        more = try c.value(.more, false); plan = try c.value(.plan, ""); expires = c.time(.expires)
        running = try c.value(.running, false); cut = try c.value(.cut, false)
    }
}

public struct AgentLogHoldMoved: Decodable, Equatable, Sendable {
    public var id, path, quarantineID, line: String

    enum CodingKeys: String, CodingKey { case id, path, line, quarantineID = "quarantine_id" }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); path = try c.value(.path, "")
        quarantineID = try c.value(.quarantineID, ""); line = try c.value(.line, "")
    }
}

public struct AgentLogHoldFailed: Decodable, Equatable, Sendable {
    public var id, reason, line: String

    enum CodingKeys: String, CodingKey { case id, reason, line }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.value(.id, ""); reason = try c.value(.reason, ""); line = try c.value(.line, "")
    }
}

/// `agentlog_hold`: what became of the picked files.
public struct AgentLogHoldResult: Decodable, Equatable, Sendable {
    public var requestID: String
    public var dryRun, loadedMaybe: Bool
    public var moved: [AgentLogHoldMoved]
    public var failed: [AgentLogHoldFailed]

    enum CodingKeys: String, CodingKey {
        case moved, failed
        case requestID = "request_id", dryRun = "dry_run", loadedMaybe = "loaded_maybe"
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        requestID = try c.value(.requestID, "")
        // An answer that does not say is not taken as a move.
        dryRun = try c.value(.dryRun, true); loadedMaybe = try c.value(.loadedMaybe, false)
        moved = try c.value(.moved, []); failed = try c.value(.failed, [])
    }
}

/// Where a quarantine entry came from when no scan found it.
public struct AgentQuarantineOrigin: Decodable, Equatable, Hashable, Sendable {
    public var kind, agent, session: String

    enum CodingKeys: String, CodingKey { case kind, agent, session }
    public init(kind: String = "agent", agent: String, session: String) {
        self.kind = kind; self.agent = agent; self.session = session
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        kind = try c.value(.kind, ""); agent = try c.value(.agent, ""); session = try c.value(.session, "")
    }
}
