import Foundation
import Testing
@testable import PreenKit

private func owned(_ id: String, owner: String, name: String, quittable: Bool = true, pre: Bool = true,
                   group: String = "g1", size: Int64 = 100, kind: String? = nil) -> ItemBody {
    var i = item(id, group: group, size: size, pre: pre, blocked: "owner-running", by: name)
    i.ownerID = owner; i.ownerQuittable = quittable
    i.ownerKind = kind ?? (quittable ? "app" : (owner.hasPrefix("/") ? "path" : "background"))
    return i
}

private func owners(_ ids: [String]) -> [OwnerQuitBody] { ids.map { OwnerQuitBody(bundleID: $0, name: $0, items: 1, bytes: 100) } }

private func planWithOwners(accepted: [String], owners: [OwnerQuitBody]) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: accepted.map { AcceptedBody(item: $0, action: "delete") },
                                     ownerQuits: owners)))
}

private func step(_ type: String, _ plan: String = "p1", _ id: String, _ name: String, _ state: String) -> Step {
    let e = OwnerStepEvent(requestID: "x", plan: plan, bundleID: id, name: name, state: state)
    return .event(type == "owner_quit" ? .ownerQuit(e) : .ownerReopen(e))
}

@MainActor
private func scanned(_ items: [ItemBody], clock: Clock = Clock()) async -> (ModuleModel, ScriptedEngine, Clock) {
    let e = ScriptedEngine()
    e.script("scan", scanSteps(items, groups: [group("g1", items: items.count, size: Int64(items.count) * 100)]))
    let m = makeModel(e, clock: clock)
    await m.scan()
    m.setDryRun(false)
    return (m, e, clock)
}

