import Foundation

/// What the relay needs of the engine: the calls it asks to carry, and the way back.
public protocol RootRelayTransport: Sendable {
    var rootCalls: AsyncStream<RootCall> { get }
    func helperState(ready: Bool, questions: Bool, build: String) async throws -> EngineCall
    func sendRoot(_ request: EngineRequest) async throws
}

extension EngineClient: RootRelayTransport {}

/// How long a call may be silent before the app gives up on the helper. The engine's own
/// shorter limits decide first.
public struct RootRelayTimeouts: Sendable, Equatable {
    public var scan: Duration = .seconds(180)
    public var plan: Duration = .seconds(360)
    public var run: Duration = .seconds(660)
    public var other: Duration = .seconds(40)
    /// The helper holds `agent_events` for up to 20 s before it answers, so this is well above that.
    public var agentEvents: Duration = .seconds(45)
    public var maintenance: Duration = .seconds(150)
    /// 50 deletions of up to 2 minutes each, and the reading of the list.
    public var snapshots: Duration = .seconds(6180)
    /// Up to 100 networks, one run of the system tool each. The engine waits as long.
    public var wifi: Duration = .seconds(1200)
    public init() {}

    func silence(for op: String) -> Duration {
        switch op {
        case "scan", "monitor_session": scan
        case "plan": plan
        case "execute", "restore": run
        case "maintenance_run": maintenance
        case "snapshots_delete": snapshots
        case "wifi_forget": wifi
        case "agent_events": agentEvents
        default: other
        }
    }
}

/// Carries the engine's calls to the root helper and the helper's answers back. It does
/// not read what the helper says: it checks that each message is one JSON object of at
/// most 512 KiB, and passes it on. It adds no field and holds no path, command or user id.
public final class RootRelay: @unchecked Sendable {
    /// The most bytes of one helper message the relay carries.
    public static let maxMessage = 512 << 10
    /// The capability of the engine's `hello` that says it can relay.
    public static let capability = "root-helper"

    /// One call being carried. The token tells a call from a later one that has the same id.
    private struct Entry {
        var token = UUID()
        var task: Task<Void, Never>
        var forwarder: Task<Void, Never>?
    }

    private let transport: RootRelayTransport
    private let helper: HelperClient
    private let timeouts: RootRelayTimeouts
    private let lock = NSLock()
    private var wantReady = false
    /// The helper answered a person who is no administrator: only `questionOps` go to it.
    private var wantQuestions = false
    private var wantBuild = ""
    private var engineOffers = false
    /// The number of the engine process the relay serves now. Serve numbers its calls per process,
    /// so anything of an older number is dropped: it could be taken for a call of the new engine.
    private var generation = 0
    private var pump: Task<Void, Never>?
    private var calls: [String: Entry] = [:]
    private var droppedCount = 0

    /// Called when a request failed because the connection did, so that the window can look at the
    /// helper again and take back `ready`.
    public var onConnectionFailure: (@Sendable () -> Void)?

    public init(transport: RootRelayTransport, helper: HelperClient, timeouts: RootRelayTimeouts = RootRelayTimeouts()) {
        self.transport = transport; self.helper = helper; self.timeouts = timeouts
    }

    /// How many helper messages were not carried (not an object, or too large).
    public var dropped: Int { lock.withLock { droppedCount } }

    /// How many calls are open now. The helper is not updated while one is.
    public var openCalls: Int { lock.withLock { calls.count } }

    // MARK: State

    /// Call after each engine `hello` (the first and every restart). It listens for calls and
    /// tells the engine the helper's state. An engine that does not list the capability is left alone.
    public func engineStarted(capabilities: [String]) async {
        let offers = capabilities.contains(Self.capability)
        let (old, open) = lock.withLock { () -> (Task<Void, Never>?, [Entry]) in
            let t = (pump, Array(calls.values))
            pump = nil; calls = [:]; engineOffers = offers; generation += 1
            return t
        }
        old?.cancel()
        for e in open { e.task.cancel(); e.forwarder?.cancel() }
        // The engine that asked is gone, so its scans and runs end with the connection.
        helper.close()
        guard offers else { return }
        let stream = transport.rootCalls
        // The relay lives as long as the app, so the task holds it: a relay dropped by accident
        // would stop carrying calls without a word.
        let task = Task {
            for await call in stream { self.start(call) }
        }
        lock.withLock { pump = task }
        await tell()
    }

    /// Call when the helper's state changes. Only `ready` counts as ready; `questions` lets the
    /// ops of strict mode, of cutting a network and of following agents through and nothing else.
    public func helperChanged(ready: Bool, questions: Bool = false, build: String) async {
        let changed = lock.withLock { () -> Bool in
            let same = wantReady == ready && wantQuestions == questions && wantBuild == build
            wantReady = ready; wantQuestions = questions; wantBuild = build
            return !same && engineOffers
        }
        if changed { await tell() }
    }

    /// What the helper takes from a person who is no administrator: a person may cut their own programs and
    /// hear what their own agents start.
    static let questionOps: Set<String> = [
        "fw_asks", "fw_answer", "net_cut", "net_uncut", "net_cuts", "agent_follow", "agent_events",
    ]

