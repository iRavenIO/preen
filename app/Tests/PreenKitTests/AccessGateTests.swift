import Foundation
import Testing
@testable import PreenKit

@MainActor
struct AccessGateTests {
    let locs = [
        StatusLocation(id: "trash", title: "Trash", state: "not readable"),
        StatusLocation(id: "downloads", title: "Downloads", state: "not readable"),
        StatusLocation(id: "caches", title: "Caches", state: "readable"),
        StatusLocation(id: "x", title: "Other", state: "not present"),
    ]

    @Test func deniedShowsFirstLaunchWithUnreadableTitles() {
        #expect(AccessGate.screen(access: .denied, locations: locs, continued: false)
                == .firstLaunch(unreadable: ["Trash", "Downloads"]))
    }

    @Test func grantedAndUnknownShowNothing() {
        #expect(AccessGate.screen(access: .granted, locations: locs, continued: false) == .none)
        #expect(AccessGate.screen(access: .unknown, locations: locs, continued: false) == .none)
    }

    @Test func continuingHidesIt() {
        #expect(AccessGate.screen(access: .denied, locations: locs, continued: true) == .none)
    }

    @Test func deniedWithoutLocationsStillShows() {
        #expect(AccessGate.screen(access: .denied, locations: [], continued: false) == .firstLaunch(unreadable: []))
    }

    @Test func emptyTitleFallsBackToId() {
        let l = [StatusLocation(id: "trash", title: "", state: "not readable")]
        #expect(AccessGate.screen(access: .denied, locations: l, continued: false) == .firstLaunch(unreadable: ["trash"]))
    }

    @Test func appModelFlowDeniedContinueThenGranted() async {
        let e = ScriptedEngine()
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "denied", locations: locs)))])
        let app = AppModel(client: e)
        await app.start()
        #expect(app.accessScreen == .firstLaunch(unreadable: ["Trash", "Downloads"]))
        app.continueWithoutAccess()
        #expect(app.accessScreen == .none)
        // Coming back to the front asks again; granted keeps it hidden.
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted", locations: locs)))])
        await app.recheckAccess()
        #expect(app.access == .granted)
        #expect(app.accessScreen == .none)
        await app.shutdown()
    }

    @Test func screenGoesAwayWhenAccessTurnsGranted() async {
        let e = ScriptedEngine()
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "denied", locations: locs)))])
        let app = AppModel(client: e)
        await app.start()
        #expect(app.accessScreen != .none)
        e.script("status", [.event(.status(StatusEvent(requestID: "x", fullDiskAccess: "granted")))])
        await app.recheckAccess()
        #expect(app.accessScreen == .none)
        await app.shutdown()
    }
}

@MainActor
@Suite(.timeLimit(.minutes(2))) struct ScanStallTests {
    @Test func stallsAfterFiveQuietSecondsAndClearsOnEvent() async {
        let e = ScriptedEngine()
        e.script("scan", [.hold])
        let clock = Clock()
        let m = makeModel(e, clock: clock)
        let t = Task { await m.scan() }
        await waitUntil("scanning") { if case .scanning = m.state { true } else { false } }
        m.refreshStall()
        #expect(!m.scanLooksStalled)
        clock.advance(4)
        m.refreshStall()
        #expect(!m.scanLooksStalled)
        clock.advance(1)
        m.refreshStall()
        #expect(m.scanLooksStalled)
        e.push(.progress(ProgressEvent(requestID: "x", items: 1, bytes: 1)))
        await waitUntil("event seen") { !m.scanLooksStalled }
        clock.advance(6)
        m.refreshStall()
        #expect(m.scanLooksStalled)
        e.push(.item(ItemEvent(requestID: "x", item: item("a", size: 7))))
        await waitUntil("item seen") { !m.scanLooksStalled }
        e.finishHeld()
        await finish(t)
        clock.advance(60)
        m.refreshStall()
        #expect(!m.scanLooksStalled)
    }

    @Test func notStalledOutsideScanning() async {
        let (m, _, clock) = await scanned()
        clock.advance(60)
        m.refreshStall()
        #expect(!m.scanLooksStalled)
    }
}
