import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The history part of the Network screen: the live map, the cards by app, the Internet switch and the history
/// sheet. The engine is a script: nothing is read from the Mac.
@MainActor
enum NetworkLiveScenes {
    static let since = Recorded.now.addingTimeInterval(-3 * 86_400)

    static func request(_ seq: Int, host: String?, ip: String, country: String, name: String, place: String? = nil,
                        lon: Double? = nil, lat: Double? = nil, ago: TimeInterval, bytes: Int64) -> NetRequest {
        NetRequest(seq: seq, at: Recorded.now.addingTimeInterval(-ago), host: host, ip: ip, country: country,
                   countryName: name, place: place, lon: lon, lat: lat, bytesIn: bytes * 3 / 4, bytesOut: bytes / 4)
    }

    static let safariRecent: [NetRequest] = [
        request(30, host: "www.example.org", ip: "93.184.216.34", country: "US", name: "United States",
                place: "Los Angeles", lon: -118.2, lat: 34.1, ago: 40, bytes: 2_400_000),
        request(29, host: "cdn.example.jp", ip: "203.0.113.8", country: "JP", name: "Japan", place: "Tokyo",
                lon: 139.7, lat: 35.7, ago: 300, bytes: 840_000),
        request(28, host: nil, ip: "185.199.108.153", country: "DE", name: "Germany", ago: 900, bytes: 12_000),
        request(27, host: "api.example.org", ip: "93.184.216.35", country: "US", name: "United States",
                place: "Los Angeles", lon: -118.2, lat: 34.1, ago: 1800, bytes: 56_000),
        request(26, host: "fonts.example.net", ip: "198.51.100.7", country: "DE", name: "Germany", place: "Frankfurt",
                lon: 8.7, lat: 50.1, ago: 2400, bytes: 310_000),
        request(25, host: "old.example.org", ip: "93.184.216.36", country: "US", name: "United States", ago: 3000,
                bytes: 1_000),
    ]

    static func apps() -> [NetLiveApp] {
        [
            NetLiveApp(key: "com.apple.Safari", name: "Safari", bundleID: "com.apple.Safari",
                       path: "/Applications/Safari.app", lastAt: safariRecent[0].at, requests: 412,
                       bytesIn: 310_000_000, bytesOut: 42_000_000, open: 3, recent: safariRecent),
            NetLiveApp(key: "com.example.Chat", name: "Chat", bundleID: "com.example.Chat",
                       lastAt: Recorded.now.addingTimeInterval(-600), requests: 37, bytesIn: 8_000_000,
                       bytesOut: 2_000_000,
                       recent: [request(24, host: "chat.example.com", ip: "198.51.100.20", country: "DE", name: "Germany",
                                        place: "Berlin", lon: 13.4, lat: 52.5, ago: 600, bytes: 64_000)]),
            NetLiveApp(key: "curl", name: "curl", lastAt: Recorded.now.addingTimeInterval(-7200), requests: 2,
                       bytesIn: 4_000, bytesOut: 1_000,
                       recent: [request(3, host: "example.net", ip: "203.0.113.50", country: "JP", name: "Japan",
                                        ago: 7200, bytes: 5_000)]),
        ]
    }

    static func live(sizes: Bool = true, seq: Int = 30, events: [NetRequest] = []) -> NetLiveEvent {
        NetLiveEvent(requestID: "x", epoch: "e1", seq: seq, since: since, totalIn: 318_004_000, totalOut: 44_001_000,
                     recording: true, sizes: sizes, apps: apps(), events: events)
    }

    static func historyPage() -> NetHistoryEvent {
        let rows = (1...30).reversed().map { i in
            request(i, host: i % 3 == 0 ? nil : "host\(i).example.org", ip: "93.184.216.\(i)", country: "US",
                    name: "United States", ago: Double(31 - i) * 600, bytes: Int64(i) * 10_000)
        }
        return NetHistoryEvent(requestID: "x", requests: rows, next: "", droppedBefore: since.addingTimeInterval(-86_400))
    }

