import Foundation

public let recordsMaxWaiting = 2000
public let recordsMaxBatch = 200

/// One ended or refused flow, for the history.
public struct FlowRecord: Equatable, Sendable {
    public var name: String
    public var bundleID: String?
    public var team: String?
    public var address: [UInt8]
    public var host: String?
    public var port: UInt16
    public var proto: FlowProto
    public var way: FlowWay
    public var bytesIn: UInt64
    public var bytesOut: UInt64
    public var blocked: Bool
    /// A rule id, "cut", "answer", "no-answer", "too-many" or "not-asked".
    public var by: String?
    /// Seconds since 1970, from the caller.
    public var time: Int64

    public init(
        _ facts: FlowFacts, blocked: Bool, by: String?, time: Int64, bytesIn: UInt64 = 0, bytesOut: UInt64 = 0
    ) {
        let code = facts.subject
        name = code.map { shownName($0) } ?? unknownProgramName
        bundleID = [code?.bundleID, code?.identifier].compactMap { $0 }.first(where: isBundleID)
        team = code?.validTeam
        address = facts.address
        host = facts.host
        port = facts.port
        proto = facts.proto
        way = facts.way
        self.bytesIn = bytesIn
        self.bytesOut = bytesOut
        self.blocked = blocked
        self.by = by
        self.time = time
    }
}

public struct RecordBatch: Equatable, Sendable {
    public var id: UInt64
    public var records: [FlowRecord]
    public var dropped: UInt64
}

/// The records that wait for the helper. A batch stays until the helper confirms it.
public struct FlowRecords: Sendable {
    private var queue: [FlowRecord] = []
    private var sent: RecordBatch?
    private var lastBatch: UInt64 = 0
    /// The last batch the helper called a bad request once.
    private var refusedOnce: UInt64 = 0
    public private(set) var dropped: UInt64 = 0

    public init() {}

    /// Those of a batch not yet confirmed count too.
    public var waiting: Int { queue.count + (sent?.records.count ?? 0) }

    public mutating func add(_ record: FlowRecord) {
        if waiting >= recordsMaxWaiting { return drop() }
        queue.append(record)
    }

    public mutating func drop() {
        if dropped < .max { dropped += 1 }
    }

    /// Nil while a batch is out, or with nothing to tell.
    public mutating func nextBatch() -> RecordBatch? {
        guard sent == nil, !queue.isEmpty || dropped > 0 else { return nil }
        // The envelope with the largest numbers.
        var size = FilterRequest.records(RecordBatch(id: .max, records: [], dropped: .max)).encoded().count
        var count = 0
        while count < min(queue.count, recordsMaxBatch) {
            let more = FilterRequest.size(of: queue[count]) + 1
            if size + more > filterMaxMessage { break }
            size += more
            count += 1
        }
        lastBatch += 1
        sent = RecordBatch(id: lastBatch, records: Array(queue.prefix(count)), dropped: dropped)
        queue.removeFirst(count)
        dropped = 0
        return sent
    }

    /// The batch that was not confirmed, to be sent again as it was.
    public var unconfirmed: RecordBatch? { sent }

    /// The helper's error does not name the message it refuses, so the batch is sent once more. Refused again
    /// it would hold up all that follows, so it only counts.
    public mutating func refused() {
        guard let batch = sent else { return }
        if refusedOnce != batch.id {
            refusedOnce = batch.id
            return
        }
        sent = nil
        for _ in batch.records { drop() }
        let (sum, over) = dropped.addingReportingOverflow(batch.dropped)
        dropped = over ? .max : sum
    }

    public mutating func confirm(_ id: UInt64) {
        if sent?.id == id { sent = nil }
    }
}
