import Foundation

// The extensions of apps and browsers on the wire: `extensions_list` and `extension_set` of the engine. The window
// sends an id of the newest list and on or off; no identifier, path or command leaves it.

/// The id of the engine's module of plug-ins in folders.
public let extensionsModuleID = "extensions"

/// The capability of an engine that lists the extensions of apps and browsers.
public let extensionsCapability = "extensions-list"

public enum ExtensionsLimits {
    public static let rows = 1000
    static let text = 500
    static let path = 1100
    static let note = 2000
}

private func bad(_ why: String) -> DecodingError {
    .dataCorrupted(.init(codingPath: [], debugDescription: why))
}

/// The first characters of `s` that fit in `limit` bytes. A long name never costs the person the list.
private func cut(_ s: String, _ limit: Int = ExtensionsLimits.text) -> String {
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

/// The state of an extension as the system gave it. `default` is one the person never chose about. A word this app
/// does not know is `unknown`.
public enum ExtensionState: String, Sendable { case on, off, notSet = "default", unknown }

public struct ExtensionRow: Decodable, Sendable, Equatable, Identifiable {
    public var id: String
    /// `quick-look`, `finder`, `share` or `browser`. A later engine may send more.
    public var kind: String
    public var name: String
    public var version: String
    public var developer: String
    /// The path of the outermost app, or empty. It names a place to show, nothing else.
    public var app: String
    public var browser: String
    public var profile: String
    public var state: ExtensionState
    public var canSwitch: Bool
    /// `malware`, `adware`, `pup` or empty.
    public var flag: String

    public var isBrowser: Bool { kind == "browser" }

    enum CodingKeys: String, CodingKey {
        case id, kind, name, version, developer, app, browser, profile, state, canSwitch = "can_switch", flag
    }

    public init(id: String, kind: String, name: String = "", version: String = "", developer: String = "",
                app: String = "", browser: String = "", profile: String = "", state: ExtensionState = .on,
                canSwitch: Bool = false, flag: String = "") {
        self.id = id; self.kind = kind; self.name = name; self.version = version; self.developer = developer
        self.app = app; self.browser = browser; self.profile = profile; self.state = state
        self.canSwitch = canSwitch; self.flag = flag
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func raw(_ k: CodingKeys) throws -> String { try c.decodeIfPresent(String.self, forKey: k) ?? "" }
        func text(_ k: CodingKeys) throws -> String { DisplayText.safe(cut(try raw(k))) }
        id = try c.decode(String.self, forKey: .id)
        // A cut id would name nothing.
        guard !id.isEmpty, id.utf8.count <= ExtensionsLimits.text else { throw bad("an extension has no usable id") }
        kind = cut(try raw(.kind))
        name = try text(.name)
        version = try text(.version)
        developer = try text(.developer)
        // A cut path would name another place.
        let path = try raw(.app)
        app = path.utf8.count <= ExtensionsLimits.path ? path : ""
        browser = try text(.browser)
        profile = try text(.profile)
        state = ExtensionState(rawValue: try raw(.state)) ?? .unknown
        canSwitch = try c.decodeIfPresent(Bool.self, forKey: .canSwitch) ?? false
        flag = cut(try raw(.flag))
    }
}

public struct ExtensionList: Decodable, Sendable, Equatable {
    public var requestID: String
    public var extensions: [ExtensionRow]
    /// What could not be read, in the engine's words, or empty.
    public var note: String
    /// The rows that could not be read and are not in `extensions`.
    public var dropped = 0

    enum CodingKeys: String, CodingKey { case requestID = "request_id", extensions, note }

    public init(requestID: String, extensions: [ExtensionRow] = [], note: String = "") {
        self.requestID = requestID; self.extensions = extensions; self.note = note
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        let all = try c.decodeIfPresent([Readable<ExtensionRow>].self, forKey: .extensions) ?? []
        let read = all.compactMap(\.value)
        // Two rows with one id: Preen cannot say which a switch would change, so neither is shown.
        let twice = Set(Dictionary(grouping: read, by: \.id).filter { $0.value.count > 1 }.keys)
        extensions = Array(read.filter { !twice.contains($0.id) }.prefix(ExtensionsLimits.rows))
        dropped = all.count - extensions.count
        note = DisplayText.safe(cut(try c.decodeIfPresent(String.self, forKey: .note) ?? "", ExtensionsLimits.note))
    }
}

public struct ExtensionSetDone: Decodable, Sendable, Equatable {
    public var requestID: String
    public var item: String
    /// The state read again, which may not be the one asked for.
    public var state: ExtensionState

    enum CodingKeys: String, CodingKey { case requestID = "request_id", item, state }

    public init(requestID: String, item: String, state: ExtensionState) {
        self.requestID = requestID; self.item = item; self.state = state
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        item = cut(try c.decode(String.self, forKey: .item))
        state = ExtensionState(rawValue: (try? c.decode(String.self, forKey: .state)) ?? "") ?? .unknown
    }
}
