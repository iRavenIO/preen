import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The scanning screen while Malware runs, and the summary with its Network card. The engine is a script:
/// nothing is scanned, and pf is never touched. Pictures go to PREEN_SCREENS_DIR.
@Suite(.serialized) @MainActor
struct OverviewNetworkScreenTests {
    static let hello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.overviewModules,
                                  capabilities: ["overview", "memory", "startup", "protect", "network", "firewall"])

    static func blocked(_ seq: Int, list: String? = nil, rule: String? = nil) -> NetRequest {
        var r = NetRequest(seq: seq, at: Recorded.now.addingTimeInterval(-Double(seq)), host: "h\(seq).example",
                           ip: "203.0.113.\(seq)", country: "US", countryName: "United States", blocked: true,
                           blockedBy: nil, name: nil, app: nil)
        r.blockedList = list
        r.blockedRule = rule
        return r
    }

    @Test func testScanningShowsMalwareRunning() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanSteps())
        e.script("protect_scan", [.hold])
        let (app, m) = await overviewWindow(e, hello: Self.hello)
        let t = Task { await m.scan() }
        try await waitUntil("Malware runs") { m.threats?.phase == .scanning }
        #expect(m.state == .scanning, "the scanning screen stays while Malware runs")
        #expect(m.scanRows.first { $0.id == "protection" }?.state == .running)
        try await snapshot("overview-network-scanning-malware", window(app), tall: true)
        e.finishHeld()
        await t.value
    }

    @Test func testSummaryShowsNetworkCard() async throws {
        let e = ScreenEngine()
        e.script("overview_scan", Recorded.ovScanSteps())
        e.script("protect_scan", Recorded.ovThreatScanSteps())
        let state = FwState(requestID: "x", enabled: true, active: true,
                            rules: [FwRule(id: "r1", kind: "domain", value: "tracker.example")],
                            lists: [FwList(id: "malware", on: true, category: "security"),
                                    FwList(id: "phishing", on: true, category: "security"),
                                    FwList(id: "cryptomining", on: true, category: "security"),
                                    FwList(id: "trackers", on: false, category: "ads")])
        e.script("fw_list", [.event(.fwState(state))])
        let (app, m) = await overviewWindow(e, hello: Self.hello)
        await m.scan()
        guard case .summary = m.state else { Issue.record("not at the summary: \(m.state)"); return }
        #expect(!m.cards.contains { $0.kind == .network }, "no card before the Firewall's state is known")
        let fw = try #require(app.firewall)
        await fw.load()
        m.blockedRequests = { [Self.blocked(1, list: "malware"), Self.blocked(2, list: "phishing"),
                               Self.blocked(3, rule: "r1"), Self.blocked(4)] }
        let cards = m.cards
        let i = try #require(cards.firstIndex { $0.kind == .network })
        #expect(i > 0 && cards[i - 1].kind == .threats, "the Network card follows the Threats card")
        let c = cards[i]
        #expect(c.title == "Network" && c.headline == "4 blocked" && c.detail == "Since Preen started watching.")
        #expect(c.lines.map(\.text) == ["Security: 3 on, 2 blocked", "Custom: 1 on, 1 blocked", "Unknown list: 1 blocked"])
        #expect(c.review?.screen == AppModel.firewallID)
        #expect(c.state == .normal, "no warning look")
        try await snapshot("overview-network-summary-network", window(app), tall: true)
    }
}
