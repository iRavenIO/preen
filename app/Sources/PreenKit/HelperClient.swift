import Foundation
import Security
import XPC

/// How the app talks to the root helper: one lasting connection, many requests at
/// once, each matched by its `id`. A request holds JSON bytes and an `id`. It
/// never holds a path, a command or a user id: the protocol has no field for them.
public protocol HelperClient: Sendable {
    /// The team in this app's own signature, or nil when it is not signed with a Developer ID
    /// certificate: an ad hoc build or a development build cannot use the helper.
    func ownTeam() -> String?
    /// Sends one request and waits for its one reply. Each event that carries the
    /// request's `id` goes to `onEvent` as it arrives; others are ignored. `timeout`
    /// is the longest silence: an event starts it again. The reply of a request
    /// that failed is `.failure`; the next request connects again.
    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure>
    /// Closes the connection now. Open requests end as failures.
    func close()
}

extension HelperClient {
    /// A request whose events are collected and returned with the reply.
    public func send(_ request: HelperRequest, timeout: Duration) async -> Result<HelperReply, HelperFailure> {
        let seen = EventBag()
        let result = await send(request, timeout: timeout, onEvent: { seen.add($0) })
        switch result {
        case .success(let r): return .success(HelperReply(events: seen.all, reply: r.reply))
        case .failure(let f): return .failure(f)
        }
    }
    public func close() {}
}

/// Events that came in, kept in order.
final class EventBag: @unchecked Sendable {
    private let lock = NSLock()
    private var list: [Data] = []
    func add(_ d: Data) { lock.withLock { list.append(d) } }
    var all: [Data] { lock.withLock { list } }
}

/// The code-signing requirement the helper must meet.
public enum HelperRequirement {
    /// The helper's identifier in its signature.
    public static let identifier = "dev.koushamad.preen.helper"

    /// A team id is 10 upper-case letters or digits. Anything else is refused,
    /// so a value read from somewhere odd cannot change the text.
    public static func isTeam(_ text: String) -> Bool {
        text.utf8.count == 10 && text.utf8.allSatisfy { ($0 >= 65 && $0 <= 90) || ($0 >= 48 && $0 <= 57) }
    }

    /// True for the names of a Developer ID chain: its leaf, and the authority that signed it.
    public static func isDeveloperIDChain(leaf: String, authority: String) -> Bool {
        leaf.hasPrefix("Developer ID Application:") && authority == "Developer ID Certification Authority"
    }

    /// The requirement, or nil when the team is not a team id. The two certificate
    /// fields are those of Developer ID, so a development build is refused.
    public static func text(team: String) -> String? {
        guard isTeam(team) else { return nil }
        return "identifier \"\(identifier)\""
            + " and anchor apple generic"
            + " and certificate 1[field.1.2.840.113635.100.6.2.6]"
            + " and certificate leaf[field.1.2.840.113635.100.6.1.13]"
            + " and certificate leaf[subject.OU] = \"\(team)\""
    }
}

/// Holds a reply back until the events sent before it are here. macOS keeps the order of the messages of a
/// connection, but a reply takes a way of its own and can overtake them.
struct ReplyGate {
    private var events = 0
    private var held: (reply: HelperReply, sent: Int)?

    /// One event came. Answers the reply that waited for it, when it was the last.
    mutating func event() -> HelperReply? {
        events += 1
        guard let held, events >= held.sent else { return nil }
        return giveUp()
    }

    /// The reply came, after `sent` events of the helper. Answers it when all of them are here. An older helper
    /// says no number, which reads as 0.
    mutating func reply(_ reply: HelperReply, sent: Int) -> HelperReply? {
        if events >= sent { return reply }
        held = (reply, sent)
        return nil
    }

    /// The reply that still waits, if any. It waits no longer.
    mutating func giveUp() -> HelperReply? {
        defer { held = nil }
        return held?.reply
    }
}

/// The real connection to the helper's Mach service. It is the only file that
/// uses XPC and the code-signing calls; app/Tools/check-sources.sh holds it to
/// the calls below. The connection is made on first use and kept: the helper
/// keeps its scans in memory, a cancel must arrive on the connection that made
/// the scan, and a client that goes away cancels its scan. It is closed 15
/// minutes after the last request ended, or when it fails; the next request
/// connects again.
public final class XPCHelperClient: HelperClient, @unchecked Sendable {
    /// The Mach service name: the label of the helper's launchd plist.
    static let service = "dev.koushamad.preen.helper"
    private static let key = "json"
    /// Beside the reply: how many events of the request the helper sent before it.
    private static let eventsKey = "events"
    /// How long a reply waits for events that were sent before it.
    private static let lateEvents = 5.0
    /// How long the connection stays after its last request ended.
    public static let keepFor: Duration = .seconds(15 * 60)

