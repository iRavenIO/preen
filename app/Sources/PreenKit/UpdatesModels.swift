import Foundation

// Newer versions of other apps on the wire: `updates_check` and `update_install` of the engine.
// The names and versions come from apps and feeds written by strangers, so every text is bounded and made safe here.

/// The id of the sidebar page. It is no module of the engine.
public let updatesPageID = "updates"
/// The capability of an engine that looks for newer versions.
public let updatesCheckCapability = "updates-check"
/// The capability of an engine that installs one update.
public let updateInstallCapability = "update-install"
public let selfUpdateCapability = "self-update"

public enum UpdatesLimits {
    public static let rows = 500
    public static let leftovers = 50
    static let text = 500
    static let path = 1100
}

/// The first characters of `s` that fit in `limit` bytes. A long name never costs the person the list.
private func cut(_ s: String, _ limit: Int = UpdatesLimits.text) -> String {
    guard s.utf8.count > limit else { return s }
    var out = "", bytes = 0
    for c in s {
        bytes += String(c).utf8.count
        if bytes > limit { break }
        out.append(c)
    }
    return out
}

/// One element of a list that may not be readable, so that it does not fail the list around it.
private struct Readable<T: Decodable & Sendable>: Decodable, Sendable {
    var value: T?
    init(from decoder: Decoder) throws { value = try? T(from: decoder) }
}

private func requiredID<K: CodingKey>(_ c: KeyedDecodingContainer<K>, _ key: K) throws -> String {
    let id = try c.decode(String.self, forKey: key)
    // A cut id would name nothing.
    guard !id.isEmpty, id.utf8.count <= UpdatesLimits.text else {
        throw DecodingError.dataCorruptedError(forKey: key, in: c, debugDescription: "no usable id")
    }
    return id
}

/// How an app stands after a check. A word this app does not know is `failed`: it was not checked.
public enum UpdateState: String, Sendable, CaseIterable {
    // In the order of the groups on the page.
    case newer, ownUpdater = "own-updater", newerInApp = "newer-in-app", needsNewerMacOS = "needs-newer-macos"
    case notForThisMac = "not-for-this-mac", failed, notSecure = "not-secure", current, store
    case cannotCheck = "cannot-check"
}

public struct UpdateRow: Decodable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    /// Empty when it was too long: a cut path would name another place.
    public var path: String
    public var version: String
    public var state: UpdateState
    /// The new version as it is shown.
    public var newVersion: String
    /// The new version as the engine sent it: an update must name it exactly.
    public var wireNewVersion: String
    public var size: Int64?
    /// Who signed the installed app; empty when that is not known.
    public var developer = ""
    /// The update is a major upgrade.
    public var major = false
    /// Where the newer version was found, as the engine names it; empty when it does not say.
    public var source = ""

    enum CodingKeys: String, CodingKey {
        case id, name, path, version, state, newVersion = "new_version", size, developer, major, source
    }

    public init(id: String, name: String, path: String = "", version: String = "", state: UpdateState,
                newVersion: String = "", size: Int64? = nil, developer: String = "", major: Bool = false) {
        self.id = id; self.name = name; self.path = path; self.version = version; self.state = state
        self.newVersion = newVersion; self.wireNewVersion = newVersion; self.size = size
        self.developer = developer; self.major = major
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func raw(_ k: CodingKeys) -> String { (try? c.decodeIfPresent(String.self, forKey: k)) ?? "" }
        id = try requiredID(c, .id)
        let p = raw(.path)
        path = p.utf8.count <= UpdatesLimits.path ? p : ""
        var n = DisplayText.safe(cut(raw(.name)))
        if n.trimmingCharacters(in: .whitespaces).isEmpty {
            n = DisplayText.safe(cut((path as NSString).lastPathComponent))
        }
        name = n.isEmpty ? "An app with no name" : n
        version = DisplayText.safe(cut(raw(.version)))
        let wire = raw(.newVersion)
        source = raw(.source)
        wireNewVersion = wire.utf8.count <= UpdatesLimits.text ? wire : ""
        newVersion = DisplayText.safe(cut(wire))
        state = UpdateState(rawValue: raw(.state)) ?? .failed
        // Without the version there is nothing to offer.
        if state == .newer, wireNewVersion.isEmpty { state = .failed }
        let s = (try? c.decodeIfPresent(Int64.self, forKey: .size)) ?? nil
        size = s.flatMap { $0 > 0 ? $0 : nil }
        developer = DisplayText.safe(cut(raw(.developer))).trimmingCharacters(in: .whitespaces)
        major = (try? c.decodeIfPresent(Bool.self, forKey: .major)) ?? false
    }
}

public struct UpdateList: Decodable, Sendable, Equatable {
    public var requestID: String
    public var apps: [UpdateRow]
    /// There were more apps than the engine sends.
    public var cut: Bool
    /// The rows that could not be read and are not in `apps`.
    public var dropped = 0

    enum CodingKeys: String, CodingKey { case requestID = "request_id", apps, cut }

