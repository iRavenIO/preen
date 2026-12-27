import AppKit
import Foundation
import SwiftUI
import Testing
@testable import PreenKit
@testable import PreenUI

// The Quarantine dialog. The engine is a script: nothing is read, moved or restored.

/// The scripted answers of the two quarantine requests, kept per stand-in engine.
private final class QuarantineScript: @unchecked Sendable {
    static let shared = QuarantineScript()
    private let lock = NSLock()
    private var events: [ObjectIdentifier: [String: [EngineEvent]]] = [:]
    /// Kept alive, so that no later engine gets the address and with it these answers.
    private var engines: [ScreenEngine] = []
    func set(_ e: ScreenEngine, _ type: String, _ list: [EngineEvent]) {
        lock.withLock {
            engines.append(e)
            events[ObjectIdentifier(e), default: [:]][type] = list
        }
    }
    func call(_ e: ScreenEngine, _ type: String) -> EngineCall {
        let list = lock.withLock { events[ObjectIdentifier(e)]?[type] ?? [] }
        let (stream, cont) = AsyncThrowingStream<EngineEvent, Error>.makeStream()
        for ev in list { cont.yield(ev) }
        cont.finish()
        return EngineCall(id: "q-\(type)", events: stream)
    }
}

extension ScreenEngine {
    func quarantined(_ entries: [ProtectQuarantineEntry]) {
        QuarantineScript.shared.set(self, "list", [.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: entries))])
    }
    /// The answer of the dry run before the question: this item can go back.
    func canGoBack(_ id: String, to path: String) {
        QuarantineScript.shared.set(self, "dry", [.protectRestoreDone(ProtectRestoreDoneEvent(
            requestID: "x", record: id, dryRun: true, done: false, line: "", restored: [path], left: []))])
    }
    func protectQuarantine(root: Bool) async throws -> EngineCall {
        QuarantineScript.shared.call(self, root ? "root" : "list")
    }
    func protectRestore(record: String, dryRun: Bool, root: Bool) async throws -> EngineCall {
        QuarantineScript.shared.call(self, dryRun ? "dry" : "real")
    }
}

private let idA = "aaaaaaaaaaaaaaaa"
private let idR = "cccccccccccccccc"

private func entry(_ id: String, path: String, family: String = "Adload", root: Bool = false, note: String = "")
    -> ProtectQuarantineEntry {
    var e = ProtectQuarantineEntry(id: id, time: "2026-12-03T10:20:30Z", family: family, path: path, size: 2_400_000, root: root)
    e.note = note
    return e
}

@Suite(.serialized) @MainActor
struct QuarantineScreenTests {
    private let recorder = FrameRecorder()

