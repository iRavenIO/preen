import Foundation
import Testing
@testable import PreenKit

// The first-run setup: the rows from the access state and the helper's state, install then approval,
// skipping, and closing. The registration and the connection are fakes: nothing here registers a helper.

private func setupHello(_ build: String = "00000042") -> Result<HelperReply, HelperFailure> {
    let json = #"{"id":"app-1","type":"hello","protocol":1,"build":"\#(build)","bundle":"/Applications/Preen.app","floor":"00000000","status":"ok","person":{"uid":501,"admin":true},"access":{"trash":"yes","tcc":"yes"}}"#
    return .success(HelperReply(events: [], reply: Data(json.utf8)))
}

@MainActor
private func setupHelper(_ s: FakeHelperService, _ c: FakeHelperClient, path: String = "/Applications/Preen.app") -> HelperModel {
    HelperModel(service: s, client: c, appBuild: "00000042", bundlePath: path, helloTimeout: .seconds(10))
}

@MainActor
private func setupApp(_ helper: HelperModel?, store: MemoryPreferenceStore = MemoryPreferenceStore(), available: Bool = true,
                      access: String? = nil, ticker: (any MemoryTicker)? = nil, capabilities: [String] = [],
                      engine: ScriptedEngine? = nil) async -> AppModel {
    let e = engine ?? ScriptedEngine()
    if let access {
        e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "t", fullDiskAccess: access, locations: [])))])
    }
    if !capabilities.isEmpty {
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t",
                                            modules: [HelloModule(id: "cleanup", title: "Cleanup")], capabilities: capabilities))
    }
    let app = AppModel(client: e, memoryTicker: ticker ?? SystemTicker(), preferences: Preferences(store: store))
    app.setupAvailable = available
    app.helper = helper
    await app.start()
    return app
}

private func statusCount(_ e: ScriptedEngine) -> Int { e.requests.filter { $0.type == "status" }.count }

struct SetupRulesTests {
    @Test func theAccessStepIsDoneOnlyWhenAccessIsThere() {
        let done = SetupRules.accessRow(.granted)
        #expect(done.mark == .done && done.button == nil && done.text == "Full Disk Access is on.")
        for a in [FullDiskAccess.denied, .unknown] {
            let row = SetupRules.accessRow(a)
            #expect(row.mark == .todo && row.button == .openSystemSettings && row.button?.title == "Open System Settings")
            #expect(row.text == FirstLaunchText.readLine(unreadable: []), "today's text, unchanged in meaning")
        }
    }

