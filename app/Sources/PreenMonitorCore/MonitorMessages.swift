import Foundation

/// The largest message either side takes.
public let monitorMaxMessage = 64 * 1024
/// The longest path the helper takes, in bytes.
public let monitorMaxPath = 1024
public let monitorProtocolVersion = 1

/// What the monitor says of itself.
public enum MonitorState: String, Sendable {
    case on
    case needsAccess = "needs-access"
    case fault
}

/// What was denied.
public enum StoppedWhat: String, Sendable {
    case start, open
}

/// A held file as the helper names it.
public struct HeldFile: Equatable, Sendable {
    public var path: String
    public var file: FileIdentity
    public var family: String

    public init(path: String, file: FileIdentity, family: String) {
        self.path = path
        self.file = file
        self.family = family
    }
}

struct TablePart: Equatable, Sendable {
    var rules: UInt64
    var teams: [String: String]
    var cdhashes: [String: String]
    var held: [HeldFile]
    var kept: [FileIdentity]
    var part: Int
    var last: Bool
}

enum HelperVerdict: String, Sendable {
    case clean, malware, unwanted, unknown
}

/// Everything the helper sends, replies and pushes.
enum HelperMessage: Equatable, Sendable {
    case hello(protocolVersion: Int, build: String, team: String, identifiers: [String])
    case verdict(HelperVerdict, rules: UInt64, family: String?)
    case ok
    case error(code: String, message: String)
    case table(TablePart)
    case hold(HeldFile)
    case release(FileIdentity)
    case follow(FollowPart)
}

/// The requests of the monitor. The helper refuses a field it does not expect.
enum MonitorRequest {
    case hello(build: String)
    case state(MonitorState, gaps: UInt64)
    case check(path: String, file: FileIdentity)
    case changed(path: String, file: FileIdentity?, program: Bool)
    case stopped(path: String, file: FileIdentity, what: StoppedWhat, rule: StopRule)
    case started(path: String, file: FileIdentity)
    case followReady
    /// The monitor no longer hears what programs do.
    case followStopped

    /// Whether the bytes are a name at all is decided where they are read, in `usablePath`.
    static func canSend(path: String) -> Bool {
        !path.isEmpty && path.utf8.count <= monitorMaxPath && !path.utf8.contains(0)
    }

    func encoded() -> [UInt8] {
        var wire: Wire
        switch self {
        case .hello(let build):
            wire = Wire(op: "monitor_hello")
            wire.protocolVersion = monitorProtocolVersion
            wire.build = build
        case .state(let state, let gaps):
            wire = Wire(op: "monitor_state")
            wire.state = state.rawValue
            wire.gaps = gaps
        case .check(let path, let file):
            wire = Wire(op: "monitor_check")
            wire.path = path
            wire.set(file)
        case .changed(let path, let file, let program):
            wire = Wire(op: "monitor_changed")
            wire.path = path
            if let file { wire.set(file) }
            if program { wire.program = true }
        case .stopped(let path, let file, let what, let rule):
            wire = Wire(op: "monitor_stopped")
            wire.path = path
            wire.set(file)
            wire.what = what.rawValue
            switch rule {
            case .file:
                wire.by = "file"
            case .team(let team):
                wire.by = "team"
                wire.value = team
            case .cdhash(let cdhash):
                wire.by = "cdhash"
                wire.value = cdhash
            }
        case .started(let path, let file):
            wire = Wire(op: "monitor_started")
            wire.path = path
            wire.set(file)
        case .followReady:
            wire = Wire(op: "follow_ready")
        case .followStopped:
            wire = Wire(op: "follow_ready")
            wire.on = false
        }
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        // Strings and integers only, so this cannot fail.
        return (try? [UInt8](encoder.encode(wire))) ?? []
    }

    private struct Wire: Encodable {
        var op: String
        var protocolVersion: Int?
        var build: String?
        var state: String?
        var gaps: UInt64?
        var path: String?
        var dev: Int64?
        var ino: UInt64?
        var size: Int64?
        var ctimeSec: Int64?
        var ctimeNsec: Int64?
        var what: String?
        var program: Bool?
        var by: String?
        var value: String?
        var on: Bool?

        enum CodingKeys: String, CodingKey {
            case op, build, state, gaps, path, dev, ino, size, what, program, by, value, on
            case protocolVersion = "protocol"
            case ctimeSec = "ctime_sec"
            case ctimeNsec = "ctime_nsec"
        }

