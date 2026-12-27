import Foundation
import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// "Preen's data" state by state, and the pictures of the pages when data is missing.
@MainActor
private func server(signedIn: Bool = true, reachable: Bool = true, byItself: Bool = false,
                    data: SceneData = SceneData()) async -> ServerModel {
    let store = MemoryPreferenceStore()
    store.set(byItself, forKey: DataUpdateModel.automaticKey)
    let user = signedIn ? AccountUser(id: "usr_1", email: "ada@example.com") : nil
    let server = ServerModel(connector: SceneServer(reachable: reachable, user: user, data: data), store: store,
                             engine: data, managed: NoManaged(), choosable: true)
    await server.look()
    await server.refreshData()
    return server
}

@MainActor private func page(_ server: ServerModel) -> DataPage {
    DataPage.make(server, now: Recorded.now)
}

@MainActor private func wait(_ done: () -> Bool) async throws {
    try await waitUntil("the expected state") { done() }
}

@Suite(.serialized) @MainActor
struct DataPagesTests {
    @Test func notSignedIn() async {
        let p = page(await server(signedIn: false))
        #expect(p.sentence == DataPageText.signInFirst)
        #expect(p.accountLine == DataPageText.notSignedIn)
        #expect(p.why == DataPageText.whySignIn)
        #expect(!p.canCheck && p.next == nil)
    }

    @Test func serverAway() async {
        let p = page(await server(signedIn: false, reachable: false))
        #expect(p.sentence == DataPageText.serverAway)
        #expect(p.why == DataPageText.whyNoServer)
    }

    private func built(_ connector: SceneServer, managed: NoManaged = NoManaged()) async -> DataPage {
        let server = ServerModel(connector: connector, store: MemoryPreferenceStore(), engine: connector.data,
                                 managed: managed, choosable: true)
        await server.look()
        await server.refreshData()
        return page(server)
    }

    @Test func whyAServerIsNotUsableComesFromTheModel() async {
        let missing = await built(SceneServer(problem: .missing))
        #expect(missing.sentence == ServerText.noAccount && missing.why == ServerText.noAccount)
        let unreadable = await built(SceneServer(problem: .unreadable))
        #expect(unreadable.sentence == ServerText.unreadable)
    }

    @Test func aWrongManagedAddressAndAServerWithoutDataSaySo() async {
        let wrong = await built(SceneServer(), managed: NoManaged(values: ["ServerAddress": "no"]))
        #expect(wrong.host == ServerText.managedWrong && wrong.sentence == ServerText.managedWrong)
        #expect(!wrong.offersAccount)
        for user in [nil, AccountUser(id: "usr_1", email: "ada@example.com")] {
            let none = await built(SceneServer(user: user, space: ""))
            #expect(none.sentence == "This server has no data for Preen.")
        }
    }

    @Test func neverLookedThenLooked() async {
        let s = await server()
        #expect(page(s).sentence == "Preen has not looked for newer data yet.")
        #expect(page(s).last == nil)
        #expect(page(s).installed.contains { $0.detail == "Version 1 · 2026-12-24 · Built in" })
        #expect(page(s).installed.contains { $0.detail == "Version 1 · 2026-12-24 · From the server" })
        #expect(page(s).missing.map(\.id) == ["geoip", "blocklist-social"])
        await s.updates?.update(byHand: true)
        #expect(page(s).sentence == "World map could not be updated. The file is not signed by Preen")
        #expect(page(s).last != nil)
        #expect(page(s).installed.contains { $0.detail == "Version 1 · 2026-12-24 · Built in · Up to date" })
        #expect(page(s).missing.allSatisfy { $0.detail.hasSuffix("This server does not have it.") })
        #expect(page(s).why == "This server does not have these.")
    }

    @Test func anotherServerStartsAgainWithoutUpToDate() async {
        let s = await server()
        await s.updates?.update(byHand: true)
        await s.use(address: "https://other.example.com")
        await s.refreshData()
        #expect(s.updates?.lastLook == nil)
        #expect(!page(s).installed.contains { $0.detail.contains("Up to date") })
    }

    @Test func aLookComesAtTheStartOfASignedInPreen() async throws {
        let s = await server(byItself: true)
        try await wait { s.updates?.lastLook != nil }
        s.stop()
    }

    @Test func aLookComesAfterASignIn() async throws {
        let s = await server(signedIn: false, byItself: true)
        #expect(s.updates?.lastLook == nil)
        await s.account?.signIn(email: "ada@example.com", password: "p")
        try await wait { s.updates?.lastLook != nil }
        s.stop()
    }

    @Test func picturesOfTheUpdatesPage() async throws {
        let looked = await server()
        await looked.updates?.update(byHand: true)
        let states: [(String, ServerModel)] = [
            ("signed-in", looked), ("first-start", await server()),
            ("signed-out", await server(signedIn: false)), ("server-away", await server(signedIn: false, reachable: false)),
        ]
        for (name, s) in states {
            for size in [Metrics.minWidth, 1200] {
                try ScreenPictures.keep("data-\(name)-\(Int(size))", view: UpdatesPage(apps: nil, server: s)
                    .environment(\.staticRender, true).environment(\.staticFullHeight, true)
                    .environment(\.windowWidth, size).environment(\.renderNow, Recorded.now)
                    .frame(width: size - Metrics.sidebar(in: size)).background(Palette.base))
            }
        }
    }

