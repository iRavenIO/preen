import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Network and Firewall pages and the Wi-Fi card: nothing wider than the window, controls with names, the search
/// and sort act, the map's dots have words. Made data only.
@Suite(.serialized) @MainActor
struct NetworkPagesTests {
    private func frames(_ app: AppModel, width: CGFloat, until: String, long: Bool) async throws -> [String: CGRect] {
        _ = NSApplication.shared
        let recorder = FrameRecorder()
        let root = window(app).environment(\.frameRecorder, recorder).environment(\.windowWidth, width)
        let view = long ? AnyView(root.longWords()) : AnyView(root)
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: width, height: Metrics.minHeight),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.contentView = NSHostingView(rootView: view.frame(width: width, height: Metrics.minHeight))
        w.orderFrontRegardless()
        defer { w.orderOut(nil) }
        try await waitUntil(until) { recorder.frames[until] != nil }
        try await settle(w, recorder)
        return recorder.frames
    }

    private func checkWidths(_ app: AppModel, _ name: String) async throws {
        for width in [Metrics.minWidth, 1600] {
            for long in [false, true] {
                let found = try await frames(app, width: width, until: name, long: long)
                for (key, f) in found {
                    #expect(f.minX >= -0.5 && f.maxX <= width + 0.5, "\(key) at \(width), long \(long): \(f)")
                }
            }
        }
    }

    @Test func networkFitsTheWindow() async throws {
        let (app, _) = await NetworkLiveScenes.shown()
        try await checkWidths(app, "network-record")
    }

    @Test func firewallFitsTheWindow() async throws {
        let (app, _, _) = await FirewallListsScenes.shown()
        try await checkWidths(app, "firewall-switch")
    }

    @Test func theNetworkListIsSearchedAndSorted() async throws {
        let (_, m) = await NetworkLiveScenes.shown()
        let apps = m.apps
        let first = try #require(apps.first)
        #expect(NetworkListing.apps(apps, query: "", sort: .recent).map(\.key) == apps.map(\.key))
        #expect(NetworkListing.apps(apps, query: " \(first.name.uppercased()) ", sort: .recent).map(\.key)
            .contains(first.key))
        #expect(NetworkListing.apps(apps, query: "no such thing", sort: .name).isEmpty)
        let names = NetworkListing.apps(apps, query: "", sort: .name).map(\.name)
        #expect(names == names.sorted { $0.localizedStandardCompare($1) == .orderedAscending })
        let sizes = NetworkListing.apps(apps, query: "", sort: .data).map(\.bytes)
        #expect(sizes == sizes.sorted(by: >))
    }

    @Test func theMapReadsItsDots() async throws {
        let (_, m) = await NetworkLiveScenes.shown()
        let places = try #require(m.places)
        let words = NetworkMapView.dotWords(places: places, points: [], now: Recorded.now)
        #expect(words.count == places.live(at: Recorded.now).count)
        #expect(words.filter { $0.hasSuffix(NetworkText.blocked) }.count
            == places.live(at: Recorded.now).filter(\.isRed).count)
    }

    @Test func picturesWithSearchAndLongWords() async throws {
        let width = ScreenPictures.width(Metrics.minWidth)
        let (network, m) = await NetworkLiveScenes.shown()
        let (firewall, _, _) = await FirewallListsScenes.shown()
        for (name, app) in [("network-long-network-long", network), ("network-long-firewall-long", firewall)] {
            try ScreenPictures.keep(name, view: window(app).longWords().frame(width: width, height: Metrics.minHeight))
        }
        for (name, size) in [("network-long-network", 760.0), ("network-long-network-wide", 1200.0)] {
            try ScreenPictures.keep(name, view: NetworkView(model: m, firewall: network.firewall, app: network)
                .environment(\.staticRender, true).environment(\.staticFullHeight, true)
                .environment(\.windowWidth, size).environment(\.renderNow, Recorded.now)
                .frame(width: size - Metrics.sidebar(in: size)).background(Palette.base))
        }
        try ScreenPictures.keep("network-long-network-none", view: NetworkView(model: m, query: "no such thing")
            .environment(\.staticRender, true).environment(\.staticFullHeight, true)
            .environment(\.renderNow, Recorded.now).frame(width: 800).background(Palette.base))
    }
}
