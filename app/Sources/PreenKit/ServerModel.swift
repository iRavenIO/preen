import Foundation
import Observation

/// What the server model asks the network. `PreenAccount` is the one that answers.
public protocol ServerConnector: Sendable {
    /// `app.json` of this address.
    func facts(_ address: URL) async throws -> ServerFacts
    /// The account of this server and, with a space, its files. Connects nowhere by itself.
    @MainActor func account(_ address: URL, facts: ServerFacts) -> (service: AccountService, source: DataSource?)?
    /// Removes the session made at this address by this client from this Mac and
    /// has it revoked there, without waiting for that. False: it is still here.
    func release(_ address: URL, client: String) async -> Bool
}

/// Owns what belongs to one server: the account and the updates. A change of the
/// address replaces them; the views observe this object.
@MainActor
@Observable
public final class ServerModel {
    public enum Status: Sendable, Equatable { case looking, unreachable, managedWrong, ready }

    static let lastAddressKey = "serverLastAddress"
    static let offerKey = "accountOfferShown"
    static let sessionsKey = "accountSessions"

    /// Where a session was really made. No secret.
    struct Held: Codable, Equatable {
        var address: String
        var client: String
    }

    public private(set) var setting: ServerSetting
    public private(set) var status = Status.looking
    /// What to say while `status` is `unreachable`.
    public private(set) var whyUnreachable = ServerText.unreachable
    public private(set) var account: AccountModel?
    /// Nil while there is no server or it has no data.
    public private(set) var updates: DataUpdateModel?
    /// What the engine says about the data, for the page also without a server.
    public private(set) var kinds: [DataState.Kind] = []
    /// Why the address that was typed is refused.
    public private(set) var addressProblem: String?
    /// Whether this build lets the server be chosen. Only a build for companies does.
    public let choosable: Bool
    /// The window for signing in is asked for: by the row of the sidebar and by each button that leads to the account.
    public var showsAccount = false
    /// The offer of an account was not shown yet.
    public private(set) var offerPending: Bool

    /// Told each kind of data the engine installed.
    @ObservationIgnored public var onNewData: (@MainActor (String) -> Void)?
    @ObservationIgnored private var facts: ServerFacts?
    /// The address the parts in use were made for.
    @ObservationIgnored private var current: URL?
    @ObservationIgnored private var work: Task<Void, Never>?
    @ObservationIgnored private let managed: ManagedSettings
    @ObservationIgnored private let environment: [String: String]
    @ObservationIgnored private let store: PreferenceStore
    @ObservationIgnored private let engine: DataEngine
    @ObservationIgnored private let helper: HelperDataInstalling?
    @ObservationIgnored private let connector: ServerConnector

    public init(connector: ServerConnector, store: PreferenceStore, engine: DataEngine,
                helper: HelperDataInstalling? = nil, managed: ManagedSettings = SystemManagedSettings(),
                environment: [String: String] = [:], choosable: Bool = false) {
        self.connector = connector; self.store = store; self.engine = engine; self.choosable = choosable
        self.helper = helper; self.managed = managed; self.environment = environment
        setting = ServerSetting.read(managed: managed, store: store, environment: environment, choosable: choosable)
        offerPending = !store.bool(forKey: Self.offerKey)
    }

    /// Reads the data in use. No connection.
    public func refreshData() async {
        if let state = try? await engine.dataState() { kinds = state.kinds }
        await updates?.refresh()
    }

    /// True while the setup is, or may still come, on screen: it is the offer, so none comes on top of it.
    public var offerHeld = false

    /// The offer comes once, and only when the server answered and nobody is signed in.
    public var offers: Bool { !offerHeld && offerPending && status == .ready && account?.state == .signedOut }

    public func offerShown() {
        offerPending = false
        store.set(true, forKey: Self.offerKey)
    }

    /// At the start, and each time the account screen appears.
    public func look() async { await next { await self.apply() } }

    /// The person's own address. A wrong one is refused and the one in use stays.
    public func use(address text: String) async {
        guard choosable, !setting.isManaged else { return }
        guard let url = ServerSetting.check(text) else {
            addressProblem = ServerText.wrongAddress
            return
        }
        addressProblem = nil
        store.set(url.absoluteString, forKey: ServerSetting.chosenKey)
        work?.cancel()
        await look()
    }

    public func useStandard() async {
        guard choosable, !setting.isManaged else { return }
        addressProblem = nil
        store.set(nil as String?, forKey: ServerSetting.chosenKey)
        work?.cancel()
        await look()
    }

