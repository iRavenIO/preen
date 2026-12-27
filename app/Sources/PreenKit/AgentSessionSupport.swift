import Foundation

/// How a page of the Agents section waits; a test gives its own.
public typealias AgentLogSleep = @Sendable (Duration) async throws -> Void

/// Runs a refresh at most once in `seconds`. A call that comes earlier runs once when the time is up.
@MainActor
final class AgentLogThrottle {
    private let seconds: TimeInterval
    private let now: @Sendable () -> Date
    private let sleep: AgentLogSleep
    private var last = Date.distantPast
    private var task: Task<Void, Never>?
    private var again = false

    init(seconds: TimeInterval, now: @escaping @Sendable () -> Date, sleep: @escaping AgentLogSleep) {
        self.seconds = seconds; self.now = now; self.sleep = sleep
    }

    /// Work done without `fire` counts too: the next one keeps its distance from it.
    func mark() {
        cancel()
        last = now()
    }

    func fire(_ work: @escaping @MainActor () async -> Void) {
        again = true
        guard task == nil else { return }
        task = Task { [weak self] in
            while let self, self.again, !Task.isCancelled {
                let wait = self.seconds - self.now().timeIntervalSince(self.last)
                if wait > 0 { do { try await self.sleep(.seconds(wait)) } catch { break } }
                if Task.isCancelled { break }
                self.again = false
                self.last = self.now()
                await work()
            }
            if !Task.isCancelled { self?.task = nil }
        }
    }

    func cancel() {
        task?.cancel()
        task = nil
        again = false
    }
}

/// The requests a page has open, so that leaving it cancels them.
@MainActor
final class AgentLogTasks {
    private var open: [UUID: Task<Void, Never>] = [:]

    func run(_ work: @escaping @MainActor () async -> Void) async {
        let id = UUID()
        let task = Task { await work() }
        open[id] = task
        await task.value
        open[id] = nil
    }

    func cancel() {
        for t in open.values { t.cancel() }
        open = [:]
    }
}