    /// The app on the Network screen with the history read; `firewall` adds the firewall and its rules.
    static func shown(_ e: ScreenEngine = ScreenEngine(), firewall: Bool = true, sizes: Bool = true)
        async -> (AppModel, NetworkModel) {
        e.script("net_map", [.event(.netMap(NetworkScenes.map))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: NetworkScenes.rows,
                                                                        geoData: true, notes: [NetworkScenes.dbip])))])
        e.script("net_live", [.event(.netLive(live(sizes: sizes)))])
        e.script("net_history", [.event(.netHistory(historyPage()))])
        e.script("fw_list", [.event(.fwState(FirewallScenes.state()))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")
        ], capabilities: ["memory", "startup", "network", networkHistoryCapability] + (firewall ? ["firewall"] : []))
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.networkID
        let m = app.network!
        await m.loadMap()
        await m.refresh()
        await m.refreshLive()
        await app.firewall?.load()
        return (app, m)
    }
}

private final class LiveWidthProbes: @unchecked Sendable {
    private let lock = NSLock()
    private var items: [(CGFloat, CGFloat)] = []
    func add(_ viewport: CGFloat, _ content: CGFloat) { lock.withLock { items.append((viewport, content)) } }
    var all: [(CGFloat, CGFloat)] { lock.withLock { items } }
}

@Suite(.serialized) @MainActor
struct NetworkLiveScreenTests {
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

    private let safari = "com.apple.Safari"

    @Test func closedCardShowsLastRequestAndTotal() async throws {
        let (app, m) = await NetworkLiveScenes.shown()
        #expect(m.order == [safari, "com.example.Chat", "curl"])
        let w = try await host(NetworkView(model: m, firewall: app.firewall))
        defer { w.close(); m.stop() }
        try await waitFor("the cards") { recorder.marks["network-last:\(safari)"] != nil }
        let last = NetworkLiveScenes.safariRecent[0]
        #expect(recorder.marks["network-last:\(safari)"] == NetworkText.lastRequest(last, now: Recorded.now))
        #expect(recorder.marks["network-last:\(safari)"] == "www.example.org · Los Angeles · just now")
        #expect(recorder.marks["network-total:\(safari)"] == NetworkText.size(352_000_000))
        #expect(recorder.marks["network-open:\(safari)"] == nil, "a card starts closed")
        // curl has no Internet switch and no blocked request: hidden until Show All.
        #expect(recorder.marks["network-order"] == "\(safari)|com.example.Chat")
        #expect(recorder.marks["network-recording"] == m.recordingLine)
        try await snapshot("network-live-01-closed", window(app), tall: true)
    }

