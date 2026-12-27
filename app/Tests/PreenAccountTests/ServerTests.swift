import Foundation
import Odin
@testable import PreenKit
import Testing
@testable import PreenAccount

private struct Managed: ManagedSettings {
    var values: [String: String] = [:]
    func forced(_ key: String) -> String? { values[key] }
}

private final class NoEngine: DataEngine, @unchecked Sendable {
    private let lock = NSLock()
    private var emptied = 0
    var clears: Int { lock.withLock { emptied } }
    func dataState() async throws -> DataState { throw CancellationError() }
    func dataIndex(_ index: String) async throws -> [DataIndexEntry] { [] }
    func dataInstall(kind: String, file: String) async throws {}
    func dataClear() async throws { lock.withLock { emptied += 1 } }
}

/// The https addresses of the settings lead to made-up servers on this Mac, through the real code.
private final class Connector: ServerConnector, @unchecked Sendable {
    private let lock = NSLock()
    private var asked: [String] = []
    var addresses: [String] { lock.withLock { asked } }
    var servers: [String: Server] = [:]
    let tokens = LockedStore()
    let store: PreferenceStore

    init(_ store: PreferenceStore) { self.store = store }

    func facts(_ address: URL) async throws -> ServerFacts {
        lock.withLock { asked.append(address.absoluteString) }
        guard let server = servers[address.absoluteString] else { throw AccountProblem.offline }
        return try await ServerFactsFetch.fetch(server.url)
    }

    func release(_ address: URL, client: String) async -> Bool {
        guard let server = servers[address.absoluteString] else { return false }
        return await ReleaseStore.release(server.url, client: client, from: tokens)
    }

    @MainActor func account(_ address: URL, facts: ServerFacts) -> (service: AccountService, source: DataSource?)? {
        lock.withLock { asked.append(address.absoluteString) }
        guard let server = servers[address.absoluteString],
              let odin = try? AccountConfig.client(server.url, facts.client, tokens, space: facts.space) else { return nil }
        return (OdinAccount(odin, store: store), facts.space.isEmpty ? nil : (try? OdinData(odin, space: facts.space)))
    }
}

/// A store that can be locked, as the Keychain can.
final class LockedStore: TokenStore, @unchecked Sendable {
    private let lock = NSLock()
    private var kept: [String: Secret] = [:]
    private var closed = false
    var locked: Bool {
        get { lock.withLock { closed } }
        set { lock.withLock { closed = newValue } }
    }
    var names: [String] { lock.withLock { kept.keys.sorted() } }
    private func open<T>(_ work: () -> T) throws -> T {
        try lock.withLock {
            if closed { throw CocoaError(.fileReadNoPermission) }
            return work()
        }
    }
    func read(_ name: String) throws -> Secret? { try open { kept[name] } }
    func write(_ value: Secret, as name: String) throws { try open { kept[name] = value } }
    func remove(_ name: String) throws { try open { kept[name] = nil } }
}

/// The revoke goes on by itself after the release.
@MainActor private func until(_ done: () -> Bool) async throws {
    for _ in 0..<100 where !done() { try await Task.sleep(for: .milliseconds(20)) }
    #expect(done())
}

private let standard = ServerSetting.standardAddress
private let other = "https://other.example.com"

