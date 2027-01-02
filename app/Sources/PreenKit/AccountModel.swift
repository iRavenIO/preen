import Foundation
import Observation

/// Signing in, making an account, signing out and deleting it. A late answer after
/// Cancel or a sign-out changes nothing. No password is kept here: it is passed in
/// by the view and goes straight to the service.
@MainActor
@Observable
public final class AccountModel {
    public enum State: Sendable, Equatable {
        /// No server is set up: nothing of the account is shown.
        case hidden
        case signedOut, working
        /// Who is signed in cannot be read just now. It is not the same as signed out.
        case unreadable
        case secondFactor(email: String)
        /// Somebody else set the password: the person chooses an own one.
        case newPassword(email: String)
        /// The address has to be proved from the mail.
        case proving(email: String)
        case signedIn(AccountUser)
    }

    /// How long the screen waits for the proved address, and the view keeps a password.
    public static let proofTime: TimeInterval = 15 * 60
    /// The least time between two looks for the proved address.
    public static let proofGap: TimeInterval = 5

    public private(set) var state: State
    public private(set) var problem: String?
    public private(set) var notice: String?
    public private(set) var canSendAgain = true
    /// Nil until the server answered, and while it is asked again.
    public private(set) var methods: SignInMethods?
    public private(set) var methodsProblem: String?
    /// The question before the account is deleted.
    public private(set) var confirmingDelete = false
    /// Who asked to delete and has to sign in once more.
    public private(set) var deleting: AccountUser?

    @ObservationIgnored public var onSignedIn: (@MainActor () -> Void)?
    @ObservationIgnored public var onSignedOut: (@MainActor () -> Void)?
    @ObservationIgnored private let service: AccountService
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var looks = 0
    @ObservationIgnored private var removing = false
    @ObservationIgnored private var asking = false
    @ObservationIgnored private var provingSince = Date.distantPast
    @ObservationIgnored private var lastAsked = Date.distantPast
    @ObservationIgnored private var waitUntil = Date.distantPast
    @ObservationIgnored private var listening: Task<Void, Never>?

    public init(service: AccountService, now: @escaping @Sendable () -> Date = { Date() }) {
        self.service = service
        self.now = now
        state = service.configured ? .signedOut : .hidden
    }

    public var user: AccountUser? {
        if case .signedIn(let user) = state { user } else { nil }
    }

    public var proofLeft: TimeInterval {
        max(0, Self.proofTime - now().timeIntervalSince(provingSince))
    }

    /// Reads who is signed in and listens for a sign-out from elsewhere.
    public func start() async {
        guard state != .hidden, listening == nil else { return }
        let changes = service.changes()
        listening = Task { [weak self] in
            for await change in changes where change == .signedOut { self?.signedOutElsewhere() }
        }
        let mine = generation
        await readWhoIsSignedIn(mine)
    }

    private func readWhoIsSignedIn(_ mine: Int) async {
        do {
            let user = try await service.current()
            guard mine == generation, state == .signedOut || state == .unreadable else { return }
            guard let user else { state = .signedOut; return }
            state = .signedIn(user)
            onSignedIn?()
        } catch {
            guard mine == generation, state == .signedOut else { return }
            state = .unreadable
        }
    }

    /// Asked each time the account screen appears; nothing of an earlier answer is shown.
    public func loadMethods() async {
        guard state != .hidden else { return }
        looks += 1
        let mine = looks
        methods = nil
        methodsProblem = nil
        if state == .unreadable { await readWhoIsSignedIn(generation) }
        do {
            let found = try await service.methods()
            if mine == looks { methods = found }
        } catch {
            if mine == looks { methodsProblem = words(error) }
        }
    }

    /// Ends a sign-in in progress; for a change of the server.
    public func end() async {
        await cancel()
        stop()
    }

    public func stop() {
        listening?.cancel()
        listening = nil
        generation += 1
    }

    public func signedOutElsewhere() {
        // Deleting ends the session itself, and a sign-in in progress has its own answer.
        guard !removing, deleting == nil, user != nil else { return }
        leave(AccountText.words(.signedOut))
    }

    public func signIn(email: String, password: String) async {
        guard state == .signedOut else { return }
        guard let address = AccountText.address(email) else { return fail(.badAddress) }
        guard !password.isEmpty else { return fail(.wrongPassword) }
        await run(back: .signedOut) { mine in
            let step = try await self.service.signIn(email: address, password: password)
            try await self.advance(step, address, mine)
        }
    }

