import Foundation

/// The events that wait for the helper. Nothing here ever blocks: what does not fit is dropped and counted.
struct FollowQueue {
    static let perSecond = 2000
    static let maxWaiting = 10_000
    static let maxBatch = 500
    /// The helper refuses a larger message.
    static let maxBytes = monitorMaxMessage

    private struct Same: Hashable {
        var key: ProcKey
        var path: String
    }

    private var events: [FollowEvent] = []
    // The last file event of each program and path, by its number in the whole run.
    private var joinable: [Same: Int] = [:]
    private var taken = 0
    private var second: UInt64 = 0
    private var inSecond = 0
    private(set) var dropped: UInt64 = 0

    var count: Int { events.count }

    mutating func drop(_ n: UInt64) {
        let (sum, over) = dropped.addingReportingOverflow(n)
        dropped = over ? .max : sum
    }

    /// Takes the count of what was lost; give it back with `drop` when it did not arrive.
    mutating func takeDropped() -> UInt64 {
        defer { dropped = 0 }
        return dropped
    }

    /// The same file event of one program on one path in one second is one, with a count. Only the last one
    /// of that path is joined, so that the order of what happened stays: create, delete, create ends in a create.
    mutating func add(_ event: FollowEvent, now: UInt64) {
        var same: Same?
        if case .file(let key, let time, let op, let path, let to, _) = event {
            let s = Same(key: key, path: path)
            if let place = joinable[s], place >= taken,
                case .file(let k, let t, let o, let p, let d, let n) = events[place - taken],
                o == op, d == to, t / 1_000_000_000 == time / 1_000_000_000
            {
                events[place - taken] = .file(k, time: t, op: o, path: p, to: d, count: min(n + 1, 1_000_000))
                return
            }
            same = s
        }
        let current = now / 1_000_000_000
        if current != second {
            second = current
            inSecond = 0
        }
        guard inSecond < Self.perSecond, events.count < Self.maxWaiting else { return drop(1) }
        inSecond += 1
        if let same {
            joinable[same] = taken + events.count
            // A move changes the new name as well.
            if case .file(let key, _, _, _, let to?, _) = event { joinable[Same(key: key, path: to)] = nil }
        }
        events.append(event)
    }

    /// The next batch, at most 500 events that fit in one message with `overhead` bytes around them.
    /// An event too large for any message is dropped.
    mutating func batch(overhead: Int = 256) -> [[UInt8]] {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.sortedKeys, .withoutEscapingSlashes]
        var out: [[UInt8]] = []
        var size = overhead
        var used = 0
        while used < events.count, out.count < Self.maxBatch {
            guard let data = try? encoder.encode(events[used]), data.count + overhead < Self.maxBytes else {
                used += 1
                drop(1)
                continue
            }
            if size + data.count + 1 > Self.maxBytes { break }
            size += data.count + 1
            out.append([UInt8](data))
            used += 1
        }
        events.removeFirst(used)
        taken += used
        if events.isEmpty { joinable = [:] } else { joinable = joinable.filter { $0.value >= taken } }
        return out
    }

    mutating func removeAll() {
        taken += events.count
        events = []
        joinable = [:]
        dropped = 0
    }
}
