import Foundation

/// The owner check of the whole window: it asks the system check, and for one
/// minute after a success it answers approved without asking again. It keeps the time in memory only.
///
/// The minute is measured on a monotonic clock, so a change of the wall clock
/// does not change it. Every sleep, screen sleep or lock event ends it. A success
/// is stored only if the system was awake when it came back and no event ended
/// the minute while the system check was open.
public final class OwnerCheckMinute: OwnerCheck, @unchecked Sendable {
    public static let window: TimeInterval = 60

    private let inner: any OwnerCheck
    private let system: (any SystemStateSource)?
    private let now: @Sendable () -> TimeInterval
    private let lock = NSLock()
    private var succeededAt: TimeInterval?
    private var generation = 0

    public init(inner: any OwnerCheck, system: (any SystemStateSource)?,
                now: @escaping @Sendable () -> TimeInterval = { ProcessInfo.processInfo.systemUptime }) {
        self.inner = inner
        self.system = system
        self.now = now
        system?.onChange { [weak self] awake in
            if !awake { self?.end() }
        }
    }

    public func confirm(reason: String) async -> OwnerCheckResult {
        if insideMinute() { return .approved }
        let before = lock.withLock { generation }
        let result = await inner.confirm(reason: reason)
        let awake = system?.isAwake ?? true
        let stamp = now()
        lock.withLock {
            if result == .approved, awake, generation == before {
                succeededAt = stamp
            } else {
                succeededAt = nil
            }
        }
        return result
    }

    /// Ends the minute. The next check asks again.
    public func end() {
        lock.withLock {
            generation += 1
            succeededAt = nil
        }
    }

    private func insideMinute() -> Bool {
        // A system that is not awake now ends the minute, even if no event told us.
        guard system?.isAwake ?? true else {
            end()
            return false
        }
        let current = now()
        return lock.withLock {
            guard let t = succeededAt else { return false }
            return current >= t && current - t < Self.window
        }
    }
}
