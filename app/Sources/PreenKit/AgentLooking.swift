import Foundation

/// Tells the engine whether the page Activity is in front of the person. While it is, the engine tells the figures
/// of the page every 2 seconds, else every 15. A yes holds for 30 seconds there, so it is said again every 20.
@MainActor public final class AgentLooking {
    static let every: Duration = .seconds(20)

    private let send: @Sendable (Bool) async throws -> Void
    private let sleep: AgentLogSleep
    private var page = false
    private var window = true
    private var awake = true
    /// The engine does not know the request, or it ended: nothing is sent any more.
    private var over = false
    /// The engine heard a yes that no "no" followed.
    private var said = false
    private var repeating: Task<Void, Never>?
    /// The last task that sends. The next one waits for it, so that the words arrive in order.
    private var last: Task<Void, Never>?

    init(send: @escaping @Sendable (Bool) async throws -> Void, sleep: @escaping AgentLogSleep) {
        self.send = send; self.sleep = sleep
    }

    /// The page came on the screen or left it.
    public func page(shown: Bool) { page = shown; follow() }
    /// The window is seen, or it is closed, hidden, minimised or covered.
    public func window(seen: Bool) { window = seen; follow() }
    /// The Mac is awake and unlocked, or not.
    public func mac(awake: Bool) { self.awake = awake; follow() }

    /// The engine ended, or another model takes over.
    func stop() {
        over = true
        repeating?.cancel()
        repeating = nil
    }

    private func follow() {
        let looking = page && window && awake && !over
        guard looking != (repeating != nil) else { return }
        let before = last
        if looking {
            let task = Task { [weak self, sleep] in
                await before?.value
                while !Task.isCancelled, let self, !self.over {
                    await self.say(true)
                    do { try await sleep(Self.every) } catch { return }
                }
            }
            repeating = task
            last = task
        } else {
            repeating?.cancel()
            repeating = nil
            last = Task { [weak self] in
                await before?.value
                if let self, self.said, !self.over { await self.say(false) }
            }
        }
    }

    private func say(_ looking: Bool) async {
        said = looking
        do { try await send(looking) } catch EngineError.engine(let code, _)
            where ["unknown-request", "unsupported", "bad-request"].contains(code) {
            stop()
        } catch {}
    }
}
