import Foundation

/// The largest message either side takes.
public let filterMaxMessage = 64 * 1024
/// All rules of one table, over its parts.
public let filterMaxTableBytes = 4 * 1024 * 1024
public let filterProtocolVersion = 1
let filterMaxName = 255
let filterMaxHost = 253

/// Drops what the engine's cleaner of shown text drops: control, format (the direction marks among them),
/// private use and line separators. Then cuts to a length in bytes, at a character.
func cleanText(_ text: String, max: Int) -> String {
    var out = ""
    var size = 0
    for scalar in text.unicodeScalars {
        if isDropped(scalar) { continue }
        size += scalar.utf8.count
        if size > max { break }
        out.unicodeScalars.append(scalar)
    }
    return out
}

private func isDropped(_ scalar: Unicode.Scalar) -> Bool {
    switch scalar.properties.generalCategory {
    case .control, .format, .privateUse, .lineSeparator, .paragraphSeparator: true
    default: false
    }
}

/// The name a person reads for this code.
func shownName(_ code: CodeFacts) -> String {
    for text in [code.name, code.identifier] {
        let name = cleanText(text, max: filterMaxName)
        if !name.isEmpty { return name }
    }
    return unknownProgramName
}

public enum FilterState: String, Sendable {
    case on, fault
}

/// What the filter tells the helper.
public enum FilterRequest: Equatable, Sendable {
    case hello(build: String)
    case state(FilterState, rules: UInt64)
    case ask(Question)
    case askEnd(UInt64)
    case records(RecordBatch)
    case cutsReady
    case cutCheck(id: UInt64, CutProc)

    public func encoded() -> [UInt8] {
        switch self {
        case .hello(let build):
            return Self.bytes(
                Plain(op: "filter_hello", protocolVersion: filterProtocolVersion, build: cleanText(build, max: 64)))
        case .state(let state, let rules):
            return Self.bytes(Plain(op: "filter_state", state: state.rawValue, rules: rules))
        case .ask(let q):
            return Self.bytes(
                Ask(
                    question: q.id, name: cleanText(q.name, max: filterMaxName),
                    bundle_id: q.bundleID.flatMap { isBundleID($0) ? $0 : nil },
                    team: q.team.flatMap { isTeam($0) ? $0 : nil }, host: Self.host(q.host),
                    address: addressText(q.address), port: q.port, direction: q.way.rawValue, can_always: q.canAlways))
        case .askEnd(let id):
            return Self.bytes(Plain(op: "filter_ask_end", question: id))
        case .records(let batch):
            return Self.bytes(
                Records(batch: batch.id, records: batch.records.map(Entry.init), dropped: batch.dropped))
        case .cutsReady:
            return Self.bytes(Plain(op: "cuts_ready"))
        case .cutCheck(let id, let proc):
            return Self.bytes(Plain(op: "cut_check", id: id, pid: proc.pid, version: proc.version))
        }
    }

    static func size(of record: FlowRecord) -> Int { bytes(Entry(record)).count }

    private static func host(_ text: String?) -> String? {
        guard let text else { return nil }
        let clean = cleanText(text, max: filterMaxHost)
        return clean.isEmpty ? nil : clean
    }

    private static func bytes(_ value: some Encodable) -> [UInt8] {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        // Strings, integers and booleans only, so this cannot fail.
        return (try? [UInt8](encoder.encode(value))) ?? []
    }

    private struct Plain: Encodable {
        var op: String
        var protocolVersion: Int?
        var build: String?
        var state: String?
        var rules: UInt64?
        var question: UInt64?
        var id: UInt64?
        var pid: Int32?
        var version: UInt32?

        enum CodingKeys: String, CodingKey {
            case op, build, state, rules, question, id, pid, version
            case protocolVersion = "protocol"
        }
    }

    private struct Ask: Encodable {
        var op = "filter_ask"
        var question: UInt64
        var name: String
        var bundle_id: String?
        var team: String?
        var host: String?
        var address: String
        var port: UInt16
        var direction: String
        var can_always: Bool
    }

    private struct Records: Encodable {
        var op = "filter_records"
        var batch: UInt64
        var records: [Entry]
        var dropped: UInt64
    }

