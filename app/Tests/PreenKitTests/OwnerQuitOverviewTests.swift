import Foundation
import Testing
@testable import PreenKit

// The Overview quits the open apps of the rows the person ticked, cleans, and opens them again.

private struct Flag { var n: Int; var owner: String; var name: String; var quittable = true; var kind: String? = nil }

/// The recorded scan with some items held by an open app.
private func flagged(_ rec: OvRecording, _ flags: [Flag]) -> OvRecording {
    var rec = rec
    rec.events["2"] = (rec.events["2"] ?? []).map { ev in
        guard case .item(var e) = ev, let f = flags.first(where: { ovItem($0.n) == e.item.id }) else { return ev }
        e.item.blocked = "owner-running"; e.item.blockedBy = f.name
        e.item.ownerID = f.owner; e.item.ownerQuittable = f.quittable
        e.item.ownerKind = f.kind ?? (f.quittable ? "app" : "background")
        e.item.preselected = true
        return .item(e)
    }
    return rec
}

@MainActor
private func scene(_ flags: [Flag], dev: Bool = false) async throws -> (OverviewModel, ScriptedEngine, Clock, OvRecording) {
    let rec = flagged(try ovRecording("with-rows"), flags)
    let e = ScriptedEngine()
    ovScript(e, rec)
    let clock = Clock()
    let m = ovModel(e, rec: rec, clock: clock, dev: dev)
    await m.scan()
    return (m, e, clock, rec)
}

@MainActor private func body(_ m: OverviewModel, _ n: Int) -> ItemBody { m.items.first { $0.id == ovItem(n) } ?? ItemBody(id: "missing") }

@MainActor
private func tick(_ m: OverviewModel, _ ns: [Int]) {
    for n in ns where !m.selection.selected.contains(ovItem(n)) { m.toggle(body(m, n)) }
}

/// A plan that accepts what is ticked and names the open apps.
@MainActor private func plan(_ m: OverviewModel, owners: [OwnerQuitBody]) -> [Step] {
    [.event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID,
                                      accepted: m.selectedItems.map { AcceptedBody(item: $0.id, action: "delete") },
                                      expiresInSeconds: 900, ownerQuits: owners)))]
}

private func askPlan(accepted: [Int], asking: [Int], owners: [OwnerQuitBody] = []) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID,
                                     accepted: accepted.map { AcceptedBody(item: ovItem($0), action: "delete") },
                                     rejected: asking.map { RejectedBody(item: ovItem($0), reason: "needs-confirmation", detail: "needs a yes") },
                                     expiresInSeconds: 900, ownerQuits: owners)))
}

private func acceptPlan(_ ns: [Int], owners: [OwnerQuitBody] = []) -> Step {
    .event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID, accepted: ns.map { AcceptedBody(item: ovItem($0), action: "delete") },
                                     expiresInSeconds: 900, ownerQuits: owners)))
}

private func owner(_ id: String, _ name: String) -> OwnerQuitBody { OwnerQuitBody(bundleID: id, name: name, items: 1, bytes: 100) }

private func sent(_ e: ScriptedEngine, _ type: String) -> [String]? {
    for r in e.requests where r.type == type { if case .withOwners(_, let o) = r { return o } }
    return nil
}

@MainActor
private func yes(_ m: OverviewModel, _ clock: Clock) async {
    clock.advance(1); m.refreshArming()
    await m.confirmPlan()
}

