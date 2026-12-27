import Foundation
import Testing
@testable import PreenKit

// The Extensions page, with a scripted engine and made extensions.

private func decode(_ object: [String: Any]) -> EngineEvent {
    try! EngineEvent.decode(line: try! JSONSerialization.data(withJSONObject: object))
}

private func row(_ id: String, kind: String = "quick-look", name: String? = nil, state: String = "on", app: String = "/Applications/One.app",
                 browser: String = "", profile: String = "", canSwitch: Bool = true, flag: String = "") -> [String: Any] {
    ["id": id, "kind": kind, "name": name ?? "Name \(id)", "version": "1.0", "developer": "Maker", "app": app,
     "browser": browser, "profile": profile, "state": state, "can_switch": canSwitch, "flag": flag]
}

private func listEvent(_ rows: [[String: Any]], note: String = "") -> EngineEvent {
    decode(["type": "extensions_list", "request_id": "x", "extensions": rows, "note": note])
}

private func setDone(_ item: String, _ state: String) -> EngineEvent {
    decode(["type": "extension_set_done", "request_id": "x", "item": item, "state": state])
}

private func errorEvent(_ code: String) -> EngineEvent {
    .error(ErrorEvent(requestID: "x", code: code, message: "INNER TEXT of the engine"))
}

private var two: [[String: Any]] { [row("e1"), row("e2", kind: "finder", state: "off")] }

@MainActor
private func rig(_ rows: [[String: Any]] = two, note: String = "", list: Duration = .seconds(5),
                 set: Duration = .seconds(5)) async -> (ScriptedEngine, ExtensionsModel) {
    let e = ScriptedEngine()
    e.script("extensions_list", [.event(listEvent(rows, note: note))])
    let m = ExtensionsModel(client: e, listLimit: list, setLimit: set)
    await m.readList()
    return (e, m)
}

@MainActor
private func state(_ m: ExtensionsModel, _ id: String) -> ExtensionState? { m.rows.first { $0.id == id }?.state }

@Suite @MainActor
struct ExtensionsModelTests {
    @Test func aListIsDecodedWithUnknownFieldsKindsAndStates() async throws {
        var odd = row("e9", kind: "widget", name: "A\u{202E}B", state: "sleeping")
        odd["colour"] = "red"
        let (_, m) = await rig([odd])
        let r = try #require(m.rows.first)
        #expect(r.state == .unknown && !m.canToggle(r))
        #expect(ExtensionsText.kind(r) == "Extension")
        #expect(!r.name.unicodeScalars.contains("\u{202E}"))
    }

    /// 200 characters of 3 bytes each are 600 bytes: the text is cut between two characters and the list stays.
    @Test func aLongTextIsCutOnACharacter() async throws {
        let long = String(repeating: "\u{6F22}", count: 200)
        var one = row("e1", name: long, app: "/Applications/" + String(repeating: "\u{6F22}", count: 400) + ".app")
        one["developer"] = long; one["profile"] = long
        let (_, m) = await rig([one, row("e2")], note: String(repeating: "\u{6F22}", count: 900))
        let r = try #require(m.rows.first)
        #expect(m.rows.count == 2 && m.dropped == 0)
        #expect(r.name == String(repeating: "\u{6F22}", count: 166) && r.developer == r.name && r.profile == r.name)
        // A cut path would name another place.
        #expect(r.app.isEmpty)
        #expect(m.note == String(repeating: "\u{6F22}", count: 666))
    }

    @Test func aRowThatCannotBeReadIsDroppedAndCounted() async {
        var noID = row("x"); noID["id"] = nil
        var wrong = row("y"); wrong["can_switch"] = "yes"
        let (_, m) = await rig([row("e1"), noID, wrong, row("a"), row("a"), row("")])
        #expect(m.rows.map(\.id) == ["e1"] && m.dropped == 5 && m.problem == nil)
        #expect(ExtensionsText.notShown(1) == "1 extension could not be shown.")
        #expect(ExtensionsText.notShown(5) == "5 extensions could not be shown.")
    }

