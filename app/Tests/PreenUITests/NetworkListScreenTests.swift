import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The log's headings, the short Network list, "Uninstall…" and "Remove…" on an open card, and the maps
/// without place names. The engine is a script: nothing is read from the Mac and nothing is removed.
@MainActor
enum NetworkListScenes {
    static let toolPath = "/Users/someone/Library/Application Support/Tool/tool-agent"

    static func apps() -> [NetLiveApp] {
        var list = NetworkLiveScenes.apps()
        list.append(NetLiveApp(key: "com.example.Editor", name: "Editor", bundleID: "com.example.Editor",
                               path: "/Applications/Editor.app", lastAt: Recorded.now.addingTimeInterval(-900),
                               requests: 12, bytesIn: 400_000, bytesOut: 90_000,
                               recent: [NetworkLiveScenes.request(20, host: "update.example.com", ip: "198.51.100.30",
                                                                  country: "US", name: "United States", ago: 900,
                                                                  bytes: 20_000)]))
        list.append(NetLiveApp(key: "tool-agent", name: "tool-agent", path: toolPath,
                               lastAt: Recorded.now.addingTimeInterval(-1200), requests: 4, bytesIn: 9_000,
                               bytesOut: 2_000,
                               recent: [NetworkLiveScenes.request(19, host: "telemetry.example.net", ip: "203.0.113.40",
                                                                  country: "JP", name: "Japan", ago: 1200, bytes: 3_000)]))
        // The engine sends the app of the newest request first.
        return list.sorted { $0.lastAt > $1.lastAt }
    }

    static let toolRow = StartupRowBody(id: "su-tool", label: "com.example.tool-agent",
                                        plist: "/Users/someone/Library/LaunchAgents/com.example.tool-agent.plist",
                                        app: "com.example.tool", appName: "Tool", program: toolPath)

