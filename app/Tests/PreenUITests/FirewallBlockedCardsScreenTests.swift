import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// "Blocked" on the Firewall screen as cards by app and destination (step I2). The engine is a script: nothing is read
/// from the Mac and pf is never touched.
@MainActor
enum FirewallBlockedCardsScenes {
    static let lists: [FwList] = [
        FwList(id: "malware", on: true, name: "Malware", category: "security", isDefault: true),
        FwList(id: "trackers", on: true, name: "Trackers", category: "ads"),
    ]

    static func tracker(_ seq: Int, country: String = "US", name: String = "United States") -> NetRequest {
        var r = FirewallBlockedScenes.blockedRequest(seq, host: "pixel.tracker.example", by: "tracker.example (trackers)",
                                                     ip: "203.0.113.\(seq)", country: country, name: name, place: nil,
                                                     lon: nil, lat: nil, ago: TimeInterval(600 - seq * 10), app: "Safari",
                                                     key: "com.apple.Safari")
        r.blockedList = "trackers"
        return r
    }

    /// Seven Safari requests to one tracker in three countries, one Chat request with no app key and one by a rule.
    static let blocked: [NetRequest] = {
        var rs = (1...7).map { s -> NetRequest in
            switch s {
            case 2: tracker(s, country: "DE", name: "Germany")
            case 5: tracker(s, country: "FR", name: "France")
            default: tracker(s)
            }
        }
        var chat = FirewallBlockedScenes.chatBlocked
        chat.seq = 8
        rs.append(chat)
        var mail = FirewallBlockedScenes.blockedRequest(9, host: "api.example.org", by: "example.org", ip: "198.51.100.5",
                                                        country: "NL", name: "Netherlands", place: nil, lon: nil, lat: nil,
                                                        ago: 5, app: "Mail", key: "com.apple.mail")
        mail.blockedRule = "r1"
        rs.append(mail)
        return rs.reversed()
    }()

    static func shown(log: [FwLogPage] = []) async -> (AppModel, NetworkModel, FirewallModel, ScreenEngine) {
        let e = ScreenEngine()
        e.script("net_map", [.event(.netMap(NetworkScenes.map))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: NetworkScenes.rows,
                                                                        geoData: true, notes: [])))])
        e.script("net_live", [.event(.netLive(FirewallBlockedScenes.live(blocked: blocked)))])
        e.script("fw_list", [.event(.fwState(FwState(requestID: "x", enabled: true, active: true,
                                                     rules: [FwRule(id: "r1", kind: "domain", value: "example.org")],
                                                     lists: lists)))])
        if !log.isEmpty { e.script("fw_log", log.map { .event(.fwLog($0)) }) }
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")
        ], capabilities: ["memory", "startup", "network", "firewall", networkHistoryCapability, firewallListsCapability])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.firewallID
        let net = app.network!
        await net.loadMap()
        await net.refresh()
        await net.refreshLive()
        let fw = app.firewall!
        await fw.load()
        return (app, net, fw, e)
    }

    static let safariKey = "com.apple.Safari|tracker.example"
}

@Suite(.serialized) @MainActor
struct FirewallBlockedCardsScreenTests {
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

    private func page(_ fw: FirewallModel, _ net: NetworkModel) -> some View {
        ZStack { Backdrop(); FirewallView(model: fw, network: net) }
            .frame(width: 1000, height: 1500).environment(\.renderNow, Recorded.now).environment(\.staticRender, true)
    }

    @Test func testBlockedShowsCards() async throws {
        let (_, net, fw, _) = await FirewallBlockedCardsScenes.shown()
        defer { net.stop() }
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        try await waitFor("the cards") { recorder.marks["fw-blocked-list"] != nil }
        #expect(recorder.marks["fw-blocked-list"] == "9|8|7", "one card per app and destination, newest first")
        let safari = try #require(recorder.marks["fw-blocked-card:\(FirewallBlockedCardsScenes.safariKey)"])
        let parts = safari.split(separator: "|", omittingEmptySubsequences: false).map(String.init)
        #expect(parts[0] == "Safari")
        #expect(parts[1].hasPrefix("tracker.example · United States, France, Germany · "), "\(parts[1])")
        #expect(parts[2] == "7 blocked")
        #expect(parts[3] == "Ads and trackers: Trackers")
        #expect(parts[4] == "closed")
        #expect(recorder.marks["fw-blocked-card:com.apple.mail|example.org"]?.contains("|Custom: rule example.org|") == true)
        #expect(recorder.marks["fw-blocked-card:|198.51.100.99"]?.hasPrefix("Unknown app|198.51.100.99 · Germany · ") == true)
        #expect(recorder.marks["fw-blocked-card:|198.51.100.99"]?.contains("|1 blocked|Blocked by the firewall.|") == true)
        #expect(recorder.marks["fw-blocked-open:\(FirewallBlockedCardsScenes.safariKey)"] == nil, "closed at first")
        #expect(recorder.marks["fw-blocked-rest"] == nil)
        #expect(recorder.frames["firewall-open-log"] != nil)
        #expect(recorder.marks["fw-error"] == nil, "red counts are no warning")
        net.stop()
        try await snapshot("i2-01-blocked-cards", page(fw, net), tall: true)
    }

