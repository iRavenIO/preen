import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// What real-time protection found, on the Protection page and in the menu bar. The helper and the engine are
// scripts and no request leaves the test.

private func found(_ id: String, _ name: String = "evil", folder: String = "/Users/someone/Downloads",
                   held: Bool = true, started: Bool = false, kept: Bool = false) -> [String: Any] {
    ["id": id, "path": "\(folder)/\(name)", "family": held ? "OSX.Evil" : "Adload", "group": held ? "malware" : "unwanted",
     "severity": "malware", "source": "preen", "description": "", "sha256": "aa", "held": held && !kept, "kept": kept, "started": started, "by": "file",
     "kept_lasts": true, "found": Int(Recorded.now.timeIntervalSince1970) - 3600,
     "last_stopped": held ? Int(Recorded.now.timeIntervalSince1970) - 60 : 0, "stopped": held ? 2 : 0]
}

private final class ListHelper: HelperClient, @unchecked Sendable {
    private let lock = NSLock()
    private var ops: [String] = []
    var list: [[String: Any]] = []
    var more = 0
    func count(_ op: String) -> Int { lock.withLock { ops.filter { $0 == op }.count } }
    func ownTeam() -> String? { "ABCDE12345" }
    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> {
        let sent = (try? JSONSerialization.jsonObject(with: request.json)) as? [String: Any] ?? [:]
        let asked = sent.compactMapValues { $0 as? String }
        let op = asked["op"] ?? ""
        lock.withLock { ops.append(op) }
        var o: [String: Any] = switch op {
        case "monitor_status":
            ["type": "monitor_status", "connected": true, "build": "1", "state": "on", "gaps": 0, "missed": 0, "found_seq": 1]
        case "monitor_found": ["type": "monitor_found", "seq": 1, "more": lock.withLock { more }, "items": lock.withLock { list }]
        default: ["type": "ok"]
        }
        o["id"] = request.id
        return .success(HelperReply(events: [], reply: (try? JSONSerialization.data(withJSONObject: o)) ?? Data()))
    }
}

private final class OnService: MonitorService, @unchecked Sendable {
    var isBundled: Bool { true }
    var inApplications: Bool { true }
    var on = true
    func installed() async -> MonitorInstall { on ? .enabled(build: "1") : MonitorInstall.none }
    func activate(needsApproval: @escaping @Sendable () -> Void) async throws -> MonitorOutcome { .done }
    func deactivate() async throws -> MonitorOutcome { .done }
}

private final class AskedOwner: OwnerCheck, @unchecked Sendable {
    private let lock = NSLock()
    private var asked: [String] = []
    var result = OwnerCheckResult.approved
    var reasons: [String] { lock.withLock { asked } }
    func confirm(reason: String) async -> OwnerCheckResult { lock.withLock { asked.append(reason); return result } }
}

private struct NoPoster: AlertPoster {
    func allowed() async -> Bool { false }
    func ask() async -> Bool { false }
    func post(_ alert: PostedAlert) async {}
}

@MainActor private var keptAlive: [AnyObject] = []
private let evilPath = "/Users/someone/Downloads/evil"

@MainActor
private struct Page {
    let engine = ScreenEngine()
    let helper = ListHelper()
    let owner = AskedOwner()
    let app: AppModel
    let found: MonitorFoundModel
    let protection: ProtectionModel

    let service = OnService()

    init(_ list: [[String: Any]], more: Int = 0, caps: [String] = []) async {
        helper.list = list
        helper.more = more
        engine.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup")
        ], capabilities: ["protect", "protect-file"] + caps)
        app = AppModel(client: engine, now: { Recorded.now }, memoryTicker: StillTicker(), ownerCheck: owner)
        await app.start()
        app.selectedModuleID = AppModel.protectionID
        protection = app.protection!
        let monitor = MonitorModel(service: service, client: helper, ownerCheck: owner, helper: { .ready },
                                   appBuild: "1", now: { Recorded.now }, ticker: StillTicker(), limits: StillTicker())
        app.monitor = monitor
        self.found = MonitorFoundModel(app: app, client: engine, poster: NoPoster(), system: FixedSystemState(),
                                       now: { Recorded.now }, inFront: { true })
        app.monitorFound = self.found
        await monitor.refresh()
        await self.found.load()
        keptAlive.append(app)
    }

    var view: ProtectionView { ProtectionView(model: protection, found: found) }

    func script(_ choice: ProtectChoice = .quarantine) {
        engine.script("protect_file", [.event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1",
            findings: [ProtectFinding(id: "f1", path: evilPath, size: 1, sha256: "aa", group: .malware, family: "OSX.Evil")])))])
        engine.script("protect_plan", [.event(.protectPlanDone(ProtectPlanDoneEvent(requestID: "x", plan: "pl1",
            expiresIn: 600, items: [ProtectPlanItem(findingID: "f1", path: evilPath, group: .malware, choice: choice)])))])
        engine.script("protect_execute", [.event(.protectExecuteDone(ProtectExecuteDoneEvent(requestID: "x", done: 1)))])
    }

    func sent(_ type: String) -> Int { engine.requestTypes.filter { $0 == type }.count }
}

