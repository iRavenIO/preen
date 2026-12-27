import Foundation
import Testing

/// How long a test waits for one thing before it fails instead of hanging.
/// Generous, since the machine may be loaded; a passing test never waits this long.
let testWaitLimit: Duration = .seconds(60)

struct TimedOut: Error, CustomStringConvertible {
    var what: String
    var description: String { "timed out waiting for \(what)" }
}

/// Hands out the first of several results, once.
private final class FirstResult<T: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var result: Result<T, Error>?
    private var waiter: CheckedContinuation<Result<T, Error>, Never>?

    func offer(_ r: Result<T, Error>) {
        let w: CheckedContinuation<Result<T, Error>, Never>? = lock.withLock {
            guard result == nil else { return nil }
            result = r
            defer { waiter = nil }
            return waiter
        }
        w?.resume(returning: r)
    }

    func wait() async -> Result<T, Error> {
        await withCheckedContinuation { c in
            let r: Result<T, Error>? = lock.withLock {
                if let r = result { return r }
                waiter = c
                return nil
            }
            if let r { c.resume(returning: r) }
        }
    }
}

/// Runs `op` and waits for it at most `limit`. On a timeout the test gets an
/// issue, `op` is cancelled and TimedOut is thrown; the wait itself never
/// depends on `op` noticing the cancel.
@discardableResult
func within<T: Sendable>(_ limit: Duration = testWaitLimit, _ what: String = "the operation",
                         sourceLocation: SourceLocation = #_sourceLocation,
                         _ op: @escaping @Sendable () async throws -> T) async throws -> T {
    let first = FirstResult<T>()
    let work = Task {
        do { first.offer(.success(try await op())) } catch { first.offer(.failure(error)) }
    }
    let timer = Task {
        try? await Task.sleep(for: limit)
        first.offer(.failure(TimedOut(what: what)))
    }
    let r = await first.wait()
    timer.cancel()
    if case .failure(let e as TimedOut) = r {
        work.cancel()
        Issue.record("\(e)", sourceLocation: sourceLocation)
    }
    return try r.get()
}

/// Waits for a task the test started. On a timeout the task is cancelled
/// and the test gets an issue.
@MainActor
func finish(_ t: Task<Void, Never>, _ what: String = "the task",
            sourceLocation: SourceLocation = #_sourceLocation) async {
    do {
        try await within(testWaitLimit, what, sourceLocation: sourceLocation) { await t.value }
    } catch {
        t.cancel()
    }
}

/// Waits until `cond` holds, at most the wait limit; then the test fails.
@MainActor
func waitUntil(_ what: String = "the condition", sourceLocation: SourceLocation = #_sourceLocation,
               _ cond: @MainActor () -> Bool) async {
    let deadline = ContinuousClock.now + testWaitLimit
    while ContinuousClock.now < deadline {
        if cond() { return }
        try? await Task.sleep(for: .milliseconds(2))
    }
    if !cond() { Issue.record("timed out waiting for \(what)", sourceLocation: sourceLocation) }
}

/// Set by a task when it has ended, so that a test can ask before it waits for the task.
@MainActor
final class EndFlag { var set = false }
