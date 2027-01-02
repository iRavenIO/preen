import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

/// The Protection screen's scenes. The engine is a script: nothing is read, moved or deleted.
@MainActor
enum ProtectionScenes {
    static let evil = ProtectFinding(id: "f1", path: "/Users/someone/Library/Application Support/.evil/evilagent", size: 2_400_000,
                                     sha256: "aa", group: .malware, family: "OSX.Evil", source: "Preen", startedBy: "com.evil.agent", running: true)
    static let stealer = ProtectFinding(id: "f2", path: "/Applications/Free Converter.app/Contents/MacOS/Free Converter",
                                        size: 8_100_000, sha256: "bb", group: .malware, family: "OSX.Stealer", source: "Apple XProtect")
    static let adware = ProtectFinding(id: "f3", path: "/Users/someone/Library/Safari/Extensions/SearchHelper.appex",
                                       size: 640_000, sha256: "cc", group: .adware, family: "Adload", source: "Apple XProtect")
    static let odd = ProtectFinding(id: "f4", path: "/Users/someone/Downloads/installer-helper", size: 52_000, sha256: "dd",
                                    group: .suspicious, reasons: ["unsigned", "hidden folder"])
    static let findings = [evil, stealer, adware, odd]

    static func scanDone(_ f: [ProtectFinding] = findings) -> ScreenEngine.Step {
        .event(.protectScanDone(ProtectScanDoneEvent(requestID: "x", scan: "p1", verdict: f.isEmpty ? "clean" : "found",
                                                     findings: f, counts: ProtectCounts(files: 92_500, processes: 310, launchItems: 40, extensions: 3,
                                                                                         loginItems: 1), preenRules: 1204, xprotectRules: 372)))
    }

    static func plan(delete: Bool) -> ScreenEngine.Step {
        let choice: ProtectChoice = delete ? .deletePermanently : .quarantine
        return .event(.protectPlanDone(ProtectPlanDoneEvent(
            requestID: "x", plan: "pl1", expiresIn: 600, deletePermanently: delete,
            deleteCount: delete ? 2 : 0, deleteSize: delete ? 2_400_000 + 640_000 : 0,
            items: [ProtectPlanItem(findingID: "f1", path: evil.path, group: .malware, family: evil.family, choice: choice,
                                    size: evil.size),
                    ProtectPlanItem(findingID: "f2", path: stealer.path, group: .malware, family: stealer.family, choice: choice,
                                    refused: "needs-helper", target: "/Applications/Free Converter.app", size: stealer.size),
                    ProtectPlanItem(findingID: "f3", path: adware.path, group: .adware, family: adware.family, choice: choice,
                                    size: adware.size),
                    ProtectPlanItem(findingID: "f4", path: odd.path, group: .suspicious, choice: .keep, size: odd.size)])))
    }

    static func runSteps() -> [ScreenEngine.Step] {
        [.event(.protectResult(ProtectResultEvent(requestID: "x", findingID: "f1", path: evil.path, state: "done",
                                                  line: "Stopped, turned off and moved to the quarantine"))),
         .event(.protectResult(ProtectResultEvent(requestID: "x", findingID: "f2", path: stealer.path, state: "refused",
                                                  reason: "needs-helper", line: "Left where it is"))),
         .event(.protectExecuteDone(ProtectExecuteDoneEvent(requestID: "x", dryRun: false, done: 1, refused: 1, bytes: 2_400_000)))]
    }

    static func app(_ e: ScreenEngine, caps: [String] = ["memory", "startup", "protect"]) async -> (AppModel, ProtectionModel) {
        e.helloResult = HelloEvent(requestID: "h", protocolVersion: 1, version: "0.1.0", modules: [
            HelloModule(id: "cleanup", title: "Cleanup", summary: "Clear out caches, logs and leftovers that are safe to remove.")
        ], capabilities: caps)
        let app = AppModel(client: e, now: { Recorded.now }, memoryTicker: StillTicker(), home: "/Users/someone",
                           ownerCheck: UIOwnerCheck())
        await app.start()
        app.selectedModuleID = AppModel.protectionID
        return (app, app.protection!)
    }

    static func protectionIdle(_ e: ScreenEngine = ScreenEngine()) async -> (AppModel, ProtectionModel) { await app(e) }

    static func protectionFound(_ e: ScreenEngine = ScreenEngine()) async -> (AppModel, ProtectionModel) {
        e.script("protect_scan", [scanDone()])
        let (a, m) = await app(e)
        await m.scan()
        m.setKeep("f4", true)
        return (a, m)
    }

    static func protectionConfirm(delete: Bool, _ e: ScreenEngine = ScreenEngine()) async -> (AppModel, ProtectionModel) {
        e.script("protect_plan", [plan(delete: delete)])
        let (a, m) = await protectionFound(e)
        m.setDeletePermanently(delete)
        await m.makePlan()
        return (a, m)
    }

