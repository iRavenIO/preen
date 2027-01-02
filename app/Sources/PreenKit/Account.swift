import Foundation

/// The account, without a connection: who is signed in, what a server offers, what
/// can go wrong. `PreenAccount` is the one that talks to a server.
public struct AccountUser: Sendable, Equatable {
    public var id: String
    /// Empty when the address is not known on this Mac.
    public var email: String
    public init(id: String, email: String) { self.id = id; self.email = email }
}

/// A sign-in through somebody else, with the name the server gives.
public struct SignInProvider: Sendable, Equatable, Identifiable {
    public var id: String
    public var kind: String
    public var name: String
    public init(id: String, kind: String, name: String) { self.id = id; self.kind = kind; self.name = name }
}

/// The ways of signing in that the server offers now. A mailed code and passkeys
/// are never among them.
public struct SignInMethods: Sendable, Equatable {
    static let kinds: Set<String> = ["apple", "oidc"]

    public let password: Bool
    public let providers: [SignInProvider]
    /// A new account can be made.
    public let registration: Bool

    public init(password: Bool, providers: [SignInProvider] = [], registration: Bool = false) {
        self.password = password
        self.providers = providers.filter { Self.kinds.contains($0.kind) && !$0.name.isEmpty }
        self.registration = registration && password
    }

    public var isEmpty: Bool { !password && providers.isEmpty }
}

public enum AccountProblem: Error, Sendable, Equatable {
    case offline, wrongPassword, wrongCode, tookTooLong, tooManyTries, signedOut, signInAgain, badAddress, other
    /// No new accounts; no sign-in in the app; the server takes not what was typed.
    case closed, unavailable, refused
    /// The new password breaks the rules of the server, with the lengths when it said them, or is the one that was given.
    case passwordRules(min: Int?, max: Int?), samePassword
    /// Somebody else set the password, and the server says so only at the end. The sign-in page takes a new one.
    case needsOwnPassword
    /// The session is still kept on this Mac, as with a locked Keychain.
    case keptOnDevice
    /// The person closed the provider's sign-in. Nothing is said about it.
    case cancelled
}

public enum AccountStep: Sendable, Equatable {
    case ready, secondFactor
    /// Somebody else set the password. The person chooses an own one to go on.
    case newPassword
    /// The address has to be proved from the mail first.
    case proveAddress
    /// The same, and the mail cannot be asked for again.
    case proveAddressNoMail
    /// The server wants no other try for this many seconds.
    case later(TimeInterval)
}

public enum AccountChange: Sendable, Equatable {
    /// The session ended without this app asking for it.
    case signedOut
}

/// Every call that fails throws `AccountProblem`. No password is kept by a service.
public protocol AccountService: Sendable {
    var configured: Bool { get }
    /// Nil when nobody is signed in. It throws when that cannot be read.
    func current() async throws -> AccountUser?
    /// Asked of the server each time.
    func methods() async throws -> SignInMethods
    func signIn(email: String, password: String) async throws -> AccountStep
    func secondFactor(_ code: String) async throws -> AccountStep
    /// The person's own password in place of one that somebody else set.
    func newPassword(_ password: String) async throws -> AccountStep
    /// Ends the sign-in that `signIn`, `secondFactor` or `newPassword` brought to `ready`.
    func finish() async throws -> AccountUser
    /// The whole sign-in through the system's web sign-in.
    func signInWithProvider() async throws -> AccountUser
    func register(email: String, name: String, password: String) async throws
    /// Signs in anew with what the person typed, to learn whether the address is
    /// proved. `proveAddress`: not yet.
    func checkProof(email: String, password: String) async throws -> AccountStep
    func sendAgain() async throws
    func forgotPassword(email: String) async throws
    /// Forgets the sign-in that is not finished.
    func cancel() async
    func signOut() async throws
    func deleteAccount() async throws
    func changes() -> AsyncStream<AccountChange>
}

public enum AccountText {
    public static let unreadable = "Preen could not read who is signed in."

    public static func words(_ problem: AccountProblem) -> String {
        switch problem {
        case .offline: "No connection. Try again later."
        case .wrongPassword: "The address or the password is not right."
        case .wrongCode: "That code is not right."
        case .tookTooLong: "The sign-in took too long. Begin again."
        case .tooManyTries: "Too many tries. Wait a while and try again."
        case .signedOut: "You were signed out."
        case .signInAgain: "Sign in again to delete the account."
        case .badAddress: "That is not a mail address."
        case .closed: "New accounts cannot be made at the moment."
        case .unavailable: "Sign-in is not available at the moment."
        case .passwordRules(let min?, let max?): "Choose a password of \(min) to \(max) characters."
        case .passwordRules(let min?, nil): "Choose a password of at least \(min) characters."
        case .passwordRules: "The server does not take this password. Choose another one."
        case .samePassword: "That is the password you were given. Choose another one."
        case .needsOwnPassword: "Choose your own password on the sign-in page first."
        case .refused: "The server does not take this. Check the address, the name and the password."
        case .cancelled: ""
        case .keptOnDevice: "Preen could not sign you out. Unlock your Mac and try again."
        case .other: "Something went wrong. Try again."
        }
    }

    public static let otherAccount = "Another account signed in. Nothing was deleted."
    public static let signOutUnsure = "You are signed out. Preen could not remove all of the sign-in."
    public static let mailSent = "The mail is on its way."
    public static let resetSent = "If there is an account for this address, a mail is on its way."
    public static let openThenSignIn = "Open the link in the newest mail, then sign in."
    public static let notConfirmed = "The address is not confirmed yet. Open the link in the newest mail."
    public static let badCode = "Enter the six digits or a recovery code."

    /// The address trimmed, or nil when it cannot be one. A rough check: the server has the last word.
    public static func address(_ text: String) -> String? {
        let email = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let parts = email.split(separator: "@", omittingEmptySubsequences: false)
        guard email.count <= 254, parts.count == 2, !parts[0].isEmpty,
              !email.unicodeScalars.contains(where: { $0.properties.isWhitespace || $0.value < 0x20 || $0.value == 0x7F })
        else { return nil }
        let labels = parts[1].split(separator: ".", omittingEmptySubsequences: false)
        return labels.count >= 2 && !labels.contains(where: \.isEmpty) ? email : nil
    }
}
