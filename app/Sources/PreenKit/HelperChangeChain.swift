import Foundation

/// Carries each change of the helper's state to the engine and then to the screens, one change after another in the
/// order they happened (design 10, rule 23). The engine always hears a change before any screen does.
public final class HelperChangeChain: Sendable {
    private let feed: AsyncStream<(ready: Bool, build: String)>.Continuation
    private let worker: Task<Void, Never>

    public init(engine: @escaping @Sendable (_ ready: Bool, _ build: String) async -> Void,
                screens: @escaping @Sendable (_ ready: Bool) async -> Void) {
        let (stream, feed) = AsyncStream.makeStream(of: (ready: Bool, build: String).self)
        self.feed = feed
        worker = Task {
            for await c in stream {
                await engine(c.ready, c.build)
                await screens(c.ready)
            }
        }
    }

    /// Queues one change. It returns at once.
    public func yield(ready: Bool, build: String) { feed.yield((ready: ready, build: build)) }

    /// Ends the chain after the changes already queued.
    public func finish() { feed.finish() }

    /// Waits until every queued change was handled. Only for a chain that was finished.
    public func drain() async { await worker.value }
}