@MainActor private let three = [found("a"), found("b", "stealer"), found("c", "adware", held: false)]
@MainActor private let five = three + [found("d", "miner"), found("e", "bundle", held: false)]
@MainActor private let long = found("a", String(repeating: "very-long-name-", count: 12) + "evil",
                         folder: "/Users/someone/" + String(repeating: "deeply nested folder/", count: 12) + "end")

@Suite(.serialized) @MainActor
struct MonitorFoundScreenTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View, size: NSSize = NSSize(width: 1000, height: 1400)) async throws -> NSWindow {
        TestApp.start()
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).recordingStill(recorder).preferredColorScheme(.dark))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(400))
        try await settle(w, recorder)
        return w
    }

    private func click(_ w: NSWindow, _ name: String) async throws {
        try await waitUntil("\(name) drawn") { recorder.frames[name] != nil }
        try await Task.sleep(for: .milliseconds(250))
        // A report comes when the engine answers, not with the click before it: its button may still be on its way to its place.
        try await settle(w, recorder)
        let r = try #require(recorder.frames[name])
        let h = try #require(w.contentView?.bounds.height)
        let p = NSPoint(x: r.midX, y: h - r.midY)
        try await Mouse.click(w, at: p, recorder: recorder)
        try await Task.sleep(for: .milliseconds(250))
    }

    private var rows: Int { recorder.frames.keys.filter { $0.hasPrefix("found-name:") }.count }

    @Test func noCardWhenThereIsNothing() async throws {
        let p = await Page([])
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.frames["found-card"] == nil)
    }

    @Test(arguments: [(1, 1), (3, 3), (5, 3)]) func theCardShowsAtMostThreeRows(count: Int, shown: Int) async throws {
        let p = await Page(Array(five.prefix(count)))
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.frames["found-card"] != nil && rows == shown)
        #expect((recorder.frames["found-show-all"] != nil) == (count > 3))
        if count > 3 {
            try await click(w, "found-show-all")
            try await waitUntil("all rows") { rows == count }
        }
    }

    @Test func bothGroupsShow() async throws {
        let p = await Page(three)
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-group:\(MonitorText.stoppedBy)"] == "2")
        #expect(recorder.marks["found-group:\(MonitorText.foundBy)"] == "1")
    }

    @Test(arguments: ["found-quarantine:a", "found-delete:a"]) func anActionButtonAsksTheEngineOnce(button: String) async throws {
        let p = await Page([found("a")])
        p.script()
        let w = try await host(p.view); defer { w.close() }
        try await click(w, button)
        try await waitUntil("the request") { !p.found.busy || p.found.action?.phase == .confirming }
        #expect(p.sent("protect_file") == 1 && p.helper.count("monitor_keep") == 0)
    }

    @Test func theConfirmationGoesThroughTheFoundModel() async throws {
        let p = await Page([found("a")])
        p.script()
        p.owner.result = .refused
        let w = try await host(p.view); defer { w.close() }
        try await click(w, "found-quarantine:a")
        try await waitUntil("the confirmation") { p.found.action?.phase == .confirming }
        #expect(p.found.action?.plan?.items.map(\.path) == [evilPath])
        try await click(w, "protection-confirm")
        try await waitUntil("the refusal") { recorder.marks["protection-owner-line"] == OwnerText.notApproved }
        #expect(p.sent("protect_execute") == 0 && p.owner.reasons == [MonitorText.actReason(delete: false)])
        p.owner.result = .approved
        try await click(w, "protection-confirm")
        try await waitUntil("the report") { p.found.action?.phase == .done }
        #expect(p.sent("protect_execute") == 1 && p.owner.reasons.count == 2)
        try await click(w, "found-done")
        try await waitUntil("the end") { p.found.action == nil }
    }

    @Test func cancelOfTheConfirmationRunsNothing() async throws {
        let p = await Page([found("a")])
        p.script()
        let w = try await host(p.view); defer { w.close() }
        try await click(w, "found-quarantine:a")
        try await waitUntil("the confirmation") { p.found.action?.phase == .confirming }
        try await click(w, "protection-cancel")
        #expect(p.found.action == nil && p.sent("protect_execute") == 0 && p.owner.reasons.isEmpty)
    }

    @Test func keepAsksFirstThenKeepsOnceAndUndoTakesItBack() async throws {
        let p = await Page([found("a")])
        let w = try await host(p.view); defer { w.close() }
        try await click(w, "found-keep:a")
        #expect(recorder.marks["found-keep-title"] == "Keep evil?" && p.helper.count("monitor_keep") == 0)
        try await click(w, "found-keep-cancel")
        #expect(p.helper.count("monitor_keep") == 0 && p.owner.reasons.isEmpty)
        try await click(w, "found-keep:a")
        p.helper.list = [found("a")]
        try await click(w, "found-keep-confirm")
        try await waitUntil("kept") { p.found.lastKept != nil && !p.found.busy }
        #expect(p.helper.count("monitor_keep") == 1 && p.owner.reasons == [MonitorText.keepReason])
        try await click(w, "found-undo")
        try await waitUntil("undone") { p.found.lastKept == nil }
        #expect(p.helper.count("monitor_unkeep") == 1)
    }

    /// The main button of the question about Keep is the safe one: it keeps nothing and asks before it acts.
    @Test func quarantineInsteadLeavesKeepAndAsks() async throws {
        let p = await Page([found("a")])
        p.script()
        let w = try await host(p.view); defer { w.close() }
        try await click(w, "found-keep:a")
        let allow = try #require(recorder.frames["found-keep-confirm"])
        let safe = try #require(recorder.frames["found-keep-quarantine"])
        #expect(safe.minX - allow.maxX >= Gap.s - 0.5, "the two answers stand apart: \(allow) \(safe)")
        try await click(w, "found-keep-quarantine")
        try await waitUntil("the confirmation") { p.found.action?.phase == .confirming }
        // The page reads the keep list on its own, with the same type of request; a removal from it is counted apart.
        #expect(p.helper.count("monitor_keep") == 0 && p.helper.count("monitor_unkeep") == 0)
        #expect(p.engine.keepRemovals.isEmpty && p.sent("protect_execute") == 0)
        #expect(p.found.action?.plan?.items.map(\.choice) == [.quarantine])
        #expect(MonitorText.keepBody("evil", held: true).hasPrefix("evil is known malware."))
    }

    private func lostPage(_ how: LostFile) async throws -> Page {
        let p = await Page([found("a"), found("b", "stealer")], caps: ["protect-check","self-update"])
        let other = ProtectFinding(id: "f1", path: evilPath, size: 1, sha256: "bb", group: .malware, family: "OSX.Evil")
        p.engine.script("protect_file", [.event(.protectScanDone(ProtectScanDoneEvent(
            requestID: "x", scan: "p1", findings: how == .replaced ? [other] : [],
            incomplete: how == .gone ? ["\(evilPath) (gone)"] : [])))])
        await p.found.quarantine(try #require(p.found.items.first { $0.path == evilPath }))
        #expect(p.found.lost?.how == how && p.sent("protect_plan") == 0 && p.sent("protect_execute") == 0)
        return p
    }

    @Test func aGoneFileOffersNoActionButAWayToLookAgain() async throws {
        let p = try await lostPage(.gone)
        try await picture("file-gone", p.view)
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-message"] == ProtectText.lost(.gone, path: evilPath))
        for name in ["found-quarantine:a", "found-delete:a", "found-keep:a", "found-check-this"] {
            #expect(recorder.frames[name] == nil, "\(name)")
        }
        #expect(recorder.frames["found-quarantine:b"] != nil && recorder.frames["found-check"] != nil)
        try await click(w, "found-scan-again")
        #expect(p.sent("protect_scan") == 1 && p.found.lost == nil)
    }

    @Test func anotherFileAtThePathIsOfferedForACheck() async throws {
        let p = try await lostPage(.replaced)
        try await picture("file-replaced", p.view)
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-message"] == ProtectText.lost(.replaced, path: evilPath))
        #expect(recorder.frames["found-quarantine:a"] == nil && recorder.frames["found-delete:a"] == nil)
        try await click(w, "found-check-this")
        #expect(p.sent("protect_check") == 1 && p.sent("protect_plan") == 0)
    }

    @Test func aFileThatMatchesNoRuleNowIsShown() async throws {
        let p = try await lostPage(.noMatch)
        try await picture("file-no-match", p.view)
    }

    @Test func aFileWithoutAHashIsNotCalledTheSame() async throws {
        let p = await Page([found("a")])
        p.script()
        p.engine.script("protect_file", [.event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1",
            findings: [ProtectFinding(id: "f1", path: evilPath, size: 1, group: .malware, family: "OSX.Evil")])))])
        await p.found.quarantine(p.found.items[0])
        try await picture("file-no-hash", p.view)
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["protection-owner-line"] == ProtectText.sameFileUnknown)
    }

    /// What waits for an answer comes first, Scan stays within reach.
    @Test func filesThatWaitComeBeforeScan() async throws {
        let p = await Page([found("a")])
        let w = try await host(p.view); defer { w.close() }
        let card = try #require(recorder.frames["found-card"])
        let scan = try #require(recorder.frames["protection-scan"])
        #expect(card.minY < 200 && scan.maxY <= card.minY && recorder.marks["protection-quarantine"] == "button")
        #expect(MonitorText.lastStopped(2, at: Recorded.now, now: Recorded.now, off: true).hasPrefix("Stopped 2 times while protection was on, last "))
    }

    /// The page at the smallest window: its width without the sidebar.
    @Test func nothingIsCutOffInTheSmallestWindow() async throws {
        let p = await Page([long])
        let size = NSSize(width: Metrics.minWidth - Metrics.railWidth, height: Metrics.minHeight)
        let w = try await host(p.view, size: size); defer { w.close() }
        let card = try #require(recorder.frames["found-card"])
        #expect(card.minX >= 0 && card.maxX <= size.width)
        for name in ["found-name:a", "found-quarantine:a", "found-delete:a", "found-keep:a"] {
            let f = try #require(recorder.frames[name])
            #expect(f.minX >= card.minX && f.maxX <= card.maxX, "\(name)")
        }
    }

    @Test func aStartedFileHasItsOwnGroupOnTop() async throws {
        let p = await Page([found("a"), found("s", "runner", started: true)])
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-group:\(MonitorText.startedBy)"] == "1")
        #expect(recorder.marks["found-group:\(MonitorText.stoppedBy)"] == "1")
        #expect(recorder.marks["found-started:s"] == MonitorText.startedLine && recorder.marks["found-started:a"] == nil)
        #expect(try #require(recorder.frames["found-name:s"]).minY < #require(recorder.frames["found-name:a"]).minY)
    }

    @Test func aKeptFileThatMovedOffersTakeOffAndAsksFirst() async throws {
        var moved = found("k", "tool", kept: true)
        moved["moved"] = true
        moved["moved_to"] = "/Users/someone/Desktop/tool"
        let p = await Page([moved])
        let w = try await host(p.view); defer { w.close() }
        try await click(w, "found-kept-files")
        try await waitUntil("open") { recorder.frames["found-forget:k"] != nil }
        #expect(recorder.frames["found-hold:k"] == nil)
        try await click(w, "found-forget:k")
        try await waitUntil("asks") { p.found.forgetting != nil }
        #expect(p.helper.count("monitor_forget") == 0)
    }

    @Test func keptFilesAreClosedThenOpenThenHeldAgain() async throws {
        let p = await Page([found("k", "tool", kept: true)])
        p.engine.script("protect_ignore", [.event(.protectIgnoreDone(ProtectIgnoreDoneEvent(requestID: "x", removed: true)))])
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-kept-files"] == "1" && recorder.frames["found-hold:k"] == nil)
        #expect(recorder.frames["found-card"] == nil)
        try await click(w, "found-kept-files")
        try await waitUntil("open") { recorder.frames["found-hold:k"] != nil }
        p.helper.list = [found("k", "tool")]
        try await click(w, "found-hold:k")
        try await waitUntil("held again") { p.found.kept.isEmpty && !p.found.busy }
        #expect(p.helper.count("monitor_unkeep") == 1 && p.found.items.count == 1)
    }

    @Test func turnedOffTheCardSaysSoAndStillActs() async throws {
        let p = await Page([found("a")])
        p.service.on = false
        await p.app.monitor?.refresh()
        p.script()
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-off"] == MonitorText.offLine)
        #expect(recorder.marks["found-group:\(MonitorText.foundBy)"] == "1")
        #expect(recorder.marks["found-group:\(MonitorText.stoppedBy)"] == nil)
        try await click(w, "found-quarantine:a")
        try await waitUntil("the confirmation") { p.found.action?.phase == .confirming }
    }

    @Test func onThereIsNoOffLineAndNoMoreLine() async throws {
        let p = await Page([found("a")])
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-off"] == nil && recorder.marks["found-more"] == nil)
        #expect(recorder.marks["found-kept-files"] == nil)
    }

    @Test func moreFilesAreSaid() async throws {
        let p = await Page([found("a")], more: 7)
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-more"] == "7")
    }

    @Test func aMovedFileSaysWhereItIsAndOffersTwoChoices() async throws {
        var moved = found("a")
        moved["moved"] = true
        moved["moved_to"] = "/Users/someone/Desktop/evil"
        let p = await Page([moved])
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-moved:a"] == MonitorText.movedHere)
        #expect(recorder.frames["found-keep:a"] != nil && recorder.frames["found-forget:a"] != nil)
        #expect(recorder.frames["found-quarantine:a"] == nil && recorder.frames["found-delete:a"] == nil)
        try await click(w, "found-forget:a")
        try await waitUntil("the question") { recorder.frames["found-forget-confirm"] != nil }
        #expect(p.helper.count("monitor_forget") == 0)
        try await picture("monitor-found-moved", p.view)
    }

    @Test func aMovedFileWithoutAKnownPlaceSaysSoAndOffersNoKeep() async throws {
        var moved = found("a")
        moved["moved"] = true
        let p = await Page([moved])
        let w = try await host(p.view); defer { w.close() }
        #expect(recorder.marks["found-moved:a"] == MonitorText.movedUnknown)
        #expect(recorder.frames["found-keep:a"] == nil && recorder.frames["found-forget:a"] != nil)
    }

    // MARK: Pictures

    private func draw(_ view: some View, _ scheme: ColorScheme, size: NSSize?) throws -> Data {
        let framed: AnyView = if let size {
            AnyView(ZStack { Backdrop(); view }.frame(width: size.width, height: size.height))
        } else {
            AnyView(view.frame(width: MenuBarPanel.width).fixedSize(horizontal: false, vertical: true))
        }
        let look = try #require(NSAppearance(named: scheme == .dark ? .darkAqua : .aqua))
        var image: CGImage?
        look.performAsCurrentDrawingAppearance {
            MainActor.assumeIsolated {
                let r = ImageRenderer(content: framed.environment(\.staticRender, true).environment(\.renderNow, Recorded.now)
                    .environment(\.colorScheme, scheme))
                r.scale = 2
                image = r.cgImage
            }
        }
        let cg = try #require(image, "no image")
        return try #require(NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:]))
    }

    private func picture(_ name: String, _ view: some View, size: NSSize? = NSSize(width: 880, height: 900)) async throws {
        for (suffix, scheme) in [("light", ColorScheme.light), ("dark", .dark)] {
            // Symbols load lazily: the first drawing of a process may differ from the next.
            _ = try draw(view, scheme, size: size)
            try await Task.sleep(for: .milliseconds(50))
            let png = try draw(view, scheme, size: size)
            #expect(png.count > 5_000, "\(name) looks empty")
            try ScreenPictures.write(name, suffix == "dark" ? .dark : .light, png)
        }
    }

    @Test func pictures() async throws {
        let one = await Page([found("a")])
        try await picture("card-one", one.view)
        let many = await Page(five)
        try await picture("card-five", many.view, size: NSSize(width: 880, height: 1000))

        one.script()
        await one.found.quarantine(one.found.items[0])
        try await picture("confirm", one.view)

        let asked = await Page([found("a")])
        try await picture("keep", ZStack { asked.view; MonitorKeepDialog(item: asked.found.items[0], cancel: {}, quarantine: {}, keep: {}) })
        let kept = await Page(three)
        kept.script(.keep)
        await kept.found.keep(kept.found.items[0])
        kept.helper.list = [found("b", "stealer"), found("c", "adware", held: false)]
        await kept.found.load()
        try await picture("kept-undo", kept.view, size: NSSize(width: 880, height: 1000))

        let bar = await Page([found("a"), found("b", "stealer")])
        let menu = MenuBarModel(app: bar.app, client: bar.engine)
        let actions = MenuBarActions(openWindow: {}, openSettings: {}, quit: {})
        try await picture("menubar", MenuBarPanel(model: menu, actions: actions), size: nil)

        let started = await Page([found("a"), found("s", "runner", started: true), found("c", "adware", held: false)])
        try await picture("started", started.view, size: NSSize(width: 880, height: 1100))
        let open = await Page([found("a"), found("k", "tool", kept: true), found("u", "adware", held: false, kept: true)])
        open.found.showsKept = true
        try await picture("kept-open", open.view, size: NSSize(width: 880, height: 1100))
        let off = await Page([found("a"), found("s", "runner", started: true)])
        off.service.on = false
        await off.app.monitor?.refresh()
        try await picture("off", off.view, size: NSSize(width: 880, height: 1000))
        let more = await Page([found("a")], more: 12)
        try await picture("more", more.view)
    }
}