private func ownerStep(_ quit: Bool, _ id: String, _ name: String, _ state: String) -> Step {
    let ev = OwnerStepEvent(requestID: "x", plan: ovPlanID, bundleID: id, name: name, state: state)
    return .event(quit ? .ownerQuit(ev) : .ownerReopen(ev))
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OwnerQuitOverviewTests {
    @Test func testOverviewTicksQuittableRowOnlyByHand() async throws {
        let (m, _, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "A")])
        let it = body(m, 1)
        #expect(it.preselected && OwnerQuitText.isQuittable(it))
        #expect(!m.selection.selected.contains(it.id) && m.readyItems.contains { $0.id == it.id })
        m.toggle(it)
        #expect(m.selection.selected.contains(it.id))
        m.toggle(it)
        #expect(!m.selection.selected.contains(it.id))
    }

    @Test func testOverviewGroupTickRowsOfOpenOwner() async throws {
        let (m, _, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "A"), Flag(n: 2, owner: "com.b", name: "B", quittable: false)])
        let a = body(m, 1), b = body(m, 2)
        #expect(m.readyTick != .on, "Preen did not tick the row of an open app")
        m.toggleReady()
        #expect(m.selection.selected.contains(a.id), "the person's tick takes the row of an open app")
        #expect(!m.selection.selected.contains(b.id), "a row that cannot be ticked stays off")
        #expect(m.readyTick == .on)
        m.toggleReady()
        #expect(!m.selection.selected.contains(a.id))
        #expect(m.readyTick == .off)
    }

    @Test func testOverviewDefaults() async throws {
        let (m, _, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "A")])
        #expect(!m.selection.selected.contains(body(m, 1).id), "Preen never ticks a row of an open app")
        #expect(!m.selection.selected.isEmpty || m.items.allSatisfy { !OverviewModel.tickedByDefault($0) })
        for id in m.selection.selected {
            let i = m.items.first { $0.id == id }!
            #expect(!OwnerQuitText.isQuittable(i) && i.risk != "never-auto")
        }
    }

    @Test func testOverviewPlanCarriesTickedOwners() async throws {
        let (m, e, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "A"), Flag(n: 2, owner: "com.b", name: "B"),
                                            Flag(n: 3, owner: "com.a", name: "A"), Flag(n: 4, owner: "com.c", name: "C", quittable: false)])
        tick(m, [3, 2, 4])
        e.script("plan", plan(m, owners: [owner("com.a", "A"), owner("com.b", "B")]))
        await m.clean()
        // The order is that of the ticked rows in the list: item 2 (B) comes before item 3 (A).
        #expect(sent(e, "plan") == ["com.b", "com.a"])
        // Nothing ticked from an owner: the request carries no list.
        let (m2, e2, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "A")])
        e2.script("plan", plan(m2, owners: []))
        await m2.clean()
        #expect(sent(e2, "plan") == nil)
    }

    @Test func testOverviewConfirmationNamesOpenApps() async throws {
        let (m, e, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "Alpha"), Flag(n: 2, owner: "com.b", name: "Beta")])
        tick(m, [1])
        e.script("plan", plan(m, owners: [owner("com.a", "Alpha")]))
        await m.clean()
        guard case .confirm(let c1) = m.state else { Issue.record("no confirmation"); return }
        #expect(c1.lines.contains("Alpha is open. Preen will quit it, clean, and open it again."))
        #expect(c1.lines.contains(OwnerQuitText.keepsItems))

        let (m2, e2, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "Alpha"), Flag(n: 2, owner: "com.b", name: "Beta")])
        tick(m2, [1, 2])
        e2.script("plan", plan(m2, owners: [owner("com.a", "Alpha"), owner("com.b", "Beta")]))
        await m2.clean()
        guard case .confirm(let c2) = m2.state else { Issue.record("no confirmation"); return }
        #expect(c2.lines.contains("Alpha and Beta are open. Preen will quit them, clean, and open them again."))
    }

    @Test func testOverviewAlwaysConfirmsWithOwners() async throws {
        let (m, e, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "Alpha")], dev: true)
        #expect(m.setDryRun(true))
        tick(m, [1])
        e.script("plan", plan(m, owners: [owner("com.a", "Alpha")]))
        await m.clean()
        if case .confirm = m.state {} else { Issue.record("a dry run with an open app must ask first, got \(m.state)") }
        #expect(!e.requests.contains { $0.type == "execute" })
        // Without an open app, a dry run still goes on with no question.
        let (m2, e2, _, _) = try await scene([], dev: true)
        #expect(m2.setDryRun(true))
        tick(m2, [2])
        e2.script("plan", plan(m2, owners: []))
        await m2.clean()
        #expect(e2.requests.contains { $0.type == "execute" })
    }

    @Test func testOverviewExecuteRestatesQuitOwners() async throws {
        let (m, e, clock, rec) = try await scene([Flag(n: 1, owner: "com.a", name: "Alpha")])
        tick(m, [1])
        e.script("plan", plan(m, owners: [owner("com.a", "Alpha")]))
        e.script("execute", rec.steps("4"))
        await m.clean()
        await yes(m, clock)
        #expect(sent(e, "execute") == ["com.a"])
    }

    @Test func testOverviewReportOwnerLines() async throws {
        let (m, e, clock, rec) = try await scene([Flag(n: 1, owner: "com.a", name: "Alpha"), Flag(n: 2, owner: "com.b", name: "Beta"),
                                                  Flag(n: 3, owner: "com.c", name: "Gamma")])
        tick(m, [1, 2, 3])
        e.script("plan", plan(m, owners: [owner("com.a", "Alpha"), owner("com.b", "Beta"), owner("com.c", "Gamma")]))
        e.script("execute", [ownerStep(true, "com.a", "Alpha", "quit"), ownerStep(false, "com.a", "Alpha", "opened"),
                             ownerStep(true, "com.b", "Beta", "quit"), ownerStep(false, "com.b", "Beta", "failed"),
                             ownerStep(true, "com.c", "Gamma", "still-open")] + rec.steps("4"))
        await m.clean()
        await yes(m, clock)
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.ownerLines == ["Preen quit Alpha and opened it again.",
                                 "Preen could not open Beta again. Open it yourself.",
                                 "Gamma did not quit, so its items were left alone."])
    }

    @Test func testThreeNamesInOverviewConfirmation() async throws {
        let (m, e, _, _) = try await scene([Flag(n: 1, owner: "com.a", name: "Alpha"), Flag(n: 2, owner: "com.b", name: "Beta"),
                                            Flag(n: 3, owner: "com.c", name: "Gamma")])
        tick(m, [1, 2, 3])
        e.script("plan", plan(m, owners: [owner("com.a", "Alpha"), owner("com.b", "Beta"), owner("com.c", "Gamma")]))
        await m.clean()
        guard case .confirm(let c) = m.state else { Issue.record("no confirmation"); return }
        #expect(c.lines.contains("Alpha, Beta and Gamma are open. Preen will quit them, clean, and open them again."))
    }

    @Test func testOverviewSecondPlanLeavesOffAskFirstOwner() async throws {
        // Item 3 asks first and its app is open. Its switch stays off, so its owner is not named in the second plan.
        let (m, e, clock, rec) = try await scene([Flag(n: 1, owner: "com.y", name: "Yankee"), Flag(n: 3, owner: "com.x", name: "Xray")])
        var asker = body(m, 3)
        asker.risk = "never-auto"
        m.items = m.items.map { $0.id == asker.id ? asker : $0 }
        tick(m, [1, 3])
        m.toggle(body(m, 0))
        e.scriptEach("plan", [[askPlan(accepted: [1, 2, 4], asking: [0, 3], owners: [owner("com.y", "Yankee"), owner("com.x", "Xray")])],
                              [acceptPlan([1, 2, 4, 0], owners: [owner("com.y", "Yankee")])]])
        e.script("execute", rec.steps("4"))
        await m.clean()
        m.setAsk(ovItem(0), on: true)
        await yes(m, clock)
        let lists: [[String]] = e.requests.compactMap { r in
            if r.type == "plan", case .withOwners(_, let o) = r { return o }
            return nil
        }
        #expect(lists.first == ["com.y", "com.x"], "the first plan names every ticked owner")
        #expect(lists.count == 2 && lists.last == ["com.y"], "the second plan names the owners of the items it asks for")
        #expect(sent(e, "execute") == ["com.y"])
    }

    @Test func testStorageLinePartForQuittable() {
        let f = OverviewStorageFigures(blocked: OverviewCount(items: 5, size: 500))
        let line = OverviewText.storageLine(f, quittable: OverviewCount(items: 3, size: 300))
        #expect(line.contains("of open apps Preen can quit"))
        #expect(line.contains("held by a running app") && line.contains("; "))
        let only = OverviewText.storageLine(f, quittable: OverviewCount(items: 5, size: 500))
        #expect(only.contains("of open apps Preen can quit") && !only.contains("held by a running app"))
        #expect(!OverviewText.storageLine(f).contains("of open apps Preen can quit"))
    }

    @Test func testStorageLineCountsOnlyUnquittable() {
        let f = OverviewStorageFigures(blocked: OverviewCount(items: 5, size: 500))
        #expect(OverviewText.storageLine(f).contains("5 items (500 bytes) held by a running app"))
        let some = OverviewText.storageLine(f, quittable: OverviewCount(items: 3, size: 300))
        #expect(some.contains("2 items") && some.contains("held by a running app"))
        let none = OverviewText.storageLine(f, quittable: OverviewCount(items: 5, size: 500))
        #expect(!none.contains("held by a running app"))
    }
}
