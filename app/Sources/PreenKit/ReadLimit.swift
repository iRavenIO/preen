import Foundation

/// The limit of one read of an extension's or the filter's state. macOS can leave a request without an answer.
let macReadLimit: Duration = .seconds(10)

private final class FirstAnswer<T: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var answered = false
    private var waiter: CheckedContinuation<T?, Never>?
    private var early: T?

    func offer(_ value: T?) {
        let w: CheckedContinuation<T?, Never>? = lock.withLock {
            guard !answered else { return nil }
            answered = true
            early = value
            defer { waiter = nil }
            return waiter
        }
        w?.resume(returning: value)
    }

    func wait() async -> T? {
        await withCheckedContinuation { c in
            let ready: Bool = lock.withLock {
                if answered { return true }
                waiter = c
                return false
            }
            if ready { c.resume(returning: lock.withLock { early }) }
        }
    }
}

/// The answer of `read`, or nil when none came within `limit`. A later answer is dropped, and the wait
/// does not depend on `read` noticing the cancel.
func answered<T: Sendable>(within limit: Duration, on ticker: any MemoryTicker,
                           _ read: @escaping @Sendable () async -> T) async -> T? {
    let first = FirstAnswer<T>()
    let work = Task { first.offer(await read()) }
    let timer = Task {
        do { try await ticker.sleep(limit) } catch { return }
        first.offer(nil)
        work.cancel()
    }
    let value = await first.wait()
    timer.cancel()
    return value
}
