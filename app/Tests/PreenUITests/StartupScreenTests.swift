import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Made-up startup items for the pictures, shaped like the engine's recorded
/// stream (core/serve/testdata/startup/list.out.jsonl) with more kinds.
extension Recorded {
    static let startupHello = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0",
                                         modules: [HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches.")],
                                         capabilities: ["memory", "startup"])

    private static func srow(_ id: String, kind: String = "agent", scope: String = "user", label: String, app: String = "",
                             appName: String = "", program: String = "/usr/local/bin/tool", programState: String = "present",
                             enabled: String = "on", running: String = "no", broken: Bool = false, brokenWhy: String = "",
                             change: String = "you", whyNot: String = "") -> StartupRowBody {
        StartupRowBody(id: id, kind: kind, scope: scope, label: label, app: app, appName: appName, program: program,
                       programState: programState, starts: ["at load"], enabled: enabled,
                       loaded: enabled == "on" ? "yes" : "no", running: running, broken: broken, brokenWhy: brokenWhy,
                       change: change, whyNot: whyNot, locks: whyNot.isEmpty ? [] : [whyNot])
    }

    static let suApple = srow("r1", label: "com.apple.thing", running: "yes", whyNot: "apple")
    static let suAlpha = srow("r2", label: "com.example.alpha", app: "com.example.alpha.app", appName: "Alpha",
                              program: "/Applications/Alpha.app/Contents/MacOS/AlphaHelper", running: "yes")
    static let suBeta = srow("r3", label: "com.example.beta", enabled: "off")
    static let suShared = srow("r4", scope: "all-users", label: "com.example.shared", program: "/Library/Shared/shared-agent")
    static let suDaemon = srow("r5", kind: "daemon", scope: "system", label: "com.example.daemon",
                               program: "/Library/Helper/daemon-bin", change: "administrator")
    static let suDaemonOff = srow("r10", kind: "daemon", scope: "system", label: "com.example.updater",
                                  program: "/Library/Helper/updater", enabled: "off", change: "administrator")
    static let suGamma = srow("r6", kind: "app-service", label: "com.example.gamma.service", app: "com.example.gamma",
                              appName: "Gamma", program: "/Applications/Gamma.app/Contents/MacOS/Gamma", change: "system-settings")
    static let suGone = srow("r7", kind: "login-helper", label: "com.example.gone.helper", program: "", programState: "unknown",
                             enabled: "unknown", broken: true, brokenWhy: "its app is gone", change: "nobody")
    static let suMissing = srow("r8", label: "com.example.missing", program: "/opt/old/missing", programState: "missing",
                                broken: true, brokenWhy: "its program is missing")
    static let suDelta = srow("r9", kind: "app-service", label: "com.example.delta.service", app: "com.example.delta",
                              appName: "Delta", change: "with-app")
    static let suProtected = srow("r11", label: "com.example.vpn", app: "com.example.vpn", appName: "Example VPN", whyNot: "protected")
    static let suRows = [suApple, suAlpha, suBeta, suShared, suDaemon, suDaemonOff, suGamma, suGone, suMissing, suDelta, suProtected]

    static let suNotes = StartupNotes(
        appleJobs: 412, appleJobsKnown: true, staleOverrides: 3, staleOverridesKnown: true,
        openAtLogin: "Open at Login entries are kept by macOS where only an administrator can read them, so they are not listed here. Open System Settings, General, Login Items to see and change them.")

    static func startupEvent(_ snapshot: String = "snap1", rows: [StartupRowBody]? = nil) -> ScreenEngine.Step {
        .event(.startup(StartupEvent(requestID: "x", snapshot: snapshot, taken: "2026-11-15T10:00:00Z",
                                     rows: rows ?? suRows, notes: suNotes)))
    }

    static func startupDone(_ action: String, state: String = "done", reason: String = "", detail: String = "",
                            label: String = "com.example.alpha", trashedTo: String = "") -> ScreenEngine.Step {
        .event(.startupDone(StartupDoneEvent(requestID: "x", action: action, state: state, reason: reason, detail: detail,
                                             label: label, kind: "agent", scope: "user", program: "/usr/local/bin/tool",
                                             trashedTo: trashedTo)))
    }
}

