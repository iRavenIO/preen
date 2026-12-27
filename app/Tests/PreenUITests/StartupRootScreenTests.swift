import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Pictures of the Startup screen with the rows of the whole Mac. The engine is a script: nothing is read, switched or moved.
@Suite(.serialized) @MainActor
struct StartupRootScreenTests {
    private static let daemon = StartupRowBody(
        id: "rt1", kind: "daemon", scope: "system", label: "com.example.app.helper", plist: "/Library/LaunchDaemons/com.example.app.helper.plist",
        app: "com.example.app", appName: "Example", program: "/Library/PrivilegedHelperTools/com.example.app.helper", starts: ["at load"],
        enabled: "on", loaded: "yes", running: "yes", pid: 914, change: "administrator", by: "administrator", signature: "developer-id",
        signedBy: "Example Ltd", actions: ["disable"],
        grants: [StartupGrant(from: "program", name: "Full Disk Access"), StartupGrant(from: "app", name: "Accessibility")], grantsState: "ok")
    private static let gone = StartupRowBody(
        id: "rt3", kind: "daemon", scope: "system", label: "com.example.gone.app.helper", plist: "/Library/LaunchDaemons/com.example.gone.app.helper.plist",
        goneApp: "com.example.gone.app", program: "/Library/PrivilegedHelperTools/com.example.gone.app.helper", programState: "missing", starts: ["at load"],
        enabled: "on", loaded: "yes", running: "no", broken: true, brokenWhy: "its program is missing", change: "administrator",
        by: "administrator", signature: "unsigned", actions: ["disable", "remove"], grantsState: "ok")
    private static let agent = StartupRowBody(
        id: "rt2", kind: "agent", scope: "all-users", label: "com.example.agent", plist: "/Library/LaunchAgents/com.example.agent.plist",
        app: "com.example.app", appName: "Example", program: "/Applications/Example.app/Contents/MacOS/agent", starts: ["at load"],
        enabled: "on", loaded: "yes", running: "yes", pid: 2002, change: "you", by: "administrator", signature: "developer-id",
        signedBy: "Example Ltd", actions: ["disable", "remove"],
        grants: [StartupGrant(from: "app", name: "Accessibility")], grantsState: "ok")
    private static let locked = StartupRowBody(
        id: "rt4", kind: "agent", scope: "all-users", label: "com.apple.x", plist: "/Library/LaunchAgents/com.apple.x.plist",
        program: "/System/Library/x", starts: ["at load"], enabled: "on", loaded: "yes", running: "yes", change: "you",
        whyNot: "apple", locks: ["apple"], by: "administrator", signature: "apple")
    private static let own = StartupRowBody(
        id: "r1", kind: "agent", scope: "user", label: "com.me.agent", plist: "/Users/p/Library/LaunchAgents/com.me.agent.plist",
        program: "/usr/local/bin/tool", starts: ["at load"], enabled: "on", loaded: "yes", running: "yes", change: "you")
    private static let rows = [own, agent, locked, daemon, gone]
    private static let notes = StartupNotes(lines: ["The administrator's list does not hold 2 items of the system folders, so your own rows are shown for them. The administrator's rows are not complete."])

    private func event(_ snapshot: String, _ rows: [StartupRowBody], notes: StartupNotes = StartupRootScreenTests.notes) -> ScreenEngine.Step {
        .event(.startup(StartupEvent(requestID: "x", snapshot: snapshot, taken: "2026-11-17T10:00:00Z", rows: rows, notes: notes)))
    }

    private func scene(_ e: ScreenEngine, clock: TestClock, first: ScreenEngine.Step? = nil) async -> (AppModel, StartupModel) {
        var hello = Recorded.startupHello
        hello.capabilities.append(StartupText.rootCapability)
        e.helloResult = hello
        e.script("startup", [first ?? event("RS1", Self.rows)])
        let app = AppModel(client: e, now: { clock.date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.startupID
        await app.startup!.load()
        return (app, app.startup!)
    }

    @Test func theRowsOfTheWholeMac() async throws {
        let (app, m) = await scene(ScreenEngine(), clock: TestClock())
        #expect(m.snapshot?.rows.count == 5)
        try await snapshot("startup-root-10-startup-root-rows", window(app), tall: true)
    }

    @Test func theSwitchOfADaemon() async throws {
        let clock = TestClock()
        let (app, m) = await scene(ScreenEngine(), clock: clock)
        m.ask(.disable, Self.daemon)
        clock.advance(1)
        #expect(m.pending?.action == .disable)
        try await snapshot("startup-root-11-startup-root-switch-confirm", window(app), tall: true)
    }

    @Test func theRemovalOfABrokenDaemon() async throws {
        let clock = TestClock()
        let (app, m) = await scene(ScreenEngine(), clock: clock)
        m.ask(.remove, Self.gone)
        clock.advance(1)
        #expect(m.pending?.action == .remove)
        try await snapshot("startup-root-12-startup-root-remove-confirm", window(app), tall: true)
    }

    @Test func theResultWithRestore() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await scene(e, clock: clock)
        app.restores.helperReady = true
        e.script("startup_change", [.event(.startupDone(StartupDoneEvent(
            requestID: "x", action: "remove", state: "done", detail: "Moved to the Trash.", label: "com.example.gone.app.helper", kind: "daemon",
            scope: "system", by: "administrator", running: "no", steps: ["bootout system/com.example.gone.app.helper", "move the plist to the Trash"],
            moved: ["/Library/LaunchDaemons/com.example.gone.app.helper.plist"], records: ["m-7"],
            restore: RestoreFacts(available: true, entries: 1, bytes: 1004, attributes: false), stopped: true, refresh: true)))])
        e.script("startup", [event("RS2", Self.rows.filter { $0.id != "rt3" })])
        m.ask(.remove, Self.gone)
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome?.restorable.count == 1)
        try await snapshot("startup-root-13-startup-root-result-restore", window(app), tall: true)
    }

    @Test func aBusyHelperIsNamed() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let list = event("RS1", [Self.own], notes: StartupNotes(lines: ["The startup items of the whole Mac could not be read as administrator: the helper is busy with another job."], rootReason: "busy"))
        let (app, m) = await scene(e, clock: clock, first: list)
        #expect(m.snapshot?.rows.count == 1)
        try await snapshot("startup-root-14-startup-root-helper-failed", window(app), tall: true)
    }
}