    static func protectionDone(_ e: ScreenEngine = ScreenEngine()) async -> (AppModel, ProtectionModel) {
        e.script("protect_execute", runSteps())
        let (a, m) = await protectionConfirm(delete: false, e)
        await m.confirm()
        return (a, m)
    }

    /// The run left one finding for the helper; the helper is ready and the person is asked to confirm its plan.
    static func protectionHelperConfirm(_ e: ScreenEngine = ScreenEngine()) async -> (AppModel, ProtectionModel) {
        e.script("protect_scan", [scanDone()])
        e.script("protect_plan", [plan(delete: false)])
        e.script("protect_execute", runSteps())
        e.script("protect_root_plan", [.event(.protectRootPlanDone(ProtectRootPlanDoneEvent(
            requestID: "x", plan: "rp1", expiresIn: 600,
            items: [ProtectRootPlanItem(findingID: "f2", path: stealer.path, target: "/Applications/Free Converter.app",
                                        size: stealer.size, bundle: true,
                                        stops: ["/Applications/Free Converter.app/Contents/MacOS/Free Converter"],
                                        turnOff: "/Library/LaunchDaemons/com.example.freeconverter.helper.plist",
                                        line: "Stop it, switch off its background item and move it to the Trash")])))])
        let (a, m) = await app(e, caps: ["memory", "startup", "protect", "protect-root"])
        m.helperReady = true
        await m.scan()
        m.setKeep("f4", true)
        await m.makePlan()
        await m.confirm()
        await m.planWithHelper()
        return (a, m)
    }

    /// A check of one item with the answer the test names.
    static func protectionCheck(_ path: String, verdict: String, _ f: [ProtectFinding] = [], notes: [String] = [], notRead: [String] = [],
                                _ e: ScreenEngine = ScreenEngine()) async -> (AppModel, ProtectionModel) {
        e.script("protect_check", [.event(.protectScanDone(ProtectScanDoneEvent(
            requestID: "x", scan: "p2", verdict: verdict, findings: f, notes: notes, notRead: notRead,
            counts: ProtectCounts(files: 214), preenRules: 1204, xprotectRules: 372)))])
        let (a, m) = await app(e, caps: ["memory", "startup", "protect", "protect-check","self-update"])
        await m.checkItems([path])
        return (a, m)
    }

    static let fromESET = ProtectFinding(id: "c1", path: "/Users/someone/Downloads/Free Converter/Contents/MacOS/helper", size: 1_400_000,
                                         sha256: "ee", group: .malware, family: "OSX.Agent", source: "Preen",
                                         description: "ESET malware-ioc, https://github.com/eset/malware-ioc/")

    static func protectionClean(_ e: ScreenEngine = ScreenEngine()) async -> (AppModel, ProtectionModel) {
        e.script("protect_scan", [scanDone([])])
        let (a, m) = await app(e)
        await m.scan()
        return (a, m)
    }
}

@Suite(.serialized) @MainActor
struct ProtectionScreenTests {
    @Test func protectionIdle() async throws {
        let (app, m) = await ProtectionScenes.protectionIdle()
        #expect(m.phase == .idle && app.protectionSelected)
        try await snapshot("protection-01-idle", window(app))
    }

    @Test func protectionFound() async throws {
        let (app, m) = await ProtectionScenes.protectionFound()
        #expect(m.phase == .results && m.ticked == ["f1", "f2", "f3"] && m.kept == ["f4"])
        try await snapshot("protection-02-found", window(app), tall: true)
    }

    @Test func protectionConfirmQuarantine() async throws {
        let (app, m) = await ProtectionScenes.protectionConfirm(delete: false)
        #expect(m.phase == .confirming && m.plan?.deletePermanently == false)
        try await snapshot("protection-03-confirm", window(app))
    }

    @Test func protectionConfirmDelete() async throws {
        let (app, m) = await ProtectionScenes.protectionConfirm(delete: true)
        #expect(m.phase == .confirming && m.plan?.deleteCount == 2)
        try await snapshot("protection-04-delete", window(app))
    }

    @Test func protectionDone() async throws {
        let (app, m) = await ProtectionScenes.protectionDone()
        #expect(m.phase == .done && m.results.count == 2 && m.summary?.refused == 1)
        try await snapshot("protection-05-done", window(app))
    }

    @Test func protectionHelperConfirm() async throws {
        let (app, m) = await ProtectionScenes.protectionHelperConfirm()
        #expect(m.phase == .confirming && m.rootPlan?.plan == "rp1" && m.helperIDs == ["f2"])
        try await snapshot("protection-07-helper-confirm", window(app))
    }

    @Test func protectionClean() async throws {
        let (app, m) = await ProtectionScenes.protectionClean()
        #expect(m.phase == .results && m.groups.isEmpty)
        try await snapshot("protection-06-clean", window(app))
    }

