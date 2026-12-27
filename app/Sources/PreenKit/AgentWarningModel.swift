import CryptoKit
import Foundation
import Observation

/// How the action of an item ended.
public enum AgentWarningOutcome: Equatable, Sendable {
    case running, ended, failed, refused, unknown

    init(_ result: String) {
        self = switch result {
        case "open": .running
        case "done": .ended
        case "failed": .failed
        case "refused": .refused
        default: .unknown
        }
    }
}

/// Where the message is. `done` and `refused` carry the line of the engine's answer.
public enum AgentWarningPhase: Equatable, Sendable {
    case ask, confirmStop, pausing, paused, stopping
    case done(String)
    case refused(String)
}

/// One dangerous action, safe to draw.
public struct AgentWarningItem: Equatable, Sendable, Identifiable {
    /// The id of the action.
    public var id: String
    public var key: AgentControlKey
    public var agent, title, project, command: String
    public var at: Date
    public var outcome: AgentWarningOutcome
    public var rule: String
    /// The engine's own sentence; only for a rule this app has no words for.
    public var reason: String
    /// The session as the Agents section opens it.
    public var ref: AgentLogSessionRef
    var projectHash: String
    var hash: String

    public var failed: Bool { outcome == .failed || outcome == .refused }
    public var deed: String { AgentWarningText.phrase(rule: rule, outcome: outcome) }
    public var headline: String { (agent.isEmpty ? "An agent" : agent) + " " + deed }
    /// Nothing for an action that did not succeed: the advice speaks of what was done.
    public var advice: String { failed ? "" : AgentWarningText.advice(rule: rule) }
    public var ending: String { AgentWarningText.outcome(outcome) }
}

/// A session and the step in it.
public struct AgentWarningTarget: Equatable, Sendable {
    public var ref: AgentLogSessionRef
    public var step: String
    public var at: Date?
}

public struct AgentWarningMessage: Equatable, Sendable {
    public var phase: AgentWarningPhase = .ask
    /// Newest first, at most `AgentWarningModel.kept`.
    public var items: [AgentWarningItem]
    /// The actions beyond those that are listed.
    public var more = 0
    /// The programs the agent started that run now; nil when not known.
    public var held: Int?
    /// What the engine says can be done with the one session; nil until it was asked.
    var control: AgentLogCanControl?
    /// The box "Do not ask again".
    public var dontAsk = false
    var hashes: [String]

    public var count: Int { items.count + more }
    public var title: String {
        count == 1 ? items.first?.headline ?? "" : AgentWarningText.several(count)
    }
    /// The one session of all actions; nil when there are several, and then each line has its own Pause.
    public var session: AgentControlKey? {
        guard let first = items.first?.key, !first.session.isEmpty,
              items.allSatisfy({ $0.key == first }) else { return nil }
        return first
    }
    /// "Do not ask again" needs a project to remember.
    public var canMute: Bool { items.contains { !$0.projectHash.isEmpty } }
}

public enum AgentWarningShow: String, Codable, Sendable { case message, notification }

/// A rule the person does not want to be asked about, in one project. The project is a hash and its last folder's
/// name, which Settings shows.
public struct AgentWarningMute: Codable, Equatable, Sendable, Identifiable {
    public var project, name, rule: String
    public var id: String { project + "/" + rule }
}

public struct AgentWarningSettings: Codable, Equatable, Sendable {
    public var ask = true
    public var showAs = AgentWarningShow.message
    public var pauseAtOnce = false
    public var muted: [AgentWarningMute] = []

    public init() {}

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ask = try c.decodeIfPresent(Bool.self, forKey: .ask) ?? true
        showAs = try c.decodeIfPresent(AgentWarningShow.self, forKey: .showAs) ?? .message
        pauseAtOnce = try c.decodeIfPresent(Bool.self, forKey: .pauseAtOnce) ?? false
        muted = try c.decodeIfPresent([AgentWarningMute].self, forKey: .muted) ?? []
    }
}

/// What the question before quitting says.
public struct AgentQuitQuestion: Equatable, Sendable {
    public var title, text, continueAndQuit, quit, cancel: String
}

