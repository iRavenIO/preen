import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

private final class OnFilter: FilterService, @unchecked Sendable {
    var isBundled = true
    var inApplications = true
    var config: FilterConfig = .on
    func installed() async -> MonitorInstall { .enabled(build: "1") }
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome { .done }
    func deactivate() async throws -> MonitorOutcome { .done }
    func configuration() async -> FilterConfig { config }
    func enable() async throws {}
    func disable() async throws {}
    func changes() -> AsyncStream<Void> { AsyncStream { $0.finish() } }
}

private struct Yes: OwnerCheck {
    func confirm(reason: String) async -> OwnerCheckResult { .approved }
}

/// The question panel and the switch of strict mode, drawn off screen: no panel of the app, nothing read from the Mac.
@Suite(.serialized) @MainActor
struct StrictScreenTests {
    private let recorder = FrameRecorder()
    private func draw(_ name: String, _ view: some View, height: CGFloat, width: CGFloat = 400) async throws {
        _ = NSApplication.shared
        for dark in [false, true] {
            let size = NSSize(width: width, height: height)
            let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                             styleMask: [.borderless], backing: .buffered, defer: false)
            w.isReleasedWhenClosed = false
            defer { w.close() }
            w.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
            let host = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
                .environment(\.renderNow, Recorded.now).recordingStill(recorder)
                .preferredColorScheme(dark ? .dark : .light))
            w.contentView = host
            w.orderFrontRegardless()
            host.layoutSubtreeIfNeeded()
            try await Task.sleep(for: .milliseconds(350))
            let rep = try #require(host.bitmapImageRepForCachingDisplay(in: host.bounds))
            host.cacheDisplay(in: host.bounds, to: rep)
            let png = try #require(rep.representation(using: .png, properties: [:]))
            try ScreenPictures.write("strict-\(name)", dark ? .dark : .light, png)
        }
    }

    private func panel(_ ask: FwAsk, always: Bool = false, line: String? = nil) -> StrictAskPanelView {
        StrictAskPanelView(ask: ask, fraction: 0.7, secondsLeft: 42, always: always, line: line,
                           setAlways: { _ in }, answer: { _ in })
    }

    @Test func thePanel() async throws {
        let q = FwAsk(id: 1, name: "Mail", bundleID: "com.example.mail", team: "ABCDE12345", host: "mail.example",
                      address: "192.0.2.1", countryName: "Germany", canAlways: true)
        try await draw("panel", panel(q), height: 300)
        #expect(recorder.marks["strict-panel"] == "Mail wants to connect|to mail.example (Germany)|")
        #expect(recorder.marks["strict-answer-line"] == "Your answer holds until Mail quits.")
        #expect(recorder.marks["strict-always"] == "off" && recorder.marks["strict-unknown"] == nil)
        let allow = try #require(recorder.frames["strict-allow"]), block = try #require(recorder.frames["strict-block"])
        #expect(block.maxX <= allow.minX)

        try await draw("panel-always", panel(q, always: true, line: OwnerText.notApproved), height: 320)
        #expect(recorder.marks["strict-answer-line"] == "Your answer becomes a firewall rule." && recorder.marks["strict-always"] == "on")
    }

    @Test func theIncomingPanelSaysHowManyWait() async throws {
        let q = FwAsk(id: 3, name: "Sync Server", bundleID: "com.example.sync", team: "ABCDE12345", address: "203.0.113.7",
                      port: 8443, countryName: "Germany", canAlways: true, direction: "in")
        let view = StrictAskPanelView(ask: q, fraction: 0.6, secondsLeft: 36, more: 2, setAlways: { _ in }, answer: { _ in })
        try await draw("panel-in-more", view, height: 300)
        #expect(recorder.marks["strict-panel"]
            == "Sync Server wants to accept a connection|from 203.0.113.7 (Germany)|on port 8443")
        #expect(recorder.marks["strict-more"] == "2 more apps wait.")
    }

    @Test func thePanelWithAHostileNameStaysInBounds() async throws {
        let long = String(repeating: "Very Long Name ", count: 300)
        let q = FwAsk(id: 2, name: long + "\u{202E}", host: String(repeating: "a", count: 250) + ".example", port: 8443)
        let size = NSHostingView(rootView: panel(q).fixedSize()).fittingSize
        #expect(size.width == FirewallAskPanelView.width && size.height < 320, "\(size)")
        recorder.marks["strict-always"] = nil
        try await draw("panel-hostile", panel(q), height: 340)
        #expect(recorder.marks["strict-unknown"] == "shown" && recorder.marks["strict-always"] == nil)
    }

    private func row(strict: Bool?, filterOn: Bool = true, firewallOn: Bool = true) async throws -> (FilterRowView, FirewallModel) {
        let e = ScreenEngine()
        e.script("fw_list", [.event(.fwState(FwState(enabled: firewallOn, strict: strict)))])
        let service = OnFilter()
        if !filterOn { service.config = .off }
        let filter = FilterModel(service: service, ownerCheck: Yes(), helper: { .ready },
                                 answer: { .filter(FwFilter(connected: true)) }, appBuild: "1", limits: StillTicker())
        await filter.refresh()
        let fw = FirewallModel(client: e, ownerCheck: Yes())
        await fw.load()
        return (FilterRowView(filter: filter, hasAppRules: false, firewall: fw), fw)
    }

    @Test func theSwitch() async throws {
        let cases: [(String, Bool, Bool, Bool, String)] = [
            ("row-on", true, true, true, "yes"), ("row-filter-off", true, false, true, "yes"),
            ("row-firewall-off", true, true, false, "yes"), ("row-off-no-filter", false, false, true, "no"),
        ]
        for (name, strict, filterOn, firewallOn, enabled) in cases {
            recorder.marks = [:]
            recorder.frames = [:]
            let (view, fw) = try await row(strict: strict, filterOn: filterOn, firewallOn: firewallOn)
            try await draw(name, view.padding(20), height: 220, width: 800)
            #expect(recorder.marks["strict-switch-on"] == (strict ? "on" : "off"), "\(name)")
            #expect(recorder.marks["strict-switch-enabled"] == enabled, "\(name)")
            #expect(recorder.marks["strict-lines"]
                == StrictText.lines(strict: strict, filterOn: filterOn, firewallOn: firewallOn).joined(separator: "|"), "\(name)")
            withExtendedLifetime(fw) {}
        }
    }

    @Test func anOlderHelperHasNoSwitch() async throws {
        let (view, _) = try await row(strict: nil)
        try await draw("row-older", view.padding(20), height: 220, width: 800)
        #expect(recorder.marks["strict-switch-on"] == nil && recorder.frames["strict-switch"] == nil)
    }

    @Test func theMenuSaysThatAQuestionWaits() async throws {
        let e = ScreenEngine()
        let (_, menu) = try await menuBarScene(e)
        defer { menu.panelDisappeared() }
        e.script("fw_list", [.event(.fwState(FwState(enabled: true, strict: true)))])
        e.script("fw_asks", [.event(.fwAsks(FwAsksEvent(asks: [FwAsk(id: 1, name: "Mail")])))])
        let fw = FirewallModel(client: e, ownerCheck: Yes())
        fw.filter = FilterModel(service: OnFilter(), ownerCheck: Yes(), helper: { .ready },
                                answer: { .filter(FwFilter(connected: true)) }, appBuild: "1", limits: StillTicker())
        let strict = StrictModel(client: e, firewall: { fw }, ticker: StillTicker())
        await strict.step()
        var shown = 0
        let actions = MenuBarActions(openWindow: {}, openSettings: {}, quit: {}, showQuestion: { shown += 1 })
        try await draw("menu", MenuBarPanel(model: menu, actions: actions, strict: strict), height: 700)
        #expect(recorder.marks["menu:question"] == "Mail waits for your answer")
        #expect(recorder.frames["menu:question-show"] != nil)
    }
}
