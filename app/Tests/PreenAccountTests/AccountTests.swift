import CryptoKit
import Foundation
import Odin
import PreenKit
import Testing
@testable import PreenAccount

private func jwt(_ claims: [String: Any]) -> String {
    func part(_ value: [String: Any]) -> String {
        (try! JSONSerialization.data(withJSONObject: value)).base64EncodedString()
            .replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "=", with: "")
    }
    return part(["alg": "RS256"]) + "." + part(claims) + ".sig"
}

private func finishes(_ s: Server) -> Int {
    s.requests.filter { $0.path.hasPrefix("/heimdall/v1/signin/finish") }.count
}

/// Until the server has got a request to finish beyond the `before` ones.
private func finishArrives(_ s: Server, after before: Int) async throws {
    for _ in 0..<3000 where finishes(s) <= before { try await Task.sleep(for: .milliseconds(10)) }
    #expect(finishes(s) > before, "no request to finish came")
}

func transaction(_ state: String, password: Bool = true, providers: [(String, String)] = [],
                 registration: String = "open") -> Server.Answer {
    let list = providers.map { #"{"id":"\#($0.0)","kind":"\#($0.0)","name":"\#($0.1)"}"# }.joined(separator: ",")
    return .json(#"{"transaction":"txn_1","mode":"direct","state":"\#(state)","transaction_secret":"the-secret","ways":{"password":\#(password),"email_code":true,"passkey":true,"providers":[\#(list)]},"client":{"id":"cli_app","name":"Preen"},"registration":"\#(registration)","scopes":[]}"#)
}

let address = "ada@example.com"
let secretWord = "correct-horse-battery"

/// A server that lets a person in with a password.
func server() async throws -> Server {
    let s = try await Server()
    s["/heimdall/v1/signin/start"] = transaction("first_factor")
    s["/heimdall/v1/signin/password"] = transaction("ready")
    let access = jwt(["aud": ["odin", "cli_app"], "sub": "usr_1"])
    s["/heimdall/v1/signin/finish"] = .json(
        #"{"access_token":"\#(access)","token_type":"Bearer","expires_in":600,"refresh_token":"refresh1"}"#)
    s["/heimdall/userinfo"] = .json(#"{"sub":"usr_1","name":"Ada"}"#)
    s["/heimdall/revoke"] = Server.Answer()
    return s
}

/// A sheet that stays open until its task is cancelled.
private final class HangingSheet: WebSignIn, @unchecked Sendable {
    private let lock = NSLock()
    private var opened = false
    var isOpen: Bool { lock.withLock { opened } }
    func open(_ address: URL, callback: URL) async throws -> URL {
        lock.withLock { opened = true }
        try await Task.sleep(for: .seconds(600))
        return callback
    }
}

private func client(_ s: Server) throws -> OdinClient {
    try AccountConfig.client(s.url, "cli_app", MemoryStore())
}

private func signedIn(_ s: Server, _ store: MemoryPreferenceStore = MemoryPreferenceStore()) async throws
    -> (OdinAccount, OdinClient) {
    let odin = try client(s)
    let account = OdinAccount(odin, store: store)
    #expect(try await account.signIn(email: address, password: secretWord) == .ready)
    _ = try await account.finish()
    return (account, odin)
}

private func problem(_ work: () async throws -> Void) async -> AccountProblem? {
    do { try await work(); return nil } catch { return error as? AccountProblem ?? .other }
}

/// A Keychain that takes a session and does not give it up.
private final class KeepingStore: TokenStore, @unchecked Sendable {
    private let lock = NSLock()
    private var kept: [String: Secret] = [:]
    func read(_ name: String) throws -> Secret? { lock.withLock { kept[name] } }
    func write(_ value: Secret, as name: String) throws { lock.withLock { kept[name] = value } }
    func remove(_ name: String) throws { throw CocoaError(.featureUnsupported) }
}

/// The limit ends a wait for a sheet or a change that never comes.
@Suite(.serialized, .timeLimit(.minutes(1))) struct AccountTests {
    @Test func aGivenUpSignInThatStaysOnTheMacIsToldSo() async throws {
        let s = try await server()
        defer { s.stop() }
        var slow = try #require(s["/heimdall/v1/signin/finish"])
        slow.delay = 0.5
        s["/heimdall/v1/signin/finish"] = slow
        let odin = try AccountConfig.client(s.url, "cli_app", KeepingStore())
        let account = OdinAccount(odin, store: MemoryPreferenceStore())
        _ = try await account.signIn(email: address, password: secretWord)
        let finishing = Task { await problem { _ = try await account.finish() } }
        try await Task.sleep(for: .milliseconds(150))
        await account.cancel()
        #expect(await finishing.value == .keptOnDevice)
    }

    @Test func aMailThatWasNotSentIsAProblemAndCanBeSentAgain() async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/signin/password"] = transaction("verify_email")
        s["/heimdall/v1/register/resend"] = .error(500, "internal")
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(await problem { _ = try await account.signIn(email: address, password: secretWord) } != nil)
        s["/heimdall/v1/register/resend"] = Server.Answer(status: 204)
        try await account.sendAgain()
    }

    @Test func aPasswordSetByAnotherIsReplacedByAnOwnOne() async throws {
        let s = try await server()
        defer { s.stop() }
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        let own = "my-very-own-words", route = "/heimdall/v1/signin/new-password"
        s["/heimdall/v1/signin/password"] = transaction("new_password")
        #expect(try await account.signIn(email: address, password: secretWord) == .newPassword)
        s[route] = .error(400, "invalid_request", details: #"{"field":"password","reason":"password_rules","min":10,"max":200}"#)
        #expect(await problem { _ = try await account.newPassword("short") } == .passwordRules(min: 10, max: 200))
        s[route] = .error(400, "invalid_request", details: #"{"field":"password","reason":"same_password"}"#)
        #expect(await problem { _ = try await account.newPassword(secretWord) } == .samePassword)
        s[route] = .error(410, "transaction_expired")
        #expect(await problem { _ = try await account.newPassword(own) } == .tookTooLong)
        s[route] = transaction("ready")
        #expect(try await account.newPassword(own) == .ready)
        #expect(try await account.finish() == AccountUser(id: "usr_1", email: address))
        #expect(s.requests.filter { $0.body.contains(own) }.allSatisfy { $0.path == route })
    }

    @Test func anOwnPasswordAfterTheSecondFactorCanWaitForTheMail() async throws {
        let s = try await server()
        defer { s.stop() }
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        s["/heimdall/v1/signin/password"] = transaction("second_factor")
        s["/heimdall/v1/signin/totp"] = transaction("new_password")
        s["/heimdall/v1/signin/new-password"] = transaction("verify_email")
        #expect(try await account.signIn(email: address, password: secretWord) == .secondFactor)
        #expect(try await account.secondFactor("123456") == .newPassword)
        #expect(try await account.newPassword("my-very-own-words") == .proveAddressNoMail)
    }

    @Test func aMailThatFailsAfterTheOwnPasswordDoesNotAskTheServerForAnother() async throws {
        let s = try await server()
        defer { s.stop() }
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        s["/heimdall/v1/signin/password"] = transaction("new_password")
        s["/heimdall/v1/signin/new-password"] = transaction("verify_email")
        s["/heimdall/v1/register/resend"] = .error(500, "internal")
        #expect(try await account.signIn(email: address, password: secretWord) == .newPassword)
        #expect(await problem { _ = try await account.newPassword("my-very-own-words") } != nil)
        s["/heimdall/v1/register/resend"] = Server.Answer(status: 204)
        #expect(try await account.newPassword("my-very-own-words") == .proveAddress)
        #expect(s.requests.filter { $0.path == "/heimdall/v1/signin/new-password" }.count == 1)
        try await account.sendAgain()
    }

    @Test func aServerThatSaysItOnlyAtTheEndAndAnUnknownStateEndInASentence() async throws {
        let s = try await server()
        defer { s.stop() }
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        s["/heimdall/v1/signin/finish"] = .error(403, "new_password_required")
        #expect(try await account.signIn(email: address, password: secretWord) == .ready)
        #expect(await problem { _ = try await account.finish() } == .needsOwnPassword)
        s["/heimdall/v1/signin/password"] = transaction("something_new")
        #expect(await problem { _ = try await account.signIn(email: address, password: secretWord) } == .unavailable)
        #expect(AccountText.words(.needsOwnPassword) == "Choose your own password on the sign-in page first.")
    }

    @Test func withoutASecretNoPasswordIsSent() async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/signin/start"] = .json(
            #"{"transaction":"txn_1","mode":"direct","state":"first_factor","ways":{"password":true,"email_code":true,"passkey":true,"providers":[]},"client":{"id":"cli_app","name":"Preen"},"registration":"open","scopes":[]}"#)
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(await problem { try await account.register(email: address, name: "Ada", password: secretWord) } == .other)
        #expect(!s.requests.contains { $0.body.contains(secretWord) })
    }

    @Test func aFolderThatCannotBeReadIsNoSizeOfZero() throws {
        let missing = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        #expect(throws: (any Error).self) { try OdinData.largest(in: missing) }
        try FileManager.default.createDirectory(at: missing, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: missing) }
        #expect(try OdinData.largest(in: missing) == 0)
    }

    @Test func aPersonSignsInAndOut() async throws {
        let s = try await server()
        defer { s.stop() }
        let store = MemoryPreferenceStore()
        let (account, _) = try await signedIn(s, store)
        #expect(try await account.current() == AccountUser(id: "usr_1", email: address))
        // Nothing about this Mac goes with a request.
        // Read without asking a name server.
        var name = [CChar](repeating: 0, count: 256)
        #expect(gethostname(&name, name.count) == 0)
        let host = String(decoding: name.prefix { $0 != 0 }.map { UInt8(bitPattern: $0) }, as: UTF8.self)
        for r in s.requests {
            #expect(!r.head.contains(host) && !r.body.contains(host), "\(r.path)")
            #expect(!r.path.contains("trace") && !r.path.contains(address))
        }
        // The address is never in the preferences.
        #expect(store.string(forKey: OdinAccount.oldEmailKey) == nil)
        try await account.signOut()
        #expect(try await account.current() == nil)
    }

    @Test(arguments: [(401, "invalid_credentials", AccountProblem.wrongPassword), (410, "transaction_expired", .tookTooLong),
                      (429, "rate_limited", .tooManyTries), (500, "internal", .other)])
    func aRefusedPassword(status: Int, code: String, expected: AccountProblem) async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/signin/password"] = .error(status, code)
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(await problem { _ = try await account.signIn(email: address, password: secretWord) } == expected)
        #expect(try await account.current() == nil)
    }

    @Test func aSecondFactorIsAskedAndTaken() async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/signin/password"] = transaction("second_factor")
        s["/heimdall/v1/signin/totp"] = transaction("ready")
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(try await account.signIn(email: address, password: secretWord) == .secondFactor)
        #expect(try await account.secondFactor("123456") == .ready)
        #expect(try await account.finish().id == "usr_1")
    }

    /// A direct start can have an empty list of providers.
    @Test func aStartWithoutProvidersOffersThePasswordOnly() async throws {
        let s = try await server()
        defer { s.stop() }
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        s["/heimdall/v1/signin/start"] = transaction("first_factor", providers: [])
        let methods = try await account.methods()
        #expect(methods.password && methods.providers.isEmpty && !methods.isEmpty)
    }

    @Test func theMethodsAreAskedEachTimeAndOnlyPasswordAppleAndOidcStay() async throws {
        let s = try await server()
        defer { s.stop() }
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        // A direct start that names providers.
        s["/heimdall/v1/signin/start"] = transaction("first_factor", providers: [("apple", "Apple"), ("oidc", "Work"), ("github", "GitHub")])
        var methods = try await account.methods()
        #expect(methods.password && methods.registration)
        #expect(methods.providers.map(\.name) == ["Apple", "Work"])
        s["/heimdall/v1/signin/start"] = transaction("first_factor", providers: [], registration: "closed")
        methods = try await account.methods()
        #expect(methods.providers.isEmpty && !methods.registration)
        // Neither the mailed code nor a passkey is a way.
        s["/heimdall/v1/signin/start"] = transaction("first_factor", password: false)
        #expect(try await account.methods().isEmpty)
    }

    @Test func aRegistrationIsProvedByANewSignIn() async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/register"] = transaction("verify_email")
        s["/heimdall/v1/register/resend"] = Server.Answer(status: 204)
        s["/heimdall/v1/signin/password"] = transaction("verify_email")
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        try await account.register(email: address, name: "Ada", password: secretWord)
        #expect(try await account.checkProof(email: address, password: secretWord) == .proveAddress)
        try await account.sendAgain()
        s["/heimdall/v1/signin/password"] = transaction("ready")
        #expect(try await account.checkProof(email: address, password: secretWord) == .ready)
        #expect(try await account.finish().email == address)
        // The waiting sign-in is never asked: the server would not move it.
        #expect(!s.requests.contains { $0.path == "/heimdall/v1/signin/transaction" })
        #expect(s.requests.filter { $0.body.contains(secretWord) }.map(\.path)
            == ["/heimdall/v1/register", "/heimdall/v1/signin/password", "/heimdall/v1/signin/password"])
    }

    @Test func aPasswordSignInWithAnUnprovedAddressAsksForTheMail() async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/signin/password"] = transaction("verify_email")
        s["/heimdall/v1/register/resend"] = Server.Answer(status: 204)
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(try await account.signIn(email: address, password: secretWord) == .proveAddress)
        #expect(s.requests.filter { $0.path == "/heimdall/v1/register/resend" }.count == 1)
    }

    @Test func aLimitedLookSaysHowLongToWait() async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/signin/password"] = .error(429, "rate_limited", details: #"{"retry_after":7}"#)
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(try await account.checkProof(email: address, password: secretWord) == .later(7))
    }

    @Test func anUnprovedAddressAfterTheSecondFactorWaits() async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/signin/password"] = transaction("second_factor")
        s["/heimdall/v1/signin/totp"] = transaction("verify_email")
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(try await account.signIn(email: address, password: secretWord) == .secondFactor)
        #expect(try await account.secondFactor("123456") == .proveAddressNoMail)
        #expect(try await account.current() == nil)
    }

    @Test func cancelClosesTheProvidersSheetAndTheNextSignInGoesOn() async throws {
        let s = try await server()
        defer { s.stop() }
        let sheet = HangingSheet()
        let odin = try AccountConfig.client(s.url, "cli_app", MemoryStore(), web: sheet)
        let account = OdinAccount(odin, store: MemoryPreferenceStore())
        let first = Task { try await account.signInWithProvider() }
        while !sheet.isOpen { try await Task.sleep(for: .milliseconds(20)) }
        await account.cancel()
        await #expect(throws: AccountProblem.cancelled) { try await first.value }
        #expect(try await account.signIn(email: address, password: secretWord) == .ready)
    }

    @Test func closedRegistrationHasItsOwnWords() async throws {
        let s = try await server()
        defer { s.stop() }
        s["/heimdall/v1/register"] = .error(403, "registration_closed")
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(await problem { try await account.register(email: address, name: "Ada", password: secretWord) } == .closed)
    }

    @Test func noPasswordIsInAnErrorOrAKeptValue() async throws {
        let s = try await server()
        defer { s.stop() }
        // A server that quotes what was sent.
        s["/heimdall/v1/signin/password"] = .json(
            #"{"error":{"code":"internal","message":"\#(secretWord)","request_id":"req_1","details":{}}}"#, status: 500)
        let store = MemoryPreferenceStore()
        let account = OdinAccount(try client(s), store: store)
        do {
            _ = try await account.signIn(email: address, password: secretWord)
            Issue.record("the sign-in was not refused")
        } catch {
            #expect(!"\(error) \(String(reflecting: error))".contains(secretWord))
        }
        var kept = ""
        dump(account, to: &kept)
        #expect(!kept.contains(secretWord))
        let model = await AccountModel(service: account)
        await model.signIn(email: address, password: secretWord)
        var shown = ""
        dump(model, to: &shown)
        #expect(!shown.contains(secretWord))
        #expect(store.string(forKey: OdinAccount.oldEmailKey) == nil)
    }

    @Test func theAddressComesFromTheSessionAndAnOldOneIsRemoved() async throws {
        let s = try await server()
        defer { s.stop() }
        let store = MemoryPreferenceStore()
        store.set(address, forKey: OdinAccount.oldEmailKey)
        let (_, odin) = try await signedIn(s, store)
        #expect(store.string(forKey: OdinAccount.oldEmailKey) == nil)
        // As after a restart.
        s["/heimdall/userinfo"] = .json(#"{"sub":"usr_1","email":"\#(address)"}"#)
        let later = OdinAccount(odin, store: store)
        #expect(try await later.current() == AccountUser(id: "usr_1", email: address))
    }

    @Test func aLostAnswerAtTheEndCanBeAskedAgain() async throws {
        let s = try await server()
        defer { s.stop() }
        let finish = try #require(s["/heimdall/v1/signin/finish"])
        s["/heimdall/v1/signin/finish"] = .error(500, "internal")
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        #expect(try await account.signIn(email: address, password: secretWord) == .ready)
        #expect(await problem { _ = try await account.finish() } != nil)
        s["/heimdall/v1/signin/finish"] = finish
        #expect(try await account.finish().id == "usr_1")
    }

    @Test func aGivenUpFinishSignsItselfOutAndNotTheNextOne() async throws {
        let s = try await server()
        defer { s.stop() }
        var slow = try #require(s["/heimdall/v1/signin/finish"])
        slow.delay = 1
        s["/heimdall/v1/signin/finish"] = slow
        let account = OdinAccount(try client(s), store: MemoryPreferenceStore())
        _ = try await account.signIn(email: address, password: secretWord)
        let before = finishes(s)
        let first = Task { try await account.finish() }
        try await finishArrives(s, after: before)
        await account.cancel()
        _ = try await account.signIn(email: "bea@example.com", password: secretWord)
        await #expect(throws: (any Error).self) { try await first.value }
        #expect(try await account.current() == nil)
        slow.delay = 0
        s["/heimdall/v1/signin/finish"] = slow
        #expect(try await account.finish().email == "bea@example.com")
        #expect(try await account.current()?.id == "usr_1")
    }

    @Test(arguments: [("usr_1", true), ("usr_2", false)])
    func aGivenUpSignInBeforeADeletionKeepsOnlyTheSamePerson(id: String, stays: Bool) async throws {
        let s = try await server()
        defer { s.stop() }
        let (account, _) = try await signedIn(s)
        _ = try await account.signIn(email: address, password: secretWord)
        let access = jwt(["aud": ["odin", "cli_app"], "sub": id])
        var slow = Server.Answer.json(
            #"{"access_token":"\#(access)","token_type":"Bearer","expires_in":600,"refresh_token":"refresh2"}"#)
        slow.delay = 1
        s["/heimdall/v1/signin/finish"] = slow
        s["/heimdall/userinfo"] = .json(#"{"sub":"\#(id)","name":"Ada"}"#)
        let before = finishes(s)
        let late = Task { try await account.finish() }
        try await finishArrives(s, after: before)
        await account.cancel()
        await #expect(throws: (any Error).self) { try await late.value }
        #expect(try await account.current()?.id == (stays ? "usr_1" : nil))
    }

    @Test func aSignOutOnALockedKeychainKeepsTheSessionToRevokeLater() async throws {
        let s = try await server()
        defer { s.stop() }
        let locked = LockedStore()
        let tokens = NamedStore(locked)
        let odin = try AccountConfig.client(s.url, "cli_app", tokens)
        let account = OdinAccount(odin, store: MemoryPreferenceStore(), tokens: tokens)
        _ = try await account.signIn(email: address, password: secretWord)
        _ = try await account.finish()
        locked.locked = true
        #expect(await problem { try await account.signOut() } == .keptOnDevice)
        #expect(!s.requests.contains { $0.path == "/heimdall/revoke" })
        locked.locked = false
        #expect(locked.names.count == 1)
        try await account.signOut()
        #expect(locked.names.isEmpty)
        #expect(s.requests.contains { $0.path == "/heimdall/revoke" && $0.body.contains("refresh1") })
    }

    @Test func aSignOutWithoutANetworkStillRemovesTheSession() async throws {
        let s = try await server()
        let locked = LockedStore()
        let tokens = NamedStore(locked)
        let odin = try AccountConfig.client(s.url, "cli_app", tokens)
        let account = OdinAccount(odin, store: MemoryPreferenceStore(), tokens: tokens)
        _ = try await account.signIn(email: address, password: secretWord)
        _ = try await account.finish()
        await s.stopped()
        #expect(await problem { try await account.signOut() } == .other)
        #expect(locked.names.isEmpty)
    }

    @Test func aLockedKeychainIsNotReleased() async throws {
        let s = try await server()
        defer { s.stop() }
        let locked = LockedStore()
        let account = OdinAccount(try AccountConfig.client(s.url, "cli_app", locked), store: MemoryPreferenceStore())
        _ = try await account.signIn(email: address, password: secretWord)
        _ = try await account.finish()
        locked.locked = true
        #expect(await ReleaseStore.release(s.url, client: "cli_app", from: locked) == false)
        locked.locked = false
        #expect(locked.names.count == 1)
    }

    @Test func noNetwork() async throws {
        let s = try await server()
        let odin = try client(s)
        await s.stopped()
        let account = OdinAccount(odin, store: MemoryPreferenceStore())
        #expect(await problem { _ = try await account.signIn(email: address, password: secretWord) } == .offline)
    }

    @Test func signedOutFromElsewhere() async throws {
        let s = try await server()
        defer { s.stop() }
        let (account, odin) = try await signedIn(s)
        var changes = account.changes().makeAsyncIterator()
        try await Task.sleep(for: .milliseconds(100))
        // Not by this app's sign-out: the server refuses the next renewal.
        s["/muninn/v1/spaces/spc_1/files/path%3Ax"] = .error(401, "invalid_token")
        s["/heimdall/token"] = .json(#"{"error":"invalid_grant","error_description":"x"}"#, status: 400)
        _ = try? await odin.space("spc_1").files.read("x")
        #expect(await changes.next() == .signedOut)
        #expect(try await account.current() == nil)
    }

    @Test func deletingAsksForANewSignIn() async throws {
        let s = try await server()
        defer { s.stop() }
        let (account, _) = try await signedIn(s)
        s["/heimdall/v1/me"] = .error(403, "forbidden", details: #"{"reason":"sign_in_again"}"#)
        #expect(await problem { try await account.deleteAccount() } == .signInAgain)
        #expect(try await account.current()?.id == "usr_1")
        s["/heimdall/v1/me"] = Server.Answer(status: 204)
        try await account.deleteAccount()
        #expect(try await account.current() == nil)
    }

    @Test func aDownloadStopsInTheMiddleAndAtItsTime() async throws {
        let s = try await server()
        defer { s.stop() }
        let (_, odin) = try await signedIn(s)
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let to = folder.appendingPathComponent("a.pdat")
        // Says 1 MiB, sends 4 KiB twenty times a second and never ends in this test.
        var endless = Server.Answer(headers: ["odin-version": "1", "etag": "\"\(String(repeating: "a", count: 64))\"",
                                             "odin-file-id": "fil_1"], body: Data(repeating: 7, count: 4096))
        endless.length = 1 << 20
        endless.repeats = 200
        s["/muninn/v1/spaces/spc_1/files/path%3Aa.pdat"] = endless

        let clock = ContinuousClock()
        var start = clock.now
        let data = try OdinData(odin, space: "spc_1")
        await #expect(throws: DataFetchProblem.tooLarge) { try await data.fetch(file: "a.pdat", size: 8192, to: to) }
        #expect(!FileManager.default.fileExists(atPath: to.path))
        #expect(clock.now - start < .seconds(9))

        start = clock.now
        let hurried = try OdinData(odin, space: "spc_1", fileTime: .milliseconds(500))
        await #expect(throws: DataFetchProblem.tooSlow) { try await hurried.fetch(file: "a.pdat", size: 1 << 20, to: to) }
        #expect(!FileManager.default.fileExists(atPath: to.path))
        #expect(clock.now - start < .seconds(9))

        start = clock.now
        let task = Task { try await data.fetch(file: "a.pdat", size: 1 << 20, to: to) }
        try await Task.sleep(for: .milliseconds(300))
        task.cancel()
        await #expect(throws: (any Error).self) { try await task.value }
        #expect(!FileManager.default.fileExists(atPath: to.path))
        #expect(clock.now - start < .seconds(9))
        // The server can send no more: the connection is closed.
        try await Task.sleep(for: .milliseconds(300))
        let stopped = s.pieces
        try await Task.sleep(for: .milliseconds(400))
        #expect(s.pieces == stopped)
    }

    @Test func theFilesOfTheSpace() async throws {
        let s = try await server()
        defer { s.stop() }
        let (_, odin) = try await signedIn(s)
        let data = try OdinData(odin, space: "spc_1")
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }

        func file(_ name: String, _ body: Data) {
            let sum = SHA256.hash(data: body).map { String(format: "%02x", $0) }.joined()
            s["/muninn/v1/spaces/spc_1/files/path%3A\(name)"] = Server.Answer(
                headers: ["odin-version": "1", "etag": "\"\(sum)\"", "odin-file-id": "fil_1"], body: body)
        }
        file("index.json", Data("{}".utf8))
        file("a.pdat", Data(repeating: 7, count: 100))
        #expect(try await data.index() == Data("{}".utf8))
        let to = folder.appendingPathComponent("a.pdat")
        try await data.fetch(file: "a.pdat", size: 100, to: to)
        #expect(try Data(contentsOf: to).count == 100)
        try FileManager.default.removeItem(at: to)

        await #expect(throws: DataFetchProblem.tooLarge) {
            try await data.fetch(file: "a.pdat", size: 99, to: to)
        }
        try? FileManager.default.removeItem(at: to)
        await #expect(throws: DataFetchProblem.notThere) {
            try await data.fetch(file: "missing.pdat", size: 100, to: to)
        }
        file("index.json", Data(repeating: 32, count: DataSources.maxIndex + 1))
        await #expect(throws: DataFetchProblem.tooLarge) { try await data.index() }
    }
}
