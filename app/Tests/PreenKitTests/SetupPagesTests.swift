import Foundation
import Testing
@testable import PreenKit

// The later pages of the setup: each state to its row, what is remembered, the upgrade from an older setup, the data
// look, the notification question, the account offer and the screen the window opens on. Every part is a fake: no
// Keychain, no network, no notification centre and no real home.

@MainActor
private final class FakeNotifications: SetupNotifications {
    var state = NotificationPermission.notAsked
    var asks = 0
    func permission() async -> NotificationPermission { state }
    func askPermission() async { asks += 1; state = .denied }
}

@MainActor
private func pagesApp(access: String? = "granted", store: MemoryPreferenceStore = MemoryPreferenceStore(),
                      capabilities: [String] = [], engine: ScriptedEngine? = nil) async -> AppModel {
    let e = engine ?? ScriptedEngine()
    if let access {
        e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "t", fullDiskAccess: access, locations: [])))])
    }
    if !capabilities.isEmpty {
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: capabilities))
    }
    let app = AppModel(client: e, preferences: Preferences(store: store))
    app.setupAvailable = true
    await app.start()
    return app
}

struct SetupPageRowTests {
    @Test func eachMonitorStateHasItsRow() {
        for state in MonitorState.allCases {
            let row = SetupRules.monitorRow(state)
            switch state {
            case .notBundled, .notInApplications: #expect(row == nil)
            case .on, .missed: #expect(row?.mark == .done && row?.button == nil)
            case .off, .stopped: #expect(row?.button == .turnOnMonitor && row?.button?.title == "Turn On")
            case .waitingForApproval: #expect(row?.mark == .waiting && row?.button == .openExtensions)
            case .needsAccess: #expect(row?.mark == .waiting && row?.button == .openMonitorAccess)
            case .starting: #expect(row?.spinning == true && row?.button == nil)
            case .needsHelper: #expect(row?.byItself == true && row?.skipped == true && row?.text == "Needs the helper.")
            case .afterRestart: #expect(row?.passed == true && row?.text.contains("restart") == true)
            }
        }
        #expect(SetupGuide.monitorAccess.lines.first == "Find Preen Monitor in the list.")
    }

    @Test func eachFilterStateHasItsRow() {
        for state in FilterState.allCases {
            let row = SetupRules.filterRow(state)
            switch state {
            case .notBundled, .notInApplications: #expect(row == nil)
            case .on, .takingRules: #expect(row?.mark == .done)
            case .off, .notAllowed, .older: #expect(row?.button == .turnOnFilter)
            case .turnedOff: #expect(row?.button == .turnOnFilterInSettings && row?.button?.opensSystemSettings == true)
            case .waitingForApproval: #expect(row?.button == .openFilterSettings && row?.mark == .waiting)
            case .turningOn: #expect(row?.spinning == true)
            case .needsHelper: #expect(row?.byItself == true)
            case .afterRestart: #expect(row?.passed == true)
            case .notAdmin, .helperTooOld, .unknown, .notConnected, .fault, .noRules, .newer:
                #expect(row?.button == nil && row?.canSkip == true && row?.text == FilterText.line(state))
            }
        }
    }

    @Test func notificationsAccountAndData() {
        #expect(SetupRules.notificationRow(nil).button == nil)
        #expect(SetupRules.notificationRow(.notAsked).button == .allowNotifications)
        #expect(SetupRules.notificationRow(.allowed).mark == .done)
        let no = SetupRules.notificationRow(.denied)
        #expect(no.skipped && no.text.contains("System Settings"))
        #expect(SetupRules.accountRow(.signedOut).form && SetupRules.accountRow(.signedIn).mark == .done)
        let away = SetupRules.accountRow(.unreachable("Away."))
        #expect(away.text == "Away." && !away.form && away.canSkip)
        #expect(SetupRules.dataRow(.running(["Rules"])).text == "Preen is loading Rules.")
        #expect(SetupRules.dataRow(.ended("Up to date.")).mark == .done)
        let failed = SetupRules.dataRow(.failed("The update could not be installed"))
        #expect(failed.canSkip && failed.text == "The update could not be installed. Preen tries again by itself.")
        #expect(SetupRules.layout(SetupFacts(access: .granted, account: .signedOut, data: .starting)).rows.count == 2,
                "no data page without a sign-in")
    }

    @Test func withoutTheHelperTheTwoProtectionPagesAreLeftOut() {
        let l = SetupRules.layout(SetupFacts(access: .granted, helper: .notInstalled, monitor: .needsHelper, filter: .needsHelper,
                                             notifications: true, permission: .notAsked), skipped: [.helper])
        #expect(l.rows[l.current ?? 0].step == .notifications)
        #expect(l.rows.filter { $0.byItself }.map(\.text) == ["Needs the helper.", "Needs the helper."])
        #expect(l.progress == "Step 2 of 2")
        #expect(l.leftOut == ["Administrator helper", "Real-time protection", "Network filter"])
    }
}

@MainActor
struct SetupPageModelTests {
    @Test func aSkipIsKeptOverANewModelAndShowSetupAgainClearsIt() async {
        let store = MemoryPreferenceStore()
        let app = await pagesApp(access: "denied", store: store)
        app.skipSetupStep(.access)
        let again = await pagesApp(access: "denied", store: store)
        #expect(again.setupRows[0].skipped)
        again.showSetup()
        #expect(!again.setupRows[0].skipped && store.string(forKey: Preferences.setupSkippedKey) == "[]")
    }