    private let queue = DispatchQueue(label: "dev.koushamad.preen.helper-client")
    // Everything below is used on `queue` only.
    private var connection: xpc_connection_t?
    private var generation = 0
    private var open: [String: Pending] = [:]
    private var idleGeneration = 0
    private let keep: Duration

    public init(keepFor: Duration = XPCHelperClient.keepFor) { keep = keepFor }

    public func ownTeam() -> String? {
        var code: SecCode?
        guard SecCodeCopySelf([], &code) == errSecSuccess, let code else { return nil }
        var staticCode: SecStaticCode?
        guard SecCodeCopyStaticCode(code, [], &staticCode) == errSecSuccess, let staticCode else { return nil }
        var info: CFDictionary?
        guard SecCodeCopySigningInformation(staticCode, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess,
              let values = info as? [String: Any] else { return nil }
        guard let team = values[kSecCodeInfoTeamIdentifier as String] as? String, HelperRequirement.isTeam(team) else { return nil }
        // The helper accepts only a Developer ID app. The chain of this app's own
        // signature must be one: the leaf and the authority above it, by the names Apple gives them.
        guard let chain = values["certificates"] as? [SecCertificate], chain.count >= 2,
              let leaf = SecCertificateCopySubjectSummary(chain[0]) as String?,
              let authority = SecCertificateCopySubjectSummary(chain[1]) as String?,
              HelperRequirement.isDeveloperIDChain(leaf: leaf, authority: authority) else { return nil }
        return team
    }

    public func close() {
        queue.async { self.drop(.connection("the connection was closed")) }
    }

    public func send(_ request: HelperRequest, timeout: Duration,
                     onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> {
        guard let team = ownTeam(), let requirement = HelperRequirement.text(team: team) else { return .failure(.noTeam) }
        let seconds = Double(timeout.components.seconds) + Double(timeout.components.attoseconds) / 1e18
        return await withCheckedContinuation { (done: CheckedContinuation<Result<HelperReply, HelperFailure>, Never>) in
            queue.async {
                self.start(request, seconds: seconds, requirement: requirement, onEvent: onEvent, done: done)
            }
        }
    }

    // MARK: On the queue

    private func start(_ request: HelperRequest, seconds: Double, requirement: String,
                       onEvent: (@Sendable (Data) -> Void)?, done: CheckedContinuation<Result<HelperReply, HelperFailure>, Never>) {
        guard open[request.id] == nil else { done.resume(returning: .failure(.connection("this request id is in use"))); return }
        idleGeneration += 1
        if connection == nil {
            // The requirement is set before the connection is resumed: nothing is
            // sent to, or read from, a program that does not meet it.
            let made = xpc_connection_create_mach_service(Self.service, queue, UInt64(XPC_CONNECTION_MACH_SERVICE_PRIVILEGED))
            guard xpc_connection_set_peer_code_signing_requirement(made, requirement) == 0 else {
                xpc_connection_cancel(made)
                done.resume(returning: .failure(.connection("the requirement was not accepted")))
                return
            }
            generation += 1
            let mine = generation
            xpc_connection_set_event_handler(made) { [weak self] event in
                self?.arrived(mine, event)
            }
            xpc_connection_resume(made)
            connection = made
        }
        guard let connection else { return }
        let mine = generation
        let pending = Pending(request: request, silence: seconds, onEvent: onEvent, done: done)
        open[request.id] = pending
        let message = xpc_dictionary_create(nil, nil, 0)
        request.json.withUnsafeBytes { bytes in
            if let base = bytes.baseAddress { xpc_dictionary_set_data(message, Self.key, base, bytes.count) }
        }
        xpc_connection_send_message_with_reply(connection, message, queue) { [weak self] reply in
            self?.replied(mine, pending, reply)
        }
        arm(pending)
    }

    /// A message on the connection that is not a reply: an event of a request, or the end of the connection.
    private func arrived(_ from: Int, _ event: xpc_object_t) {
        guard from == generation, connection != nil else { return }
        switch Self.read(event) {
        case .message(let data):
            guard let id = HelperWire.head(data)?.id, let pending = open[id] else { return }
            pending.touch()
            pending.onEvent?(data)
            if let held = pending.gate.event() { finish(pending, .success(held)) }
        case .broken(let why):
            drop(.connection(why))
        }
    }

    private func replied(_ from: Int, _ pending: Pending, _ reply: xpc_object_t) {
        guard from == generation, connection != nil, open[pending.id] === pending else { return }
        switch Self.read(reply) {
        case .message(let data):
            guard HelperWire.isReply(data, to: pending.request) else { finish(pending, .failure(.badReply)); return }
            let sent = xpc_dictionary_get_uint64(reply, Self.eventsKey)
            // The answer is in hand: the silence limit starts again while late events are waited for.
            pending.touch()
            if let now = pending.gate.reply(HelperReply(events: [], reply: data), sent: Int(clamping: sent)) {
                finish(pending, .success(now))
                return
            }
            // Some events are still on their way. Without them the reply goes on after a while, and the engine
            // sees by its count that something is missing.
            queue.asyncAfter(deadline: .now() + Self.lateEvents) { [weak self] in
                guard let self, self.open[pending.id] === pending, let held = pending.gate.giveUp() else { return }
                self.finish(pending, .success(held))
            }
        case .broken(let why):
            drop(.connection(why))
        }
    }

    /// Ends one request. When it was the last one, the connection is closed after the keep time.
    private func finish(_ pending: Pending, _ result: Result<HelperReply, HelperFailure>) {
        guard open.removeValue(forKey: pending.id) === pending else { return }
        pending.done.resume(returning: result)
        if open.isEmpty { scheduleClose() }
    }

    /// Ends every open request and closes the connection. The next request connects again.
    private func drop(_ failure: HelperFailure) {
        let pendings = Array(open.values)
        open = [:]
        idleGeneration += 1
        if let c = connection { xpc_connection_cancel(c) }
        connection = nil
        for p in pendings { p.done.resume(returning: .failure(failure)) }
    }

    private func scheduleClose() {
        idleGeneration += 1
        let mine = idleGeneration
        let seconds = Double(keep.components.seconds) + Double(keep.components.attoseconds) / 1e18
        queue.asyncAfter(deadline: .now() + seconds) { [weak self] in
            guard let self, self.idleGeneration == mine, self.open.isEmpty else { return }
            self.drop(.connection("the connection was closed after it had been idle"))
        }
    }

    /// The silence limit of one request: it fires at the deadline, and looks again
    /// when an event moved the deadline on.
    private func arm(_ pending: Pending) {
        queue.asyncAfter(deadline: pending.deadline) { [weak self] in
            guard let self, self.open[pending.id] === pending else { return }
            if pending.deadline <= .now() { self.finish(pending, .failure(.timedOut)) } else { self.arm(pending) }
        }
    }

    /// One request that waits for its reply. Used on the queue only.
    private final class Pending: @unchecked Sendable {
        let request: HelperRequest
        var id: String { request.id }
        let silence: Double
        let onEvent: (@Sendable (Data) -> Void)?
        let done: CheckedContinuation<Result<HelperReply, HelperFailure>, Never>
        var deadline: DispatchTime
        var gate = ReplyGate()
        init(request: HelperRequest, silence: Double, onEvent: (@Sendable (Data) -> Void)?,
             done: CheckedContinuation<Result<HelperReply, HelperFailure>, Never>) {
            self.request = request; self.silence = silence; self.onEvent = onEvent; self.done = done
            deadline = .now() + silence
        }
        func touch() { deadline = .now() + silence }
    }

    /// What one XPC object carried.
    enum Piece: Sendable {
        case message(Data)
        case broken(String)
    }

    private static func read(_ object: xpc_object_t) -> Piece {
        let type = xpc_get_type(object)
        if type == XPC_TYPE_DICTIONARY {
            var length = 0
            guard let bytes = xpc_dictionary_get_data(object, key, &length) else { return .broken("a message without data") }
            return .message(Data(bytes: bytes, count: length))
        }
        if type == XPC_TYPE_ERROR { return .broken("the connection ended") }
        return .broken("a message of another kind")
    }
}