    private struct Entry: Encodable {
        var name: String
        var bundle_id: String?
        var team: String?
        var address: String
        var host: String?
        var port: UInt16
        var proto: String
        var direction: String
        var bytes_in: UInt64
        var bytes_out: UInt64
        var blocked: Bool
        var by: String?
        var time: Int64

        init(_ r: FlowRecord) {
            name = cleanText(r.name, max: filterMaxName)
            bundle_id = r.bundleID.flatMap { isBundleID($0) ? $0 : nil }
            team = r.team.flatMap { isTeam($0) ? $0 : nil }
            address = addressText(r.address)
            host = FilterRequest.host(r.host)
            port = r.port
            proto = r.proto.rawValue
            direction = r.way.rawValue
            bytes_in = r.bytesIn
            bytes_out = r.bytesOut
            blocked = r.blocked
            by = r.by.map { cleanText($0, max: 32) }
            time = r.time
        }
    }
}

public struct RulesPart: Equatable, Sendable {
    public var generation: UInt64
    public var part: Int
    public var last: Bool
    public var strict: Bool
    public var ask: Bool
    public var rules: [FilterRule]
}

public struct CutsPart: Equatable, Sendable {
    public var revision: UInt64
    public var part: Int
    public var last: Bool
    public var procs: [CutProc]
}

/// What the helper says to the filter.
public enum FilterHelperMessage: Equatable, Sendable {
    case hello(OwnCode)
    case rules(RulesPart)
    case present(Bool)
    case answer(question: UInt64, allow: Bool)
    case recordsOK(batch: UInt64)
    /// `question` is the number of the question that the helper did not take.
    case error(code: String, message: String, question: UInt64?)
    case cuts(CutsPart)
    case cutAnswer(id: UInt64, CutProc, cut: Bool)
    /// The helper did not answer the `cut_check` of this number.
    case checkFailed(check: UInt64)

    /// Nil for anything not fully right: a field too many, one missing, another type or a key twice.
    public static func decode(_ bytes: [UInt8]) -> FilterHelperMessage? {
        guard bytes.count <= filterMaxMessage, case .object(var fields)? = JSONValue.parse(bytes),
            case .string(let type)? = fields.removeValue(forKey: "type")
        else { return nil }
        var m = Fields(fields)
        let message: FilterHelperMessage?
        switch type {
        case "filter_hello":
            guard let team = m.string("team", max: 10), isTeam(team), let list = m.array("identifiers"),
                (1...16).contains(list.count)
            else { return nil }
            let identifiers = list.compactMap { value -> String? in
                guard case .string(let s) = value, isBundleID(s) else { return nil }
                return s
            }
            guard identifiers.count == list.count else { return nil }
            message = .hello(OwnCode(team: team, identifiers: Set(identifiers)))
        case "filter_rules":
            guard let generation = m.number("generation"), generation > 0, let part = m.number("part"),
                part < UInt64(filterMaxRules), let last = m.bool("last"), let strict = m.bool("strict"),
                let ask = m.bool("ask"), let list = m.array("rules")
            else { return nil }
            let rules = list.compactMap(rule)
            guard rules.count == list.count else { return nil }
            message = .rules(
                RulesPart(generation: generation, part: Int(part), last: last, strict: strict, ask: ask, rules: rules))
        case "filter_present":
            message = m.bool("present").map { .present($0) }
        case "filter_answer":
            guard let question = m.number("question"), let answer = m.string("answer", max: 5),
                answer == "allow" || answer == "block"
            else { return nil }
            message = .answer(question: question, allow: answer == "allow")
        case "filter_records_ok":
            message = m.number("batch").map { .recordsOK(batch: $0) }
        case "error":
            guard let code = m.string("code", max: 64), let text = m.string("message", max: 512) else { return nil }
            var question: UInt64?
            if m.has("check") {
                guard let number = m.number("check") else { return nil }
                message = .checkFailed(check: number)
                break
            }
            if m.has("question") {
                guard let number = m.number("question") else { return nil }
                question = number
            }
            message = .error(code: code, message: text, question: question)
        case "cuts":
            guard let revision = m.number("revision"), let part = m.number("part"), part < UInt64(cutMaxProcs),
                let last = m.bool("last"), let list = m.array("procs")
            else { return nil }
            let procs = list.compactMap(proc)
            guard procs.count == list.count else { return nil }
            message = .cuts(CutsPart(revision: revision, part: Int(part), last: last, procs: procs))
        case "cut_answer":
            guard let id = m.number("id"), let pid = m.number("pid"), let version = m.number("version"),
                let proc = cutProc(pid: pid, version: version), let cut = m.bool("cut")
            else { return nil }
            message = .cutAnswer(id: id, proc, cut: cut)
        default:
            return nil
        }
        return m.isEmpty ? message : nil
    }

