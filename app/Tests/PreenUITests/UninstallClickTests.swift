import AppKit
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// Clicks the new controls of the quit to uninstall and of the permissions in a
/// real (off-screen) window, the way a person does: a mouse down and a mouse
/// up at one point, through hit testing, aimed with the frame the control
/// reports. The engine is a script; nothing is quit, reset or opened. A button
/// that would open System Settings is checked for its place and size only.
@Suite(.serialized) @MainActor
struct UninstallClickTests {
    private let size = NSSize(width: 1000, height: 900)
    private let recorder = FrameRecorder()

    /// Counts the Dock bounces a view asked for, and says whether Preen is "in front". Nothing bounces.
    @MainActor final class AttentionLog {
        var active = false
        var requests = 0
        var attention: Attention { Attention(isActive: { MainActor.assumeIsolated { self.active } }, request: { MainActor.assumeIsolated { self.requests += 1 } }) }
    }
    private let bounces = AttentionLog()

    private func host<V: View>(_ view: V) async throws -> NSWindow {
        _ = NSApplication.shared
        let rec = recorder
        let attention = bounces.attention
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        let hv = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, rec).environment(\.attention, attention).preferredColorScheme(.dark))
        w.contentView = hv
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(300))
        return w
    }

    private func frame(_ w: NSWindow, _ name: String) -> NSRect? {
        guard let f = recorder.frames[name], let h = w.contentView?.bounds.height else { return nil }
        return NSRect(x: f.minX, y: h - f.maxY, width: f.width, height: f.height)
    }

    private func click(_ w: NSWindow, at p: NSPoint) async throws {
        for type in [NSEvent.EventType.leftMouseDown, .leftMouseUp] {
            let e = try #require(NSEvent.mouseEvent(with: type, location: p, modifierFlags: [],
                                                    timestamp: ProcessInfo.processInfo.systemUptime,
                                                    windowNumber: w.windowNumber, context: nil, eventNumber: 0,
                                                    clickCount: 1, pressure: type == .leftMouseDown ? 1 : 0))
            w.sendEvent(e)
            try await Task.sleep(for: .milliseconds(50))
        }
    }

    private func press(_ w: NSWindow, _ name: String, at part: CGFloat = 0.5) async throws {
        let f = try #require(frame(w, name), "\(name) was not drawn")
        try await click(w, at: NSPoint(x: f.minX + f.width * part, y: f.midY))
        try await Task.sleep(for: .milliseconds(150))
    }

    /// Lets the arming time of a dialog pass: the clock moves and the view's own timer fires.
    private func arm(_ clock: TestClock, _ refresh: () -> Void) async throws {
        clock.advance(1)
        refresh()
        try await Task.sleep(for: .milliseconds(750))
    }

    private func scanned(clock: TestClock = TestClock()) async -> (ScreenEngine, AppModel, ModuleModel) {
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        e.script("permissions", [.event(.permissions(Recorded.permissionsList()))])
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: Recorded.appsHello,
                                   capabilities: Recorded.uninstallCaps)
        let app = AppModel(client: e, now: { clock.date }, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = "applications"
        let m = app.selectedModule!
        await m.scan()
        return (e, app, m)
    }

    private func row(_ m: ModuleModel, _ key: String) throws -> AppRow { try #require(m.appRows.first { $0.id == key }) }

    private func toPlan(_ m: ModuleModel, _ e: ScreenEngine) async throws {
        m.openReview(group: "installed-apps")
        m.toggleUninstall(try row(m, "k3"))
        e.script("plan", [Recorded.quitPlanStep()])
        await m.clean()
    }

    // MARK: The tick of a running app

    @Test func theTickOfARunningAppTakesAClickAndSaysItWillQuit() async throws {
        let (_, _, m) = await scanned()
        m.openReview(group: "installed-apps")
        let r = try row(m, "k3")
        #expect(m.uninstallTick(r).enabled && m.uninstallTick(r).state == .off)
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let f = try #require(frame(w, "uninstall:Mail Plus"), "the tick was not drawn")
        #expect(f.width >= TickBox.target && f.height >= TickBox.target, "target \(f.size)")
        try await click(w, at: NSPoint(x: f.midX, y: f.midY))
        #expect(m.uninstallTick(r).state == .on && m.selected.contains("k3-bundle"))
        #expect(m.plannedQuitApps() == ["k3"] && m.plannedSettingsApps() == ["k3"])
        // Its row says it is open and will be asked to quit.
        #expect(m.uninstallTick(r).reason == ModuleModel.opensFirstNote)
    }

    // MARK: The confirmation

    @Test func thePermissionsAndSettingsTickReplansWithoutThemAndCostsNothing() async throws {
        let clock = TestClock()
        let (e, _, m) = await scanned(clock: clock)
        try await toPlan(m, e)
        #expect(e.appPlanRequests == [.init(quitApps: ["k3"], settingsApps: ["k3"])])
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let f = try #require(frame(w, "settings-tick:Mail Plus"), "the tick was not drawn")
        #expect(f.width >= TickBox.target - 0.5 && f.height >= TickBox.target - 0.5, "target \(f.size)")
        e.script("plan", [Recorded.quitPlanStep(settings: false)])
        try await click(w, at: NSPoint(x: f.midX, y: f.midY))
        try await waitUntil("the second plan") { e.appPlanRequests.count == 2 }
        try await waitUntil("the sheet") { if case .confirmPlan = m.state { true } else { false } }
        #expect(e.appPlanRequests[1] == .init(quitApps: ["k3"], settingsApps: []))
        guard case .confirmPlan(let p) = m.state else { return }
        #expect(!p.apps[0].settingsOn && p.settingsApps.isEmpty)
        #expect(e.appRunRequests.isEmpty && e.requestTypes.filter { $0 == "execute" }.isEmpty, "nothing ran")
    }

    @Test func theMainButtonRunsTheListsOfItsPlanAndNotBeforeItIsArmed() async throws {
        let clock = TestClock()
        let (e, _, m) = await scanned(clock: clock)
        try await toPlan(m, e)
        e.script("execute", [.event(.runDone(RunDoneEvent(requestID: "x", summary: SummaryBody(trashed: 2, quits: 1, settings: 1))))])
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await press(w, "plan-confirm")
        #expect(e.appRunRequests.isEmpty, "the button does nothing until it is armed")
        try await arm(clock) { m.refreshArming() }
        try await press(w, "plan-confirm", at: 0.1)
        try await waitUntil("the run") { !e.appRunRequests.isEmpty }
        #expect(e.appRunRequests == [.init(quitApps: ["k3"], settingsApps: ["k3"])] && e.appRunRequests == e.appPlanRequests)
    }

    @Test func aButtonToSystemSettingsInTheConfirmationHasAFullTargetAndIsNeverClicked() async throws {
        let (e, _, m) = await scanned()
        try await toPlan(m, e)
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let f = try #require(frame(w, "plan-pane:Mail Plus:0"), "the button was not drawn")
        #expect(f.width >= 60 && f.height >= 18, "target \(f.size)")
        #expect(PrivacySettings.address(for: "location").hasPrefix("x-apple.systempreferences:"))
    }

    // MARK: The app that stayed open

    private func card(_ clock: TestClock, force: Bool = true) async throws -> (ScreenEngine, ModuleModel, NSWindow, Task<Void, Never>) {
        let (e, _, m) = await scanned(clock: clock)
        try await toPlan(m, e)
        clock.advance(1)
        e.script("execute", [Recorded.stillOpen(force: force), .hold])
        e.script("quit_decision", [.event(.quitDecided(QuitDecisionEvent(appKey: "k3", decision: "skip", pending: 1)))])
        let t = Task { await m.confirmPlan() }
        try await waitUntil("the card") { m.uninstallRun.card != nil }
        let w = try await host(ModuleView(model: m))
        return (e, m, w, t)
    }

    @Test func theThreeButtonsOfTheCardEachSendOneAnswerWithTheNumberOfTheQuestion() async throws {
        for (frameName, want) in [("quit-try-again", QuitAnswer.tryAgain), ("quit-skip", .skip)] {
            let clock = TestClock()
            let (e, _, w, t) = try await card(clock)
            for n in ["quit-try-again", "quit-force", "quit-skip"] {
                let f = try #require(frame(w, n), "\(n) was not drawn")
                #expect(f.width >= 80 && f.height >= 24, "\(n) target \(f.size)")
            }
            try await press(w, frameName, at: 0.9)
            #expect(e.quitDecisions.count == 1 && e.quitDecisions[0].pending == 1 && e.quitDecisions[0].decision == want, "\(frameName)")
            w.close(); e.finishHeld(); await t.value
        }
        // Force Quit… only opens its confirmation: it sends nothing.
        let clock = TestClock()
        let (e, m, w, t) = try await card(clock)
        try await press(w, "quit-force")
        #expect(m.uninstallRun.forceDialog?.pending == 1 && e.quitDecisions.isEmpty)
        w.close(); m.cancelForceQuit(); e.finishHeld(); await t.value
    }

    @Test func theForceQuitConfirmationCancelsByDefaultAndSendsOnlyAfterItIsArmed() async throws {
        let clock = TestClock()
        let (e, m, w, t) = try await card(clock)
        try await press(w, "quit-force")
        let cancel = try #require(frame(w, "force-cancel")), go = try #require(frame(w, "force-confirm"))
        #expect(cancel.width >= 60 && go.width >= 60 && cancel.maxX <= go.minX + 1, "Cancel sits before Force Quit")
        // Unarmed: a click does nothing.
        try await press(w, "force-confirm")
        #expect(e.quitDecisions.isEmpty && m.uninstallRun.forceDialog != nil)
        // Cancel sends nothing and closes the dialog; the question stays.
        try await press(w, "force-cancel")
        #expect(e.quitDecisions.isEmpty && m.uninstallRun.forceDialog == nil && m.uninstallRun.card?.pending == 1)
        // Open it again, wait for the arming time, and answer: exactly one force with the card's number.
        try await press(w, "quit-force")
        e.script("quit_decision", [.event(.quitDecided(QuitDecisionEvent(appKey: "k3", decision: "force", pending: 1)))])
        try await arm(clock) { m.refreshForceArming() }
        try await press(w, "force-confirm", at: 0.8)
        #expect(e.quitDecisions.count == 1 && e.quitDecisions[0].decision == .force && e.quitDecisions[0].pending == 1)
        try await press(w, "force-confirm")
        #expect(e.quitDecisions.count == 1, "one click, one request")
        w.close(); e.finishHeld(); await t.value
    }

    @Test func returnNeverAnswersForceQuit() async throws {
        let clock = TestClock()
        let (e, m, w, t) = try await card(clock)
        try await press(w, "quit-force")
        try await arm(clock) { m.refreshForceArming() }
        #expect(m.canConfirmForceQuit, "armed, so a click would work")
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            let key = try #require(NSEvent.keyEvent(with: type, location: .zero, modifierFlags: [],
                                                    timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber,
                                                    context: nil, characters: "\r", charactersIgnoringModifiers: "\r",
                                                    isARepeat: false, keyCode: 36))
            w.sendEvent(key)
            try await Task.sleep(for: .milliseconds(100))
        }
        #expect(e.quitDecisions.isEmpty, "Return sent an answer")
        w.close(); m.cancelForceQuit(); e.finishHeld(); await t.value
    }

    @Test func noForceQuitButtonWhenTheEngineDoesNotOfferIt() async throws {
        let clock = TestClock()
        let (e, _, w, t) = try await card(clock, force: false)
        #expect(frame(w, "quit-force") == nil && frame(w, "quit-skip") != nil)
        w.close(); e.finishHeld(); await t.value
    }

    // MARK: Permissions

    @Test func resetPermissionsAsksWithADryRunThenSendsTheRealRequestAfterOneArmedYes() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        e.script("permissions_reset", [Recorded.resetDry([("kTCCServiceCamera", "Camera"), ("kTCCServiceMicrophone", "Microphone"),
                                                           ("kTCCServiceScreenCapture", "ScreenCapture")])])
        m.openReview(group: "installed-apps")
        m.expandedApps = ["k1"]
        await app.permissions?.refresh()
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let b = try #require(frame(w, "reset-permissions:Pixel Studio"), "Reset Permissions was not drawn")
        #expect(b.width >= 100 && b.height >= 20)
        try await press(w, "reset-permissions:Pixel Studio")
        try await waitUntil("the dry run") { e.permissionResets.count == 1 }
        #expect(e.permissionResets[0].dryRun && e.permissionResets[0].services == ["kTCCServiceCamera", "kTCCServiceMicrophone", "kTCCServiceScreenCapture"])
        try await waitUntil("the confirmation") { if case .confirm? = app.permissions?.reset { true } else { false } }
        // Cancel is the way out and sends nothing.
        try await press(w, "reset-cancel")
        #expect(app.permissions?.reset == nil && e.permissionResets.count == 1)
        try await press(w, "reset-permissions:Pixel Studio")
        try await waitUntil("the second dry run") { e.permissionResets.count == 2 }
        try await waitUntil("the confirmation again") { if case .confirm? = app.permissions?.reset { true } else { false } }
        // Not armed: nothing is sent.
        try await press(w, "reset-confirm")
        #expect(e.permissionResets.count == 2)
        e.script("permissions_reset", [Recorded.resetReal([("kTCCServiceCamera", "Camera", "gone"), ("kTCCServiceMicrophone", "Microphone", "gone"),
                                                            ("kTCCServiceScreenCapture", "ScreenCapture", "gone")])])
        try await arm(clock) { app.permissions?.refreshArming() }
        try await press(w, "reset-confirm", at: 0.9)
        try await waitUntil("the real request") { e.permissionResets.count == 3 }
        #expect(!e.permissionResets[2].dryRun && e.permissionResets[2].services == e.permissionResets[1].services)
    }

    @Test func theButtonToSystemSettingsOfARowHasAFullTargetAndIsNeverClicked() async throws {
        let (_, app, m) = await scanned()
        m.openReview(group: "installed-apps")
        m.expandedApps = ["k1"]
        await app.permissions?.refresh()
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        let f = try #require(frame(w, "app-pane:r10"), "the button of Location Services was not drawn")
        #expect(f.width >= 100 && f.height >= 18, "target \(f.size)")
    }

    @Test func thePermissionsFilterIsOnlyOfferedWithTheCapability() async throws {
        let (_, _, m) = await scanned()
        m.openReview(group: "installed-apps")
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        #expect(m.permissions != nil)
        let e = ScreenEngine()
        e.script("scan", Recorded.appsScan())
        let app = AppModel(client: e, preferences: Preferences(store: MemoryPreferenceStore()), ownerCheck: UIOwnerCheck())
        await app.start()
        #expect(app.permissions == nil && app.modules.allSatisfy { $0.permissions == nil && !$0.supportsQuitToUninstall })
    }

    // MARK: U9 and U10 review

    /// A key press to the window: down and up.
    private func key(_ w: NSWindow, _ code: UInt16, _ chars: String) async throws {
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            let k = try #require(NSEvent.keyEvent(with: type, location: .zero, modifierFlags: [],
                                                  timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber,
                                                  context: nil, characters: chars, charactersIgnoringModifiers: chars,
                                                  isARepeat: false, keyCode: code))
            w.sendEvent(k)
            try await Task.sleep(for: .milliseconds(100))
        }
    }

    @Test func theResetYesArmsByItselfWhenTheDryRunAnswersAfterTheDialogHasBeenUpForAWhile() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        // The dry run is out and does not answer for a while.
        e.script("permissions_reset", [.hold])
        m.openReview(group: "installed-apps")
        m.expandedApps = ["k1"]
        await app.permissions?.refresh()
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await press(w, "reset-permissions:Pixel Studio")
        try await waitUntil("the dry run is out") { e.permissionResets.count == 1 }
        // Longer than the arming time passes while the dialog says it is checking.
        try await Task.sleep(for: .milliseconds(1000))
        if case .event(let ev) = Recorded.resetDry([("kTCCServiceCamera", "Camera"), ("kTCCServiceMicrophone", "Microphone")]) { e.pushHeld(ev) }
        e.finishHeld()
        try await waitUntil("the confirmation") { if case .confirm? = app.permissions?.reset { true } else { false } }
        // The clock moves and the view's own timer fires: nothing calls refreshArming here.
        clock.advance(1)
        try await Task.sleep(for: .milliseconds(850))
        e.script("permissions_reset", [Recorded.resetReal([("kTCCServiceCamera", "Camera", "gone"), ("kTCCServiceMicrophone", "Microphone", "gone")])])
        try await press(w, "reset-confirm", at: 0.9)
        try await waitUntil("the real request") { e.permissionResets.count == 2 }
        let sent = e.permissionResets
        #expect(sent.count == 2, "the yes never armed: \(sent.count) requests")
        if sent.count == 2 { #expect(!sent[1].dryRun && sent[1].services == ["kTCCServiceCamera", "kTCCServiceMicrophone"]) }
    }

    @Test func theResetYesDoesNothingBeforeItsArmingTimeEvenWhenThePointerIsOnIt() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        e.script("permissions_reset", [Recorded.resetDry([("kTCCServiceCamera", "Camera")])])
        m.openReview(group: "installed-apps")
        m.expandedApps = ["k1"]
        await app.permissions?.refresh()
        let w = try await host(ModuleView(model: m)); defer { w.close() }
        try await press(w, "reset-permissions:Pixel Studio")
        try await waitUntil("the confirmation") { if case .confirm? = app.permissions?.reset { true } else { false } }
        try await Task.sleep(for: .milliseconds(850))
        // The view's timer has fired, but the model's clock has not moved: not armed.
        try await press(w, "reset-confirm")
        #expect(e.permissionResets.count == 1, "a click before the time of the confirmation is over sent \(e.permissionResets.count) requests")
    }

    @Test func escapeOnTheCardSendsNothingAndTheCardStays() async throws {
        let clock = TestClock()
        let (e, m, w, t) = try await card(clock)
        defer { w.close() }
        try await key(w, 53, "\u{1b}")
        #expect(e.quitDecisions.isEmpty, "Escape sent an answer")
        #expect(m.uninstallRun.card?.pending == 1 && m.uninstallRun.forceDialog == nil)
        // Escape in the Force Quit confirmation cancels it and sends nothing either.
        try await press(w, "quit-force")
        #expect(m.uninstallRun.forceDialog != nil)
        try await key(w, 53, "\u{1b}")
        #expect(m.uninstallRun.forceDialog == nil && e.quitDecisions.isEmpty && m.uninstallRun.card != nil)
        e.finishHeld(); await t.value
    }

    @Test func theDockBouncesOncePerQuestionOnlyWhenPreenIsNotInFront() async throws {
        let clock = TestClock()
        bounces.active = false
        let (e, m, w, t) = try await card(clock)
        defer { w.close() }
        try await waitUntil("the bounce") { bounces.requests == 1 }
        try await Task.sleep(for: .milliseconds(300))
        #expect(bounces.requests == 1, "one question, one bounce: \(bounces.requests)")
        // A new question of the engine is a new bounce.
        e.pushHeld(Recorded.stillOpenEvent(2))
        try await waitUntil("the second bounce") { bounces.requests == 2 }
        #expect(m.uninstallRun.card?.pending == 2)
        e.finishHeld(); await t.value
        // In front: no bounce.
        let c2 = TestClock()
        bounces.active = true; bounces.requests = 0
        let (e2, _, w2, t2) = try await card(c2)
        defer { w2.close() }
        try await Task.sleep(for: .milliseconds(400))
        #expect(bounces.requests == 0, "Preen was in front and still bounced")
        e2.finishHeld(); await t2.value
    }

    @Test func aStepThatDidNotGoWellDoesNotGetAGreenCheck() async throws {
        #expect(UninstallRunView.symbol(.good) == "checkmark.circle.fill")
        #expect(UninstallRunView.symbol(.warn) == "exclamationmark.triangle.fill" && UninstallRunView.symbol(.note) == "info.circle")
        #expect(UninstallRunView.tint(.warn) != UninstallRunView.tint(.good))
    }

    @Test func theQuitQuestionOfTheMenuNamesTheAppThatIsWaiting() async throws {
        let clock = TestClock()
        let (e, app, m) = await scanned(clock: clock)
        try await toPlan(m, e)
        let base = app.quitAlertText
        #expect(!base.contains("waiting for your answer"))
        clock.advance(1)
        e.script("execute", [Recorded.stillOpen(), .hold])
        let t = Task { await m.confirmPlan() }
        try await waitUntil("the card") { m.uninstallRun.card != nil }
        #expect(app.quitAlertText.hasPrefix("Mail Plus is still open and Preen is waiting for your answer."), Comment(rawValue: app.quitAlertText))
        #expect(app.quitAlertText.hasSuffix(base))
        e.finishHeld(); await t.value
    }

    // MARK: U9 and U10 review: the layout

    private func planOf(_ names: [String]) -> AppPlanPreview {
        let apps = names.enumerated().map { i, n in
            AppPlanApp(id: "k\(i)", name: n, appID: "com.example.n\(i)", path: "/Applications/\(n).app", mode: .uninstall, acceptedIDs: ["b\(i)"],
                       itemCount: 3, bytes: 1_000_000, bundleRefusal: nil, refused: [], notSelectedCount: 0, notSelectedBytes: 0)
        }
        return AppPlanPreview(apps: apps, shared: [], leftoverCount: 0, leftoverBytes: 0, otherRefused: [], dryRun: false)
    }

    @Test func theSheetIsAsTallAsItsContentUpToItsLimitAndScrollsBeyond() async throws {
        let (_, _, m) = await scanned()
        // One app: the content is the height of its card, not a fixed 420.
        let one = try await host(AppPlanView(model: m, preview: planOf(["Mail Plus"]))); defer { one.close() }
        let content = try #require(frame(one, "plan-content")), card = try #require(frame(one, "plan-card:Mail Plus"))
        #expect(content.height < 420 - 20, "the content area is \(content.height) high")
        #expect(abs(content.height - card.height) < 2, "content \(content.height), card \(card.height)")
        // Many apps: it stops at the limit and scrolls.
        let many = try await host(AppPlanView(model: m, preview: planOf((0..<9).map { "App Number \($0)" }))); defer { many.close() }
        let big = try #require(frame(many, "plan-content"))
        #expect(abs(big.height - 420) < 2, "the content area is \(big.height) high")
    }

    @Test func thePermissionsFilterHasNoCleanButtonAndKeepsItsWayBack() async throws {
        let (_, app, m) = await scanned()
        m.openReview(group: "installed-apps")
        await app.permissions?.refresh()
        let all = try await host(ModuleView(model: m))
        #expect(frame(all, "apps-main-button") != nil && frame(all, "apps-back") != nil, "the other filters keep their footer")
        all.close()
        // A new window and a clean recorder: a frame of a view that has gone stays in the recorder.
        recorder.frames = [:]
        m.appFilter = .permissions
        let perm = try await host(ModuleView(model: m)); defer { perm.close() }
        #expect(frame(perm, "apps-main-button") == nil, "there is nothing to clean on the permissions list")
        let back = try #require(frame(perm, "apps-back"), "the way back is gone")
        #expect(back.width >= 60 && back.height >= 24)
    }
}