    @Test func theHelperStepFollowsTheHelpersStateAndOffersOnlyAButtonThatCanWork() {
        func row(_ s: HelperState) -> SetupStepRow { SetupRules.helperRow(s, skipped: false) }
        #expect(row(.notInstalled).mark == .todo && row(.notInstalled).button == .installHelper)
        #expect(row(.notInstalled).text.contains("macOS asks you to allow it once, with an administrator password"))
        #expect(row(.notInstalled).text.contains("everything it moves goes to your Trash"))
        #expect(row(.needsApproval).mark == .waiting && row(.needsApproval).button == .openLoginItems)
        #expect(row(.needsApproval).text == HelperText.needsApproval)
        #expect(row(.starting).mark == .waiting && row(.starting).button == nil)
        #expect(row(.updating).mark == .waiting && row(.updating).button == nil)
        #expect(row(.starting).spinning && row(.updating).spinning && row(.starting).text == SetupText.helperStarting)
        #expect(!row(.noAnswer).spinning && !row(.notInstalled).spinning && !row(.ready).spinning)
        #expect(row(.noAnswer).text == "The helper did not start. Press Reinstall Helper. If it still does not start, restart the Mac.")
        #expect(row(.ready).mark == .done && row(.ready).button == nil && !row(.ready).canSkip)
        #expect(row(.unsigned).text == HelperText.unsigned && row(.unsigned).button == nil)
        #expect(row(.wrongPlace).text == HelperText.wrongPlace && row(.wrongPlace).button == nil, "no Install button that cannot work")
        #expect(row(.notAdmin).text == HelperText.notAdmin && row(.notAdmin).button == nil)
        #expect(row(.olderThanBefore).button == nil && row(.noAnswer).button == .reinstallHelper)
        #expect(SetupButton.reinstallHelper.title == "Reinstall Helper" && !SetupButton.reinstallHelper.opensSystemSettings)
        for s in [HelperState.unsigned, .wrongPlace, .notAdmin, .olderThanBefore, .noAnswer] { #expect(row(s).mark == .todo) }
    }

    @Test func aSkippedStepSaysItCanWaitAndKeepsWhatItNeeds() {
        let open = SetupRules.helperRow(.notInstalled, skipped: true)
        #expect(open.skipped && !open.canSkip && open.text == SetupText.skippedHelper && open.button == .installHelper)
        let blocked = SetupRules.helperRow(.wrongPlace, skipped: true)
        #expect(blocked.skipped && blocked.text == HelperText.wrongPlace && blocked.button == nil, "a blocked step keeps its reason")
        // Done wins over a skip.
        #expect(SetupRules.helperRow(.ready, skipped: true).mark == .done)
        #expect(SetupText.skip == "Continue Without It" && SetupText.start == "Start Using Preen")
    }
}

@MainActor
struct SetupModelTests {
    @Test func theRowsFollowTheAccessAndHelperStates() async {
        let s = FakeHelperService(.notRegistered), c = FakeHelperClient()
        let app = await setupApp(setupHelper(s, c), access: "denied")
        #expect(app.setupRows.map(\.mark) == [.todo, .todo])
        let granted = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient()), access: "granted")
        #expect(granted.setupRows.map(\.mark) == [.done, .todo])
        let none = await setupApp(nil, access: "granted")
        #expect(none.setupRows.count == 1, "without a helper the setup has one step")
    }

    @Test func installThenApprovalTurnsTheHelperStepToDoneByItself() async {
        let s = FakeHelperService(.notRegistered), c = FakeHelperClient()
        s.script([.init(status: .requiresApproval, throwing: true)])
        c.answers([setupHello()])
        let helper = setupHelper(s, c)
        let app = await setupApp(helper, access: "granted")
        #expect(app.setupRows[1].button == .installHelper && s.calls.isEmpty, "nothing registers by itself")
        // The press on Install Helper is the model's install: the one path to register.
        await helper.installHelper()
        #expect(s.calls == ["register"])
        #expect(app.setupRows[1].mark == .waiting && app.setupRows[1].button == .openLoginItems)
        #expect(app.setupRows[1].text == HelperText.needsApproval)
        // The person switched Preen on and came back: the next read finds it.
        s.set(.enabled)
        await helper.refresh()
        #expect(app.setupRows[1].mark == .done && app.setupRows[1].button == nil)
        #expect(s.calls == ["register"], "only the press registered")
    }

    @Test func accessTurnsToDoneWhenTheAppComesBackWithIt() async {
        let e = ScriptedEngine()
        e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "t", fullDiskAccess: "denied", locations: [])))])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
        app.setupAvailable = true
        await app.start()
        #expect(app.setupRows[0].mark == .todo)
        e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "t", fullDiskAccess: "granted", locations: [])))])
        await app.recheckAccess()
        #expect(app.setupRows[0].mark == .done)
    }

    @Test func skipHidesTheSkipAndKeepsTheStepOpen() async {
        let app = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient()), access: "denied")
        #expect(app.setupRows[1].canSkip)
        app.skipSetupStep(.helper)
        #expect(app.setupRows[1].skipped && !app.setupRows[1].canSkip && app.setupRows[1].button == .installHelper)
        #expect(app.setupShown, "skipping does not close the setup")
    }

    @Test func aCopyInTheWrongPlaceShowsItsTextAndNoInstallButton() async {
        let helper = setupHelper(FakeHelperService(.notRegistered), FakeHelperClient(), path: "/Users/x/Downloads/Preen.app")
        let app = await setupApp(helper, access: "granted")
        #expect(app.setupRows[1].text == HelperText.wrongPlace && app.setupRows[1].button == nil)
        let unsigned = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient(team: nil)), access: "granted")
        #expect(unsigned.setupRows[1].text == HelperText.unsigned && unsigned.setupRows[1].button == nil)
    }

    @Test func startUsingPreenIsAlwaysThereAndClosesTheSetupForGood() async {
        let store = MemoryPreferenceStore()
        let app = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient()), store: store, access: "denied")
        #expect(app.setupShown, "shown on the first launch, with both steps still to do")
        app.closeSetup()
        #expect(!app.setupShown)
        #expect(store.bool(forKey: Preferences.setupDoneKey), "closing is stored with the other preferences")
        // A new launch on the same store does not show it again by itself.
        let again = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient()), store: store)
        #expect(!again.setupShown && again.accessScreen == .none)
        // Settings and the Help menu bring it back.
        again.showSetup()
        #expect(again.setupShown)
        again.closeSetup()
        #expect(!again.setupShown)
    }

    @Test func withoutTheSetupTheOldScreenAndTheOldRulesHold() async {
        let app = await setupApp(nil, available: false, access: "denied")
        #expect(!app.setupShown)
        if case .firstLaunch = app.accessScreen {} else { Issue.record("the first-launch screen is still the one when there is no setup") }
        app.showSetup()
        #expect(!app.setupShown)
    }
}

