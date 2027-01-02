import Foundation
import Testing
@testable import PreenKit

/// Holds a call until the test lets it go.
actor AccountHold {
    private var open = false
    private var waiting: [CheckedContinuation<Void, Never>] = []
    private(set) var arrived = false
    func wait() async {
        arrived = true
        if !open { await withCheckedContinuation { waiting.append($0) } }
    }
    func release() {
        open = true
        waiting.forEach { $0.resume() }
        waiting = []
    }
    func untilArrived() async {
        do {
            try await within(testWaitLimit, "the request arrived") {
                while !(await self.arrived) { try await Task.sleep(for: .milliseconds(2)) }
            }
        } catch {}
    }
}

let ada = AccountUser(id: "usr_1", email: "ada@example.com")

final class FakeAccountService: AccountService, @unchecked Sendable {
    struct Script {
        var configured = true
        var current: AccountUser?
        var user = ada
        var step = AccountStep.ready
        var methods = SignInMethods(password: true, registration: true)
        var check = AccountStep.proveAddress
        var afterFactor = AccountStep.ready
        var afterPassword = AccountStep.ready
        var code = ""
        var fail: [String: AccountProblem] = [:]
    }
    private let lock = NSLock()
    private var script = Script()
    private var seen: [String] = []
    var calls: [String] { lock.withLock { seen } }
    var code: String { lock.withLock { script.code } }
    func set(_ change: (inout Script) -> Void) { lock.withLock { change(&script) } }

    private func run(_ name: String) throws -> Script {
        try lock.withLock {
            seen.append(name)
            if let problem = script.fail[name] { throw problem }
            return script
        }
    }

    var configured: Bool { lock.withLock { script.configured } }
    func current() async -> AccountUser? { lock.withLock { script.current } }
    func methods() async throws -> SignInMethods { try run("methods").methods }
    func signIn(email: String, password: String) async throws -> AccountStep { try run("signIn").step }
    func secondFactor(_ code: String) async throws -> AccountStep {
        _ = try run("secondFactor")
        set { $0.code = code }
        return lock.withLock { script.afterFactor }
    }
    func newPassword(_ password: String) async throws -> AccountStep { try run("newPassword").afterPassword }
    func finish() async throws -> AccountUser {
        let user = try run("finish").user
        set { $0.current = user }
        return user
    }
    func signInWithProvider() async throws -> AccountUser { _ = try run("provider"); return try await finish() }
    func register(email: String, name: String, password: String) async throws { _ = try run("register") }
    func checkProof(email: String, password: String) async throws -> AccountStep { try run("check").check }
    func sendAgain() async throws { _ = try run("sendAgain") }
    func forgotPassword(email: String) async throws { _ = try run("forgot") }
    func cancel() async {}
    func signOut() async throws { _ = try run("signOut"); set { $0.current = nil } }
    func deleteAccount() async throws { _ = try run("delete"); set { $0.current = nil } }
    func changes() -> AsyncStream<AccountChange> { AsyncStream { _ in } }
}

@MainActor
private func signedIn(_ service: FakeAccountService) async -> AccountModel {
    service.set { $0.current = ada }
    let model = AccountModel(service: service)
    await model.start()
    return model
}

private final class ProofClock: @unchecked Sendable { var time = Date(timeIntervalSince1970: 1000) }

@MainActor
struct AccountModelTests {
    @Test func nothingIsShownOrCalledWithoutAServer() async {
        let service = FakeAccountService()
        service.set { $0.configured = false }
        let model = AccountModel(service: service)
        await model.start()
        await model.loadMethods()
        await model.signIn(email: "ada@example.com", password: "p")
        #expect(model.state == .hidden)
        #expect(service.calls.isEmpty)
    }

    @Test func aPasswordSignsIn() async {
        let service = FakeAccountService()
        let model = AccountModel(service: service)
        var told = 0
        model.onSignedIn = { told += 1 }
        await model.signIn(email: "  ada@example.com \n", password: "p")
        #expect(model.state == .signedIn(ada))
        #expect(told == 1)
    }

    @Test(arguments: ["", "ada", "ada@example", "a@@b.com", "a b@c.com", "@c.com", "a@.com", "a@c.",
                      String(repeating: "a", count: 250) + "@c.com"])
    func aBadAddressIsNeverSent(_ text: String) async {
        let service = FakeAccountService()
        let model = AccountModel(service: service)
        await model.signIn(email: text, password: "p")
        #expect(model.state == .signedOut)
        #expect(model.problem == AccountText.words(.badAddress))
        #expect(service.calls.isEmpty)
    }

