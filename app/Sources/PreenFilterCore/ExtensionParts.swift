import Foundation

// What the system extension does with plain values. It is here because the extension cannot run in a test.

// MARK: the far end

/// One end of a connection as macOS gives it.
public struct FlowEnd: Equatable, Sendable {
    /// Empty when only a name, or nothing, is known.
    public var address: [UInt8]
    public var name: String?
    public var port: UInt16

    public init(address: [UInt8], name: String? = nil, port: UInt16) {
        // "Any address" says nothing about where a flow goes.
        self.address = address.allSatisfy { $0 == 0 } ? [] : address
        self.name = name
        self.port = port
    }

    /// From text. A zone is dropped, and what is no address is kept as a name.
    public init(host: String, port: String) {
        let number = UInt16(plainNumber(port, max: 65535) ?? 0)
        let bare = host.split(separator: "%", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? ""
        if let address = parseAddress(bare) {
            self.init(address: address, port: number)
        } else {
            self.init(address: [], name: host.isEmpty ? nil : host, port: number)
        }
    }
}

public func flowProto(_ socketProtocol: Int32) -> FlowProto {
    switch socketProtocol {
    case 6: .tcp
    case 17: .udp
    default: .other
    }
}

/// The facts of a flow. A flow with no known end still has its app, so a rule for the app counts.
public func flowFacts(
    app: CodeFacts?, program: CodeFacts?, inbound: Bool, socketProtocol: Int32, remote: FlowEnd?,
    localPort: UInt16?, hostname: String?
) -> FlowFacts {
    var facts = FlowFacts(
        app: app, program: program, address: remote?.address ?? [], port: (inbound ? localPort : remote?.port) ?? 0,
        proto: flowProto(socketProtocol), way: inbound ? .inbound : .out)
    facts.host = [hostname, remote?.name].compactMap { $0 }.first { !$0.isEmpty }
    return facts
}

// MARK: whose code a flow is

/// The code behind a flow, with the token of the one that stands for it.
public struct FlowCode: Sendable {
    public var app: CodeFacts?
    public var program: CodeFacts?
    public var token: Data?
}

/// The process that opened a connection stands for the app only when macOS names no other app. When it
/// names one that cannot be read, nobody stands for it: a system process must not take the blame or the trust.
public func flowCode(app: Data?, program: Data?, read: (Data) -> CodeFacts?) -> FlowCode {
    let appFacts = app.flatMap(read)
    let programFacts = app == nil || app == program ? program.flatMap(read) : nil
    return FlowCode(app: appFacts, program: programFacts, token: appFacts != nil ? app : programFacts != nil ? program : nil)
}

// MARK: code that cannot be read

/// What `proc_pidpath_audittoken` said: a deleted program gives another error than a process that is gone.
public func processIsGone(pathLength: Int32, error: Int32) -> Bool { pathLength <= 0 && error == ESRCH }

/// A process that runs but whose signature cannot be read, as when its program file was deleted. Nothing of
/// it is proven, so it fits no allow rule, and a block rule for its identifier still counts.
public func unreadableCode(identifier: String, path: String, claim: (bundleID: String?, name: String?)?) -> CodeFacts {
    codeFacts(
        SigningRead(
            identifier: identifier, claimedTeam: nil, hash: [], path: path, intact: false, teamProven: false,
            apple: false),
        claim: claim)
}

// MARK: reads that hang

/// How many signatures are read at once.
public let readsAtOnce = 8
public let readStuckNanoseconds: UInt64 = 10_000_000_000

/// The signature reads that run now.
public struct ReadWatch: Sendable {
    private var running: [UInt64: UInt64] = [:]
    private var last: UInt64 = 0
    public init() {}

    public mutating func began(at now: UInt64) -> UInt64 {
        last += 1
        running[last] = now
        return last
    }

    public mutating func ended(_ read: UInt64) { running[read] = nil }

    /// Every place is taken by a read that has run too long, so no new one starts.
    public func stuck(now: UInt64) -> Bool {
        running.count >= readsAtOnce && running.values.allSatisfy { now >= $0 && now - $0 > readStuckNanoseconds }
    }
}

// MARK: messages of the helper

public let helperMessageMaxBytes = 65_536

/// The bytes of a message of the helper. Empty, which no message is, for one without data or with too much:
/// the engine then treats it as any broken message.
public func helperBytes(_ data: UnsafeRawPointer?, length: Int) -> [UInt8] {
    guard let data, length >= 1, length <= helperMessageMaxBytes else { return [] }
    return [UInt8](UnsafeRawBufferPointer(start: data, count: length))
}

// MARK: paused flows

/// macOS drops a UDP flow that stays paused for 10 seconds. A flow that is no longer paused must not be resumed.
public func mayResume(_ proto: FlowProto, waited: UInt64) -> Bool {
    proto != .udp || waited < 9_500_000_000
}

/// An answer can come before the pause verdict reached macOS, so a resume waits a moment.
public func resumeDelay(waited: UInt64) -> UInt64 {
    let least: UInt64 = 100_000_000
    return waited < least ? least - waited : 0
}

// MARK: flow ids

/// The system's flow ids and the engine's, both ways, with what is needed to act on a flow.
/// Bounded, because macOS need not report the end of a flow. A paused flow is never put out.
public struct FlowTable<Value> {
    public struct Entry {
        public var uuid: UUID
        public var value: Value
        public var proto: FlowProto
        public var pausedAt: UInt64?
    }

