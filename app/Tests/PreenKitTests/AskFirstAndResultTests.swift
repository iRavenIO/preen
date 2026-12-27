import Foundation
import Testing
@testable import PreenKit

// MARK: The one question, with a switch for each item that asks first

@MainActor
private func askingModel(dev: Bool = false, extra: [ItemBody] = []) async -> (ModuleModel, ScriptedEngine, Clock) {
    let e = ScriptedEngine()
    var asks: [ItemBody] = [item("n1", group: "g2", risk: "never-auto", size: 500, pre: false),
                            item("n2", group: "g2", risk: "never-auto", size: 700, pre: false),
                            item("n3", group: "g2", risk: "never-auto", size: 900, pre: false)]
    for i in asks.indices { asks[i].remove = "trash" }
    let all = [item("a", size: 100)] + asks + extra
    e.script("scan", scanSteps(all, groups: [group("g1", items: 1, size: 100), group("g2", items: 3, size: 2100)]))
    let clock = Clock()
    let m = makeModel(e, clock: clock, developerMode: dev)
    await m.scan()
    m.toggleGroup("g2")
    return (m, e, clock)
}

private func plans(_ e: ScriptedEngine) -> [EngineRequest] { e.requests.filter { $0.type == "plan" } }

@MainActor
@Suite(.timeLimit(.minutes(2))) struct AskFirstQuestionTests {
    @Test func everySwitchStartsOffAndOnlyOneTurnsOnAtATime() async {
        let (m, e, _) = await askingModel()
        await m.clean()
        #expect(m.pendingConfirmations.map(\.itemID) == ["n1", "n2", "n3"])
        #expect(m.askOn.isEmpty)
        m.setAsk("n2", on: true)
        #expect(m.askOn == ["n2"], "one switch on, the others still off")
        #expect(plans(e).isEmpty, "nothing is sent while the question is open")
    }

    @Test func anItemWhoseSwitchStayedOffIsNeverInThePlanRequest() async {
        let (m, e, clock) = await askingModel()
        e.script("plan", [planReady(accepted: ["a", "n2"])])
        e.script("execute", [runDone(SummaryBody(deleted: 1, trashed: 1, dryRun: false))])
        await m.clean()
        clock.advance(1)
        m.setAsk("n2", on: true)
        await m.confirmClean()
        let asked = plans(e)
        #expect(asked.count == 1)
        guard case .plan(_, let ids, let confirmed, _)? = asked.first else { Issue.record("no plan request"); return }
        #expect(ids.sorted() == ["a", "n2"], "n1 and n3 stayed off, so they are not asked for")
        #expect(confirmed == ["n2": true])
        #expect(!m.selected.contains("n1") && !m.selected.contains("n3"))
    }

    @Test func anItemSwitchedOnIsSentAsConfirmed() async {
        let (m, e, clock) = await askingModel()
        e.script("plan", [planReady(accepted: ["a", "n1", "n2", "n3"])])
        e.script("execute", [runDone(SummaryBody(deleted: 4, dryRun: false))])
        await m.clean()
        clock.advance(1)
        for id in ["n1", "n2", "n3"] { m.setAsk(id, on: true) }
        await m.confirmClean()
        guard case .plan(_, let ids, let confirmed, _)? = plans(e).first else { Issue.record("no plan request"); return }
        #expect(ids.sorted() == ["a", "n1", "n2", "n3"])
        #expect(confirmed == ["n1": true, "n2": true, "n3": true])
    }

    @Test func theCountAndSizeInTheQuestionFollowTheSwitches() async {
        let (m, _, _) = await askingModel()
        await m.clean()
        #expect(m.cleanPrompt?.count == 1 && m.cleanPrompt?.bytes == 100)
        #expect(m.cleanPrompt?.buttonLabel == "Clean \(SizeText.format(100))")
        m.setAsk("n1", on: true)
        #expect(m.cleanPrompt?.count == 2 && m.cleanPrompt?.bytes == 600)
        m.setAsk("n3", on: true)
        #expect(m.cleanPrompt?.count == 3 && m.cleanPrompt?.bytes == 1500)
        #expect(m.cleanPrompt?.title == "Clean \(SizeText.format(1500))?")
        m.setAsk("n1", on: false)
        #expect(m.cleanPrompt?.count == 2 && m.cleanPrompt?.bytes == 1000)
        #expect(m.cleanPrompt?.askedOff.map(\.itemID) == ["n1", "n2"])
    }

    @Test func itemsLeftOffAreReportedAsLeftByChoice() async {
        let (m, e, clock) = await askingModel()
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", bytes: 100, dry: false), runDone(SummaryBody(deleted: 1, freedBytes: 100, dryRun: false))])
        await m.clean()
        clock.advance(1)
        await m.confirmClean()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.leftByChoice.map(\.itemID) == ["n1", "n2", "n3"])
        #expect(r.leftAlone.count == 3 && r.leftAlone.allSatisfy { $0.text == "You left this one off, so it was not cleaned." })
        #expect(r.problemCount == 0 && r.title == "Cleaned", "leaving an item off is a choice, not a problem")
    }

    @Test func withEverySwitchOffAndNothingElseNothingIsSent() async {
        let e = ScriptedEngine()
        var n = item("n", group: "g1", risk: "never-auto", size: 500, pre: false)
        n.remove = "trash"
        e.script("scan", scanSteps([n], groups: [group("g1", items: 1, size: 500)]))
        let clock = Clock()
        let m = makeModel(e, clock: clock, developerMode: false)
        await m.scan()
        m.toggleGroup("g1")
        await m.clean()
        #expect(m.cleanPrompt?.count == 0 && m.cleanPrompt?.buttonLabel == "Clean")
        #expect(!m.canConfirmClean, "the button is off while nothing is switched on")
        clock.advance(1)
        #expect(!m.canConfirmClean)
        m.setAsk("n", on: true)
        #expect(m.canConfirmClean)
        m.setAsk("n", on: false)
        await m.confirmClean()
        #expect(plans(e).isEmpty && m.selected.isEmpty && m.state == .results)
    }

    @Test func aDryRunWithAnItemThatAsksFirstAsksOnceToo() async {
        let (m, e, clock) = await askingModel(dev: true)
        e.script("plan", [planReady(accepted: ["a", "n1"])])
        e.script("execute", [runDone(SummaryBody(deleted: 2, dryRun: true))])
        await m.clean()
        #expect(m.cleanPrompt?.mode == .dry && m.cleanPrompt?.title.hasPrefix("Dry run") == true)
        clock.advance(1)
        m.setAsk("n1", on: true)
        await m.confirmClean()
        guard case .plan(_, let ids, let confirmed, _)? = plans(e).first else { Issue.record("no plan request"); return }
        #expect(ids.sorted() == ["a", "n1"] && confirmed == ["n1": true])
    }

    @Test func cancelDropsTheQuestionAndTheSwitches() async {
        let (m, e, _) = await askingModel()
        await m.clean()
        m.setAsk("n1", on: true)
        m.cancelCleanPrompt()
        #expect(m.cleanPrompt == nil && m.pendingConfirmations.isEmpty && m.askOn.isEmpty)
        #expect(plans(e).isEmpty)
    }
}

