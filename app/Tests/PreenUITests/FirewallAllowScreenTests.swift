import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// "Allow…" on a card of "Blocked" and a timed allow in the rule list. The engine is a script: nothing is
/// read from the Mac and pf is never touched.
@Suite(.serialized) @MainActor
struct FirewallAllowScreenTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View, size: NSSize = NSSize(width: 1000, height: 1600)) async throws -> NSWindow {
        _ = NSApplication.shared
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

    private func page(_ fw: FirewallModel, _ net: NetworkModel) -> some View {
        ZStack { Backdrop(); FirewallView(model: fw, network: net) }
            .frame(width: ScreenPictures.page(NSSize(width: 1000, height: 1500)).width, height: 1500).environment(\.renderNow, Recorded.now).environment(\.staticRender, true)
    }

    @Test func testOpenBlockedCardOffersAllow() async throws {
        let (_, net, fw, _) = await FirewallBlockedCardsScenes.shown()
        defer { net.stop() }
        let groups = fw.blockedGroups(from: net)
        let safari = try #require(groups.first { $0.appKey == "com.apple.Safari" })
        let chat = try #require(groups.first { $0.destination == "198.51.100.99" })
        fw.toggleBlocked(safari.id)
        fw.toggleBlocked(chat.id)
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        let key = FirewallBlockedCardsScenes.safariKey
        try await waitFor("the open card") { recorder.frames["fw-blocked-allow:\(key)"] != nil }
        #expect(recorder.frames["fw-blocked-log:\(key)"] != nil, "beside Open Log…")
        #expect(recorder.frames["fw-blocked-allow:|198.51.100.99"] != nil, "an address can be allowed too")
        #expect(recorder.frames["fw-blocked-allow:com.apple.mail|example.org"] == nil, "a closed card has no button")
        #expect(!FirewallTimedAllow.canAllow(FwBlockedGroup(id: "x", appKey: "", appName: "", destination: "DE",
                                                             countries: [], count: 1, newest: Recorded.now, newestSeq: 1,
                                                             blockers: [], recent: [])),
                "not shown for a destination that is neither a host name nor an address")
        net.stop()
        try await snapshot("firewall-allow-01-open-card-allow", page(fw, net), tall: true)
    }

    @Test func testAllowSheetShowsSliderAndUntil() async throws {
        let (_, net, fw, e) = await FirewallBlockedCardsScenes.shown()
        defer { net.stop() }
        net.stop()
        let safari = try #require(fw.blockedGroups(from: net).first { $0.appKey == "com.apple.Safari" })
        fw.openAllow(safari)
        #expect(fw.allowing == safari)
        let w = try await host(FirewallView(model: fw, network: net), size: NSSize(width: 1000, height: 900))
        defer { w.close() }
        try await waitFor("the sheet") { recorder.marks["fw-allow-sheet"] != nil }
        let until = FirewallTimedAllow.untilLine(now: Recorded.now, stop: 0)
        #expect(recorder.marks["fw-allow-sheet"]
            == "Allow tracker.example?|Blocked by Ads and trackers: Trackers.|30 minutes|\(until)")
        #expect(recorder.marks["fw-allow-stop"] == "0", "the slider starts at 30 minutes")
        #expect(recorder.frames["fw-allow-slider"] != nil)
        #expect(recorder.frames["fw-allow-confirm"] != nil && recorder.frames["fw-allow-close"] != nil)
        if let slider = recorder.frames["fw-allow-slider"], let sheet = recorder.frames["fw-allow-confirm"] {
            #expect(slider.maxX <= sheet.maxX + 1, "the sheet does not run wide")
        }
        #expect(!e.requestTypes.contains("fw_change"), "opening the sheet changes nothing")
        try await snapshot("firewall-allow-02-allow-sheet", ZStack {
            Backdrop()
            FirewallAllowSheet(model: fw, group: safari, stop: 2) {}
        }
        .frame(width: ScreenPictures.page(NSSize(width: 1000, height: 700)).width, height: 700).environment(\.renderNow, Recorded.now).environment(\.staticRender, true))
    }

    @Test func testTimedRuleRowShowsAllowedUntil() async throws {
        let e = ScreenEngine()
        let end = Int64(Recorded.now.timeIntervalSince1970) + 3600
        let timed = FwRule(id: "t1", action: "allow", kind: "domain", value: "tracker.example", note: "Allowed for a while",
                           until: end)
        let gone = FwRule(id: "t0", action: "allow", kind: "domain", value: "old.example", until: end - 7200)
        let plain = FwRule(id: "r1", kind: "domain", value: "example.org")
        e.script("fw_list", [.event(.fwState(FwState(requestID: "x", enabled: true, active: true,
                                                     rules: [timed, gone, plain], lists: FirewallBlockedCardsScenes.lists)))])
        let fw = FirewallModel(client: e, ownerCheck: UIOwnerCheck(), lists: true, places: true)
        await fw.load()
        if !fw.isOpen("custom") { fw.toggleOpen("custom") }
        let w = try await host(FirewallView(model: fw))
        defer { w.close() }
        try await waitFor("the rule row") { recorder.marks["fw-rule-until:t1"] != nil }
        let words = FirewallTimedAllow.allowedUntil(timed, now: Recorded.now)
        #expect(words.hasPrefix("Allowed until "))
        #expect(recorder.marks["fw-rule-until:t1"] == words)
        #expect(recorder.frames["firewall-rule:t1"] == nil, "the end takes the switch's place")
        #expect(recorder.frames["firewall-remove:t1"] != nil, "it can be removed as any rule")
        #expect(recorder.frames["firewall-rule:r1"] != nil, "a plain rule keeps its switch")
        #expect(recorder.marks["fw-rule-row:t0"] == nil, "a rule whose time has passed is not shown")
        try await snapshot("firewall-allow-03-timed-rule-row", ZStack { Backdrop(); FirewallView(model: fw) }
            .frame(width: ScreenPictures.page(NSSize(width: 1000, height: 1100)).width, height: 1100).environment(\.renderNow, Recorded.now).environment(\.staticRender, true),
            tall: true)
    }
}
