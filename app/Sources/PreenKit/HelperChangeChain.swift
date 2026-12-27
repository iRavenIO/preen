import Foundation

/// Carries each change of the helper's state to the engine and then to the screens, one change after another in the
/// order they happened. The engine always hears a change before any screen does.
public final class HelperChangeChain: Sendable {
    private let feed: AsyncStream<(ready: Bool, questions: Bool, build: String)>.Continuation
    private let worker: Task<Void, Never>

    public init(engine: @escaping @Sendable (_ ready: Bool, _ questions: Bool, _ build: String) async -> Void,
                screens: @escaping @Sendable (_ ready: Bool) async -> Void) {
        let (stream, feed) = AsyncStream.makeStream(of: (ready: Bool, questions: Bool, build: String).self)
        self.feed = feed
        worker = Task {
            for await c in stream {
                await engine(c.ready, c.questions, c.build)
                await screens(c.ready)
            }
        }
    }

    /// Queues one change. It returns at once.
    public func yield(ready: Bool, questions: Bool = false, build: String) {
        feed.yield((ready: ready, questions: questions, build: build))
    }

    /// Ends the chain after the changes already queued.
    public func finish() { feed.finish() }

    /// Waits until every queued change was handled. Only for a chain that was finished.
    public func drain() async { await worker.value }
}
