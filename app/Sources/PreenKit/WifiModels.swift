import Foundation

// The remembered Wi-Fi networks on the wire: `wifi_list` and `wifi_forget` of the engine. A name was chosen by a
// stranger. The engine sends it as text that is safe to show, and the app sends back ids only, never a name.

/// The capability of an engine that lists and forgets networks.
public let wifiNetworksCapability = "wifi-networks"

public enum WifiLimits {
    public static let networks = 1000
    /// The most networks one request may forget.
    public static let pick = 100
    /// The engine shows at most 128 characters, each written as an escape in the worst case.
    static let name = 4096
    static let text = 500
}

private func bad(_ why: String) -> DecodingError {
    .dataCorrupted(.init(codingPath: [], debugDescription: why))
}

private func short(_ s: String, _ limit: Int) throws -> String {
    guard s.utf8.count <= limit else { throw bad("a text of a network is too long") }
    return s
}

public struct WifiNetwork: Decodable, Sendable, Equatable, Identifiable {
    /// Whether this Mac is on the network. Newer versions of macOS hide it.
    public enum Current: String, Decodable, Sendable { case yes, no, unknown }

    public var id: String
    public var name: String
    public var selectable: Bool
    public var reason: String
    public var current: Current

    enum CodingKeys: String, CodingKey { case id, name, selectable, reason, current }

    public init(id: String, name: String, selectable: Bool = true, reason: String = "", current: Current = .unknown) {
        self.id = id; self.name = name; self.selectable = selectable; self.reason = reason; self.current = current
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try short(c.decode(String.self, forKey: .id), WifiLimits.text)
        name = DisplayText.safe(try short(c.decode(String.self, forKey: .name), WifiLimits.name))
        reason = DisplayText.safe(try short(c.decode(String.self, forKey: .reason), WifiLimits.text))
        current = try c.decode(Current.self, forKey: .current)
        // The network in use is never picked, also when an engine says so.
        selectable = try c.decode(Bool.self, forKey: .selectable) && current != .yes
        guard !id.isEmpty else { throw bad("a network has no id") }
    }
}

public struct WifiList: Decodable, Sendable, Equatable {
    public var requestID: String
    public var networks: [WifiNetwork]
    public var note: String
    /// Empty when this Mac has no Wi-Fi.
    public var device: String

    enum CodingKeys: String, CodingKey { case requestID = "request_id", device, networks, note }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        networks = try c.decode([WifiNetwork].self, forKey: .networks)
        note = DisplayText.safe(try short(c.decode(String.self, forKey: .note), WifiLimits.text))
        device = try short(c.decode(String.self, forKey: .device), WifiLimits.text)
        guard networks.count <= WifiLimits.networks, Set(networks.map(\.id)).count == networks.count else {
            throw bad("the list of networks is too long or names one twice")
        }
    }
}

public struct WifiForgetDone: Decodable, Sendable, Equatable {
    public struct Row: Decodable, Sendable, Equatable, Identifiable {
        public enum State: String, Decodable, Sendable {
            case gone, stillThere = "still_there", notListed = "not_listed", inUse = "in_use", unknown
        }
        public var id: String
        public var name: String
        public var state: State
        public var message: String

        enum CodingKeys: String, CodingKey { case id, name, state, message }

        public init(id: String, name: String, state: State, message: String) {
            self.id = id; self.name = name; self.state = state; self.message = message
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            id = try short(c.decode(String.self, forKey: .id), WifiLimits.text)
            name = DisplayText.safe(try short(c.decode(String.self, forKey: .name), WifiLimits.name))
            state = try c.decode(State.self, forKey: .state)
            message = DisplayText.safe(try short(c.decode(String.self, forKey: .message), WifiLimits.text))
        }
    }

    public var requestID: String
    public var results: [Row]

    enum CodingKeys: String, CodingKey { case requestID = "request_id", results }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        results = try c.decode([Row].self, forKey: .results)
        guard results.count <= WifiLimits.pick else { throw bad("too many results of networks") }
    }
}