        mutating func set(_ file: FileIdentity) {
            dev = file.device
            ino = file.inode
            size = file.size
            ctimeSec = file.changeSeconds
            ctimeNsec = file.changeNanoseconds
        }
    }
}

extension HelperMessage {
    /// Nil for anything not fully right: a message is never half taken.
    /// Fields that are not known are ignored.
    static func decode(_ bytes: [UInt8]) -> HelperMessage? {
        guard bytes.count <= monitorMaxMessage else { return nil }
        let data = Data(bytes)
        let decoder = JSONDecoder()
        func read<T: Decodable>(_ type: T.Type) -> T? { try? decoder.decode(type, from: data) }

        switch read(Head.self)?.type {
        case "monitor_hello":
            guard let m = read(Hello.self), isTeam(m.team), !m.build.isEmpty, !m.identifiers.isEmpty,
                !m.identifiers.contains("")
            else { return nil }
            return .hello(protocolVersion: m.protocolVersion, build: m.build, team: m.team, identifiers: m.identifiers)
        case "monitor_verdict":
            guard let m = read(Verdict.self), let verdict = HelperVerdict(rawValue: m.verdict),
                let rules = rulesVersion(m.rules)
            else { return nil }
            if verdict == .malware, m.family?.isEmpty != false { return nil }
            return .verdict(verdict, rules: rules, family: m.family)
        case "follow":
            return read(FollowPart.self).map { .follow($0) }
        case "ok":
            return .ok
        case "error":
            guard let m = read(Failure.self) else { return nil }
            return .error(code: m.code, message: m.message)
        case "monitor_table":
            guard let m = read(Table.self), let rules = rulesVersion(m.rules), m.part >= 0,
                m.teams[""] == nil, m.cdhashes[""] == nil
            else { return nil }
            let held = m.held.compactMap(\.value)
            let kept = m.kept.compactMap(\.value)
            guard held.count == m.held.count, kept.count == m.kept.count else { return nil }
            return .table(
                TablePart(
                    rules: rules, teams: m.teams, cdhashes: m.cdhashes, held: held, kept: kept, part: m.part,
                    last: m.last))
        case "monitor_hold":
            return read(Held.self)?.value.map { .hold($0) }
        case "monitor_release":
            return read(Identity.self)?.value.map { .release($0) }
        default:
            return nil
        }
    }

    private static func isTeam(_ text: String) -> Bool {
        text.utf8.count == 10
            && text.utf8.allSatisfy { (UInt8(ascii: "0")...UInt8(ascii: "9")).contains($0) || (65...90).contains($0) }
    }

    private static func rulesVersion(_ text: String) -> UInt64? {
        guard text.utf8.count == 16, text.allSatisfy(\.isHexDigit) else { return nil }
        return UInt64(text, radix: 16)
    }

    private struct Head: Decodable { var type: String }
    private struct Hello: Decodable {
        var protocolVersion: Int
        var build: String
        var team: String
        var identifiers: [String]

        enum CodingKeys: String, CodingKey {
            case build, team, identifiers
            case protocolVersion = "protocol"
        }
    }
    private struct Verdict: Decodable {
        var verdict: String
        var rules: String
        var family: String?
    }
    private struct Failure: Decodable {
        var code: String
        var message: String
    }
    private struct Table: Decodable {
        var rules: String
        var teams: [String: String]
        var cdhashes: [String: String]
        var held: [Held]
        var kept: [Identity]
        var part: Int
        var last: Bool
    }
    private struct Identity: Decodable {
        var dev: Int64
        var ino: UInt64
        var size: Int64
        var ctime_sec: Int64
        var ctime_nsec: Int64

        var value: FileIdentity? {
            guard size >= 0, (0...999_999_999).contains(ctime_nsec) else { return nil }
            return FileIdentity(
                device: dev, inode: ino, size: size, changeSeconds: ctime_sec, changeNanoseconds: ctime_nsec)
        }
    }
    private struct Held: Decodable {
        var path: String
        var dev: Int64
        var ino: UInt64
        var size: Int64
        var ctime_sec: Int64
        var ctime_nsec: Int64
        var family: String

        var value: HeldFile? {
            let id = Identity(dev: dev, ino: ino, size: size, ctime_sec: ctime_sec, ctime_nsec: ctime_nsec).value
            guard let id, !path.isEmpty, !family.isEmpty else { return nil }
            return HeldFile(path: path, file: id, family: family)
        }
    }
}
