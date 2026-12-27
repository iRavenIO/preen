import Foundation

/// Which held files to announce. Each id is announced once in a run of the app, and once more when it turns out
/// that it had started. What the first reading holds gives one notice in all for each of the two kinds. An id
/// that is not announced counts as seen. Only held files are announced.
public struct MonitorFoundNotices: Sendable {
    /// More new files than this in one reading give one notice with the number.
    static let single = 3

    private var seen: Set<String> = []
    private var seenStarted: Set<String> = []
    private var primed = false

    public init() {}

    /// The bodies of the notices to post for the list as it is now.
    public mutating func take(_ items: [MonitorFoundItem], enabled: Bool, pageInFront: Bool) -> [String] {
        let started = items.filter { $0.started && !seenStarted.contains($0.id) }
        let stopped = items.filter { $0.held && !$0.started && !seen.contains($0.id) }
        seenStarted.formUnion(started.map(\.id))
        seen.formUnion((started + stopped).map(\.id))
        let first = !primed
        primed = true
        guard enabled, !pageInFront else { return [] }
        func bodies(_ fresh: [MonitorFoundItem], all: (Int) -> String, one: (String, String) -> String) -> [String] {
            if fresh.count > Self.single || (first && fresh.count > 1) { return [all(fresh.count)] }
            return fresh.map { one($0.name, $0.family) }
        }
        return bodies(started, all: MonitorText.startedNotice, one: MonitorText.started)
            + bodies(stopped, all: MonitorText.stoppedCount, one: MonitorText.stopped)
    }
}
