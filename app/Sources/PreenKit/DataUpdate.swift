import Foundation

/// The newer data files: what the engine says, what a server gives, and the
/// words for a failure. Nothing here opens a connection.

/// The answer of `data_state`: the kinds in use and the folder for new files.
public struct DataState: Codable, Sendable, Equatable {
    public struct Kind: Codable, Sendable, Equatable {
        public var kind: String
        public var version: Int64?
        /// The day of the data in use, `2026-12-24`. Nil when none is loaded.
        public var date: String?
        /// "built-in", "update" or "none". Nil from an older engine.
        public var source: String?
        public init(kind: String, version: Int64? = nil, date: String? = nil, source: String? = nil) {
            self.kind = kind; self.version = version; self.date = date; self.source = source
        }
    }

    public var requestID: String
    /// Empty when the folder cannot be used.
    public var incoming: String
    public var kinds: [Kind]
    enum CodingKeys: String, CodingKey { case requestID = "request_id", incoming, kinds }

    public init(requestID: String = "", incoming: String, kinds: [Kind]) {
        self.requestID = requestID; self.incoming = incoming; self.kinds = kinds
    }
}

/// One newer file of the server's index.
public struct DataIndexEntry: Codable, Sendable, Equatable {
    public var kind: String
    public var version: Int64
    public var file: String
    public var size: Int64
    public init(kind: String, version: Int64, file: String, size: Int64) {
        self.kind = kind; self.version = version; self.file = file; self.size = size
    }

    /// The largest file an index may name, as `core/dataindex` says.
    public static let maxSize: Int64 = 257 << 20

    /// A plain name with no path in it, and a size that can be. The engine checked both;
    /// the app builds a path from the name, so it looks again.
    public var isUsable: Bool {
        size > 0 && size <= Self.maxSize
            && file.wholeMatch(of: /[A-Za-z0-9][A-Za-z0-9._\-]{0,127}/) != nil
    }
}

public struct DataIndexEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var newer: [DataIndexEntry]
    enum CodingKeys: String, CodingKey { case requestID = "request_id", newer }
}

public struct DataInstallEvent: Codable, Sendable, Equatable {
    public var requestID: String
    public var kind: String
    public var version: Int64
    enum CodingKeys: String, CodingKey { case requestID = "request_id", kind, version }
}

public struct DataClearEvent: Codable, Sendable, Equatable {
    public var requestID: String
    enum CodingKeys: String, CodingKey { case requestID = "request_id" }
}

/// What the updates ask the engine. `EngineClient` is the one in the app.
public protocol DataEngine: Sendable {
    func dataState() async throws -> DataState
    func dataIndex(_ index: String) async throws -> [DataIndexEntry]
    func dataInstall(kind: String, file: String) async throws
    /// Empties the folder for new files. The app changes no file itself.
    func dataClear() async throws
}

extension EngineClient: DataEngine {}

/// Where newer files come from.
public protocol DataSource: Sendable {
    /// `index.json`, at most `DataSources.maxIndex` bytes.
    func index() async throws -> Data
    /// Writes one file to `to`, which does not exist yet, and stops above `size`.
    func fetch(file: String, size: Int64, to: URL) async throws
}

public enum DataSources {
    public static let maxIndex = 64 << 10
}

/// What a source refuses besides the problems of the account.
public enum DataFetchProblem: Error, Sendable, Equatable {
    case tooLarge, notThere, tooSlow
}

/// The helper's side of one new file.
public protocol HelperDataInstalling: Sendable {
    /// Whether a file can be sent now: installed, approved, takes new data, and
    /// the person is an administrator. Nothing is fetched for it otherwise.
    func ready() async -> Bool
    /// Sends the file to the root helper. Throws `HelperDataProblem`.
    func install(kind: String, file: URL) async throws
}

public enum HelperDataProblem: Error, Sendable, Equatable {
    /// No helper is installed: nothing reads the data as root.
    case notInstalled
    /// It does not answer, or does not take new data.
    case unavailable
    case busy
    /// The helper's word for the refusal.
    case refused(String)
}

public enum DataUpdateText {
    /// The kinds root reads too.
    public static func rootReads(_ kind: String) -> Bool {
        kind.hasPrefix("blocklist-") || ["geocity", "geoip", "geomap", "geoshapes", "malware"].contains(kind)
    }

    /// The kinds an older helper does not take yet. Its refusal is not an error.
    static let newToHelper: Set<String> = ["geoip", "geomap", "geoshapes"]

    private static let kinds: [String: (name: String, purpose: String)] = [
        "malware": ("Malware rules", "Finds known malware in your files."),
        "agent-rules": ("Agent rules", "Finds risky steps in the files of AI agents."),
        "geoip": ("Countries of addresses", "Shows the country of each connection, and lets a rule block a country."),
        "geomap": ("World map", "Draws the map of the Network page."),
        "geoshapes": ("Country outlines", "Marks blocked countries on the map."),
        "geocity": ("Cities of addresses", "Shows the city of each connection."),
        "blocklist-malware": ("Malware sites", "The firewall blocks sites that spread malware."),
        "blocklist-phishing": ("Phishing sites", "The firewall blocks sites that steal passwords."),
        "blocklist-cryptomining": ("Cryptomining sites", "The firewall blocks sites that mine coins on your Mac."),
        "blocklist-trackers": ("Trackers", "The firewall blocks sites that follow you."),
        "blocklist-adult": ("Adult sites", "The firewall blocks adult sites."),
        "blocklist-gambling": ("Gambling sites", "The firewall blocks gambling sites."),
        "blocklist-social": ("Social media sites", "The firewall blocks social media."),
        "blocklist-fakenews": ("Fake news sites", "The firewall blocks sites known for false news."),
    ]

    public static func name(of kind: String) -> String {
        kinds[kind]?.name ?? kind.replacingOccurrences(of: "-", with: " ")
    }

    public static func purpose(of kind: String) -> String {
        kinds[kind]?.purpose ?? "More data for Preen."
    }

    public static let failed = "The update could not be installed"
    public static let damaged = "The file is damaged"
    public static let unsafeFolder = "The update folder is not safe"
    public static let helperBehind = "The helper has older data"
    public static let helperWaits = "Preen's helper gets this when it is installed."
    public static let helperOld = "Preen's helper gets this when it is updated."
    public static let tooSlow = "The download took too long"
    public static let helperBusy = "The helper is busy. Preen tries again later."
    public static let wrongSize = "The file is not the size the server named"
    public static let notThere = "The server has no newer data yet"

    /// The engine's and the helper's words for a failure.
    public static func words(code: String) -> String {
        switch code {
        case "unsafe-place": unsafeFolder
        case "bad-signature": "The file is not signed by Preen"
        case "too-new": "Update Preen to get this data"
        case "not-newer": "The data is up to date"
        case "bad-format", "too-large", "bad-entry": damaged
        default: failed
        }
    }
}