    private func older() -> MemoryPreferenceStore { MemoryPreferenceStore([Preferences.setupDoneKey: true]) }

    @Test func anOlderSetupWithAllFineIsNotShown() async {
        let store = older()
        let app = await pagesApp(store: store)
        await app.checkSetupUpgrade()
        #expect(!app.setupShown && store.string(forKey: Preferences.setupVersionKey) == "2")
    }

    @Test func anOlderSetupWithAPageOpenIsShownOnce() async {
        let store = older()
        let app = await pagesApp(store: store)
        app.notifications = FakeNotifications()
        await app.checkSetupUpgrade()
        #expect(app.setupShown)
        app.closeSetup()
        #expect(!app.setupShown && store.string(forKey: Preferences.setupVersionKey) == "2")
        let again = await pagesApp(store: store)
        again.notifications = FakeNotifications()
        await again.checkSetupUpgrade()
        #expect(!again.setupShown)
    }

    @Test func nothingIsDecidedWhileTheAccessIsUnknown() async {
        let store = older()
        let app = await pagesApp(access: nil, store: store)
        app.notifications = FakeNotifications()
        await app.checkSetupUpgrade()
        #expect(!app.setupShown && store.string(forKey: Preferences.setupVersionKey) == nil)
    }

    @Test func theQuestionIsAskedOnceAndOnlyByAPress() async {
        let app = await pagesApp()
        let n = FakeNotifications()
        app.notifications = n
        app.startSetupWatch()
        await waitUntil("the permission is read") { app.setupPermission == .notAsked }
        #expect(n.asks == 0)
        await app.askSetupNotifications()
        await app.askSetupNotifications()
        #expect(n.asks == 1 && app.setupPermission == .denied)
        app.stopSetupWatch()
    }

    @Test func theWindowOpensOnTheOverviewAtTheStartAndAfterItWasClosed() async {
        let store = MemoryPreferenceStore()
        store.set("startup", forKey: "lastScreen")
        let e = ScriptedEngine()
        let app = await pagesApp(store: store, capabilities: ["overview", "startup"], engine: e)
        #expect(app.selectedModuleID == AppModel.overviewID)
        app.chooseScreen(AppModel.startupID)
        app.windowClosed()
        #expect(app.selectedModuleID == AppModel.overviewID)
        // An alert or a row of the menu bar chooses after the close, so its screen stays.
        app.chooseScreen(AppModel.startupID)
        #expect(app.selectedModuleID == AppModel.startupID)
    }

    @Test func aScreenThatScansStaysWhenTheWindowIsClosed() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let app = await pagesApp(capabilities: ["overview"], engine: e)
        app.chooseScreen("cleanup")
        let scan = Task { _ = await app.modules.first?.scan() }
        await waitUntil("the scan runs") { app.screenIsScanning("cleanup") }
        app.windowClosed()
        #expect(app.selectedModuleID == "cleanup")
        e.finishHeld()
        await finish(scan)
    }
}

private struct PagesConnector: ServerConnector {
    let service: FakeAccountService
    let world: DataWorld
    func facts(_ address: URL) async throws -> ServerFacts { ServerFacts(client: "c", space: "s") }
    @MainActor func account(_ address: URL, facts: ServerFacts) -> (service: AccountService, source: DataSource?)? {
        (service, world)
    }
    func release(_ address: URL, client: String) async -> Bool { true }
}

@MainActor
struct SetupAccountAndDataTests {
    private func server(signedIn: Bool, world: DataWorld, store: MemoryPreferenceStore) async -> ServerModel {
        let service = FakeAccountService()
        if signedIn { service.set { $0.current = AccountUser(id: "u", email: "a@example.com") } }
        let server = ServerModel(connector: PagesConnector(service: service, world: world), store: store, engine: world,
                                 environment: [:])
        await server.look()
        return server
    }

    @Test func theSetupIsTheOfferOfAnAccount() async {
        let store = MemoryPreferenceStore()
        let server = await server(signedIn: false, world: DataWorld(), store: store)
        #expect(server.offers)
        let app = await pagesApp(store: MemoryPreferenceStore())
        app.server = server
        #expect(app.setupShown && !server.offers, "none on top of the setup")
        #expect(app.setupRows.last?.form == true)
        app.closeSetup()
        #expect(!server.offers && !server.offerPending, "and none right after it")
        server.stop()
    }

    @Test func theDataPageMakesOneLookAndAFailureLetsThePersonGoOn() async {
        let world = DataWorld()
        world.set { $0.indexFails = URLError(.notConnectedToInternet) }
        let server = await server(signedIn: true, world: world, store: MemoryPreferenceStore())
        let app = await pagesApp()
        app.server = server
        await app.setupDataAppeared()
        await app.setupDataAppeared()
        await waitUntil("the look has ended") { server.updates?.running == false && server.updates?.lookResult != nil }
        #expect(world.calls.filter { $0 == "index" }.count == 1)
        let row = app.setupRows.last
        #expect(row?.step == .data && row?.canSkip == true && row?.text.hasSuffix("Preen tries again by itself.") == true)
        app.skipSetupStep(.data)
        #expect(app.setupLayout.allPassed)
        server.stop()
    }
}