    @Test func aWrongPasswordStaysSignedOut() async {
        let service = FakeAccountService()
        service.set { $0.fail["signIn"] = .wrongPassword }
        let model = AccountModel(service: service)
        await model.signIn(email: "ada@example.com", password: "p")
        #expect(model.state == .signedOut)
        #expect(model.problem == AccountText.words(.wrongPassword))
    }

    @Test(arguments: ["12345", "1234567", "abcdefghi", "abcde-fghi1", "abcde-fghij-k", ""])
    func whatCanBeNoSecondFactorIsNeverSent(_ text: String) async {
        let service = FakeAccountService()
        service.set { $0.step = .secondFactor }
        let model = AccountModel(service: service)
        await model.signIn(email: "ada@example.com", password: "p")
        await model.secondFactor(code: text)
        #expect(model.problem == AccountText.badCode && !service.calls.contains("secondFactor"))
    }

    @Test(arguments: [(" 123 456 ", "123456"), ("ABCDE-fgh27", "abcdefgh27")])
    func aCodeAndARecoveryCodeAreTaken(typed: String, sent: String) async {
        let service = FakeAccountService()
        service.set { $0.step = .secondFactor }
        let model = AccountModel(service: service)
        await model.signIn(email: "ada@example.com", password: "p")
        await model.secondFactor(code: typed)
        #expect(model.state == .signedIn(ada) && service.code == sent)
    }

    @Test(arguments: [AccountStep.ready, .secondFactor])
    func aPasswordOfAnotherIsReplacedOnTheWay(first: AccountStep) async {
        let service = FakeAccountService()
        service.set { $0.step = first == .ready ? .newPassword : first; $0.afterFactor = .newPassword }
        let model = AccountModel(service: service)
        await model.signIn(email: "ada@example.com", password: "given")
        if first == .secondFactor { await model.secondFactor(code: "123456") }
        #expect(model.state == .newPassword(email: "ada@example.com") && model.problem == nil)
        await model.newPassword("")
        #expect(model.problem != nil && !service.calls.contains("newPassword"))
        // A refused one leaves the page where it is.
        service.set { $0.fail["newPassword"] = .samePassword }
        await model.newPassword("given")
        #expect(model.state == .newPassword(email: "ada@example.com") && model.problem == AccountText.words(.samePassword))
        service.set { $0.fail = [:] }
        await model.newPassword("my own")
        #expect(model.state == .signedIn(ada) && model.problem == nil)
    }

    @Test func aNewPasswordCanLeadToTheMailAndCanBeGivenUp() async {
        let service = FakeAccountService()
        service.set { $0.step = .newPassword; $0.afterPassword = .proveAddress }
        let model = AccountModel(service: service)
        await model.signIn(email: "ada@example.com", password: "given")
        await model.newPassword("my own")
        #expect(model.state == .proving(email: "ada@example.com") && model.canSendAgain)
        await model.cancel()
        await model.signIn(email: "ada@example.com", password: "given")
        await model.cancel()
        #expect(model.state == .signedOut)
        await model.newPassword("my own")
        #expect(model.state == .signedOut && service.calls.filter { $0 == "newPassword" }.count == 1)
    }

    @Test func aRefusedPasswordSaysWhatIsAllowed() {
        #expect(AccountText.words(.passwordRules(min: 10, max: 200)) == "Choose a password of 10 to 200 characters.")
        #expect(AccountText.words(.passwordRules(min: 10, max: nil)) == "Choose a password of at least 10 characters.")
        #expect(AccountText.words(.passwordRules(min: nil, max: 200)) == "The server does not take this password. Choose another one.")
    }

    private func proving(_ service: FakeAccountService, _ clock: ProofClock) async -> AccountModel {
        let model = AccountModel(service: service, now: { clock.time })
        await model.loadMethods()
        await model.register(email: "ada@example.com", name: "Ada", password: "p")
        clock.time += AccountModel.proofGap
        return model
    }

    @Test func aLookSaysNotYetAndSignsInLater() async {
        let service = FakeAccountService(), clock = ProofClock()
        let model = await proving(service, clock)
        await model.checkProof(password: "p")
        #expect(model.state == .proving(email: "ada@example.com") && model.notice == AccountText.notConfirmed)
        service.set { $0.check = .ready }
        await model.checkProof(password: "p")
        #expect(service.calls.filter { $0 == "check" }.count == 1)
        clock.time += AccountModel.proofGap
        await model.checkProof(password: "p")
        #expect(model.state == .signedIn(ada))
    }

