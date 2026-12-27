import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// A stand-in for macOS: no request leaves the test.
private final class UIMonitorService: MonitorService, @unchecked Sendable {
    private let lock = NSLock()
    private var seen: MonitorInstall = MonitorInstall.none
    private var calls: [String] = []
    var isBundled = true
    var inApplications = true
    var install: MonitorInstall {
        get { lock.withLock { seen } }
        set { lock.withLock { seen = newValue } }
    }
    func count(_ name: String) -> Int { lock.withLock { calls.filter { $0 == name }.count } }
    private func note(_ name: String) { lock.withLock { calls.append(name) } }
    func installed() async -> MonitorInstall { install }
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome {
        note("activate"); install = .enabled(build: "1"); return .done
    }
    func deactivate() async throws -> MonitorOutcome { note("deactivate"); install = MonitorInstall.none; return .done }
}

private final class UIMonitorClient: HelperClient, @unchecked Sendable {
    var connected = false
    var state = ""
    var missed = 0
    func ownTeam() -> String? { "ABCDE12345" }
    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> {
        let object: [String: Any] = ["id": request.id, "type": "monitor_status", "connected": connected,
                                     "build": connected ? "1" : "", "state": state, "gaps": 0, "missed": missed, "found_seq": 0]
        return .success(HelperReply(events: [], reply: (try? JSONSerialization.data(withJSONObject: object)) ?? Data()))
    }
}

private final class UIClock: @unchecked Sendable { var time = Date(timeIntervalSince1970: 1000) }

@MainActor
private struct Rig {
    let service = UIMonitorService()
    let client = UIMonitorClient()

    /// A model that has looked once and shows `state`.
    func model(_ state: MonitorState) async -> MonitorModel {
        let clock = UIClock()
        var helper = HelperState.ready
        switch state {
        case .notBundled: service.isBundled = false
        case .notInApplications: service.inApplications = false
        case .needsHelper: helper = .notInstalled
        case .off: break
        case .waitingForApproval: service.install = .waitingForApproval
        case .needsAccess: run("needs-access")
        case .starting, .stopped: service.install = .enabled(build: "1")
        case .on: run("on")
        case .missed: run("on"); client.missed = 2
        case .afterRestart: service.install = .uninstalling
        }
        let found = helper
        let m = MonitorModel(service: service, client: client, ownerCheck: UIOwnerCheck(), helper: { found },
                             appBuild: "1", now: { clock.time }, ticker: StillTicker(), limits: StillTicker())
        await m.refresh()
        if state == .stopped {
            clock.time += MonitorState.connectLimit
            await m.refresh()
        }
        #expect(m.state == state)
        return m
    }

    private func run(_ state: String) {
        service.install = .enabled(build: "1"); client.connected = true; client.state = state
    }
}

/// A real window off the screen, so buttons can be found and clicked.
@MainActor
private struct Host {
    let recorder = FrameRecorder()
    let window: NSWindow

    init(_ view: some View, size: NSSize = NSSize(width: 1000, height: 1200)) async throws {
        _ = NSApplication.shared
        window = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                          styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).recordingStill(recorder).preferredColorScheme(.dark))
        window.orderFrontRegardless()
        window.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        try await settle(window, recorder)
    }

    var buttons: Set<String> {
        Set(recorder.frames.keys.filter { $0.hasPrefix("monitor-") && $0 != "monitor-row" })
    }

    func click(_ name: String) async throws {
        try await waitUntil("\(name) drawn") { recorder.frames[name] != nil }
        let r = try #require(recorder.frames[name])
        let h = try #require(window.contentView?.bounds.height)
        let p = NSPoint(x: r.midX, y: h - r.midY)
        try await Mouse.click(window, at: p, recorder: recorder)
        try await Task.sleep(for: .milliseconds(300))
    }
}