/// The mark of an action that was asked about. Hashes and a time only.
struct AgentWarningMark: Codable, Equatable {
    var h, s: String
    var t: Double
    var seen: Bool
}

/// The message about a dangerous action of an agent: which actions make one, what it says and what its buttons
/// do. The panel at the top of the screen draws `current`; nothing here draws.
@MainActor @Observable
public final class AgentWarningModel: AgentLogListener {
    public static let settingsKey = "agentWarningSettings"
    public static let marksKey = "agentWarningMarks"
    static let kept = 20
    static let keptMarks = 500
    /// An older action makes no message: a first read after a start brings old history.
    static let maxAge: TimeInterval = 10 * 60
    static let stays: TimeInterval = 120
    /// How long quitting waits for the answers to Continue.
    static let continueLimit: Duration = .seconds(5)

    public private(set) var current: AgentWarningMessage?
    public var settings: AgentWarningSettings {
        didSet {
            guard settings != oldValue else { return }
            unreadable = false
            save(settings, Self.settingsKey)
        }
    }
    /// Set by the controller of the panel: false while the screen is locked or there is no panel.
    public var canDraw = false
    /// Posts a notification; set by the app.
    @ObservationIgnored public var notify: (@MainActor (PostedAlert) async -> Void)?
    /// Opens the window on a session; set by the model of the app.
    @ObservationIgnored public var onShow: (@MainActor (AgentWarningTarget?) -> Void)?
    /// Opens the window on a session with the sheet that holds its files; set by the model of the app.
    @ObservationIgnored public var onHold: (@MainActor (AgentWarningTarget) -> Void)?

    private var marks: [AgentWarningMark]
    @ObservationIgnored private var unreadable = false
    @ObservationIgnored private var waiting: [AgentWarningItem] = []
    @ObservationIgnored private var targets: [String: AgentWarningTarget] = [:]
    /// The mutes the box of the open message added.
    @ObservationIgnored private var added: [String] = []
    @ObservationIgnored private var hovered = false
    @ObservationIgnored private var remaining = AgentWarningModel.stays
    @ObservationIgnored private var runningSince: Date?
    @ObservationIgnored private var timer: Task<Void, Never>?
    @ObservationIgnored private var shown = 0
    /// What the last cut or give back of this message ended with.
    public private(set) var cutSaid: String?
    /// The engine's answer to the Pause of this message, kept because leaving the session's page clears it.
    private var heldSaid: String?
    /// Why the Pause of a line did not hold its session.
    private var lineSaid: [AgentControlKey: String] = [:]
    /// The sessions the question before quitting named, for an engine that ends while the question stands.
    @ObservationIgnored private var quitHeld: [AgentControlHeld] = []

    @ObservationIgnored private weak var log: AgentLogModel?
    @ObservationIgnored private let store: any PreferenceStore
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let sleep: AgentLogSleep

    public init(store: any PreferenceStore, now: @escaping @Sendable () -> Date = { Date() },
                sleep: @escaping AgentLogSleep = { try await Task.sleep(for: $0) }) {
        self.store = store; self.now = now; self.sleep = sleep
        if let text = store.string(forKey: Self.settingsKey),
           let s = try? JSONDecoder().decode(AgentWarningSettings.self, from: Data(text.utf8)) {
            settings = s
        } else {
            settings = AgentWarningSettings()
            unreadable = store.string(forKey: Self.settingsKey) != nil || store.object(forKey: Self.settingsKey) != nil
        }
        marks = store.string(forKey: Self.marksKey)
            .flatMap { try? JSONDecoder().decode([AgentWarningMark].self, from: Data($0.utf8)) } ?? []
    }

    // MARK: The log

    /// Joins the log of this engine. Its one watch then runs also with no window.
    public func attach(_ log: AgentLogModel) {
        guard self.log !== log else { return }
        detach()
        self.log = log
        log.warnings = self
        log.listen(self)
    }

    /// The engine is gone, and with it the control the buttons would use.
    public func detach() {
        log?.unlisten(self)
        log = nil
        current = nil
        waiting = []
        stopTimer()
    }