// MARK: The arrangement of the screen

struct SetupLayoutTests {
    private func layout(_ a: FullDiskAccess, _ h: HelperState?, skipped: Bool = false, pressed: Set<SetupButton> = []) -> SetupLayout {
        SetupRules.layout(SetupFacts(access: a, helper: h), skipped: skipped ? [.helper] : [], pressed: pressed)
    }

    @Test func theFirstStepThatIsNotDoneHasTheOnePrimaryButton() {
        let l = layout(.denied, .notInstalled)
        #expect(l.current == 0 && l.progress == "Step 1 of 2" && !l.allPassed)
        #expect(l.rows.map(\.primary) == [true, false], "the other step's button is quiet until it is its turn")
        #expect(l.rows.map(\.phase) == [.current, .later])
        #expect(l.rows[1].button == .installHelper, "the later step keeps its button, quiet")
        let two = layout(.granted, .notInstalled)
        #expect(two.current == 1 && two.progress == "Step 1 of 1", "a step done at the start is not counted")
        #expect(two.rows.map(\.primary) == [false, true] && two.rows.map(\.phase) == [.collapsed, .current])
    }

    @Test func aDoneStepCollapsesToOneLineWithItsMark() {
        let l = layout(.granted, .notInstalled)
        #expect(l.rows[0].phase == .collapsed && l.rows[0].mark == .done && l.rows[0].text == "Full Disk Access is on." && l.rows[0].button == nil)
        let helperFirst = layout(.denied, .ready)
        #expect(helperFirst.rows[1].phase == .collapsed && helperFirst.rows[0].phase == .current)
    }

    @Test func whenEveryStepIsDoneOrSkippedTheScanIsTheOnePrimaryButton() {
        let done = layout(.granted, .ready)
        #expect(done.allPassed && done.allDone && done.progress == "All set" && done.rows.allSatisfy { $0.phase == .collapsed && !$0.primary })
        let skipped = layout(.granted, .notInstalled, skipped: true)
        #expect(skipped.allPassed && !skipped.allDone, "a skipped step counts as passed, but the watch goes on")
        #expect(skipped.rows[1].phase == .collapsed && skipped.rows[1].skipped)
        let noHelper = layout(.granted, nil)
        #expect(noHelper.allPassed && noHelper.rows.count == 1)
    }

