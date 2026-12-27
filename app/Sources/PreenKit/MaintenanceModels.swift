import Foundation

// The maintenance tasks on the wire: `maintenance_state`, `maintenance_run` and `snapshots_delete` of the engine. A
// task is a fixed name and a snapshot is an id of the last list: the app sends no command, path, option or date.

/// The capability of an engine that runs maintenance tasks.
public let maintenanceCapability = "maintenance"

public enum MaintenanceLimits {
    public static let snapshots = 1000
    /// The most snapshots one request may delete.
    public static let pick = 50
    static let text = 500
}

public enum MaintenanceTask: String, Codable, Sendable, CaseIterable {
    case launchServices = "launch-services", dns, spotlight
}

private func bad(_ why: String) -> DecodingError {
    .dataCorrupted(.init(codingPath: [], debugDescription: why))
}

private func short(_ s: String) throws -> String {
    guard s.utf8.count <= MaintenanceLimits.text else { throw bad("a text of maintenance is too long") }
    return s
}

public struct LocalSnapshot: Decodable, Sendable, Equatable, Identifiable {
    public var id: String
    /// As macOS names it: year, month, day and time.
    public var date: String

    enum CodingKeys: String, CodingKey { case id, date }

    public init(id: String, date: String) {
        self.id = id; self.date = date
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try short(c.decode(String.self, forKey: .id))
        date = DisplayText.safe(try short(c.decode(String.self, forKey: .date)))
        guard !id.isEmpty else { throw bad("a snapshot has no id") }
    }
}

public struct MaintenanceState: Decodable, Sendable, Equatable {
    public enum Spotlight: String, Decodable, Sendable { case on, off, unknown }

    public var requestID: String
    public var spotlight: Spotlight
    public var snapshots: [LocalSnapshot]
    /// Why the snapshots could not be read, or empty.
    public var note: String

    enum CodingKeys: String, CodingKey { case requestID = "request_id", spotlight, snapshots, note }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        spotlight = try c.decode(Spotlight.self, forKey: .spotlight)
        snapshots = try c.decode([LocalSnapshot].self, forKey: .snapshots)
        note = DisplayText.safe(try short(c.decode(String.self, forKey: .note)))
        guard snapshots.count <= MaintenanceLimits.snapshots, Set(snapshots.map(\.id)).count == snapshots.count else {
            throw bad("the list of snapshots is too long or names one twice")
        }
    }
}

public struct MaintenanceDone: Decodable, Sendable, Equatable {
    /// `unknown` is a run that was cut or whose answer was lost: it is never shown as done.
    /// `partial` is Launch Services rebuilt with some apps that macOS could not read; no other task has it.
    public enum State: String, Decodable, Sendable { case done, failed, refused, unknown, partial }

    public var requestID: String
    public var task: MaintenanceTask
    public var state: State
    public var message: String

    enum CodingKeys: String, CodingKey { case requestID = "request_id", task, state, message }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        task = try c.decode(MaintenanceTask.self, forKey: .task)
        state = try c.decode(State.self, forKey: .state)
        message = DisplayText.safe(try short(c.decode(String.self, forKey: .message)))
        guard state != .partial || task == .launchServices else { throw bad("only Launch Services can be partial") }
    }
}

public struct SnapshotsDeleteDone: Decodable, Sendable, Equatable {
    public struct Row: Decodable, Sendable, Equatable, Identifiable {
        public enum State: String, Decodable, Sendable {
            case gone, stillThere = "still_there", notListed = "not_listed", unknown
        }
        public var id: String
        public var date: String
        public var state: State
        public var message: String

        enum CodingKeys: String, CodingKey { case id, date, state, message }

        init(id: String, date: String, state: State, message: String) {
            self.id = id; self.date = date; self.state = state; self.message = message
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            id = try short(c.decode(String.self, forKey: .id))
            date = DisplayText.safe(try short(c.decode(String.self, forKey: .date)))
            state = try c.decode(State.self, forKey: .state)
            message = DisplayText.safe(try short(c.decode(String.self, forKey: .message)))
        }
    }

    public var requestID: String
    public var results: [Row]

    enum CodingKeys: String, CodingKey { case requestID = "request_id", results }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestID = try c.decode(String.self, forKey: .requestID)
        results = try c.decode([Row].self, forKey: .results)
        guard results.count <= MaintenanceLimits.pick else { throw bad("too many results of snapshots") }
    }
}