    public func logChanged(_ changes: AgentLogChanges?) {
        guard let changes else {
            // The watch came (back): what is paused is read again.
            Task { [weak self] in
                await self?.log?.control.readHeld()
                await self?.log?.control.readCuts()
                self?.heldChanged()
            }
            return
        }
        guard !changes.actions.isEmpty else { return }
        Task { await receive(changes.actions) }
    }

    public func logCleared() {
        waiting = []
        if current?.phase != .paused { close(seen: true) }
        seeAll()
    }

    public func logSwitched() {}

    public func heldChanged() {
        guard let m = current, m.phase == .paused, let key = m.session, let control = log?.control,
              control.heldKnown, !control.isPaused(key, otherwise: true) else { return }
        close(seen: true)
    }

    // MARK: Actions that arrive

    /// The actions of one batch of the watch. An action comes twice: at its start and at its end.
    public func receive(_ actions: [AgentLogAction]) async {
        var fresh: [AgentWarningItem] = []
        for a in actions {
            let high = a.look.filter(\.high)
            guard !high.isEmpty, !update(a, in: &fresh), let start = a.start,
                  now().timeIntervalSince(start) <= Self.maxAge else { continue }
            // A helper's action counts for the session on top.
            let session = a.parentSession.isEmpty ? a.session : a.parentSession
            let projectHash = a.project.isEmpty ? "" : Self.hash(a.project)
            let open = high.filter { look in !settings.muted.contains { $0.project == projectHash && $0.rule == look.rule } }
            let unasked = open.filter { look in !marks.contains { $0.h == Self.hash(a.agent, session, look.rule) } }
            guard let look = unasked.first else { continue }
            let mine = Self.hash(a.agent, session, look.rule)
            for l in unasked {
                // The other rules of the same action are asked about with it, and are not counted again.
                marks.append(AgentWarningMark(h: Self.hash(a.agent, session, l.rule), s: Self.hash(a.agent, session),
                                              t: now().timeIntervalSince1970, seen: l.rule != look.rule))
            }
            let ref = AgentLogSessionRef(agent: a.agent, session: session)
            targets[mine] = AgentWarningTarget(ref: ref, step: a.id, at: start)
            fresh.append(AgentWarningItem(
                id: a.id, key: AgentControlKey(ref), agent: AgentWarningText.clean(a.agent, limit: 60), title: "",
                project: a.project.isEmpty ? ""
                    : AgentWarningText.clean((a.project as NSString).lastPathComponent, limit: 60),
                command: AgentWarningText.command(a.target.isEmpty ? a.tool : a.target), at: start,
                outcome: AgentWarningOutcome(a.result), rule: look.rule,
                reason: AgentWarningText.knows(rule: look.rule) ? "" : AgentWarningText.clean(look.why), ref: ref,
                projectHash: projectHash, hash: mine))
        }
        guard !fresh.isEmpty else { return }
        if marks.count > Self.keptMarks { marks.removeFirst(marks.count - Self.keptMarks) }
        save(marks, Self.marksKey)
        await deliver(fresh.sorted { $0.at > $1.at })
    }

    /// The second arrival of an action that is known: only how it ended changes.
    private func update(_ a: AgentLogAction, in fresh: inout [AgentWarningItem]) -> Bool {
        let outcome = AgentWarningOutcome(a.result)
        var found = false
        func set(_ list: inout [AgentWarningItem]) {
            for i in list.indices where list[i].id == a.id {
                list[i].outcome = outcome
                found = true
            }
        }
        set(&fresh)
        set(&waiting)
        if current != nil { set(&current!.items) }
        return found
    }

