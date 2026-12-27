import Foundation
import Testing
@testable import PreenKit

/// Developer mode off is how the app starts: a clean is real, and it asks once
/// before anything is sent. Developer mode on keeps the dry run switch, on.
@MainActor
private func scannedModel(developerMode: Bool, clock: Clock = Clock(),
                          items: [ItemBody]? = nil) async -> (ModuleModel, ScriptedEngine, Clock) {
    let e = ScriptedEngine()
    let list = items ?? [item("a", size: 100), item("b", size: 200),
                         item("r", risk: "review", size: 50, pre: true)]
    e.script("scan", scanSteps(list, groups: [group("g1", items: list.count, size: list.reduce(0) { $0 + $1.sizeOnDisk })]))
    let m = makeModel(e, clock: clock, developerMode: developerMode)
    await m.scan()
    return (m, e, clock)
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct DeveloperModeTests {
    // MARK: The setting

    @Test func developerModeIsOffByDefaultAndKeptInTheStore() {
        let store = MemoryPreferenceStore()
        let p = Preferences(store: store)
        #expect(!p.developerMode)
        #expect(!Preferences().developerMode)
        p.developerMode = true
        #expect(store.bool(forKey: Preferences.developerModeKey))
        #expect(Preferences(store: store).developerMode)
        p.developerMode = false
        #expect(!Preferences(store: store).developerMode)
    }

    @Test func offMeansNoSwitchAndARealRun() async {
        let (m, _, _) = await scannedModel(developerMode: false)
        #expect(!m.showsDryRunSwitch)
        #expect(!m.dryRun)
        #expect(!m.canChangeDryRun)
        #expect(!m.setDryRun(true))
        m.dryRun = true
        #expect(!m.dryRun)
    }

    @Test func onMeansTheSwitchShowsAndDryRunStartsOn() async {
        let (m, _, _) = await scannedModel(developerMode: true)
        #expect(m.showsDryRunSwitch)
        #expect(m.dryRun)
        #expect(m.canChangeDryRun)
        #expect(m.setDryRun(false) && !m.dryRun)
    }

    @Test func turningDeveloperModeOnOrOffChangesTheModelAtOnce() async {
        let (m, _, _) = await scannedModel(developerMode: false)
        m.preferences.developerMode = true
        #expect(m.showsDryRunSwitch && m.dryRun)
        m.preferences.developerMode = false
        #expect(!m.showsDryRunSwitch && !m.dryRun)
    }

    // MARK: Off: a real clean asks first

    @Test func aRealCleanAsksFirstAndSendsNothing() async {
        let (m, e, _) = await scannedModel(developerMode: false)
        let before = e.requests
        await m.clean()
        let prompt = m.cleanPrompt
        #expect(prompt?.count == 3 && prompt?.bytes == 350)
        #expect(prompt?.title == "Clean 350 bytes?")
        #expect(m.state == .results)
        #expect(e.requests == before)
        #expect(m.isBusy)
    }

    @Test func theQuestionIsArmedAMomentLaterAndThenTheCleanIsReal() async {
        let (m, e, clock) = await scannedModel(developerMode: false)
        e.script("plan", [planReady(accepted: ["a", "b", "r"])])
        e.script("execute", [result("a", "deleted", bytes: 100, dry: false), runDone(SummaryBody(deleted: 3, freedBytes: 350))])
        await m.clean()
        // A yes before the arming time does nothing.
        await m.confirmClean()
        #expect(m.cleanPrompt != nil && !m.canConfirmClean)
        #expect(!e.requests.contains { $0.type == "plan" })
        clock.advance(1)
        #expect(m.canConfirmClean)
        await m.confirmClean()
        #expect(m.cleanPrompt == nil)
        #expect(e.requests.contains(.execute(plan: "p1", dryRun: false)))
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(!r.dryRun)
    }

    @Test func noWithTheQuestionSendsNothingAndKeepsTheSelection() async {
        let (m, e, _) = await scannedModel(developerMode: false)
        let before = e.requests
        await m.clean()
        m.cancelCleanPrompt()
        #expect(m.cleanPrompt == nil && m.state == .results)
        #expect(m.selected == ["a", "b", "r"])
        #expect(e.requests == before)
        #expect(!m.isBusy)
    }

    @Test func theQuestionLocksTheScreenBehindIt() async {
        let (m, _, _) = await scannedModel(developerMode: false)
        await m.clean()
        let selected = m.selected
        m.toggle(m.items[0])
        m.toggleGroup("g1")
        m.openReview(group: "g1")
        m.startOver()
        await m.clean()
        #expect(m.selected == selected && m.state == .results && m.cleanPrompt != nil)
    }

    @Test func aQuestionAnswerAfterTheScanExpiredSendsNothing() async {
        let (m, e, clock) = await scannedModel(developerMode: false)
        await m.clean()
        clock.advance(enginePlanLimit + 1)
        await m.confirmClean()
        #expect(m.state == .needsNewScan && m.cleanPrompt == nil)
        #expect(!e.requests.contains { $0.type == "plan" || $0.type == "execute" })
    }

    @Test func aNeverAutoItemIsAskedAboutInTheSameQuestion() async {
        var never = item("n", group: "g1", risk: "never-auto", size: 1000, pre: true)
        never.remove = "trash"
        let (m, e, clock) = await scannedModel(developerMode: false, items: [item("a", size: 100), never])
        await m.clean()
        // One question: the count of what does not ask first, and the item that does, with its switch off.
        #expect(m.cleanPrompt != nil && m.currentConfirmation?.itemID == "n" && m.askOn.isEmpty)
        #expect(m.cleanPrompt?.count == 1 && m.cleanPrompt?.bytes == 100)
        clock.advance(1)
        m.setAsk("n", on: true)
        #expect(m.cleanPrompt?.count == 2 && m.cleanPrompt?.bytes == 1100)
        m.setAsk("n", on: false)
        #expect(m.cleanPrompt?.count == 1 && m.cleanPrompt?.bytes == 100)
        #expect(!e.requests.contains { $0.type == "plan" })
    }

    @Test func aScanThatStartsOverDropsTheQuestion() async {
        let (m, e, _) = await scannedModel(developerMode: false)
        await m.clean()
        e.script("scan", scanSteps([item("z", size: 5)], groups: [group("g1", items: 1, size: 5)]))
        await m.scan()
        #expect(m.cleanPrompt == nil)
    }

    // MARK: On: as before

    @Test func onKeepsTheDryRunWithNoQuestion() async {
        let (m, e, _) = await scannedModel(developerMode: true)
        e.script("plan", [planReady(accepted: ["a", "b", "r"])])
        e.script("execute", [runDone(SummaryBody(deleted: 3, dryRun: true))])
        await m.clean()
        #expect(m.cleanPrompt == nil)
        #expect(e.requests.contains(.execute(plan: "p1", dryRun: true)))
    }

    @Test func onWithTheSwitchOffIsARealCleanThatAsksFirst() async {
        let (m, e, clock) = await scannedModel(developerMode: true)
        m.dryRun = false
        await m.clean()
        #expect(m.cleanPrompt != nil)
        #expect(!e.requests.contains { $0.type == "plan" })
        clock.advance(1)
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [runDone(SummaryBody(deleted: 1))])
        await m.confirmClean()
        #expect(e.requests.contains(.execute(plan: "p1", dryRun: false)))
    }

    @Test func aDryRunStaysADryRunWhenDeveloperModeIsTurnedOffMidWay() async {
        let (m, e, _) = await scannedModel(developerMode: true)
        e.script("plan", [.hold])
        let t = Task { await m.clean() }
        await waitUntil("the plan request") { e.requests.contains { $0.type == "plan" } }
        m.preferences.developerMode = false
        e.push(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "delete")])))
        e.script("execute", [runDone(SummaryBody(deleted: 1, dryRun: true))])
        e.finishHeld()
        await finish(t)
        #expect(e.requests.contains(.execute(plan: "p1", dryRun: true)))
    }

    // MARK: The words of the question

    @Test func theQuestionNamesWhatIsDeletedAndWhatGoesToTheTrash() {
        var d = item("d", size: 2_000_000_000); d.remove = "delete"
        var t = item("t", risk: "review", size: 4_230_000_000); t.remove = "trash"
        var c = item("c", risk: "review", size: 1_000_000); c.remove = "command"
        let p = CleanPrompt(items: [d, t, c])
        #expect(p.count == 3 && p.bytes == 6_231_000_000)
        #expect(p.title == "Clean 6.23 GB?" && p.buttonLabel == "Clean 6.23 GB" && p.summary == "3 items.")
        #expect(p.deleted == .init(count: 1, bytes: 2_000_000_000))
        #expect(p.trashed == .init(count: 1, bytes: 4_230_000_000))
        #expect(p.command == .init(count: 1, bytes: 1_000_000))
        #expect(p.lines.count == 4)
        #expect(p.lines[0] == "1 item (2.00 GB) is deleted. It does not go to the Trash and cannot be put back.")
        #expect(p.lines[1].hasPrefix("1 item (4.23 GB) goes to the Trash. You can put it back."))
        #expect(p.lines[2].hasPrefix("1 item (1.00 MB) is removed by its own tool."))
    }

    @Test func anItemWithNoKnownMethodIsNotGuessed() {
        var none = item("s", risk: "safe"); none.remove = ""
        var odd = item("r", risk: "review", size: 7); odd.remove = "shred"
        let p = CleanPrompt(items: [none, odd])
        #expect(p.refused.count == 2 && p.deleted.count == 0 && p.trashed.count == 0)
        #expect(p.count == 0 && p.bytes == 0)
        #expect(p.lines[0] == "2 items cannot be removed and are left alone.")
        var one = CleanPrompt(items: [none])
        #expect(one.lines[0] == "1 item cannot be removed and is left alone.")
        one.refused = .init()
        #expect(!one.lines.contains { $0.contains("cannot be removed") })
    }

    @Test func itemsOfTheTrashGroupAreEmptiedNotDeleted() {
        var t = item("t", group: "trash", risk: "review", size: 1_200_000_000); t.remove = "delete"
        var d = item("d", size: 100); d.remove = "delete"
        let p = CleanPrompt(items: [t, d])
        #expect(p.emptied == .init(count: 1, bytes: 1_200_000_000) && p.deleted == .init(count: 1, bytes: 100))
        #expect(p.count == 2)
        #expect(p.lines.contains("The Trash is emptied: 1 item (1.20 GB). This cannot be undone."))
        #expect(p.lines.contains("1 item (100 bytes) is deleted. It does not go to the Trash and cannot be put back."))
    }

    @Test func singularAndPluralWords() {
        var a = item("a"); a.remove = "trash"
        var b = item("b"); b.remove = "trash"
        #expect(CleanPrompt(items: [a]).lines[0].contains("You can put it back."))
        #expect(CleanPrompt(items: [a, b]).lines[0].contains("You can put them back."))
        var c = item("c", risk: "review"); c.remove = "command"
        #expect(CleanPrompt(items: [c]).lines[0].hasPrefix("1 item ("))
        #expect(CleanPrompt(items: [c]).lines[0].hasSuffix("cannot be put back."))
    }

    // MARK: A change of developer mode, an error, the ignore list

    @Test func turningDeveloperModeOnClosesTheQuestionAndSendsNothing() async {
        let (m, e, clock) = await scannedModel(developerMode: false)
        await m.clean()
        #expect(m.cleanPrompt != nil)
        m.preferences.developerMode = true
        #expect(m.cleanPrompt == nil && m.state == .results)
        clock.advance(1)
        await m.confirmClean()
        #expect(!e.requests.contains { $0.type == "plan" || $0.type == "execute" })
        // The label and the switch now say what clean() does: a dry run, with no question.
        #expect(m.dryRun && m.showsDryRunSwitch)
    }

    @Test func turningDeveloperModeOffClosesAQuestionAskedWithTheSwitchOff() async {
        let (m, e, clock) = await scannedModel(developerMode: true)
        m.dryRun = false
        await m.clean()
        #expect(m.cleanPrompt != nil)
        m.preferences.developerMode = false
        #expect(m.cleanPrompt == nil)
        clock.advance(1)
        await m.confirmClean()
        #expect(!e.requests.contains { $0.type == "plan" })
    }

    @Test func anErrorClearsTheQuestion() async {
        let (m, e, clock) = await scannedModel(developerMode: false)
        await m.clean()
        clock.advance(1)
        e.script("plan", [.fail(.badEvent("x"))])
        // The question is answered, the plan fails: nothing is left on top of the error.
        await m.confirmClean()
        guard case .failed = m.state else { Issue.record("not failed: \(m.state)"); return }
        #expect(m.cleanPrompt == nil)
    }

    @Test func anInterruptedRunClearsTheQuestion() async {
        let (m, e, clock) = await scannedModel(developerMode: false)
        await m.clean()
        clock.advance(1)
        e.script("plan", [planReady(accepted: ["a"])])
        e.script("execute", [result("a", "deleted", dry: false), .fail(.badEvent("x"))])
        await m.confirmClean()
        guard case .interrupted = m.state else { Issue.record("not interrupted: \(m.state)"); return }
        #expect(m.cleanPrompt == nil)
    }

    @Test func theIgnoreListIsRefusedWhileTheQuestionIsOpen() async {
        let (m, e, _) = await scannedModel(developerMode: false)
        await m.clean()
        e.script("ignore", [.event(.ignore(IgnoreEvent(requestID: "x", module: "cleanup", paths: ["/Users/t/a"])))])
        await m.addToIgnore(m.items[0])
        #expect(!e.requests.contains { $0.type == "ignore" })
        #expect(m.items.contains { $0.id == "a" })
    }
}
