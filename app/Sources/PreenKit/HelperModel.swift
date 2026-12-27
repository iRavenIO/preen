import Foundation
import Observation

/// The root helper as the app sees it: its state, and the three things a person can
/// do about it (install, remove, and the update the app does by itself). It
/// registers nothing at launch and nothing on its own except an update,
/// which only runs when the person already approved the helper. Install and
/// remove run only from a button.
@MainActor
@Observable
public final class HelperModel {
    public private(set) var state: HelperState
    /// What macOS says about the registration.
    public private(set) var serviceStatus: HelperServiceStatus
    /// The last answer of `hello`, kept while the helper is `ready`.
    public private(set) var hello: HelperHello?
    /// A short sentence about the last failed action. Nil when there is none.
    public private(set) var message: String?
    /// True after an update, until the next refresh.
    public private(set) var updatedNote = false
    /// An action or a refresh is running.
    public private(set) var busy = false

    /// Called when the state or the build of a ready helper changes. The relay uses it to tell
    /// the engine. It runs on the main actor, after the state is set.
    @ObservationIgnored public var onChange: (@MainActor (_ ready: Bool, _ build: String) -> Void)?
    @ObservationIgnored private var told: (Bool, Bool, String)?
    /// Says whether the relay has a call open. The helper is not updated while it has: an update
    /// unregisters the helper, which would end a scan or a run that is moving items.
    @ObservationIgnored public var hasOpenCalls: (@MainActor () -> Bool)?
    /// Turns real-time protection off before the helper is removed: the monitor cannot work without it.
    /// Nil means the helper may go, a sentence says why it stays. A reinstall or an update never calls it.
    @ObservationIgnored public var beforeRemove: (@MainActor () async -> String?)?
    /// What is left to say after a removal, such as a restart that finishes it.
    @ObservationIgnored public var noteAfterRemove: (@MainActor () -> String?)?
    /// Whether the firewall is on, for the question of Remove Helper.
    @ObservationIgnored var hasFirewall: (@MainActor () -> Bool)?
    /// Removals that wait for their answer: a read beside one would use old facts.
    @ObservationIgnored private var removals = 0
    /// The clock of the wait before a removal. A test puts its own in.
    @ObservationIgnored var limits: any MemoryTicker = SystemTicker()
    /// Counts the presses, so that an answer of an older one changes nothing.
    @ObservationIgnored private var press = 0
    /// Set once the extensions were looked at while no helper is there.
    @ObservationIgnored private var lookedWithoutHelper = false
    /// Whether the removal has an extension to turn off, and the look that finds out.
    @ObservationIgnored public var hasExtension: (@MainActor () -> Bool)?
    /// The same for the network filter's extension.
    @ObservationIgnored public var hasFilter: (@MainActor () -> Bool)?
    @ObservationIgnored public var lookForExtension: (@MainActor () async -> Void)?
    /// True once the state has been read once.
    @ObservationIgnored public private(set) var checked = false

    @ObservationIgnored private let service: HelperService
    @ObservationIgnored private let client: HelperClient
    @ObservationIgnored private let appBuild: String
    @ObservationIgnored private let bundlePath: String
    @ObservationIgnored private let helloTimeout: Duration
    /// How long `hello` is asked after a press or an update, before the helper counts as not started.
    @ObservationIgnored private let settle: Duration
    /// The pause between tries. Tests pass one that returns at once.
    @ObservationIgnored private let sleep: @Sendable (Duration) async -> Void
    /// Times each try of `hello`. Tests pass a clock of their own.
    @ObservationIgnored private let now: @Sendable () -> ContinuousClock.Instant
    @ObservationIgnored private var updateTries = 0
    @ObservationIgnored private var counter = 0

