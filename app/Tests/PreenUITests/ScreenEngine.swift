import Foundation
@testable import PreenKit

/// A scripted stand-in for the engine, for rendering screens. It never starts a
/// process and never touches a file. One request kind has one script; a `hold`
/// keeps that stream open until the test finishes it.
final class ScreenEngine: EngineService, @unchecked Sendable {
    enum Step {
        case event(EngineEvent)
        case hold
    }

    private let lock = NSLock()
    private var scripts: [String: [Step]] = [:]
    private var held: AsyncThrowingStream<EngineEvent, Error>.Continuation?
    private var counter = 0
    let exits: AsyncStream<EngineExit>
    private let exitContinuation: AsyncStream<EngineExit>.Continuation
    var helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
        HelloModule(id: "cleanup", title: "Cleanup",
                    summary: "Clear out caches, logs and leftovers that are safe to remove.")
    ])
    var log: [String] = []
    private var sent: [String] = []
    struct Executed: Equatable { var dryRun: Bool; var removal: Removal; var confirmedPermanent: Int? }
    private var plans: [Removal] = []
    private var executes: [Executed] = []
    /// The removal of every plan request, and the fields of every execute request.
    var planRemovals: [Removal] { lock.withLock { plans } }
    var executed: [Executed] { lock.withLock { executes } }
    /// The kind of every request that reached the engine, in order.
    var requestTypes: [String] { lock.withLock { sent } }

    init() { (exits, exitContinuation) = AsyncStream.makeStream(of: EngineExit.self) }

    func script(_ type: String, _ steps: [Step]) { lock.withLock { scripts[type] = steps } }
    func finishHeld() { lock.withLock { held }?.finish() }

    private func open(_ type: String) -> EngineCall {
        let steps = lock.withLock { counter += 1; sent.append(type); return scripts[type] ?? [] }
        let (stream, cont) = AsyncThrowingStream<EngineEvent, Error>.makeStream()
        var hold = false
        for s in steps {
            switch s {
            case .event(let e): cont.yield(e)
            case .hold: hold = true
            }
        }
        if hold { lock.withLock { held = cont } } else { cont.finish() }
        return EngineCall(id: "c\(lock.withLock { counter })", events: stream)
    }

    func hello() async throws -> HelloEvent { helloResult }
    func scan(modules: [String]) async throws -> EngineCall { open("scan") }
    func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal) async throws -> EngineCall {
        lock.withLock { plans.append(removal) }
        return open("plan")
    }
    func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?) async throws -> EngineCall {
        lock.withLock { executes.append(Executed(dryRun: dryRun, removal: removal, confirmedPermanent: confirmedPermanent)) }
        return open("execute")
    }
    func ignore(_ op: IgnoreOp, module: String, path: String?) async throws -> EngineCall { open("ignore") }
    func roots(_ op: RootsOp, module: String, path: String?) async throws -> EngineCall { open("roots") }
    func status() async throws -> EngineCall { open("status") }
    func memory() async throws -> EngineCall { open("memory") }
    func quit(snapshot: String, row: String, force: Bool) async throws -> EngineCall { open("quit") }
    func free() async throws -> EngineCall { open("free") }
    func startup() async throws -> EngineCall { open("startup") }
    func startupChange(snapshot: String, row: String, action: StartupAction, dryRun: Bool) async throws -> EngineCall { open("startup_change") }
    func cancel(_ requestID: String) async throws {}
    func recentLog() async -> [String] { log }
    func stop() async {}
}

/// Developer mode on, kept in memory: the pictures and clicks that expect Dry run to start on use it.
/// Nothing here reads the real user defaults.
@MainActor
func uiDevPrefs() -> Preferences {
    Preferences(store: MemoryPreferenceStore([Preferences.developerModeKey: true]))
}
