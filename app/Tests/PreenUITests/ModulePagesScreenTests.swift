import AppKit
import SwiftUI
import Testing
import PreenKit
@testable import PreenUI

/// The pages of groups: results, review and the report, narrow and wide.
@Suite(.serialized) @MainActor
struct ModulePagesScreenTests {
    private let recorder = FrameRecorder()

    private func scanned() async -> (AppModel, ModuleModel, ScreenEngine) {
        let e = ScreenEngine()
        e.script("scan", Recorded.scanSteps())
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        await app.modules[0].scan()
        return (app, app.modules[0], e)
    }

    private func host(_ app: AppModel, width: CGFloat, height: CGFloat = 900) async throws -> NSWindow {
        _ = NSApplication.shared
        recorder.frames = [:]; recorder.marks = [:]
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: width, height: height),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: RootView(app: app, autoStart: false, staticRender: true)
            .frame(width: width, height: height)
            .environment(\.renderNow, Recorded.now).recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    private func nothingWider(than width: CGFloat, _ what: String) {
        #expect(!recorder.frames.isEmpty, "\(what): nothing recorded")
        for (name, f) in recorder.frames {
            #expect(f.minX >= -0.5 && f.maxX <= width + 0.5, "\(what) at \(width): \(name) \(f)")
        }
    }

    @Test func theBarOfACardShowsWhatIsTicked() async throws {
        let (_, m, _) = await scanned()
        let row = try #require(m.groupRows.first { $0.state == .ok && $0.selectedSize > 0 })
        #expect(ResultsView.tickedShare(row) == min(1, Double(row.selectedSize) / Double(row.size)))
        m.toggleGroup(row.id)
        try #require(row.tick == .on)
        let off = try #require(m.groupRows.first { $0.id == row.id })
        #expect(ResultsView.tickedShare(off) == 0)
    }

    @Test func theCountsStandInOneRowOrTwoByTwo() {
        #expect(CountRow.columns(4, width: 4 * CountRow.minimum + 3 * Gap.m) == 4)
        #expect(CountRow.columns(4, width: 4 * CountRow.minimum + 3 * Gap.m - 1) == 2)
        #expect(CountRow.columns(5, width: 628) == 2)
        #expect(CountRow.columns(1, width: 40) == 1)
    }

    @Test func resultsAndReviewFitAtBothWidths() async throws {
        for width in [Metrics.minWidth, 1600] {
            let (app, m, _) = await scanned()
            var w = try await host(app, width: width)
            nothingWider(than: width, "results")
            #expect(recorder.frames["main-button"] != nil)
            w.close()
            m.openReview(group: "user-caches")
            w = try await host(app, width: width)
            defer { w.close() }
            nothingWider(than: width, "review")
            #expect((recorder.marks["review-groups"] == "choice") == (width < Metrics.railBelow), "at \(width)")
            // Search stands at the right of the sort, in the same row.
            let search = try #require(recorder.frames["review-search"])
            let sort = try #require(recorder.frames["sort-by"])
            #expect(search.minX > sort.maxX && abs(search.midY - sort.midY) < 2)
        }
    }

    @Test func aDryRunOffersTheRealOne() async throws {
        let (app, m, e) = await scanned()
        #expect(m.setDryRun(true))
        e.script("plan", [.event(.planReady(PlanReadyEvent(requestID: "x", plan: "p1",
            accepted: ["a1", "a2", "a3", "a4", "l1", "l2", "d1"].map { AcceptedBody(item: $0, action: "delete") },
            rejected: [])))])
        e.script("execute", [Recorded.result("a1", "deleted", mb: 1, dry: true),
                             .event(.runDone(RunDoneEvent(requestID: "x",
                                 summary: SummaryBody(deleted: 1, trashed: 0, skipped: 0, failed: 0, freedBytes: 1_000_000,
                                                      trashedBytes: 0, dryRun: true))))])
        await m.clean()
        await m.confirmClean()
        try await waitUntil("done") { if case .done = m.state { true } else { false } }
        for width in [Metrics.minWidth, 1600] {
            let w = try await host(app, width: width)
            defer { w.close() }
            nothingWider(than: width, "done")
            let real = try #require(recorder.frames["done-real-run"], "no offer at \(width)")
            #expect(recorder.frames["done-done"]!.maxX < real.minX)
        }
    }
}