    public func secondFactor(code: String) async {
        guard case .secondFactor(let email) = state else { return }
        let code = code.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let code = Self.factor(code) else {
            problem = AccountText.badCode
            return
        }
        await run(back: state) { mine in
            let step = try await self.service.secondFactor(code)
            try await self.advance(step, email, mine)
        }
    }

    public func newPassword(_ password: String) async {
        guard case .newPassword(let email) = state else { return }
        guard !password.isEmpty else { return fail(.passwordRules(min: nil, max: nil)) }
        await run(back: state) { mine in
            let step = try await self.service.newPassword(password)
            try await self.advance(step, email, mine)
        }
    }

    /// Six digits, or a recovery code: ten letters and digits of base 32, in two
    /// halves. Case, spaces and hyphens do not matter to the server.
    static func factor(_ text: String) -> String? {
        let bare = text.lowercased().filter { $0 != " " && $0 != "-" }
        let digits = bare.count == 6 && bare.allSatisfy { ("0"..."9").contains($0) }
        let recovery = bare.count == 10 && bare.allSatisfy { ("a"..."z").contains($0) || ("2"..."7").contains($0) }
        return digits || recovery ? bare : nil
    }

    public func signInWithProvider() async {
        guard state == .signedOut else { return }
        await run(back: .signedOut) { mine in
            let user = try await self.service.signInWithProvider()
            guard mine == self.generation else { return await self.undo(user) }
            await self.completed(user)
        }
    }

    public func register(email: String, name: String, password: String) async {
        guard state == .signedOut, deleting == nil, methods?.registration == true else { return }
        guard let address = AccountText.address(email) else { return fail(.badAddress) }
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty, !password.isEmpty else { return fail(.refused) }
        await run(back: .signedOut) { mine in
            try await self.service.register(email: address, name: name, password: password)
            guard mine == self.generation else { return }
            self.prove(address)
        }
    }

    /// Signs in anew, and goes on when the address is proved. `password` is what
    /// the view still holds; without it the person signs in by hand.
    public func checkProof(password: String) async {
        guard case .proving(let email) = state, !asking else { return }
        guard proofLeft > 0, !password.isEmpty else { return await endProof() }
        let time = now()
        guard time.timeIntervalSince(lastAsked) >= Self.proofGap, time >= waitUntil else { return }
        lastAsked = time
        asking = true
        defer { asking = false }
        let mine = generation
        do {
            let step = try await service.checkProof(email: email, password: password)
            guard mine == generation else { return }
            problem = nil
            notice = nil
            switch step {
            case .proveAddress, .proveAddressNoMail: notice = AccountText.notConfirmed
            case .later(let seconds):
                waitUntil = now().addingTimeInterval(seconds)
                problem = AccountText.words(.tooManyTries)
            case .secondFactor: state = .secondFactor(email: email)
            case .newPassword: state = .newPassword(email: email)
            case .ready: await run(back: state) { mine in try await self.advance(step, email, mine) }
            }
        } catch {
            guard mine == generation else { return }
            let found = error as? AccountProblem ?? .other
            if found == .offline || found == .tooManyTries { problem = AccountText.words(found) }
            else { await service.cancel(); leave(AccountText.words(found)) }
        }
    }

    /// The wait is over: the sign-in is the way on, not another registration.
    public func endProof() async {
        guard case .proving = state else { return }
        generation += 1
        state = .signedOut
        problem = nil
        notice = AccountText.openThenSignIn
        await service.cancel()
    }

    public func sendAgain() async {
        guard case .proving = state else { return }
        await tell(AccountText.mailSent) { try await self.service.sendAgain() }
    }

    public func forgotPassword(email: String) async {
        guard state == .signedOut else { return }
        guard let address = AccountText.address(email) else { return fail(.badAddress) }
        await tell(AccountText.resetSent) { try await self.service.forgotPassword(email: address) }
    }

    private func tell(_ said: String, _ work: () async throws -> Void) async {
        let mine = generation
        problem = nil
        notice = nil
        do {
            try await work()
            if mine == generation { notice = said }
        } catch {
            if mine == generation { problem = words(error) }
        }
    }

    private func fail(_ found: AccountProblem) {
        notice = nil
        problem = AccountText.words(found)
    }