    public init(service: HelperService, client: HelperClient, appBuild: String, bundlePath: String,
                helloTimeout: Duration = .seconds(10), settle: Duration = .seconds(20),
                sleep: @escaping @Sendable (Duration) async -> Void = { try? await Task.sleep(for: $0) },
                now: @escaping @Sendable () -> ContinuousClock.Instant = { ContinuousClock.now }) {
        self.service = service; self.client = client; self.appBuild = appBuild; self.bundlePath = bundlePath
        self.helloTimeout = helloTimeout; self.settle = settle; self.sleep = sleep; self.now = now
        let status = service.status
        self.serviceStatus = status
        self.state = HelperRules.state(HelperFacts(hasTeam: client.ownTeam() != nil, inPlace: HelperPlace.isApplications(bundlePath),
                                                   status: status, appBuild: appBuild, appBundlePath: bundlePath))
    }

    /// The model of the real app: the real registration, the real connection, and the
    /// build and place of the running bundle.
    /// `client` is the one connection the window and the relay share.
    public static func live(client: HelperClient = XPCHelperClient(), bundle: Bundle = .main) -> HelperModel {
        let build = bundle.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? ""
        return HelperModel(service: SystemHelperService(), client: client, appBuild: build, bundlePath: bundle.bundlePath)
    }

    /// The row of text and buttons for the state now.
    public var row: HelperText.Row {
        HelperText.row(state, canRemove: serviceStatus == .enabled || serviceStatus == .requiresApproval)
    }

    /// The access lines, while the helper is ready.
    public var accessLines: [String] {
        guard state == .ready, let hello else { return [] }
        return HelperText.accessLines(hello.access)
    }

    /// What the helper can read, in one line, while it is ready.
    public var plainAccess: String? { state == .ready ? (hello?.access).map(HelperText.plainAccess) : nil }
    /// True when Full Disk Access has to be switched on for the helper.
    public var needsAccess: Bool { state == .ready && ((hello?.access).map(HelperText.needsAccess) ?? false) }

    /// The text of the confirmation of Remove Helper.
    public var removeMessage: String {
        HelperText.removeMessage(extensionThere: hasExtension?() ?? false, filterThere: hasFilter?() ?? false,
                                 firewallOn: hasFirewall?() ?? false)
    }

    // MARK: Actions

    /// Reads the status, and when the helper is enabled asks it `hello`. Runs when
    /// Settings opens and when the app comes to the front. It registers nothing,
    /// except that it updates an approved helper whose build differs (7.3).
    public func refresh() async {
        guard !busy, removals == 0 else { return }
        busy = true; defer { busy = false }
        updatedNote = false
        await reload()
        checked = true
    }

    /// Waits for the first read of the state, making it when none is going: the engine is told the real
    /// state before the first scan can start. It waits at most `limit`.
    public func ensureChecked(limit: Duration = .seconds(12)) async {
        if checked { return }
        if !busy { await refresh(); return }
        let end = ContinuousClock.now + limit
        while !checked, ContinuousClock.now < end { try? await Task.sleep(for: .milliseconds(50)) }
    }

    /// The Install Helper button (7.2): wrong place and unsigned first, then register. A helper that is
    /// registered already but silent is reinstalled: one path for both buttons.
    public func installHelper() async {
        guard !busy else { return }
        press += 1
        busy = true; defer { busy = false }
        updatedNote = false
        message = nil
        let before = facts(.notAsked)
        guard before.hasTeam, before.inPlace else { apply(before); return }
        if before.status == .enabled { await reinstallSteps(); return }
        updateTries = 0
        showStarting()
        var failure: String?
        do { try service.register() } catch { failure = HelperText.installFailed(Self.reason(error)) }
        await reload(settling: true)
        // "Needs approval" is not a failure: the steps for it are on the screen.
        if let failure, state == .notInstalled { message = failure }
    }

    /// The Remove Helper button, after its confirmation (7.5).
    public func removeHelper() async {
        guard !busy else { return }
        press += 1
        let mine = press
        removals += 1
        defer { removals -= 1 }
        busy = true; defer { if mine == press { busy = false } }
        updatedNote = false
        message = nil
        // First, and `busy` stays: with a sentence the helper is left as it is. macOS answers in its own time, so
        // after a minute the buttons are free again and the line says where the answer is waited for.
        let limits = self.limits
        let slow = Task { [weak self] in
            try await limits.sleep(MonitorText.answerLimit)
            guard !Task.isCancelled, let self, mine == self.press else { return }
            self.busy = false
            self.message = MonitorText.waiting
        }
        let refusal = await beforeRemove?()
        slow.cancel()
        // Another press has begun since: it has the helper now.
        guard mine == press else { return }
        if message == MonitorText.waiting { message = nil }
        busy = true
        if let refusal { message = refusal; return }
        updateTries = 0
        let failure = await unregister()
        await reload()
        // After the read, which sets the message.
        message = failure ?? noteAfterRemove?()
    }

