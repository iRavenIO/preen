import AppKit
import PreenKit
import SwiftUI
import Testing
@testable import PreenUI

final class SceneAccount: AccountService, @unchecked Sendable {
    var configured = true
    var user: AccountUser?
    var step = AccountStep.ready
    var offered = SignInMethods(password: true, providers: [.init(id: "work", kind: "oidc", name: "Work")],
                                registration: true)
    var hangs = false
    var fails: AccountProblem?
    func current() async -> AccountUser? { user }
    func methods() async throws -> SignInMethods { offered }
    func signIn(email: String, password: String) async throws -> AccountStep {
        if hangs { try await Task.sleep(for: .seconds(600)) }
        if let fails { throw fails }
        return step
    }
    func secondFactor(_ code: String) async throws -> AccountStep { .ready }
    func newPassword(_ password: String) async throws -> AccountStep { .ready }
    func finish() async throws -> AccountUser { AccountUser(id: "usr_1", email: "ada@example.com") }
    func signInWithProvider() async throws -> AccountUser { try await finish() }
    func register(email: String, name: String, password: String) async throws {}
    func checkProof(email: String, password: String) async throws -> AccountStep { .proveAddress }
    func sendAgain() async throws {}
    func forgotPassword(email: String) async throws {}
    func cancel() async {}
    func signOut() async throws {}
    func deleteAccount() async throws {}
    func changes() -> AsyncStream<AccountChange> { AsyncStream { _ in } }
}

struct NoManaged: ManagedSettings {
    var values: [String: String] = [:]
    func forced(_ key: String) -> String? { values[key] }
}

struct SceneServer: ServerConnector {
    var reachable = true
    var user: AccountUser?
    var data = SceneData()
    var problem: ServerFactsProblem?
    var space = "spc"
    func release(_ address: URL, client: String) async -> Bool { true }
    func facts(_ address: URL) async throws -> ServerFacts {
        guard reachable else { throw AccountProblem.offline }
        if let problem { throw problem }
        return ServerFacts(client: "cli", space: space)
    }
    @MainActor func account(_ address: URL, facts: ServerFacts) -> (service: AccountService, source: DataSource?)? {
        let account = SceneAccount()
        account.user = user
        return (account, space.isEmpty ? nil : data)
    }
}

@MainActor private func server(reachable: Bool = true, managed: NoManaged = NoManaged(), choosable: Bool = true) async -> ServerModel {
    let server = ServerModel(connector: SceneServer(reachable: reachable), store: MemoryPreferenceStore(),
                             engine: SceneData(), managed: managed, choosable: choosable)
    await server.look()
    return server
}

final class SceneData: DataEngine, DataSource, HelperDataInstalling, @unchecked Sendable {
    var hangs = false
    let folder = FileManager.default.temporaryDirectory.appendingPathComponent("preen-account-\(UUID().uuidString)")
    func dataState() async throws -> DataState {
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let kinds = [("malware", "built-in"), ("geomap", "update"), ("agent-rules", "built-in"),
                     ("blocklist-phishing", "update")]
        return DataState(incoming: folder.path, kinds: kinds.map { .init(kind: $0.0, version: 1, date: "2026-12-24", source: $0.1) }
            + ["geoip", "blocklist-social"].map { .init(kind: $0, source: "none") })
    }
    func dataIndex(_ index: String) async throws -> [DataIndexEntry] {
        ["malware", "geomap", "blocklist-phishing"].map { .init(kind: $0, version: 2, file: $0, size: 1) }
    }
    func dataInstall(kind: String, file: String) async throws {
        if kind == "geomap" { throw EngineError.engine(code: "bad-signature", message: "") }
    }
    func dataClear() async throws {}
    func index() async throws -> Data { Data("{}".utf8) }
    func fetch(file: String, size: Int64, to: URL) async throws {
        if hangs { try await Task.sleep(for: .seconds(600)) }
        try Data([1]).write(to: to)
    }
    func ready() async -> Bool { true }
    func install(kind: String, file: URL) async throws { throw HelperDataProblem.unavailable }
}