    private static func cutProc(pid: UInt64, version: UInt64) -> CutProc? {
        guard pid > 0, let pid = Int32(exactly: pid), let version = UInt32(exactly: version) else { return nil }
        return CutProc(pid: pid, version: version)
    }

    private static func proc(_ value: JSONValue) -> CutProc? {
        guard case .object(let fields) = value else { return nil }
        var m = Fields(fields)
        guard let pid = m.number("pid"), let version = m.number("version"), m.isEmpty else { return nil }
        return cutProc(pid: pid, version: version)
    }

    private static func rule(_ value: JSONValue) -> FilterRule? {
        guard case .object(let fields) = value else { return nil }
        var m = Fields(fields)
        guard let id = m.string("id", max: 16),
            let action = m.string("action", max: 5).flatMap(FilterAction.init),
            let kind = m.string("kind", max: 5).flatMap(FilterKind.init),
            let value = m.string("value", max: 64),
            let direction = m.string("direction", max: 4).flatMap(FilterDirection.init),
            let bundleID = m.string("bundle_id", max: filterMaxBundleID)
        else { return nil }
        var team: String?
        if m.has("team") {
            guard let t = m.string("team", max: 10) else { return nil }
            team = t
        }
        guard m.isEmpty else { return nil }
        return FilterRule(
            id: id, action: action, kind: kind, value: value, direction: direction, bundleID: bundleID, team: team)
    }

    /// Each field is taken once, so what is left over was not expected.
    private struct Fields {
        var fields: [String: JSONValue]
        init(_ fields: [String: JSONValue]) { self.fields = fields }
        var isEmpty: Bool { fields.isEmpty }
        func has(_ key: String) -> Bool { fields[key] != nil }

        mutating func string(_ key: String, max: Int) -> String? {
            guard case .string(let s)? = fields.removeValue(forKey: key), s.utf8.count <= max,
                cleanText(s, max: max) == s
            else { return nil }
            return s
        }
        mutating func number(_ key: String) -> UInt64? {
            guard case .number(let n)? = fields.removeValue(forKey: key) else { return nil }
            return n
        }
        mutating func bool(_ key: String) -> Bool? {
            guard case .bool(let b)? = fields.removeValue(forKey: key) else { return nil }
            return b
        }
        mutating func array(_ key: String) -> [JSONValue]? {
            guard case .array(let a)? = fields.removeValue(forKey: key) else { return nil }
            return a
        }
    }
}

/// Joins the parts of a rule table. A table counts only when it is complete.
struct RulesAssembly {
    struct Table: Equatable {
        var generation: UInt64
        var strict: Bool
        var ask: Bool
        var rules: [FilterRule]
    }

    enum Step: Equatable {
        case waiting
        case complete(Table)
        /// A part was missing, repeated or foreign, or the table grew too large: ask again.
        case dropped
    }

    private var table: Table?
    private var next = 0
    private var size = 0
    /// The rest of a dropped table is on its way. It counts for nothing, and is not asked for again.
    private var skipping = false

    mutating func reset() {
        table = nil
        next = 0
        size = 0
        skipping = false
    }

    mutating func drop() {
        reset()
        skipping = true
    }

    mutating func take(_ part: RulesPart, bytes: Int) -> Step {
        if skipping, part.part != 0 { return .waiting }
        skipping = false
        let fits =
            table.map {
                $0.generation == part.generation && $0.strict == part.strict && part.part == next
            } ?? (part.part == 0)
        var whole = table ?? Table(generation: part.generation, strict: part.strict, ask: part.ask, rules: [])
        size += bytes
        guard fits, size <= filterMaxTableBytes, whole.rules.count + part.rules.count <= filterMaxRules else {
            drop()
            return .dropped
        }
        whole.rules += part.rules
        whole.ask = part.ask
        if part.last {
            reset()
            return .complete(whole)
        }
        table = whole
        next += 1
        return .waiting
    }
}