    @Test func aFullScanRuns() async throws {
        let e = ScreenEngine()
        e.script("protect_scan", [.event(.protectProgress(ProtectProgressEvent(
            requestID: "x", place: "/Users/someone/Library/Application Support", files: 48_210))), .hold])
        let (app, m) = await ProtectionScenes.app(e)
        let t = Task { await m.scan() }
        for _ in 0..<60 { if m.progress != nil { break }; try await Task.sleep(for: .milliseconds(50)) }
        #expect(m.phase == .scanning && m.progress != nil)
        try await snapshot("protection-08-scanning", window(app))
        t.cancel()
    }

    @Test func checkClean() async throws {
        let (app, _) = await ProtectionScenes.protectionCheck("/Applications/Example Editor.app", verdict: "clean",
                                                              notes: ["2 links were not followed."])
        try await snapshot("check-01-clean", window(app))
    }

    @Test func checkIncomplete() async throws {
        let (app, _) = await ProtectionScenes.protectionCheck(
            "/Users/someone/Downloads", verdict: "incomplete",
            notes: ["3 archives or disk images were checked only as a whole, not what is inside.", "1 link was not followed."],
            notRead: ["/Users/someone/Downloads/Private (no permission)", "/Users/someone/Downloads/film.mov (the file is kept in the cloud only)",
                      "/Users/someone/Downloads/disk.sparseimage (the file is too large)"])
        try await snapshot("check-02-incomplete", window(app))
    }

    @Test func checkFound() async throws {
        let (app, _) = await ProtectionScenes.protectionCheck("/Users/someone/Downloads/Free Converter.app", verdict: "found",
                                                              [ProtectionScenes.fromESET, ProtectionScenes.odd])
        try await snapshot("check-03-found", window(app))
    }

    @Test func checkRunningAndTheRefusal() async throws {
        let e = ScreenEngine()
        e.script("protect_check", [.event(.protectProgress(ProtectProgressEvent(requestID: "x", place: "/Users/someone/Downloads/Free Converter.app/Contents", files: 128))), .hold])
        let (app, m) = await ProtectionScenes.app(e, caps: ["memory", "startup", "protect", "protect-check","self-update"])
        await m.checkItems(["/a", "/b"])
        try await snapshot("check-05-two-items", window(app))
        let t = Task { await m.checkItems(["/Users/someone/Downloads/Free Converter.app"]) }
        for _ in 0..<60 { if m.check?.progress != nil { break }; try await Task.sleep(for: .milliseconds(50)) }
        #expect(m.check?.progress != nil)
        try await snapshot("check-04-running", window(app))
        t.cancel()
    }
}

