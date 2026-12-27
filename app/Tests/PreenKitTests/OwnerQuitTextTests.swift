import Foundation
import Testing
@testable import PreenKit

private func row(_ id: String = "o1", owner: String = "com.x.app", name: String = "Claude", quittable: Bool = true,
                 kind: String? = nil) -> ItemBody {
    let k = kind ?? (quittable ? "app" : (owner.hasPrefix("/") ? "path" : "background"))
    return ItemBody(id: id, blocked: "owner-running", blockedBy: name, ownerID: owner, ownerQuittable: quittable, ownerKind: k)
}

@Suite struct OwnerQuitTextTests {
    @Test func quittableRowLine() {
        #expect(OwnerQuitText.rowLine(row()) == "Open now. Preen will quit it, clean, and open it again.")
    }

    @Test func pathOwnerRowLine() {
        let r = row(owner: "/usr/local/bin/limactl", name: "limactl", quittable: false)
        #expect(OwnerQuitText.rowLine(r) == "limactl is running. Stop it to clean this.")
    }

    @Test func backgroundOwnerRowLine() {
        #expect(OwnerQuitText.rowLine(row(quittable: false)) == "Claude is running in the background. Quit it to clean this.")
        #expect(OwnerQuitText.rowLine(row(name: "", quittable: false)) == "Its app is running in the background. Quit it to clean this.")
    }

    @Test func testRowLineForEachOwnerKind() {
        #expect(OwnerQuitText.rowLine(row(kind: "app")) == "Open now. Preen will quit it, clean, and open it again.")
        #expect(OwnerQuitText.rowLine(row(owner: "/bin/x", name: "x", quittable: false, kind: "path")) == "x is running. Stop it to clean this.")
        #expect(OwnerQuitText.rowLine(row(quittable: false, kind: "background")) == "Claude is running in the background. Quit it to clean this.")
        #expect(OwnerQuitText.rowLine(row(name: "Preen", quittable: false, kind: "self")) == "Preen uses this while it runs.")
        #expect(OwnerQuitText.rowLine(row(quittable: false, kind: "other")) == "Claude is open. Quit it to clean this.")
        #expect(OwnerQuitText.rowLine(row(quittable: false, kind: "")) == "Claude is open. Quit it to clean this.")
        #expect(OwnerQuitText.rowLine(row(name: "", quittable: false, kind: "other")) == "Its app is open. Quit it to clean this.")
        #expect(OwnerQuitText.rowLine(row(name: "", quittable: false, kind: "")) == "Its app is open. Quit it to clean this.")
    }

    @Test func testSelfAndOtherNotSelectable() {
        for kind in ["self", "other", "", "path", "background"] {
            #expect(!OwnerQuitText.isQuittable(row(quittable: false, kind: kind)), "kind \(kind)")
        }
        // An item the engine calls quittable but not of kind app is not ticked either.
        #expect(!OwnerQuitText.isQuittable(row(quittable: true, kind: "other")))
        #expect(OwnerQuitText.isQuittable(row(quittable: true, kind: "app")))
        #expect(OwnerQuitText.owners(in: [row(quittable: true, kind: "other")]).isEmpty)
    }

    @Test func unblockedRowHasNoLine() {
        #expect(OwnerQuitText.rowLine(ItemBody(id: "a")) == nil)
    }