    private func deliver(_ items: [AgentWarningItem]) async {
        var pause: [AgentControlKey] = []
        if settings.pauseAtOnce, !unreadable, let control = log?.control {
            for item in items where !item.key.session.isEmpty && !pause.contains(item.key)
                && !control.isPaused(item.key, otherwise: false) {
                pause.append(item.key)
            }
        }
        var opened: Int?
        // With a pause to come, a notification waits for it, so that it can say how the pause ended.
        var later: [AgentWarningItem] = []
        if settings.ask {
            let notifies = settings.showAs == .notification || !canDraw
            var told = notifies
            if settings.showAs == .message {
                switch current?.phase {
                case nil, .done, .refused:
                    open(items)
                    opened = shown
                case .ask:
                    current!.items = Array((items + current!.items).sorted { $0.at > $1.at })
                    current!.more += max(0, current!.items.count - Self.kept)
                    current!.items = Array(current!.items.prefix(Self.kept))
                    current!.hashes += items.map(\.hash)
                    restartTimer()
                    // Once per message: the one that is open was announced already.
                    told = false
                default:
                    waiting += items
                    told = false
                }
            }
            if told {
                if pause.isEmpty { await post(items) } else { later = items }
            }
        } else if !pause.isEmpty {
            later = items
        }
        // A message of one session that is paused at once says so from the start.
        if let n = opened, let key = current?.session, pause.contains(key) { set(.pausing, message: n) }
        var paused: [AgentControlKey] = [], failed: [AgentControlKey] = []
        for key in pause {
            let state = await log?.control.pause(key)
            if log?.control.isPaused(key, otherwise: state == "paused" || state == "partly") == true {
                paused.append(key)
            } else {
                failed.append(key)
                noteLine(key)
            }
            // An action that joined an open message pauses its session as well, and the message says so.
            guard let n = opened ?? (current?.phase == .ask ? shown : nil), n == shown,
                  current?.session == key else { continue }
            set(phase(after: state, of: key, action: .pause), message: n)
        }
        if !later.isEmpty { await post(later, paused: paused, failed: failed) }
        if opened != nil { await details() }
    }

    /// With the sessions "Pause at once" tried to hold, the notification says how that ended.
    private func post(_ items: [AgentWarningItem], paused: [AgentControlKey] = [],
                      failed: [AgentControlKey] = []) async {
        guard let first = items.first else { return }
        var title = items.count == 1 ? first.headline : AgentWarningText.several(items.count)
        var names: [String] = []
        for p in items.map(\.project) where !p.isEmpty && !names.contains(p) { names.append(p) }
        var lines: [String] = []
        func agents(_ keys: [AgentControlKey]) -> String {
            var list: [String] = []
            for key in keys {
                let name = AgentWarningText.clean(key.agent, limit: 60)
                if !list.contains(name) { list.append(name) }
            }
            return AgentControlText.names(list)
        }
        if !paused.isEmpty { lines.append(AgentWarningText.pausedNow(agents(paused))) }
        for key in failed {
            lines.append(AgentWarningText.notPaused(agents([key]), why: log?.control.answers[key]?.spoken ?? ""))
        }
        // With "Ask" off nothing is asked about, so the pause itself is the news.
        if !settings.ask, let line = lines.first { title = line; lines.removeFirst() }
        lines.append(AgentWarningText.projectLine(names))
        await notify?(PostedAlert(kind: .agentAction, title: title, body: lines.joined(separator: " "),
                                  target: .agentAction, detail: first.hash, id: "agent-" + first.hash.prefix(16)))
    }

    private func open(_ items: [AgentWarningItem]) {
        shown += 1
        cutSaid = nil
        heldSaid = nil
        lineSaid = [:]
        added = []
        current = AgentWarningMessage(items: Array(items.prefix(Self.kept)), more: max(0, items.count - Self.kept),
                                      hashes: items.map(\.hash))
        restartTimer()
    }

    /// Asked once for a message: the titles of its sessions and, for one session, what Pause would hold.
    private func details() async {
        guard let log, let m = current else { return }
        let n = shown
        await log.control.readCuts()
        var keys: [AgentControlKey] = []
        for item in m.items where !item.key.session.isEmpty && !keys.contains(item.key) { keys.append(item.key) }
        for key in keys {
            guard let info = try? await log.client.agentlogSession(agent: key.agent, session: key.session, span: nil),
                  n == shown, current != nil else { continue }
            let title = AgentWarningText.clean(info.title, limit: 120)
            for i in current!.items.indices where current!.items[i].key == key { current!.items[i].title = title }
            if key == current!.session { current!.control = info.control }
        }
        guard n == shown, let key = current?.session,
              let answer = try? await log.client.agentlogPrograms(agent: key.agent, session: key.session, span: nil),
              n == shown, current != nil else { return }
        // The agent itself is named beside the number.
        let count = answer.programs.filter { $0.running && $0.agent.isEmpty }.count
        current!.held = count > 0 ? count : nil
    }