    /// Nobody chose about it: a button says what is wanted, and the row shows what the engine answered.
    @Test func aDefaultRowTakesTheAnswer() async {
        for (answer, line) in [("on", nil), ("off", ExtensionsText.notMade), ("default", ExtensionsText.notMade),
                               ("unknown", nil), ("later-word", nil)] as [(String, String?)] {
            let (e, m) = await rig([row("e1", state: "default")])
            #expect(m.canToggle(m.rows[0]))
            e.script("extension_set", [.event(setDone("e1", answer))])
            await m.set("e1", on: true)
            #expect(state(m, "e1") == ExtensionState(rawValue: answer) ?? .unknown)
            #expect(m.lines["e1"] == line, "\(answer)")
        }
    }

    /// The list read while a change ran may be older than the change, also when the change ends with an error.
    @Test func aFailedChangeAfterANewListReadsOnceMore() async throws {
        let (e, m) = await rig()
        e.script("extension_set", [.hold])
        let task = Task { await m.set("e1", on: false) }
        try await waitUntil("changing") { e.requests.contains { $0.type == "extension_set" } }
        e.scriptEach("extensions_list", [[.event(listEvent([row("e1", name: "Older")]))],
                                         [.event(listEvent([row("e1", name: "Truth", state: "off")]))]])
        await m.readList()
        e.releaseHeld(at: 0, events: [errorEvent("extensions-failed")])
        await task.value
        #expect(m.rows.map(\.name) == ["Truth"] && state(m, "e1") == .off)
    }

    /// The person clicks off and macOS keeps it on: the switch stays on and a line says so.
    @Test func theSwitchShowsTheAnswerNotTheClick() async {
        let (e, m) = await rig()
        e.script("extension_set", [.event(setDone("e1", "on"))])
        await m.set("e1", on: false)
        #expect(e.requests.contains(.extensionSet(item: "e1", on: false)))
        #expect(state(m, "e1") == .on)
        #expect(m.lines["e1"] == ExtensionsText.notMade)
        e.script("extension_set", [.event(setDone("e1", "off"))])
        await m.set("e1", on: false)
        #expect(state(m, "e1") == .off && m.lines["e1"] == nil && m.changing == nil)
    }

    @Test func anUnknownAnswerHasNoPosition() async {
        let (e, m) = await rig()
        e.script("extension_set", [.event(setDone("e1", "unknown"))])
        await m.set("e1", on: false)
        #expect(state(m, "e1") == .unknown && !m.canToggle(m.rows[0]))
        await m.set("e1", on: true)
        #expect(e.requests.filter { $0.type == "extension_set" }.count == 1)
    }

    @Test func aBusyOrRefusedAnswerChangesNothingAndShowsNoInnerText() async {
        for (code, words) in [("busy", ExtensionsText.busy), ("extensions-failed", ExtensionsText.failed)] {
            let (e, m) = await rig()
            e.script("extension_set", [.event(errorEvent(code))])
            await m.set("e1", on: false)
            #expect(state(m, "e1") == .on && m.lines["e1"] == words)
            #expect(!(m.lines["e1"] ?? "").contains("INNER"))
        }
    }

    @Test func anOldIdReadsTheListAgain() async {
        let (e, m) = await rig()
        e.script("extension_set", [.event(errorEvent("unknown-extension"))])
        await m.set("e1", on: false)
        #expect(m.problem == ExtensionsText.notCurrent)
        #expect(e.requests.filter { $0.type == "extensions_list" }.count == 2)
    }