private func facts(_ space: String = "spc_1") -> Server.Answer {
    .json(#"{"format":1,"client":"cli_app","space":"\#(space)","later":true}"#)
}

private func made(space: String = "spc_1") async throws -> Server {
    let s = try await server()
    s["/app.json"] = facts(space)
    return s
}

@MainActor private func model(_ connector: Connector, _ store: MemoryPreferenceStore,
                              _ engine: NoEngine = NoEngine(), managed: Managed = Managed()) -> ServerModel {
    ServerModel(connector: connector, store: store, engine: engine, managed: managed, choosable: true)
}

@Suite(.serialized, .timeLimit(.minutes(1))) @MainActor
struct ServerTests {
    @Test(arguments: ["http://a.example.com", "https://user@a.example.com", "https://a.example.com/path",
                      "https://a.example.com?q=1", "https://", "ftp://a.example.com", "a.example.com",
                      "https://a.example.com#x", "https://a.example.com:0"])
    func aWrongAddressIsRefused(_ text: String) {
        #expect(ServerSetting.check(text) == nil)
    }

    @Test func managedWinsOverChosenAndChosenOverTheStandard() {
        let store = MemoryPreferenceStore()
        #expect(ServerSetting.read(managed: Managed(), store: store, choosable: true).address?.absoluteString == standard)
        store.set("https://chosen.example.com:8443", forKey: ServerSetting.chosenKey)
        #expect(ServerSetting.read(managed: Managed(), store: store, choosable: true).source == .chosen)
        let forced = ServerSetting.read(managed: Managed(values: ["ServerAddress": other, "ServerClient": "c"]), store: store, choosable: true)
        #expect(forced.isManaged && forced.address?.absoluteString == other && forced.client == "c")
    }

    /// What everybody downloads: neither a company's setting nor a choice of an earlier version leads elsewhere.
    @Test func anOrdinaryBuildKnowsOnlyPreensServer() async throws {
        let store = MemoryPreferenceStore()
        store.set(other, forKey: ServerSetting.chosenKey)
        let company = Managed(values: ["ServerAddress": "https://company.example.com", "ServerClient": "c", "ServerSpace": "s"])
        let read = ServerSetting.read(managed: company, store: store)
        #expect(read == ServerSetting(address: ServerSetting.check(ServerSetting.standardAddress)))
        #expect(!ServerSetting.isChoosable(nil) && !ServerSetting.isChoosable([:]))
        #expect(!ServerSetting.isChoosable(["PreenServerChoice": "false"]))
        #expect(ServerSetting.isChoosable(["PreenServerChoice": true]))
    }

    @Test func aWrongManagedAddressConnectsNowhere() async {
        let store = MemoryPreferenceStore()
        let connector = Connector(store)
        let server = model(connector, store, managed: Managed(values: ["ServerAddress": "http://a.example.com"]))
        await server.look()
        #expect(server.status == .managedWrong && server.account == nil)
        #expect(server.setting.problem == ServerText.managedWrong)
        await server.use(address: other)
        #expect(connector.addresses.isEmpty)
    }

    @Test func appJSONIsAskedForWithoutAnythingAboutThisMac() async throws {
        let s = try await made()
        defer { s.stop() }
        _ = try await ServerFactsFetch.fetch(s.url)
        // The last header has no line end of its own.
        let lines = try #require(s.requests.last?.head).lowercased().split(separator: "\r\n")
        #expect(lines.contains("user-agent: preen") && lines.contains("accept-language: en"))
    }

    @Test func appJSONTooLargeWrongOrRedirectedIsNotTaken() async throws {
        let s = try await Server(), away = try await Server()
        defer { s.stop(); away.stop() }
        away["/app.json"] = facts()
        let answers: [Server.Answer] = [
            .json(#"{"format":1,"client":"c","space":"","pad":"\#(String(repeating: "x", count: 5000))"}"#),
            .json(#"{"format":2,"client":"c"}"#), .json(#"{"format":1,"space":"s"}"#),
            .json(#"{"format":1,"client":"c","space":"a/b"}"#), .json("no"),
            Server.Answer(status: 302, headers: ["Location": away.url.appendingPathComponent("app.json").absoluteString]),
        ]
        for answer in answers {
            s["/app.json"] = answer
            await #expect(throws: (any Error).self) { try await ServerFactsFetch.fetch(s.url) }
        }
        #expect(away.requests.isEmpty)
    }

    @Test func theKeptAnswerServesWhenTheServerFails() async throws {
        let s = try await made()
        defer { s.stop() }
        let store = MemoryPreferenceStore(), connector = Connector(store)
        connector.servers[standard] = s
        let first = model(connector, store)
        await first.look()
        #expect(first.status == .ready && first.updates != nil)
        s["/app.json"] = .error(500, "internal")
        let later = model(connector, store)
        await later.look()
        #expect(later.status == .ready && later.account != nil)
        let never = model(Connector(MemoryPreferenceStore()), MemoryPreferenceStore())
        await never.look()
        #expect(never.status == .unreachable && never.account == nil)
    }

    @Test func withoutASpaceThereIsAnAccountAndNoData() async throws {
        let s = try await made(space: "")
        defer { s.stop() }
        let store = MemoryPreferenceStore(), connector = Connector(store)
        connector.servers[standard] = s
        let server = model(connector, store)
        await server.look()
        await server.account?.signIn(email: address, password: secretWord)
        #expect(server.account?.user?.id == "usr_1" && server.updates == nil)
    }

    @Test func aNewAddressSignsOutEmptiesAndForgets() async throws {
        let old = try await made(), new = try await made(space: "")
        defer { old.stop(); new.stop() }
        let store = MemoryPreferenceStore(), connector = Connector(store), engine = NoEngine()
        connector.servers = [standard: old, other: new]
        let server = model(connector, store, engine)
        await server.look()
        await server.account?.signIn(email: address, password: secretWord)
        #expect(server.account?.user != nil)
        store.set("1", forKey: "dataUpdateLastLook")
        await server.use(address: other)
        #expect(server.status == .ready && server.account?.state == .signedOut && server.updates == nil)
        try await until { old.requests.contains { $0.path == "/heimdall/revoke" } }
        #expect(store.string(forKey: "dataUpdateLastLook") == nil && engine.clears > 0)
    }

    @Test func aRefusedAddressKeepsTheOneInUse() async throws {
        let s = try await made()
        defer { s.stop() }
        let store = MemoryPreferenceStore(), connector = Connector(store)
        connector.servers[standard] = s
        let server = model(connector, store)
        await server.look()
        await server.use(address: "http://a.example.com")
        #expect(server.addressProblem == ServerText.wrongAddress)
        #expect(server.setting.address?.absoluteString == standard && server.status == .ready)
    }

    private enum Change: CaseIterable { case managedClientAndSpace, managedClient, newClientOfTheServer, lockedKeychain }

    /// A session of an earlier client is signed out where it was made, in each of the four ways.
    @Test(arguments: 0..<4)
    func aSessionOfAnEarlierClientDoesNotStay(way: Int) async throws {
        let change = Change.allCases[way]
        let s = try await made()
        defer { s.stop() }
        let store = MemoryPreferenceStore(), connector = Connector(store)
        connector.servers[standard] = s
        let first = model(connector, store)
        await first.look()
        await first.account?.signIn(email: address, password: secretWord)
        #expect(connector.tokens.names.count == 1)
        first.stop()

        var managed = Managed()
        switch change {
        case .managedClientAndSpace: managed.values = ["ServerClient": "cli_new", "ServerSpace": "spc_1"]
        case .managedClient: managed.values = ["ServerClient": "cli_new"]
        case .newClientOfTheServer, .lockedKeychain:
            s["/app.json"] = .json(#"{"format":1,"client":"cli_new","space":"spc_1"}"#)
        }
        let later = model(connector, store, managed: managed)
        if change == .lockedKeychain {
            connector.tokens.locked = true
            await later.look()
            connector.tokens.locked = false
            #expect(connector.tokens.names.count == 1)
        }
        await later.look()
        #expect(connector.tokens.names.isEmpty)
        try await until { s.requests.contains { $0.path == "/heimdall/revoke" && $0.body.contains("refresh1") } }
    }

    @Test func noTokenOfAnOldSessionGoesToAnotherAddress() async throws {
        let old = try await made(), new = try await made()
        defer { new.stop() }
        let store = MemoryPreferenceStore(), connector = Connector(store)
        connector.servers = [standard: old, other: new]
        let first = model(connector, store)
        await first.look()
        await first.account?.signIn(email: address, password: secretWord)
        first.stop()
        // The old server is away, and the address changed while Preen was not running.
        old.stop()
        store.set(other, forKey: ServerSetting.chosenKey)
        await model(connector, store).look()
        #expect(connector.tokens.names.isEmpty)
        #expect(!new.requests.contains { $0.body.contains("refresh1") || $0.head.contains("refresh1") })
    }

    @Test(arguments: [("ServerClient", ""), ("ServerClient", "a b"), ("ServerSpace", ""), ("ServerSpace", "a/b")])
    func aWrongManagedClientOrSpaceConnectsNowhere(key: String, value: String) async {
        let store = MemoryPreferenceStore(), connector = Connector(store)
        let server = model(connector, store, managed: Managed(values: [key: value]))
        await server.look()
        #expect(server.status == .managedWrong && server.account == nil && connector.addresses.isEmpty)
    }

    @Test(arguments: [(404, ServerText.noAccount), (500, ServerText.unreadable), (200, ServerText.unreadable)])
    func aServerThatAnswersIsNotCalledUnreachable(status: Int, words: String) async throws {
        let s = try await Server()
        defer { s.stop() }
        s["/app.json"] = Server.Answer(status: status, body: Data("no".utf8))
        let store = MemoryPreferenceStore(), connector = Connector(store)
        connector.servers[standard] = s
        let server = model(connector, store)
        await server.look()
        #expect(server.status == .unreachable && server.whyUnreachable == words)
        let away = model(Connector(MemoryPreferenceStore()), MemoryPreferenceStore())
        await away.look()
        #expect(away.whyUnreachable == ServerText.unreachable)
    }

    @Test func aSilentOldServerHoldsNothingUp() async throws {
        let old = try await made(), new = try await made()
        defer { old.stop(); new.stop() }
        let store = MemoryPreferenceStore(), connector = Connector(store)
        connector.servers = [standard: old, other: new]
        let server = model(connector, store)
        await server.look()
        await server.account?.signIn(email: address, password: secretWord)
        var silent = Server.Answer()
        silent.delay = 120
        old["/heimdall/revoke"] = silent
        old["/heimdall/token"] = silent
        let clock = ContinuousClock(), start = clock.now
        await server.use(address: other)
        #expect(server.status == .ready && clock.now - start < .seconds(60))
        #expect(connector.tokens.names.isEmpty)
        #expect(store.string(forKey: ServerModel.sessionsKey) == nil)
    }
}