    // MARK: What the panel asks

    public func isPaused(_ item: AgentWarningItem) -> Bool {
        log?.control.isPaused(item.key, otherwise: false) ?? false
    }

    /// What "More" offers for the network of the message's one session: not once the message is done, and
    /// nothing while another action of the session runs.
    public var cutChoice: AgentControlMenuItem? {
        guard let m = current, let key = m.session, m.phase == .ask || m.phase == .paused,
              let control = log?.control, control.running[key] == nil else { return nil }
        return control.cutChoice(key, control: m.control)
    }

    /// Cuts or gives back, as `cutChoice` says. It asks nothing and leaves the phase as it is.
    public func toggleCut() async {
        guard let choice = cutChoice, let key = current?.session, let log else { return }
        let n = shown
        cutSaid = nil
        if choice == .cut { await log.control.cut(key) } else { await log.control.uncut(key) }
        guard n == shown, current != nil else { return }
        cutSaid = log.control.answers[key]?.spoken
        // Whether it can be cut again is part of the session's page.
        let info = try? await log.client.agentlogSession(agent: key.agent, session: key.session, span: nil)
        if n == shown, current != nil, let info { current!.control = info.control }
    }

    /// What the engine holds of the message's one session, in the words of its answer to Pause.
    public var heldLine: String? {
        heldSaid ?? (cutSaid == nil ? current?.session.flatMap { log?.control.answers[$0]?.spoken } : nil)
    }

    /// Under a line of a message of several sessions: why its Pause did not hold it.
    public func lineAnswer(_ key: AgentControlKey) -> String? {
        log?.control.isPaused(key, otherwise: false) == true ? nil : lineSaid[key]
    }

    private func noteLine(_ key: AgentControlKey) {
        lineSaid[key] = log?.control.answers[key]?.spoken
            ?? (log?.control.engineGone == true ? EngineText.stopped : nil)
    }

    /// True while the message says that a pause was refused.
    public private(set) var offersRetry = false

    /// Sends nothing. The message goes, and what it listed is seen.
    public func skip() { close(seen: true) }

    /// Without a key: the one session of the message. With one: a line of a message of several.
    public func pause(_ key: AgentControlKey? = nil) async {
        guard let m = current, m.phase == .ask || m.phase == .confirmStop, let control = log?.control,
              let target = key ?? m.session else { return }
        let n = shown
        if m.session == target {
            set(.pausing, message: n)
            let state = await control.pause(target)
            let next = phase(after: state, of: target, action: .pause)
            set(next, message: n)
            if case .refused = next, n == shown { offersRetry = true }
        } else {
            lineSaid[target] = nil
            await control.pause(target)
            if n == shown { noteLine(target) }
        }
    }

    /// "Try Again" after a refused pause: the same pause once more. Nothing else is asked for.
    public func retry() async {
        guard offersRetry, case .refused = current?.phase else { return }
        set(.ask, message: shown)
        await pause()
    }

    public func stop() {
        guard let m = current, m.session != nil, m.phase == .ask || m.phase == .paused else { return }
        set(.confirmStop, message: shown)
    }

    public func cancelStop() {
        guard current?.phase == .confirmStop, let key = current?.session else { return }
        set(log?.control.isPaused(key, otherwise: false) == true ? .paused : .ask, message: shown)
    }

    public func confirmStop() async {
        guard current?.phase == .confirmStop, let key = current?.session, let control = log?.control else { return }
        let n = shown
        set(.stopping, message: n)
        let state = await control.stop(key)
        set(phase(after: state, of: key, action: .stop), message: n)
    }

    public func resume() async {
        guard current?.phase == .paused, let key = current?.session, let control = log?.control else { return }
        let n = shown
        let state = await control.resume(key)
        guard n == shown, current != nil else { return }
        if !control.isPaused(key, otherwise: true) {
            close(seen: true)
        } else {
            set(phase(after: state, of: key, action: .resume), message: n)
        }
    }