    @Test func allSwitchesWaitWhileOneChanges() async throws {
        let (e, m) = await rig()
        e.script("extension_set", [.hold])
        let task = Task { await m.set("e1", on: false) }
        try await waitUntil("changing") { m.isChanging && e.requests.contains { $0.type == "extension_set" } }
        #expect(state(m, "e1") == .on)
        #expect(m.rows.allSatisfy { !m.canToggle($0) })
        await m.set("e2", on: true)
        #expect(e.requests.filter { $0.type == "extension_set" }.count == 1)
        e.push(setDone("e1", "off")); e.finishHeld()
        await task.value
        #expect(state(m, "e1") == .off && m.canToggle(m.rows[1]))
    }

    /// An answer of an older read, or of a change of an older list, leaves the newer list alone.
    @Test func anOldAnswerDoesNotChangeANewList() async throws {
        let e = ScriptedEngine()
        e.scriptEach("extensions_list", [[.hold], [.event(listEvent([row("new")]))]])
        let m = ExtensionsModel(client: e)
        let first = Task { await m.readList() }
        try await waitUntil("first read") { e.requests.count == 1 }
        await m.readList()
        e.releaseHeld(at: 0, events: [listEvent([row("old")])])
        await first.value
        #expect(m.rows.map(\.id) == ["new"])
    }

    @Test func anOldChangeAnswerDoesNotChangeANewList() async throws {
        let (e, m) = await rig()
        e.script("extension_set", [.hold])
        let task = Task { await m.set("e1", on: false) }
        try await waitUntil("changing") { e.requests.contains { $0.type == "extension_set" } }
        e.scriptEach("extensions_list", [[.event(listEvent([row("e1", name: "Newer")]))],
                                         [.event(listEvent([row("e1", name: "Newest")]))]])
        await m.readList()
        e.releaseHeld(at: 0, events: [setDone("e1", "off")])
        await task.value
        #expect(state(m, "e1") == .on)
        // The list is read once more, for the truth.
        #expect(m.rows.map(\.name) == ["Newest"])
    }

    @Test func aChangeThatTakesTooLongIsNotKnown() async throws {
        let (e, m) = await rig(set: .milliseconds(50))
        e.script("extension_set", [.hold])
        await m.set("e1", on: false)
        #expect(state(m, "e1") == .unknown && m.lines["e1"] == ExtensionsText.lost && m.changing == nil)
        #expect(e.requests.contains { $0.type == "cancel" })
    }

    @Test func aListThatTakesTooLongIsNotShown() async {
        let e = ScriptedEngine()
        e.script("extensions_list", [.hold])
        let m = ExtensionsModel(client: e, listLimit: .milliseconds(50))
        await m.readList()
        #expect(m.problem == ExtensionsText.unreadable && !m.reading)
    }

    @Test func theEngineEndingInTheMiddleLeavesTheStateNotKnown() async throws {
        let (e, m) = await rig()
        e.script("extension_set", [.hold])
        let task = Task { await m.set("e1", on: false) }
        try await waitUntil("changing") { e.requests.contains { $0.type == "extension_set" } }
        m.engineDidExit()
        e.exitEngine(EngineExit(status: 1, bySignal: false, requested: false))
        await task.value
        #expect(state(m, "e1") == .unknown && m.changing == nil && m.engineGone == EngineText.stopped)
    }

    @Test func rowsAreGroupedByAppAndByBrowserAndProfileAndSearched() async {
        let (_, m) = await rig([
            row("a", name: "Preview", app: "/Applications/Zed.app"),
            row("b", name: "Share", app: "/Applications/Alpha.app"),
            row("c", kind: "browser", name: "Blocker", state: "unknown", app: "", browser: "Chrome", profile: "Work", canSwitch: false),
            row("d", kind: "browser", name: "Other", state: "unknown", app: "", browser: "Chrome", profile: "Home", canSwitch: false),
        ])
        #expect(m.appGroups().map(\.title) == ["Alpha", "Zed"])
        #expect(m.browserGroups().map(\.title) == ["Chrome, Work", "Chrome, Home"])
        #expect(m.appGroups(query: "preview").map(\.title) == ["Zed"])
        #expect(m.browserGroups(query: "block").flatMap(\.rows).map(\.id) == ["c"])
    }
}

