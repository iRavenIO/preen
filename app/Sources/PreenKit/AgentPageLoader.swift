import Foundation
import Observation

/// Where a page beside the Timeline is.
public enum AgentPageState: Equatable, Sendable {
    case loading, ready, empty
    /// With a button "Try Again".
    case failed(String)
}

/// What a page beside the Timeline reads from the engine. It reads when the page is first seen, when the span
/// changes, and when the session grew, at most once in five seconds (or `seconds`; with `spaced` every read
/// counts for that, not only those for growth). While it reads again the old content stays.
/// An answer for another session or span is dropped.
@MainActor @Observable
public final class AgentPageLoader<Value: Sendable> {
    typealias Read = @Sendable (any EngineService, AgentLogSessionRef, AgentLogSpan?) async throws -> Value

    public private(set) var value: Value?
    public private(set) var failure: String?

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let read: Read
    @ObservationIgnored private let throttle: AgentLogThrottle
    @ObservationIgnored private let tasks = AgentLogTasks()
    /// Called after `value` changed.
    @ObservationIgnored var changed: () -> Void = {}
    /// Counts the reads; only the answer to the newest one counts.
    @ObservationIgnored private var ticket = 0
    @ObservationIgnored private var asked: (ref: AgentLogSessionRef, span: AgentLogSpan?)?
    @ObservationIgnored private var valueSpan: AgentLogSpan?
    @ObservationIgnored private var loading = false
    @ObservationIgnored private var stale = false
    @ObservationIgnored private var visible = false
    @ObservationIgnored private let spaced: Bool

    init(client: any EngineService, now: @escaping @Sendable () -> Date, sleep: @escaping AgentLogSleep,
         seconds: TimeInterval = 5, spaced: Bool = false, read: @escaping Read) {
        self.client = client; self.read = read; self.spaced = spaced
        throttle = AgentLogThrottle(seconds: seconds, now: now, sleep: sleep)
    }

    func seen(_ ref: AgentLogSessionRef, _ span: AgentLogSpan?) {
        visible = true
        if let asked, asked.ref == ref, asked.span == span {
            if !stale { return }
            // What is there stays until the next read is due.
            if spaced, value != nil { return grew() }
        }
        start(ref, span)
    }

    func hide() { visible = false }

    func spanChanged(_ span: AgentLogSpan?) {
        guard let ref = asked?.ref else { return }
        if visible {
            start(ref, span)
        } else {
            asked = (ref, span)
            stale = true
        }
    }

    /// The session has new lines. A page that was never seen reads nothing.
    func grew() {
        guard asked != nil else { return }
        stale = true
        // One that is being read is asked again when it is done.
        guard visible, !loading else { return }
        throttle.fire { [weak self] in
            guard let self, self.visible, self.stale, let asked = self.asked else { return }
            self.start(asked.ref, asked.span)
        }
    }

    public func retry() {
        guard let asked else { return }
        failure = nil
        start(asked.ref, asked.span)
    }

    /// The page is left: what was read stays, what is under way is dropped.
    func cancel() {
        ticket += 1
        throttle.cancel()
        tasks.cancel()
        if loading { stale = true }
        loading = false
        visible = false
    }

    func reset() {
        cancel()
        asked = nil
        stale = false
        value = nil
        valueSpan = nil
        failure = nil
        changed()
    }

    private func start(_ ref: AgentLogSessionRef, _ span: AgentLogSpan?) {
        ticket += 1
        let mine = ticket
        asked = (ref, span)
        stale = false
        loading = true
        if spaced { throttle.mark() }
        Task { [weak self] in
            guard let self else { return }
            await self.tasks.run { [weak self] in
                guard let self else { return }
                do {
                    let answer = try await self.read(self.client, ref, span)
                    guard mine == self.ticket else { return }
                    self.value = answer
                    self.valueSpan = span
                    self.failure = nil
                    self.changed()
                } catch {
                    guard mine == self.ticket, !Task.isCancelled else { return }
                    self.failure = FirewallModel.split(error, noAnswer: AgentLogText.engineNoAnswer).1
                    // What was read for another span is not what was asked for.
                    if self.valueSpan != span { self.value = nil; self.changed() }
                }
                self.loading = false
                if self.stale { self.grew() }
            }
        }
    }
}
