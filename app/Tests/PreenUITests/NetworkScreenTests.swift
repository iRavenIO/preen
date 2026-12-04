import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Network screen's scenes. The engine is a script: nothing is read from the Mac.
@MainActor
enum NetworkScenes {
    static let dbip = "IP geolocation by DB-IP (db-ip.com), CC BY 4.0."
    static let helperLine = "Install the helper to see every app and the names of the hosts."

    /// Rough blocks for the continents: enough land to see the map, not a real outline.
    static let land: [[[Double]]] = [
        [[-165, 70], [-60, 70], [-80, 25], [-105, 18], [-125, 40]],
        [[-80, 10], [-35, -5], [-70, -55], [-80, -5]],
        [[-10, 36], [40, 36], [40, 70], [-10, 60]],
        [[-17, 30], [50, 12], [30, -35], [10, -5]],
        [[40, 40], [145, 40], [140, 70], [60, 70]],
        [[70, 25], [120, 20], [105, 5], [80, 8]],
        [[115, -20], [150, -15], [150, -38], [115, -35]],
    ]

    static let map = NetMapEvent(requestID: "m", available: true, countries: [
        NetMapCountry(code: "DE", name: "Germany", lon: 10, lat: 51),
        NetMapCountry(code: "US", name: "United States", lon: -98, lat: 39),
        NetMapCountry(code: "JP", name: "Japan", lon: 138, lat: 36),
    ], land: land)

    static let rows: [NetRow] = [
        NetRow(app: "Safari", bundleID: "com.apple.Safari", pid: 412, host: "www.example.org", ip: "93.184.216.34",
               country: "US", countryName: "United States", port: 443, service: "HTTPS", proto: "TCP", direction: "outgoing",
               state: "ESTABLISHED"),
        NetRow(app: "Safari", bundleID: "com.apple.Safari", pid: 412, ip: "185.199.108.153", country: "DE",
               countryName: "Germany", port: 443, service: "HTTPS", proto: "TCP", direction: "outgoing", state: "ESTABLISHED"),
        NetRow(app: "Safari", bundleID: "com.apple.Safari", pid: 412, host: "cdn.example.jp", ip: "203.0.113.8",
               country: "JP", countryName: "Japan", port: 8443, proto: "TCP", direction: "outgoing", state: "ESTABLISHED"),
        NetRow(app: "rapportd", pid: 301, ip: "0.0.0.0", port: 49152, proto: "TCP", direction: "listening", state: "LISTEN"),
    ]

    static func app(_ e: ScreenEngine) async -> (AppModel, NetworkModel) {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")
        ], capabilities: ["memory", "startup", "network"])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.networkID
        return (app, app.network!)
    }

    static func shown(map: NetMapEvent, rows: [NetRow], notes: [String]) async -> (AppModel, NetworkModel) {
        let e = ScreenEngine()
        e.script("net_map", [.event(.netMap(map))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: rows, geoData: map.available,
                                                                        notes: notes)))])
        let (a, m) = await app(e)
        await m.loadMap()
        await m.refresh()
        return (a, m)
    }

    static func networkList() async -> (AppModel, NetworkModel) {
        await shown(map: map, rows: rows, notes: [dbip, helperLine])
    }

    static func networkNoHelperNoMap() async -> (AppModel, NetworkModel) {
        await shown(map: NetMapEvent(requestID: "m", available: false), rows: rows, notes: [helperLine])
    }

    static func networkEmpty() async -> (AppModel, NetworkModel) {
        await shown(map: map, rows: [], notes: [dbip, helperLine])
    }

    static func networkFailed() async -> (AppModel, NetworkModel) {
        let e = ScreenEngine()
        e.script("net_map", [.event(.netMap(map))])
        e.script("net_snapshot", [.event(.error(ErrorEvent(requestID: "x", code: "net-failed",
                                                           message: "the connections could not be read")))])
        let (a, m) = await app(e)
        await m.loadMap()
        await m.refresh()
        return (a, m)
    }
}

@Suite(.serialized) @MainActor
struct NetworkScreenTests {
    @Test func networkList() async throws {
        let (app, m) = await NetworkScenes.networkList()
        #expect(app.networkSelected && m.phase == .shown)
        #expect(m.points.map(\.code) == ["DE", "JP", "US"])
        #expect(m.groups.map(\.name) == ["rapportd", "Safari"])
        try await snapshot("network-01-list", window(app), tall: true)
        m.stop()
    }

    @Test func networkNoHelperNoMap() async throws {
        let (app, m) = await NetworkScenes.networkNoHelperNoMap()
        #expect(m.map?.available == false && m.points.isEmpty && !m.helper)
        try await snapshot("network-02-no-helper-no-map", window(app), tall: true)
        m.stop()
    }

    @Test func networkEmpty() async throws {
        let (app, m) = await NetworkScenes.networkEmpty()
        #expect(m.phase == .shown && m.groups.isEmpty)
        try await snapshot("network-03-empty", window(app))
        m.stop()
    }

    @Test func networkFailed() async throws {
        let (app, m) = await NetworkScenes.networkFailed()
        #expect(m.phase == .failed(NetworkText.failed))
        try await snapshot("network-04-failed", window(app))
        m.stop()
    }
}

/// A real click on the sidebar's Network row in an off-screen window opens the screen.
@Suite(.serialized) @MainActor
struct NetworkSidebarClickTests {
    private static let size = NSSize(width: Metrics.sidebarWidth, height: 600)
    private let recorder = FrameRecorder()

    @Test func sidebarRowOpensNetwork() async throws {
        let (app, m) = await NetworkScenes.app(ScreenEngine())
        app.selectedModuleID = "cleanup"
        #expect(!app.networkSelected)
        _ = NSApplication.shared
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: Self.size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: Sidebar(app: app, plain: true)
            .frame(width: Self.size.width, height: Self.size.height).environment(\.frameRecorder, recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        defer { w.close() }
        var f: CGRect?
        for _ in 0..<40 {
            f = recorder.frames["sidebar:network"]
            if f != nil { break }
            try await Task.sleep(for: .milliseconds(50))
        }
        let row = try #require(f, "the Network row was not drawn")
        let p = NSPoint(x: row.minX + 30, y: Self.size.height - row.midY)
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            let e = try #require(NSEvent.mouseEvent(with: type, location: p, modifierFlags: [],
                                                    timestamp: ProcessInfo.processInfo.systemUptime,
                                                    windowNumber: w.windowNumber, context: nil, eventNumber: 0,
                                                    clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
            w.sendEvent(e)
            try await Task.sleep(for: .milliseconds(50))
        }
        #expect(app.networkSelected && app.selectedModuleID == AppModel.networkID)
        m.stop()
    }
}