    public init(requestID: String, apps: [UpdateRow] = [], cut: Bool = false) {
        self.requestID = requestID; self.apps = apps; self.cut = cut
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        // A list without its apps is no answer: "all up to date" must not come of it.
        let all = try c.decode([Readable<UpdateRow>].self, forKey: .apps)
        let read = all.compactMap(\.value)
        // Two rows with one id: Preen cannot say which an update would change, so neither is shown.
        let twice = Set(Dictionary(grouping: read, by: \.id).filter { $0.value.count > 1 }.keys)
        apps = Array(read.filter { !twice.contains($0.id) }.prefix(UpdatesLimits.rows))
        dropped = all.count - apps.count
        cut = (try? c.decodeIfPresent(Bool.self, forKey: .cut)) ?? false
    }
}

/// How far a check is.
public struct UpdatesProgress: Decodable, Sendable, Equatable {
    public var requestID: String
    public var done: Int
    public var total: Int

    enum CodingKeys: String, CodingKey { case requestID = "request_id", done, total }

    public init(requestID: String, done: Int, total: Int) {
        self.requestID = requestID; self.done = done; self.total = total
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        total = max(0, (try? c.decode(Int.self, forKey: .total)) ?? 0)
        done = min(total, max(0, (try? c.decode(Int.self, forKey: .done)) ?? 0))
    }
}

/// The step of a running update. A word this app does not know is `unknown`.
public enum UpdateStep: String, Sendable { case download, check, quit, replace, waiting, unknown }

public struct UpdateProgress: Decodable, Sendable, Equatable {
    public var requestID: String
    public var id: String
    public var step: UpdateStep
    public var done: Int64
    public var total: Int64

    enum CodingKeys: String, CodingKey { case requestID = "request_id", id, step, done, total }

    public init(requestID: String, id: String, step: UpdateStep, done: Int64 = 0, total: Int64 = 0) {
        self.requestID = requestID; self.id = id; self.step = step; self.done = done; self.total = total
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        id = try requiredID(c, .id)
        step = UpdateStep(rawValue: (try? c.decode(String.self, forKey: .step)) ?? "") ?? .unknown
        total = max(0, (try? c.decode(Int64.self, forKey: .total)) ?? 0)
        done = min(total, max(0, (try? c.decode(Int64.self, forKey: .done)) ?? 0))
    }
}

public struct UpdateDone: Decodable, Sendable, Equatable {
    /// A word this app does not know is `unknown`: nothing says the app is as it was.
    public enum State: String, Sendable { case installed, unchanged, unknown }

    public var requestID: String
    public var id: String
    public var state: State
    public var reason: String
    public var version: String
    public var inTrash: Bool
    public var ran: Bool
    public var reopened: Bool
    public var noKey: Bool
    /// Preen closed the app and could not write in its log that it opened it again.
    public var unnoted: Bool

    enum CodingKeys: String, CodingKey {
        case requestID = "request_id", id, state, reason, version, inTrash = "in_trash", ran, reopened, noKey = "no_key"
        case unnoted
    }

    public init(requestID: String = "", id: String, state: State, reason: String = "", version: String = "",
                inTrash: Bool = false, ran: Bool = false, reopened: Bool = false, noKey: Bool = false,
                unnoted: Bool = false) {
        self.requestID = requestID; self.id = id; self.state = state; self.reason = reason; self.version = version
        self.inTrash = inTrash; self.ran = ran; self.reopened = reopened; self.noKey = noKey
        self.unnoted = unnoted
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func flag(_ k: CodingKeys) -> Bool { (try? c.decodeIfPresent(Bool.self, forKey: k)) ?? false }
        requestID = try c.decode(String.self, forKey: .requestID)
        id = try requiredID(c, .id)
        state = State(rawValue: (try? c.decode(String.self, forKey: .state)) ?? "") ?? .unknown
        reason = cut((try? c.decodeIfPresent(String.self, forKey: .reason)) ?? "")
        version = DisplayText.safe(cut((try? c.decodeIfPresent(String.self, forKey: .version)) ?? ""))
        inTrash = flag(.inTrash); ran = flag(.ran); reopened = flag(.reopened); noKey = flag(.noKey)
        unnoted = flag(.unnoted)
    }
}

/// A work folder an earlier update left.
public struct UpdateLeftover: Decodable, Sendable, Equatable {
    public var requestID: String
    public var path: String
    public var name: String

    enum CodingKeys: String, CodingKey { case requestID = "request_id", path, name }

    public init(requestID: String = "", path: String, name: String) {
        self.requestID = requestID; self.path = path; self.name = name
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        let p = try c.decode(String.self, forKey: .path)
        guard !p.isEmpty, p.utf8.count <= UpdatesLimits.path else {
            throw DecodingError.dataCorruptedError(forKey: .path, in: c, debugDescription: "no usable path")
        }
        path = p
        name = DisplayText.safe(cut((try? c.decodeIfPresent(String.self, forKey: .name)) ?? ""))
    }
}
