import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Firewall screen and the Block sheet of the Network screen. The engine is a script: nothing is read or changed,
/// and pf is never touched.
@MainActor
enum FirewallScenes {
    static let rules: [FwRule] = [
        FwRule(id: "a1", kind: "app", value: "", app: FwApp(bundleID: "com.example.Chat", name: "Chat"),
               enforced: false, reason: "Needs the network filter. Turn it on in the Firewall screen."),
        FwRule(id: "c1", kind: "country", value: "KP"),
        FwRule(id: "h1", action: "allow", kind: "host", value: "api.example.org", direction: "both", note: "work"),
        FwRule(id: "d1", kind: "domain", value: "tracker.example"),
        FwRule(id: "d2", kind: "domain", value: "ads.example"),
        FwRule(id: "r1", kind: "range", value: "203.0.113.0/24", direction: "in"),
    ]

    static func state(enabled: Bool = true, rules: [FwRule] = rules, error: String? = nil) -> FwState {
        FwState(requestID: "x", enabled: enabled, active: enabled && error == nil, rules: rules,
                lists: [FwList(id: "trackers", on: true), FwList(id: "malware", on: false)], error: error)
    }

    static func app(_ e: ScreenEngine, firewall: Bool = true) async -> AppModel {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")
        ], capabilities: ["memory", "startup", "network"] + (firewall ? ["firewall"] : []))
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        return app
    }

    /// The app on the Firewall screen with its state read.
    static func shown(_ s: FwState) async -> (AppModel, FirewallModel) {
        let e = ScreenEngine()
        e.script("fw_list", [.event(.fwState(s))])
        let app = await app(e)
        app.selectedModuleID = AppModel.firewallID
        let m = app.firewall!
        await m.load()
        return (app, m)
    }
}

private final class WidthProbes: @unchecked Sendable {
    private let lock = NSLock()
    private var items: [(CGFloat, CGFloat)] = []
    func add(_ viewport: CGFloat, _ content: CGFloat) { lock.withLock { items.append((viewport, content)) } }
    var all: [(CGFloat, CGFloat)] { lock.withLock { items } }
}

@Suite(.serialized) @MainActor
struct FirewallScreenTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View, size: NSSize = NSSize(width: 1000, height: 1200)) async throws -> NSWindow {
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