    /// The Reinstall Helper button, for a helper that does not answer: the registration is removed and made
    /// again in one press, and `hello` is asked until the helper answers or the settle time is over. A removal
    /// that fails while the helper is still registered stops there, with its reason.
    public func reinstallHelper() async {
        guard !busy else { return }
        press += 1
        busy = true; defer { busy = false }
        updatedNote = false
        message = nil
        let before = facts(.notAsked)
        guard before.hasTeam, before.inPlace else { apply(before); return }
        await reinstallSteps()
    }

    /// The body of a reinstall. The caller holds `busy` for the whole press.
    private func reinstallSteps() async {
        updateTries = 0
        showStarting()
        var failure: String?
        let status = service.status
        if status == .notRegistered || status == .notFound {
            // Nothing to remove: a plain register, as Install Helper does.
            do { try service.register() } catch { failure = HelperText.installFailed(Self.reason(error)) }
        } else if let removeFailure = await unregister() {
            failure = removeFailure
        } else {
            failure = await registerAfterUnregister()
        }
        await reload(settling: true)
        // "Needs approval" is not a failure: the steps for it are on the screen.
        if let failure, state != .needsApproval, state != .ready { message = failure }
    }

    /// Unregisters. Returns the failure to show, or nil. An unregister that throws but leaves nothing
    /// registered did its work.
    private func unregister() async -> String? {
        do { try await service.unregister() } catch {
            let after = service.status
            if after == .notRegistered || after == .notFound { return nil }
            return HelperText.removeFailed(Self.reason(error))
        }
        return nil
    }

    /// Registers right after an unregister. launchd can still be dropping the old job, so a throw is tried
    /// again, up to `registerTries` times, `registerPause` apart. Only the last failure is returned. A throw
    /// that leaves the helper waiting for approval is not tried again: approval is the person's step.
    private func registerAfterUnregister() async -> String? {
        var failure: String?
        for attempt in 1...Self.registerTries {
            do { try service.register(); return nil } catch {
                failure = HelperText.installFailed(Self.reason(error))
                if service.status == .requiresApproval || attempt == Self.registerTries { break }
                await sleep(Self.registerPause)
            }
        }
        return failure
    }

    static let registerTries = 3
    static let registerPause: Duration = .seconds(1)
    /// The pause after a try of `hello` that failed at once, while the helper settles.
    static let settlePause: Duration = .milliseconds(500)

    // MARK: Steps

    private func facts(_ hello: HelloProbe) -> HelperFacts {
        HelperFacts(hasTeam: client.ownTeam() != nil, inPlace: HelperPlace.isApplications(bundlePath), status: service.status,
                    hello: hello, appBuild: appBuild, appBundlePath: bundlePath, updateTries: updateTries)
    }

    /// Sets the state from facts. An `interim` set (a read has begun, or has had its first silence) never changes a
    /// helper that is ready or that answered `notAdmin`: only the result of a finished read does.
    private func apply(_ f: HelperFacts, interim: Bool = false) {
        if interim, state == .ready || state == .notAdmin { return }
        serviceStatus = f.status
        state = HelperRules.state(f)
        if case .answered(let h) = f.hello, state == .ready { hello = h } else if state != .ready { hello = nil }
        // A ready helper has nothing left to say about an earlier press.
        if state == .ready { message = nil }
        tell()
    }

    /// A press has begun: the row shows the spinner and "Starting the helper." until the press ends.
    private func showStarting() {
        if state == .ready { return }
        state = .starting
        hello = nil
        tell()
    }

