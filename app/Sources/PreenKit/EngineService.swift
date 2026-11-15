import Foundation

/// What the screen models need from the engine. EngineClient is the real one;
/// tests use a scripted stand-in.
public protocol EngineService: Sendable {
    var exits: AsyncStream<EngineExit> { get }
    func hello() async throws -> HelloEvent
    func scan(modules: [String]) async throws -> EngineCall
    func plan(session: String, items: [String], confirmed: [String: Bool], removal: Removal) async throws -> EngineCall
    func execute(plan: String, dryRun: Bool, removal: Removal, confirmedPermanent: Int?) async throws -> EngineCall
    func ignore(_ op: IgnoreOp, module: String, path: String?) async throws -> EngineCall
    func roots(_ op: RootsOp, module: String, path: String?) async throws -> EngineCall
    func status() async throws -> EngineCall
    func memory() async throws -> EngineCall
    func quit(snapshot: String, row: String, force: Bool) async throws -> EngineCall
    func free() async throws -> EngineCall
    func startup() async throws -> EngineCall
    func startupChange(snapshot: String, row: String, action: StartupAction, dryRun: Bool) async throws -> EngineCall
    func cancel(_ requestID: String) async throws
    func recentLog() async -> [String]
    func stop() async
    /// Makes the client ready for a new engine process. The next `hello()` starts it.
    func restart() async
    /// The Overview requests. Only an engine that offers the `overview`
    /// capability takes them; the real client refuses them otherwise. Every
    /// stand-in implements them: there is no default.
    func scanOverview(skip: [String]) async throws -> EngineCall
    func cancel(_ requestID: String, step: String) async throws
    func planOverview(session: String, items: [String], confirmed: [String: Bool],
                      startup: OverviewStartupRequest?) async throws -> EngineCall
    func executeOverview(plan: String, dryRun: Bool, startupCount: Int?) async throws -> EngineCall
}

extension EngineClient: EngineService {}