/// Pictures of the Startup screen. They are written to the folder named by
/// PREEN_SCREENS_DIR, as the other screen tests do. Nothing here lists a real
/// startup item or changes one: the engine is a script.
@Suite(.serialized) @MainActor
struct StartupScreenTests {
    private func startupWindow(_ e: ScreenEngine, clock: TestClock = TestClock(), first: ScreenEngine.Step = Recorded.startupEvent())
        async -> (AppModel, StartupModel) {
        e.helloResult = Recorded.startupHello
        e.script("startup", [first])
        let app = AppModel(client: e, now: { clock.date }, memoryTicker: StillTicker(), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.startupID
        let m = app.startup!
        await m.load()
        return (app, m)
    }

    @Test func theEntryIsInTheSidebarOnlyWhenTheEngineOffersStartup() async throws {
        let (app, m) = await startupWindow(ScreenEngine())
        #expect(app.hasStartup && app.startupSelected && m.snapshot?.rows.count == 11)
        let plain = AppModel(client: ScreenEngine(), ownerCheck: UIOwnerCheck())
        await plain.start()
        #expect(!plain.hasStartup)
        try await snapshot("80-startup-list", window(app), tall: true)
    }

    @Test func onlyTheBrokenItems() async throws {
        let (app, m) = await startupWindow(ScreenEngine())
        m.filter = .broken
        #expect(m.sections.flatMap(\.rows).map(\.id).sorted() == ["r7", "r8"])
        try await snapshot("81-startup-broken", window(app), tall: true)
    }

    @Test func searchAndSortByApp() async throws {
        let (app, m) = await startupWindow(ScreenEngine())
        m.search = "example"
        m.sort = .app
        #expect(!m.sections.isEmpty)
        try await snapshot("82-startup-search-sorted-by-app", window(app), tall: true)
    }

    @Test func noItemMatches() async throws {
        let (app, m) = await startupWindow(ScreenEngine())
        m.search = "no such item"
        #expect(m.sections.isEmpty)
        try await snapshot("83-startup-nothing-matches", window(app), tall: true)
    }

    @Test func theSwitchOffConfirmationOfAnAppItem() async throws {
        let clock = TestClock()
        let (app, m) = await startupWindow(ScreenEngine(), clock: clock)
        m.ask(.disable, Recorded.suAlpha)
        #expect(m.pending == StartupPending(row: Recorded.suAlpha, action: .disable))
        clock.advance(1)
        #expect(m.canConfirm)
        try await snapshot("84-startup-confirm-switch-off", window(app), tall: true)
    }

    @Test func theConfirmationBeforeItIsArmed() async throws {
        let (app, m) = await startupWindow(ScreenEngine())
        m.ask(.disable, Recorded.suAlpha)
        #expect(!m.canConfirm)
        try await snapshot("84b-startup-confirm-not-armed", window(app), tall: true)
    }

    @Test func theConfirmationOfAnAgentForAllUsers() async throws {
        let clock = TestClock()
        let (app, m) = await startupWindow(ScreenEngine(), clock: clock)
        m.ask(.disable, Recorded.suShared)
        clock.advance(1)
        #expect(StartupText.confirmWarnings(Recorded.suShared, .disable).contains { $0.contains("only for you") })
        try await snapshot("85-startup-confirm-all-users", window(app), tall: true)
    }

    @Test func theRemoveConfirmation() async throws {
        let clock = TestClock()
        let (app, m) = await startupWindow(ScreenEngine(), clock: clock)
        m.ask(.remove, Recorded.suBeta)
        clock.advance(1)
        #expect(m.pending?.action == .remove)
        try await snapshot("86-startup-confirm-remove", window(app), tall: true)
    }

    @Test func theSwitchedOffOutcome() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await startupWindow(e, clock: clock)
        var off = Recorded.suAlpha; off.enabled = "off"; off.running = "no"; off.loaded = "no"
        e.script("startup_change", [Recorded.startupDone("disable", detail: "switched off, and stopped now")])
        e.script("startup", [Recorded.startupEvent("snap2", rows: Recorded.suRows.map { $0.id == "r2" ? off : $0 })])
        m.ask(.disable, Recorded.suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome?.state == "done" && m.snapshot?.id == "snap2")
        try await snapshot("87-startup-switched-off", window(app), tall: true)
    }

