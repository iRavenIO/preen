import Foundation
import Testing
@testable import PreenKit

private let buildGroup = HelloModuleGroup(id: "project-build-folders", title: "Project build folders")

@MainActor
private func developer(_ e: ScriptedEngine, groups: [HelloModuleGroup] = [buildGroup]) -> ModuleModel {
    ModuleModel(id: "developer", title: "Developer", summary: "s", groups: groups, client: e, preferences: kitDevPrefs())
}

private func rootsAnswer(_ paths: [String]) -> [Step] {
    [.event(.roots(RootsEvent(requestID: "x", module: "developer", paths: paths)))]
}

private func cmdItem(_ id: String, label: String, rule: String, command: [String], group: String = "simulators",
                     risk: String = "review", pre: Bool = false, refuses: Bool = false, fromTool: Bool = false,
                     size: Int64 = 100, nominal: Int64 = 100, path: String? = nil, tool: String? = nil,
                     partial: Bool = false) -> ItemBody {
    let tool = tool ?? (rule.hasPrefix("ai.") ? "ollama" : rule.contains("go-modules") ? "go" : rule.hasPrefix("developer.") ? "xcrun" : "")
    return ItemBody(id: id, path: path ?? "/Users/someone/Library/Developer/CoreSimulator/Devices/\(id)", rule: rule,
             module: "developer", group: group, title: "Simulators", risk: risk, remove: "command",
             preselected: pre, sizeOnDisk: size, nominalSize: nominal, partial: partial, command: command, tool: tool, label: label,
             sizeFromTool: fromTool, toolRefuses: refuses)
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct SearchFolderTests {
    @Test func aModuleWithoutTheGroupHasNoSearchFolders() async {
        let e = ScriptedEngine()
        let m = developer(e, groups: [HelloModuleGroup(id: "xcode", title: "Xcode")])
        #expect(!m.hasSearchFolders)
        await m.loadSearchFolders()
        await m.addSearchFolder(URL(fileURLWithPath: "/Users/t/Code"))
        await m.removeSearchFolder("/Users/t/Code")
        #expect(e.requests.isEmpty)
        #expect(m.searchFolders.isEmpty)
    }

    @Test func loadAsksForTheList() async {
        let e = ScriptedEngine()
        e.script("roots", rootsAnswer(["/Users/t/Code", "/Users/t/Sites"]))
        let m = developer(e)
        #expect(m.hasSearchFolders)
        await m.loadSearchFolders()
        #expect(e.requests == [.roots(op: .list, module: "developer", path: nil)])
        #expect(m.searchFolders == ["/Users/t/Code", "/Users/t/Sites"])
        #expect(m.searchFolderMessage == nil)
        #expect(m.state == .start)
    }

    @Test func addSendsTheChosenPathAndLoadsTheListAgain() async {
        let e = ScriptedEngine()
        e.scriptEach("roots", [rootsAnswer(["/Users/t/Code"]), rootsAnswer(["/Users/t/Code"])])
        let m = developer(e)
        // A trailing slash, as a panel may give, is cleaned before it is sent.
        await m.addSearchFolder(URL(fileURLWithPath: "/Users/t/Code/", isDirectory: true))
        #expect(e.requests == [.roots(op: .add, module: "developer", path: "/Users/t/Code"),
                               .roots(op: .list, module: "developer", path: nil)])
        #expect(m.searchFolders == ["/Users/t/Code"])
        #expect(m.searchFolderMessage == nil)
    }

    @Test func removeSendsThePathAndKeepsWhatTheEngineKeeps() async {
        let e = ScriptedEngine()
        e.script("roots", rootsAnswer(["/Users/t/Sites"]))
        let m = developer(e)
        await m.removeSearchFolder("/Users/t/Code")
        #expect(e.requests.first == .roots(op: .remove, module: "developer", path: "/Users/t/Code"))
        #expect(m.searchFolders == ["/Users/t/Sites"])
    }

    @Test func aRefusalIsAMessageNotAFailure() async {
        let e = ScriptedEngine()
        e.script("roots", rootsAnswer(["/Users/t/Sites"]))
        let m = developer(e)
        await m.loadSearchFolders()
        e.script("roots", [errorStep("search folder refused: /tmp is not inside the home folder")])
        await m.addSearchFolder(URL(fileURLWithPath: "/tmp"))
        #expect(m.searchFolderMessage == "search folder refused: /tmp is not inside the home folder")
        #expect(m.searchFolders == ["/Users/t/Sites"])
        #expect(m.state == .start)
        // The next good answer clears the message.
        e.script("roots", rootsAnswer(["/Users/t/Sites"]))
        await m.loadSearchFolders()
        #expect(m.searchFolderMessage == nil)
    }

    @Test func anEngineThatCannotBeReachedIsAMessageToo() async {
        let e = ScriptedEngine()
        e.failOpen("roots", EngineError.engineExited(EngineExit(status: 3)))
        let m = developer(e)
        await m.loadSearchFolders()
        #expect(m.searchFolderMessage?.contains("Preen's helper stopped unexpectedly") == true)
        #expect(m.state == .start)
        #expect(m.searchFolders.isEmpty)
    }

    @Test func aStreamThatEndsWithoutAnAnswerIsAMessage() async {
        let e = ScriptedEngine()
        e.script("roots", [])
        let m = developer(e)
        await m.loadSearchFolders()
        #expect(m.searchFolderMessage == "Preen's helper ended the request without an answer.")
    }

    @Test func nothingIsChangedWhileScanningOrRunning() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let m = developer(e)
        let t = Task { await m.scan() }
        await waitUntil("the scan") { if case .scanning = m.state { true } else { false } }
        await m.addSearchFolder(URL(fileURLWithPath: "/Users/t/Code"))
        await m.removeSearchFolder("/Users/t/Code")
        #expect(!e.requests.contains { $0.type == "roots" })
        #expect(m.searchFolderMessage != nil)
        e.push(scanDone(state: "finished"))
        e.finishHeld()
        await finish(t)
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct CommandItemTests {
    private func scanWith(_ items: [ItemBody], groups: [GroupBody], notes: [NoteBody] = []) async -> (ModuleModel, ScriptedEngine) {
        let e = ScriptedEngine()
        var steps: [Step] = items.map { .event(.item(ItemEvent(requestID: "x", item: $0))) }
        steps.append(.event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: notes,
                                                    groups: groups, free: FreeBody(raw: 1000, withPurgeable: 2000)))))
        e.script("scan", steps)
        let m = developer(e)
        await m.scan()
        return (m, e)
    }

    @Test func aToolRefusalCannotBeTicked() async {
        let refused = cmdItem("r1", label: "iOS 16.4", rule: "developer.simulators.runtimes",
                              command: ["--no-cache", "simctl", "runtime", "delete", "R1"], pre: true, refuses: true)
        let fine = cmdItem("d1", label: "iPhone 15", rule: "developer.simulators.available",
                           command: ["--no-cache", "simctl", "delete", "D1"], pre: true)
        let (m, _) = await scanWith([refused, fine], groups: [GroupBody(id: "simulators", title: "Simulators", items: 2, size: 200)])
        #expect(!m.canSelect(refused))
        #expect(m.unselectableReason(refused) == "The tool says it cannot remove this")
        #expect(m.canSelect(fine) && m.unselectableReason(fine) == nil)
        #expect(m.selected == ["d1"])
        m.toggle(refused)
        #expect(m.selected == ["d1"])
        m.toggleGroup("simulators")
        #expect(m.selected.isEmpty)
        m.toggleGroup("simulators")
        #expect(m.selected == ["d1"])
    }

    @Test func notesLandOnTheTileOfTheirGroup() async {
        let groups = [
            GroupBody(id: "package-caches", title: "Package caches", rules: ["developer.packages.go-modules", "developer.packages.npm"], state: "empty"),
            GroupBody(id: "simulators", title: "Simulators", rules: ["developer.simulators.available", "developer.simulators.runtimes"], state: "empty"),
            GroupBody(id: "project-build-folders", title: "Project build folders", rules: ["developer.build.node-modules"], state: "empty"),
            GroupBody(id: "xcode", title: "Xcode", rules: ["developer.xcode.archives"], state: "empty"),
        ]
        let notes = [
            NoteBody(rule: "developer.packages.go-modules", path: "/usr/local/go/bin/go", reason: "tool-missing"),
            NoteBody(rule: "developer.simulators.available", path: "/usr/bin/xcrun", reason: "tool-failed", detail: "timed out"),
            NoteBody(rule: "developer.simulators.runtimes", path: "/usr/bin/xcrun", reason: "tool-failed", detail: "timed out"),
            NoteBody(rule: "project-build-folders", reason: "no-roots"),
            NoteBody(rule: "developer.xcode.archives", path: "/Users/t/Library/Developer/Xcode/Archives", reason: "link"),
        ]
        let (m, _) = await scanWith([], groups: groups, notes: notes)
        let rows = Dictionary(uniqueKeysWithValues: m.groupRows.map { ($0.id, $0) })
        #expect(rows["package-caches"]?.notes == ["go was not found, so nothing of it is listed"])
        // Two rules, one tool, one failure: said once.
        #expect(rows["simulators"]?.notes == ["xcrun failed, so nothing of it is listed: timed out"])
        #expect(rows["project-build-folders"]?.notes == [NoteText.noRootsLine])
        #expect(rows["xcode"]?.notes == [])
        // A link is not for a tile; it counts as unread.
        #expect(m.unreadNotes.map(\.reason) == ["tool-missing", "tool-failed", "tool-failed", "link"] && m.infoNotes.isEmpty)
        #expect(m.notes.count == 5)
    }

    @Test func aMissingToolOfAnUnknownRuleIsNamedByItsPath() {
        let n = NoteBody(rule: "x.y", path: "/usr/local/bin/frob", reason: "tool-missing")
        #expect(NoteText.tile(n) == "frob was not found, so nothing of it is listed")
        #expect(NoteText.tile(NoteBody(rule: "x.y", reason: "tool-failed")) == "the tool failed, so nothing of it is listed")
        #expect(NoteText.tile(NoteBody(rule: "x.y", reason: "unreadable")) == nil)
    }

    @Test func aConfirmationCarriesTheCommand() async {
        let model = cmdItem("m1", label: "llama3:8b", rule: "ai.ollama.models", command: ["rm", "llama3:8b"],
                            group: "ollama", risk: "never-auto", size: 4_700_000_000,
                            path: "/Users/someone/.ollama/models/manifests/llama3")
        let (m, _) = await scanWith([model], groups: [GroupBody(id: "ollama", title: "Ollama", items: 1, size: 4_700_000_000)])
        m.toggle(model)
        await m.clean()
        let c = m.currentConfirmation
        #expect(c?.commandLine == "ollama rm llama3:8b")
        #expect(c?.label == "llama3:8b" && c?.remove == "command")
    }

    @Test func aFileItemsConfirmationHasNoCommand() async {
        var f = item("n", risk: "never-auto", size: 10, pre: false)
        f.remove = "trash"
        let (m, _) = await scanWith([f], groups: [GroupBody(id: "g1", title: "G", items: 1, size: 10)])
        m.toggle(f)
        await m.clean()
        #expect(m.currentConfirmation?.commandLine == nil && m.currentConfirmation?.remove == "trash")
    }

    @Test func aFailedCommandShowsItsReasonAndRemark() async {
        let sim = cmdItem("s1", label: "iPhone 15 Pro", rule: "developer.simulators.available",
                          command: ["--no-cache", "simctl", "delete", "S1"], pre: true)
        let (m, e) = await scanWith([sim], groups: [GroupBody(id: "simulators", title: "Simulators", items: 1, size: 100)])
        m.dryRun = false
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                                                          accepted: [AcceptedBody(item: "s1", action: "command")])))])
        e.script("execute", [
            .event(.result(ResultEvent(requestID: "x", item: "s1", path: sim.path, state: "failed", reason: "command-failed",
                                       dryRun: false, detail: "exit status 1; the item is still there"))),
            runDone(SummaryBody(failed: 1)),
        ])
        await cleanRealWaiting(m)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        let o = r.results[0]
        #expect(o.detail == "exit status 1; the item is still there" && o.label == "iPhone 15 Pro")
        #expect(o.reasonText == "The tool's command failed. Part of the item may already be gone. Scan again to see what is left (exit status 1; the item is still there)")
    }

    @Test func aRunThatStopsKeepsTheRemarksOfTheItemsBeforeIt() async {
        let sim = cmdItem("s1", label: "iPhone 15 Pro", rule: "developer.simulators.available",
                          command: ["--no-cache", "simctl", "delete", "S1"], pre: true)
        let (m, e) = await scanWith([sim], groups: [GroupBody(id: "simulators", title: "Simulators", items: 1, size: 100)])
        m.dryRun = false
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                                                          accepted: [AcceptedBody(item: "s1", action: "command")])))])
        e.script("execute", [.event(.result(ResultEvent(requestID: "x", item: "s1", path: sim.path, state: "failed",
                                                        reason: "command-failed", dryRun: false, detail: "exit status 1; the item is still there")))])
        await cleanRealWaiting(m)
        guard case .interrupted(_, _, let outcomes, _) = m.state else { Issue.record("not interrupted: \(m.state)"); return }
        #expect(outcomes.first?.reasonText == "The tool's command failed. Part of the item may already be gone. Scan again to see what is left (exit status 1; the item is still there)")
    }

    @Test func outcomeTextHandlesEachCombination() {
        func o(_ reason: String, _ detail: String) -> String {
            ItemOutcome(itemID: "a", path: "/p", state: "failed", reason: reason, bytes: 0, trashedTo: "", detail: detail).reasonText
        }
        #expect(o("", "") == "" && o("r", "") == ResultText.unknownReason && o("", "d") == "d" && o("r", "d") == ResultText.unknownReason)
    }
}