    static func shown(_ e: ScreenEngine = ScreenEngine(), firewall: Bool = true) async -> (AppModel, NetworkModel) {
        e.script("net_map", [.event(.netMap(NetworkScenes.map))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: NetworkScenes.rows,
                                                                        geoData: true, notes: [NetworkScenes.dbip])))])
        let live = NetLiveEvent(requestID: "x", epoch: "e1", seq: 30, since: NetworkLiveScenes.since,
                                totalIn: 318_004_000, totalOut: 44_001_000, recording: true, sizes: true, apps: apps(),
                                events: [])
        e.script("net_live", [.event(.netLive(live))])
        e.script("fw_list", [.event(.fwState(FirewallScenes.state()))])
        e.script("startup", [.event(.startup(StartupEvent(requestID: "x", snapshot: "snap1",
                                                           taken: "2026-11-15T10:00:00Z", rows: [toolRow])))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove."),
            HelloModule(id: "applications", title: "Applications", summary: "Uninstall apps and what they leave behind."),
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

@Suite(.serialized) @MainActor
struct NetworkListScreenTests {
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

    @Test func testLogSheetHasHeadings() async throws {
        let page = FwLogPage(requestID: "l", requests: [
            FirewallListsScenes.request(3, host: "bad.example", ip: "203.0.113.3", list: "malware"),
            FirewallListsScenes.request(2, host: nil, ip: "203.0.113.2", rule: "0123456789abcdef"),
        ], next: "")
        let (_, m, _) = await FirewallListsScenes.shown(log: [page])
        let log = m.makeLog()
        await log.load()
        let w = try await host(FirewallLogSheet(log: log) {})
        defer { w.close() }
        try await waitFor("the headings") { recorder.marks["fw-log-columns"] != nil }
        #expect(recorder.marks["fw-log-columns"] == "Time|Address|Country|App|Blocked by")
        // The headings sit above the rows, outside the part that scrolls.
        let headings = try #require(recorder.frames["fw-log-headings"])
        let done = try #require(recorder.frames["firewall-log-done"])
        #expect(headings.minY < done.minY)
        try await snapshot("network-list-01-log-headings", ZStack { Backdrop(); FirewallLogSheet(log: log) {} }
            .environment(\.renderNow, Recorded.now).environment(\.staticRender, true))
    }

    @Test func testNetworkListShowAllButton() async throws {
        let (app, m) = await NetworkListScenes.shown()
        let w = try await host(NetworkView(model: m, firewall: app.firewall, app: app))
        defer { w.close(); m.stop() }
        try await waitFor("the short list") { recorder.marks["network-order"] != nil }
        #expect(recorder.marks["network-order"] == "com.apple.Safari|com.example.Chat|com.example.Editor")
        #expect(recorder.marks["network-hidden"] == "2 more without an Internet switch.")
        #expect(recorder.marks["network-show-all"] == "Show All")
        let show = try #require(recorder.frames["network-show-all"])
        let clear = try #require(recorder.frames["network-clear"])
        #expect(show.maxX <= clear.minX, "Show All is on the left of Clear History")
        try await snapshot("network-list-02-network-short", window(app), tall: true)

        m.showAll = true
        try await waitFor("the full list") { recorder.marks["network-show-all"] == "Show Fewer" }
        #expect(recorder.marks["network-order"] == "com.apple.Safari|com.example.Chat|com.example.Editor|tool-agent|curl")
        #expect(recorder.marks["network-hidden"] == nil || m.hiddenCount(firewall: app.firewall) == 0)
        try await snapshot("network-list-03-network-full", window(app), tall: true)
        m.showAll = false

        // Without the firewall's state every app is shown and the button is absent.
        let rec = FrameRecorder()
        let (app2, m2) = await NetworkListScenes.shown(firewall: false)
        let w2 = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 1000, height: 1600),
                          styleMask: [.borderless], backing: .buffered, defer: false)
        w2.isReleasedWhenClosed = false
        w2.contentView = NSHostingView(rootView: NetworkView(model: m2, firewall: app2.firewall, app: app2)
            .frame(width: ScreenPictures.page(NSSize(width: 1000, height: 1600)).width, height: 1600).environment(\.renderNow, Recorded.now)
            .environment(\.frameRecorder, rec).preferredColorScheme(.dark))
        w2.orderFrontRegardless()
        w2.contentView?.layoutSubtreeIfNeeded()
        defer { w2.close(); m2.stop() }
        for _ in 0..<40 where rec.marks["network-order"] == nil { try await Task.sleep(for: .milliseconds(50)) }
        try await Task.sleep(for: .milliseconds(200))
        #expect(rec.marks["network-order"]?.split(separator: "|").count == 5)
        #expect(rec.marks["network-show-all"] == nil && rec.marks["network-hidden"] == nil)
    }

    @Test func testOpenCardShowsUninstall() async throws {
        let e = ScreenEngine()
        let (app, m) = await NetworkListScenes.shown(e)
        for key in ["com.example.Editor", "com.apple.Safari"] { m.toggleOpen(key) }
        let w = try await host(NetworkView(model: m, firewall: app.firewall, app: app))
        defer { w.close(); m.stop() }
        try await waitFor("the open card") { recorder.marks["network-uninstall:com.example.Editor"] != nil }
        #expect(NetworkText.openHistory == "Open Log…")
        #expect(recorder.marks["network-uninstall:com.example.Editor"] == "enabled")
        #expect(recorder.marks["network-uninstall:com.apple.Safari"] == nil, "never for an Apple app")
        #expect(recorder.marks["network-remove:com.example.Editor"] == nil, "at most one of the two")
        try await snapshot("network-list-04-card-uninstall", window(app), tall: true)

        // The action only leads to the Applications screen, its search set to the app's name.
        #expect(app.showInApplications(try #require(m.apps.first { $0.key == "com.example.Editor" })))
        #expect(app.selectedModuleID == AppModel.applicationsID)
        let apps = try #require(app.modules.first { $0.id == AppModel.applicationsID })
        #expect(apps.appQuery == "Editor")
        try await waitFor("the scan was asked") { e.requestTypes.contains("scan") }
        #expect(apps.appQuery == "Editor", "the scan keeps the search")
        #expect(!app.showInApplications(try #require(m.apps.first { $0.key == "com.apple.Safari" })))
    }

    @Test func testOpenCardShowsRemoveForService() async throws {
        let e = ScreenEngine()
        let (app, m) = await NetworkListScenes.shown(e)
        m.showAll = true
        m.toggleOpen("tool-agent")
        m.toggleOpen("curl")
        let w = try await host(NetworkView(model: m, firewall: app.firewall, app: app))
        defer { w.close(); m.stop() }
        try await waitFor("the Remove button") { recorder.marks["network-remove:tool-agent"] == "enabled" }
        #expect(recorder.marks["network-remove:tool-agent"] == "enabled")
        #expect(recorder.marks["network-uninstall:tool-agent"] == nil)
        #expect(recorder.marks["network-remove:curl"] == nil && recorder.marks["network-uninstall:curl"] == nil,
                "a program with no path gets neither")
        #expect(e.requestTypes.filter { $0 == "startup" }.count == 1, "the Startup list is read once")
        try await snapshot("network-list-05-card-remove", window(app), tall: true)

        // The action leads to the Startup screen and opens its own confirmation. Nothing is sent.
        let tool = try #require(m.apps.first { $0.key == "tool-agent" })
        #expect(app.removeFromStartup(tool))
        #expect(app.selectedModuleID == AppModel.startupID)
        #expect(app.startup?.pending?.row.id == NetworkListScenes.toolRow.id)
        #expect(app.startup?.pending?.action == .remove)
        #expect(!e.requestTypes.contains("startup_change"), "the confirmation is only shown")
        app.startup?.cancelPending()
    }

    @Test func testMapDrawsNoNames() async throws {
        let (app, m) = await NetworkListScenes.shown()
        let w = try await host(NetworkView(model: m, firewall: app.firewall, app: app))
        defer { w.close(); m.stop() }
        try await waitFor("the map") { recorder.marks["network-rings"] != nil }
        #expect(recorder.marks.keys.filter { $0.hasSuffix("-named") }.isEmpty, "no place names are drawn")
        #expect(!m.places.named.isEmpty, "the places still have names for the box shown on pointing")
    }
}