    private func run(back: State, _ work: (Int) async throws -> Void) async {
        generation += 1
        let mine = generation
        state = .working
        problem = nil
        notice = nil
        do { try await work(mine) } catch {
            guard mine == generation else { return }
            state = back
            if error as? AccountProblem != .cancelled { problem = words(error) }
        }
    }

    private func prove(_ email: String, canSend: Bool = true) {
        provingSince = now()
        lastAsked = provingSince
        canSendAgain = canSend
        state = .proving(email: email)
    }

    private func advance(_ step: AccountStep, _ email: String, _ mine: Int) async throws {
        guard mine == generation else { return }
        switch step {
        case .secondFactor: state = .secondFactor(email: email)
        case .newPassword: state = .newPassword(email: email)
        case .proveAddress: prove(email)
        case .proveAddressNoMail: prove(email, canSend: false)
        case .later: throw AccountProblem.tooManyTries
        case .ready:
            let user = try await service.finish()
            guard mine == generation else { return await undo(user) }
            await completed(user)
        }
    }

    private func completed(_ user: AccountUser) async {
        state = .signedIn(user)
        guard let asked = deleting else {
            onSignedIn?()
            return
        }
        deleting = nil
        guard user.id == asked.id else {
            problem = AccountText.otherAccount
            onSignedIn?()
            return
        }
        await remove(user, again: false)
        await checkSession()
    }

    /// A sign-in that ended after the person gave it up: it does not stay.
    private func undo(_ user: AccountUser) async {
        switch state {
        case .signedOut, .working, .secondFactor, .newPassword, .proving:
            try? await service.signOut()
        // Cancel while deleting, and another account came in: the page would name the wrong one.
        case .signedIn(let shown) where shown.id != user.id:
            leave(AccountText.words(.signedOut))
            try? await service.signOut()
        default:
            break
        }
    }

    public func cancel() async {
        switch state {
        case .working, .secondFactor, .newPassword, .proving: break
        case .signedOut where deleting != nil: break
        default: return
        }
        generation += 1
        problem = nil
        notice = nil
        // Deleting was given up: the person is still signed in.
        state = deleting.map { .signedIn($0) } ?? .signedOut
        deleting = nil
        await service.cancel()
        await checkSession()
    }

    /// A session that ended while its word could not be heard.
    private func checkSession() async {
        guard case .signedIn = state, deleting == nil, !removing else { return }
        let mine = generation
        // A read that fails keeps what is shown: the next look reads again.
        do {
            if try await service.current() == nil, mine == generation { leave(AccountText.words(.signedOut)) }
        } catch {}
    }

    public func signOut() async {
        guard let user, !removing else { return }
        leave(nil)
        let mine = generation
        do { try await service.signOut() } catch AccountProblem.keptOnDevice {
            // Nothing was removed: still signed in.
            guard mine == generation else { return }
            state = .signedIn(user)
            problem = AccountText.words(.keptOnDevice)
            onSignedIn?()
        } catch {
            if mine == generation { problem = AccountText.signOutUnsure }
        }
    }

    public func askDelete() {
        if user != nil, !removing { confirmingDelete = true }
    }

    public func keepAccount() { confirmingDelete = false }

    public func delete() async {
        guard confirmingDelete, let user else { return }
        confirmingDelete = false
        await remove(user, again: true)
        await checkSession()
    }

    private func remove(_ user: AccountUser, again: Bool) async {
        let mine = generation
        removing = true
        problem = nil
        notice = nil
        defer { removing = false }
        // Only the account the person was asked about.
        let current: AccountUser?
        do { current = try await service.current() } catch {
            if mine == generation { problem = AccountText.unreadable }
            return
        }
        guard current?.id == user.id else {
            if mine == generation { leave(AccountText.words(.signedOut)) }
            return
        }
        guard mine == generation else { return }
        do {
            try await service.deleteAccount()
            if mine == generation { leave(nil) }
        } catch AccountProblem.signInAgain where again {
            guard mine == generation else { return }
            deleting = user
            state = .signedOut
            problem = AccountText.words(.signInAgain)
        } catch AccountProblem.signedOut {
            if mine == generation { leave(AccountText.words(.signedOut)) }
        } catch {
            if mine == generation { problem = words(error) }
        }
    }

    private func leave(_ words: String?) {
        generation += 1
        deleting = nil
        confirmingDelete = false
        notice = nil
        state = .signedOut
        problem = words
        onSignedOut?()
    }

    private func words(_ error: Error) -> String {
        AccountText.words(error as? AccountProblem ?? .other)
    }
}