@Test func itemNamesAndCommandLines() {
    let sim = cmdItem("S1", label: "iPhone 15 Pro", rule: "developer.simulators.available",
                      command: ["--no-cache", "simctl", "delete", "S1"])
    #expect(sim.displayName == "iPhone 15 Pro")
    #expect(sim.commandLine == "xcrun --no-cache simctl delete S1")
    var plain = sim
    plain.label = ""
    #expect(plain.displayName == "S1")
    let go = cmdItem("g", label: "", rule: "developer.packages.go-modules", command: ["clean", "-modcache"], group: "package-caches")
    #expect(go.commandLine == "go clean -modcache")
    let ollama = cmdItem("o", label: "llama3:8b", rule: "ai.ollama.models", command: ["rm", "llama3:8b"], group: "ollama")
    #expect(ollama.commandLine == "ollama rm llama3:8b")
    // Not a command item, or no argument list: no line.
    #expect(item("f").commandLine == nil)
    var empty = sim
    empty.command = []
    #expect(empty.commandLine == nil && empty.isCommandItem && empty.commandUnknown)
    // An unknown rule gives the arguments alone.
    #expect(cmdItem("x", label: "", rule: "other.rule", command: ["a", "b"]).commandLine == "a b")
    // Arguments with spaces or quotes are quoted.
    #expect(CommandText.line(tool: "ollama", args: ["rm", "my model", "", #"a"b"#]) == #"ollama rm "my model" "" "a\"b""#)
}