/// One look of a screen as a picture. The colours follow the drawing appearance, so both are asked for by name.
@MainActor
private func picture(_ name: String, _ view: some View, dark: Bool,
                     size: CGSize = CGSize(width: 1100, height: 720)) async throws {
    guard ScreenPictures.folder != nil else { return }
    // A whole window follows PREEN_SCREENS_WIDTH; the smallest window keeps its own size.
    let width = size.width == 1100 ? ScreenPictures.width(size.width) : size.width
    var png: Data?
    for _ in 0..<5 {
        NSAppearance(named: dark ? .darkAqua : .aqua)?.performAsCurrentDrawingAppearance {
            MainActor.assumeIsolated {
                let r = ImageRenderer(content: view.frame(width: width, height: size.height)
                    .environment(\.colorScheme, dark ? .dark : .light))
                r.scale = 1
                png = r.cgImage.flatMap { NSBitmapImageRep(cgImage: $0).representation(using: .png, properties: [:]) }
            }
        }
        try await Task.sleep(for: .milliseconds(30))
    }
    try ScreenPictures.write(name, dark ? .dark : .light, try #require(png))
}

@Suite(.serialized) @MainActor
struct MonitorScreenTests {
    @Test func theRowInEachState() async throws {
        for state in MonitorState.allCases {
            let (app, m) = await ProtectionScenes.protectionIdle()
            app.monitor = await Rig().model(state)
            let host = try await Host(ProtectionView(model: m)); defer { host.window.close() }
            let row = MonitorRow(state: state)
            #expect(host.recorder.marks["monitor-line"] == row.line, "\(state)")
            #expect(host.buttons == Set(row.buttons.map { "monitor-\($0)" }), "\(state)")
            #expect(host.recorder.frames["monitor-row"] != nil, "\(state)")
        }
    }

    @Test func turnOnOpensTheCardAndOnlyItsButtonActs() async throws {
        let (app, m) = await ProtectionScenes.protectionIdle()
        let rig = Rig()
        app.monitor = await rig.model(.off)
        let host = try await Host(ProtectionView(model: m)); defer { host.window.close() }
        try await host.click("monitor-turnOn")
        try await waitUntil("the card") { host.recorder.frames["monitor-card-confirm"] != nil }
        try await host.click("monitor-card-cancel")
        #expect(rig.service.count("activate") == 0 && app.monitor?.state == .off)
        host.recorder.frames["monitor-card-confirm"] = nil
        try await host.click("monitor-turnOn")
        try await host.click("monitor-card-confirm")
        try await waitUntil("the activation") { rig.service.count("activate") == 1 && app.monitor?.busy == false }
        #expect(rig.service.count("activate") == 1)
    }

    @Test func turnOff() async throws {
        let (app, m) = await ProtectionScenes.protectionIdle()
        let rig = Rig()
        app.monitor = await rig.model(.on)
        let host = try await Host(ProtectionView(model: m)); defer { host.window.close() }
        try await host.click("monitor-turnOff")
        try await waitUntil("off") { app.monitor?.state == .off }
        #expect(rig.service.count("deactivate") == 1)
    }

    @Test func theRowTopsTheFindings() async throws {
        let (app, m) = await ProtectionScenes.protectionFound()
        app.monitor = await Rig().model(.missed)
        let host = try await Host(ProtectionView(model: m)); defer { host.window.close() }
        let row = try #require(host.recorder.frames["monitor-row"])
        let first = try #require(host.recorder.frames["protection-tick:f1"])
        #expect(row.maxY < first.minY)
    }

    @Test func noRowWithoutAModel() async throws {
        let (app, m) = await ProtectionScenes.protectionIdle()
        #expect(app.monitor == nil)
        let host = try await Host(ProtectionView(model: m)); defer { host.window.close() }
        #expect(host.buttons.isEmpty && host.recorder.marks["monitor-line"] == nil)
    }

    /// The state with the longest line, and one with two buttons.
    @Test(arguments: [MonitorState.stopped, .missed]) func nothingIsCutAtTheSmallestWindow(state: MonitorState) async throws {
        let (app, _) = await ProtectionScenes.protectionIdle()
        app.monitor = await Rig().model(state)
        let size = NSSize(width: Metrics.minWidth, height: Metrics.minHeight)
        let host = try await Host(RootView(app: app, autoStart: false, staticRender: true), size: size)
        defer { host.window.close() }
        let row = try #require(host.recorder.frames["monitor-row"])
        let first = try #require(host.recorder.frames[state == .stopped ? "monitor-turnOn" : "monitor-scan"])
        let off = host.recorder.frames["monitor-turnOff"]
        #expect((off == nil) == (state == .stopped))
        #expect(row.minX >= 0 && row.maxX <= size.width, "\(row)")
        #expect(row.contains(first), "\(row) \(first)")
        if let off { #expect(row.contains(off) && !first.intersects(off), "\(row) \(first) \(off)") }
    }

    @Test func pictures() async throws {
        let smallest = CGSize(width: Metrics.minWidth, height: Metrics.minHeight)
        for dark in [true, false] {
            for (name, state) in [("off", MonitorState.off), ("waiting", .waitingForApproval), ("on", .on),
                                  ("stopped", .stopped)] {
                let (app, _) = await ProtectionScenes.protectionIdle()
                app.monitor = await Rig().model(state)
                try await picture("monitor-\(name)", window(app), dark: dark)
                if state == .waitingForApproval {
                    try await picture("monitor-smallest", window(app), dark: dark, size: smallest)
                }
            }
            let (app, _) = await ProtectionScenes.protectionIdle()
            app.monitor = await Rig().model(.off)
            try await picture("monitor-card", ZStack {
                window(app)
                MonitorTurnOnDialog(cancel: {}, confirm: {}).environment(\.staticRender, true)
            }, dark: dark)
        }
    }
}
