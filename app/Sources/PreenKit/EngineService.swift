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
    /// The Overview requests. Only an engine that offers the `overview`
    /// capability takes them; a stand-in that does not has the default, which refuses.
    func scanOverview(skip: [String]) async throws -> EngineCall
    func cancel(_ requestID: String, step: String) async throws
    func planOverview(session: String, items: [String], confirmed: [String: Bool],
                      startup: OverviewStartupRequest?) async throws -> EngineCall
    func executeOverview(plan: String, dryRun: Bool, startupCount: Int?) async throws -> EngineCall
}

extension EngineService {
    private static var noOverview: EngineError {
        EngineError.engine(code: "unsupported", message: "This engine does not offer the Overview.")
    }
    public func scanOverview(skip: [String]) async throws -> EngineCall { throw Self.noOverview }
    public func cancel(_ requestID: String, step: String) async throws { throw Self.noOverview }
    public func planOverview(session: String, items: [String], confirmed: [String: Bool],
                             startup: OverviewStartupRequest?) async throws -> EngineCall { throw Self.noOverview }
    public func executeOverview(plan: String, dryRun: Bool, startupCount: Int?) async throws -> EngineCall { throw Self.noOverview }
}

extension EngineClient: EngineService {}
