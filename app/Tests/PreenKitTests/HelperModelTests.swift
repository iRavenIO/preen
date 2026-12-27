import Foundation
import Testing
@testable import PreenKit

// The helper model with a fake registration and a fake connection. Nothing
// here calls the real registration or the real Mach service.

struct HelperTestError: Error, LocalizedError {
    var errorDescription: String? { "the fake failed" }
}

/// An error that names which call failed, to tell the last failure from the earlier ones.
struct HelperNumberedError: Error, LocalizedError {
    let number: Int
    var errorDescription: String? { "fail \(number)" }
}

/// What the model looked like at each pause of a press.
@MainActor
final class PressRecorder {
    weak var model: HelperModel?
    var states: [HelperState] = []
    var busy: [Bool] = []
    var rows: [SetupStepRow] = []
    var messages: [String?] = []
    func pause() {
        guard let m = model else { return }
        states.append(m.state); busy.append(m.busy); messages.append(m.message)
        rows.append(SetupRules.helperRow(m.state, skipped: false))
    }
}

/// The pauses the model asked for. The pause itself returns at once.
final class SleepLog: @unchecked Sendable {
    private let lock = NSLock()
    private var log: [Duration] = []
    var pauses: [Duration] { lock.withLock { log } }
    /// A clock that moves only with the pauses, so a busy Mac does not use up the settle time.
    private let start = ContinuousClock.now
    var now: ContinuousClock.Instant { start.advanced(by: pauses.reduce(.zero, +)) }
    func add(_ d: Duration) { lock.withLock { log.append(d) } }
}

/// A registration that records its calls. `registerScript` is read one entry per
/// call, the last one repeating. Each entry says the status after the call and
/// whether the call throws.
final class FakeHelperService: HelperService, @unchecked Sendable {
    struct Outcome { var status: HelperServiceStatus; var throwing: Bool }
    private let lock = NSLock()
    private var current: HelperServiceStatus
    private var outcomes: [Outcome] = [Outcome(status: .enabled, throwing: false)]
    private var log: [String] = []
    var unregisterThrows = false
    /// The unregister throws, but the registration is gone all the same.
    var unregisterThrowsAfterRemoving = false
    /// A throwing register throws `HelperNumberedError` with the number of the register call.
    var numberedErrors = false
    private var registers = 0

    init(_ status: HelperServiceStatus) { current = status }

    var status: HelperServiceStatus { lock.withLock { current } }
    var calls: [String] { lock.withLock { log } }
    func set(_ s: HelperServiceStatus) { lock.withLock { current = s } }
    func script(_ o: [Outcome]) { lock.withLock { outcomes = o } }

    func register() throws {
        let o = lock.withLock { () -> Outcome in
            log.append("register")
            registers += 1
            let o = outcomes.count > 1 ? outcomes.removeFirst() : outcomes[0]
            current = o.status
            return o
        }
        if o.throwing {
            if numberedErrors { throw HelperNumberedError(number: lock.withLock { registers }) }
            throw HelperTestError()
        }
    }

    func unregister() async throws {
        let fail = lock.withLock { () -> Bool in
            log.append("unregister")
            if !unregisterThrows || unregisterThrowsAfterRemoving { current = .notRegistered }
            return unregisterThrows || unregisterThrowsAfterRemoving
        }
        if fail { throw HelperTestError() }
    }
}

/// A connection that answers from a script, one entry per `send`, the last one repeating.
final class FakeHelperClient: HelperClient, @unchecked Sendable {
    private let lock = NSLock()
    private var team: String?
    private var replies: [Result<HelperReply, HelperFailure>] = []
    private var sent: [HelperRequest] = []
    private var timeouts: [Duration] = []

    init(team: String? = "AAAAAAAAAA") { self.team = team }

    func ownTeam() -> String? { lock.withLock { team } }
    func answers(_ s: [Result<HelperReply, HelperFailure>]) { lock.withLock { replies = s } }
    var requests: [HelperRequest] { lock.withLock { sent } }
    var usedTimeouts: [Duration] { lock.withLock { timeouts } }

