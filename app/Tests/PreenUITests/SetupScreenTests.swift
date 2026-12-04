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
    let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
    app.setupAvailable = true
    app.helper = helper
    await app.start()
    return (app, helper)
}

@Suite(.serialized) @MainActor
struct SetupScreenTests {
    @Test func stepOneIsCurrentWithTheOnePrimaryButton() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.notRegistered))
        #expect(app.setupShown && app.setupLayout.rows.map(\.primary) == [true, false])
        try await snapshot("setup2-01-step1", window(app))
    }

    @Test func stepOneShowsItsShortGuideAfterTheButton() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.notRegistered))
        // The press is recorded without opening System Settings: the view's action is the only place that does.
        app.setupButtonPressed(.openSystemSettings)
        #expect(app.setupRows[0].guide != nil && app.setupRows[0].again == .openSystemSettings)
        try await snapshot("setup2-02-step1-guide", window(app))
    }

    @Test func stepTwoIsCurrentAndStepOneIsFolded() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.notRegistered))
        #expect(app.setupLayout.current == 1 && app.setupRows[0].phase == .collapsed)
        try await snapshot("setup2-03-step2", window(app))
    }

    @Test func stepTwoWaitsForTheApprovalWithItsGuide() async throws {
        let service = SetupFakeService(.requiresApproval)
        let (app, helper) = await setupWindow(access: "granted", service: service)
        app.setupButtonPressed(.installHelper)
        #expect(helper.state == .needsApproval && service.registers == 0)
        #expect(app.setupRows[1].guide != nil)
        try await snapshot("setup2-03b-step2-guide", window(app))
    }

    @Test func bothDoneOffersTheFirstScan() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.enabled), reply: setupReady)
        #expect(app.setupLayout.allPassed && app.setupLayout.bothDone)
        try await snapshot("setup2-04-all-done", window(app))
    }

    @Test func theFloatingGuidePanel() async throws {
        let view = SetupGuidePanelView(step: .access, close: {}).padding(Gap.l).background(Color(white: 0.2))
        let r = ImageRenderer(content: view.environment(\.staticRender, true))
        r.scale = 2
        let cg = try #require(r.cgImage, "no image")
        let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
        #expect(png.count > 3_000)
        if let dir = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !dir.isEmpty {
            try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try png.write(to: URL(fileURLWithPath: dir).appendingPathComponent("setup2-05-floating-guide.png"))
        }
    }

    @Test func aSilentHelperOffersReinstallWithTheNewWords() async throws {
        let (app, helper) = await setupWindow(access: "granted", service: SetupFakeService(.enabled))
        #expect(helper.state == .noAnswer)
        #expect(app.setupRows[1].button == .reinstallHelper && app.setupRows[1].text == HelperText.noAnswer)
        try await snapshot("setup2-07-no-answer", window(app))
    }

    @Test func aCopyInTheWrongPlaceHasNoInstallButton() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.notRegistered), path: "/Users/x/Downloads/Preen.app")
        #expect(app.setupRows[1].button == nil && app.setupRows[1].text == HelperText.wrongPlace)
        try await snapshot("setup2-06-wrong-place", window(app))
    }
}