private func hello(_ capabilities: [String]) -> HelloEvent {
    HelloEvent(requestID: "h", protocolVersion: 1, version: "t", modules: [
        HelloModule(id: "cleanup", title: "Cleanup", summary: "s"),
        HelloModule(id: "extensions", title: "Extensions", summary: "s")], capabilities: capabilities)
}

private func plugIn(_ id: String, path: String, by: String = "", needsHelper: Bool = false) -> ItemBody {
    var i = ItemBody(id: id, path: path, rule: "extensions.plug-ins", module: "extensions", group: "plug-ins",
                     title: "Plug-ins", risk: "never-auto", remove: "trash", preselected: true, sizeOnDisk: 2000,
                     blocked: needsHelper ? "needs-admin" : "", label: "Widget \(id)", by: by, needsHelper: needsHelper)
    i.kind = "quick-look"; i.version = "2"; i.developer = "Maker"
    return i
}

private func scanSteps(_ items: [ItemBody]) -> [Step] {
    items.map { .event(.item(ItemEvent(requestID: "x", item: $0))) } + [
        .event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", notes: [],
            groups: [GroupBody(id: "plug-ins", title: "Plug-ins", rules: ["extensions.plug-ins"], items: items.count, size: 0)],
            free: FreeBody())))]
}

@Suite @MainActor
struct ExtensionsPageTests {
    private static let mine = "/Users/x/Library/QuickLook/a.qlgenerator"