    @Test func aPressedStepShowsItsShortGuideInPlaceOfItsText() {
        let access = layout(.denied, .notInstalled, pressed: [.openSystemSettings])
        #expect(access.rows[0].guide == ["Find Preen in the list.", "Switch it on.", "If macOS asks, choose Quit & Reopen."])
        #expect(SetupText.numbered(access.rows[0].guide ?? []) == ["1. Find Preen in the list.", "2. Switch it on.", "3. If macOS asks, choose Quit & Reopen."])
        #expect(access.rows[0].again == .openSystemSettings && access.rows[0].button == nil && !access.rows[0].primary)
        let helper = layout(.granted, .needsApproval, pressed: [.installHelper])
        #expect(SetupText.numbered(helper.rows[1].guide ?? []) == ["1. Find Preen under Allow in the Background.", "2. Switch it on. macOS asks for an administrator password."])
        #expect(helper.rows[1].again == .openLoginItems && helper.rows[1].button == nil)
        // Not pressed: the text and the primary button. Pressed, but the helper is not waiting for the person: no guide.
        let plain = layout(.granted, .needsApproval)
        #expect(plain.rows[1].guide == nil && plain.rows[1].button == .openLoginItems && plain.rows[1].primary)
        let failed = layout(.granted, .notInstalled, pressed: [.installHelper])
        #expect(failed.rows[1].guide == nil && failed.rows[1].button == .installHelper)
        // A guide is only for the current step.
        #expect(layout(.denied, .needsApproval, pressed: [.installHelper]).rows[1].guide == nil)
        #expect(SetupText.openAgain == "Open It Again")
    }

    @Test func theTextsOfTheEndOfTheSetup() {
        #expect(SetupText.startFirstScan == "Start Your First Scan" && SetupText.notNow == "Not Now" && SetupText.start == "Start Using Preen")
        #expect(SetupText.numbered(SetupGuide.access.lines) == ["1. Find Preen in the list.", "2. Switch it on.", "3. If macOS asks, choose Quit & Reopen."])
        #expect(SetupGuide.helper.title == "Administrator helper")
        #expect(SetupText.welcomeDone == "Preen can see and clean everything it needs to. Start with a full scan of your Mac." && SetupText.welcomeDone != SetupText.welcome)
        #expect(SetupButton.openSystemSettings.opensSystemSettings && SetupButton.openLoginItems.opensSystemSettings && !SetupButton.installHelper.opensSystemSettings)
    }
}

@MainActor
struct SetupWatchTests {
    @Test func theWatchAsksForTheAccessAndTheHelperEveryTwoSecondsAndStopsWhenBothAreDone() async {
        let e = ScriptedEngine(); let clock = MemoryClock()
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([setupHello()])
        let helper = setupHelper(s, c)
        let app = await setupApp(helper, access: "denied", ticker: clock, engine: e)
        let before = statusCount(e)
        app.startSetupWatch()
        #expect(app.isWatchingSetup)
        await waitUntil("the first look and the wait") { statusCount(e) == before + 1 && clock.sleepers == 1 }
        clock.advance(2)
        await waitUntil("the second look") { statusCount(e) == before + 2 && clock.sleepers == 1 }
        // The person switched Full Disk Access on: the next look finds both done and the watch ends by itself.
        e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "t", fullDiskAccess: "granted", locations: [])))])
        clock.advance(2)
        await waitUntil("the watch ends") { !app.isWatchingSetup }
        #expect(app.setupRows.map(\.mark) == [.done, .done])
        let after = statusCount(e)
        clock.advance(10)
        try? await Task.sleep(for: .milliseconds(30))
        #expect(statusCount(e) == after, "nothing asks again once both are done")
    }

    @Test func theWatchStopsWhenTheSetupCloses() async {
        let e = ScriptedEngine(); let clock = MemoryClock()
        let app = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient()), access: "denied", ticker: clock, engine: e)
        app.startSetupWatch()
        await waitUntil("the wait") { clock.sleepers == 1 }
        app.closeSetup()
        #expect(!app.isWatchingSetup)
        await waitUntil("the sleeper is cancelled") { clock.sleepers == 0 }
        let n = statusCount(e)
        clock.advance(10)
        try? await Task.sleep(for: .milliseconds(30))
        #expect(statusCount(e) == n)
    }

    @Test func nothingWatchesWhenTheSetupIsNotShown() async {
        let e = ScriptedEngine(); let clock = MemoryClock()
        let store = MemoryPreferenceStore([Preferences.setupDoneKey: true])
        let app = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient()), store: store, ticker: clock, engine: e)
        app.startSetupWatch()
        #expect(!app.isWatchingSetup && clock.sleepers == 0)
        let off = await setupApp(nil, available: false, ticker: clock, engine: e)
        off.startSetupWatch()
        #expect(!off.isWatchingSetup)
    }

    @Test func theWatchAlsoStopsAtTheWatchersOwnStopCall() async {
        let clock = MemoryClock()
        let app = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient()), access: "denied", ticker: clock)
        app.startSetupWatch()
        await waitUntil("the wait") { clock.sleepers == 1 }
        app.stopSetupWatch()
        #expect(!app.isWatchingSetup)
    }
}