    @Test func showsGroupsInOrder() async throws {
        let (app, m) = await FirewallScenes.shown(FirewallScenes.state())
        if !m.isOpen("custom") { m.toggleOpen("custom") }
        if !m.isOpen("ads") { m.toggleOpen("ads") }
        let w = try await host(FirewallView(model: m))
        defer { w.close() }
        try await waitFor("the rules under Custom") { recorder.marks["fw-custom"] != nil }
        #expect(recorder.marks["fw-custom"] == "rule:d1|rule:d2|rule:h1|rule:r1|rule:c1|rule:a1",
                "the rules in the order of their kinds")
        #expect(recorder.marks["fw-error"] == nil, "no warning look without an error")
        #expect(recorder.frames["firewall-remove:d1"] != nil && recorder.frames["firewall-list:trackers"] != nil)
        try await snapshot("firewall-01-rules", window(app), tall: true)
    }

    @Test func reasonLineIsQuiet() async throws {
        let (_, m) = await FirewallScenes.shown(FirewallScenes.state())
        if !m.isOpen("custom") { m.toggleOpen("custom") }
        let w = try await host(FirewallView(model: m))
        defer { w.close() }
        try await waitFor("the reason") { recorder.marks["fw-reason:a1"] != nil }
        #expect(recorder.marks["fw-reason:a1"] == "quiet")
        #expect(recorder.marks["fw-reason:d1"] == nil, "a rule pf carries out has no reason line")
        #expect(recorder.marks["fw-error"] == nil)
    }

    @Test func errorHasTheWarningLook() async throws {
        let (app, m) = await FirewallScenes.shown(FirewallScenes.state(error: "pfctl: cannot load the rules"))
        let w = try await host(FirewallView(model: m))
        defer { w.close() }
        try await waitFor("the error") { recorder.marks["fw-error"] != nil }
        #expect(recorder.marks["fw-error"] == "warning")
        #expect(FirewallText.status(m.current!) == nil, "the status line gives way to the error")
        #expect(recorder.marks["fw-error-words"] == "The firewall is not blocking. Its rules could not be loaded.")
        #expect(recorder.marks["fw-error-detail"] == nil, "the words of pf are for a developer")
        #expect(recorder.frames["firewall-load-again"] != nil)
        let still = FwState(requestID: "x", enabled: true, active: true, rules: [], error: "pfctl: no")
        #expect(!FirewallText.errorLine(still).contains("not blocking"), "rules from before still hold")
        let d = try await host(FirewallView(model: m, developer: true)); defer { d.close() }
        try await waitFor("the words of pf") { recorder.marks["fw-error-detail"] == "pfctl: cannot load the rules" }
        try await snapshot("firewall-02-error", window(app))
    }

    @Test func noHelperLine() async throws {
        let e = ScreenEngine()
        e.script("fw_list", [.event(.error(ErrorEvent(requestID: "x", code: "fw-no-helper",
                                                       message: "The firewall needs Preen's helper. Switch it on in Settings.")))])
        let app = await FirewallScenes.app(e)
        app.selectedModuleID = AppModel.firewallID
        let m = app.firewall!
        await m.load()
        #expect(m.state == .noHelper)
        let w = try await host(FirewallView(model: m))
        defer { w.close() }
        try await waitFor("the no-helper line") { recorder.marks["fw-no-helper"] != nil }
        #expect(recorder.marks["fw-no-helper"] == "shown")
        #expect(recorder.frames["firewall-open-settings"] != nil)
        #expect(recorder.marks["fw-no-helper-words"] == "The firewall needs Preen's helper.")
        #expect(recorder.marks["fw-error"] == nil, "no helper is an empty page, not a warning")
        try await snapshot("firewall-03-no-helper", window(app))
    }

    @Test func sidebarRowOnlyWithCapability() async throws {
        let with = await FirewallScenes.app(ScreenEngine())
        let order = with.sidebarOrder
        let n = try #require(order.firstIndex(of: AppModel.networkID))
        #expect(order.firstIndex(of: AppModel.firewallID) == n + 1, "Firewall comes right after Network: \(order)")
        #expect(with.hasFirewall)
        #expect(with.selectFirewall() && with.firewallSelected)
        #expect(!with.screenIsScanning(AppModel.firewallID), "the Firewall screen never blocks the sidebar")

        let without = await FirewallScenes.app(ScreenEngine(), firewall: false)
        #expect(!without.sidebarOrder.contains(AppModel.firewallID))
        #expect(!without.hasFirewall && without.firewall == nil)
        #expect(!without.selectFirewall())
    }

    @Test func blockSheetChoices() async throws {
        let (app, m) = await FirewallScenes.shown(FirewallScenes.state(enabled: false))
        let group = NetGroup(key: "com.apple.Safari", name: "Safari", bundleID: "com.apple.Safari", rows: NetworkScenes.rows)
        let line = try #require(group.lines.first { $0.host == "www.example.org" })
        let choices = FirewallMath.choices(for: line, in: group)
        let w = try await host(FirewallBlockSheet(model: m, choices: choices) { _ in })
        defer { w.close() }
        try await waitFor("the choices") { recorder.marks["fw-block-choices"] != nil }
        #expect(recorder.marks["fw-block-choices"] == "host|domain|ip|range|country")
        #expect(recorder.marks["fw-block-picked"] == "host", "the first choice is picked")
        #expect(recorder.frames["firewall-block-confirm"] != nil && recorder.frames["firewall-block-cancel"] != nil)
        _ = app
        try await snapshot("firewall-04-block-sheet", ZStack { Backdrop(); FirewallBlockSheet(model: m, choices: choices) { _ in } }
            .environment(\.renderNow, Recorded.now))
    }

    @Test func blockSheetForOneApp() async throws {
        var s = FirewallScenes.state()
        let group = NetGroup(key: "com.apple.Safari", name: "Safari", bundleID: "com.apple.Safari", rows: NetworkScenes.rows)
        let line = try #require(group.lines.first { $0.host == "www.example.org" })
        let choices = FirewallMath.choices(for: line, in: group), app = FirewallMath.app(of: group)

        // Without the network filter there is no such choice.
        let (kept, without) = await FirewallScenes.shown(s)
        let w = try await host(FirewallBlockSheet(model: without, choices: choices, app: app) { _ in })
        try await waitFor("the choices") { recorder.marks["fw-block-choices"] != nil }
        #expect(recorder.marks["fw-block-choices"] == "host|domain|ip|range|country" && recorder.marks["fw-block-scope"] == nil)
        w.close()
        _ = kept

        s.filter = FwFilter(connected: true)
        let engine = ScreenEngine()
        engine.script("fw_list", [.event(.fwState(s))])
        let keptToo = await FirewallScenes.app(engine)
        let with = try #require(keptToo.firewall)
        await with.load()
        let sheet = FirewallBlockSheet(model: with, choices: choices, app: app, onlyApp: true) { _ in }
        let w2 = try await host(sheet)
        defer { w2.close() }
        try await waitFor("the scope") { recorder.marks["fw-block-scope"] == "com.apple.Safari" }
        #expect(recorder.marks["fw-block-choices"] == "host|domain|ip|range")
        #expect(recorder.marks["fw-block-gone"] == nil && sheet.canSubmit)
        _ = keptToo
        try await snapshot("firewall-04b-block-sheet-one-app", ZStack { Backdrop(); sheet }.environment(\.renderNow, Recorded.now))

        // Security negative: the filter stops while the sheet is open. "Only" never turns into every app.
        s.filter = FwFilter(connected: false, state: .off)
        engine.script("fw_list", [.event(.fwState(s))])
        // The picture started a read of its own, and a read is not begun while another goes on.
        for _ in 0..<40 where with.current?.canLimitToApp == true {
            await with.load()
            try await Task.sleep(for: .milliseconds(50))
        }
        try await waitFor("the words") { recorder.marks["fw-block-gone"] == "shown" }
        #expect(recorder.marks["fw-block-scope"] == "com.apple.Safari" && recorder.marks["fw-block-choices"] == "host|domain|ip|range")
        #expect(!sheet.canSubmit, "Block sends nothing")
    }

    @Test func addSheetForOneApp() async throws {
        var s = FirewallScenes.state()
        let (kept, without) = await FirewallScenes.shown(s)
        let w = try await host(FirewallAddSheet(model: without) {})
        try await waitFor("the kinds") { recorder.marks["fw-add-kinds"] != nil }
        #expect(recorder.marks["fw-add-app"] == nil && recorder.marks["fw-add-kinds"]?.hasPrefix("domain") == true)
        w.close()
        _ = kept

        s.filter = FwFilter(connected: true)
        let (keptToo, with) = await FirewallScenes.shown(s)
        let mail = FwApp(bundleID: "com.example.mail", teamID: "ABCDE12345", name: "Mail")
        let w2 = try await host(FirewallAddSheet(model: with, app: mail) {})
        defer { w2.close() }
        try await waitFor("the app") { recorder.marks["fw-add-app"] == "com.example.mail" }
        #expect(recorder.marks["fw-add-kinds"] == "app|domain|host|ip|range|port")
        #expect(recorder.frames["firewall-add-app"] != nil && recorder.frames["firewall-add-every"] != nil)
        _ = keptToo
        try await snapshot("firewall-05b-add-sheet-one-app", ZStack { Backdrop(); FirewallAddSheet(model: with, app: mail) {} }
            .environment(\.staticRender, true).environment(\.renderNow, Recorded.now))
    }

    @Test func blockButtonOnlyWithCapability() async throws {
        for has in [true, false] {
            let rec = FrameRecorder()
            let e = ScreenEngine()
            e.script("net_map", [.event(.netMap(NetworkScenes.map))])
            e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: NetworkScenes.rows,
                                                                            geoData: true, notes: [])))])
            e.script("fw_list", [.event(.fwState(FirewallScenes.state()))])
            let app = await FirewallScenes.app(e, firewall: has)
            app.selectedModuleID = AppModel.networkID
            let net = try #require(app.network)
            await net.loadMap()
            await net.refresh()
            #expect((app.firewall != nil) == has)
            _ = NSApplication.shared
            let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 1000, height: 1400),
                             styleMask: [.borderless], backing: .buffered, defer: false)
            w.isReleasedWhenClosed = false
            w.contentView = NSHostingView(rootView: NetworkView(model: net, firewall: app.firewall)
                .frame(width: ScreenPictures.page(NSSize(width: 1000, height: 1400)).width, height: 1400).environment(\.renderNow, Recorded.now)
                .environment(\.frameRecorder, rec).preferredColorScheme(.dark))
            w.orderFrontRegardless()
            w.contentView?.layoutSubtreeIfNeeded()
            for _ in 0..<40 where rec.frames.isEmpty { try await Task.sleep(for: .milliseconds(50)) }
            try await Task.sleep(for: .milliseconds(300))
            let remote = net.groups.flatMap(\.lines).filter(FirewallMath.canBlock)
            let local = net.groups.flatMap(\.lines).filter { !FirewallMath.canBlock($0) }
            #expect(!remote.isEmpty && !local.isEmpty)
            for l in remote {
                #expect((rec.marks["fw-block:\(l.id)"] == "shown") == has, "Block on \(l.id) with firewall \(has)")
            }
            for l in local { #expect(rec.marks["fw-block:\(l.id)"] == nil, "no Block on a listening line") }
            net.stop()
            w.close()
        }
    }

    @Test func pageNeverScrollsSideways() async throws {
        var many = FirewallScenes.rules
        many.append(FwRule(id: "long", kind: "host",
                           value: "a-very-long-host-name-that-goes-on-and-on.subdomain.of.an.example.org",
                           app: FwApp(bundleID: "com.example.WithAVeryLongName", name: "An App With A Very Long Name Indeed"),
                           note: "a note that is long enough to wrap onto a second line in the row of the rule",
                           enforced: false, reason: "pf cannot limit a rule to one app; this needs the network filter."))
        let (app, _) = await FirewallScenes.shown(FirewallScenes.state(rules: many, error: "pfctl: cannot load"))
        #expect(app.firewallSelected)
        let probes = WidthProbes()
        let root = RootView(app: app, autoStart: false, staticRender: false)
            .environment(\.scrollProbe) { v, c in probes.add(v, c) }
        let view = NSHostingView(rootView: root)
        view.frame = NSRect(x: 0, y: 0, width: Metrics.minWidth, height: Metrics.minHeight)
        view.layoutSubtreeIfNeeded()
        for _ in 0..<10 {
            try? await Task.sleep(for: .milliseconds(40))
            view.layoutSubtreeIfNeeded()
        }
        let widths = probes.all
        #expect(!widths.isEmpty, "the page told nothing about its width")
        for (viewport, content) in widths {
            #expect(content <= viewport + 0.5, "the content is \(content) wide in a page \(viewport) wide")
        }
    }
}