    /// Opens the session at the step; the newest item when none is named.
    @discardableResult
    public func showInTimeline(_ itemID: String? = nil) -> AgentWarningTarget? {
        guard let m = current, let item = m.items.first(where: { $0.id == itemID }) ?? m.items.first else { return nil }
        let target = AgentWarningTarget(ref: item.ref, step: item.id, at: item.at)
        close(seen: true)
        onShow?(target)
        return target
    }

    /// Only for a message of one session. The message stays as it is: nothing was decided.
    public var offersHold: Bool {
        guard let m = current, m.session != nil, log != nil else { return false }
        switch m.phase {
        case .ask, .paused, .done: return true
        default: return false
        }
    }

    @discardableResult
    public func holdFiles() -> AgentWarningTarget? {
        guard offersHold, let item = current?.items.first else { return nil }
        let target = AgentWarningTarget(ref: item.ref, step: "", at: nil)
        onHold?(target)
        return target
    }

    /// The click on a notification. After a restart the session is not known, and Activity opens.
    public func openNotified(_ token: String) {
        onShow?(targets[token])
    }

    public func dontAskAgain(_ on: Bool) {
        guard var m = current, m.dontAsk != on else { return }
        m.dontAsk = on
        current = m
        if on {
            for item in m.items where !item.projectHash.isEmpty {
                let mute = AgentWarningMute(project: item.projectHash, name: item.project, rule: item.rule)
                guard !settings.muted.contains(where: { $0.id == mute.id }) else { continue }
                settings.muted.append(mute)
                added.append(mute.id)
            }
        } else {
            settings.muted.removeAll { added.contains($0.id) }
            added = []
        }
    }

    public func askAgain(_ mute: AgentWarningMute) { settings.muted.removeAll { $0.id == mute.id } }
    public func askAgainForAll() { settings.muted = [] }

    /// Nobody chose: the message leaves and stays counted in the menu bar.
    public func timeRanOut() {
        switch current?.phase {
        case .ask, .confirmStop, .done, .refused: close(seen: false)
        default: break
        }
    }

    /// The time stands while the pointer is over the message.
    public func hovering(_ on: Bool) {
        guard on != hovered else { return }
        hovered = on
        if on {
            if let since = runningSince { remaining = max(0, remaining - now().timeIntervalSince(since)) }
            timer?.cancel()
            timer = nil
            runningSince = nil
        } else if current != nil, runningSince == nil, timed {
            arm()
        }
    }

    // MARK: Seen

    /// The actions nobody dealt with or looked at.
    public var needLook: Int { marks.filter { !$0.seen }.count }

    /// The session, when exactly one action needs a look and it is still known.
    public var needLookTarget: AgentWarningTarget? {
        let open = marks.filter { !$0.seen }
        return open.count == 1 ? targets[open[0].h] : nil
    }

    public func sessionOpened(agent: String, session: String) {
        let s = Self.hash(agent, session)
        see { $0.s == s }
    }

    public func activityOpened() { seeAll() }

    private func seeAll() { see { _ in true } }

    private func see(_ which: (AgentWarningMark) -> Bool) {
        var changed = false
        for i in marks.indices where !marks[i].seen && which(marks[i]) {
            marks[i].seen = true
            changed = true
        }
        if changed { save(marks, Self.marksKey) }
    }

    // MARK: Quitting

    /// Nil when nothing is paused, and when the Mac logs out or restarts, which is never held up.
    public func quitQuestion(macIsEnding: Bool = false) -> AgentQuitQuestion? {
        quitHeld = log?.control.held ?? []
        let n = quitHeld.count
        guard n > 0, !macIsEnding else { return nil }
        var text = AgentWarningText.quitText(n)
        let cut = (log?.control.cuts ?? []).map { $0.title.isEmpty ? $0.agent : $0.title }
        if !cut.isEmpty { text += " " + AgentWarningText.quitCut(cut) }
        return AgentQuitQuestion(title: AgentWarningText.quitTitle(n), text: text,
                                 continueAndQuit: AgentWarningText.continueAndQuit, quit: AgentWarningText.quit,
                                 cancel: AgentWarningText.cancel)
    }