    func send(_ request: HelperRequest, timeout: Duration,
              onEvent: (@Sendable (Data) -> Void)?) async -> Result<HelperReply, HelperFailure> {
        lock.withLock {
            sent.append(request); timeouts.append(timeout)
            return replies.count > 1 ? replies.removeFirst() : (replies.first ?? .failure(.timedOut))
        }
    }
}

private func helloReply(build: String = "00000042", bundle: String = "/Applications/Preen.app", status: String = "ok",
                        admin: Bool = true, trash: String = "yes", tcc: String = "yes") -> Result<HelperReply, HelperFailure> {
    let json = #"{"id":"app-1","type":"hello","protocol":1,"build":"\#(build)","bundle":"\#(bundle)","floor":"00000010","status":"\#(status)","person":{"uid":501,"admin":\#(admin)},"access":{"trash":"\#(trash)","tcc":"\#(tcc)"}}"#
    return .success(HelperReply(events: [], reply: Data(json.utf8)))
}

private func errorReply(_ code: String) -> Result<HelperReply, HelperFailure> {
    .success(HelperReply(events: [], reply: Data(#"{"id":"app-1","type":"error","code":"\#(code)","message":"m"}"#.utf8)))
}

@MainActor
private func helperModel(_ service: FakeHelperService, _ client: FakeHelperClient, path: String = "/Applications/Preen.app",
                         settle: Duration = .seconds(20), sleeps: SleepLog = SleepLog(),
                         onPause: (@MainActor @Sendable (Duration) -> Void)? = nil) -> HelperModel {
    HelperModel(service: service, client: client, appBuild: "00000042", bundlePath: path, helloTimeout: .seconds(10),
                settle: settle, sleep: { d in
                    sleeps.add(d)
                    if let onPause { await MainActor.run { onPause(d) } }
                }, now: { sleeps.now })
}

@MainActor
struct HelperModelTests {
    @Test func makingTheModelRegistersNothingAndAsksNothing() {
        let s = FakeHelperService(.notRegistered), c = FakeHelperClient()
        let m = helperModel(s, c)
        #expect(m.state == .notInstalled)
        #expect(s.calls.isEmpty && c.requests.isEmpty)
    }

    @Test func refreshOfANotInstalledHelperOnlyReadsTheStatus() async {
        let s = FakeHelperService(.notRegistered), c = FakeHelperClient()
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .notInstalled && s.calls.isEmpty && c.requests.isEmpty)
        #expect(m.row.actions == [.install])
    }

    // MARK: Install

    @Test func theFirstInstallNeedsApproval() async {
        let s = FakeHelperService(.notRegistered), c = FakeHelperClient()
        s.script([.init(status: .requiresApproval, throwing: true)])
        let m = helperModel(s, c)
        await m.installHelper()
        #expect(s.calls == ["register"])
        #expect(m.state == .needsApproval)
        #expect(m.message == nil, "needs approval is a step, not a failure")
        #expect(c.requests.isEmpty)
        #expect(m.row.actions == [.openLoginItems])
    }

    @Test func afterApprovalTheNextReadIsReady() async {
        let s = FakeHelperService(.requiresApproval), c = FakeHelperClient()
        c.answers([helloReply(trash: "yes", tcc: "no")])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .needsApproval && c.requests.isEmpty)
        // The person switched Preen on in Login Items and came back.
        s.set(.enabled)
        await m.refresh()
        #expect(m.state == .ready)
        #expect(c.requests.count == 1)
        #expect(s.calls.isEmpty, "approval needs no registering")
        #expect(m.accessLines == ["Helper: Full Disk Access off", "Can open your Trash folder: yes", "Can open the privacy database folder: no"])
        #expect(c.usedTimeouts == [.seconds(10)])
    }

    @Test func installWhenAlreadyApprovedGoesStraightToReady() async {
        let s = FakeHelperService(.notRegistered), c = FakeHelperClient()
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.installHelper()
        #expect(s.calls == ["register"] && m.state == .ready)
    }

    @Test func aFailedRegisterThatIsNotApprovalShowsAMessage() async {
        let s = FakeHelperService(.notRegistered), c = FakeHelperClient()
        s.script([.init(status: .notRegistered, throwing: true)])
        let m = helperModel(s, c)
        await m.installHelper()
        #expect(m.state == .notInstalled)
        #expect(m.message == "macOS did not install the helper. Open Login Items in System Settings, switch Preen on under Allow in the Background, then press the button again. macOS said: the fake failed.")
        await m.refresh()
        #expect(m.message == nil, "the next read clears it")
    }

    @Test func theHelloRequestsHoldOnlyAnIDAndTheOp() async throws {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(c.requests.count == 1)
        for r in c.requests {
            let object = try JSONSerialization.jsonObject(with: r.json) as? [String: Any]
            #expect(Set(object?.keys.map { $0 } ?? []) == ["op", "id"])
            #expect(object?["op"] as? String == "hello")
        }
    }

    // MARK: Wrong place and unsigned

    @Test func aCopyOutsideApplicationsNeverRegistersAndNeverConnects() async {
        for path in ["/Users/someone/Downloads/Preen.app", "/private/var/folders/zz/T/AppTranslocation/ABC/d/Preen.app"] {
            let s = FakeHelperService(.notRegistered), c = FakeHelperClient()
            let m = helperModel(s, c, path: path)
            #expect(m.state == .wrongPlace)
            await m.installHelper()
            await m.refresh()
            #expect(m.state == .wrongPlace)
            #expect(s.calls.isEmpty && c.requests.isEmpty)
            #expect(m.row.text == "macOS starts the helper only for Preen in the Applications folder. Move Preen there and open it again.")
            #expect(m.row.actions.isEmpty, "nothing is registered, so there is nothing to remove")
        }
    }

    @Test func aMovedAppWithARegisteredHelperOffersRemoveAndDoesNotConnect() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        let m = helperModel(s, c, path: "/Users/someone/Desktop/Preen.app")
        await m.refresh()
        #expect(m.state == .wrongPlace && c.requests.isEmpty)
        #expect(m.row.actions == [.remove])
        await m.removeHelper()
        #expect(s.calls == ["unregister"])
        #expect(m.state == .wrongPlace)
    }

    @Test func anAdHocBuildIsUnsignedAndNeverRegisters() async {
        let s = FakeHelperService(.notRegistered), c = FakeHelperClient(team: nil)
        let m = helperModel(s, c)
        #expect(m.state == .unsigned)
        await m.installHelper()
        await m.refresh()
        #expect(m.state == .unsigned)
        #expect(s.calls.isEmpty && c.requests.isEmpty)
        #expect(m.row.text == "This copy of Preen is not signed by its developer, so macOS will not run its helper.")
    }

    // MARK: Update

    @Test func aDifferentBuildIsUpdatedByUnregisterThenRegister() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(build: "00000041"), helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(s.calls == ["unregister", "register"], "unregister first, and its completion is awaited before register")
        #expect(c.requests.count == 2)
        #expect(m.state == .ready && m.updatedNote)
        await m.refresh()
        #expect(!m.updatedNote, "the note lasts until the next read")
    }

    @Test func aDifferentBundlePathIsUpdatedToo() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(bundle: "/Volumes/Old/Preen.app"), helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(s.calls == ["unregister", "register"] && m.state == .ready)
    }

    @Test func stillDifferentAfterTheUpdateIsNoAnswerAndIsNotUpdatedAgain() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(build: "00000041")])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .noAnswer)
        #expect(s.calls == ["unregister", "register"])
        await m.refresh()
        #expect(m.state == .noAnswer)
        #expect(s.calls == ["unregister", "register"], "no loop of updates at every read")
        #expect(m.row.text == "The helper did not start. Press Reinstall Helper. If it still does not start, restart the Mac.")
        #expect(m.row.actions == [.reinstall, .remove])
    }

    @Test func removeAndInstallAgainAfterNoAnswerStartsFresh() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(build: "00000041")])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .noAnswer)
        await m.removeHelper()
        #expect(m.state == .notInstalled)
        c.answers([helloReply()])
        await m.installHelper()
        #expect(m.state == .ready)
    }

    @Test func reinstallAfterNoAnswerRemovesAndRegistersInOnePress() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(build: "00000041")])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .noAnswer)
        let before = s.calls.count
        c.answers([helloReply()])
        await m.reinstallHelper()
        #expect(Array(s.calls.dropFirst(before)) == ["unregister", "register"])
        #expect(m.state == .ready && m.message == nil)
    }

    // MARK: One press installs

    @Test func reinstallWaitsUntilTheHelperAnswers() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient(), sleeps = SleepLog()
        c.answers(Array(repeating: .failure(.connection("refused")), count: 5) + [helloReply()])
        let m = helperModel(s, c, sleeps: sleeps)
        await m.reinstallHelper()
        #expect(m.state == .ready && m.message == nil)
        #expect(c.requests.count == 6)
        #expect(sleeps.pauses == Array(repeating: .milliseconds(500), count: 5), "a pause after each try that failed at once")
    }

    @Test func reinstallNeverShowsNoAnswerWhileSettling() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        s.script([.init(status: .notRegistered, throwing: true), .init(status: .enabled, throwing: false)])
        c.answers(Array(repeating: .failure(.timedOut), count: 4) + [helloReply()])
        let r = PressRecorder()
        let m = helperModel(s, c, onPause: { _ in r.pause() })
        r.model = m
        m.onChange = { _, _ in r.states.append(m.state) }
        await m.reinstallHelper()
        #expect(m.state == .ready)
        #expect(r.states.count >= 5 && !r.states.contains(.noAnswer))
        #expect(r.states.dropLast().allSatisfy { $0 == .starting }, "starting for the whole press, also while register is tried again")
        #expect(r.busy.count == 5 && r.busy.allSatisfy { $0 }, "the button stays disabled for the whole press")
        #expect(r.rows.allSatisfy { $0.spinning && $0.text == SetupText.helperStarting && $0.button == nil })
    }

    @Test func reinstallGivesUpAfterTheSettleTime() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient(), sleeps = SleepLog()
        c.answers([.failure(.connection("refused"))])
        let m = helperModel(s, c, settle: .seconds(2), sleeps: sleeps)
        await m.reinstallHelper()
        #expect(m.state == .noAnswer && m.message == nil)
        #expect(c.requests.count == 5 && sleeps.pauses == Array(repeating: .milliseconds(500), count: 4), "one try after each pause, the last at the end of the settle time")
        #expect(m.row.text == "The helper did not start. Press Reinstall Helper. If it still does not start, restart the Mac.")
    }

    @Test func reinstallTriesRegisterAgain() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient(), sleeps = SleepLog()
        s.script([.init(status: .notRegistered, throwing: true), .init(status: .notRegistered, throwing: true),
                  .init(status: .enabled, throwing: false)])
        c.answers([helloReply()])
        let m = helperModel(s, c, sleeps: sleeps)
        await m.reinstallHelper()
        #expect(s.calls == ["unregister", "register", "register", "register"])
        #expect(sleeps.pauses == [.seconds(1), .seconds(1)])
        #expect(m.state == .ready && m.message == nil)
    }

    @Test func reinstallShowsTheLastRegisterFailure() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        s.numberedErrors = true
        s.script([.init(status: .notRegistered, throwing: true)])
        let m = helperModel(s, c)
        await m.reinstallHelper()
        #expect(s.calls == ["unregister", "register", "register", "register"], "three tries, no more")
        #expect(m.state == .notInstalled)
        #expect(m.message == HelperText.installFailed("fail 3."))
        #expect(m.message?.contains("fail 1") == false && m.message?.contains("fail 2") == false)
    }

    @Test func reinstallSkipsUnregisterWhenNothingIsRegistered() async {
        for status in [HelperServiceStatus.notRegistered, .notFound] {
            let s = FakeHelperService(status), c = FakeHelperClient()
            c.answers([helloReply()])
            let m = helperModel(s, c)
            await m.reinstallHelper()
            #expect(s.calls == ["register"])
            #expect(m.state == .ready && m.message == nil)
        }
    }

    @Test func reinstallIgnoresAFailedUnregisterWhenNothingIsLeft() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        s.unregisterThrowsAfterRemoving = true
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.reinstallHelper()
        #expect(s.calls == ["unregister", "register"])
        #expect(m.state == .ready && m.message == nil)
    }

    @Test func refreshStillGivesUpAfterTwoSilentTries() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient(), sleeps = SleepLog()
        c.answers([.failure(.connection("refused"))])
        let m = helperModel(s, c, sleeps: sleeps)
        await m.refresh()
        #expect(m.state == .noAnswer && c.requests.count == 2)
        #expect(sleeps.pauses.isEmpty, "a plain read does not wait")
        #expect(s.calls.isEmpty)
    }

    @Test func installOnASilentRegisteredHelperReinstalls() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([.failure(.timedOut), .failure(.timedOut), helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .noAnswer)
        await m.installHelper()
        #expect(s.calls == ["unregister", "register"])
        #expect(m.state == .ready && m.message == nil)
    }

    @Test func aNewPressClearsTheOldMessage() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        s.script([.init(status: .notRegistered, throwing: true)])
        let r = PressRecorder()
        let m = helperModel(s, c, onPause: { _ in r.pause() })
        r.model = m
        await m.reinstallHelper()
        #expect(m.message != nil && m.state == .notInstalled)
        // The person pressed again. The first pause comes before any read, while register is tried again.
        r.messages = []
        s.set(.enabled)
        s.script([.init(status: .notRegistered, throwing: true), .init(status: .enabled, throwing: false)])
        c.answers([helloReply()])
        await m.reinstallHelper()
        #expect(!r.messages.isEmpty && r.messages.allSatisfy { $0 == nil }, "the old message is gone as the press starts")
        #expect(m.state == .ready && m.message == nil)
    }

    @Test func settingsOffersReinstallWhenTheHelperDoesNotAnswer() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([.failure(.timedOut)])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .noAnswer)
        #expect(m.row.actions == [.reinstall, .remove], "Reinstall first, then Remove")
        #expect(HelperAction.reinstall.title == "Reinstall Helper")
    }

    @Test func reinstallWhoseRemovalFailsDoesNotRegister() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(build: "00000041")])
        let m = helperModel(s, c)
        await m.refresh()
        let before = s.calls.count
        s.unregisterThrows = true
        await m.reinstallHelper()
        #expect(Array(s.calls.dropFirst(before)).first == "unregister")
        #expect(!s.calls.dropFirst(before).contains("register"))
        #expect(m.state == .noAnswer)
        #expect(m.message != nil)
    }

    @Test func anUpdateWhoseUnregisterFailsEndsInNoAnswerWithAMessage() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        s.unregisterThrows = true
        c.answers([helloReply(build: "00000041")])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(s.calls == ["unregister"], "no register after a failed unregister")
        #expect(m.state == .noAnswer && m.message != nil)
    }

    // MARK: The other answers

    @Test func aStandardUserGetsNotAdmin() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(admin: false)])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .notAdmin && s.calls.isEmpty)
        #expect(m.row.text == "The helper works only for an administrator of this Mac.")
        #expect(m.accessLines.isEmpty, "access lines show only while ready")
    }

    /// Who hears of the change can read the state: that is how the relay learns that only the questions go through.
    @Test func aStandardUserIsToldOfAndStaysNotAdminWhileAskedAgain() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(admin: false), helloReply(admin: false)])
        let m = helperModel(s, c)
        var seen: [HelperState] = []
        m.onChange = { ready, _ in
            #expect(!ready)
            seen.append(m.state)
        }
        await m.refresh()
        #expect(seen.last == .notAdmin)
        let told = seen.count
        await m.refresh()
        #expect(seen.count == told, "a second read takes nothing back")
    }

    @Test func aHelperThatRefusesAnOlderBuildIsOlderThanBefore() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(status: "older-than-before")])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .olderThanBefore && s.calls.isEmpty)
        #expect(m.row.text == "A newer Preen ran on this Mac before. The helper does not work with an older one. Install the newer version.")
        c.answers([errorReply("older-than-before")])
        await m.refresh()
        #expect(m.state == .olderThanBefore)
    }

    @Test func noAnswerTwiceIsNoAnswerAndOnceIsOnlyStarting() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([.failure(.timedOut), .failure(.connection("down"))])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(c.requests.count == 2)
        #expect(m.state == .noAnswer)
        #expect(s.calls.isEmpty, "silence does not register anything")
        // One silence and then an answer is a helper that was slow to start.
        let c2 = FakeHelperClient()
        c2.answers([.failure(.timedOut), helloReply()])
        let m2 = helperModel(FakeHelperService(.enabled), c2)
        await m2.refresh()
        #expect(c2.requests.count == 2 && m2.state == .ready)
        #expect(Set(c2.requests.map(\.id)).count == 2, "each try has its own id")
    }

    @Test func aReplyThatIsNeitherHelloNorErrorCountsAsSilence() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([.success(HelperReply(events: [], reply: Data("nonsense".utf8)))])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .noAnswer)
    }

    @Test func anErrorReplyOtherThanTheKnownOnesIsNoAnswer() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([errorReply("no-person")])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .noAnswer)
    }

    // MARK: Remove

    @Test func theRestartLineStaysAfterRemoveAtEveryLaterLook() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        var line: String? = "Restart the Mac to finish."
        m.noteAfterRemove = { line }
        await m.removeHelper()
        await m.refresh()
        await m.refresh()
        #expect(m.message == "Restart the Mac to finish.")
        // It goes with its reason, and a new install starts clean.
        line = nil
        await m.refresh()
        #expect(m.message == nil)
    }

    /// Preen was opened again after a removal: the line comes from what macOS says of the extension.
    @Test func theRestartLineIsThereAfterPreenWasOpenedAgain() async {
        let m = helperModel(FakeHelperService(.notRegistered), FakeHelperClient())
        var line: String?
        m.lookForExtension = { line = "Restart the Mac to finish." }
        m.noteAfterRemove = { line }
        await m.refresh()
        #expect(m.message == "Restart the Mac to finish.")
    }

    @Test func removeUnregistersAndTheHelperIsNotInstalled() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .ready && m.row.actions == [.remove])
        await m.removeHelper()
        #expect(s.calls == ["unregister"])
        #expect(m.state == .notInstalled && m.hello == nil && m.accessLines.isEmpty)
        #expect(m.message == nil)
    }

    @Test func aFailedRemoveSaysSo() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        s.unregisterThrows = true
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.removeHelper()
        #expect(m.message == "macOS did not remove the helper. the fake failed.")
        #expect(m.state == .ready, "the state is read again, not guessed")
    }

    @Test func theWindowTextsAreExact() {
        #expect(HelperText.removeTitle == "Remove Preen's helper?")
        #expect(HelperText.removeMessage == "System caches, system logs and the files apps left in the system Library will no longer be scanned or cleaned until you install it again.")
        #expect(HelperText.updated == "Preen updated its helper to match this version.")
        #expect(HelperText.needsApproval.hasPrefix("macOS is waiting for you to allow Preen's helper."))
        #expect(HelperText.installButton == "Install Helper" && HelperText.removeButton == "Remove Helper")
        #expect(HelperText.openLoginItemsButton == "Open Login Items Settings")
    }

    // MARK: The update, the first read and the signature

    @Test func aDifferentBuildIsNotUpdatedWhileARelayCallIsOpen() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(build: "00000041"), helloReply(build: "00000041"), helloReply()])
        let m = helperModel(s, c)
        var open = true
        m.hasOpenCalls = { open }
        await m.refresh()
        #expect(s.calls.isEmpty, "an update would unregister a helper that is moving items")
        #expect(m.state == .updating)
        // The call ended: the next read updates.
        open = false
        await m.refresh()
        #expect(s.calls == ["unregister", "register"] && m.state == .ready)
    }

    @Test func theUpdateComesByItselfWhenTheOpenCallsEnd() async throws {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(build: "00000001"), helloReply(build: "00000001"), helloReply()])
        let m = helperModel(s, c)
        var asked = 0
        // The call is open for the first looks and has ended then. Nobody reads the state again.
        m.hasOpenCalls = { asked += 1; return asked < 4 }
        await m.refresh()
        #expect(m.state == .updating && s.calls.isEmpty)
        // Waited for in full only when the update never comes: in a full run thousands of tests share the main thread.
        let end = ContinuousClock.now + .seconds(120)
        while m.state != .ready, ContinuousClock.now < end { try await Task.sleep(for: .milliseconds(10)) }
        #expect(m.state == .ready && s.calls == ["unregister", "register"])
    }

    @Test func theFirstReadIsAwaitedAndMadeWhenNoneIsGoing() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply()])
        let m = helperModel(s, c)
        #expect(!m.checked)
        await m.ensureChecked()
        #expect(m.checked && m.state == .ready && c.requests.count == 1)
        await m.ensureChecked()
        #expect(c.requests.count == 1, "a second wait asks nothing")
    }

    @Test func onlyADeveloperIDChainIsAcceptedAsTheAppsOwnSignature() {
        #expect(HelperRequirement.isDeveloperIDChain(leaf: "Developer ID Application: Someone (AAAAAAAAAA)", authority: "Developer ID Certification Authority"))
        #expect(!HelperRequirement.isDeveloperIDChain(leaf: "Apple Development: Someone (BBBBBBBBBB)", authority: "Apple Worldwide Developer Relations Certification Authority"))
        #expect(!HelperRequirement.isDeveloperIDChain(leaf: "Developer ID Application: Someone (AAAAAAAAAA)", authority: "Apple Worldwide Developer Relations Certification Authority"))
        #expect(!HelperRequirement.isDeveloperIDChain(leaf: "Mac Developer: Someone", authority: "Developer ID Certification Authority"))
    }

    // MARK: Reading the state again

    @Test func aSecondReadOfAReadyHelperReportsNothing() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        #expect(m.state == .ready)
        // From here on every change is counted. The first read began at "starting", which is not ready.
        var told: [Bool] = []
        m.onChange = { ready, _ in told.append(ready) }
        await m.refresh()
        await m.refresh()
        #expect(told.isEmpty && m.state == .ready && c.requests.count == 3)
    }

    @Test func aReadyHelperStaysReadyWhileTheReadRuns() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply(), .failure(.timedOut), helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        // The first try of the second read is silent: the helper is still ready, and the row says so.
        var seen: [HelperState] = []
        m.onChange = { _, _ in seen.append(m.state) }
        await m.refresh()
        #expect(m.state == .ready && seen.isEmpty && m.row.text == HelperText.row(.ready, canRemove: true).text)
    }

    @Test func aReadThatEndsWithoutAnAnswerReportsNotReadyOnce() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        var told: [Bool] = []
        m.onChange = { ready, _ in told.append(ready) }
        c.answers([.failure(.timedOut), .failure(.connection("down"))])
        await m.refresh()
        #expect(told == [false] && m.state == .noAnswer)
        await m.refresh()
        #expect(told == [false])
    }

    @Test func aReadyHelperThatWasRemovedReportsNotReadyOnceWithItsFinalState() async {
        let s = FakeHelperService(.enabled), c = FakeHelperClient()
        c.answers([helloReply()])
        let m = helperModel(s, c)
        await m.refresh()
        var told: [Bool] = []
        m.onChange = { ready, _ in told.append(ready) }
        s.set(.notRegistered)
        await m.refresh()
        #expect(told == [false] && m.state == .notInstalled)
    }

    @Test func theEngineHearsEachChangeBeforeTheScreensAndInOrder() async {
        actor Log { var lines: [String] = []; func add(_ s: String) { lines.append(s) } }
        let log = Log()
        let chain = HelperChangeChain(
            engine: { ready, _, _ in
                if ready { try? await Task.sleep(for: .milliseconds(30)) }
                await log.add("engine \(ready)")
            },
            screens: { ready in await log.add("screens \(ready)") })
        chain.yield(ready: true, build: "1")
        chain.yield(ready: false, build: "")
        chain.yield(ready: true, build: "1")
        chain.finish()
        await chain.drain()
        let lines = await log.lines
        #expect(lines == ["engine true", "screens true", "engine false", "screens false", "engine true", "screens true"])
    }
}