@Test func rootsRequestsEncodeWithProtocolFieldNames() throws {
    func obj(_ r: EngineRequest) throws -> [String: Any] {
        try #require(try JSONSerialization.jsonObject(with: r.encoded(id: "7")) as? [String: Any])
    }
    let add = try obj(.roots(op: .add, module: "developer", path: "/Users/t/Code"))
    #expect(add["type"] as? String == "roots" && add["op"] as? String == "add")
    #expect(add["module"] as? String == "developer" && add["path"] as? String == "/Users/t/Code")
    let list = try obj(.roots(op: .list, module: "developer", path: nil))
    #expect(list["op"] as? String == "list" && list["path"] == nil)
    #expect(EngineRequest.roots(op: .remove, module: "m", path: "/p").type == "roots")
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct RoundTwoTests {
    private func scanWith(_ items: [ItemBody], groups: [GroupBody], notes: [NoteBody] = []) async -> (ModuleModel, ScriptedEngine) {
        let e = ScriptedEngine()
        var steps: [Step] = items.map { .event(.item(ItemEvent(requestID: "x", item: $0))) }
        steps.append(.event(.scanDone(ScanDoneEvent(requestID: "x", session: "s1", state: "finished", notes: notes,
                                                    groups: groups, free: FreeBody(raw: 1000, withPurgeable: 2000)))))
        e.script("scan", steps)
        let m = developer(e)
        await m.scan()
        return (m, e)
    }

    @Test func aCommandItemWithoutACommandListIsUnselectable() async {
        var bare = cmdItem("b1", label: "Thing", rule: "developer.simulators.available", command: [], pre: true)
        bare.command = nil
        #expect(bare.isCommandItem && bare.commandUnknown && bare.commandLine == nil)
        let (m, _) = await scanWith([bare], groups: [GroupBody(id: "simulators", title: "S", items: 1, size: 100)])
        #expect(!m.canSelect(bare))
        #expect(m.unselectableReason(bare) == "The command to remove this is unknown")
        #expect(m.selected.isEmpty)
    }

    @Test func aPartialCommandItemCanBeSelectedButAPartialFileItemCannot() async {
        let partialCmd = cmdItem("p1", label: "Runtime", rule: "developer.simulators.runtimes",
                                 command: ["--no-cache", "simctl", "runtime", "delete", "R"], pre: true, partial: true)
        var partialFile = item("f1", pre: true, partial: true)
        partialFile.module = "developer"
        let (m, _) = await scanWith([partialCmd, partialFile], groups: [GroupBody(id: "g1", title: "G", items: 2, size: 200)])
        #expect(m.canSelect(partialCmd) && m.unselectableReason(partialCmd) == nil)
        #expect(!m.canSelect(partialFile) && m.unselectableReason(partialFile) == "Part of this could not be read")
        #expect(m.selected == ["p1"])
    }

    @Test func aYesOnACommandItemReachesThePlan() async {
        let model = cmdItem("m1", label: "llama3:8b", rule: "ai.ollama.models", command: ["rm", "llama3:8b"],
                            group: "ollama", risk: "never-auto", size: 4_700_000_000)
        let (m, e) = await scanWith([model], groups: [GroupBody(id: "ollama", title: "Ollama", items: 1, size: 4_700_000_000)])
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
                                                          accepted: [AcceptedBody(item: "m1", action: "command")])))])
        e.script("execute", [runDone(SummaryBody(dryRun: true))])
        m.toggle(model)
        await m.clean()
        try? await Task.sleep(for: .milliseconds(600))
        await m.answerConfirmation(itemID: "m1", yes: true)
        #expect(e.requests.contains(.plan(session: "s1", items: ["m1"], confirmed: ["m1": true])))
    }

    @Test func aNoOnACommandItemKeepsItOutOfThePlan() async {
        let model = cmdItem("m1", label: "llama3:8b", rule: "ai.ollama.models", command: ["rm", "llama3:8b"],
                            group: "ollama", risk: "never-auto")
        let (m, e) = await scanWith([model], groups: [GroupBody(id: "ollama", title: "Ollama", items: 1, size: 100)])
        m.toggle(model)
        await m.clean()
        try? await Task.sleep(for: .milliseconds(600))
        await m.answerConfirmation(itemID: "m1", yes: false)
        #expect(!e.requests.contains { $0.type == "plan" })
        #expect(m.selected.isEmpty)
    }

    @Test func informationalNotesAreNotCountedAsUnread() async {
        let notes = [
            NoteBody(rule: "r", path: "/a", reason: "link"),
            NoteBody(rule: "r", path: "/b", reason: "no-access"),
            NoteBody(rule: "r", path: "/c", reason: "check-incomplete"),
            NoteBody(rule: "r", path: "/usr/bin/xcrun", reason: "tool-failed", detail: "timed out"),
            NoteBody(rule: "r", path: "/d", reason: "size-from-tool", bytes: 5),
            NoteBody(rule: "r", reason: "shared-blobs", detail: "3 blobs", bytes: 9),
            NoteBody(rule: "r", path: "/e", reason: "stored-twice", detail: "same as /f"),
            NoteBody(rule: "r", path: "/g", reason: "tool-refuses", detail: "in use"),
            NoteBody(rule: "g1", reason: "no-roots"),
        ]
        let (m, _) = await scanWith([], groups: [GroupBody(id: "g1", title: "G", rules: ["r"], state: "empty")], notes: notes)
        #expect(m.unreadNotes.map(\.reason) == ["link", "no-access", "check-incomplete", "tool-failed"])
        #expect(m.infoNotes.map(\.reason) == ["size-from-tool", "shared-blobs", "stored-twice", "tool-refuses"])
        let words = m.infoNotes.map { NoteText.info($0) { "\($0) B" } }
        #expect(words == ["/d: size as the tool reports it (5 B)", "3 blobs (9 B on disk, counted once)",
                          "/e: stored twice: same as /f", "/g: the tool will not remove it: in use"])
    }

    @Test func foldersAreSentCleaned() async {
        let e = ScriptedEngine()
        e.scriptEach("roots", [rootsAnswer(["/Users/t/Code"]), rootsAnswer(["/Users/t/Code"]),
                               rootsAnswer(["/Users/t/Code"]), rootsAnswer(["/Users/t/Code"])])
        let m = developer(e)
        await m.addSearchFolder(URL(fileURLWithPath: "/Users/t/Sites/../Code"))
        await m.addSearchFolder(URL(fileURLWithPath: "/Users/t/Code/./"))
        let adds = e.requests.compactMap { r -> String? in
            if case .roots(.add, _, let p) = r { return p } else { return nil }
        }
        #expect(adds == ["/Users/t/Code", "/Users/t/Code"])
    }

    @Test func aToolIdIsDecodedFromTheItem() throws {
        let line = #"{"type":"item","request_id":"2","item":{"id":"a","remove":"command","command":["rm","m"],"tool":"ollama"}}"#
        guard case .item(let i) = try EngineEvent.decode(line: Data(line.utf8)) else { Issue.record("not item"); return }
        #expect(i.item.tool == "ollama" && i.item.commandLine == "ollama rm m")
        let none = #"{"type":"item","request_id":"2","item":{"id":"a","remove":"command","command":["rm","m"]}}"#
        guard case .item(let n) = try EngineEvent.decode(line: Data(none.utf8)) else { return }
        #expect(n.item.tool == "" && n.item.commandLine == "rm m")
        #expect(CommandText.removedBy(tool: "", line: "rm m") == "Removed by running the command of its tool: rm m")
        #expect(CommandText.removedBy(tool: "ollama", line: "ollama rm m") == "Removed by running: ollama rm m")
    }
}

