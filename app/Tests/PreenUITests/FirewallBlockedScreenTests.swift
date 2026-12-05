import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Design section 16: the blocked requests on the Firewall and Network screens, and the Firewall inside Protection.
/// The engine is a script: nothing is read from the Mac and pf is never touched.
@MainActor
enum FirewallBlockedScenes {
    static func blockedRequest(_ seq: Int, host: String?, by: String?, ip: String, country: String, name: String,
                               place: String?, lon: Double?, lat: Double?, ago: TimeInterval, app: String,
                               key: String? = nil) -> NetRequest {
        NetRequest(seq: seq, at: Recorded.now.addingTimeInterval(-ago), host: host, ip: ip, country: country,
                   countryName: name, place: place, lon: lon, lat: lat, blocked: true, blockedBy: by, name: app, app: key)
    }

    static let safariBlocked = blockedRequest(31, host: "ads.tracker.example",
                                              by: "ads.tracker.example (malware)", ip: "203.0.113.66",
                                              country: "US", name: "United States", place: "Los Angeles", lon: -118.2,
                                              lat: 34.1, ago: 20, app: "Safari", key: "com.apple.Safari")
    static let chatBlocked = blockedRequest(32, host: nil, by: nil, ip: "198.51.100.99", country: "DE", name: "Germany",
                                            place: "Berlin", lon: 13.4, lat: 52.5, ago: 120, app: "Chat")

    static func live(blocked: [NetRequest]) -> NetLiveEvent {
        var apps = NetworkLiveScenes.apps()
        apps[0].recent.insert(safariBlocked, at: 0)
        apps[0].blocked = 2
        return NetLiveEvent(requestID: "x", epoch: "e1", seq: 32, since: NetworkLiveScenes.since, totalIn: 318_004_000,
                            totalOut: 44_001_000, recording: true, sizes: true, apps: apps, events: [],
                            blocked: blocked)
    }

    /// The app with the history read and the firewall on; `history` false leaves out `network-history`.
    static func shown(blocked: [NetRequest] = [chatBlocked, safariBlocked], history: Bool = true,
                      protect: Bool = false) async -> (AppModel, NetworkModel, FirewallModel) {
        let e = ScreenEngine()
        e.script("net_map", [.event(.netMap(NetworkScenes.map))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: NetworkScenes.rows,
                                                                        geoData: true, notes: [])))])
        e.script("net_live", [.event(.netLive(live(blocked: blocked)))])
        e.script("fw_list", [.event(.fwState(FwState(requestID: "x", enabled: true, active: true, rules: FirewallScenes.rules,
                                                     lists: [FwList(id: "malware", on: true), FwList(id: "trackers", on: false)])))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")
        ], capabilities: ["memory", "startup", "network", "firewall"] + (history ? [networkHistoryCapability] : [])
            + (protect ? ["protect"] : []))
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.firewallID
        let net = app.network!
        await net.loadMap()
        await net.refresh()
        await net.refreshLive()
        let fw = app.firewall!
        await fw.load()
        return (app, net, fw)
    }
}

private final class BlockedWidthProbes: @unchecked Sendable {
    private let lock = NSLock()
    private var items: [(CGFloat, CGFloat)] = []
    func add(_ viewport: CGFloat, _ content: CGFloat) { lock.withLock { items.append((viewport, content)) } }
    var all: [(CGFloat, CGFloat)] { lock.withLock { items } }
}