// MARK: Reasons in words, never codes

private func goSource(_ rel: String, from file: String = #filePath) -> String? {
    var dir = URL(fileURLWithPath: file).deletingLastPathComponent()
    for _ in 0..<10 {
        let f = dir.appendingPathComponent("core").appendingPathComponent(rel)
        if let s = try? String(contentsOf: f, encoding: .utf8) { return s }
        dir.deleteLastPathComponent()
    }
    return nil
}

/// Every `ReasonSomething = "code"` constant of the given Go files.
private func reasonCodes(_ files: [String]) throws -> [String] {
    let re = try NSRegularExpression(pattern: #"\bReason\w*\s+(?:Reason\s+)?=\s+"([a-z][a-z0-9-]*)""#)
    var out = Set<String>()
    for f in files {
        let text = try #require(goSource(f), "core/\(f) not found")
        for m in re.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
            if let r = Range(m.range(at: 1), in: text) { out.insert(String(text[r])) }
        }
    }
    return out.sorted()
}

/// True when the text holds a word that looks like a code: lower-case parts joined by hyphens.
private func hasCode(_ text: String) -> Bool {
    text.range(of: #"\b[a-z]+(-[a-z]+)+\b"#, options: .regularExpression) != nil
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ReasonWordsTests {
    private static let itemFiles = ["plan/plan.go", "plan/bundle.go", "executor/executor.go", "executor/command.go", "executor/uninstall.go"]

    @Test func everyReasonOfThePlanAndTheExecutorHasASentenceWithNoCode() throws {
        let codes = try reasonCodes(Self.itemFiles)
        #expect(codes.count >= 40, "the Go sources were read: \(codes.count) codes")
        for code in codes {
            let words = ResultText.words(reason: code)
            #expect(ResultText.sentence(code) != nil, "\(code) has no sentence of its own")
            #expect(!hasCode(words) && !(code.contains("-") && words.contains(code)), "\(code): \(words)")
            let outcome = ItemOutcome(itemID: "a", path: "/p", state: "skipped", reason: code, bytes: 0, trashedTo: "")
            #expect(!hasCode(outcome.reasonText), "\(code) on the Done screen: \(outcome.reasonText)")
            #expect(!hasCode(AppPlan.reasonText(code, detail: "", isBundle: false)), "\(code) in the app plan")
            #expect(!hasCode(AppPlan.reasonText(code, detail: "", isBundle: true)), "\(code) in the app plan, for the app")
            #expect(!hasCode(OverviewText.rejectionText(reason: code, detail: "")), "\(code) in the Overview")
        }
    }

    @Test func everyReasonOfMemoryHasASentence() throws {
        for code in try reasonCodes(["memory/quit.go", "memory/free.go"]) {
            let words = MemoryText.reasonWords(code)
            #expect(MemoryText.reasonSentences[code] != nil, "\(code) has no sentence")
            #expect(!hasCode(words) && !(code.contains("-") && words.contains(code)), "\(code): \(words)")
        }
    }

    @Test func aCodeTheWindowDoesNotKnowIsNeverShown() {
        #expect(ResultText.words(reason: "brand-new-code") == "Preen has no sentence for this result. Its log has the details.")
        #expect(ResultText.words(reason: "brand-new-code", detail: "the disk is busy") == "Preen has no sentence for this result. Its log has the details. The disk is busy.")
        #expect(ResultText.words(reason: "brand-new-code", detail: "disk-busy") == "Preen has no sentence for this result. Its log has the details.")
        #expect(MemoryText.reasonWords("brand-new-code") == "Preen has no sentence for this result. Its log has the details.")
        #expect(StartupText.lock("brand-new-code") == "Preen has no sentence for this result. Its log has the details.")
        let r = DoneReport(deleted: 0, trashed: 0, skipped: 0, failed: 0, freedBytes: 0, trashedBytes: 0, dryRun: false,
                           results: [], rejections: [Rejection(itemID: "x", path: "/p/x", title: "X", reason: "brand-new-code", detail: "")],
                           freeBefore: nil, freeAfter: nil)
        #expect(r.leftAlone.map(\.text) == ["Preen has no sentence for this result. Its log has the details."])
    }

    @Test func aRunningOwnerIsNamedFromTheEnginesRemark() {
        #expect(ResultText.text(reason: "owner-running", detail: "Mail is running") == "Mail is open, so this was left alone. Quit Mail and clean again.")
        #expect(ResultText.text(reason: "owner-running", detail: "quit Xcode (running)") == "Xcode is open, so this was left alone. Quit Xcode and clean again.")
        #expect(!hasCode(ResultText.text(reason: "owner-running", detail: "something odd")))
    }

    @Test func thePermanentPreviewNamesWhatItLeavesAloneInWords() {
        var it = item("x1", group: "g1", size: 100)
        it.label = "Xcode caches"
        let plan = PlanReadyEvent(requestID: "x", plan: "p", accepted: [],
                                  rejected: [RejectedBody(item: "x1", reason: "owner-running", detail: "quit Xcode (running)")])
        let p = PermanentPreview(plan: plan, items: ["x1": it])
        #expect(p.left.count == 1 && p.left[0].part == "Xcode caches")
        #expect(p.left[0].text == "Xcode is open, so this was left alone. Quit Xcode and clean again.")
    }

    @Test func theStartupAndMemoryTextsCarryNoEngineWords() {
        for text in StartupText.lockCodes.map(StartupText.lock) + StartupText.answerCodes.map(StartupText.reason) {
            for word in ["launchd", "launch agent", "launch daemon", "plist", "kernel", "GiB", "bundle id", "engine"] {
                #expect(!text.localizedCaseInsensitiveContains(word), "\(word) in: \(text)")
            }
        }
        for s in StartupText.Section.allCases.map(\.title) + [StartupText.notesTitle, StartupText.copy, StartupText.openSettings] {
            for word in ["launchd", "agent", "daemon", "plist"] { #expect(!s.localizedCaseInsensitiveContains(word) || s == "Background items for you" || s == "Background items for all users", "\(word) in: \(s)") }
        }
        #expect(MemoryText.size(16 * 1024 * 1024 * 1024) == "16.0 GB")
        #expect(!MemoryText.formulas.localizedCaseInsensitiveContains("kernel"))
        #expect(!MemoryText.needsAdmin.contains("sudo") && MemoryText.freeCommand() == EngineCommand.sudo("memory free"))
    }
}

// MARK: The Done screen says what happened

@MainActor
@Suite(.timeLimit(.minutes(2))) struct TruthfulDoneTests {
    private func report(deleted: Int = 0, trashed: Int = 0, skipped: Int = 0, failed: Int = 0, freed: Int64 = 0,
                        trashedBytes: Int64 = 0, dry: Bool = false, results: [ItemOutcome] = [],
                        rejections: [Rejection] = [], error: ErrorBody? = nil) -> DoneReport {
        DoneReport(deleted: deleted, trashed: trashed, skipped: skipped, failed: failed, freedBytes: freed,
                   trashedBytes: trashedBytes, dryRun: dry, results: results, rejections: rejections,
                   freeBefore: nil, freeAfter: nil, error: error)
    }

    private func outcome(_ id: String, _ state: String, reason: String = "") -> ItemOutcome {
        ItemOutcome(itemID: id, path: "/p/\(id)", state: state, reason: reason, bytes: 10, trashedTo: "")
    }

    @Test func aCleanThatWentWellIsCleanedWithTheFreedSize() {
        let r = report(deleted: 2, freed: 3_000_000)
        #expect(r.title == "Cleaned" && r.wentWell && r.problemCount == 0)
        #expect(r.heroBytes == 3_000_000 && r.heroLabel == "Freed")
    }

    @Test func whenItemsFailedTheTitleSaysSoAndNeverAllDone() {
        let r = report(deleted: 1, failed: 2, freed: 100,
                       results: [outcome("a", "failed", reason: "trash-failed"), outcome("b", "failed", reason: "remove-failed")])
        #expect(r.title == "Clean finished, 2 items failed" && !r.wentWell)
        let one = report(deleted: 1, failed: 1, freed: 100, results: [outcome("a", "failed", reason: "trash-failed")])
        #expect(one.title == "Clean finished, 1 item failed")
        #expect(!r.title.contains("All done"))
    }

    @Test func itemsLeftAloneCountAsProblemsExceptOnesThatWereGone() {
        let left = report(deleted: 1, skipped: 1, freed: 10, results: [outcome("a", "skipped", reason: "owner-running")])
        #expect(left.title == "Clean finished. 1 item was left alone.")
        let gone = report(deleted: 1, skipped: 1, freed: 10, results: [outcome("a", "skipped", reason: "gone")])
        #expect(gone.title == "Cleaned" && gone.leftAlone.count == 1, "still listed, not a problem")
    }

    @Test func whenItemsWentToTheTrashTheFigureSaysSoNotZeroBytesFreed() {
        let r = report(trashed: 3, trashedBytes: 640_000_000)
        #expect(r.heroBytes == 640_000_000 && r.heroLabel == "In the Trash")
        #expect(r.trashLine == "640 MB is in the Trash. Empty the Trash to get this space back.")
        #expect(r.title == "Cleaned")
    }

    @Test func nothingMovedMeansNoFigureAndATitleThatSaysSo() {
        let r = report(failed: 1, results: [outcome("a", "failed", reason: "trash-failed")])
        #expect(r.heroBytes == nil && r.title == "Nothing was cleaned" && r.nothingLine != nil)
    }

    @Test func aDryRunSaysWould() {
        let r = report(deleted: 1, trashed: 1, freed: 1000, trashedBytes: 2000, dry: true)
        #expect(r.title == "Dry run finished" && r.heroLabel == "Would free")
        #expect(r.trashLine == "\(SizeText.format(2000)) would go to the Trash. The space comes back when you empty the Trash.")
        #expect(report(trashed: 1, trashedBytes: 2000, dry: true).heroLabel == "Would go to the Trash")
    }

    @Test func oneLeftAloneListHoldsSkippedItemsAndRefusalsWithWordsForReasons() {
        let r = report(skipped: 1, results: [outcome("a", "skipped", reason: "changed")],
                       rejections: [Rejection(itemID: "b", path: "/p/b", title: "B", reason: "owner-running", detail: "Mail is running")])
        #expect(r.resultsByState.isEmpty)
        #expect(r.leftAlone.map(\.name) == ["a", "B"])
        #expect(r.leftAlone.map(\.text) == ["It changed after the scan, so Preen left it alone. Scan again.",
                                            "Mail is open, so this was left alone. Quit Mail and clean again."])
    }

    @Test func aRunThatStoppedEarlyIsAProblem() {
        let r = report(deleted: 1, freed: 10, error: ErrorBody(code: "x", message: "m"))
        #expect(r.problemCount == 1 && r.title == "The clean stopped early")
    }

    @Test func theStopIsSaidBeforeAFailedItem() {
        let stop = ErrorBody(code: "x", message: "m")
        let r = report(deleted: 1, failed: 1, freed: 10, results: [outcome("a", "deleted"), outcome("b", "failed", reason: "trash-failed")], error: stop)
        #expect(r.title == "The clean stopped early" && !r.wentWell)
        let dry = report(failed: 1, dry: true, results: [outcome("b", "failed", reason: "trash-failed")], error: stop)
        #expect(dry.title == "The dry run stopped early")
    }
}

// MARK: Why an item is not selected, in plain words

@MainActor
@Suite(.timeLimit(.minutes(2))) struct RiskWordsTests {
    @Test func theThreeLevelsHavePlainWordsAndSafeHasNone() {
        #expect(RiskText.label("safe") == nil && RiskText.label("") == nil)
        #expect(RiskText.label("review") == "Check first" && RiskText.label("never-auto") == "Asks first")
        #expect(RiskText.help("review")?.hasPrefix("Check first:") == true && RiskText.help("never-auto")?.hasPrefix("Asks first:") == true)
    }

    @Test func aTileLineSaysWhatIsSelectedAndWhyTheRestIsNot() {
        let items = [item("a", size: 1_000_000_000), item("b", size: 1_870_000_000),
                     item("m", pre: false, blocked: "owner-running", by: "Mail"),
                     item("p", pre: false, partial: true), item("r", risk: "review", pre: false),
                     item("c", pre: true)]
        let line = RiskText.tileLine(items: items, selected: ["a", "b", "c"])
        #expect(line == "3 of 6 selected, 2.87 GB. 1 waits for Mail to quit. 1 could not be read in full. 1 to check first.")
        let two = [item("m", pre: false, blocked: "owner-running", by: "Mail"), item("n", pre: false, blocked: "owner-running", by: "Mail")]
        #expect(RiskText.tileLine(items: two, selected: []) == "None of 2 selected. 2 wait for Mail to quit.")
    }

    @Test func aGroupOfItemsThatAskFirstSaysSo() {
        let items = [item("a", risk: "never-auto", pre: false), item("b", risk: "never-auto", pre: false)]
        #expect(RiskText.tileLine(items: items, selected: []) == "Asks first. Select the ones you want.")
        #expect(RiskText.tileLine(items: [], selected: []) == nil)
    }

    @Test func noRiskCodeWordReachesTheScreen() {
        for risk in ["safe", "review", "never-auto"] {
            let l = RiskText.label(risk) ?? ""
            #expect(!l.contains("never-auto") && !l.lowercased().hasPrefix("review"))
        }
    }

    @Test func aTileOfTheModelCarriesTheLine() async {
        let (m, _, _) = await askingModel()
        let row = m.groupRows.first { $0.id == "g2" }
        #expect(row?.statusLine.hasPrefix("3 of 3 selected") == true || row?.statusLine.contains("selected") == true)
        let g1 = m.groupRows.first { $0.id == "g1" }
        #expect(g1?.statusLine.hasPrefix("1 item selected") == true)
    }
}

// MARK: Button words

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ButtonWordsTests {
    @Test func theLabelsOfTheMainButton() {
        #expect(RemovalText.buttonCaption == "Delete Permanently is on")
        #expect(RemovalText.rowForGood == "Deleted permanently")
        #expect(RemovalText.explanation.count < 120)
    }

    @Test func theExpiryWordsAreTheSameEverywhere() {
        #expect(EngineText.scanTooOldTitle == "This scan is too old")
        #expect(EngineText.scanAgainButton == "Scan Again")
        #expect(OverviewText.tooOld == EngineText.scanTooOld)
        #expect(EngineText.planTooOld == "Nothing was removed. Too much time passed after your yes. Press Clean again.")
    }

    @Test func aStoppedHelperIsNamedWithoutTheWordEngine() {
        #expect(!EngineText.stopped.localizedCaseInsensitiveContains("engine"))
        #expect(!EngineText.exitMessage(EngineExit(status: 3)).localizedCaseInsensitiveContains("engine"))
        #expect(EngineText.exitMessage(EngineExit(status: 9, bySignal: true)) == "Preen's helper was stopped by the system. Restart it to go on.")
    }
}

/// The line beside the choice of the Trash: only what is true of the selected items.
@Suite struct RemovalLineTests {
    private func item(_ remove: String) -> ItemBody { ItemBody(id: remove, path: "/x", remove: remove) }

    @Test func thePromiseOfTheTrashStandsOnlyWhenAllGoThere() {
        #expect(RemovalText.explanation(permanent: false, selected: [item("trash")]) == "You can put them back from the Trash.")
        #expect(RemovalText.explanation(permanent: false, selected: [item("trash"), item("delete")]) == nil)
        #expect(RemovalText.explanation(permanent: false, selected: [item("command")]) == nil)
        #expect(RemovalText.explanation(permanent: false, selected: []) == nil)
        #expect(RemovalText.explanation(permanent: true, selected: [item("delete")]) == "Skips the Trash where Preen allows it.")
    }
}
