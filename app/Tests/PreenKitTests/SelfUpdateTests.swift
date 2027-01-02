import Foundation
import Testing
@testable import PreenKit

// Preen's own update with a scripted engine and a made helper. No server is asked and nothing is installed.

private func event(_ object: [String: Any]) -> Step {
    .event(try! EngineEvent.decode(line: try! JSONSerialization.data(withJSONObject: object)))
}

private func newer(_ v: String = "0.19.0") -> Step {
    event(["type": "self_update", "request_id": "x", "state": "newer", "version": "0.18.0", "new_version": v, "size": 7])
}

private func ready(_ v: String = "0.19.0") -> Step {
    event(["type": "self_ready", "request_id": "x", "state": "ready", "new_version": v, "path": "/made/Preen-\(v).pkg"])
}

private final class Helper: PreenInstalling, @unchecked Sendable {
    private let lock = NSLock()
    private var got: [String] = []
    private let usable: Bool, problem: HelperDataProblem?
    init(usable: Bool = true, problem: HelperDataProblem? = nil) { self.usable = usable; self.problem = problem }
    var files: [String] { lock.withLock { got } }
    func ready() async -> Bool { usable }
    func install(_ file: URL) async throws {
        lock.withLock { got.append(file.lastPathComponent) }
        if let problem { throw problem }
    }
}

@MainActor private final class Rig {
    let e = ScriptedEngine()
    let store: MemoryPreferenceStore
    let helper: Helper
    let model: SelfUpdate
    var quits = 0, open = false, free = true
    var shown: [String] = [], posted: [PostedAlert] = []

    init(_ helper: Helper = Helper(), current: String = "0.18.0", store: MemoryPreferenceStore = MemoryPreferenceStore()) {
        self.helper = helper; self.store = store
        e.script("self_check", [newer()])
        e.script("self_fetch", [event(["type": "self_progress", "request_id": "x", "done": 3, "total": 7]), ready()])
        model = SelfUpdate(client: e, installer: helper, current: current, store: store)
        model.quit = { [weak self] in self?.quits += 1 }
        model.isInUse = { [weak self] in self?.open ?? true }
        model.canQuit = { [weak self] in self?.free ?? false }
        model.reveal = { [weak self] in self?.shown.append($0) }
        model.post = { [weak self] in self?.posted.append($0) }
    }

    /// The same Mac after Preen was opened again.
    func again(_ version: String) -> Rig { Rig(helper, current: version, store: store) }
}

@Suite(.timeLimit(.minutes(1))) @MainActor
struct SelfUpdateTests {
    @Test func theButtonOnlyDownloads() async {
        let r = Rig()
        await r.model.check()
        #expect(r.model.offered == "0.19.0" && r.model.package?.path == "/made/Preen-0.19.0.pkg" && r.model.phase == .idle)
        #expect(r.helper.files.isEmpty && r.quits == 0 && r.model.isOfferedInMenu)
        r.model.putOff()
        #expect(!r.model.isOfferedInMenu && r.model.package != nil)
    }

    @Test func theDailyRunInstallsWhenNobodyIsBusyWithPreen() async {
        let r = Rig()
        await r.model.runDaily()
        #expect(r.helper.files == ["Preen-0.19.0.pkg"] && r.quits == 1 && r.posted.isEmpty && r.model.phase == .installing)
        let next = r.again("0.19.0")
        #expect(next.model.note == SelfUpdateText.done("0.19.0"))
        // It is said once.
        #expect(next.again("0.19.0").model.note == nil)
    }

    @Test(arguments: [(true, true), (false, false)])
    func theDailyRunNeverDisturbs(open: Bool, free: Bool) async {
        let r = Rig()
        r.open = open; r.free = free
        await r.model.runDaily()
        await r.model.runDaily()
        #expect(r.helper.files.isEmpty && r.quits == 0 && r.posted.count == 1 && r.posted[0].target == .updates)
        // After a restart of the Mac it goes in, with no window open.
        let next = r.again("0.18.0")
        await next.model.atStart()
        #expect(next.helper.files.count == 1 && next.quits == 1)
    }