/// A real click in an off-screen window: tick, the action button, the sheet, Cancel. Nothing is run.
@Suite(.serialized) @MainActor
struct ProtectionClickTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View, size: NSSize = NSSize(width: 1000, height: 1200)) async throws -> NSWindow {
        TestApp.start()
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).recordingStill(recorder).preferredColorScheme(.dark))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        try await settle(w, recorder)
        return w
    }

    private func clickMiddle(_ w: NSWindow, _ name: String) async throws {
        var f: CGRect?
        for _ in 0..<40 {
            f = recorder.frames[name]
            if f != nil { break }
            try await Task.sleep(for: .milliseconds(50))
        }
        let r = try #require(f, "\(name) was not drawn")
        let h = try #require(w.contentView?.bounds.height)
        let p = NSPoint(x: r.midX, y: h - r.midY)
        try await Mouse.click(w, at: p, recorder: recorder)
        try await Task.sleep(for: .milliseconds(200))
    }

    /// The bar keeps its choice and its button whole, and no row is wider than the page, at both ends of the width.
    @Test(arguments: [760.0, 1100, 1600]) func thePageFitsItsWindow(width: Double) async throws {
        for delete in [false, true] {
            let (app, m) = await ProtectionScenes.protectionFound()
            m.setDeletePermanently(delete)
            let w = try await host(window(app), size: NSSize(width: width, height: 1200)); defer { w.close() }
            try await waitUntil("the button") { recorder.frames["protection-act"] != nil }
            let act = try #require(recorder.frames["protection-act"]), bar = try #require(recorder.frames["bottom-bar"])
            #expect(bar.height == Metrics.bottomBar && act.height == Metrics.control && act.maxX <= width - Metrics.pageEdge + 1, "\(act)")
            for id in ["f1", "f2", "f3", "f4"] {
                let keep = try #require(recorder.frames["protection-keep:\(id)"])
                #expect(keep.maxX <= width - Metrics.pageEdge, "\(id) \(keep)")
            }
            #expect(recorder.marks["protection-why:f1"] == "Known malware (OSX.Evil), by a rule of Preen")
        }
    }

    @Test func theButtonShowsOnlyForAnEngineThatChecks() async throws {
        let (old, _) = await ProtectionScenes.protectionFound()
        let w = try await host(window(old)); defer { w.close() }
        #expect(recorder.marks["protection-quarantine"] == "button" && recorder.marks["protection-check"] == nil)
        let (app, m) = await ProtectionScenes.protectionCheck("/Users/someone/tool", verdict: "found", [ProtectionScenes.fromESET])
        let v = try await host(window(app)); defer { v.close() }
        #expect(recorder.marks["protection-check"] == "button")
        #expect(recorder.marks["protection-rule:c1"]?.hasPrefix("ESET malware-ioc") == true)
        try await clickMiddle(v, "protection-check-back")
        #expect(m.check == nil && m.phase == .idle)
    }

    /// The number on the button is the number of the run, the pick stays as it was, and the row says why.
    @Test func theButtonCountsWhatTheRunActsOn() async throws {
        let e = ScreenEngine()
        e.script("protect_plan", [ProtectionScenes.plan(delete: false)])
        let (app, m) = await ProtectionScenes.protectionFound(e)
        #expect(m.ticked == ["f1", "f2", "f3"] && m.runCount == 2)
        #expect(m.actionTitle == "Quarantine 2 Items and Keep 1")
        let w = try await host(window(app)); defer { w.close() }
        #expect(recorder.marks["protection-left:f2"] == "Needs the Preen helper" && recorder.marks["protection-left:f1"] == nil)
        #expect(recorder.frames["protection-tick:f2"] == nil && recorder.frames["protection-tick:f1"] != nil)
        await m.makePlan()
        #expect(e.protectPlanRequests.count == 1 && m.ticked == ["f1", "f2", "f3"], "the pick is sent as before")
        let acts = m.plan?.items.filter { $0.refused == nil && $0.choice != .keep }.count
        #expect(acts == m.runCount)
        m.cancelPlan()
        m.setKeep("f4", false); m.toggle("f1"); m.toggle("f3")
        #expect(m.runCount == 0 && m.canAct && m.actionTitle == "Review 1 Item")
    }

    @Test func aRunThatNeedsTheHelperOffersToSetItUp() async throws {
        let (app, m) = await ProtectionScenes.protectionDone()
        let w = try await host(window(app)); defer { w.close() }
        #expect(!m.helperReady && recorder.frames["protection-helper-set-up"] != nil)
    }

    @Test func aCleanScanSaysWhatItLookedAt() async throws {
        let (app, _) = await ProtectionScenes.protectionClean()
        let w = try await host(window(app)); defer { w.close() }
        try await waitUntil("the line") { recorder.marks["protection-looked-at"]?.hasPrefix("Preen looked at 92,500 files") == true }
        #expect(recorder.marks["protection-clean"] == "No threats found")
    }

    @Test func aRefusedOwnerCheckShowsItsLine() async throws {
        let e = ScreenEngine()
        let (_, m) = await ProtectionScenes.protectionHelperConfirm(e)
        m.ownerCheck = RefusingOwnerCheck()
        let plan = try #require(m.rootPlan)
        let w = try await host(ProtectionHelperConfirmDialog(model: m, plan: plan)); defer { w.close() }
        #expect(recorder.marks["protection-helper-owner-line"] == nil)
        try await clickMiddle(w, "protection-helper-confirm")
        try await waitUntil("the line") { recorder.marks["protection-helper-owner-line"] == OwnerText.notApproved }
        #expect(m.phase == .confirming && !e.requestTypes.contains("protect_root_execute"))
    }

    @Test func tickActCancelSendsNoRun() async throws {
        let e = ScreenEngine()
        e.script("protect_plan", [ProtectionScenes.plan(delete: false)])
        let (_, m) = await ProtectionScenes.protectionFound(e)
        let w = try await host(ProtectionView(model: m)); defer { w.close() }
        #expect(m.ticked.contains("f3"))
        try await clickMiddle(w, "protection-tick:f3")
        #expect(!m.ticked.contains("f3"), "the click on the tick did not untick the row")
        try await clickMiddle(w, "protection-tick:f3")
        #expect(m.ticked.contains("f3"), "the second click on the tick did not tick the row")
        try await clickMiddle(w, "protection-act")
        try await waitUntil("the confirmation") { m.phase == .confirming }
        #expect(e.protectPlanRequests.count == 1)
        try await clickMiddle(w, "protection-cancel")
        try await waitUntil("the list") { m.phase == .results }
        #expect(m.plan == nil)
        #expect(!e.requestTypes.contains("protect_execute") && e.protectRunRequests.isEmpty)
    }
}

private struct RefusingOwnerCheck: OwnerCheck {
    func confirm(reason: String) async -> OwnerCheckResult { .refused }
}
