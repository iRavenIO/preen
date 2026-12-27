import Foundation
import Network
import NetworkExtension
import PreenFilterCore
import os

/// One run of the filter, from start to stop. The engine, the table of flows and the helper link are
/// used on `queue` only, and nothing slow runs there.
final class FilterRun: FlowControl, @unchecked Sendable {
    private static let flushNanoseconds: UInt64 = 3_000_000_000
    private static let lookNanoseconds: UInt64 = 10_000_000_000

    private let queue = DispatchQueue(label: "dev.koushamad.preen.network.engine", qos: .userInteractive)
    private let looks = DispatchQueue(label: "dev.koushamad.preen.network.looks", qos: .utility)
    private let code = CodeReader()
    private let link: HelperLink
    private weak var provider: NEFilterDataProvider?
    private var engine: FilterEngine!
    private var table = FlowTable<NEFilterSocketFlow>()
    /// Paused flows whose signatures are still being read, with their tokens.
    private var late: [UInt64: (app: Data?, program: Data?)] = [:]
    private var timer: DispatchSourceTimer?
    private var due = UInt64.max
    private var nextLook = UInt64.max
    private var stopped = false
    private let log = Logger(subsystem: "dev.koushamad.preen.network", category: "filter")

    init(provider: NEFilterDataProvider) {
        self.provider = provider
        link = HelperLink(queue: queue)
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String
        engine = FilterEngine(build: version ?? "0", line: link, flows: self)
        code.changed = { [weak self] in
            guard let self else { return }
            // Read on the queue, so that an older answer never follows a newer one.
            self.queue.async { [weak self] in
                guard let self, !self.stopped else { return }
                self.engine.readsAreStuck(self.code.stuck)
            }
        }
    }

    func start() {
        queue.async { [self] in
            guard !stopped else { return }
            link.start(
                connected: { [weak self] in
                    self?.engine.helperConnected()
                },
                lost: { [weak self] in
                    self?.engine.helperLost(time: Self.time())
                    self?.arm()
                },
                received: { [weak self] bytes in
                    self?.engine.receive(bytes, now: Self.now(), time: Self.time())
                    self?.arm()
                })
        }
    }

    func stop() {
        queue.sync {
            stopped = true
            // What waits passes: a filter that stops must not leave a connection hanging.
            engine.helperLost(time: Self.time())
            for id in table.paused { resume(id, allow: true) }
            late = [:]
            link.stop()
            timer?.cancel()
            timer = nil
        }
    }

    // MARK: flows

    func newFlow(_ flow: NEFilterSocketFlow) -> NEFilterNewFlowVerdict {
        // Signatures are read before the queue is taken.
        let deadline = DispatchTime.now() + CodeReader.patience
        let appToken = flow.sourceAppAuditToken
        let programToken = flow.sourceProcessAuditToken
        _ = code.facts(appToken, until: deadline)
        if programToken != appToken { _ = code.facts(programToken, until: deadline) }
        // Asked in this order: a read that ends in between is then found among the kept ones.
        let slow = code.isReading(appToken) || code.isReading(programToken)
        let read = flowCode(app: appToken, program: programToken, read: code.kept)
        var facts = Self.facts(flow, app: read.app, program: read.program)
        facts.processes = Self.processes(appToken, programToken)
        let subjectToken = read.token
        let uuid = flow.identifier
        return queue.sync {
            guard !stopped else { return .allow() }
            let (id, out) = table.add(uuid, flow, proto: facts.proto)
            for old in out { engine.forget(old) }
            if slow {
                // Let through now, the first connection of a blocked app would get out.
                table.pause(id, at: Self.now())
                late[id] = (appToken, programToken)
                code.whenRead(appToken, on: queue) { [weak self] in
                    guard let self else { return }
                    self.code.whenRead(programToken, on: self.queue) { [weak self] in self?.decideLate(id) }
                }
                queue.asyncAfter(deadline: .now() + CodeReader.latePatience) { [weak self] in self?.decideLate(id) }
                return Self.waitVerdict()
            }
            let answer = engine.newFlow(id, facts, process: subjectToken, now: Self.now(), time: Self.time())
            defer { arm() }
            switch answer {
            case true?:
                let verdict = NEFilterNewFlowVerdict.allow()
                // Asks for the report of the end of the flow, with its bytes.
                verdict.shouldReport = true
                return verdict
            case false?:
                table.remove(id)
                return .drop()
            case nil:
                table.pause(id, at: Self.now())
                return Self.waitVerdict()
            }
        }
    }

