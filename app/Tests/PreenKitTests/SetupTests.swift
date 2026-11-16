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
                      access: String? = nil) async -> AppModel {
    let e = ScriptedEngine()
    if let access {
        e.script("status", [.event(.status(StatusEvent(requestID: "x", version: "t", fullDiskAccess: access, locations: [])))])
    }
    let app = AppModel(client: e, preferences: Preferences(store: store))
    app.setupAvailable = available
    app.helper = helper
    await app.start()
    return app
}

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
        #expect(row(.ready).mark == .done && row(.ready).button == nil && !row(.ready).canSkip)
        #expect(row(.unsigned).text == HelperText.unsigned && row(.unsigned).button == nil)
        #expect(row(.wrongPlace).text == HelperText.wrongPlace && row(.wrongPlace).button == nil, "no Install button that cannot work")
        #expect(row(.notAdmin).text == HelperText.notAdmin && row(.notAdmin).button == nil)
        #expect(row(.olderThanBefore).button == nil && row(.noAnswer).button == nil)
        for s in [HelperState.unsigned, .wrongPlace, .notAdmin, .olderThanBefore, .noAnswer] { #expect(row(s).mark == .todo) }
    }

    @Test func aSkippedStepSaysItCanWaitAndKeepsWhatItNeeds() {
        let open = SetupRules.helperRow(.notInstalled, skipped: true)
        #expect(open.skipped && !open.canSkip && open.text == SetupText.skippedHelper && open.button == .installHelper)
        let blocked = SetupRules.helperRow(.wrongPlace, skipped: true)
        #expect(blocked.skipped && blocked.text == HelperText.wrongPlace && blocked.button == nil, "a blocked step keeps its reason")
        // Done wins over a skip.
        #expect(SetupRules.helperRow(.ready, skipped: true).mark == .done)
        #expect(SetupText.skip == "Skip for now" && SetupText.start == "Start Using Preen")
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
        app.skipHelperStep()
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
