import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of how every page of the sidebar opens (design 2026-12-05): the start state and the loading state,
/// written to the folder named by PREEN_SCREENS_DIR. Scripted engines only: nothing here reads the Mac.
@Suite(.serialized) @MainActor
struct PageStartScreenTests {
    private func app(_ e: ScreenEngine = ScreenEngine()) async -> AppModel {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                   modules: Recorded.overviewModules + [HelloModule(id: "files", title: "Files")],
                                   capabilities: ["overview", "memory", "startup", "network", "firewall", "protect"])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(),
                           preferences: Preferences(store: MemoryPreferenceStore()), home: Recorded.home,
                           ownerCheck: UIOwnerCheck())
        await app.start()
        return app
    }

    @Test func everyStartPage() async throws {
        let a = await app()
        let pages = [AppModel.overviewID, "cleanup", "applications", AppModel.filesID, AppModel.protectionID,
                     "developer", "virtual-machines", "ai-models"]
        for id in pages {
            a.selectedModuleID = id
            try await snapshot("g4-start-\(id)", window(a))
        }
    }

    /// Pages that read before they show anything: no answer has come, so the loading state shows.
    /// The reads are held open: a page whose view reads as it is drawn still has no answer.
    @Test func everyLoadingPage() async throws {
        let e = ScreenEngine()
        for kind in ["memory", "startup", "net_map", "net_snapshot", "fw_list"] { e.script(kind, [.hold]) }
        let a = await app(e)
        for id in [AppModel.memoryID, AppModel.startupID, AppModel.networkID, AppModel.firewallID] {
            a.selectedModuleID = id
            try await snapshot("g4-loading-\(id)", window(a))
        }
    }

    /// Pages whose loading state is their scan: the scan is held open, so the picture shows it running.
    @Test func everyScanningPage() async throws {
        for id in ["cleanup", "developer", "virtual-machines", "ai-models"] {
            let e = ScreenEngine()
            e.script("scan", [.hold])
            let a = await app(e)
            let m = try #require(a.modules.first { $0.id == id })
            a.selectedModuleID = id
            let run = Task { await m.scan() }
            try await waitUntil("the scan of \(id)") { if case .scanning = m.state { true } else { false } }
            try await snapshot("g4-scanning-\(id)", window(a))
            e.finishHeld()
            await run.value
        }
        let e = ScreenEngine()
        e.script("overview_scan", [.hold])
        let a = await app(e)
        let o = try #require(a.overview)
        let run = Task { await o.scan() }
        try await waitUntil("the Overview's scan") { if case .scanning = o.state { true } else { false } }
        try await snapshot("g4-scanning-overview", window(a))
        e.finishHeld()
        await run.value
    }
}
