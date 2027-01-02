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
        try await snapshot("setup-01-step1", window(app))
    }

    @Test func stepOneShowsItsShortGuideAfterTheButton() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.notRegistered))
        // The press is recorded without opening System Settings: the view's action is the only place that does.
        app.setupButtonPressed(.openSystemSettings)
        #expect(app.setupRows[0].guide != nil && app.setupRows[0].again == .openSystemSettings)
        try await snapshot("setup-02-step1-guide", window(app))
    }

    @Test func stepTwoIsCurrentAndStepOneIsFolded() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.notRegistered))
        #expect(app.setupLayout.current == 1 && app.setupRows[0].phase == .collapsed)
        try await snapshot("setup-03-step2", window(app))
    }

    @Test func stepTwoWaitsForTheApprovalWithItsGuide() async throws {
        let service = SetupFakeService(.requiresApproval)
        let (app, helper) = await setupWindow(access: "granted", service: service)
        app.setupButtonPressed(.installHelper)
        #expect(helper.state == .needsApproval && service.registers == 0)
        #expect(app.setupRows[1].guide != nil)
        try await snapshot("setup-03b-step2-guide", window(app))
    }

    @Test func bothDoneOffersTheFirstScan() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.enabled), reply: setupReady)
        #expect(app.setupLayout.allPassed && app.setupLayout.allDone)
        try await snapshot("setup-04-all-done", window(app))
    }

    @Test func goingOnWithoutTheAccessLeadsToTheHelper() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.notRegistered))
        app.skipSetupStep(.access)
        let layout = app.setupLayout
        #expect(layout.current == 1 && layout.progress == "Step 2 of 2")
        #expect(layout.rows.map(\.primary) == [false, true] && layout.rows[0].skipped && layout.rows[0].guide == nil)
        #expect(layout.rows[1].button == .installHelper && !layout.allDone)
        try await snapshot("setup-08-without-access", setupPage(app))
        app.skipSetupStep(.helper)
        let last = app.setupLayout
        #expect(last.allPassed && !last.allDone && last.leftOut == ["Full Disk Access", "Administrator helper"])
        try await snapshot("setup-09-both-skipped", setupPage(app))
    }

    @Test func theAccessThatIsOnIsNeverSkipped() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.requiresApproval))
        app.skipSetupStep(.access)
        #expect(app.setupRows[0].mark == .done && !app.setupRows[0].skipped)
    }

    @Test func theHelperGuideComesAlsoWithoutTheAccess() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.requiresApproval))
        app.skipSetupStep(.access)
        #expect(app.setupRows[1].button == .openLoginItems)
        app.setupButtonPressed(.installHelper)
        let row = app.setupRows[1]
        #expect(row.guide == SetupText.helperGuide && row.again == .openLoginItems && row.button == nil)
    }

    @Test func theNewPagesAreShown() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.enabled), reply: setupReady)
        let parts: [(String, SetupFacts)] = [
            ("setup-11-monitor", SetupFacts(access: .granted, monitor: .off, filter: .off)),
            ("setup-12-filter", SetupFacts(access: .granted, monitor: .on, filter: .waitingForApproval)),
            ("setup-13-notifications", SetupFacts(access: .granted, notifications: true, permission: .notAsked)),
        ]
        for (name, facts) in parts {
            let layout = SetupRules.layout(facts)
            let row = layout.rows[try #require(layout.current)]
            try await snapshot(name, ZStack {
                Backdrop()
                VStack(spacing: Gap.l) {
                    SetupSteps(layout: layout)
                    SetupStepView(row: row, number: layout.number, progress: layout.progress, press: { _ in }, skip: {})
                }
            }.environment(\.staticRender, true))
        }
        #expect(app.setupShown)
    }

    /// Clicks through the setup in a window off the screen. Only the way on is pressed: no button here opens System Settings.
    @Test func continueWithoutItGoesOnAndIsWholeAtTheSmallestWindow() async throws {
        let service = SetupFakeService(.notRegistered)
        let (app, _) = await setupWindow(access: "denied", service: service)
        let recorder = FrameRecorder()
        let size = NSSize(width: Metrics.minWidth, height: Metrics.minHeight)
        let w = try await partWindow(SetupView(app: app, guide: nil), size: size, recorder: recorder)
        defer { w.close() }
        let main = try #require(recorder.frames["setup-button:1"])
        #expect(main.minX >= 0 && main.maxX <= size.width && main.minY >= 0 && main.maxY <= size.height, "\(main)")
        try await partClick(w, "setup-skip:1", recorder)
        try await waitUntil("the helper's page") { recorder.frames["setup-button:2"] != nil }
        #expect(recorder.marks["setup-step:1"] == "skipped" && app.setupShown)
        try await partClick(w, "setup-skip:2", recorder)
        try await waitUntil("the last page") { recorder.frames["setup-first-scan"] != nil }
        try await partClick(w, "setup-not-now", recorder)
        try await waitUntil("closed") { !app.setupShown }
        #expect(service.registers == 0)
    }

    private struct NoHold: UpdateConditions { func hold() async -> UpdateHold? { nil } }

    /// The last page offers the daily updates. The switch only asks, and Cancel leaves them off.
    @Test func theLastPageOffersTheDailyUpdates() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.notRegistered))
        let store = MemoryPreferenceStore()
        let auto = AutoUpdates(scans: ScanScheduler(store: store), updates: { nil }, conditions: NoHold(), store: store)
        app.autoUpdates = auto
        let recorder = FrameRecorder()
        let w = try await partWindow(SetupView(app: app, guide: nil), size: NSSize(width: 1100, height: 900), recorder: recorder)
        defer { w.close() }
        for (step, next) in [("setup-skip:1", "setup-skip:2"), ("setup-skip:2", "setup-auto-updates")] {
            try await partClick(w, step, recorder)
            try await waitUntil(next) { recorder.frames[next] != nil }
        }
        try ScreenPictures.keep("setup-12-daily-updates", view: setupPage(app).frame(width: 1100, height: 900))
        for answer in ["auto-updates-cancel", "auto-updates-yes"] {
            #expect(!auto.isOn)
            try await partClick(w, "setup-auto-updates", recorder)
            try await waitUntil("the question") { auto.asking && !auto.isOn && recorder.frames[answer] != nil }
            try await Task.sleep(for: .milliseconds(900))
            try await partClick(w, answer, recorder)
            try await waitUntil("the answer") { !auto.asking }
        }
        #expect(auto.isOn && app.setupShown)
    }

    private func setupPage(_ app: AppModel) -> some View {
        ZStack { Backdrop(); SetupView(app: app, guide: nil) }.environment(\.staticRender, true)
    }

    @Test func longWordsInTheSmallestWindow() async throws {
        let (app, _) = await setupWindow(access: "denied", service: SetupFakeService(.notRegistered))
        try ScreenPictures.keep("setup-10-long-words", view: window(app).longWords().frame(width: Metrics.minWidth, height: Metrics.minHeight))
        #expect(app.setupShown)
    }

    @Test func theFloatingGuidePanel() async throws {
        let view = SetupGuidePanelView(guide: .access, close: {}).padding(Gap.l).background(Color(white: 0.2))
        let r = ImageRenderer(content: view.environment(\.staticRender, true))
        r.scale = 2
        let cg = try #require(r.cgImage, "no image")
        let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
        #expect(png.count > 3_000)
        try ScreenPictures.keep("setup-05-floating-guide", view: view.environment(\.staticRender, true), scale: 2)
    }

    @Test func aSilentHelperOffersReinstall() async throws {
        let (app, helper) = await setupWindow(access: "granted", service: SetupFakeService(.enabled))
        #expect(helper.state == .noAnswer)
        #expect(app.setupRows[1].button == .reinstallHelper && app.setupRows[1].text == HelperText.noAnswer)
        try await snapshot("setup-07-no-answer", window(app))
    }

    @Test func aCopyInTheWrongPlaceHasNoInstallButton() async throws {
        let (app, _) = await setupWindow(access: "granted", service: SetupFakeService(.notRegistered), path: "/Users/x/Downloads/Preen.app")
        #expect(app.setupRows[1].button == nil && app.setupRows[1].text == HelperText.wrongPlace)
        try await snapshot("setup-06-wrong-place", window(app))
    }
}
