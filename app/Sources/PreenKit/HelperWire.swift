import Foundation

/// The messages of the root helper, as the Go side sends them. One message is one JSON
/// object. This file holds no system call: it only reads and writes JSON.
public enum HelperWire {
    /// The protocol version this app speaks.
    public static let protocolVersion = 1

    /// The longest `id` the helper takes.
    public static let maxIDLength = 64

    /// The request `hello`. It has no field but its `id`: no path, no command and
    /// no user id exist in a request.
    public static func helloRequest(id: String) -> HelperRequest {
        let object: [String: String] = ["op": "hello", "id": id]
        // A dictionary of two strings always encodes.
        let data = (try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])) ?? Data()
        return HelperRequest(id: id, json: data)
    }

    /// The `id` and `type` of a message, or nil when it is not a JSON object.
    public static func head(_ data: Data) -> (id: String?, type: String?)? {
        guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return nil }
        return (object["id"] as? String, object["type"] as? String)
    }

    /// Whether `data` is the reply to `request`. XPC hands each reply to the message it answers, so one without
    /// an id belongs to that request.
    public static func isReply(_ data: Data, to request: HelperRequest) -> Bool {
        guard let head = head(data), let type = head.type else { return false }
        if head.id == request.id { return true }
        return request.unnamedRefusal && type == "error" && (head.id ?? "").isEmpty
            && (try? JSONDecoder().decode(HelperError.self, from: data))?.code == "bad-request"
    }

    /// What one reply to a request is.
    public enum Reply: Equatable, Sendable {
        case hello(HelperHello)
        case error(HelperError)
    }

    /// Reads the reply of `hello`: either the hello or an error.
    public static func decodeHelloReply(_ data: Data) -> Reply? {
        guard let h = head(data), let type = h.type else { return nil }
        let decoder = JSONDecoder()
        switch type {
        case "hello":
            guard let hello = try? decoder.decode(HelperHello.self, from: data) else { return nil }
            return .hello(hello)
        case "error":
            guard let error = try? decoder.decode(HelperError.self, from: data) else { return nil }
            return .error(error)
        default:
            return nil
        }
    }
}

/// One request: its `id` and its JSON bytes.
public struct HelperRequest: Equatable, Sendable {
    public let id: String
    public let json: Data
    /// A refusal without an id may answer this one: an older helper cannot decode a request with a field it
    /// does not know, so it cannot name it either.
    public var unnamedRefusal = false
    public init(id: String, json: Data) { self.id = id; self.json = json }
}

/// What came back: the events of the request, then its one reply, as JSON bytes.
public struct HelperReply: Equatable, Sendable {
    public let events: [Data]
    public let reply: Data
    public init(events: [Data], reply: Data) { self.events = events; self.reply = reply }
}

/// A failure of the connection, not an answer of the helper.
public enum HelperFailure: Error, Equatable, Sendable {
    /// No reply within the time.
    case timedOut
    /// The connection broke or was refused (a peer that fails the requirement is dropped).
    case connection(String)
    /// This app has no team in its signature, so no requirement can be made.
    case noTeam
    /// The reply is not what the protocol says.
    case badReply
}

/// The answer to `hello`.
public struct HelperHello: Equatable, Sendable, Decodable {
    public struct Person: Equatable, Sendable, Decodable {
        public let uid: UInt32
        public let admin: Bool
        public init(uid: UInt32, admin: Bool) { self.uid = uid; self.admin = admin }
    }

    /// What the helper could open of two folders that Full Disk Access guards.
    public struct Access: Equatable, Sendable, Decodable {
        public let trash: String
        public let tcc: String
        public init(trash: String, tcc: String) { self.trash = trash; self.tcc = tcc }
    }

    public let protocolVersion: Int
    public let build: String
    public let bundle: String
    public let floor: String
    /// `ok` or `older-than-before`.
    public let status: String
    public let person: Person
    public let access: Access

    public init(protocolVersion: Int = HelperWire.protocolVersion, build: String, bundle: String, floor: String = "00000000",
                status: String = "ok", person: Person = Person(uid: 501, admin: true),
                access: Access = Access(trash: "unknown", tcc: "unknown")) {
        self.protocolVersion = protocolVersion; self.build = build; self.bundle = bundle; self.floor = floor
        self.status = status; self.person = person; self.access = access
    }

    private enum CodingKeys: String, CodingKey {
        case protocolVersion = "protocol", build, bundle, floor, status, person, access
    }
}

/// An error reply: `{"id", "type":"error", "code", "message"}`.
public struct HelperError: Equatable, Sendable, Decodable {
    public let code: String
    public let message: String
    public init(code: String, message: String) { self.code = code; self.message = message }
}
