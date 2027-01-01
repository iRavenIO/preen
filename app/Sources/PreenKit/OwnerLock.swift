import Foundation
import Observation

/// How long a successful check stays valid. The raw value is in minutes.
public enum OwnerLockTime: Int, CaseIterable, Sendable, Hashable {
    /// Every action asks.
    case everyTime = 0
    case one = 1, five = 5, fifteen = 15, thirty = 30, hour = 60

    public var seconds: TimeInterval { TimeInterval(rawValue * 60) }
}

/// The owner check of the whole window: it asks the system check, and for the chosen time after a success it
/// answers approved without asking again. It keeps the moment of the success in memory only.
///
/// The time is measured on a monotonic clock, so a change of the wall clock does not change it, and using it
/// does not extend it. Every sleep, screen sleep or lock event ends it. A success is stored only if the system
/// was awake when it came back and nothing locked Preen while the system check was open.
public final class OwnerLock: OwnerCheck, @unchecked Sendable {
    private let inner: any OwnerCheck
    private let system: (any SystemStateSource)?
    private let now: @Sendable () -> TimeInterval
    private let lock = NSLock()
    private var succeededAt: TimeInterval?
    private var generation = 0
    private var _time: OwnerLockTime
    private var _changed: (@Sendable () -> Void)?

    public init(inner: any OwnerCheck, system: (any SystemStateSource)?, time: OwnerLockTime,
                now: @escaping @Sendable () -> TimeInterval = { ProcessInfo.processInfo.systemUptime }) {
        self.inner = inner
        self.system = system
        self._time = time
        self.now = now
        system?.onChange { [weak self] awake in
            if !awake { self?.end() }
        }
    }

    /// Called after each success, each failure and each lock, on any thread.
    var changed: (@Sendable () -> Void)? {
        get { lock.withLock { _changed } }
        set { lock.withLock { _changed = newValue } }
    }

    /// A shorter time also holds for the success that counts now.
    var time: OwnerLockTime {
        get { lock.withLock { _time } }
        set { lock.withLock { _time = newValue } }
    }

    public func confirm(reason: String) async -> OwnerCheckResult {
        if remaining() > 0 { return .approved }
        return await ask(reason: reason)
    }

    /// Asks the system check also while Preen is unlocked.
    func ask(reason: String) async -> OwnerCheckResult {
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
        changed?()
        return result
    }

    /// Locks Preen. The next check asks again.
    public func end() {
        lock.withLock {
            generation += 1
            succeededAt = nil
        }
        changed?()
    }

    /// The seconds for which no check asks; 0 while Preen is locked.
    func remaining() -> TimeInterval {
        // A system that is not awake now locks Preen, even if no event told us.
        guard system?.isAwake ?? true else {
            lock.withLock {
                generation += 1
                succeededAt = nil
            }
            return 0
        }
        let current = now()
        return lock.withLock {
            guard let t = succeededAt, current >= t else { return 0 }
            return max(0, _time.seconds - (current - t))
        }
    }
}

/// The lock as the window shows it: open or closed, until when, and the chosen time.
@MainActor
@Observable
public final class OwnerLockModel {
    /// The one key under which the time is kept, as the number of minutes.
    public static let key = "ownerLockMinutes"

    public private(set) var time: OwnerLockTime
    /// The moment at which Preen locks itself; nil while it is locked.
    public private(set) var openUntil: Date?
    /// True while the system check of this model is open.
    public private(set) var asking = false
    /// Why the last request did nothing, or nil.
    public private(set) var line: String?

    @ObservationIgnored private let check: OwnerLock
    @ObservationIgnored private let store: any PreferenceStore
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var expiry: Task<Void, Never>?

    public init(check: OwnerLock, store: any PreferenceStore, now: @escaping @Sendable () -> Date = { Date() }) {
        self.check = check
        self.store = store
        self.now = now
        time = check.time
        check.changed = { [weak self] in
            Task { @MainActor in self?.refresh() }
        }
        refresh()
    }

    /// The time kept in `store`; five minutes when none or an unknown one is kept.
    public static func stored(in store: any PreferenceStore) -> OwnerLockTime {
        store.string(forKey: key).flatMap { Int($0) }.flatMap(OwnerLockTime.init) ?? .five
    }

    /// False when every action asks: then there is nothing to unlock.
    public var canUnlock: Bool { time != .everyTime }

    public func lockNow() {
        line = nil
        check.end()
        refresh()
    }

    public func unlock() async {
        guard canUnlock, !asking else { return }
        await ask(OwnerText.unlock(time))
    }

    /// A longer time asks for the password first, also while Preen is unlocked. A shorter one holds at once.
    public func choose(_ next: OwnerLockTime) async {
        guard next != time, !asking else { return }
        if next.rawValue > time.rawValue {
            guard await ask(OwnerText.longerLock) else { return }
        }
        line = nil
        check.time = next
        time = next
        store.set(String(next.rawValue), forKey: Self.key)
        refresh()
    }

    @discardableResult
    private func ask(_ reason: String) async -> Bool {
        asking = true
        line = nil
        let result = await check.ask(reason: reason)
        asking = false
        line = result.line
        refresh()
        return result == .approved
    }

    /// Reads the lock again and waits for its end.
    func refresh() {
        expiry?.cancel()
        expiry = nil
        let left = check.remaining()
        guard left > 0 else {
            openUntil = nil
            return
        }
        openUntil = now().addingTimeInterval(left)
        expiry = Task { [weak self] in
            try? await Task.sleep(for: .seconds(left + 0.1))
            if !Task.isCancelled { self?.refresh() }
        }
    }
}