    @Test func testOpenBlockedCardShowsFiveAndOpenLog() async throws {
        let (_, net, fw, _) = await FirewallBlockedCardsScenes.shown()
        defer { net.stop() }
        let g = try #require(fw.blockedGroups(from: net).first { $0.appKey == "com.apple.Safari" })
        fw.toggleBlocked(g.id)
        #expect(fw.openBlocked == [g.id])
        let w = try await host(FirewallView(model: fw, network: net))
        defer { w.close() }
        let key = FirewallBlockedCardsScenes.safariKey
        try await waitFor("the open card") { recorder.marks["fw-blocked-open:\(key)"] != nil }
        #expect(recorder.marks["fw-blocked-open:\(key)"] == "7|6|5|4|3", "the five newest")
        #expect(recorder.marks["fw-blocked-card:\(key)"]?.hasSuffix("|open") == true)
        let time = NetworkText.time(FirewallBlockedCardsScenes.tracker(5).at)
        #expect(recorder.marks["fw-blocked-req:5"] == "\(time)|pixel.tracker.example|443 TCP|outgoing|France",
                "no size: a blocked request moved no data")
        #expect(recorder.marks["fw-blocked-req:2"] == nil)
        #expect(recorder.frames["fw-blocked-log:\(key)"] != nil, "Open Log… under the rows")
        #expect(recorder.frames["fw-blocked-log:com.apple.mail|example.org"] == nil, "a closed card has no button")
        fw.toggleBlocked(g.id)
        #expect(fw.openBlocked.isEmpty)
        fw.toggleBlocked(g.id)
        net.stop()
        try await snapshot("i2-02-blocked-open", page(fw, net), tall: true)
    }

    @Test func testLogSheetNarrowedToGroup() async throws {
        let rows = FwLogPage(requestID: "l", requests: [
            FirewallBlockedCardsScenes.tracker(20),
            FirewallBlockedScenes.safariBlocked,
            FirewallBlockedCardsScenes.tracker(19),
        ], next: "")
        let (_, net, fw, e) = await FirewallBlockedCardsScenes.shown(log: [rows])
        defer { net.stop() }
        net.stop()
        let g = try #require(fw.blockedGroups(from: net).first { $0.appKey == "com.apple.Safari" })
        let log = fw.makeLog(group: g)
        await log.load()
        #expect(log.filter == "list:trackers", "the narrowest filter")
        #expect(e.requestTypes.contains("fw_log"))
        let w = try await host(FirewallLogSheet(log: log, network: net) {})
        defer { w.close() }
        try await waitFor("the rows") { recorder.marks["fw-log-rows"] != nil }
        #expect(recorder.marks["fw-log-rows"] == "20|19", "only the rows of the group")
        #expect(recorder.marks["fw-log-group"] == "Safari to tracker.example")
        #expect(recorder.frames["firewall-log-show-all"] != nil)
        #expect(recorder.frames["firewall-log-filter"] == nil, "the filter menu gives way to Show All")
        #expect(recorder.marks["fw-log-columns"] != nil, "the sheet is still a table with its headings")
        try await snapshot("i2-03-log-narrowed", ZStack { Backdrop(); FirewallLogSheet(log: log, network: net) {} }
            .environment(\.renderNow, Recorded.now).environment(\.staticRender, true))
        await log.showAll()
        #expect(log.group == nil && log.filter == "")
        #expect(log.rows.map(\.seq) == [20, 31, 19], "Show All lists every row again")
    }
}