    @Test func theRowOfTheAccountSaysWhatAPersonCanDo() async {
        #expect(AccountRow.title(await server()) == "ada@example.com")
        #expect(AccountRow.title(await server(signedIn: false)) == "Sign In")
        #expect(AccountRow.title(await server(signedIn: false, reachable: false)) == "Account")
    }

    /// The account stands at the foot of the sidebar in every state, also in the rail and in a low window.
    @Test func theSidebarShowsTheAccount() async throws {
        let e = ScreenEngine()
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.fourModules,
                                   capabilities: ["memory", "startup"])
        let app = AppModel(client: e, preferences: uiDevPrefs(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.hasPreenData = true
        let states: [(String, ServerModel)] = [
            ("signed-in", await server()), ("signed-out", await server(signedIn: false)),
            ("away", await server(signedIn: false, reachable: false)),
        ]
        for (name, s) in states {
            for rail in [false, true] {
                for height in [320.0, 720] {
                    let recorder = FrameRecorder()
                    let width = rail ? Metrics.railWidth : Metrics.sidebarWidth
                    let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: width, height: height),
                                     styleMask: [.borderless], backing: .buffered, defer: false)
                    w.isReleasedWhenClosed = false
                    w.contentView = NSHostingView(rootView: Sidebar(app: app, rail: rail).environment(s)
                        .frame(width: width, height: height).recordingStill(recorder))
                    w.orderFrontRegardless()
                    w.contentView?.layoutSubtreeIfNeeded()
                    try await wait { recorder.frames["sidebar:account"] != nil }
                    let row = try #require(recorder.frames["sidebar:account"])
                    #expect(row.maxY <= height && row.minY > height - 60, "\(name) rail \(rail) \(height): \(row)")
                    #expect(row.minX >= 0 && row.maxX <= width)
                    w.close()
                }
            }
            try ScreenPictures.keep("sidebar-\(name)", view: Sidebar(app: app).environment(s)
                .environment(\.staticRender, true).frame(height: 620))
        }
    }

    @Test func missingOutlinesAloneTakeTheMapsPlace() async {
        let e = ScreenEngine()
        var none = NetShapesPage(requestID: "n")
        none.available = false
        e.script("net_shapes", [.event(.netShapes(none))])
        let fw = FirewallModel(client: e, ownerCheck: UIOwnerCheck(), places: true)
        await fw.shapes(for: ["KP"])
        #expect(fw.shapesMissing)
    }

    @Test func aListWithoutDataThatIsOffCanBeSwitchedOn() async throws {
        let e = ScreenEngine()
        let off = FwList(id: "blocklist-trackers", on: false, available: false, category: "ads")
        e.script("fw_list", [.event(.fwState(FwState(requestID: "x", enabled: true, active: true, rules: [],
                                                     lists: [off])))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [],
                                   capabilities: ["firewall", firewallListsCapability])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        let fw = app.firewall!
        await fw.load()
        if !fw.isOpen("ads") { fw.toggleOpen("ads") }
        let recorder = FrameRecorder()
        let w = NSWindow(contentRect: NSRect(x: -20_000, y: -20_000, width: 1000, height: 1400),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        defer { w.close() }
        w.contentView = NSHostingView(rootView: FirewallView(model: fw).frame(width: 1000, height: 1400)
            .environment(\.frameRecorder, recorder))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        try await wait { recorder.frames["firewall-list:blocklist-trackers"] != nil }
        let f = try #require(recorder.frames["firewall-list:blocklist-trackers"])
        let h = try #require(w.contentView?.bounds.height)
        try await Mouse.click(w, at: NSPoint(x: f.midX, y: h - f.midY), recorder: recorder)
        try await wait { e.requestTypes.contains("fw_lists") }
    }

    @Test func picturesWithoutCountries() async throws {
        let e = ScreenEngine()
        e.script("net_map", [.event(.netMap(NetMapEvent(requestID: "m", available: false, countries: [], land: [])))])
        e.script("net_snapshot", [.event(.netSnapshot(NetSnapshotEvent(requestID: "x", rows: NetworkScenes.rows,
                                                                        geoData: false, notes: [])))])
        var phishing = FwList(id: "blocklist-phishing", on: true, available: false, category: "security")
        phishing.reason = FirewallText.waitingData
        var korea = FwList(id: "geo-kp", on: true, available: false, category: "geography", country: "KP")
        korea.reason = FirewallText.waitingData
        let rule = FwRule(id: "c1", kind: "country", value: "IR", enforced: false, reason: FirewallText.waitingData)
        e.script("fw_list", [.event(.fwState(FwState(requestID: "x", enabled: true, active: true, rules: [rule],
                                                     lists: [phishing, korea])))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [],
                                   capabilities: ["network", "firewall", firewallListsCapability])
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        let net = app.network!
        await net.loadMap()
        await net.refresh()
        let fw = app.firewall!
        await fw.load()
        #expect(net.mapLacksData)
        #expect(!net.groups.isEmpty)
        #expect(fw.listsWait && fw.countriesWait)
        for size in [Metrics.minWidth, 1200] {
            for (name, view) in [("network", AnyView(NetworkView(model: net, firewall: fw))),
                                 ("firewall", AnyView(FirewallView(model: fw, network: net)))] {
                try ScreenPictures.keep("data-\(name)-no-countries-\(Int(size))", view: view
                    .environment(\.staticRender, true).environment(\.staticFullHeight, true)
                    .environment(\.windowWidth, size).environment(\.renderNow, Recorded.now)
                    .frame(width: size - Metrics.sidebar(in: size)).background(Palette.base))
            }
        }
    }
}