    /// The sessions that are still held afterwards, also those whose answer did not come in time.
    public func continueAll() async -> [AgentControlHeld] {
        guard let control = log?.control else { return quitHeld }
        let keys = control.held.map(\.key)
        let work = Task { for key in keys { await control.resume(key) } }
        await wait(for: work, atMost: Self.continueLimit)
        return control.held
    }

    /// Returns when the work ended or the limit passed. The work is not cancelled: what was sent stays sent.
    private func wait(for work: Task<Void, Never>, atMost limit: Duration) async {
        let once = Once()
        let sleep = sleep
        await withCheckedContinuation { (done: CheckedContinuation<Void, Never>) in
            once.left = done
            let timer = Task {
                do { try await sleep(limit) } catch { return }
                once.finish()
            }
            Task {
                await work.value
                timer.cancel()
                once.finish()
            }
        }
    }

    @MainActor private final class Once {
        var left: CheckedContinuation<Void, Never>?
        func finish() { left?.resume(); left = nil }
    }

    // MARK: Inside

    private func phase(after state: String?, of key: AgentControlKey, action: AgentControlAction) -> AgentWarningPhase {
        guard let control = log?.control else { return .refused(AgentControlText.lost("")) }
        let line = control.answers[key]?.spoken
        if action == .pause, control.isPaused(key, otherwise: state == "paused" || state == "partly") {
            heldSaid = line
            return .paused
        }
        if action == .stop, state == "stopped" || state == "partly" { return .done(line ?? "") }
        // Without an answer either another action runs, or there is no engine to send to.
        return .refused(line ?? (control.engineGone ? EngineText.stopped
            : AgentControlText.refused("busy", action: action, titles: [])))
    }

    /// Changes the phase of message `n`, and does nothing when another one is shown by now.
    private func set(_ phase: AgentWarningPhase, message n: Int) {
        guard n == shown, current != nil, current!.phase != phase else { return }
        offersRetry = false
        current!.phase = phase
        switch phase {
        case .ask, .done, .refused: restartTimer()
        case .pausing, .paused, .stopping: stopTimer()
        // The time of the question goes on.
        case .confirmStop: if runningSince == nil { restartTimer() }
        }
    }

    private var timed: Bool {
        switch current?.phase {
        case .ask, .confirmStop, .done, .refused: true
        default: false
        }
    }

    private func restartTimer() {
        stopTimer()
        remaining = Self.stays
        if !hovered { arm() }
    }

    private func stopTimer() {
        timer?.cancel()
        timer = nil
        runningSince = nil
    }

    private func arm() {
        runningSince = now()
        let wait = remaining
        timer = Task { [weak self, sleep] in
            do { try await sleep(.seconds(wait)) } catch { return }
            guard !Task.isCancelled else { return }
            self?.timeRanOut()
        }
    }

    private func close(seen: Bool) {
        guard let m = current else { return }
        if seen {
            let hashes = Set(m.hashes)
            see { hashes.contains($0.h) }
        }
        current = nil
        hovered = false
        stopTimer()
        let next = waiting.filter { item in
            !settings.muted.contains { $0.project == item.projectHash && $0.rule == item.rule }
        }
        waiting = []
        guard !next.isEmpty, settings.ask else { return }
        guard settings.showAs == .message else {
            // The person chose notifications while a message was open: what waited is still told.
            Task { [weak self] in await self?.post(next) }
            return
        }
        open(next.sorted { $0.at > $1.at })
        if let key = current?.session, log?.control.isPaused(key, otherwise: false) == true {
            heldSaid = log?.control.answers[key]?.spoken
            set(.paused, message: shown)
        }
        Task { [weak self] in
            await self?.details()
            if self?.canDraw == false { await self?.post(next) }
        }
    }

    private func save(_ value: some Encodable, _ key: String) {
        let enc = JSONEncoder()
        enc.outputFormatting = [.sortedKeys]
        if let data = try? enc.encode(value) { store.set(String(decoding: data, as: UTF8.self), forKey: key) }
    }

    static func hash(_ parts: String...) -> String {
        SHA256.hash(data: Data(parts.joined(separator: "\u{0}").utf8)).map { String(format: "%02x", $0) }.joined()
    }
}