    private func page(_ capabilities: [String] = [extensionsCapability], items: [ItemBody]? = nil) async throws
        -> (ScriptedEngine, AppModel, ModuleModel) {
        let e = ScriptedEngine()
        e.helloResult = .success(hello(capabilities))
        e.script("scan", scanSteps(items ?? [plugIn("p1", path: Self.mine)]))
        e.script("extensions_list", [.event(listEvent(two))])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: FakeOwnerCheck(.approved))
        await app.start()
        app.chooseScreen("extensions")
        let m = try #require(app.modules.first { $0.isExtensions })
        await m.scan()
        return (e, app, m)
    }

    @Test func thePageIsInTheSidebarAfterLargeFilesAndInNoOverviewFigure() async throws {
        let (_, app, _) = try await page([extensionsCapability, overviewCapability])
        let space = try #require(ModuleNames.layout(available: app.sidebarOrder).first { $0.title == "Space" })
        #expect(space.ids.contains("extensions"))
        let overview = try #require(app.overview)
        #expect(!overview.startSteps.contains { $0.id == "extensions" })
        #expect(overview.startSteps.contains { $0.id == "cleanup" })
    }

    @Test func withoutTheCapabilityOnlyThePlugInsStay() async throws {
        let (e, app, m) = try await page([])
        #expect(app.extensionsList == nil && m.extensionsList == nil && m.items.count == 1)
        #expect(!e.requests.contains { $0.type == "extensions_list" })
        let (_, with, _) = try await page()
        #expect(with.extensionsList != nil)
    }

    @Test func nothingIsTickedAndRemovalIsAlwaysTheTrash() async throws {
        let (e, _, m) = try await page()
        #expect(m.selected.isEmpty && !m.choosesPermanent)
        m.toggle(m.items[0])
        _ = m.setRemoval(.deletePermanently)
        await m.clean()
        let prompt = try #require(m.cleanPrompt)
        #expect(prompt.mode == .plugIns && prompt.ask.count == 1 && prompt.on.isEmpty)
        #expect(prompt.lines.contains(ExtensionsText.nextStep) && !prompt.lines.contains(PrivacyText.nextStep))
        #expect(!e.requests.contains { $0.type == "plan" })
    }

    @Test func thePlanConfirmationStatesTheNotesAndARefusesDelete() async throws {
        for action in ["trash", "delete"] {
            let (e, _, m) = try await page()
            e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                accepted: [AcceptedBody(item: "p1", action: action, notes: ["Sound may stop until you log out and in again."])])))])
            m.dryRun = false
            m.toggle(m.items[0])
            await m.clean()
            m.setAsk("p1", on: true)
            try await waitUntil("armed") { m.refreshArming(); return m.promptIsArmed }
            await m.confirmClean()
            if action == "trash" {
                guard case .confirmPrivacy(let preview) = m.state else { Issue.record("\(m.state)"); return }
                #expect(preview.title == "Remove this plug-in?" && preview.rows.map(\.name) == ["Widget p1"])
                #expect(preview.notes.map(\.text) == ["Sound may stop until you log out and in again."])
            } else {
                guard case .failed = m.state else { Issue.record("\(m.state)"); return }
            }
            #expect(!e.requests.contains { $0.type == "execute" })
        }
    }

    @Test func aPlugInForAllAccountsNeedsTheHelper() async throws {
        let (_, _, m) = try await page(items: [plugIn("s1", path: "/Library/QuickLook/a.qlgenerator", needsHelper: true)])
        #expect(!m.canSelect(m.items[0]) && m.unselectableReason(m.items[0]) != nil)
        #expect(ExtensionsText.place(m.items[0]) == ExtensionsText.allAccounts)
        #expect(ExtensionsText.plugInKind("new-kind") == "Plug-in")
    }

    /// A plug-in Preen refuses says why in the engine's words, cannot be ticked and is in no figure.
    @Test func aBlockedPlugInSaysWhy() async throws {
        var blocked = plugIn("b1", path: "/Library/QuickLook/b.qlgenerator")
        blocked.blocked = "owner-unexpected"; blocked.blockedBy = "It belongs to another\u{202E} account."
        let (_, _, m) = try await page(items: [blocked])
        let item = m.items[0]
        #expect(!m.canSelect(item) && item.countedSize == 0 && item.sizeOnDisk > 0)
        let why = try #require(m.unselectableReason(item))
        #expect(why == DisplayText.safe(item.blockedBy) && why.hasPrefix("It belongs to another"))
        #expect(!why.unicodeScalars.contains("\u{202E}"))
        m.toggle(item)
        #expect(m.selected.isEmpty)
    }

    @Test func showAppSearchesTheAppInApps() async throws {
        let e = ScriptedEngine()
        e.helloResult = .success(HelloEvent(requestID: "h", protocolVersion: 1, version: "t", modules: [
            HelloModule(id: "applications", title: "Applications", summary: "s"),
            HelloModule(id: "extensions", title: "Extensions", summary: "s")]))
        e.script("scan", [.hold])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()))
        await app.start()
        app.chooseScreen("extensions")
        #expect(app.showExtensionApp(path: "/Applications/One.app"))
        #expect(app.selectedModuleID == "applications")
        #expect(app.modules.first { $0.isApplications }?.appQuery == "One")
        #expect(!app.showExtensionApp(path: ""))
    }

    @Test func quittingWaitsForAChange() async throws {
        let (e, app, _) = try await page()
        let list = try #require(app.extensionsList)
        await list.readList()
        e.script("extension_set", [.hold])
        let task = Task { await list.set("e1", on: false) }
        try await waitUntil("changing") { e.requests.contains { $0.type == "extension_set" } }
        #expect(app.anyBusy && app.quitDecision == .askToStop && app.quitAlertText == ExtensionsText.quitAlert)
        app.beginQuit()
        let ended = EndFlag()
        let stop = Task { await app.stopForQuit(); ended.set = true }
        for _ in 0..<50 { await Task.yield() }
        #expect(!ended.set && list.isChanging, "the quit waits for the change")
        e.push(setDone("e1", "off")); e.finishHeld()
        await task.value
        await stop.value
        #expect(ended.set)
        await list.set("e2", on: true)
        #expect(e.requests.filter { $0.type == "extension_set" }.count == 1)
    }
}
