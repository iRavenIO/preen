import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Overview as a page: the number and the button, the dry run, and every state at the
/// widths of the window.
@Suite(.serialized) @MainActor
struct OverviewPageScreenTests {
    private let recorder = FrameRecorder()

    private func host(_ app: AppModel, width: CGFloat, height: CGFloat = 900) async throws -> NSWindow {
        _ = NSApplication.shared
        _ = NSApplication.shared.perform(Selector(("accessibilitySetValue:forAttribute:")),
                                         with: true, with: "AXEnhancedUserInterface")
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: width, height: height),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: RootView(app: app, autoStart: false, staticRender: true)
            .frame(width: width, height: height).environment(\.renderNow, Recorded.now).recordingStill(recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        try await settle(w, recorder)
        return w
    }

    /// The buttons and ticks the screen reader finds, and whether each has a name.
    private func controls(_ node: Any, _ depth: Int = 0, into found: inout [String]) {
        guard depth < 40, let o = node as? NSObject else { return }
        func text(_ key: String) -> String {
            o.responds(to: Selector((key))) ? (o.value(forKey: key) as? String ?? "") : ""
        }
        let role = text("accessibilityRole")
        if role == "AXButton" || role == "AXCheckBox" {
            found.append(text("accessibilityLabel") + text("accessibilityTitle"))
        }
        guard o.responds(to: Selector(("accessibilityChildren"))) else { return }
        for c in o.value(forKey: "accessibilityChildren") as? [Any] ?? [] { controls(c, depth + 1, into: &found) }
    }

    private func dryDone() async -> (AppModel, OverviewModel) {
        let clock = TestClock()
        let (e, app, m) = await overviewScanned(clock: clock, developerMode: true)
        e.script("overview_execute", Recorded.ovDryRunSteps())
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        return (app, m)
    }

    private func realDone() async -> (AppModel, OverviewModel) {
        let clock = TestClock()
        let (_, app, m) = await overviewScanned(clock: clock)
        await m.clean()
        clock.advance(1)
        m.refreshArming()
        await m.confirmPlan()
        return (app, m)
    }