    private let limit: Int
    private var entries: [UInt64: Entry] = [:]
    private var ids: [UUID: UInt64] = [:]
    private var last: UInt64 = 0
    /// No entry has a smaller id.
    private var oldest: UInt64 = 1

    public init(limit: Int = engineMaxOpen) { self.limit = limit }

    public var count: Int { entries.count }
    public func id(_ uuid: UUID) -> UInt64? { ids[uuid] }
    public func entry(_ id: UInt64) -> Entry? { entries[id] }

    /// `out` are the flows put out to make room: the caller ends them in the engine.
    public mutating func add(_ uuid: UUID, _ value: Value, proto: FlowProto) -> (id: UInt64, out: [UInt64]) {
        if let id = ids[uuid] {
            entries[id]?.value = value
            return (id, [])
        }
        last += 1
        entries[last] = Entry(uuid: uuid, value: value, proto: proto)
        ids[uuid] = last
        var out: [UInt64] = []
        while entries.count > limit {
            while oldest < last, entries[oldest] == nil { oldest += 1 }
            var id = oldest
            while id < last, entries[id].map({ $0.pausedAt != nil }) ?? true { id += 1 }
            if id >= last { break }
            remove(id)
            out.append(id)
        }
        return (last, out)
    }

    public mutating func pause(_ id: UInt64, at now: UInt64) { entries[id]?.pausedAt = now }

    /// The entry of a paused flow, which is not paused after this. Nil for any other flow.
    public mutating func resume(_ id: UInt64) -> Entry? {
        guard let entry = entries[id], entry.pausedAt != nil else { return nil }
        entries[id]?.pausedAt = nil
        return entry
    }

    /// Those still paused, for a filter that stops.
    public var paused: [UInt64] { entries.filter { $0.value.pausedAt != nil }.map(\.key).sorted() }

    public mutating func remove(_ id: UInt64) {
        guard let entry = entries.removeValue(forKey: id) else { return }
        ids.removeValue(forKey: entry.uuid)
    }
}

// MARK: what is kept by audit token

public let tokenCacheMax = 4096

/// Kept values, oldest out.
public struct BoundedCache<Key: Hashable, Value> {
    private let limit: Int
    private var values: [Key: Value] = [:]
    private var order: [Key] = []

    public init(limit: Int = tokenCacheMax) { self.limit = limit }

    public var count: Int { values.count }
    public subscript(key: Key) -> Value? { values[key] }

    public mutating func keep(_ key: Key, _ value: Value) {
        if values.updateValue(value, forKey: key) == nil { order.append(key) }
        if order.count > limit { values.removeValue(forKey: order.removeFirst()) }
    }
}

// MARK: the helper

/// The pauses between connections to the helper, in seconds: 1, 2, 4 and on to 30.
public struct Pauses: Sendable {
    private var next = 1
    public init() {}
    public mutating func take() -> Int {
        defer { next = min(next * 2, 30) }
        return next
    }
    public mutating func reset() { next = 1 }
}

// MARK: signatures

public let infoPlistMaxBytes = 1 << 20

/// What the system says of running code, before any of it is trusted.
public struct SigningRead: Sendable {
    public var identifier: String
    public var claimedTeam: String?
    public var hash: [UInt8]
    public var path: String
    /// The running code matches its signature.
    public var intact: Bool
    /// The signature also meets `teamRequirement` for the claimed team.
    public var teamProven: Bool
    public var apple: Bool

    public init(
        identifier: String, claimedTeam: String?, hash: [UInt8], path: String, intact: Bool, teamProven: Bool,
        apple: Bool
    ) {
        self.identifier = identifier
        self.claimedTeam = claimedTeam
        self.hash = hash
        self.path = path
        self.intact = intact
        self.teamProven = teamProven
        self.apple = apple
    }
}

/// A team counts only when Apple's chain vouches for it: anybody can write a team into a signature of
/// their own, and such a signature is still a whole one. Nil for text that is no team.
public func teamRequirement(_ team: String) -> String? {
    guard isTeam(team) else { return nil }
    // The App Store signs with Apple's own certificate, which names no team, and sets the team itself.
    return "anchor apple generic and (certificate leaf[field.1.2.840.113635.100.6.1.9] exists"
        + " or certificate leaf[subject.OU] = \"\(team)\")"
}

/// `claim` is what the outermost app says of itself. It is not covered by the program's signature.
public func codeFacts(_ read: SigningRead, claim: (bundleID: String?, name: String?)?) -> CodeFacts {
    let team = read.intact && read.teamProven ? read.claimedTeam.flatMap { isTeam($0) ? $0 : nil } : nil
    let file = read.path.split(separator: "/").last.map(String.init) ?? ""
    let hash = read.hash.map { ($0 < 16 ? "0" : "") + String($0, radix: 16) }.joined()
    return CodeFacts(
        identifier: read.identifier, team: team, valid: read.intact, apple: read.intact && read.apple,
        bundleID: claim?.bundleID, name: claim?.name ?? file, codeID: hash.isEmpty ? read.path : hash)
}

/// The identifier and the name an app's Info.plist claims.
public func appClaim(_ plist: Data) -> (bundleID: String?, name: String?)? {
    guard plist.count <= infoPlistMaxBytes,
        let value = try? PropertyListSerialization.propertyList(from: plist, format: nil),
        let fields = value as? [String: Any]
    else { return nil }
    let bundleID = (fields["CFBundleIdentifier"] as? String).flatMap { isBundleID($0) ? $0 : nil }
    let name = ["CFBundleDisplayName", "CFBundleName"].compactMap { fields[$0] as? String }.first { !$0.isEmpty }
    return (bundleID, name)
}