    @Test func theWaitTheServerAsksForIsKept() async {
        let service = FakeAccountService(), clock = ProofClock()
        let model = await proving(service, clock)
        service.set { $0.check = .later(60) }
        await model.checkProof(password: "p")
        #expect(model.problem == AccountText.words(.tooManyTries))
        clock.time += 59
        await model.checkProof(password: "p")
        #expect(service.calls.filter { $0 == "check" }.count == 1)
        clock.time += 1
        await model.checkProof(password: "p")
        #expect(service.calls.filter { $0 == "check" }.count == 2)
    }

    @Test(arguments: [(15.0 * 60, "p"), (10, "")])
    func afterAQuarterOfAnHourOrWithoutThePasswordThePersonSignsIn(after: Double, password: String) async {
        let service = FakeAccountService(), clock = ProofClock()
        let model = await proving(service, clock)
        clock.time += after
        await model.checkProof(password: password)
        #expect(model.state == .signedOut && model.notice == AccountText.openThenSignIn)
        #expect(!service.calls.contains("check"))
    }

    @Test func anUnprovedAddressAfterTheSecondFactorWaitsWithoutSendAgain() async {
        let service = FakeAccountService()
        service.set { $0.step = .secondFactor; $0.afterFactor = .proveAddressNoMail }
        let model = AccountModel(service: service)
        await model.signIn(email: "ada@example.com", password: "p")
        await model.secondFactor(code: "123456")
        #expect(model.state == .proving(email: "ada@example.com") && !model.canSendAgain)
    }

    @Test func closedRegistrationMakesNoAccount() async {
        let service = FakeAccountService()
        service.set { $0.methods = SignInMethods(password: true, registration: false) }
        let model = AccountModel(service: service)
        await model.loadMethods()
        await model.register(email: "ada@example.com", name: "Ada", password: "p")
        #expect(model.state == .signedOut && !service.calls.contains("register"))
    }

    @Test func aClosedProviderSignInSaysNothing() async {
        let service = FakeAccountService()
        service.set { $0.fail["provider"] = .cancelled }
        let model = AccountModel(service: service)
        await model.signInWithProvider()
        #expect(model.state == .signedOut && model.problem == nil)
    }

    @Test func signingOutTellsAndForgets() async {
        let service = FakeAccountService()
        let model = await signedIn(service)
        var told = 0
        model.onSignedOut = { told += 1 }
        await model.signOut()
        #expect(model.state == .signedOut && told == 1)
    }

    @Test func aLockedKeychainKeepsThePersonSignedIn() async {
        let service = FakeAccountService()
        service.set { $0.fail["signOut"] = .keptOnDevice }
        let model = await signedIn(service)
        await model.signOut()
        #expect(model.state == .signedIn(ada) && model.problem == AccountText.words(.keptOnDevice))
    }

    @Test func aSignOutWithoutANetworkSignsOutAndSaysSo() async {
        let service = FakeAccountService()
        service.set { $0.fail["signOut"] = .other }
        let model = await signedIn(service)
        await model.signOut()
        #expect(model.state == .signedOut && model.problem == AccountText.signOutUnsure)
    }

    @Test(arguments: [("usr_1", true), ("usr_2", false)])
    func aDeletionThatAsksForANewSignInDeletesOnlyThatPerson(id: String, deletes: Bool) async {
        let service = FakeAccountService()
        service.set { $0.fail["delete"] = .signInAgain }
        let model = await signedIn(service)
        model.askDelete()
        await model.delete()
        #expect(model.state == .signedOut && model.deleting == ada)
        service.set { $0.fail = [:]; $0.user = AccountUser(id: id, email: "x@example.com"); $0.current = $0.user }
        let before = service.calls.filter { $0 == "delete" }.count
        await model.signIn(email: "x@example.com", password: "p")
        #expect((service.calls.filter { $0 == "delete" }.count > before) == deletes)
        if !deletes { #expect(model.problem == AccountText.otherAccount) }
    }

    @Test func givingUpADeletionKeepsTheSignIn() async {
        let service = FakeAccountService()
        service.set { $0.fail["delete"] = .signInAgain }
        let model = await signedIn(service)
        model.askDelete()
        await model.delete()
        await model.cancel()
        #expect(model.state == .signedIn(ada) && model.deleting == nil)
    }
}