@MainActor
struct SetupEndTests {
    @Test func startYourFirstScanClosesTheSetupAndStartsTheOverviewScan() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let store = MemoryPreferenceStore()
        let app = await setupApp(setupHelper(FakeHelperService(.enabled), FakeHelperClient()), store: store, access: "granted", capabilities: ["overview"], engine: e)
        #expect(app.setupShown && app.overview != nil)
        let t = Task { await app.startFirstScan() }
        await waitUntil("the Overview scan is asked") { e.requests.contains(.overviewScan(skip: [])) }
        #expect(!app.setupShown && store.bool(forKey: Preferences.setupDoneKey))
        #expect(app.selectedModuleID == AppModel.overviewID)
        e.finishHeld()
        await finish(t)
    }

    @Test func notNowOnlyClosesAndAWindowWithoutTheOverviewOnlyCloses() async {
        let e = ScriptedEngine()
        let app = await setupApp(nil, access: "granted", capabilities: ["overview"], engine: e)
        app.closeSetup()
        #expect(!app.setupShown && !e.requests.contains(.overviewScan(skip: [])), "Not now starts nothing")
        let e2 = ScriptedEngine()
        let plain = await setupApp(nil, access: "granted", engine: e2)
        #expect(plain.overview == nil)
        await plain.startFirstScan()
        #expect(!plain.setupShown && !e2.requests.contains { $0.type == "scan" })
    }

    @Test func theFloatingGuideFollowsTheButtonsThatOpenSystemSettings() async {
        let e = ScriptedEngine()
        let app = await setupApp(setupHelper(FakeHelperService(.notRegistered), FakeHelperClient()), access: "denied", engine: e)
        #expect(app.setupFloatingGuide == nil)
        app.setupButtonPressed(.installHelper)
        #expect(app.setupFloatingGuide == nil, "Install opens no System Settings page")
        app.setupButtonPressed(.openSystemSettings)
        #expect(app.setupFloatingGuide == .access)
        app.dismissFloatingGuide()
        #expect(app.setupFloatingGuide == nil)
        app.setupButtonPressed(.openSystemSettings)
        #expect(app.setupFloatingGuide == .access)
        // It goes by itself when the step is done, and when the setup closes.
        e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "t", fullDiskAccess: "granted", locations: [])))])
        await app.recheckAccess()
        #expect(app.setupFloatingGuide == nil)
        app.setupButtonPressed(.openLoginItems)
        #expect(app.setupFloatingGuide == .helper)
        app.closeSetup()
        #expect(app.setupFloatingGuide == nil)
    }
}
