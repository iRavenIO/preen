import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The switch "Record network history" on the Network screen, in each state, light and dark.
@Suite(.serialized) @MainActor
struct NetworkRecordScreenTests {
    private let recorder = FrameRecorder()

    @Test(arguments: ["on", "off", "unknown"]) func theSwitchAndItsLine(_ state: String) async throws {
        let e = ScreenEngine()
        let (app, m) = await NetworkLiveScenes.shown(e)
        let since = state == "off" ? NetworkLiveScenes.since : nil
        e.script("net_live", [.event(.netLive(NetLiveEvent(requestID: "x", epoch: "e1", seq: 31,
                                                           since: NetworkLiveScenes.since, apps: NetworkLiveScenes.apps(),
                                                           record: state, recordOffSince: since)))])
        await m.refreshLive()
        defer { m.stop() }
        for (suffix, look) in [("light", NSAppearance.Name.aqua), ("dark", .darkAqua)] {
            _ = NSApplication.shared
            recorder.marks = [:]
            let size = NSSize(width: 1000, height: 1600)
            let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                             styleMask: [.borderless], backing: .buffered, defer: false)
            w.isReleasedWhenClosed = false
            w.appearance = NSAppearance(named: look)
            w.contentView = NSHostingView(rootView: ZStack { Backdrop(); NetworkView(model: m, firewall: app.firewall) }
                .frame(width: size.width, height: size.height)
                .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, recorder)
                .preferredColorScheme(suffix == "dark" ? .dark : .light))
            w.orderFrontRegardless()
            defer { w.close() }
            try await waitUntil("the switch") { recorder.marks["network-record"] != nil }
            #expect(recorder.marks["network-record"] == state)
            // While it records, the line on the recording says so; the note is the help of the switch.
            #expect(recorder.marks["network-record-note"] == (state == "on" ? nil : NetworkText.recordNote(state, since: since)))
            let content = try #require(w.contentView)
            let rep = try #require(content.bitmapImageRepForCachingDisplay(in: content.bounds))
            content.cacheDisplay(in: content.bounds, to: rep)
            let png = try #require(rep.representation(using: .png, properties: [:]))
            #expect(png.count > 5_000)
            try ScreenPictures.write("record-\(state)", suffix == "dark" ? .dark : .light, png)
        }
    }
}