    private var isReady: Bool { lock.withLock { wantReady } }
    /// The second lock: whatever the engine asks, a person who is no administrator sends nothing else.
    private func allows(_ op: String) -> Bool {
        lock.withLock { wantReady || (wantQuestions && Self.questionOps.contains(op)) }
    }
    /// A call that began while the helper was ready ends as no-helper when only the questions are left.
    private func lost(_ op: String) -> Bool {
        lock.withLock { !wantReady && wantQuestions && !Self.questionOps.contains(op) }
    }
    private func current(_ gen: Int) -> Bool { lock.withLock { generation == gen } }

    private func tell() async {
        let (ready, questions, build) = lock.withLock { (wantReady, wantQuestions, wantBuild) }
        guard let call = try? await transport.helperState(ready: ready, questions: questions, build: build) else { return }
        // Read the answer so the engine's request ends; a refusal is the engine's to log.
        do { for try await _ in call.events {} } catch {}
    }

    // MARK: Calls

    private func start(_ call: RootCall) {
        let token = UUID()
        // The entry is stored under the same lock that starts the task, so the task cannot end before it exists.
        lock.withLock {
            let gen = generation
            let task = Task {
                await self.run(call, generation: gen, token: token)
                self.lock.withLock { if self.calls[call.call]?.token == token { self.calls[call.call] = nil } }
            }
            calls[call.call] = Entry(token: token, task: task, forwarder: nil)
        }
    }

    /// Sends to the engine, unless the engine it was meant for is gone.
    private func emit(_ request: EngineRequest, generation gen: Int) async {
        guard current(gen) else { return }
        try? await transport.sendRoot(request)
    }

    private func run(_ call: RootCall, generation gen: Int, token: UUID) async {
        guard allows(call.op) else { await answer(call, error: "no-helper", generation: gen); return }
        guard let request = Self.helperRequest(from: call) else { await answer(call, error: "bad-request", generation: gen); return }
        // Events are passed on in the order they come, one at a time.
        let (events, feed) = AsyncStream.makeStream(of: Data.self, bufferingPolicy: .unbounded)
        let forwarder = Task {
            for await data in events {
                if Task.isCancelled { return }
                if self.lost(call.op) { continue }
                guard Self.isOneObject(data) else { self.drop(); continue }
                await self.emit(.rootEvent(call: call.call, event: data), generation: gen)
            }
        }
        lock.withLock {
            if calls[call.call]?.token == token { calls[call.call]?.forwarder = forwarder } else { forwarder.cancel() }
        }
        let result = await helper.send(request, timeout: timeouts.silence(for: call.op), onEvent: { feed.yield($0) })
        feed.finish()
        await forwarder.value
        guard !lost(call.op) else { await answer(call, error: "no-helper", generation: gen); return }
        switch result {
        case .success(let r):
            if Self.isOneObject(r.reply) {
                await emit(.rootReply(call: call.call, reply: r.reply, error: nil), generation: gen)
            } else {
                drop()
                await answer(call, error: "bad-reply", generation: gen)
            }
        case .failure(.timedOut):
            // The helper may still be at work. Ask it to stop, so that it frees its one slot.
            if Self.longOps.contains(call.op) { await cancelAtHelper(call) }
            await answer(call, error: "no-answer", generation: gen)
        case .failure(.badReply): await answer(call, error: "bad-reply", generation: gen)
        case .failure:
            onConnectionFailure?()
            await answer(call, error: "no-helper", generation: gen)
        }
    }

    /// The ops that hold the helper's one job slot.
    static let longOps: Set<String> = ["scan", "monitor_session", "plan", "execute", "restore",
                                       "maintenance_run", "snapshots_delete", "wifi_forget"]

    /// Asks the helper to cancel a request the relay gave up on, on the same connection.
    private func cancelAtHelper(_ call: RootCall) async {
        let id = "z-\(call.call)"
        let object: [String: String] = ["id": id, "op": "cancel", "request": call.call]
        guard let json = try? JSONSerialization.data(withJSONObject: object, options: [.sortedKeys]) else { return }
        _ = await helper.send(HelperRequest(id: id, json: json), timeout: .seconds(10), onEvent: nil)
    }

    private func answer(_ call: RootCall, error: String, generation gen: Int) async {
        await emit(.rootReply(call: call.call, reply: nil, error: error), generation: gen)
    }

    private func drop() { lock.withLock { droppedCount += 1 } }

    // MARK: Pure parts

    /// One JSON object of at most 512 KiB.
    static func isOneObject(_ data: Data) -> Bool {
        guard !data.isEmpty, data.count <= maxMessage else { return false }
        return (try? JSONSerialization.jsonObject(with: data)) is [String: Any]
    }

    /// The helper's request for a call: the line without `type`, `request_id` and `call`, with
    /// `id` set to the call id. Every other field goes as it is.
    static func helperRequest(from call: RootCall) -> HelperRequest? {
        guard var o = try? JSONSerialization.jsonObject(with: call.line) as? [String: Any] else { return nil }
        for key in ["type", "request_id", "call"] { o.removeValue(forKey: key) }
        o["id"] = call.call
        // The op that was checked is the op that goes, however the line spells it.
        o["op"] = call.op
        guard let json = try? JSONSerialization.data(withJSONObject: o, options: [.sortedKeys, .withoutEscapingSlashes]) else { return nil }
        return HelperRequest(id: call.call, json: json)
    }
}