    private func host(_ view: some View) async throws -> NSWindow {
        _ = NSApplication.shared
        let size = NSSize(width: 1000, height: 900)
        let w = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20_000, y: -20_000), size: size),
                         styleMask: [.borderless], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: ZStack { Backdrop(); view }.frame(width: size.width, height: size.height)
            .environment(\.renderNow, Recorded.now).environment(\.frameRecorder, recorder).preferredColorScheme(.dark))
        w.orderFrontRegardless()
        w.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(350))
        return w
    }

    private func waitFor(_ what: String, _ cond: () -> Bool) async throws {
        try await waitUntil(what) { cond() }
    }

    private func model(_ e: ScreenEngine, ready: Bool = false) async -> QuarantineModel {
        let (_, p) = await ProtectionScenes.app(e, caps: ["memory", "startup", "protect", "protect-root"])
        p.helperReady = ready
        return p.quarantine
    }

    @Test func emptyListSaysNothingIsInQuarantine() async throws {
        let e = ScreenEngine()
        QuarantineScript.shared.set(e, "list", [.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: []))])
        let m = await model(e)
        await m.load()
        let w = try await host(QuarantineDialog(model: m) {}); defer { w.close() }
        try await waitFor("the empty line") { recorder.marks["quarantine-empty"] != nil }
        #expect(recorder.marks["quarantine-title"] == QuarantineText.title)
        #expect(recorder.marks["quarantine-empty"] == QuarantineText.empty)
        try await snapshot("quarantine-empty", ZStack { Backdrop(); QuarantineDialog(model: m) {} }.environment(\.staticRender, true))
        #expect(recorder.marks["quarantine-row"] == nil)
    }

    @Test func rowsShowNameDetailAndTheHelperNote() async throws {
        let e = ScreenEngine()
        QuarantineScript.shared.set(e, "list", [.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: [
            entry(idA, path: "/Users/someone/Library/Safari/SearchHelper.appex")]))])
        QuarantineScript.shared.set(e, "root", [.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: [
            entry(idR, path: "/Applications/Free Converter.app", note: "One part is missing")]))])
        let m = await model(e, ready: true)
        await m.load()
        #expect(m.entries.map(\.id) == [idA, idR] && m.entries[1].root)
        #expect(QuarantineText.name(m.entries[0]) == "SearchHelper.appex")
        #expect(QuarantineText.detail(m.entries[0]) == "Adload · \(SizeText.format(2_400_000)) · 3 December 2026")
        let w = try await host(QuarantineDialog(model: m) {}); defer { w.close() }
        try await waitFor("the rows") { recorder.marks["quarantine-row"] != nil && recorder.marks["quarantine-put-back"] != nil }
        #expect(recorder.marks["quarantine-row"] != nil)
        #expect(recorder.marks["quarantine-empty"] == nil)
        try await snapshot("quarantine-list", ZStack { Backdrop(); QuarantineDialog(model: m) {} }.environment(\.staticRender, true))
    }

    @Test func theQuestionOfAFileThatCanGoBack() async throws {
        let e = ScreenEngine()
        QuarantineScript.shared.set(e, "list", [.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: [
            entry(idA, path: "/Users/someone/Library/Safari/SearchHelper.appex")]))])
        QuarantineScript.shared.set(e, "dry", [.protectRestoreDone(ProtectRestoreDoneEvent(
            requestID: "x", record: idA, dryRun: true, done: false, reason: nil, line: "",
            restored: ["/Users/someone/Library/Safari/SearchHelper.appex"], left: []))])
        let m = await model(e)
        await m.load()
        await m.begin(m.entries[0])
        #expect(try #require(m.question).canPutBack)
        let w = try await host(QuarantineDialog(model: m) {}); defer { w.close() }
        try await waitFor("the question") { recorder.marks["quarantine-question"] != nil }
        try await snapshot("quarantine-question-put-back", ZStack { Backdrop(); QuarantineDialog(model: m) {} }.environment(\.staticRender, true))
    }

    @Test func questionShowsTitleBodyAndWhyNot() async throws {
        let e = ScreenEngine()
        QuarantineScript.shared.set(e, "list", [.protectQuarantine(ProtectQuarantineEvent(requestID: "x", entries: [
            entry(idA, path: "/Users/someone/Library/Safari/SearchHelper.appex")]))])
        QuarantineScript.shared.set(e, "dry", [.protectRestoreDone(ProtectRestoreDoneEvent(
            requestID: "x", record: idA, dryRun: true, done: false, reason: "exists", line: "SearchHelper.appex: the name is taken in the original folder; Preen never overwrites",
            restored: [], left: []))])
        let m = await model(e)
        await m.load()
        await m.begin(m.entries[0])
        let q = try #require(m.question)
        #expect(q.whyNot == "There is already a file with this name in /Users/someone/Library/Safari. Move it or give it another name, then try again."
            && !q.canPutBack)
        let w = try await host(QuarantineDialog(model: m) {}); defer { w.close() }
        try await waitFor("the question") { recorder.marks["quarantine-question"] != nil }
        #expect(recorder.marks["quarantine-question"] == "SearchHelper.appex cannot be put back")
        #expect(recorder.marks["quarantine-row"] == nil, "the question replaces the list")
        try await snapshot("quarantine-question", ZStack { Backdrop(); QuarantineDialog(model: m) {} }.environment(\.staticRender, true))
        #expect(q.body == QuarantineText.cannotBody(folder: "/Users/someone/Library/Safari", family: "Adload"))
    }
}
