import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// Pictures of the first-run setup in its states. The registration and the connection are fakes:
// nothing here registers a helper or connects to one.

private final class SetupFakeService: HelperService, @unchecked Sendable {
    private let lock = NSLock()
    private var current: HelperServiceStatus
    private(set) var registers = 0
    init(_ status: HelperServiceStatus) { current = status }
    var status: HelperServiceStatus { lock.withLock { current } }
    func register() throws { lock.withLock { registers += 1; current = .requiresApproval }; throw SetupFakeError() }
    func unregister() async throws {}
}

private struct SetupFakeError: Error {}

private struct SetupFakeClient: HelperClient {
    var reply: Result<HelperReply, HelperFailure> = .failure(.timedOut)
    func ownTeam() -> String? { "AAAAAAAAAA" }
    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> { reply }
}

private let setupReady = Result<HelperReply, HelperFailure>.success(HelperReply(events: [], reply: Data(
    #"{"id":"app-1","type":"hello","protocol":1,"build":"00000042","bundle":"/Applications/Preen.app","floor":"00000000","status":"ok","person":{"uid":501,"admin":true},"access":{"trash":"yes","tcc":"yes"}}"#.utf8)))

@MainActor
private func setupWindow(access: String, service: SetupFakeService, reply: Result<HelperReply, HelperFailure> = .failure(.timedOut),
                         path: String = "/Applications/Preen.app") async -> (AppModel, HelperModel) {
    let e = ScreenEngine()
    e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "0.1.0", fullDiskAccess: access, locations: [])))])
    let helper = HelperModel(service: service, client: SetupFakeClient(reply: reply), appBuild: "00000042", bundlePath: path,
                             helloTimeout: .seconds(1))
    await helper.refresh()
    let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
    app.setupAvailable = true
    app.helper = helper
    await app.start()
    return (app, helper)
}

@Suite(.serialized) @MainActor
struct SetupScreenTests {
    @Test func firstRun() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.notRegistered))
        #expect(app.setupShown && app.setupRows.map(\.mark) == [.todo, .todo])
        try await snapshot("setup-01-first-run", window(app))
    }

    @Test func theHelperWaitsForTheApproval() async throws {
        let service = SetupFakeService(.requiresApproval)
        let (app, helper) = await setupWindow(access: "granted", service: service)
        #expect(helper.state == .needsApproval && service.registers == 0)
        #expect(app.setupRows.map(\.mark) == [.done, .waiting])
        try await snapshot("setup-02-needs-approval", window(app))
    }

    @Test func bothDone() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.enabled), reply: setupReady)
        #expect(app.setupRows.map(\.mark) == [.done, .done])
        try await snapshot("setup-03-all-done", window(app))
    }

    @Test func aCopyInTheWrongPlaceHasNoInstallButton() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.notRegistered), path: "/Users/x/Downloads/Preen.app")
        #expect(app.setupRows[1].button == nil && app.setupRows[1].text == HelperText.wrongPlace)
        try await snapshot("setup-04-wrong-place", window(app))
    }

    @Test func startUsingPreenClosesTheSetupAndShowsTheApp() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.notRegistered))
        app.closeSetup()
        #expect(!app.setupShown)
        try await snapshot("setup-05-after-start", window(app))
    }
}