    @Test func atStartNothingIsAskedWithoutAWaitingVersion() async {
        let r = Rig()
        await r.model.atStart()
        #expect(r.e.requests.isEmpty)
    }

    @Test func aVersionThatDidNotStartIsNotTriedAgainByItself() async {
        let r = Rig()
        await r.model.runDaily()
        let back = r.again("0.18.0")
        #expect(back.model.note == SelfUpdateText.wentBack("0.19.0", "0.18.0"))
        await back.model.runDaily()
        await back.model.atStart()
        #expect(back.helper.files.count == 1 && back.quits == 0 && back.posted.isEmpty)
        // The person may still ask for it, and the next version is tried again.
        await back.model.install()
        #expect(back.helper.files.count == 2)
        let later = r.again("0.18.0")
        later.e.script("self_check", [newer("0.20.0")])
        later.e.script("self_fetch", [ready("0.20.0")])
        await later.model.runDaily()
        #expect(later.helper.files.last == "Preen-0.20.0.pkg")
    }

    @Test func withoutTheHelperThePackageIsShown() async {
        let r = Rig(Helper(usable: false))
        await r.model.runDaily()
        #expect(r.posted.count == 1 && r.shown.isEmpty)
        await r.model.install()
        #expect(r.shown == ["/made/Preen-0.19.0.pkg"] && r.quits == 0 && r.model.note == SelfUpdateText.byHand && r.model.phase == .idle)
        #expect(r.again("0.18.0").model.note == nil)
    }

    @Test func aRefusalKeepsPreenOpen() async {
        for (problem, words) in [(HelperDataProblem.refused("signature"), SelfUpdateText.refused("signature")),
                                 (.busy, SelfUpdateText.busy), (.unavailable, SelfUpdateText.refused(""))] {
            let r = Rig(Helper(problem: problem))
            await r.model.check()
            await r.model.install()
            #expect(r.quits == 0 && r.model.note == words && r.model.phase == .idle)
            #expect(r.again("0.18.0").model.note == nil)
        }
    }

    @Test func itWaitsForWorkThatAQuitWouldBreak() async {
        let r = Rig()
        r.free = false
        await r.model.check()
        await r.model.install()
        #expect(r.helper.files.isEmpty && r.model.note == SelfUpdateText.busy)
    }

    @Test func whatIsNotOfferedOrNotGood() async {
        let r = Rig()
        r.e.script("self_check", [event(["type": "self_update", "request_id": "x", "state": "current", "version": "0.18.0"])])
        await r.model.runDaily()
        #expect(r.model.offered == nil && r.model.note == SelfUpdateText.current && r.posted.isEmpty)
        let bad = Rig()
        bad.e.script("self_fetch", [event(["type": "self_ready", "request_id": "x", "state": "refused", "reason": "notary", "new_version": "0.19.0"])])
        await bad.model.runDaily()
        #expect(bad.model.package == nil && bad.model.note == SelfUpdateText.refused("notary") && bad.helper.files.isEmpty && bad.posted.isEmpty)
        let other = Rig()
        other.e.script("self_fetch", [ready("0.99.0")])
        await other.model.check()
        #expect(other.model.package == nil)
        let proxy = Rig()
        proxy.e.script("self_check", [.event(.error(ErrorEvent(requestID: "x", code: "updates-proxy", message: "m")))])
        await proxy.model.check()
        #expect(proxy.model.note == UpdatesText.proxy)
    }

    /// Every word of the engine and the helper has its own sentence.
    @Test func theReasonsHaveWords() {
        let all = ["signature", "notary", "content", "version", "place", "keep", "busy", ""].map(SelfUpdateText.refused)
        #expect(Set(all).count == all.count)
    }
}