    private func tell() {
        // `notAdmin` counts as a change of its own: the relay then carries the questions.
        let now = (state == .ready, state == .notAdmin, state == .ready ? (hello?.build ?? "") : "")
        if told == nil || told! != now {
            told = now
            onChange?(now.0, now.2)
        }
    }

    /// `settling` asks `hello` for the settle time (a press or an update); a plain read gives up after two silences.
    private func reload(settling: Bool = false) async {
        message = nil
        var f = facts(.notAsked)
        guard f.hasTeam, f.inPlace, f.status == .enabled else {
            // Nothing to ask: these facts are the result of the read.
            apply(f)
            if f.status != .enabled {
                updateTries = 0
                // An extension that waits for a restart is told by macOS, so the line is there after Preen was opened again.
                if !lookedWithoutHelper { lookedWithoutHelper = true; await lookForExtension?() }
                message = noteAfterRemove?()
            }
            return
        }
        apply(f, interim: true)
        f.hello = await askHello(settling: settling)
        f.updateTries = updateTries
        apply(f)
        if state == .updating {
            // Not while the relay carries a call: it is looked at again shortly, not only when the app comes to the front.
            if hasOpenCalls?() == true { updateLater(); return }
            await update(from: f)
        }
        if state == .ready { updateTries = 0 }
    }

    /// Reads again until the open calls have ended and the helper is updated, at most `laterTries` times.
    private func updateLater() {
        guard later == nil else { return }
        later = Task { [weak self] in
            for _ in 0..<Self.laterTries {
                guard let pause = self?.sleep else { return }
                await pause(Self.laterPause)
                guard let self, self.state == .updating else { break }
                if self.hasOpenCalls?() != true { await self.refresh() }
            }
            self?.later = nil
        }
    }

    static let laterTries = 300
    static let laterPause: Duration = .seconds(2)
    @ObservationIgnored private var later: Task<Void, Never>?

    /// Unregister, wait for it, register, then `hello` again. Approval is
    /// kept. A helper that is still different is `noAnswer`.
    private func update(from before: HelperFacts) async {
        updateTries += 1
        if let failure = await unregister() {
            message = failure
            var f = facts(before.hello); f.updateTries = updateTries
            apply(f)
            return
        }
        if let failure = await registerAfterUnregister() { message = failure }
        var f = facts(.notAsked)
        guard f.status == .enabled else { apply(f); return }
        apply(f, interim: true)
        f.hello = await askHello(settling: true)
        f.updateTries = updateTries
        apply(f)
        if state == .ready { updatedNote = true }
    }

    /// `hello`, tried until it answers or has been silent the allowed number of times. While `settling`
    /// (after a press or an update) it is tried until it answers or refuses, or the settle time is over,
    /// with a short pause after a try that failed at once: a new helper is not started yet. The state stays
    /// `starting` all that time, never `noAnswer`.
    private func askHello(settling: Bool = false) async -> HelloProbe {
        var silent = 0
        // Real time of the tries plus the pauses asked for, so a test's instant pause still moves time on.
        var spent: Duration = .zero
        while true {
            counter += 1
            let request = HelperWire.helloRequest(id: "app-\(counter)")
            let began = now()
            switch await client.send(request, timeout: helloTimeout) {
            case .success(let reply):
                switch HelperWire.decodeHelloReply(reply.reply) {
                case .hello(let h)?: return .answered(h)
                case .error(let e)?: return .refused(code: e.code)
                case nil: silent += 1
                }
            case .failure:
                silent += 1
            }
            if settling {
                let took = now() - began
                spent += took
                if spent >= settle { return .silent(times: max(silent, HelperRules.silentLimit)) }
                apply(facts(.silent(times: 1)), interim: true)
                if took < Self.settlePause {
                    await sleep(Self.settlePause)
                    spent += Self.settlePause
                }
                continue
            }
            if silent >= HelperRules.silentLimit { return .silent(times: silent) }
            // The first silence leaves the state at `starting` while the second try runs.
            apply(facts(.silent(times: silent)), interim: true)
        }
    }

    private static func reason(_ error: Error) -> String {
        let text = (error as NSError).localizedDescription
        return text.hasSuffix(".") ? text : text + "."
    }
}
