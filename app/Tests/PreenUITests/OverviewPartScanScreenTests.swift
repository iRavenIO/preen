import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Overview's summary while a part of it is scanned again, in a real (off-screen) window. The engine is a
/// script, so nothing is scanned or removed on the Mac that runs the tests.
@Suite(.serialized) @MainActor
struct OverviewPartScanScreenTests {
    private let recorder = FrameRecorder()

    private func host<V: View>(_ view: V, size: NSSize = NSSize(width: 1000, height: 1700)) async throws -> NSWindow {
        _ = NSApplication.shared
        let rec = recorder
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        let hv = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, rec).preferredColorScheme(.dark))
        w.contentView = hv
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        return w
    }

    private func frame(_ name: String) -> CGRect? { recorder.frames[name] }

    /// The recorded scan as the answer to a scan of a part, with a new session and the cleanup step not done.
    private func failedCleanupAnswer() -> [ScreenEngine.Step] {
        Recorded.ovScanSteps().map { s in
            guard case .event(let ev) = s else { return s }
            switch ev {
            case .step(var e) where e.body.step == "cleanup" && e.body.state == "done":
                e.body.state = "failed"
                return .event(.step(e))
            case .scanDone(var d):
                d.session = "s2"
                if var ov = d.overview {
                    for i in ov.steps.indices where ov.steps[i].step == "cleanup" { ov.steps[i].state = "failed" }
                    d.overview = ov
                }
                return .event(.scanDone(d))
            default:
                return s
            }
        }
    }

    @Test func partScanShowsSpinnerOnItsCard() async throws {
        let (e, app, m) = await overviewScanned()
        m.supportsPartScan = true
        e.scriptEach("overview_scan", [[.hold]])
        let t = Task { await m.scanPart(["cleanup"]) }
        try await waitUntil("the scan of a part") { !m.partScanning.isEmpty }
        let w = try await host(OverviewView(app: app, model: m)); defer { w.close() }
        #expect(m.state == .summary)
        #expect(frame("overview-checking:ready") != nil, "the ready card has no spinner")
        #expect(frame("overview-checking-again") != nil, "the quiet line under the button is missing")
        #expect(frame("overview-checking:apps") == nil)
        #expect(!m.canRun)
        e.finishHeld()
        await t.value
        // The scan ended with no result: the old one stays and the spinner goes.
        #expect(m.partScanning.isEmpty && m.moduleSession?.id == "s1" && m.canRun)
    }

    @Test func partNotCheckedLineIsQuiet() async throws {
        let (e, app, m) = await overviewScanned()
        m.supportsPartScan = true
        e.scriptEach("overview_scan", [failedCleanupAnswer()])
        await m.scanPart(["cleanup"])
        #expect(m.moduleSession?.id == "s2" && m.partNotChecked == ["cleanup"])
        let w = try await host(OverviewView(app: app, model: m)); defer { w.close() }
        #expect(frame("overview-not-checked:ready") != nil, "the quiet line is missing")
        #expect(frame("overview-not-checked:apps") == nil)
        // A quiet line, not a warning: the card keeps its normal look and its figures.
        let ready = try #require(m.cards.first { $0.kind == .ready })
        #expect(ready.state == .normal)
    }
}
