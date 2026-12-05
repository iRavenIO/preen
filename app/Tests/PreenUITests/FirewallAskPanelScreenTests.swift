import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The ask panel's content (brief L3, design 22). Drawn off screen: no panel of the app, nothing read from the Mac.
@Suite(.serialized) @MainActor
struct FirewallAskPanelScreenTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View) async throws -> NSWindow {
        _ = NSApplication.shared
        let size = NSSize(width: 400, height: 400)
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, recorder).preferredColorScheme(.dark))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        return w
    }

    private func waitFor(_ what: String, _ cond: () -> Bool) async throws {
        for _ in 0..<80 { if cond() { return }; try await Task.sleep(for: .milliseconds(50)) }
        Issue.record("timed out waiting for \(what)")
    }

    private var card: FwAskCard {
        let g = FwBlockedGroup(id: "com.apple.Safari\u{1F}bet.example", appKey: "com.apple.Safari", appName: "Safari",
                               appPath: "/Applications/Safari.app", destination: "bet.example", countries: [], count: 1,
                               newest: Recorded.now, newestSeq: 1, blockers: ["list:gambling"], recent: [])
        return FwAskCard(id: g.id, group: g, title: "bet.example was blocked", by: "Blocked by Content: Gambling.")
    }

    @Test func testAskPanelRenders() async throws {
        let view = FirewallAskPanelView(card: card, fraction: 0.6, allow: { _ in }, deny: {})
        let w = try await host(view)
        defer { w.close() }
        try await waitFor("the panel") { recorder.marks["fw-ask-panel"] != nil }
        #expect(recorder.marks["fw-ask-panel"] == "bet.example was blocked|Blocked by Content: Gambling.|30 minutes")
        #expect(recorder.marks["fw-ask-refusal"] == nil)
        #expect(recorder.frames["fw-ask-allow"] != nil && recorder.frames["fw-ask-deny"] != nil
            && recorder.frames["fw-ask-stop"] != nil)
        if let allow = recorder.frames["fw-ask-allow"], let deny = recorder.frames["fw-ask-deny"] {
            #expect(deny.maxX <= allow.minX, "Deny, then Allow")
        }
        try await snapshot("l3-01-ask-panel", ZStack { Backdrop(); view }.frame(width: 400, height: 300))
    }

    @Test func testAskPanelWithRefusal() async throws {
        let words = OwnerCheckResult.cancelled.line ?? "Not approved."
        let view = FirewallAskPanelView(card: card, fraction: 1, refusal: words, stop: 2, allow: { _ in }, deny: {})
        let w = try await host(view)
        defer { w.close() }
        try await waitFor("the refusal") { recorder.marks["fw-ask-refusal"] != nil }
        #expect(recorder.marks["fw-ask-refusal"] == words)
        #expect(recorder.marks["fw-ask-panel"] == "bet.example was blocked|Blocked by Content: Gambling.|2 hours")
        try await snapshot("l3-02-ask-panel-refusal", ZStack { Backdrop(); view }.frame(width: 400, height: 320))
    }
}
