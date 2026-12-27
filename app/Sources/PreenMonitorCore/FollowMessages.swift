import Foundation

/// A process as the audit token names it. macOS never gives the same pair twice.
public struct ProcKey: Hashable, Sendable {
    public var pid: Int32
    public var version: UInt32
    public init(pid: Int32, version: UInt32) {
        self.pid = pid
        self.version = version
    }
}

/// What a file event did.
public enum FollowOp: String, Sendable {
    case create, modify
    case moved = "rename"
    case delete
}

/// The longest text of the arguments of one program, and how many.
public let followMaxArgs = 64
public let followMaxArgsBytes = 4096

/// One program that started.
public struct FollowExec: Equatable, Sendable {
    /// The process before the start: the same process with its old version.
    public var old: ProcKey?
    public var key: ProcKey
    public var parent: ProcKey?
    public var ppid: Int32
    /// The effective user of the program. The monitor always says it.
    public var uid: UInt32?
    /// Nanoseconds since 1970.
    public var start: Int64
    public var time: Int64
    public var path: String
    public var folder: String?
    public var args: [String]
    public var argsCut: Bool

    public init(
        old: ProcKey?, key: ProcKey, parent: ProcKey?, ppid: Int32, uid: UInt32?, start: Int64, time: Int64, path: String,
        folder: String?, args: [String], argsCut: Bool
    ) {
        self.old = old
        self.key = key
        self.parent = parent
        self.ppid = ppid
        self.uid = uid
        self.start = start
        self.time = time
        self.path = path
        self.folder = folder
        self.args = args
        self.argsCut = argsCut
    }
}

/// What is told to the helper of one followed process.
public enum FollowEvent: Equatable, Sendable {
    case exec(FollowExec)
    case exit(ProcKey, time: Int64, code: Int32)
    case file(ProcKey, time: Int64, op: FollowOp, path: String, to: String?, count: Int)
}

/// One part of the helper's list of followed processes.
struct FollowPart: Equatable, Sendable {
    var revision: UInt64
    var part: Int
    var last: Bool
    var procs: [ProcKey]

    static let maxProcs = 1000
}

extension FollowPart: Decodable {
    private struct Proc: Decodable {
        var pid: Int32
        var version: UInt32
    }
    private enum CodingKeys: String, CodingKey { case revision, part, last, procs }

    /// Nothing is half taken: one bad process refuses the message.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        revision = try c.decode(UInt64.self, forKey: .revision)
        part = try c.decode(Int.self, forKey: .part)
        last = try c.decode(Bool.self, forKey: .last)
        let list = try c.decode([Proc].self, forKey: .procs)
        guard part >= 0, list.count <= Self.maxProcs, list.allSatisfy({ $0.pid > 1 }) else {
            throw DecodingError.dataCorruptedError(forKey: .procs, in: c, debugDescription: "bad follow")
        }
        procs = list.map { ProcKey(pid: $0.pid, version: $0.version) }
    }
}

extension FollowEvent: Encodable {
    private enum CodingKeys: String, CodingKey {
        case kind, pid, version, ppid, pversion, uid, start, time, path, folder, args, code, op, to, count
        case argsCut = "args_cut"
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        func head(_ kind: String, _ key: ProcKey, _ time: Int64) throws {
            try c.encode(kind, forKey: .kind)
            try c.encode(key.pid, forKey: .pid)
            try c.encode(key.version, forKey: .version)
            try c.encode(time, forKey: .time)
        }
        switch self {
        case .exec(let e):
            try head("exec", e.key, e.time)
            try c.encode(e.ppid, forKey: .ppid)
            try c.encode(e.parent?.version ?? 0, forKey: .pversion)
            try c.encodeIfPresent(e.uid, forKey: .uid)
            try c.encode(e.start, forKey: .start)
            try c.encode(e.path, forKey: .path)
            try c.encodeIfPresent(e.folder, forKey: .folder)
            try c.encode(e.args, forKey: .args)
            try c.encode(e.argsCut, forKey: .argsCut)
        case .exit(let key, let time, let code):
            try head("exit", key, time)
            try c.encode(code, forKey: .code)
        case .file(let key, let time, let op, let path, let to, let count):
            try head("file", key, time)
            try c.encode(op.rawValue, forKey: .op)
            try c.encode(path, forKey: .path)
            try c.encodeIfPresent(to, forKey: .to)
            try c.encode(count, forKey: .count)
        }
    }
}

/// The helper refuses a whole batch for one path it does not take, and follows no more. So a path is checked here:
/// absolute, clean, short and without a zero byte.
func followablePath(_ path: String) -> Bool {
    guard path.utf8.count <= monitorMaxPath, path.first == "/", !path.utf8.contains(0) else { return false }
    if path == "/" { return true }
    return path.dropFirst().split(separator: "/", omittingEmptySubsequences: false)
        .allSatisfy { !$0.isEmpty && $0 != "." && $0 != ".." }
}

/// The arguments as the helper takes them: at most 64 and 4 KB in all. Bytes that are no UTF-8 are replaced.
public func followArguments(count: Int, argument: (Int) -> [UInt8]) -> (args: [String], cut: Bool) {
    var out: [String] = []
    var room = followMaxArgsBytes
    var cut = count > followMaxArgs
    for i in 0..<max(0, min(count, followMaxArgs)) {
        var bytes = argument(i)
        // A zero byte would end the string at the other side.
        if let zero = bytes.firstIndex(of: 0) {
            bytes.removeSubrange(zero...)
            cut = true
        }
        var text = String(decoding: bytes.prefix(followMaxArgsBytes + 1), as: UTF8.self)
        if text.utf8.count > room {
            cut = true
            // Cut at a character, so that no half one is left.
            var end = text.utf8.index(text.utf8.startIndex, offsetBy: room)
            while end > text.utf8.startIndex, String.Index(end, within: text.unicodeScalars) == nil {
                text.utf8.formIndex(before: &end)
            }
            text = String(decoding: text.utf8[..<end], as: UTF8.self)
            if !text.isEmpty { out.append(text) }
            break
        }
        room -= text.utf8.count
        out.append(text)
    }
    return (out, cut)
}

/// The code of a program from the status that macOS reports: what it returned, or 128 and the signal that ended it.
public func followExitCode(status: Int32) -> Int32 {
    let signal = status & 0x7f
    return signal == 0 ? (status >> 8) & 0xff : 128 + signal
}
