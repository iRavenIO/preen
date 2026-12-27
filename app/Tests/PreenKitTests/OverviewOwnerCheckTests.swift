import Foundation
import Testing
@testable import PreenKit

// The Overview's real run asks the owner check when its plan holds a startup row the helper acts on.

private func execCount(_ e: ScriptedEngine) -> Int { e.requests.filter { $0.type == "execute" }.count }

/// The recorded scan, with every row of its startup list made into a row of the helper when `root` is set.
@MainActor
private func ovOwnerScene(root: Bool, _ result: OwnerCheckResult) async throws
    -> (OverviewModel, ScriptedEngine, Clock, FakeOwnerCheck, [PlanStartupRow]) {
    var rec = try ovRecording("with-rows")
    if root {
        rec.events["2"] = (rec.events["2"] ?? []).map { ev in
            guard case .scanDone(var d) = ev, var list = d.overview?.startup else { return ev }
            list.rows = list.rows.map { r in
                var r = r
                r.kind = "daemon"; r.scope = "system"; r.by = "administrator"; r.change = "administrator"
                r.actions = ["disable", "remove"]; r.whyNot = ""; r.locks = []
                return r
            }
            d.overview?.startup = list
            return .scanDone(d)
        }
    }
    let e = ScriptedEngine()
    ovScript(e, rec)
    let clock = Clock()
    let m = ovModel(e, rec: rec, clock: clock)
    let check = FakeOwnerCheck(result, probe: { execCount(e) })
    m.ownerCheck = check
    await m.scan()
    let rows = m.tickedRows.map { PlanStartupRow(snapshot: ovSnapshot, row: $0.id, label: "l\($0.id)", name: "n\($0.id)", program: "/x/\($0.id)") }
    e.scriptEach("plan", [[.event(.planReady(PlanReadyEvent(requestID: "x", plan: ovPlanID,
        accepted: [1, 2, 3, 4].map { AcceptedBody(item: ovItem($0), action: "delete") },
        startup: PlanStartupBody(accepted: rows), expiresInSeconds: 900)))]])
    return (m, e, clock, check, rows)
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct OverviewOwnerCheckTests {
    @Test func aRealRunWithARowOfTheHelperWaitsForTheCheck() async throws {
        let (m, e, clock, check, rows) = try await ovOwnerScene(root: true, .approved)
        #expect(!rows.isEmpty, "the recording has rows to remove")
        await m.clean()
        clock.advance(1); m.refreshArming()
        await m.confirmPlan()
        #expect(check.asked == 1 && check.probes == [0], "the check came before the execute")
        #expect(check.reasons.first?.hasSuffix("as administrator") == true)
        #expect(execCount(e) == 1)
    }

    @Test func aRefusalSendsNothingAndGoesBackToTheSummary() async throws {
        for (result, line) in [(OwnerCheckResult.refused, "Not approved. Nothing changed."),
                               (.unavailable, "This Mac has no login password, so Preen cannot confirm it is you.")] {
            let (m, e, clock, check, _) = try await ovOwnerScene(root: true, result)
            await m.clean()
            clock.advance(1); m.refreshArming()
            await m.confirmPlan()
            #expect(check.asked == 1 && execCount(e) == 0)
            #expect(m.state == .summary && m.notice == line)
        }
    }

    @Test func aRowOfThePersonIsSentWithNoCheck() async throws {
        let (m, e, clock, check, rows) = try await ovOwnerScene(root: false, .refused)
        #expect(!rows.isEmpty)
        await m.clean()
        clock.advance(1); m.refreshArming()
        await m.confirmPlan()
        #expect(check.asked == 0 && execCount(e) == 1)
    }
}
