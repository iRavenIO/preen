import CryptoKit
import Foundation
import Odin
import PreenKit
import Testing
@testable import PreenAccount

/// Against a real Odin server on this Mac, with a made-up account that is deleted again.
/// The session is kept in memory, never in the Keychain. No password or token is printed.

private let environment = ProcessInfo.processInfo.environment
private let live = environment["PREEN_LIVE_ADDRESS"] != nil && environment["PREEN_LIVE_MAIL"] != nil

private struct Unmanaged: ManagedSettings {
    func forced(_ key: String) -> String? { nil }
}

private final class IdleEngine: DataEngine, @unchecked Sendable {
    func dataState() async throws -> DataState { throw CancellationError() }
    func dataIndex(_ index: String) async throws -> [DataIndexEntry] { [] }
    func dataInstall(kind: String, file: String) async throws {}
    func dataClear() async throws {}
}

/// `OdinConnector` with the store of the sessions in memory.
private struct MemoryConnector: ServerConnector {
    let tokens: LockedStore
    let preferences: MemoryPreferenceStore

    func facts(_ address: URL) async throws -> ServerFacts { try await OdinConnector(store: preferences).facts(address) }

    @MainActor func account(_ address: URL, facts: ServerFacts) -> (service: AccountService, source: DataSource?)? {
        guard let odin = try? AccountConfig.client(address, facts.client, tokens, space: facts.space) else { return nil }
        return (OdinAccount(odin, store: preferences), try? OdinData(odin, space: facts.space))
    }

    func release(_ address: URL, client: String) async -> Bool {
        await ReleaseStore.release(address, client: client, from: tokens)
    }
}

private struct Person {
    let email = "preen-live-\(UUID().uuidString.prefix(12).lowercased())@example.test"
    let password = "Pw-\(UUID().uuidString)-\(UUID().uuidString.prefix(8))"
}