    /// The number on the page, the number in the button and the sum the plan is asked for are one.
    private func expectTheNumberIsTheSum(_ app: AppModel, _ m: OverviewModel, _ what: String) async throws {
        recorder.marks = [:]
        let w = try await host(app, width: 1200)
        defer { w.close() }
        let sum = m.selectedItems.reduce(Int64(0)) { $0 + $1.sizeOnDisk }
        #expect(recorder.marks["overview-hero"] == Format.size(sum), "\(what)")
        let label = try #require(recorder.marks["overview-main-label"])
        if sum > 0 { #expect(label.contains(Format.size(sum)), "\(what): \(label)") }
        #expect(label == m.mainButtonLabel)
    }

    @Test func theLargeNumberIsWhatTheButtonFrees() async throws {
        let (_, app, m) = await overviewScanned()
        try await expectTheNumberIsTheSum(app, m, "at the start")
        let before = m.selectedSize
        m.toggle(try #require(m.selectedItems.first))
        #expect(m.selectedSize < before)
        try await expectTheNumberIsTheSum(app, m, "a line unticked")
        m.toggleReady()
        m.toggleReady()
        m.toggleReady()
        try await expectTheNumberIsTheSum(app, m, "the card unticked")
        m.toggleStartup()
        try await expectTheNumberIsTheSum(app, m, "startup unticked")
        for item in m.selectedItems { m.toggle(item) }
        #expect(m.selectedSize == 0 && m.tickedRows.isEmpty && !m.canRun)
        try await expectTheNumberIsTheSum(app, m, "nothing ticked")
        #expect(recorder.marks["overview-hero-sentence"]?.hasPrefix("Nothing is selected") == true)
    }

    @Test func aDryRunOffersTheRealOneBehindTheQuestion() async throws {
        let (app, m) = await dryDone()
        guard case .done(let r) = m.state else { Issue.record("not done: \(m.state)"); return }
        #expect(r.dryRun && OverviewText.doneLines(r).contains("Dry run: nothing was removed."))
        let label = try #require(m.realRunLabel)
        #expect(label.hasPrefix("Clean ") && label.hasSuffix("\u{2026}"), "\(label)")
        try await snapshot("overview-10-dry-done", window(app), tall: true)
        await m.cleanForReal()
        guard case .confirm(let c) = m.state else { Issue.record("no question: \(m.state)"); return }
        #expect(!c.dry && !m.dryRun)
        m.backFromConfirm()
        #expect(m.dryRun && m.state == .summary)
        #expect(m.mainButtonLabel.hasPrefix("Dry Run "))
        try await snapshot("overview-11-summary-dry", window(app), tall: true)
    }

    @Test func aRealRunOffersNoSecondOne() async {
        let (_, m) = await realDone()
        #expect(m.realRunLabel == nil)
    }

    @Test func theCardsStandInOneColumnUnderNineHundred() async throws {
        let (_, app, _) = await overviewScanned()
        for (width, columns) in [(CGFloat(760), 1), (899, 1), (900, 2), (1200, 2), (1600, 2)] {
            recorder.frames = [:]
            let w = try await host(app, width: width)
            defer { w.close() }
            let cards = recorder.frames.filter { $0.key.hasPrefix("overview-card:") }.values
            #expect(Set(cards.map { $0.minX.rounded() }).count == columns, "at \(width)")
        }
    }

    @Test func nothingIsWiderThanTheWindowAndEveryControlHasAName() async throws {
        let (_, summary, _) = await overviewScanned(developerMode: true)
        let (start, _) = await overviewWindow(ScreenEngine())
        let (done, _) = await realDone()
        let (dry, _) = await dryDone()
        for (app, name) in [(start, "start"), (summary, "summary"), (done, "done"), (dry, "dry done")] {
            for width in [Metrics.minWidth, 1600] {
                recorder.frames = [:]
                let w = try await host(app, width: width)
                defer { w.close() }
                for (key, f) in recorder.frames where key.hasPrefix("overview-") {
                    #expect(f.minX >= 0 && f.maxX <= width + 1, "\(name) \(key) at \(width): \(f)")
                }
                var found: [String] = []
                let content = try #require(w.contentView)
                for _ in 0..<100 where found.isEmpty {
                    try await Task.sleep(for: .milliseconds(10))
                    controls(content, into: &found)
                }
                #expect(!found.isEmpty && !found.contains(""), "\(name) at \(width): \(found)")
            }
        }
    }

    @Test func theMainButtonIsWholeAt760AfterADryRun() async throws {
        let (app, _) = await dryDone()
        let w = try await host(app, width: Metrics.minWidth, height: Metrics.minHeight)
        defer { w.close() }
        let f = try #require(recorder.frames["overview-clean-for-real"])
        let log = try #require(recorder.frames["overview-show-log"])
        #expect(log.width > 50 && log.height < 60 && log.maxX < f.minX, "\(log)")
        #expect(f.minX >= Metrics.railWidth && f.maxX <= Metrics.minWidth - Metrics.pageEdge + 1 && f.maxY <= Metrics.minHeight)
    }

    @Test func picturesAtTheWidths() async throws {
        guard ScreenPictures.folder != nil else { return }
        let (_, summary, _) = await overviewScanned()
        let (start, _) = await overviewWindow(ScreenEngine())
        let (done, _) = await realDone()
        let (dry, _) = await dryDone()
        for width in [CGFloat(760), 1200] {
            for (name, app) in [("start", start), ("summary", summary), ("done", done), ("dry-done", dry)] {
                try ScreenPictures.keep("page-\(name)-\(Int(width))",
                                        view: window(app).frame(width: width, height: width == 760 ? 900 : 1000))
            }
        }
    }
}
