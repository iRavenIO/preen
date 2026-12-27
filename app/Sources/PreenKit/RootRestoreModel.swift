import Foundation
import Observation

/// Putting back what the root helper moved to the Trash. One question at a time: a dry run
/// first, shown with its steps, then the real restore only on the person's yes. The helper
/// does one thing at a time, so while one restore is going no other starts.
@MainActor
@Observable
public final class RootRestoreModel {
    /// The question the person is asked, or the reason there is none to answer yes to.
    public struct Question: Equatable, Sendable {
        public var record: String
        public var name: String
        public var folder: String
        /// What the dry run says the restore does, in order.
        public var steps: [String]
        /// What a restore does not put back, in words.
        public var notes: [String]
        /// Set when the restore cannot be done: the reason in plain words. There is no yes then.
        public var whyNot: String?

        public var title: String { SystemText.restoreQuestion(name: name, folder: folder) }
        public var canRestore: Bool { whyNot == nil }
    }

    public enum Outcome: Equatable, Sendable {
        case putBack
        /// The reason in plain words.
        case failed(String)

        public var text: String {
            switch self {
            case .putBack: SystemText.restoreDone
            case .failed(let why): why
            }
        }
    }

    /// Set by the window's model from the helper's state. When it is false no Restore is offered.
    public var helperReady = false {
        didSet { if !helperReady { question = nil } }
    }
    public private(set) var question: Question?
    /// The record that is being checked or restored now.
    public private(set) var working: String?
    public private(set) var outcomes: [String: Outcome] = [:]
    /// What the helper says after a restore that worked, in its own words (a startup file says when macOS loads it again).
    public private(set) var notes: [String: String] = [:]

    /// A quiet line under the open question: the owner check did not approve.
    public private(set) var notice: String?
    @ObservationIgnored public var ownerCheck: any OwnerCheck = NoOwnerCheck()

    @ObservationIgnored private let client: any EngineService

    public init(client: any EngineService) { self.client = client }

    /// True when the row of this result gets a Restore button: a system item that was moved, with a record
    /// and the helper's word that it can be put back, while the helper is ready and nothing has been done to it.
    public func canOffer(_ o: ItemOutcome) -> Bool {
        helperReady && o.isSystem && o.state == "trashed" && o.restore?.available == true && !o.record.isEmpty
            && outcomes[o.record] == nil
    }

    /// True when a Restore button can be pressed: no question is open and no restore is going.
    public var isFree: Bool { question == nil && working == nil }

    public func outcome(for record: String) -> Outcome? { outcomes[record] }

    /// The Restore button: asks the helper what a restore would do, and shows the question with it.
    public func begin(_ o: ItemOutcome) async {
        guard isFree, canOffer(o) else { return }
        working = o.record
        defer { working = nil }
        let name = (o.path as NSString).lastPathComponent
        let folder = (o.path as NSString).deletingLastPathComponent
        var notes: [String] = []
        if o.restore?.attributes == true { notes.append(SystemText.restoreAttributes) }
        var q = Question(record: o.record, name: name.isEmpty ? o.path : name, folder: folder.isEmpty ? "/" : folder,
                         steps: [], notes: notes, whyNot: nil)
        switch await ask(record: o.record, dry: true) {
        case .answer(let e):
            q.steps = e.steps
            if e.left > 0 { q.notes.append("Some of its files stay owned by the system.") }
            if !e.restorable || e.state == "refused" || e.state == "failed" {
                q.whyNot = SystemText.restoreWhy(reason: e.reason, detail: e.detail)
            }
        case .failure(let why):
            q.whyNot = why
        }
        // The helper may have gone while the dry run was asked.
        guard helperReady else { return }
        question = q; notice = nil
    }

    /// The person's no, or the close of a question that cannot be answered with a yes.
    public func cancel() { question = nil; notice = nil }

    /// The person's yes: the real restore of the record the question named.
    public func confirm() async {
        guard let q = question, q.canRestore, working == nil else { return }
        guard helperReady else { question = nil; return }
        // A restore is a root move: the owner's word comes first. On a refusal the question stays open.
        working = q.record
        notice = nil
        let line = await ownerCheck.confirm(reason: OwnerText.restoreItem).line
        // Cancel stays active while the check is open, and the helper may be gone by now.
        guard question == q, helperReady else { working = nil; return }
        if let line {
            working = nil
            notice = line
            return
        }
        question = nil
        defer { working = nil }
        switch await ask(record: q.record, dry: false) {
        case .answer(let e):
            if e.state == "done" {
                outcomes[q.record] = .putBack
                let said = DisplayText.safe(e.detail)
                if !said.isEmpty { notes[q.record] = said }
            } else {
                outcomes[q.record] = .failed(SystemText.restoreWhy(reason: e.reason.isEmpty ? "no-answer" : e.reason, detail: e.detail))
            }
        case .failure(let why):
            outcomes[q.record] = .failed(why)
        }
    }

    // MARK: The request

    private enum Asked {
        case answer(RootRestoreDoneEvent)
        case failure(String)
    }

    private func ask(record: String, dry: Bool) async -> Asked {
        do {
            let call = try await client.rootRestore(record: record, dryRun: dry)
            for try await ev in call.events {
                switch ev {
                case .rootRestoreDone(let e):
                    // An answer for another record, or for the other kind of request, is not the answer asked for.
                    guard e.record == record, e.dryRun == dry else { return .failure(SystemText.restoreUnclear) }
                    return .answer(e)
                case .error(let e):
                    return .failure(Self.errorWords(e))
                default: break
                }
            }
            return .failure(SystemText.restoreUnclear)
        } catch let e as EngineError {
            if case .engine(let code, _) = e, code == "unsupported" { return .failure(SystemText.restoreNoHelper) }
            return .failure(SystemText.restoreUnclear)
        } catch {
            return .failure(SystemText.restoreUnclear)
        }
    }

    /// The engine's `root-failed` carries the helper's or the relay's code in brackets at the end of its message.
    static func errorWords(_ e: ErrorEvent) -> String {
        if e.code == "root-failed" || e.code == "bad-reply" {
            if let open = e.message.lastIndex(of: "("), let close = e.message.lastIndex(of: ")"), open < close {
                let code = String(e.message[e.message.index(after: open)..<close])
                return SystemText.restoreWhy(reason: code, detail: "")
            }
            return SystemText.restoreUnclear
        }
        if e.code == "busy" { return SystemText.restoreBusy }
        return SystemText.restoreUnclear
    }
}