    @Test func openCardShowsFive() async throws {
        let (app, m) = await NetworkLiveScenes.shown()
        m.toggleOpen(safari)
        let w = try await host(NetworkView(model: m, firewall: app.firewall))
        defer { w.close(); m.stop() }
        try await waitFor("the open card") { recorder.marks["network-open:\(safari)"] != nil }
        #expect(recorder.marks["network-open:\(safari)"] == "5")
        #expect(recorder.frames["network-history:\(safari)"] != nil, "Open… is shown")
        let shown = NetworkLiveScenes.safariRecent.prefix(5).map(\.seq)
        for s in shown { #expect(recorder.marks["network-size:\(safari):\(s)"] != nil) }
        #expect(recorder.marks["network-size:\(safari):25"] == nil, "only five")
        #expect(recorder.marks["fw-block:\(safari):30"] == "shown")
        try await snapshot("network-live-02-open", window(app), tall: true)
    }

    @Test func sizesHiddenWhenNotAvailable() async throws {
        let (app, m) = await NetworkLiveScenes.shown(sizes: false)
        m.toggleOpen(safari)
        let w = try await host(NetworkView(model: m, firewall: app.firewall))
        defer { w.close(); m.stop() }
        try await waitFor("the open card") { recorder.marks["network-open:\(safari)"] != nil }
        #expect(recorder.marks.keys.filter { $0.hasPrefix("network-total:") || $0.hasPrefix("network-size:") }.isEmpty)
        #expect(m.recordingLine?.contains(NetworkText.sizesNotAvailable) == true)
    }

    @Test func historySheetColumns() async throws {
        let (app, m) = await NetworkLiveScenes.shown()
        let safariApp = try #require(m.apps.first)
        await m.openHistory(safariApp)
        let w = try await host(NetworkView(model: m, firewall: app.firewall))
        defer { w.close(); m.stop() }
        try await waitFor("the sheet") { recorder.marks["network-history-columns"] != nil }
        #expect(recorder.marks["network-history-columns"] == "Time|Host|Address|Port|Country|Received|Sent")
        #expect(recorder.marks["network-history-rows"] == "30")
        #expect(recorder.frames["network-history-done"] != nil)
        #expect(NetworkText.historyTitle("Safari") == "Safari: all recorded requests")
        try await snapshot("network-live-03-sheet", window(app))
        m.closeHistory()
        #expect(m.sheet == nil)
    }

    @Test func notEnforcedRuleNeverSaysCutOff() async throws {
        let (app, m) = await NetworkLiveScenes.shown()
        let fw = try #require(app.firewall)
        let chat = try #require(m.apps.first { $0.key == "com.example.Chat" })
        let w = try await host(NetworkView(model: m, firewall: fw))
        defer { w.close(); m.stop() }
        try await waitFor("the switch") { recorder.marks["network-internet:com.example.Chat"] != nil }
        #expect(recorder.marks["network-internet:com.example.Chat"] == "off")
        let line = recorder.marks["network-internet-line:com.example.Chat"]
        #expect(line == "Needs the network filter. Turn it on in Settings.")
        #expect(line != NetworkText.cutOff)
        #expect(m.internetLine(chat, firewall: fw) != NetworkText.cutOff)
        #expect(recorder.marks["network-internet:\(safari)"] == "on")
        #expect(recorder.marks["network-internet-line:\(safari)"] == nil)
    }

    @Test func switchOnlyWithFirewallAndBundleID() async throws {
        for has in [true, false] {
            let rec = FrameRecorder()
            let (app, m) = await NetworkLiveScenes.shown(firewall: has)
            #expect((app.firewall != nil) == has)
            _ = NSApplication.shared
            let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 1000, height: 1600),
                             styleMask: [.borderless], backing: .buffered, defer: false)
            w.isReleasedWhenClosed = false
            w.contentView = NSHostingView(rootView: NetworkView(model: m, firewall: app.firewall)
                .frame(width: 1000, height: 1600).environment(\.renderNow, Recorded.now)
                .environment(\.frameRecorder, rec).preferredColorScheme(.dark))
            w.orderFrontRegardless()
            w.contentView?.layoutSubtreeIfNeeded()
            for _ in 0..<40 where rec.marks["network-last:\(safari)"] == nil { try await Task.sleep(for: .milliseconds(50)) }
            try await Task.sleep(for: .milliseconds(200))
            #expect((rec.marks["network-internet:\(safari)"] != nil) == has, "the switch with firewall \(has)")
            #expect(rec.marks["network-internet:curl"] == nil, "no switch without a bundle id")
            m.stop()
            w.close()
        }
    }

    @Test func noRingsWithReduceMotion() async throws {
        let countries = NetworkScenes.map.countries
        var places = NetworkPlaces()
        places.take(NetworkLiveScenes.live(), countries: countries, now: Recorded.now, random: { 0.5 })
        let fresh = (31...34).map { i in
            NetworkLiveScenes.request(i, host: "h\(i).example", ip: "93.184.216.\(i)", country: "US",
                                      name: "United States", place: "Los Angeles", lon: -118.2 + Double(i - 31) * 10,
                                      lat: 34.1, ago: 0, bytes: 100)
        }
        // Four places: one ring each (a place sends at most one ring every 4 seconds).
        places.take(NetworkLiveScenes.live(seq: 34, events: fresh), countries: countries, now: Recorded.now,
                    random: { 0.5 })
        #expect(places.rings.count == 4)
        for reduce in [true, false] {
            let rec = FrameRecorder()
            let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 800, height: 400),
                             styleMask: [.borderless], backing: .buffered, defer: false)
            w.isReleasedWhenClosed = false
            w.contentView = NSHostingView(rootView: NetworkMapView(map: NetworkScenes.map, places: places,
                                                                   reduceMotionOverride: reduce)
                .frame(width: 800, height: 400).environment(\.renderNow, Recorded.now)
                .environment(\.frameRecorder, rec).preferredColorScheme(.dark))
            w.orderFrontRegardless()
            w.contentView?.layoutSubtreeIfNeeded()
            for _ in 0..<40 where rec.marks["network-rings"] == nil { try await Task.sleep(for: .milliseconds(50)) }
            #expect(rec.marks["network-rings"] == (reduce ? "0" : "4"), "rings with Reduce Motion \(reduce)")
            w.close()
        }
    }

    @Test func pageNeverScrollsSideways() async throws {
        let (app, m) = await NetworkLiveScenes.shown()
        m.toggleOpen(safari)
        defer { m.stop() }
        let probes = LiveWidthProbes()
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
