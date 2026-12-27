import Foundation

/// What the company's managed settings say. Only forced values count.
public protocol ManagedSettings: Sendable {
    /// The value of `key`, or nil when macOS does not say that it is forced.
    func forced(_ key: String) -> String?
}

public struct SystemManagedSettings: ManagedSettings {
    static let domain = "dev.koushamad.preen"
    public init() {}

    public func forced(_ key: String) -> String? {
        let app = Self.domain as CFString
        guard CFPreferencesAppValueIsForced(key as CFString, app) else { return nil }
        // A forced value of another type is still forced: it reads as empty, which no check accepts.
        return CFPreferencesCopyAppValue(key as CFString, app) as? String ?? ""
    }
}

/// The server Preen talks to: the address, the client id and the data space.
/// The app that everybody downloads talks to Preen's server alone. Only a build made for companies (`make app SERVER_CHOICE=1`)
/// lets the server be chosen: there the managed setting wins over the person's choice, which wins over the default.
public struct ServerSetting: Sendable, Equatable {
    public enum Source: Sendable, Equatable { case managed, chosen, standard }

    public static let standardAddress = "https://preen.iraven.io"
    public static let chosenKey = "server.address"
    /// Set in the Info.plist of a build for companies. The signature covers it.
    static let choiceKey = "PreenServerChoice"
    static let managedAddressKey = "ServerAddress"
    static let managedClientKey = "ServerClient"
    static let managedSpaceKey = "ServerSpace"

    /// Nil when the managed address cannot be used: then nothing connects.
    public var address: URL?
    public var source: Source
    /// Nil when `app.json` of the server is to say it.
    public var client: String?
    public var space: String?
    /// Why the managed address cannot be used.
    public var problem: String?

    public init(address: URL?, source: Source = .standard, client: String? = nil, space: String? = nil, problem: String? = nil) {
        self.address = address; self.source = source
        self.client = client; self.space = space; self.problem = problem
    }

    public var isManaged: Bool { source == .managed }
    public var host: String { address?.host() ?? "" }

    /// The address when it is https, has a host and has no user, path or query. A port is allowed.
    public static func check(_ text: String) -> URL? {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard text.count <= 2048, var parts = URLComponents(string: text),
              parts.scheme?.lowercased() == "https", let host = parts.host, !host.isEmpty,
              parts.user == nil, parts.password == nil, parts.query == nil, parts.fragment == nil,
              parts.path.isEmpty || parts.path == "/",
              parts.port.map({ (1...65535).contains($0) }) ?? true
        else { return nil }
        parts.scheme = "https"
        parts.host = host.lowercased()
        parts.path = ""
        return parts.url
    }

    /// Whether this app was built for companies.
    public static func isChoosable(_ info: [String: Any]? = Bundle.main.infoDictionary) -> Bool {
        info?[choiceKey] as? Bool == true
    }

    /// `environment` counts in a debug build only; a release build never reads it. Without `choosable` neither the managed
    /// setting nor a choice of an earlier version counts.
    public static func read(managed: ManagedSettings, store: PreferenceStore,
                            environment: [String: String] = [:], choosable: Bool = false) -> ServerSetting {
#if DEBUG
        let debug = environment
#else
        let debug: [String: String] = [:]
#endif
        let forced = { (key: String) in choosable ? managed.forced(key) : nil }
        let forcedClient = forced(managedClientKey), forcedSpace = forced(managedSpaceKey)
        // A wrong value of the company is not replaced by the server's own.
        if [forcedClient, forcedSpace].contains(where: { $0.map { !ServerFacts.isWord($0) } ?? false }) {
            return ServerSetting(address: nil, source: .managed, problem: ServerText.managedWrong)
        }
        let client = forcedClient ?? debug["PREEN_SERVER_CLIENT"]
        let space = forcedSpace ?? debug["PREEN_SERVER_SPACE"]
        if let text = forced(managedAddressKey) {
            let url = check(text)
            return ServerSetting(address: url, source: .managed, client: client, space: space,
                                 problem: url == nil ? ServerText.managedWrong : nil)
        }
        if let url = debug["PREEN_SERVER_ADDRESS"].flatMap(check) {
            return ServerSetting(address: url, source: .chosen, client: client, space: space)
        }
        if choosable, let url = store.string(forKey: chosenKey).flatMap(check) {
            return ServerSetting(address: url, source: .chosen, client: client, space: space)
        }
        return ServerSetting(address: check(standardAddress), client: client, space: space)
    }
}

public enum ServerText {
    public static let title = "Server"
    public static let address = "Server address"
    public static let use = "Use"
    public static let useStandard = "Use Preen's server"
    public static let managed = "Set by your company."
    public static let managedWrong = "Your company's server setting cannot be used."
    public static let wrongAddress = "Enter an address like https://server.example.com, with no path."
    public static let unreachable = "The server cannot be reached."
    public static let unreadable = "This server has no settings that Preen can read."
    public static let noAccount = "This server offers no account for Preen."
    public static let looking = "Looking for the server."
    public static let noData = "This server has no data for Preen."
}