    @Test func confirmationLinesOneTwoThreeApps() {
        let keep = "An app that does not quit, for example because it asks you to save, keeps its items."
        #expect(OwnerQuitText.confirmationLines(names: ["Claude"])
                == ["Claude is open. Preen will quit it, clean, and open it again.", keep])
        #expect(OwnerQuitText.confirmationLines(names: ["Claude", "Safari"])
                == ["Claude and Safari are open. Preen will quit them, clean, and open them again.", keep])
        #expect(OwnerQuitText.confirmationLines(names: ["Claude", "Safari", "Mail"])
                == ["Claude, Safari and Mail are open. Preen will quit them, clean, and open them again.", keep])
        #expect(OwnerQuitText.confirmationLines(names: []).isEmpty)
    }

    @Test func quittingLine() {
        #expect(OwnerQuitText.quittingLine(names: ["Claude", "Safari"]) == "Quitting Claude and Safari…")
    }

    @Test func stillOpenButReopenedSaysSo() {
        #expect(OwnerQuitText.reportLines(name: "Claude", quit: "still-open", reopen: "opened")
                == ["Preen quit Claude and opened it again.", "Some items of Claude were left alone because a part of it was still running."])
        #expect(OwnerQuitText.reportLines(name: "Claude", quit: "still-open", reopen: "failed")
                == ["Preen could not open Claude again. Open it yourself.", "Some items of Claude were left alone because a part of it was still running."])
        #expect(OwnerQuitText.reportLines(name: "Claude", quit: "still-open", reopen: nil) == ["Claude did not quit, so its items were left alone."])
        #expect(OwnerQuitText.reportLines(name: "Claude", quit: "quit", reopen: "opened") == ["Preen quit Claude and opened it again."])
    }

    @Test func reportLinesForEachOutcome() {
        #expect(OwnerQuitText.reportLine(name: "Claude", quit: "quit", reopen: "opened") == "Preen quit Claude and opened it again.")
        #expect(OwnerQuitText.reportLine(name: "Claude", quit: "quit", reopen: "failed") == "Preen could not open Claude again. Open it yourself.")
        #expect(OwnerQuitText.reportLine(name: "Claude", quit: "still-open", reopen: nil) == "Claude did not quit, so its items were left alone.")
        #expect(OwnerQuitText.reportLine(name: "Claude", quit: "not-sent", reopen: nil) == "Claude did not quit, so its items were left alone.")
        #expect(OwnerQuitText.reportLine(name: "Claude", quit: "would-quit", reopen: nil) == "Claude would be quit and opened again.")
        #expect(OwnerQuitText.reportLine(name: "Claude", quit: "gone", reopen: nil) == nil)
    }

    @Test func testReportQuitWithoutReopenEvent() {
        #expect(OwnerQuitText.reportLine(name: "Claude", quit: "quit", reopen: nil) == "Preen could not open Claude again. Open it yourself.")
    }

    @Test func testReportNotSentLine() {
        #expect(OwnerQuitText.reportLine(name: "Claude", quit: "not-sent", reopen: nil) == "Claude did not quit, so its items were left alone.")
    }

    @Test func decodesOwnerKind() throws {
        let b = try JSONDecoder().decode(ItemBody.self, from: Data(#"{"id":"i","owner_kind":"background"}"#.utf8))
        #expect(b.ownerKind == "background")
        #expect(try JSONDecoder().decode(ItemBody.self, from: Data(#"{"id":"i"}"#.utf8)).ownerKind.isEmpty)
    }

    @Test func ownersAreDistinctInOrder() {
        let items = [row("a", owner: "b.two", name: "Two"), row("b", owner: "a.one", name: "One"),
                     row("c", owner: "b.two", name: "Two"), row("d", owner: "/bin/x", name: "x", quittable: false)]
        #expect(OwnerQuitText.quitList(for: items) == ["b.two", "a.one"])
    }

    @Test func decodesOwnerFieldsAndEvents() throws {
        let item = #"{"id":"i","blocked":"owner-running","blocked_by":"Claude","owner_id":"com.x.app","owner_quittable":true}"#
        let b = try JSONDecoder().decode(ItemBody.self, from: Data(item.utf8))
        #expect(b.ownerID == "com.x.app" && b.ownerQuittable)
        let plain = try JSONDecoder().decode(ItemBody.self, from: Data(#"{"id":"i"}"#.utf8))
        #expect(plain.ownerID.isEmpty && !plain.ownerQuittable)

        let ready = #"{"type":"plan_ready","request_id":"r","plan":"p","accepted":[],"rejected":[],"owner_quits":[{"bundle_id":"com.x.app","name":"Claude","items":2,"bytes":300}]}"#
        guard case .planReady(let p) = try EngineEvent.decode(line: Data(ready.utf8)) else { Issue.record("not plan_ready"); return }
        #expect(p.ownerQuits == [OwnerQuitBody(bundleID: "com.x.app", name: "Claude", items: 2, bytes: 300)])

        let q = #"{"type":"owner_quit","request_id":"r","plan":"p","bundle_id":"com.x.app","name":"Claude","state":"still-open","detail":"d"}"#
        guard case .ownerQuit(let e) = try EngineEvent.decode(line: Data(q.utf8)) else { Issue.record("not owner_quit"); return }
        #expect(e.plan == "p" && e.bundleID == "com.x.app" && e.state == "still-open" && e.detail == "d")
        let r = #"{"type":"owner_reopen","request_id":"r","plan":"p","bundle_id":"com.x.app","name":"Claude","state":"opened"}"#
        guard case .ownerReopen(let o) = try EngineEvent.decode(line: Data(r.utf8)) else { Issue.record("not owner_reopen"); return }
        #expect(o.state == "opened" && o.detail.isEmpty)
        #expect(!EngineEvent.ownerQuit(e).isTerminal && !EngineEvent.ownerReopen(o).isTerminal)
    }

    @Test func requestsOmitQuitOwnersWhenEmpty() throws {
        func obj(_ r: EngineRequest) throws -> [String: Any] {
            try #require(try JSONSerialization.jsonObject(with: r.encoded(id: "r")) as? [String: Any])
        }
        let four: [EngineRequest] = [
            .plan(session: "s", items: ["a"], confirmed: [:]),
            .execute(plan: "p", dryRun: true),
            .planApps(session: "s", items: ["a"], confirmed: [:], removal: .trash, quitApps: [], settingsApps: []),
            .executeApps(plan: "p", dryRun: true, removal: .trash, confirmedPermanent: nil, quitApps: [], settingsApps: []),
        ]
        for r in four {
            #expect(try obj(.withOwners(r, quitOwners: []))["quit_owners"] == nil, "\(r.type) without owners")
            let with = try obj(.withOwners(r, quitOwners: ["com.x.app"]))
            #expect(with["quit_owners"] as? [String] == ["com.x.app"], "\(r.type) with owners")
            #expect(with["type"] as? String == r.type)
        }
    }
}