    /// Data that waited for the helper goes to it now.
    public func helperBecameReady(build: String = "") {
        if !build.isEmpty { store.set(build, forKey: DataUpdateModel.helperBuildKey) }
        if let updates { Task { await updates.sendBehind() } }
    }

    /// At quit.
    public func stop() {
        work?.cancel()
        updates?.stop()
        account?.stop()
    }

    /// One change at a time.
    private func next(_ body: @escaping @MainActor () async -> Void) async {
        let old = work
        let task = Task {
            await old?.value
            await body()
        }
        work = task
        await task.value
    }

    private func apply() async {
        setting = ServerSetting.read(managed: managed, store: store, environment: environment, choosable: choosable)
        guard let address = setting.address else {
            // Nothing connects, and nothing is asked of the server used before.
            await leave()
            status = .managedWrong
            return
        }
        if let last = store.string(forKey: Self.lastAddressKey), last != address.absoluteString {
            // Files that could not be cleared belong to the earlier server: the address stays, so the next look tries again.
            if await forget() { store.set(address.absoluteString, forKey: Self.lastAddressKey) }
        } else {
            store.set(address.absoluteString, forKey: Self.lastAddressKey)
        }
        await release { $0.address != address.absoluteString }
        if let client = setting.client, let space = setting.space {
            await build(address, ServerFacts(client: client, space: space))
            return
        }
        if account == nil, let kept = ServerFacts.kept(for: address, in: store) {
            await build(address, merged(kept))
        }
        if account == nil { status = .looking }
        do {
            let found = try await connector.facts(address)
            guard !Task.isCancelled else { return }
            found.keep(for: address, in: store)
            await build(address, merged(found))
        } catch {
            guard account == nil, !Task.isCancelled else { return }
            whyUnreachable = switch error as? ServerFactsProblem {
            case .missing: ServerText.noAccount
            case .unreadable: ServerText.unreadable
            case nil: ServerText.unreachable
            }
            status = .unreachable
        }
    }

    private func merged(_ found: ServerFacts) -> ServerFacts {
        ServerFacts(client: setting.client ?? found.client, space: setting.space ?? found.space)
    }

    private func build(_ address: URL, _ found: ServerFacts) async {
        let same = account != nil && current == address && facts == found
        if !same { await leave() }
        let used = Held(address: address.absoluteString, client: found.client)
        await release { $0 != used }
        if same {
            status = .ready
            return
        }
        guard let made = connector.account(address, facts: found) else {
            whyUnreachable = ServerText.unreadable
            status = .unreachable
            return
        }
        let account = AccountModel(service: made.service)
        let updates = made.source.map { source in
            DataUpdateModel(engine: engine, source: source, helper: helper, store: store,
                            user: { [weak account] in account?.user?.id })
        }
        // Updates look by themselves only while somebody is signed in.
        account.onSignedIn = { [weak self, weak updates] in
            self?.record(used)
            updates?.start()
        }
        account.onSignedOut = { [weak updates] in updates?.stop() }
        updates?.onSignedOut = { [weak account] in account?.signedOutElsewhere() }
        updates?.onInstalled = { [weak self] kind in self?.onNewData?(kind) }
        current = address
        facts = found
        self.account = account
        self.updates = updates
        await account.start()
        status = .ready
    }

    /// Ends a download and a sign-in first.
    private func leave() async {
        status = .looking
        await updates?.end()
        if let account {
            await account.end()
        }
        account = nil
        updates = nil
        facts = nil
        current = nil
    }

    /// The address changed: nothing of the old server waits, no last look. Its
    /// session is released with the others.
    /// False when the files could not be cleared.
    private func forget() async -> Bool {
        if account != nil { await leave() }
        DataUpdateModel.forget(in: store)
        do { try await engine.dataClear(); return true } catch { return false }
    }

    private var held: [Held] {
        get { store.string(forKey: Self.sessionsKey).flatMap { try? JSONDecoder().decode([Held].self, from: Data($0.utf8)) } ?? [] }
        set {
            let text = newValue.isEmpty ? nil : (try? JSONEncoder().encode(newValue)).map { String(decoding: $0, as: UTF8.self) }
            store.set(text, forKey: Self.sessionsKey)
        }
    }

    private func record(_ session: Held) {
        if !held.contains(session) { held.append(session) }
    }

    /// Releases the sessions of an earlier server or client, each where it was
    /// made. A silent server holds nothing up. One that this Mac could not remove
    /// is tried again at the next look.
    private func release(_ old: (Held) -> Bool) async {
        for session in held where old(session) {
            guard let address = URL(string: session.address),
                  await connector.release(address, client: session.client) else { continue }
            held.removeAll { $0 == session }
        }
    }
}
