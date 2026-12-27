import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The ask panel's content. Drawn off screen: no panel of the app, nothing read from the Mac.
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
        try await waitUntil(what) { cond() }
    }

    /// Drawn in a window of its own look, so that the panel is opaque: `ImageRenderer` draws it dimmed.
    private func picture(_ name: String, _ view: some View, height: CGFloat) async throws {
        guard ScreenPictures.folder != nil else { return }
        for look in ScreenPictures.Look.allCases {
            let size = NSSize(width: 400, height: height)
            let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                             styleMask: [.borderless], backing: .buffered, defer: false)
            w.isReleasedWhenClosed = false
            w.appearance = NSAppearance(named: look.appearance)
            let host = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
                .environment(\.renderNow, Recorded.now).recordingStill(FrameRecorder())
                .preferredColorScheme(look.scheme))
            w.contentView = host
            w.orderFrontRegardless()
            defer { w.close() }
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(350))
            let rep = try #require(host.bitmapImageRepForCachingDisplay(in: host.bounds))
            host.cacheDisplay(in: host.bounds, to: rep)
            try ScreenPictures.write(name, look, try #require(rep.representation(using: .png, properties: [:])))
        }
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
        #expect(recorder.marks["fw-ask-app"] == "Safari tried to open it.")
        var unknown = card
        unknown.group.appKey = ""
        #expect(unknown.asker == "Preen does not know which app.")
        #expect(recorder.frames["fw-ask-allow"] != nil && recorder.frames["fw-ask-deny"] != nil
            && recorder.frames["fw-ask-stop"] != nil)
        if let allow = recorder.frames["fw-ask-allow"], let deny = recorder.frames["fw-ask-deny"] {
            #expect(deny.maxX <= allow.minX, "Deny, then Allow")
        }
        try await picture("firewall-ask-panel-01-ask-panel", view, height: 300)
    }

    @Test func testAskPanelWithRefusal() async throws {
        let words = OwnerCheckResult.cancelled.line ?? OwnerText.notApproved
        let view = FirewallAskPanelView(card: card, fraction: 1, refusal: words, stop: 2, allow: { _ in }, deny: {})
        let w = try await host(view)
        defer { w.close() }
        try await waitFor("the refusal") { recorder.marks["fw-ask-refusal"] != nil }
        #expect(recorder.marks["fw-ask-refusal"] == words)
        #expect(recorder.marks["fw-ask-panel"] == "bet.example was blocked|Blocked by Content: Gambling.|2 hours")
        try await picture("firewall-ask-panel-02-ask-panel-refusal", view, height: 320)
    }
}
