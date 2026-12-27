import Foundation

/// A server that answered, and not with its settings.
public enum ServerFactsProblem: Error, Sendable, Equatable { case missing, unreadable }

/// What `app.json` of a server says, format 1.
public struct ServerFacts: Sendable, Equatable {
    public static let maxSize = 4 << 10
    static let keyPrefix = "serverFacts:"

    public var client: String
    /// Empty: the server has no data.
    public var space: String

    public init(client: String, space: String) {
        self.client = client; self.space = space
    }

    /// Nil for anything else than format 1 with a client. Unknown fields are left out.
    public static func parse(_ data: Data) -> ServerFacts? {
        guard data.count <= maxSize,
              let top = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any],
              (top["format"] as? NSNumber)?.stringValue == "1",
              let client = top["client"] as? String, !client.isEmpty, isWord(client) else { return nil }
        let space = top["space"] ?? ""
        guard let space = space as? String, space.isEmpty || isWord(space) else { return nil }
        return ServerFacts(client: client, space: space)
    }

    /// The space becomes part of a path, so it has no separator.
    static func isWord(_ text: String) -> Bool {
        text.wholeMatch(of: /[A-Za-z0-9_\-][A-Za-z0-9_\-.:]{0,127}/) != nil
    }

    /// The last good answer of this address.
    public static func kept(for address: URL, in store: PreferenceStore) -> ServerFacts? {
        store.string(forKey: keyPrefix + address.absoluteString).flatMap { parse(Data($0.utf8)) }
    }

    public func keep(for address: URL, in store: PreferenceStore) {
        let object: [String: Any] = ["format": 1, "client": client, "space": space]
        guard let data = try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys]) else { return }
        store.set(String(decoding: data, as: UTF8.self), forKey: Self.keyPrefix + address.absoluteString)
    }
}
