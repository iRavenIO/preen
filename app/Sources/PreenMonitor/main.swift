import Darwin
import Dispatch
import Foundation
import PreenMonitorCore
import os

struct QueueClock: MonitorClock {
    private let queue = DispatchQueue(label: "monitor.clock", qos: .userInteractive, attributes: .concurrent)

    func now() -> UInt64 { ESFacts.nanoseconds(mach_absolute_time()) }

    func after(_ nanoseconds: UInt64, _ body: @escaping @Sendable () -> Void) {
        queue.asyncAfter(deadline: .now() + .nanoseconds(Int(clamping: nanoseconds)), execute: body)
    }
}

/// Makes the clients that are missing and says what came of it.
final class Clients: @unchecked Sendable {
    private let engine: MonitorEngine
    private let link: HelperLink
    private let clock: any MonitorClock
    private let log: Logger
    private let queue = DispatchQueue(label: "monitor.clients")
    // Used on `queue` only.
    private var programs: ESClientA?
    private var holds: ESClientB?
    private var follows: ESFollow?
    private var retrying = false
    private let follower: Follower

    init(engine: MonitorEngine, link: HelperLink, follower: Follower, clock: any MonitorClock, log: Logger) {
        self.follower = follower
        self.engine = engine
        self.link = link
        self.clock = clock
        self.log = log
    }

    func start() {
        queue.async { self.make() }
    }

    private func make() {
        var programsFailure: ClientFailure?
        var holdsFailure: ClientFailure?
        if programs == nil {
            switch ESClientA.make(engine: engine, log: log) {
            case .success(let made): programs = made
            case .failure(let failure): programsFailure = failure
            }
        }
        if holds == nil {
            switch ESClientB.make(engine: engine, log: log) {
            case .success(let made):
                holds = made
                // Told at once of what is held now.
                let log = log
                engine.onHeldChanged { add, remove in
                    for path in remove { made.release(path: path) }
                    var refused = 0
                    for path in add where !made.hold(path: path) { refused += 1 }
                    if refused > 0 { log.error("files not held: \(refused, privacy: .public)") }
                    return refused
                }
            case .failure(let failure): holdsFailure = failure
            }
        }
        // The third client only tells what happened. Its failure changes nothing else: nothing is followed then.
        var hears = false
        if programs != nil {
            if follows == nil {
                follows = ESFollow.make(follower: follower, log: log) { [weak self] in
                    self?.queue.async { self?.retry(MonitorStartup.retryNanoseconds) }
                }
            }
            hears = follows?.listen() ?? false
        }
        let step = MonitorStartup.step(programs: programsFailure, holds: holdsFailure, follows: hears)
        link.setState(step.state)
        if let wait = step.retryAfter { retry(wait) }
    }

    /// One retry waits at a time. Called on `queue`.
    private func retry(_ wait: UInt64) {
        if retrying { return }
        retrying = true
        clock.after(wait) { [self] in
            queue.async {
                self.retrying = false
                self.make()
            }
        }
    }
}

let log = Logger(subsystem: "dev.koushamad.preen.monitor", category: "monitor")
// Empty until the helper says which programs are Preen's own.
let decision = ExecDecision(ownTeamID: "", ownIdentifiers: [])
let clock = QueueClock()
let follower = Follower(clock: clock)
let link = HelperLink(
    build: MonitorStartup.build(Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion")), clock: clock,
    follower: follower
) { onMessage, onClosed in
    HelperConnection(onMessage: onMessage, onClosed: onClosed)
}
let engine = MonitorEngine(decision: decision, checker: link, clock: clock)
// The link has its engine before any client subscribes.
link.start(engine: engine)
let clients = Clients(engine: engine, link: link, follower: follower, clock: clock, log: log)
clients.start()
withExtendedLifetime(clients) { dispatchMain() }
