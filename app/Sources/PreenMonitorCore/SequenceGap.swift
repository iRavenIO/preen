/// Counts the missed events of one event type.
public struct SequenceGap: Sendable {
    private var last: UInt64?

    public init() {}

    /// Returns how many events were missed since the last one.
    public mutating func note(_ seq: UInt64) -> UInt64 {
        defer { last = seq }
        guard let last, seq > last else { return 0 }
        return seq - last - 1
    }
}
