import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The "Wi-Fi networks" part of the Privacy page at the least window size, with made-up names.
@Suite(.serialized) @MainActor
struct WifiScreenTests {
    private static let note = "Preen cannot see which network this Mac is on. If you forget it, the Mac goes offline."

    private static func event(_ json: String) -> ScreenEngine.Step {
        .event(try! EngineEvent.decode(line: Data(json.utf8)))
    }

    private static func list() -> ScreenEngine.Step {
        let names = ["Example Home", "ABCDEFGHIJKLMNOPQRSTUVWXYZ012345", "Cafe \\\\u{202E} Guest", "Broken name", "Station Free WiFi"]
        let rows = names.enumerated().map { i, n in
            #"{"id":"w\#(i)","name":"\#(n)","selectable":\#(i != 3),"reason":"\#(i == 3 ? "the name holds a control character" : "")","current":"unknown"}"#
        }
        return event(#"{"type":"wifi_list","request_id":"x","device":"en1","note":"\#(note)","networks":[\#(rows.joined(separator: ","))]}"#)
    }

    /// The warning look is kept for what costs data or changed the Mac. Forgetting a network does neither.
    @Test func theConfirmationHasNoWarningBox() throws {
        var app = URL(fileURLWithPath: #filePath)
        for _ in 0..<3 { app.deleteLastPathComponent() }
        app.appendPathComponent("Sources/PreenUI/WifiView.swift")
        let source = try String(contentsOf: app, encoding: .utf8)
        let start = try #require(source.range(of: "struct WifiConfirmView"))
        let view = source[start.lowerBound...]
        #expect(view.contains("Banner(kind: .note, text: model.note)"))
        #expect(!view.contains("kind: .warning"))
    }

    private func page(scanned: Bool = false) async throws -> (AppModel, ModuleModel, WifiModel) {
        let e = ScreenEngine()
        var hello = Recorded.privacyHello
        hello.capabilities = ["permissions", wifiNetworksCapability]
        e.helloResult = hello
        e.script("scan", Recorded.privacySteps())
        e.script("wifi_list", [Self.list()])
        e.script("wifi_forget", [Self.event(#"""
            {"type":"wifi_forget_done","request_id":"y","results":[{"id":"w0","name":"a","state":"gone","message":""},
            {"id":"w1","name":"b","state":"still_there","message":"It is still there. It may have come back from iCloud or from a profile of an organization."},
            {"id":"w2","name":"c","state":"unknown","message":"The list could not be read again. List the networks to see."}]}
            """#.replacingOccurrences(of: "\n", with: ""))])
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.chooseScreen("privacy")
        let m = try #require(app.modules.first { $0.isPrivacy })
        if scanned { await m.scan() }
        let w = try #require(m.wifi)
        return (app, m, w)
    }

    private func shot(_ app: AppModel, _ name: String) throws {
        for dark in [false, true] {
            let r = ImageRenderer(content: window(app).frame(width: ScreenPictures.width(Metrics.minWidth), height: Metrics.minHeight)
                .environment(\.colorScheme, dark ? .dark : .light).preferredColorScheme(dark ? .dark : .light))
            r.scale = 1
            let cg = try #require(r.cgImage)
            #expect(cg.width == Int(ScreenPictures.width(Metrics.minWidth)) && cg.height == Int(Metrics.minHeight))
            let png = try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
            #expect(png.count > 10_000)
            try ScreenPictures.write(name, dark ? .dark : .light, png)
        }
    }

    @Test func theListBeforeAScanAtTheLeastWindowSize() async throws {
        let (app, m, w) = try await page()
        #expect(m.state == .start && w.state == .notLoaded)
        w.helperReady = true
        await w.load()
        w.toggle("w0"); w.toggle("w1")
        try shot(app, "wifi-list")
    }

    @Test func theConfirmationAndTheResultAtTheLeastWindowSize() async throws {
        let (app, _, w) = try await page()
        w.helperReady = true
        await w.load()
        for id in ["w0", "w1", "w2"] { w.toggle(id) }
        w.ask()
        try await Task.sleep(for: .milliseconds(Int(ModuleModel.armAfter * 1000) + 30))
        w.refreshArming()
        try shot(app, "wifi-confirm")
        await w.forget()
        guard case .done = w.state else { Issue.record("\(w.state)"); return }
        try shot(app, "wifi-done")
    }

    @Test func theListStandsOnTheResultsAndWithoutAHelper() async throws {
        let (app, m, w) = try await page(scanned: true)
        await w.load()
        #expect(m.state == .results && m.selected.isEmpty)
        try shot(app, "wifi-results")
    }
}
