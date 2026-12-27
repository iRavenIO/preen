import Foundation

/// What the helper says about the monitor (`monitor_status`).
public struct MonitorStatus: Equatable, Sendable {
    /// What the monitor last said of itself. `none` before it said anything.
    public enum Report: String, Sendable, Decodable {
        case none = ""
        case on
        case needsAccess = "needs-access"
        case fault
    }

    public let connected: Bool
    public let build: String
    public let state: Report
    /// Times macOS dropped events, and files that were not checked, since the monitor connected.
    public let gaps: UInt64
    public let missed: UInt64
    public let foundSeq: UInt64

    public init(connected: Bool, build: String = "", state: Report = .none, gaps: UInt64 = 0, missed: UInt64 = 0,
                foundSeq: UInt64 = 0) {
        self.connected = connected; self.build = build; self.state = state
        self.gaps = gaps; self.missed = missed; self.foundSeq = foundSeq
    }

    /// Every change that was not checked, whichever way it was lost.
    public var unchecked: UInt64 {
        let (sum, over) = gaps.addingReportingOverflow(missed)
        return over ? .max : sum
    }
}

/// The answer to the question about the monitor.
public enum MonitorAnswer: Equatable, Sendable {
    case status(MonitorStatus)
    /// This helper has no monitor service.
    case noService
    /// No usable answer.
    case failed
}

/// One entry of `monitor_found`, as the helper sends it. Times are Unix seconds, 0 for never.
public struct MonitorFoundEntry: Equatable, Sendable, Decodable {
    public var id, path, family, group, severity, source, description, sha256: String
    public var held, kept, keptLasts: Bool
    public var found, lastStopped: Int64
    public var stopped: UInt64
    /// The program ran before its check ended.
    public var started: Bool
    /// The rule that refused it: "file", "team" or "cdhash".
    public var by: String
    /// A held file that left `path`, the place it was found at. Sent only when asked for, and only as true.
    public var moved: Bool?
    /// Where a moved file is now; nil when the helper does not know.
    public var movedTo: String?

    enum CodingKeys: String, CodingKey, CaseIterable {
        case id, path, family, group, severity, source, description, sha256, held, kept
        case keptLasts = "kept_lasts", found, lastStopped = "last_stopped", stopped, started, by, moved
        case movedTo = "moved_to"
    }
    static let optional: Set<String> = ["moved", "moved_to"]
    static let keys = Set(CodingKeys.allCases.map(\.rawValue)).subtracting(optional)
}

public enum MonitorWire {
    public static func statusRequest(id: String) -> HelperRequest {
        let object: [String: String] = ["op": "monitor_status", "id": id]
        // A dictionary of two strings always encodes.
        let data = (try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])) ?? Data()
        return HelperRequest(id: id, json: data)
    }

    private struct Status: Decodable {
        let type, id, build: String
        let connected: Bool
        let state: MonitorStatus.Report
        let gaps, missed, found_seq: UInt64
    }
    private static let statusKeys: Set<String> = ["type", "id", "connected", "build", "state", "gaps", "missed", "found_seq"]

    /// Strict: exactly the fields the helper sends, of their types, for this request. Anything else is `failed`.
    public static func decodeStatus(_ data: Data, id: String) -> MonitorAnswer {
        guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              object["id"] as? String == id else { return .failed }
        switch object["type"] as? String {
        case "monitor_status":
            guard Set(object.keys) == statusKeys, let s = try? JSONDecoder().decode(Status.self, from: data) else { return .failed }
            return .status(MonitorStatus(connected: s.connected, build: s.build, state: s.state, gaps: s.gaps,
                                         missed: s.missed, foundSeq: s.found_seq))
        case "error":
            guard let error = try? JSONDecoder().decode(HelperError.self, from: data) else { return .failed }
            // A helper from before the monitor does not know the operation at all.
            let old = error.code == "bad-request" && error.message == "unknown op"
            return error.code == "unsupported" || old ? .noService : .failed
        default:
            return .failed
        }
    }

    private static func request(_ object: [String: String], id: String) -> HelperRequest {
        // A dictionary of strings always encodes.
        let data = (try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])) ?? Data()
        return HelperRequest(id: id, json: data)
    }
    /// With `moved` the helper gives the held files that left their path too.
    public static func foundRequest(id: String, moved: Bool = false) -> HelperRequest {
        guard moved else { return request(["op": "monitor_found", "id": id], id: id) }
        let object: [String: Any] = ["op": "monitor_found", "id": id, "moved": true]
        let data = (try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys])) ?? Data()
        var asked = HelperRequest(id: id, json: data)
        asked.unnamedRefusal = true
        return asked
    }
    /// Takes a moved file off the list.
    public static func forgetRequest(id: String, finding: String) -> HelperRequest {
        request(["op": "monitor_forget", "id": id, "finding": finding], id: id)
    }
    /// A helper from before moved files refuses the field: it is asked again without it.
    public static func refusesRequest(_ data: Data, id: String) -> Bool {
        guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              ["", id].contains(object["id"] as? String ?? ""), object["type"] as? String == "error" else { return false }
        return object["code"] as? String == "bad-request"
    }
    /// Names what the person was shown: the helper refuses when the entry is not that any more.
    public static func keepRequest(id: String, finding: String, sha256: String, group: String) -> HelperRequest {
        request(["op": "monitor_keep", "id": id, "finding": finding, "sha256": sha256, "group": group], id: id)
    }
    public static func unkeepRequest(id: String, finding: String) -> HelperRequest {
        request(["op": "monitor_unkeep", "id": id, "finding": finding], id: id)
    }

    private struct Found: Decodable {
        let type, id: String
        let seq, more: UInt64
        let items: [MonitorFoundEntry]
    }

    /// Strict: every field of every entry, and no other. Nil for anything else.
    public static func decodeFound(_ data: Data, id: String) -> (seq: UInt64, more: UInt64, entries: [MonitorFoundEntry])? {
        guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              Set(object.keys) == ["type", "id", "seq", "items", "more"],
              let items = object["items"] as? [[String: Any]],
              items.allSatisfy({ Set($0.keys).subtracting(MonitorFoundEntry.optional) == MonitorFoundEntry.keys }),
              let found = try? JSONDecoder().decode(Found.self, from: data),
              found.type == "monitor_found", found.id == id,
              found.items.allSatisfy({ !$0.id.isEmpty && $0.path.hasPrefix("/") && $0.moved != false
                      && ($0.movedTo.map { $0.hasPrefix("/") } ?? true) && ($0.movedTo == nil || $0.moved == true) }) else { return nil }
        return (found.seq, found.more, found.items)
    }

    /// The answer to a keep, an unkeep or a forget.
    public enum Change: Equatable, Sendable { case done, unknownFinding, changed, failed }

    public static func decodeChange(_ data: Data, id: String) -> Change {
        guard let object = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
              object["id"] as? String == id else { return .failed }
        if object["type"] as? String == "ok" { return Set(object.keys) == ["type", "id"] ? .done : .failed }
        switch object["code"] as? String {
        case "unknown-finding": return .unknownFinding
        case "changed": return .changed
        default: return .failed
        }
    }

    /// Asks over the connection the helper's other requests use.
    public static func status(_ client: any HelperClient, id: String, timeout: Duration) async -> MonitorAnswer {
        switch await client.send(statusRequest(id: id), timeout: timeout) {
        case .success(let reply): return decodeStatus(reply.reply, id: id)
        case .failure: return .failed
        }
    }
}