    @Test func theRemovedOutcome() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await startupWindow(e, clock: clock)
        e.script("startup_change", [Recorded.startupDone("remove", detail: "the plist is in your Trash; Put Back in Finder restores it",
                                                         label: "com.example.beta",
                                                         trashedTo: Recorded.home + "/.Trash/com.example.beta.plist")])
        e.script("startup", [Recorded.startupEvent("snap2", rows: Recorded.suRows.filter { $0.id != "r3" })])
        m.ask(.remove, Recorded.suBeta)
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome?.trashedTo.hasSuffix("com.example.beta.plist") == true)
        try await snapshot("88-startup-removed", window(app), tall: true)
    }

    @Test func theListWasOutOfDate() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await startupWindow(e, clock: clock)
        e.script("startup_change", [Recorded.startupDone("disable", state: "refused", reason: "changed",
                                                         detail: "this item was already acted on in this list: look again")])
        e.script("startup", [Recorded.startupEvent("snap2")])
        m.ask(.disable, Recorded.suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.notice == StartupText.outOfDateRead && m.snapshot?.id == "snap2")
        try await snapshot("89-startup-out-of-date", window(app), tall: true)
    }

    @Test func aRefusedChange() async throws {
        let clock = TestClock()
        let e = ScreenEngine()
        let (app, m) = await startupWindow(e, clock: clock)
        e.script("startup_change", [Recorded.startupDone("disable", state: "refused", reason: "this-session",
                                                         detail: "locked: this-session")])
        m.ask(.disable, Recorded.suAlpha)
        clock.advance(1)
        await m.confirm()
        #expect(m.outcome?.state == "refused")
        try await snapshot("90-startup-refused", window(app), tall: true)
    }

    @Test func theEngineIsGone() async throws {
        let (app, m) = await startupWindow(ScreenEngine())
        m.engineDidExit(EngineExit(status: 1))
        #expect(m.engineGone != nil)
        try await snapshot("91-startup-engine-gone", window(app), tall: true)
    }

    @Test func theRecordedStreamRendersAsTheScreen() async throws {
        var dir = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        while !FileManager.default.fileExists(atPath: dir.appendingPathComponent("core/serve/testdata/startup").path), dir.path != "/" {
            dir.deleteLastPathComponent()
        }
        let text = try String(contentsOf: dir.appendingPathComponent("core/serve/testdata/startup/list.out.jsonl"), encoding: .utf8)
        var steps: [ScreenEngine.Step] = []
        for line in text.split(separator: "\n") where !line.isEmpty {
            let s = String(line).replacingOccurrences(of: "\"$DATE\"", with: "\"2026-11-15T10:00:00Z\"")
                .replacingOccurrences(of: "\"$SNAP\"", with: "\"snap1\"")
                .replacingOccurrences(of: "$HOME", with: Recorded.home)
                .replacingOccurrences(of: "$SYS", with: "")
            if case .startup = try EngineEvent.decode(line: Data(s.utf8)) { steps.append(.event(try EngineEvent.decode(line: Data(s.utf8)))) }
        }
        let (app, m) = await startupWindow(ScreenEngine(), first: try #require(steps.first))
        #expect(m.snapshot?.rows.count == 5 && m.sections.map(\.section) == [.agents, .daemons])
        try await snapshot("92-startup-recorded-stream", window(app), tall: true)
    }

    @Test func startupRendersAreRepeatable() async throws {
        let (app, _) = await startupWindow(ScreenEngine())
        let a = try await render("a", window(app), tall: true), b = try await render("b", window(app), tall: true)
        let same = a == b
        #expect(same)
    }
}