    /// A flow that ends while it waits has to be reported too, or its question would stay.
    private static func waitVerdict() -> NEFilterNewFlowVerdict {
        let verdict = NEFilterNewFlowVerdict.pause()
        verdict.shouldReport = true
        return verdict
    }

    /// Decides a flow whose signatures were slow, once: when they are read, or when the patience ends.
    private func decideLate(_ id: UInt64) {
        guard !stopped, let tokens = late.removeValue(forKey: id), let entry = table.entry(id) else { return }
        let read = flowCode(app: tokens.app, program: tokens.program, read: code.kept)
        var facts = Self.facts(entry.value, app: read.app, program: read.program)
        facts.processes = Self.processes(tokens.app, tokens.program)
        if let allow = engine.newFlow(id, facts, process: read.token, now: Self.now(), time: Self.time()) {
            answer(flow: id, allow: allow)
        }
        arm()
    }

    func ended(_ uuid: UUID, bytesIn: UInt64, bytesOut: UInt64) {
        queue.async { [self] in
            guard !stopped, let id = table.id(uuid) else { return }
            late[id] = nil
            table.remove(id)
            engine.ended(id, bytesIn: bytesIn, bytesOut: bytesOut, time: Self.time())
            arm()
        }
    }

    // MARK: FlowControl, called by the engine on `queue`

    func answer(flow: UInt64, allow: Bool) {
        guard let paused = table.entry(flow)?.pausedAt else { return }
        let delay = resumeDelay(waited: Self.now() &- paused)
        if delay == 0 || stopped { return resume(flow, allow: allow) }
        queue.asyncAfter(deadline: .now() + .nanoseconds(Int(delay))) { [weak self] in
            self?.resume(flow, allow: allow)
            // A block that came meanwhile made a record that has to be sent.
            self?.arm()
        }
    }

    /// The nearest thing to ending a flow that was let through: a new verdict of "drop" for it. The header
    /// of updateFlow does not say that it acts on a flow that got a final allow.
    func end(flows: [UInt64]) {
        for id in flows {
            guard let entry = table.entry(id), entry.pausedAt == nil else { continue }
            provider?.update(entry.value, using: .drop(), for: .any)
        }
        log.notice("flows told to end: \(flows.count, privacy: .public)")
    }

    func lives(process: Data) -> Bool { CodeReader.alive(process) }

    private func resume(_ id: UInt64, allow asked: Bool) {
        guard let entry = table.resume(id), let paused = entry.pausedAt else { return }
        // A block rule may have come while the resume was put off.
        let allow = engine.resume(id, allow: asked, time: Self.time())
        let inTime = mayResume(entry.proto, waited: Self.now() &- paused)
        if inTime {
            let verdict: NEFilterNewFlowVerdict = allow ? .allow() : .drop()
            verdict.shouldReport = allow
            provider?.resumeFlow(entry.value, with: verdict)
        }
        if !allow || !inTime {
            table.remove(id)
            // Allowed too late, so it never went out.
            if allow { engine.expired(id, time: Self.time()) }
        }
    }

    // MARK: the timer

    /// One shot, only while something waits.
    private func arm() {
        guard !stopped else { return }
        let now = Self.now()
        var next = UInt64.max
        if engine.hasWork { next = min(now + Self.flushNanoseconds, engine.nextDeadline ?? .max) }
        if !engine.watching {
            nextLook = .max
        } else if nextLook == .max {
            nextLook = now + Self.lookNanoseconds
        }
        next = min(next, nextLook)
        // A timer that is due sooner stays, or many flows would push it off without end.
        guard next < due else { return }
        timer?.cancel()
        due = next
        let new = DispatchSource.makeTimerSource(queue: queue)
        new.schedule(deadline: .now() + .nanoseconds(Int(next > now ? next - now : 0)))
        new.setEventHandler { [weak self] in self?.fire() }
        timer = new
        new.resume()
    }

    private func fire() {
        timer?.cancel()
        timer = nil
        due = .max
        engine.tick(now: Self.now(), time: Self.time())
        if Self.now() >= nextLook {
            nextLook = .max
            look()
        }
        arm()
    }