private func sentOwners(_ e: ScriptedEngine, _ type: String) -> [String]? {
    for r in e.requests where r.type == type {
        if case .withOwners(_, let o) = r { return o }
    }
    return nil
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OwnerQuitModuleTests {
    @Test func testQuittableRowCanBeTicked() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "A", pre: false)])
        let i = m.items[0]
        #expect(m.canSelect(i))
        m.toggle(i)
        #expect(m.isSelected(i))
        #expect(m.unselectableReason(i) == "Open now. Preen will quit it, clean, and open it again.")
    }

    @Test func testQuittableRowNotTickedByDefault() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "A", pre: true), item("b")])
        #expect(!m.isSelected(m.items[0]))
        #expect(m.isSelected(m.items[1]))
        #expect(m.tick(forGroup: "g1") == .mixed)
        m.toggleGroup("g1")
        #expect(m.isSelected(m.items[0]), "the person's group tick takes the row of an open app")
        #expect(m.tick(forGroup: "g1") == .on)
    }

    @Test func testGroupTickAllNeverAuto() async {
        let (m, _, _) = await scanned([item("a", risk: "never-auto", pre: false), item("b", risk: "never-auto", pre: false)])
        #expect(m.tick(forGroup: "g1") == .off)
        m.toggleGroup("g1")
        #expect(m.selected == ["a", "b"])
        #expect(m.tick(forGroup: "g1") == .on)
    }

    @Test func testGroupTickRowsOfOpenOwner() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "A"), owned("b", owner: "com.a", name: "A")])
        #expect(m.selected.isEmpty)
        m.toggleGroup("g1")
        #expect(m.selected == ["a", "b"])
        #expect(m.tick(forGroup: "g1") == .on)
        await m.clean()
        #expect(m.cleanPrompt?.lines.contains("A is open. Preen will quit it, clean, and open it again.") == true)
    }

    @Test func testGroupTickSkipsRowThatCannotBeTicked() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "A"),
                                       owned("b", owner: "/usr/bin/x", name: "x", quittable: false)])
        m.toggleGroup("g1")
        #expect(m.selected == ["a"])
        #expect(m.tick(forGroup: "g1") == .on)
    }

    @Test func testGroupTickOfOnlyUntickableRowsDoesNothing() async {
        let (m, _, _) = await scanned([owned("a", owner: "/usr/bin/x", name: "x", quittable: false)])
        m.toggleGroup("g1")
        #expect(m.selected.isEmpty)
        #expect(m.tick(forGroup: "g1") == .off)
    }

    @Test func testGroupTickTwiceUnticks() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "A"), item("b", risk: "never-auto", pre: false)])
        m.toggleGroup("g1")
        #expect(m.selected == ["a", "b"])
        m.toggleGroup("g1")
        #expect(m.selected.isEmpty)
        #expect(m.tick(forGroup: "g1") == .off)
    }

    @Test func testGroupCircleMixed() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "A"), owned("b", owner: "com.b", name: "B")])
        #expect(m.tick(forGroup: "g1") == .off)
        m.toggle(m.items[0])
        #expect(m.tick(forGroup: "g1") == .mixed)
        m.toggleGroup("g1")
        #expect(m.tick(forGroup: "g1") == .on)
    }

    @Test func testAutoSelectionStillSkipsNeverAutoAndQuittable() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "A"), item("b", risk: "never-auto", pre: false), item("c")])
        #expect(m.selected == ["c"])
        #expect(!ModuleModel.autoSelectable(m.items[0]))
        #expect(!ModuleModel.autoSelectable(m.items[1]))
        #expect(ModuleModel.autoSelectable(m.items[2]))
    }

    @Test func testPathOwnerRowCannotBeTicked() async {
        let (m, _, _) = await scanned([owned("a", owner: "/usr/bin/limactl", name: "limactl", quittable: false)])
        #expect(!m.canSelect(m.items[0]))
        #expect(m.unselectableReason(m.items[0]) == "limactl is running. Stop it to clean this.")
    }

    @Test func testBackgroundOwnerRowCannotBeTicked() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "A", quittable: false)])
        #expect(!m.canSelect(m.items[0]))
        #expect(m.unselectableReason(m.items[0]) == "A is running in the background. Quit it to clean this.")
    }

    @Test func testSelfAndOtherNotSelectable() async {
        let (m, _, _) = await scanned([owned("a", owner: "dev.koushamad.preen", name: "Preen", quittable: false, kind: "self"),
                                       owned("b", owner: "com.b", name: "Finder", quittable: false, kind: "other"),
                                       owned("c", owner: "com.c", name: "C", quittable: false, kind: "")])
        for i in m.items { #expect(!m.canSelect(i)) }
        #expect(m.unselectableReason(m.items[0]) == "Preen uses this while it runs.")
        #expect(m.unselectableReason(m.items[1]) == "Finder is open. Quit it to clean this.")
        #expect(m.unselectableReason(m.items[2]) == "C is open. Quit it to clean this.")
    }

    @Test func testTwoAppLinesInModule() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "Claude", pre: false),
                                       owned("b", owner: "com.b", name: "Safari", pre: false)])
        m.toggle(m.items[0]); m.toggle(m.items[1])
        await m.clean()
        #expect(m.cleanPrompt?.lines.contains("Claude and Safari are open. Preen will quit them, clean, and open them again.") == true)
    }

    @Test func testUninstallOfOpenAppNoOwnerLine() async {
        func part(_ id: String, _ p: String) -> ItemBody {
            var i = ItemBody(id: id, path: "/Users/t/\(id)", rule: "apps.part", module: "applications", group: "installed-apps",
                             title: "Foo", risk: "review", remove: "trash", sizeOnDisk: 100, nominalSize: 100,
                             blocked: "owner-running", blockedBy: "Foo", appKey: "k1", app: "com.foo", appName: "Foo",
                             part: p, appDefault: true)
            i.ownerID = "com.foo"; i.ownerQuittable = true; i.ownerKind = "app"
            return i
        }
        let items = [part("bundle", "bundle"), part("caches", "caches")]
        let e = ScriptedEngine()
        e.script("scan", scanSteps(items, groups: [group("installed-apps", items: 2, size: 200)]))
        let m = ModuleModel(id: "applications", title: "Applications", summary: "s",
                            groups: [HelloModuleGroup(id: "installed-apps", title: "Installed apps")],
                            client: e, now: { Clock().date }, preferences: kitDevPrefs())
        m.supportsQuitToUninstall = true
        await m.scan()
        m.setDryRun(false)
        guard let row = m.appRows.first else { Issue.record("no app row"); return }
        m.toggleUninstall(row)
        #expect(!m.selected.isEmpty)
        #expect(m.ownerCandidates(m.selectedItems).isEmpty)
        e.script("plan", [planReady(accepted: m.selectedItems.map(\.id))])
        await m.clean()
        #expect(m.cleanPrompt == nil || m.cleanPrompt?.ownerNames.isEmpty == true)
        for r in e.requests { if case .withOwners(_, let o) = r { #expect(o.isEmpty, "no quit_owners for an uninstall") } }
        if let p = m.cleanPrompt { #expect(!p.lines.contains { $0.contains("open again") }) }
    }

    @Test func testNoQuittingLineWhilePlanning() async {
        let (m, e, clock) = await scanned([owned("a", owner: "com.a", name: "A", pre: false)])
        m.toggle(m.items[0])
        e.script("plan", [.hold])
        e.script("execute", [.hold])
        await m.clean()
        clock.advance(ModuleModel.armAfter + 0.1)
        let t = Task { await m.confirmClean() }
        await waitUntil { e.requests.contains { $0.type == "plan" } }
        guard case .running(_, _, let planning, _) = m.state else { Issue.record("not running: \(m.state)"); return }
        #expect(planning.isEmpty, "only planning: no quitting line")
        e.push(.planReady(PlanReadyEvent(requestID: "x", plan: "p1", accepted: [AcceptedBody(item: "a", action: "delete")],
                                         ownerQuits: owners(["com.a"]))))
        e.finishHeld()
        await waitUntil { e.requests.contains { $0.type == "execute" } }
        guard case .running(_, _, let running, _) = m.state else { Issue.record("not running: \(m.state)"); return }
        #expect(running == "Quitting A…")
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(deleted: 1, dryRun: false))))
        e.finishHeld()
        await t.value
    }

    @Test func testNoQuittingLineInDryRun() async {
        let (m, e, clock) = await scanned([owned("a", owner: "com.a", name: "A", pre: false)])
        m.setDryRun(true)
        m.toggle(m.items[0])
        e.script("plan", [planWithOwners(accepted: ["a"], owners: owners(["com.a"]))])
        e.script("execute", [.hold])
        await m.clean()
        clock.advance(ModuleModel.armAfter + 0.1)
        let t = Task { await m.confirmClean() }
        await waitUntil { e.requests.contains { $0.type == "execute" } }
        guard case .running(_, _, let line, let dry) = m.state else { Issue.record("not running: \(m.state)"); return }
        #expect(dry && line.isEmpty, "a dry run quits nothing and says nothing of quitting")
        e.push(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(dryRun: true))))
        e.finishHeld()
        await t.value
    }

    @Test func testPlanCarriesOnlyTickedOwners() async {
        let (m, e, clock) = await scanned([owned("a", owner: "com.a", name: "A", pre: false),
                                          owned("b", owner: "com.b", name: "B", pre: false)])
        m.toggle(m.items[1])
        e.script("plan", [planWithOwners(accepted: ["b"], owners: owners(["com.b"]))])
        e.script("execute", [runDone(SummaryBody(deleted: 1, dryRun: false))])
        await m.clean()
        clock.advance(ModuleModel.armAfter + 0.1)
        await m.confirmClean()
        #expect(sentOwners(e, "plan") == ["com.b"])
    }

    @Test func testConfirmationAlwaysShownWithOwners() async {
        let (m, e, _) = await scanned([owned("a", owner: "com.a", name: "Claude", pre: false), item("b")])
        // A dry run cleans with no question (see the next test). With an open app it asks first.
        m.setDryRun(true)
        m.toggle(m.items[0])
        await m.clean()
        #expect(m.cleanPrompt != nil, "asked first")
        #expect(e.requests.filter { $0.type == "plan" }.isEmpty, "nothing sent before the yes")
    }

    @Test func testRealConfirmationNamesTheApp() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "Claude", pre: false), item("b")])
        m.toggle(m.items[0])
        await m.clean()
        #expect(m.cleanPrompt?.lines.suffix(2) == ["Claude is open. Preen will quit it, clean, and open it again.",
                                                   "An app that does not quit, for example because it asks you to save, keeps its items."])
    }

    @Test func testNoQuestionWithoutOwnersStillCleansAtOnce() async {
        let (m, e, _) = await scanned([item("b")])
        m.setDryRun(true)
        e.script("plan", [planReady(accepted: ["b"])])
        e.script("execute", [runDone(SummaryBody(deleted: 1, dryRun: false))])
        await m.clean()
        #expect(m.cleanPrompt == nil)
        #expect(e.requests.contains { $0.type == "plan" })
    }

    @Test func testConfirmationLinesOneTwoThreeApps() async {
        let (m, _, _) = await scanned([owned("a", owner: "com.a", name: "Claude", pre: false),
                                       owned("b", owner: "com.b", name: "Safari", pre: false),
                                       owned("c", owner: "com.c", name: "Mail", pre: false)])
        m.toggle(m.items[0])
        await m.clean()
        #expect(m.cleanPrompt?.ownerNames == ["Claude"])
        m.cancelCleanPrompt()
        m.toggle(m.items[1]); m.toggle(m.items[2])
        await m.clean()
        #expect(m.cleanPrompt?.lines.contains("Claude, Safari and Mail are open. Preen will quit them, clean, and open them again.") == true)
    }

    @Test func testExecuteRestatesQuitOwners() async {
        let (m, e, clock) = await scanned([owned("a", owner: "com.a", name: "A", pre: false)])
        m.toggle(m.items[0])
        e.script("plan", [planWithOwners(accepted: ["a"], owners: owners(["com.a"]))])
        e.script("execute", [runDone(SummaryBody(deleted: 1, dryRun: false))])
        await m.clean()
        clock.advance(ModuleModel.armAfter + 0.1)
        await m.confirmClean()
        #expect(sentOwners(e, "plan") == ["com.a"])
        #expect(sentOwners(e, "execute") == ["com.a"])
    }

    @Test func testReportLinesFromEvents() async {
        let (m, e, clock) = await scanned([owned("a", owner: "com.a", name: "A", pre: false),
                                          owned("b", owner: "com.b", name: "B", pre: false),
                                          owned("c", owner: "com.c", name: "C", pre: false),
                                          owned("d", owner: "com.d", name: "D", pre: false)])
        for i in m.items { m.toggle(i) }
        e.script("plan", [planWithOwners(accepted: ["a", "b", "c", "d"], owners: owners(["com.a", "com.b", "com.c", "com.d"]))])
        e.script("execute", [step("owner_quit", "p1", "com.a", "A", "quit"), step("owner_quit", "p1", "com.b", "B", "quit"),
                             step("owner_quit", "p1", "com.c", "C", "still-open"), step("owner_quit", "p1", "com.d", "D", "gone"),
                             step("owner_reopen", "p1", "com.a", "A", "opened"), step("owner_reopen", "p1", "com.b", "B", "failed"),
                             runDone(SummaryBody(deleted: 2, dryRun: false))])
        await m.clean()
        clock.advance(ModuleModel.armAfter + 0.1)
        await m.confirmClean()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.ownerLines == ["Preen quit A and opened it again.",
                                 "Preen could not open B again. Open it yourself.",
                                 "C did not quit, so its items were left alone."])
    }

    @Test func testOwnerEventsOfOtherPlanIgnored() async {
        let (m, e, clock) = await scanned([owned("a", owner: "com.a", name: "A", pre: false)])
        m.toggle(m.items[0])
        e.script("plan", [planWithOwners(accepted: ["a"], owners: owners(["com.a"]))])
        e.script("execute", [step("owner_quit", "other", "com.a", "A", "quit"), step("owner_reopen", "other", "com.a", "A", "opened"),
                             runDone(SummaryBody(deleted: 1, dryRun: false))])
        await m.clean()
        clock.advance(ModuleModel.armAfter + 0.1)
        await m.confirmClean()
        guard case .done(let r) = m.state else { Issue.record("not done"); return }
        #expect(r.ownerLines.isEmpty)
    }

    @Test func testDryRunLineAndNoQuitClaimInPrompt() async {
        let (m, e, clock) = await scanned([owned("a", owner: "com.a", name: "A", pre: false)])
        m.setDryRun(true)
        m.toggle(m.items[0])
        e.script("plan", [planWithOwners(accepted: ["a"], owners: owners(["com.a"]))])
        e.script("execute", [step("owner_quit", "p1", "com.a", "A", "would-quit"), runDone(SummaryBody(dryRun: true))])
        await m.clean()
        #expect(m.cleanPrompt != nil)
        #expect(m.cleanPrompt?.lines.contains { $0.contains("will quit") } == false)
        clock.advance(ModuleModel.armAfter + 0.1)
        await m.confirmClean()
        guard case .done(let r) = m.state else { Issue.record("not done"); return }
        #expect(r.ownerLines == ["A would be quit and opened again."])
    }
}