@MainActor private func keep(_ name: String, _ content: some View) throws {
    let view = content
        .padding(Gap.l).frame(width: SettingsView.width).background(Backdrop())
        .environment(\.staticRender, true).fixedSize(horizontal: false, vertical: true)
    try ScreenPictures.keep("account-\(name)", view: view, scale: 2)
}

@MainActor private func picture(_ name: String, _ account: AccountModel, _ updates: DataUpdateModel? = nil,
                                registering: Bool = false) throws {
    try keep(name, VStack { AccountForm(account: account, updates: updates, registering: registering) })
}

@MainActor private func until(_ done: () -> Bool) async throws {
    try await waitUntil("the expected state") { done() }
}

@Suite(.serialized) @MainActor
struct AccountScreenTests {
    @Test func everyStateOfTheSignIn() async throws {
        let service = SceneAccount()
        let account = AccountModel(service: service)
        await account.loadMethods()
        try picture("01-signed-out", account)
        try picture("02-make-an-account", account, registering: true)
        service.fails = .wrongPassword
        await account.signIn(email: "ada@example.com", password: "p")
        try picture("03-wrong-password", account)
        service.fails = nil
        service.step = .secondFactor
        await account.signIn(email: "ada@example.com", password: "p")
        try picture("04-second-factor", account)
        await account.cancel()
        service.step = .newPassword
        await account.signIn(email: "ada@example.com", password: "p")
        try picture("08-own-password", account)
        await account.cancel()
        await account.register(email: "ada@example.com", name: "Ada", password: "p")
        try picture("05-open-the-link", account)
        await account.cancel()
        service.hangs = true
        let run = Task { await account.signIn(email: "ada@example.com", password: "p") }
        try await until { account.state == .working }
        try picture("06-working", account)
        await account.cancel()
        run.cancel()
        service.offered = SignInMethods(password: false)
        await account.loadMethods()
        try picture("07-no-sign-in", account)
    }

    @Test func signedInWithTheData() async throws {
        let service = SceneAccount()
        service.user = AccountUser(id: "usr_1", email: "ada@example.com")
        let account = AccountModel(service: service)
        await account.start()
        try picture("08-signed-in-no-data", account)
        let data = SceneData()
        let updates = DataUpdateModel(engine: data, source: data, helper: data, store: MemoryPreferenceStore(),
                                      user: { "usr_1" })
        await updates.update(byHand: true)
        try picture("09-signed-in", account, updates)
        account.askDelete()
        try picture("10-delete", account, updates)
    }

    @Test func theServerTheOfferAndTheQuietLine() async throws {
        let ready = await server()
        try keep("11-server", AccountSettingsView(server: ready))
        try keep("12-unreachable", AccountSettingsView(server: await server(reachable: false)))
        try keep("13-managed", AccountSettingsView(server: await server(
            managed: NoManaged(values: ["ServerAddress": "https://work.example.com"]))))
        try keep("14-managed-wrong", AccountSettingsView(server: await server(
            managed: NoManaged(values: ["ServerAddress": "no"]))))
        // What everybody downloads has the account and no server.
        let ordinary = await server(managed: NoManaged(values: ["ServerAddress": "https://work.example.com"]), choosable: false)
        #expect(ordinary.setting.host == "preen.iraven.io")
        try keep("17-ordinary", AccountSettingsView(server: ordinary))
        try keep("18-sign-in", AccountOfferView(server: ordinary, close: {}, making: false))
        await ordinary.use(address: "https://other.example.com")
        #expect(ordinary.setting.host == "preen.iraven.io")
        #expect(ready.offers)
        try keep("15-offer", AccountOfferView(server: ready, close: {}))
        try keep("16-line", NewerRulesLine().environment(ready))
    }
}