/// Every note reason the scanner defines. COPIED by hand from the Reason*
/// constants in core/scanner/session.go (21 of them); when the scanner gains a
/// reason, add it here and the test below says where it belongs.
private let scannerReasons = [
    "link", "unreadable", "protected", "other-device", "no-access", "other-volume", "tool-missing", "tool-failed",
    "shared-blobs", "stored-twice", "size-from-tool", "unexpected-path", "bad-value", "not-found", "unsupported-list",
    "duplicate", "tool-refuses", "no-roots", "depth-limit", "walk-cap", "check-incomplete",
]

@Test func everyScannerNoteReasonHasPlainWords() {
    let informational: Set<String> = ["shared-blobs", "stored-twice", "size-from-tool", "not-found", "duplicate", "tool-refuses"]
    let tileOnly: Set<String> = ["no-roots"]
    #expect(Set(scannerReasons).count == scannerReasons.count)
    for r in scannerReasons {
        let n = NoteBody(rule: "r", path: "/Users/t/x", reason: r, detail: "why", bytes: 5)
        let unread = NoteText.isUnread(n)
        // Exactly one home for each reason.
        let homes = [unread, informational.contains(r), tileOnly.contains(r)].filter { $0 }.count
        #expect(homes == 1, "\(r) has \(homes) homes")
        let words = NoteText.line(n) { "\($0) B" }
        let raw = ["/Users/t/x: \(r): why", "/Users/t/x: \(r)", r]
        #expect(!raw.contains(words), "\(r) falls through to the raw reason word: \(words)")
        if unread { #expect(NoteText.unread(n) != nil, "\(r) has no unread sentence") }
        if informational.contains(r) { #expect(NoteText.info(n) { "\($0) B" } == words) }
    }
    // A reason from a later engine never shows its code.
    #expect(!NoteText.line(NoteBody(rule: "r", reason: "future-reason")) { "\($0)" }.contains("future-reason"))
    #expect(NoteText.unread(NoteBody(reason: "depth-limit", detail: "8 levels")) == "the search stopped at its depth limit: 8 levels")
    #expect(NoteText.unread(NoteBody(path: "/Volumes/X/.Trash", reason: "other-volume")) == "Trash on /Volumes/X/.Trash is not covered in this version")
}

private func serveTestdata(from file: String = #filePath) -> URL? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        let d = dir.appendingPathComponent("core/serve/testdata")
        if FileManager.default.fileExists(atPath: d.path) { return d }
        dir.deleteLastPathComponent()
    }
    return nil
}

@Test func everyReasonOfTheExecutorHasASentence() throws {
    let dir = try #require(serveTestdata(), "core/serve/testdata not found")
    let text = try String(contentsOf: dir.appendingPathComponent("executor-reasons.txt"), encoding: .utf8)
    let reasons = text.split(separator: "\n").map(String.init)
    #expect(reasons.count >= 25)
    for r in reasons {
        let s = ResultText.sentence(r)
        #expect(s != nil && s != r && !s!.isEmpty, "\(r) has no sentence")
        #expect(ItemOutcome(itemID: "a", path: "/p", state: "failed", reason: r, bytes: 0, trashedTo: "").reasonText == s)
    }
    // A reason the table lacks falls back to a plain sentence, never to its code.
    #expect(ItemOutcome(itemID: "a", path: "/p", state: "failed", reason: "brand-new", bytes: 0, trashedTo: "").reasonText == "Preen has no sentence for this result. Its log has the details.")
    #expect(ItemOutcome(itemID: "a", path: "/p", state: "failed", reason: "trash-failed", bytes: 0, trashedTo: "", detail: "no space").reasonText
        == "It could not go to the Trash, so it is still in place. Preen never deletes an item instead (no space)")
}

@Test func theWindowSaysTheSameAsTheCommandLineForHelperOnly() {
    #expect(MemoryText.whyNot("helper-only") == "Only a helper of the app is running")
    #expect(MemoryText.whyNot("unknown") == "Preen cannot check it")
}