@Suite(.serialized) @MainActor
struct FirewallBlockedScreenTests {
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
        for _ in 0..<80 { if cond() { return }; try await Task.sleep(for: .milliseconds(50)) }
        Issue.record("timed out waiting for \(what)")
    }

    @Test func firewallScreenShowsBlockedList() async throws {
        let (app, net, fw) = await FirewallBlockedScenes.shown()
        defer { net.stop() }
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        try await waitFor("the blocked list") { recorder.marks["fw-blocked-list"] != nil }
        #expect(recorder.marks["fw-blocked-list"] == "32|31", "newest first, as the engine gives them")
        let time = NetworkText.time(FirewallBlockedScenes.safariBlocked.at)
        #expect(recorder.marks["fw-blocked-row:31"]
                == "\(time)|ads.tracker.example|United States|Safari|by ads.tracker.example (malware)")
        #expect(recorder.marks["fw-blocked-row:32"]?.hasSuffix("|198.51.100.99|Germany|Chat|") == true,
                "no host: the address, and no by")
        #expect(recorder.marks["fw-blocked-empty"] == nil)
        // The map holds only the blocked places, both red.
        let red = try #require(recorder.marks["firewall-red"])
        #expect(red.split(separator: "|").count == 2, "\(red)")
        #expect(net.places.places.count > 2, "the Network map keeps every place")
        #expect(recorder.marks["fw-error"] == nil, "red rows are no warning")
        #expect(net.isRunning, "the Firewall screen polls net_live")
        net.stop()
        try await snapshot("f2-firewall-blocked", window(app), tall: true)
        if let dir = ProcessInfo.processInfo.environment["PREEN_SCREENS_DIR"], !dir.isEmpty {
            try await snapshot("f2-firewall-blocked-page", ZStack { Backdrop(); FirewallView(model: fw, network: net) }
                .frame(width: 1000, height: 1100).environment(\.renderNow, Recorded.now), tall: true)
        }
    }

    @Test func firewallScreenEmptyBlockedLine() async throws {
        let (_, net, fw) = await FirewallBlockedScenes.shown(blocked: [])
        defer { net.stop() }
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        try await waitFor("the empty line") { recorder.marks["fw-blocked-empty"] != nil }
        #expect(recorder.marks["fw-blocked-empty"] == "shown")
        #expect(FirewallText.nothingBlocked == "Nothing was blocked yet.")
        #expect(recorder.marks["fw-blocked-list"] == "")
    }

    @Test func firewallScreenWithoutHistoryCapability() async throws {
        let (_, net, fw) = await FirewallBlockedScenes.shown(history: false)
        defer { net.stop() }
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        try await waitFor("the rules") { recorder.marks["fw-groups"] != nil }
        #expect(recorder.marks["fw-blocked-list"] == nil && recorder.marks["fw-blocked-empty"] == nil)
        #expect(recorder.marks["firewall-red"] == nil, "no map either")
        #expect(!net.isRunning, "without the history the Firewall screen asks nothing of the network")
    }

    @Test func blockedRowInNetworkCard() async throws {
        let (app, net, fw) = await FirewallBlockedScenes.shown()
        defer { net.stop() }
        app.selectedModuleID = AppModel.networkID
        net.toggleOpen("com.apple.Safari")
        let w = try await host(NetworkView(model: net, firewall: fw))
        defer { w.close() }
        try await waitFor("the open card") { recorder.marks["network-open:com.apple.Safari"] != nil }
        #expect(recorder.marks["network-row-blocked:com.apple.Safari:31"] == "Blocked")
        #expect(recorder.marks["network-row-blocked:com.apple.Safari:30"] == nil, "a request that went through")
        #expect(recorder.marks["network-blocked:com.apple.Safari"] == "2 blocked")
        #expect(recorder.marks["network-blocked:com.example.Chat"] == nil, "no count at 0")
        let red = try #require(recorder.marks["network-red"])
        #expect(red.split(separator: "|").count == 2, "\(red)")
        net.stop()
        try await snapshot("f2-network-red", window(app), tall: true)
    }

    @Test func protectionPageHasFirewallRow() async throws {
        let (app, net, _) = await FirewallBlockedScenes.shown(protect: true)
        defer { net.stop() }
        app.selectedModuleID = AppModel.protectionID
        #expect(app.protectionSelected)
        let w = try await host(RootView(app: app, autoStart: false, plainSidebar: true))
        defer { w.close() }
        try await waitFor("the Firewall row") { recorder.marks["protection-firewall"] != nil }
        #expect(recorder.marks["protection-firewall"] == FirewallText.status(FwState(enabled: true, active: true)))
        #expect(recorder.frames["protection-firewall"] != nil)
        #expect(recorder.marks["sidebar-sub:firewall"] == "indented")
        #expect(recorder.marks["sidebar-sub:protection"] == "level")
        let order = app.sidebarOrder
        #expect(order.firstIndex(of: AppModel.firewallID) == order.firstIndex(of: AppModel.protectionID).map { $0 + 1 })
        try await snapshot("f2-sidebar-protection", window(app))
        #expect(app.selectFirewall() && app.firewallSelected, "the row opens the Firewall screen")
    }

    @Test func protectionRowSaysWhatTheScreenSays() {
        let on = FwState(requestID: "x", enabled: true, active: true)
        let off = FwState(requestID: "x", enabled: false)
        let waiting = FwState(requestID: "x", enabled: true, active: false)
        let failed = FwState(requestID: "x", enabled: true, active: false, error: "pfctl: syntax error")
        for s in [on, off, waiting] {
            #expect(FirewallText.rowState(.ready(s)) == FirewallText.status(s), "the header's status line")
        }
        #expect(FirewallText.rowState(.ready(on)) == FirewallText.statusOn)
        #expect(FirewallText.rowState(.ready(off)) == FirewallText.statusOff)
        #expect(FirewallText.rowState(.ready(waiting)) == FirewallText.statusWaiting)
        #expect(FirewallText.rowState(.ready(failed)) == FirewallText.errorLine("pfctl: syntax error"),
                "pf is not carrying out the rules: the apply error line")
        #expect(FirewallText.rowState(.noHelper) == FirewallText.noHelper)
        #expect(FirewallText.rowState(.loading) == FirewallText.loading)
    }

    @Test func pageNeverScrollsSideways() async throws {
        let long = FirewallBlockedScenes.blockedRequest(
            40, host: "a-very-long-host-name-that-goes-on-and-on.subdomain.of.an.example.org", by: nil,
            ip: "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff", country: "US",
            name: "The United States of a Very Long Country Name", place: nil, lon: nil, lat: nil, ago: 10,
            app: "An App With A Very Long Name Indeed, Longer Still")
        let (app, net, _) = await FirewallBlockedScenes.shown(blocked: [long, FirewallBlockedScenes.safariBlocked])
        defer { net.stop() }
        #expect(app.firewallSelected)
        let probes = BlockedWidthProbes()
        let root = RootView(app: app, autoStart: false, plainSidebar: false)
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
