import Foundation
import Odin
import PreenKit

/// The account at Odin, with an address and a password or through a provider. No
/// error of the library goes further than its kind, so no word of the server is
/// shown or logged. No password is kept.
public actor OdinAccount: AccountService {
    /// Where an earlier build kept the mail address. It is removed.
    static let oldEmailKey = "accountEmail"

    public nonisolated let configured = true
    private nonisolated let odin: OdinClient
    private let tokens: NamedStore?
    private var direct: DirectSignIn?
    /// A sign-in that waits for the address, to send the mail again. The library
    /// hides the secret of its own, so this one is the app's.
    private var waiting: (transaction: String, secret: String)?
    /// Who was signed in when the sign-in began.
    private var before: String?
    /// The address of the sign-in, and of who is signed in. In memory only.
    private var email = ""
    private var known: (id: String, email: String)?
    /// Grows with each sign-in and each Cancel: a late answer sees that it was given up.
    private var number = 0
    /// The sign-in in progress asked for a second factor.
    private var factorAsked = false
    private var finishing: Task<User, Error>?
    /// The provider's sheet that is open: cancelling the task closes it.
    private var sheet: Task<User, Error>?

    init(_ odin: OdinClient, store: PreferenceStore, tokens: NamedStore? = nil) {
        self.odin = odin
        self.tokens = tokens
        if store.string(forKey: Self.oldEmailKey) != nil { store.set(nil as String?, forKey: Self.oldEmailKey) }
    }

    public func current() async throws -> AccountUser? {
        guard let user = try await odin.auth.ready() else { return nil }
        if known?.id != user.id || known?.email.isEmpty == true {
            let info = try? await HeimdallRaw.getUserinfo(over: odin.http)
            if let info, info.sub == user.id { known = (user.id, info.email ?? "") }
        }
        return AccountUser(id: user.id, email: known?.id == user.id ? known?.email ?? "" : "")
    }

    public func methods() async throws -> SignInMethods {
        let begun = try await mapped { try await start() }
        return SignInMethods(password: begun.ways.password,
                             providers: begun.ways.providers.map { .init(id: $0.id, kind: $0.kind, name: $0.name) },
                             registration: begun.registration == .open)
    }

    public func signIn(email: String, password: String) async throws -> AccountStep {
        let mine = try await begin(email)
        return try await mapped(password: true) {
            let next = try await odin.auth.signInDirectly()
            let step = try await next.password(password, email: email)
            try stillWanted(mine)
            direct = next
            guard step == .verifyEmail else { return try Self.step(step) }
            return try await askForMail(email, password, mine)
        }
    }

    /// A password sign-in sends no mail by itself.
    private func askForMail(_ email: String, _ password: String, _ mine: Int) async throws -> AccountStep {
        let begun = try await start()
        guard let secret = begun.transactionSecret else { throw AccountProblem.other }
        _ = try await HeimdallRaw.signInWithPassword(over: odin.http, body: .init(
            email: email, password: password, transaction: begun.transaction, transactionSecret: secret))
        try stillWanted(mine)
        waiting = (begun.transaction, secret)
        // A mail that was not sent must not be told as sent. `waiting` stays, to send it again.
        _ = try await HeimdallRaw.resendVerification(over: odin.http, body: .init(
            transaction: begun.transaction, transactionSecret: secret))
        return .proveAddress
    }

    /// A new direct sign-in: the only way to learn that the link was opened.
    public func checkProof(email: String, password: String) async throws -> AccountStep {
        let mine = number
        do {
            let next = try await odin.auth.signInDirectly()
            let step = try await next.password(password, email: email)
            try stillWanted(mine)
            if step != .verifyEmail {
                direct = next
                factorAsked = false
                self.email = email
            }
            return try Self.step(step)
        } catch let error as OdinError where error.code == "rate_limited" || error.status == 429 {
            return .later(Self.wait(error))
        } catch {
            throw Self.problem(error, password: true)
        }
    }

    private static func wait(_ error: OdinError) -> TimeInterval {
        if let seconds = error.retryAfter { return seconds }
        return switch error.details["retry_after"] {
        case .integer(let seconds): TimeInterval(seconds)
        case .number(let seconds): seconds
        default: 60
        }
    }

    public func secondFactor(_ code: String) async throws -> AccountStep {
        guard let direct else { throw AccountProblem.tookTooLong }
        // The code was taken before and only the end is missing.
        if await direct.step == .ready { return .ready }
        factorAsked = true
        return try await mapped {
            let step = try Self.step(try await direct.secondFactor(code))
            // The secret of this sign-in is the library's: no mail can be asked for again.
            guard step == .proveAddress else { return step }
            waiting = nil
            return .proveAddressNoMail
        }
    }

    public func newPassword(_ password: String) async throws -> AccountStep {
        guard let direct else { throw AccountProblem.tookTooLong }
        let mine = number, address = email
        return try await mapped(password: true) {
            // It was taken before, and only what comes after it failed.
            var step = await direct.step
            if step == .newPassword { step = try await direct.newPassword(password) }
            try stillWanted(mine)
            guard step == .verifyEmail else { return try Self.step(step) }
            // Another sign-in would stop at the second factor, before the mail.
            guard !factorAsked else {
                waiting = nil
                return .proveAddressNoMail
            }
            return try await askForMail(address, password, mine)
        }
    }

    public func finish() async throws -> AccountUser {
        guard let direct else { throw AccountProblem.tookTooLong }
        let address = email
        let user = try await end { try await direct.finish() }
        self.direct = nil
        waiting = nil
        known = (user.id, address)
        return AccountUser(id: user.id, email: address)
    }

    public func signInWithProvider() async throws -> AccountUser {
        _ = try await begin("")
        let auth = odin.auth
        _ = try await end(web: true) { try await auth.signIn() }
        guard let user = try await current() else { throw AccountProblem.other }
        return user
    }

    public func register(email: String, name: String, password: String) async throws {
        let mine = try await begin(email)
        try await mapped {
            let begun = try await start()
            guard let secret = begun.transactionSecret else { throw AccountProblem.other }
            _ = try await HeimdallRaw.register(over: odin.http, body: .init(
                displayName: name, email: email, password: password,
                transaction: begun.transaction, transactionSecret: secret))
            try stillWanted(mine)
            waiting = (begun.transaction, secret)
        }
    }

    public func sendAgain() async throws {
        guard let waiting else { throw AccountProblem.tookTooLong }
        try await mapped {
            try await HeimdallRaw.resendVerification(over: odin.http, body: .init(
                transaction: waiting.transaction, transactionSecret: waiting.secret))
        }
    }

    public func forgotPassword(email: String) async throws {
        try await mapped {
            try await HeimdallRaw.forgotPassword(over: odin.http, body: .init(clientId: odin.clientId, email: email))
        }
    }

    public func cancel() async {
        number += 1
        sheet?.cancel()
        sheet = nil
        direct = nil
        waiting = nil
        email = ""
    }

    public func signOut() async throws {
        // Asked first: on a locked Keychain the library would drop the session
        // here and later remove the entry without revoking it.
        do { try tokens?.check() } catch { throw AccountProblem.keptOnDevice }
        known = nil
        let confirmed: Bool
        do { confirmed = try await odin.auth.signOut() } catch { throw AccountProblem.other }
        // False: the server did not confirm the end.
        guard confirmed else { throw AccountProblem.other }
    }

    public func deleteAccount() async throws {
        _ = try await mapped { try await odin.auth.deleteAccount() }
        known = nil
    }

    public nonisolated func changes() -> AsyncStream<AccountChange> {
        let auth = odin.auth
        return AsyncStream { out in
            let task = Task {
                let listening = await auth.onChange { user in
                    if user == nil { out.yield(.signedOut) }
                }
                while !Task.isCancelled { try? await Task.sleep(for: .seconds(3600)) }
                await listening.stop()
            }
            out.onTermination = { _ in task.cancel() }
        }
    }

    private func start() async throws -> HeimdallRaw.Transaction {
        try await HeimdallRaw.startSignIn(over: odin.http, body: .init(clientId: odin.clientId))
    }

    private func begin(_ address: String) async throws -> Int {
        number += 1
        let mine = number
        // A sign-in that was given up has signed out before a new one begins.
        _ = await finishing?.result
        before = try await mapped { try await odin.auth.ready()?.id }
        try stillWanted(mine)
        direct = nil
        factorAsked = false
        waiting = nil
        email = address
        return mine
    }

    private func stillWanted(_ mine: Int) throws {
        guard mine == number else { throw AccountProblem.other }
    }

    private func end(web: Bool = false, _ work: @escaping @Sendable () async throws -> User) async throws -> User {
        let mine = number, held = before, auth = odin.auth
        let task = Task {
            let user = try await work()
            // Given up meanwhile: its session does not stay, unless the same
            // person was signed in before it.
            if await self.number != mine {
                // A session that could not be removed is still on the Mac, and the person has to know.
                if user.id != held {
                    do { _ = try await auth.signOut() } catch { throw AccountProblem.keptOnDevice }
                }
                throw AccountProblem.other
            }
            return user
        }
        finishing = task
        if web { sheet = task }
        return try await mapped { try await task.value }
    }

    private static func step(_ step: DirectSignIn.Step) throws -> AccountStep {
        switch step {
        case .ready: .ready
        case .secondFactor: .secondFactor
        case .verifyEmail: .proveAddress
        case .newPassword: .newPassword
        default: throw AccountProblem.unavailable
        }
    }

    private static func whole(_ value: JSONValue?) -> Int? {
        if case .integer(let number) = value { Int(number) } else { nil }
    }

    private func mapped<T>(password: Bool = false, _ work: () async throws -> T) async throws -> T {
        do { return try await work() } catch { throw Self.problem(error, password: password) }
    }

    static func problem(_ error: Error, password: Bool = false) -> AccountProblem {
        if let problem = error as? AccountProblem { return problem }
        if error is CancellationError { return .cancelled }
        guard let error = error as? OdinError else { return .other }
        if error.reason == .signInAgain { return .signInAgain }
        if error.reason == .signInCancelled { return .cancelled }
        if [.notConnected, .timeout, .incomplete, .endUnknown].contains(error.reason) { return .offline }
        switch error.code {
        case "invalid_grant": return .signedOut
        case "rate_limited": return .tooManyTries
        case "transaction_expired": return .tookTooLong
        case "invalid_credentials": return password ? .wrongPassword : .wrongCode
        case "registration_closed", "domain_not_allowed": return .closed
        case "direct_signin_not_allowed": return .unavailable
        case "new_password_required": return .needsOwnPassword
        default: break
        }
        if error.status == 429 { return .tooManyTries }
        if error.status == 400 || error.status == 422 {
            switch error.details["reason"]?.string {
            case "password_rules": return .passwordRules(min: whole(error.details["min"]), max: whole(error.details["max"]))
            case "same_password": return .samePassword
            default: return .refused
            }
        }
        return .other
    }
}