/// The token in the newest mail to this address, from the mail catcher. A newer link voids the ones before,
/// and a mail leaves the server after its answer: so it waits until `mails` of them are there.
private func mailedToken(_ mail: URL, to email: String, mails: Int) async throws -> String {
    func json(_ path: String) async throws -> [String: Any] {
        let url = try #require(URL(string: mail.absoluteString + path))
        let (data, _) = try await URLSession.shared.data(from: url)
        return (try JSONSerialization.jsonObject(with: data) as? [String: Any]) ?? [:]
    }
    for _ in 0..<60 {
        let found = try await json("/api/v1/search?query=to:\(email)")
        let messages = found["messages"] as? [[String: Any]] ?? []
        if messages.count >= mails, let id = messages.first?["ID"] as? String {
            let text = try await json("/api/v1/message/\(id)")["Text"] as? String ?? ""
            if let match = text.firstMatch(of: /\/verify\?[^\s"<>]*token=([A-Za-z0-9_\-.~]+)/) { return String(match.1) }
        }
        try await Task.sleep(for: .milliseconds(500))
    }
    Issue.record("no mail with a link arrived")
    throw AccountProblem.other
}

/// What the page /verify of the site sends when its button is pressed.
private func openLink(_ address: URL, token: String, password: String) async throws {
    func post(_ body: [String: String]) async throws -> (Int, String) {
        var request = URLRequest(url: address.appendingPathComponent("heimdall/v1/register/verify"))
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue(address.absoluteString, forHTTPHeaderField: "Origin")
        request.httpBody = try JSONSerialization.data(withJSONObject: body)
        let (data, response) = try await URLSession(configuration: .ephemeral).data(for: request)
        let answer = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any]
        let code = (answer?["error"] as? [String: Any])?["code"] as? String ?? ""
        return ((response as? HTTPURLResponse)?.statusCode ?? 0, code)
    }
    var (status, code) = try await post(["token": token])
    if code == "password_required" { (status, code) = try await post(["token": token, "password": password]) }
    print("live: verify answered \(status) \(code)")
    #expect((200..<300).contains(status), "verify: \(status) \(code)")
}

private func signIn(_ account: OdinAccount, _ person: Person) async throws {
    let step = try await account.signIn(email: person.email, password: person.password)
    try #require(step == .ready)
    _ = try await account.finish()
}

@Suite(.serialized, .enabled(if: live)) @MainActor
struct LiveServerTests {
    @Test(.timeLimit(.minutes(5))) func anAccountFromItsStartToItsEnd() async throws {
        let address = try #require(ServerSetting.check(environment["PREEN_LIVE_ADDRESS"] ?? ""))
        try #require(address.host()?.hasSuffix(".localhost") == true, "only a server on this Mac")
        let mail = try #require(URL(string: environment["PREEN_LIVE_MAIL"] ?? ""))
        try #require(mail.host() == "127.0.0.1" || mail.host()?.hasSuffix(".localhost") == true)

        let facts = try await OdinConnector(store: MemoryPreferenceStore()).facts(address)
        try #require(!facts.space.isEmpty)
        let tokens = LockedStore()
        let odin = try AccountConfig.client(address, facts.client, tokens, space: facts.space)
        let account = OdinAccount(odin, store: MemoryPreferenceStore())
        let methods = try await account.methods()
        print("live: password \(methods.password), registration \(methods.registration), providers \(methods.providers.map(\.kind))")
        try #require(methods.password && methods.registration)
        #expect(methods.providers.isEmpty)

        let person = Person()
        var failure: Error?
        do {
            try await story(address, mail, facts, tokens, odin, account, person)
        } catch {
            failure = error
        }
        try await remove(account, person)
        if let failure { throw failure }
    }

    private func story(_ address: URL, _ mail: URL, _ facts: ServerFacts, _ tokens: LockedStore,
                       _ odin: OdinClient, _ account: OdinAccount, _ person: Person) async throws {
        try await account.register(email: person.email, name: "Preen Live", password: person.password)
        #expect(try await account.checkProof(email: person.email, password: person.password) == .proveAddress)
        #expect(try await account.signIn(email: person.email, password: person.password) == .proveAddress)
        print("live: registered, not proved yet")
        try await openLink(address, token: try await mailedToken(mail, to: person.email, mails: 2), password: person.password)
        try #require(try await account.checkProof(email: person.email, password: person.password) == .ready)
        #expect(try await account.finish().email == person.email)
        print("live: proved and signed in")

        try await account.signOut()
        #expect(tokens.names.isEmpty)
        do {
            _ = try await account.signIn(email: person.email, password: person.password + "x")
            Issue.record("a wrong password was taken")
        } catch let problem as AccountProblem {
            #expect(AccountText.words(problem) == "The address or the password is not right.")
        }
        try await signIn(account, person)
        print("live: wrong password refused, signed out and in again")

        try await files(facts, odin, account, person)
        try await releaseAtOnce(address, facts, person)
    }

    private func files(_ facts: ServerFacts, _ odin: OdinClient, _ account: OdinAccount, _ person: Person) async throws {
        let data = try OdinData(odin, space: facts.space)
        let index = try await data.index()
        let kinds = try #require((try JSONSerialization.jsonObject(with: index) as? [String: Any])?["kinds"] as? [[String: Any]])
        #expect(kinds.count == 14, "\(kinds.compactMap { $0["kind"] as? String })")
        let smallest = try #require(kinds.min { ($0["size"] as? Int64 ?? .max) < ($1["size"] as? Int64 ?? .max) })
        let file = try #require(smallest["file"] as? String), size = try #require(smallest["size"] as? Int64)

        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let to = folder.appendingPathComponent(file)
        try await data.fetch(file: file, size: size, to: to)
        let bytes = try Data(contentsOf: to)
        #expect(bytes.count == size)
        // The engine's first checks, with the key of core/datafile/key.go. The rest needs the engine.
        let key = try Curve25519.Signing.PublicKey(rawRepresentation:
            try #require(Data(base64Encoded: "Y3ldrGnnkd1llYEIpo8M0AfVCSUTCFVO+EvH/T8W114=")))
        #expect(bytes.starts(with: Data("PREENDAT".utf8)))
        #expect(bytes.count > 64 && key.isValidSignature(bytes.suffix(64), for: bytes.dropLast(64)),
                "\(file) is not signed with the key Preen trusts")
        print("live: index of \(kinds.count) kinds, \(file) of \(size) bytes fetched")

        try FileManager.default.removeItem(at: to)
        try await account.signOut()
        do {
            try await data.fetch(file: file, size: size, to: to)
            Issue.record("a file was given after the sign-out")
        } catch {
            print("live: fetch after the sign-out refused with \(error)")
        }
        #expect(!FileManager.default.fileExists(atPath: to.path))
    }

    private func releaseAtOnce(_ address: URL, _ facts: ServerFacts, _ person: Person) async throws {
        let tokens = LockedStore(), preferences = MemoryPreferenceStore()
        preferences.set(address.absoluteString, forKey: ServerSetting.chosenKey)
        let server = ServerModel(connector: MemoryConnector(tokens: tokens, preferences: preferences),
                                 store: preferences, engine: IdleEngine(), managed: Unmanaged(), choosable: true)
        defer { server.stop() }
        await server.look()
        await server.account?.signIn(email: person.email, password: person.password)
        try #require(server.account?.user != nil)
        let name = try #require(tokens.names.first)
        let copy = LockedStore()
        try copy.write(try #require(try tokens.read(name)), as: name)

        let clock = ContinuousClock(), start = clock.now
        await server.use(address: "https://silent.localhost:9")
        #expect(clock.now - start < .seconds(10))
        #expect(tokens.names.isEmpty && server.status == .unreachable)
        // The old server was told: the session no longer works from a copy.
        try await Task.sleep(for: .seconds(3))
        let old = try AccountConfig.client(address, facts.client, copy, space: facts.space)
        #expect(try await old.auth.ready() == nil)
        print("live: released at once and revoked")
    }

    /// Also after a failure. An account whose address was never proved cannot be deleted; the test then says that it may be left.
    private func remove(_ account: OdinAccount, _ person: Person) async throws {
        await account.cancel()
        try? await account.signOut()
        do {
            try await signIn(account, person)
            try await account.deleteAccount()
        } catch {
            Issue.record("the account \(person.email) may be left on the server: \(error)")
            return
        }
        do {
            _ = try await account.signIn(email: person.email, password: person.password)
            Issue.record("a deleted account signed in")
        } catch let problem as AccountProblem {
            #expect(problem == .wrongPassword)
        }
        print("live: account deleted, sign-in refused")
    }
}

/// Against any server, also the real one. It makes no account and changes nothing: it only asks to sign in with a made-up address.
@Suite(.serialized, .enabled(if: environment["PREEN_LIVE_REFUSAL"] != nil)) @MainActor
struct LiveRefusalTests {
    /// Over HTTP/3 a good answer was once taken as incomplete. The first connection is seldom HTTP/3, so it asks more than once.
    @Test(.timeLimit(.minutes(1))) func aWrongPasswordIsRefusedInPlainWords() async throws {
        let address = try #require(ServerSetting.check(environment["PREEN_LIVE_REFUSAL"] ?? ""))
        // With PREEN_LIVE_CLIENT the server needs no /app.json.
        let facts = if let client = environment["PREEN_LIVE_CLIENT"] {
            ServerFacts(client: client, space: "")
        } else {
            try await OdinConnector(store: MemoryPreferenceStore()).facts(address)
        }
        let odin = try AccountConfig.client(address, facts.client, LockedStore(), space: facts.space)
        let account = OdinAccount(odin, store: MemoryPreferenceStore())
        let methods = try await account.methods()
        print("live: password \(methods.password), registration \(methods.registration), providers \(methods.providers.map(\.kind))")
        try #require(methods.password)
        for _ in 0..<3 {
            let person = Person()
            do {
                _ = try await account.signIn(email: person.email, password: person.password)
                Issue.record("a made-up account was taken")
            } catch let problem as AccountProblem {
                #expect(AccountText.words(problem) == "The address or the password is not right.")
            }
        }
        await account.cancel()
    }
}