    private func look() {
        let tokens = engine.watched
        looks.async { [weak self] in
            let dead = Set(tokens.filter { !CodeReader.alive($0) })
            guard !dead.isEmpty, let self else { return }
            self.queue.async { self.engine.ended(processes: dead) }
        }
    }

    // MARK: values

    private static func now() -> UInt64 { DispatchTime.now().uptimeNanoseconds }
    private static func time() -> Int64 { Int64(Date().timeIntervalSince1970) }

    /// The number and the version of each process behind a flow, as plain numbers. The one that opened the
    /// connection can be another than the app's.
    private static func processes(_ app: Data?, _ program: Data?) -> [CutProc] {
        var out: [CutProc] = []
        for data in [app, program] {
            guard let data, data.count == MemoryLayout<audit_token_t>.size else { continue }
            let token = data.withUnsafeBytes { $0.loadUnaligned(as: audit_token_t.self) }
            let proc = CutProc(
                pid: audit_token_to_pid(token), version: UInt32(bitPattern: audit_token_to_pidversion(token)))
            if proc.pid > 0, !out.contains(proc) { out.append(proc) }
        }
        return out
    }

    private static func facts(_ flow: NEFilterSocketFlow, app: CodeFacts?, program: CodeFacts?) -> FlowFacts {
        let remote: FlowEnd?
        let local: FlowEnd?
        if #available(macOS 15.0, *) {
            remote = end(flow.remoteFlowEndpoint)
            local = end(flow.localFlowEndpoint)
        } else {
            // The names Swift hides since macOS 15; macOS 14 has no others.
            remote = (flow.__remoteEndpoint as? __NWHostEndpoint).map { FlowEnd(host: $0.hostname, port: $0.port) }
            local = (flow.__localEndpoint as? __NWHostEndpoint).map { FlowEnd(host: $0.hostname, port: $0.port) }
        }
        return flowFacts(
            app: app, program: program, inbound: flow.direction == .inbound, socketProtocol: flow.socketProtocol,
            remote: remote, localPort: local?.port, hostname: flow.remoteHostname)
    }

    @available(macOS 15.0, *)
    private static func end(_ endpoint: Network.NWEndpoint?) -> FlowEnd? {
        guard case .hostPort(let host, let port)? = endpoint else { return nil }
        switch host {
        case .ipv4(let a): return FlowEnd(address: [UInt8](a.rawValue), port: port.rawValue)
        case .ipv6(let a): return FlowEnd(address: [UInt8](a.rawValue), port: port.rawValue)
        case .name(let name, _): return FlowEnd(host: name, port: String(port.rawValue))
        @unknown default: return nil
        }
    }
}

/// The content filter. It looks at no content: each flow is answered once, from memory.
@objc(PreenFilterProvider)
final class FilterProvider: NEFilterDataProvider, @unchecked Sendable {
    private let current = OSAllocatedUnfairLock<FilterRun?>(uncheckedState: nil)

    override func startFilter(completionHandler: @escaping (Error?) -> Void) {
        let run = FilterRun(provider: self)
        current.withLockUnchecked { $0 = run }
        // No rules of its own: every flow comes here, both ways. Loopback never does.
        let settings = NEFilterSettings(rules: [], defaultAction: .filterData)
        nonisolated(unsafe) let done = completionHandler
        apply(settings) { error in
            if error == nil { run.start() }
            done(error)
        }
    }

    override func stopFilter(with reason: NEProviderStopReason, completionHandler: @escaping () -> Void) {
        let run = current.withLockUnchecked { run in
            defer { run = nil }
            return run
        }
        run?.stop()
        completionHandler()
    }

    override func handleNewFlow(_ flow: NEFilterFlow) -> NEFilterNewFlowVerdict {
        guard let socket = flow as? NEFilterSocketFlow, let run = current.withLockUnchecked({ $0 }) else {
            return .allow()
        }
        return run.newFlow(socket)
    }

    override func handle(_ report: NEFilterReport) {
        guard report.event == .flowClosed, let uuid = report.flow?.identifier,
            let run = current.withLockUnchecked({ $0 })
        else { return }
        run.ended(uuid, bytesIn: UInt64(report.bytesInboundCount), bytesOut: UInt64(report.bytesOutboundCount))
    }
}
