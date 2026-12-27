import Foundation
import Observation

// The Overview: one scan of the whole Mac, step by step, a summary, and one
// plan with one button and one confirmation.

/// One step as the window lists it.
public struct OverviewStepRow: Identifiable, Equatable, Sendable {
    /// The step id: a module id, `memory` or `startup`.
    public var id: String
    public var title: String
    public var index: Int
    public var state: OverviewStepState
    /// The step's own live counts while it runs.
    public var items = 0
    public var bytes: Int64 = 0
    public var figures: OverviewStepFigures?
    /// The engine's plain message when the step failed.
    public var errorMessage = ""

    /// True for a step the window runs itself (Malware, Large Files): the engine cannot skip it.
    public var windowStep = false

    /// True while Skip applies: an engine step that has not ended, or a window step while it runs (Skip stops it
    /// with the step's own stop).
    public var canSkip: Bool { windowStep ? state == .running : (state == .waiting || state == .running) }

    public init(id: String, title: String, index: Int, state: OverviewStepState = .waiting) {
        self.id = id; self.title = title; self.index = index; self.state = state
    }
}

/// A step the Start screen lists before the scan.
public struct OverviewStartStep: Equatable, Sendable, Identifiable {
    public var id: String
    public var name: String
}

/// One broken startup row on the summary, with its tick.
public struct OverviewStartupRow: Identifiable, Equatable, Sendable {
    public var broken: OverviewBrokenRow
    public var ticked: Bool
    public var id: String { broken.row }
    /// True when the row can join the plan: the person can remove it alone.
    public var removable: Bool { broken.rowOutcome == .removable && !ownItem }
    /// True for the item that starts Preen itself at login: never ticked, never in a plan.
    public var ownItem: Bool { StartupText.isPreenOwn(label: broken.label, kind: broken.kind) }
    public var name: String { broken.name }
    public var program: String { OverviewText.program(broken) }
    public var why: String { OverviewText.startupRowWhy(broken) }
    public var status: String { ownItem ? StartupText.preenLoginLine : OverviewText.startupRowStatus(broken, ticked: ticked) }
}

/// A startup row the plan left out, with its reason in words.
public struct OverviewStartupRejection: Equatable, Sendable, Identifiable {
    public var row: String
    public var name: String
    public var reason: String
    public var detail: String
    public var id: String { row }
    public var text: String { OverviewText.startupRejectionText(reason: reason, detail: detail) }
}

/// The one confirmation of a real Overview run. It is made from the plan the
/// engine answered, never from the scan: the storage count, size and where
/// each kind goes, and each startup row by name and program.
public struct OverviewConfirmation: Equatable, Sendable {
    /// The facts of the storage items the clean would act on: the accepted items
    /// that do not ask first, and the ones that ask first whose switch is on. Nil
    /// when the plan holds none and nothing asks first.
    public var storage: CleanPrompt?
    /// The startup rows the plan holds, as it names them.
    public var startup: [PlanStartupRow]
    public var rejectedStorage: [Rejection]
    public var rejectedStartup: [OverviewStartupRejection]
    /// The system part of the plan: what the helper moves as administrator, and its dry run. Nil when the
    /// plan holds no system item.
    public var root: RootPreview?
    /// The items the plan refused only because they ask first, each with a switch
    /// that starts off. An item whose switch stays off is not cleaned.
    public var asks: [Confirmation] = []
    /// The ids of the switches that are on.
    public var on: Set<String> = []
    /// True for a dry run: nothing is removed.
    public var dry = false
    /// True when Preen asked the engine again after the yes and the answer was
    /// not what was shown, so this is the new picture.
    public var changed = false
    /// The threats the clean moves to Preen's quarantine after the rest, as the engine planned them.
    public var threats: OverviewThreatPlan? = nil
    /// The names of the open apps the plan quits and opens again, as the plan names them.
    public var ownerNames: [String] = []

    public var title: String { OverviewText.confirmTitle(self) }
    public var buttonLabel: String { OverviewText.confirmButton(self) }
    public var lines: [String] { OverviewText.confirmLines(self) }
    public var parts: OverviewConfirmParts { OverviewText.confirmParts(self) }
    public var rejectionLines: [String] { OverviewText.rejectionLines(self) }
    /// How many items and startup rows a yes would act on.
    public var runCount: Int { (storage?.count ?? 0) + startup.count + (threats?.count ?? 0) }
    /// The items that ask first and are left off: they are not cleaned.
    public var askedOff: [Confirmation] { asks.filter { !on.contains($0.itemID) } }
}

/// What one startup row of a run came to.
public struct OverviewStartupOutcome: Equatable, Sendable, Identifiable {
    public var row: String
    public var label: String
    public var name: String
    public var program: String
    /// done, would, refused, failed or not-run.
    public var state: String
    public var reason: String
    public var detail: String
    public var trashedTo: String
    public var dryRun: Bool
    public var would: [String]
    public var id: String { row }
    public var text: String { OverviewText.startupOutcomeText(name: name, state: state, reason: reason, detail: detail) }
}

/// What the Done screen shows.
public struct OverviewReport: Equatable, Sendable {
    /// The storage part: the totals, the results per item and the plan's
    /// refusals, as for a module.
    public var storage: DoneReport
    public var startup: [OverviewStartupOutcome] = []
    public var startupRejections: [OverviewStartupRejection] = []
    /// The engine's own count of how the rows ended. Nil when it sent none.
    public var engineStartupTotals: StartupTotals?
    /// The number of rows the plan held.
    public var startupShown = 0
    /// Set when the run ended without the engine's answer.
    public var interrupted: String?
    /// True when the engine's plan accepted nothing, so nothing could run.
    public var nothingAccepted = false
    /// The threat part of the run. Nil when the clean held no threats.
    public var threats: OverviewThreatReport?
    /// One quiet line for each open app the run quit, from its quit and reopen events.
    public var ownerLines: [String] = []

    public var dryRun: Bool { storage.dryRun }
    public var cancelledBeforeRun: Bool { storage.cancelledBeforeRun }
    /// True when the run stopped before the end: the engine's error after rows
    /// ran, or a connection that ended, or a threat part that stopped after some results.
    /// The lists are what happened until then.
    public var isPartial: Bool {
        storage.error != nil || interrupted != nil || (threats.map { $0.notRun != nil && !$0.results.isEmpty } ?? false)
    }

    /// How the startup rows ended: the engine's count, or counted from the rows.
    public var startupTotals: StartupTotals? {
        if let t = engineStartupTotals { return t }
        if startup.isEmpty { return nil }
        var t = StartupTotals()
        for r in startup {
            switch r.state {
            case "done": t.removed += 1
            case "would": t.wouldRemove += 1
            case "refused": t.refused += 1
            case "not-run": t.notRun += 1
            default: t.failed += 1
            }
        }
        return t
    }

    // MARK: What the Done screen says (one count for each thing)

    /// Items the run skipped, listed under "Left alone".
    public var skippedStorage: [ItemOutcome] { storage.results.filter { $0.state == "skipped" } }
    /// Items that failed, listed under "Failed".
    public var failedStorage: [ItemOutcome] { storage.results.filter { $0.state == "failed" } }
    /// The system items the helper moved: each can be put back.
    public var systemMoved: [ItemOutcome] { storage.results.filter { $0.isSystem && $0.state == "trashed" } }
    /// Startup rows the run did not change: refused, or not reached. Listed under "Left alone".
    public var startupLeftAlone: [OverviewStartupOutcome] { startup.filter { $0.state == "refused" || $0.state == "not-run" } }
    /// Startup rows that were removed, would be, or failed. Listed under "Startup items".
    public var startupHandled: [OverviewStartupOutcome] { startup.filter { $0.state != "refused" && $0.state != "not-run" } }

    /// How many things the "Left alone" section lists, and the counter shows: one number.
    public var leftAloneCount: Int {
        storage.leftByChoice.count + skippedStorage.count + storage.rejections.count
            + startupRejections.count + startupLeftAlone.count + (threats.map { $0.refused + $0.left.count } ?? 0)
    }

    /// The Failed counter: storage items and startup rows that failed.
    public var failedCount: Int { storage.failed + (startupTotals?.failed ?? 0) + (threats?.failed ?? 0) }

    /// True when something was removed, moved to the Trash or partly deleted, or a startup row was removed.
    public var didAnything: Bool {
        storage.didAnything || (startupTotals?.removed ?? 0) > 0 || (threats.map { $0.done > 0 && !$0.dryRun } ?? false)
    }

    /// Things that went wrong or were left for a reason: failed items, items and rows
    /// left alone (except what was gone, ignored, or not reached because the person
    /// stopped the run), the plan's refusals, and a run that ended early.
    public var problemCount: Int {
        let t = startupTotals
        let stoppedRows = startup.filter { $0.state == "not-run" && $0.reason == "cancelled" }.count
        let startupProblems = max(0, (t?.failed ?? 0) + (t?.refused ?? 0) + (t?.notRun ?? 0) - stoppedRows)
        // Threats that failed, were left alone, or a threat part that did not run.
        // A threat part that did not run changed nothing: its quiet line says so, it is no problem to count.
        let threatProblems = threats.map { $0.failed + $0.refused + $0.left.count } ?? 0
        return storage.problemCount + startupProblems + startupRejections.count + (interrupted != nil ? 1 : 0) + threatProblems
    }

    /// True when something went wrong that changed the Mac or cost data. Only this gives the Done mark its warning look.
    public var costsSomething: Bool {
        storage.costsSomething || interrupted != nil || (startupTotals?.failed ?? 0) > 0
            || (threats.map { $0.failed > 0 } ?? false)
    }

    /// True when the green tick is honest: nothing went wrong, and the run did something.
    public var wentWell: Bool { problemCount == 0 && !isPartial && (dryRun || didAnything) }

    /// The line above the results when the run did not finish.
    public var warning: String? {
        if cancelledBeforeRun { return "Cancelled before anything ran. Nothing was changed." }
        if let m = interrupted { return m }
        guard let e = storage.error else { return nil }
        let what = dryRun ? "The dry run" : "The clean"
        return "\(what) stopped early. \(OverviewText.errorText(code: e.code, message: e.message)) What is listed here is what happened before it stopped."
    }
}

@MainActor
@Observable
public final class OverviewModel {
    /// Why a new scan is needed.
    public enum NewScanReason: Equatable, Sendable {
        /// The scan is older than the engine accepts a plan for.
        case scanTooOld
        /// The plan's own time ran out, as `expires_in_seconds` said.
        case planExpired
        /// The startup list the rows name is too old.
        case startupListOld
    }

    public enum State: Equatable, Sendable {
        case start
        case scanning
        case summary
        /// The plan is made and nothing has run: the person reads the one confirmation.
        case confirm(OverviewConfirmation)
        /// A plan is being made or run. `dryRun` is the value sent with execute.
        case running(done: Int, total: Int, current: String, dryRun: Bool)
        case done(OverviewReport)
        case needsNewScan(NewScanReason)
        case failed(message: String, logTail: [String])
    }

    // MARK: Published

    public private(set) var state: State = .start {
        didSet {
            syncSelectionOpen()
            // A real clean that removed something makes the stored size check stale.
            if case .done(let r) = state, !r.dryRun, r.didAnything { onCleanDone?() }
        }
    }
    /// Set by the window's model: called when a real clean on the Overview reached its Done page.
    @ObservationIgnored var onCleanDone: (@MainActor () -> Void)?
    /// The steps with their states, counts and figures. Filled when the scan starts.
    public private(set) var steps: [OverviewStepRow] = []
    public private(set) var scanItems = 0
    public private(set) var scanBytes: Int64 = 0
    /// True when a scan has shown no event for a while, for example because
    /// macOS is asking about a folder. Driven by `refreshStall()`.
    public private(set) var scanLooksStalled = false
    /// Every item of the scan that is still shown, of every module.
    public internal(set) var items: [ItemBody] = []
    /// The one selection of the four storage modules.
    public let selection = OverviewSelection(isOpen: false)
    public private(set) var notes: [NoteBody] = []
    /// True while Preen's helper is ready. Set by the window's model.
    public internal(set) var helperReady = false
    /// True when the engine offers the uninstall that the helper finishes: only then a root part exists.
    public internal(set) var supportsRootUninstall = false
    /// True when the last scan had no root part: the helper was not ready when it began, or the engine said so in a note.
    public private(set) var scanHadNoRootPart = false
    @ObservationIgnored private var helperReadyAtScan = false
    /// True when the helper became ready after a scan that had no root part: the summary says so, quietly, and offers
    /// Scan Again.
    public var rootPartMissing: Bool {
        guard supportsRootUninstall, helperReady, scanHadNoRootPart else { return false }
        switch state {
        case .summary: return true
        default: return false
        }
    }
    /// Called by the window's model when the helper's readiness changes. The Overview never scans by itself: when the
    /// helper became ready after a scan with no root part, the summary's quiet line offers Scan Again.
    func helperReadinessChanged(ready: Bool) async {
        helperReady = ready
    }
    public private(set) var groups: [GroupBody] = []
    public private(set) var free = FreeBody()
    public private(set) var scanFinishedAt: Date?
    /// When each step was last scanned. The line "scanned <time>" shows the oldest of them.
    private var stepScanTimes: [String: Date] = [:]
    /// The engine's summary, as it came with the scan.
    public private(set) var summary: OverviewSummary?
    /// Puts back what the helper moved, from the Done screen. Nil where there is none: no Restore is offered.
    @ObservationIgnored public var restores: RootRestoreModel?
    /// What the helper found as system items: worth a look, never ready to clean. Nil when it took no part.
    public private(set) var systemSummary: OverviewSystem?
    /// The startup list the Overview took.
    public private(set) var startupList: OverviewStartupList?
    /// The Protection group of the summary. Set by the window's model only when Protection is on offer.
    public internal(set) var threats: OverviewThreats?
    /// The Large Files step: run by the window after the scan, shown as a card, never ticked and never planned.
    /// Set by the window's model only when Large Files is on offer.
    public internal(set) var largeFiles: OverviewLargeFiles?
    /// The window's own steps (`protection`, `files`) that began in this scan. Until one begins, its row waits,
    /// whatever its phase says from an earlier scan.
    public private(set) var windowStepsBegun: Set<String> = []
    /// The window's own steps that ended in this scan.
    public private(set) var windowStepsEnded: Set<String> = []
    /// The Firewall, for the Network card of the summary. Set by the window's model only when the Firewall is on offer.
    public internal(set) var firewall: FirewallModel?
    /// The blocked requests the window holds now, for the Network card. Set by the window's model.
    @ObservationIgnored var blockedRequests: @MainActor () -> [NetRequest]? = { nil }
    /// The broken startup rows with their ticks.
    public private(set) var startupRows: [OverviewStartupRow] = []
    /// True once a clean has taken items out of the figures.
    public private(set) var afterCleaning = false
    /// True when the engine offers the scan of a part again (`overview-only`). Set by the window's model.
    public internal(set) var supportsPartScan = false
    /// The steps that are being scanned again after a clean. Empty when none. The summary stays on screen meanwhile.
    public private(set) var partScanning: Set<String> = []
    /// True from the start of a part scan's request until its stream is closed.
    private var partStreamOpen = false
    @ObservationIgnored private var partEndWaiters: [CheckedContinuation<Void, Never>] = []
    /// The steps whose scan again did not end well: their cards keep the earlier reading and say so.
    public private(set) var partNotChecked: Set<String> = []
    /// Set by the window's model: true while a module screen asks or runs on the Overview's session. A scan of a part
    /// again then waits, so it never replaces a session that a plan is being made from.
    @ObservationIgnored var sessionInUse: @MainActor () -> Bool = { false }
    @ObservationIgnored private var partGeneration = 0
    @ObservationIgnored private var partCallID: String?
    /// Requests that came while a scan of a part ran: one scan of them follows.
    @ObservationIgnored private var partQueued: Set<String> = []
    /// A line about the last action that is not an outcome (a skip that came
    /// too late, an engine that was busy).
    public private(set) var notice: String?
    /// True once Preen's helper has stopped: the screens then offer Restart, not Try Again.
    public internal(set) var engineStopped = false
    /// Set by the window's model: restarts Preen's helper and every screen with it.
    @ObservationIgnored public var onRestart: (@MainActor () async -> Void)?
    /// True when a restart is on offer: the model knows how to ask for one.
    public var canRestart: Bool { onRestart != nil }
    /// Restarts Preen's helper. Every model is made again at its start state.
    public func restart() async { await onRestart?() }
    /// The ids of the switches that are on in the one confirmation, for the items that ask first.
    public private(set) var askOn: Set<String> = []
    /// The items the person left off in the last question: not cleaned, and said so.
    public private(set) var leftOff: [Confirmation] = []
    /// Touched by `refreshArming()` so a view reading `canConfirmAsk` redraws.
    public private(set) var armingTick = 0
    public private(set) var planShownAt: Date?
    public internal(set) var logPath: String?
    /// The steps the engine runs, in order.
    public let startSteps: [OverviewStartStep]
    /// The chips of the Start screen: every step in the order it runs. The engine's steps first, then the two the
    /// window runs after them: Malware, then Large Files.
    public var startChips: [OverviewStartStep] {
        var list = startSteps
        if threats != nil { list.append(OverviewStartStep(id: "protection", name: OverviewText.stepName("protection", fallback: "Malware"))) }
        if largeFiles != nil { list.append(OverviewStartStep(id: "files", name: OverviewText.stepName("files", fallback: "Large Files"))) }
        // The order of the sidebar; a step it does not know comes last, in its own order.
        let order = Self.chipOrder
        return list.enumerated().sorted {
            (order.firstIndex(of: $0.element.id) ?? order.count, $0.offset) < (order.firstIndex(of: $1.element.id) ?? order.count, $1.offset)
        }.map(\.element)
    }
    static let chipOrder = ["cleanup", "applications", "files", "memory", "startup", "protection", "developer", "virtual-machines", "ai-models"]
    public let preferences: Preferences

    /// Called when the Overview's scan stops being the one to show (a new scan,
    /// a run, Start Over, a failure or a scan that is too old), so modules that
    /// show it return to Start.
    @ObservationIgnored var onRelease: (@MainActor () -> Void)?
    /// Called when a scan has ended in the summary, so the screen shown at its Start page takes the result at once.
    @ObservationIgnored var onSummary: (@MainActor () -> Void)?

    // MARK: Private

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored let now: @Sendable () -> Date
    @ObservationIgnored private let groupTitles: [String: String]
    @ObservationIgnored var session = ""
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var currentCallID: String?
    private var cancelRequested = false
    @ObservationIgnored private var queuedSkips: [String] = []
    @ObservationIgnored private var lastEventAt: Date?
    /// True once the engine's part of the scan has ended: Stop then stops the window step that runs.
    @ObservationIgnored private var engineScanEnded = false
    /// The progress of the window step that runs, as last seen: a change counts as a scan event.
    @ObservationIgnored private var lastWindowMark: String?
    @ObservationIgnored private var runOutcomes: [ItemOutcome] = []
    @ObservationIgnored private var runOwnerQuits: [OwnerStepEvent] = []
    @ObservationIgnored private var runOwnerReopens: [OwnerStepEvent] = []
    @ObservationIgnored private var startupOutcomes: [OverviewStartupOutcome] = []
    private var executeSent = false
    @ObservationIgnored private var pending: PendingPlan?
    @ObservationIgnored private var removedItems: [ItemBody] = []
    @ObservationIgnored private var removedRows: [OverviewBrokenRow] = []
    @ObservationIgnored private var dryRunSetting = true
    /// True while the real run offered after a dry run is under way: Dry run comes on again when it is over or refused.
    @ObservationIgnored private var oneRealRun = false
    /// The report of the finished storage and Startup parts, while the threat part runs.
    @ObservationIgnored private var beforeThreats: OverviewReport?
    @ObservationIgnored private var runDry = true
    private struct PendingPlan {
        var plan: PlanReadyEvent
        var confirmation: OverviewConfirmation
        var byID: [String: ItemBody]
        var dry: Bool
        var freeBefore: FreeBody
        var deadline: Date
        var rows: [PlanStartupRow]
        /// The accepted items that do not ask first, in plan order: what a second plan starts from.
        var baseIDs: [String]
        /// The items sent as confirmed to make this plan (all accepted).
        var confirmedSet: Set<String>
        /// The threat plan that runs after the Overview's plan.
        var threats: OverviewThreatPlan? = nil
        /// The open apps the plan was made to quit. The run states them again.
        var quitOwners: [String] = []
    }

    /// - Parameters:
    ///   - modules: the engine's modules from its hello, for the list of steps and the group names.
    public init(client: any EngineService, modules: [HelloModule] = [], now: @escaping @Sendable () -> Date = { Date() },
                preferences: Preferences = Preferences()) {
        self.client = client; self.now = now; self.preferences = preferences
        // The Files module is its own screen, Privacy removes traces and not space, and plug-ins are chosen one by one:
        // the engine leaves all three out.
        var ids = modules.map(\.id).filter { $0 != "files" && $0 != privacyModuleID && $0 != extensionsModuleID }
        ids.append(contentsOf: ["memory", "startup"])
        var titles: [String: String] = [:]
        for m in modules { titles[m.id] = m.title }
        self.startSteps = ids.map { OverviewStartStep(id: $0, name: OverviewText.stepName($0, fallback: titles[$0] ?? $0)) }
        var gt: [String: String] = [:]
        for m in modules { for g in m.groups { gt[g.id] = g.title } }
        self.groupTitles = gt
        preferences.addObserver { [weak self] in self?.developerModeChanged() }
    }

    // MARK: Dry run

    /// True only in developer mode, where it starts on. With developer mode
    /// off it is false and a clean is real.
    public var dryRun: Bool {
        get { preferences.developerMode && dryRunSetting }
        set { setDryRun(newValue) }
    }
    public var showsDryRunSwitch: Bool { preferences.developerMode }
    public var canChangeDryRun: Bool {
        guard preferences.developerMode else { return false }
        switch state {
        case .start: return true
        case .summary: return true
        default: return false
        }
    }
    @discardableResult
    public func setDryRun(_ on: Bool) -> Bool {
        guard canChangeDryRun else { return false }
        dryRunSetting = on
        oneRealRun = false
        return true
    }

    /// The label of the real run that the result of a dry run offers. Nil when there is no such run to offer.
    public var realRunLabel: String? {
        guard case .done(let report) = state, report.dryRun, showsDryRunSwitch,
              selectedCount > 0 || !tickedRows.isEmpty || threatCount > 0 else { return nil }
        return OverviewText.mainButton(storageCount: selectedCount, storageBytes: selectedSize, startupRows: tickedRows.count,
                                       threats: threatCount, dryRun: false) + "\u{2026}"
    }

    /// After a dry run: back to the summary with Dry run off, then the usual question of a real clean, never past it.
    public func cleanForReal() async {
        guard realRunLabel != nil else { return }
        backToSummary()
        guard setDryRun(false) else { return }
        oneRealRun = true
        await clean()
    }

    private func endOneRealRun() {
        guard oneRealRun else { return }
        oneRealRun = false
        dryRunSetting = true
    }

    /// Developer mode changed: the questions of a real clean were asked under
    /// the old setting and are closed. Nothing is sent. A plan that is still
    /// being made is checked again when it is ready (`dryRunStillMatches`).
    private func developerModeChanged() {
        if case .confirm = state { state = .summary; pending = nil; planShownAt = nil; endOneRealRun() }
        askOn = []
        leftOff = []
    }

    /// True when the Dry run setting is still the one the plan was made under.
    /// If not, the plan is dropped and the person is back on the summary:
    /// a yes given on a screen that showed another setting never runs.
    private func dryRunStillMatches(_ dry: Bool) -> Bool {
        guard dry == dryRun else {
            pending = nil; planShownAt = nil
            notice = OverviewText.settingChanged
            state = .summary
            endOneRealRun()
            return false
        }
        return true
    }

    /// The ticks of the storage items are open to change only on the summary
    /// with no question pending; the module screens opened from the Overview read this.
    private func syncSelectionOpen() {
        let open = selectionOpen
        if selection.isOpen != open { selection.isOpen = open }
    }

    private func release() { onRelease?() }

    private func needNewScan(_ reason: NewScanReason) {
        state = .needsNewScan(reason)
        release()
    }

    // MARK: Steps and scanning

    public var stepsAreRunning: Bool { steps.contains { $0.state == .running } }

    /// The line of a step.
    public func line(for step: OverviewStepRow) -> String {
        if step.windowStep {
            return OverviewText.windowStepLine(step, threats: threats?.findings.count ?? 0, files: largeFiles?.phase)
        }
        let own = storageItems.filter { $0.module == step.id && OwnerQuitText.isQuittable($0) }
        let quittable = OverviewCount(items: own.count, size: own.reduce(0) { $0 + $1.sizeOnDisk })
        return OverviewText.stepLine(step, rules: summary?.rules ?? OverviewRules(), quittable: quittable)
    }

    /// The rows of the scanning screen: the engine's steps, then the two the window runs after them, Malware and
    /// then Large Files, each with its own state. "<n> of <m> steps finished" counts them all.
    public var scanRows: [OverviewStepRow] {
        var rows = steps
        if let t = threats {
            var r = OverviewStepRow(id: "protection", title: OverviewText.stepName("protection", fallback: "Malware"),
                                    index: rows.count + 1, state: .waiting)
            r.windowStep = true
            if windowStepsBegun.contains("protection") {
                switch t.phase {
                case .none: r.state = windowStepsEnded.contains("protection") ? .skipped : .running
                case .scanning: r.state = .running
                case .found: r.state = .done
                case .failed(let m): r.state = .failed; r.errorMessage = m
                }
            }
            rows.append(r)
        }
        if let f = largeFiles {
            var r = OverviewStepRow(id: "files", title: OverviewText.stepName("files", fallback: "Large Files"),
                                    index: rows.count + 1, state: .waiting)
            r.windowStep = true
            if windowStepsBegun.contains("files") {
                switch f.phase {
                case .none: r.state = windowStepsEnded.contains("files") ? .skipped : .running
                case .scanning: r.state = .running
                case .found, .needsAccess: r.state = .done
                case .failed(let m): r.state = .failed; r.errorMessage = m
                }
            }
            rows.append(r)
        }
        return rows
    }

    /// Seconds without a scan event before the screen mentions a system prompt.
    public static let stallAfter: TimeInterval = 20

    /// Recomputes `scanLooksStalled` from the clock. The view calls it every second.
    public func refreshStall() {
        if case .scanning = state, let mark = windowStepMark, mark != lastWindowMark {
            // A window step sends no engine event: its own progress counts as one.
            lastWindowMark = mark
            noteScanEvent()
        }
        guard case .scanning = state, let t = lastEventAt else {
            if scanLooksStalled { scanLooksStalled = false }
            return
        }
        let stalled = now().timeIntervalSince(t) >= Self.stallAfter
        if stalled != scanLooksStalled { scanLooksStalled = stalled }
    }

    private func noteScanEvent() {
        lastEventAt = now()
        if scanLooksStalled { scanLooksStalled = false }
    }

    /// The window step that has begun and not ended, if any.
    private var runningWindowStep: String? {
        for id in ["protection", "files"] where windowStepsBegun.contains(id) && !windowStepsEnded.contains(id) { return id }
        return nil
    }

    /// The progress of the window step that runs, or nil when none runs.
    private var windowStepMark: String? {
        switch runningWindowStep {
        case "protection"?: "protection:" + (threats?.progressMark ?? "")
        case "files"?: "files:" + (largeFiles?.progressMark ?? "")
        default: nil
        }
    }

    /// Runs the whole scan. `skipping` names steps to leave out before they start.
    public func scan(skipping: [String] = []) async {
        switch state {
        case .scanning, .running, .confirm: return
        default: break
        }
        release()
        generation += 1
        let g = generation
        reset()
        helperReadyAtScan = helperReady
        scanHadNoRootPart = false
        selection.changedByPerson = false
        selection.changedGroups = []
        state = .scanning
        steps = startSteps.enumerated().map { OverviewStepRow(id: $1.id, title: $1.name, index: $0 + 1) }
        windowStepsBegun = []
        windowStepsEnded = []
        noteScanEvent()
        do {
            let call = try await client.scanOverview(skip: skipping)
            guard g == generation else { return }
            currentCallID = call.id
            if cancelRequested { try? await client.cancel(call.id) }
            let waiting = queuedSkips
            queuedSkips = []
            for step in waiting { try? await client.cancel(call.id, step: step) }
            var finished = false
            for try await ev in call.events {
                guard g == generation else { return }
                noteScanEvent()
                switch ev {
                case .step(let e): apply(e.body)
                case .progress(let p):
                    scanItems = p.items; scanBytes = p.bytes
                    if !p.step.isEmpty, let n = p.stepItems { updateRow(p.step) { $0.items = n; $0.bytes = p.stepBytes ?? $0.bytes } }
                case .item(let e):
                    items.append(e.item)
                    scanItems += 1; scanBytes += e.item.countedSize
                    updateRow(e.item.module) { r in
                        if r.state == .running { r.items += 1; r.bytes += e.item.countedSize }
                    }
                case .scanDone(let d):
                    finished = true
                    engineScanEnded = true
                    await finishScan(d, generation: g)
                case .error(let e):
                    await fail(message: OverviewText.errorText(code: e.code, message: e.message), generation: g)
                    return
                default: break
                }
            }
            guard g == generation else { return }
            if !finished { await fail(message: "Preen's helper ended the scan without an answer.", generation: g) }
            else { await runWindowSteps(generation: g) }
        } catch {
            await handle(error, generation: g)
        }
    }

    /// After the engine's steps: Malware, then Large Files, while the scanning screen stays. The summary shows only
    /// when both have ended (done, failed or skipped). Stop leads to the Start page; a replaced scan sets nothing.
    private func runWindowSteps(generation g: Int) async {
        guard case .scanning = state else { return }
        if let t = threats, !cancelRequested {
            await runWindowStep("protection") { await t.scan() }
            guard g == generation else { return }
        }
        // Then Large Files: a card only, never in the plan.
        if let f = largeFiles, !cancelRequested {
            await runWindowStep("files") { await f.scan() }
            guard g == generation else { return }
        }
        guard g == generation, case .scanning = state else { return }
        if cancelRequested {
            generation += 1
            reset()
            state = .start
            return
        }
        state = .summary
        onSummary?()
    }

    private func runWindowStep(_ id: String, _ run: () async -> Void) async {
        windowStepsBegun.insert(id)
        lastWindowMark = windowStepMark
        noteScanEvent()
        await run()
        windowStepsEnded.insert(id)
        noteScanEvent()
    }

    /// Stops a window step that runs, with the step's own stop.
    private func stopWindowStep(_ id: String) async {
        switch id {
        case "protection": await threats?.stop()
        case "files": await largeFiles?.stop()
        default: break
        }
    }

    private func updateRow(_ id: String, _ change: (inout OverviewStepRow) -> Void) {
        guard let i = steps.firstIndex(where: { $0.id == id }) else { return }
        change(&steps[i])
    }

    private func apply(_ b: StepBody) { Self.apply(b, to: &steps) }

    private static func apply(_ b: StepBody, to steps: inout [OverviewStepRow]) {
        let st = b.stepState ?? .unrecognised
        if let i = steps.firstIndex(where: { $0.id == b.step }) {
            steps[i].state = st
            if !b.title.isEmpty { steps[i].title = OverviewText.stepName(b.step, fallback: b.title) }
            if b.index > 0 { steps[i].index = b.index }
            if st == .running { steps[i].items = 0; steps[i].bytes = 0 }
            if let f = b.figures { steps[i].figures = f }
            if let e = b.error { steps[i].errorMessage = e.message }
        } else {
            var r = OverviewStepRow(id: b.step, title: OverviewText.stepName(b.step, fallback: b.title.isEmpty ? b.step : b.title),
                                    index: b.index, state: st)
            r.figures = b.figures
            r.errorMessage = b.error?.message ?? ""
            steps.append(r)
            steps.sort { $0.index < $1.index }
        }
    }

    private func finishScan(_ d: ScanDoneEvent, generation g: Int) async {
        if d.state == "cancelled" || cancelRequested {
            // A plan cannot be made from a cancelled scan.
            generation += 1
            reset()
            state = .start
            return
        }
        guard let ov = d.overview, !d.session.isEmpty else {
            await fail(message: "Preen's helper finished the scan without the Overview's summary.", generation: g)
            return
        }
        session = d.session
        notes = d.notes
        scanHadNoRootPart = !helperReadyAtScan || d.notes.contains { $0.reason == AppRootText.noRootPartReason }
        groups = d.groups
        items = ModuleModel.markIncomplete(items, groups: d.groups, notes: d.notes)
        systemSummary = ov.system
        free = d.free
        scanFinishedAt = now()
        stepScanTimes = [:]
        summary = ov.summary
        startupList = ov.startup
        // The final records say how each step ended; the figures stay from its end event.
        for b in ov.steps { apply(b) }
        for o in ov.summary.steps {
            updateRow(o.id) { r in
                if r.figures == nil { r.figures = o.figures }
                if r.errorMessage.isEmpty { r.errorMessage = o.error }
            }
        }
        startupRows = ov.summary.startup.broken.map {
            OverviewStartupRow(broken: $0, ticked: $0.rowOutcome == .removable && $0.ticked && !$0.snapshot.isEmpty)
        }
        selection.selected = Set(storageItems.filter { Self.tickedByDefault($0) }.map(\.id))
        afterCleaning = false
        // The state stays .scanning: the window's steps run next, and the summary shows when they have ended.
    }

    /// Stops the scan at once, or a run after its current item.
    public func cancel() async {
        switch state {
        case .scanning, .running: break
        default: return
        }
        // A second press changes nothing: one cancel is enough.
        guard !cancelRequested else { return }
        cancelRequested = true
        if case .scanning = state, engineScanEnded {
            // The engine's part has ended: stop the window step that runs, if any. The scan then goes to Start.
            if let w = runningWindowStep { await stopWindowStep(w) }
            return
        }
        if let id = currentCallID { try? await client.cancel(id) }
    }

    /// True from the press of Stop until the engine has answered.
    public var isStopping: Bool {
        guard cancelRequested else { return false }
        switch state {
        case .scanning, .running: return true
        default: return false
        }
    }

    /// True while the plan of a clean is being made: the run has not started.
    public var isPreparingPlan: Bool {
        if case .running = state, !executeSent { return true }
        return false
    }

    /// Skips a step that has not ended: the running one or a waiting one.
    public func skip(_ step: String) async {
        if step == "protection" || step == "files" {
            // A window step has no engine step: its row's Skip uses the step's own stop, while it runs.
            guard case .scanning = state, !cancelRequested, runningWindowStep == step else { return }
            await stopWindowStep(step)
            return
        }
        guard case .scanning = state, let row = steps.first(where: { $0.id == step }), row.canSkip else { return }
        guard let id = currentCallID else {
            if !queuedSkips.contains(step) { queuedSkips.append(step) }
            return
        }
        do { try await client.cancel(id, step: step) } catch {
            if case .engine(let code, let message)? = error as? EngineError {
                notice = OverviewText.errorText(code: code, message: message)
            } else {
                notice = "The request to skip \(row.title) did not reach Preen's helper."
            }
        }
    }

    /// Back to the Start screen, dropping everything from the last scan.
    public func startOver() {
        switch state {
        case .scanning, .running: return
        default: break
        }
        generation += 1
        reset()
        state = .start
        endOneRealRun()
        release()
    }

    private func reset() {
        steps = []; scanItems = 0; scanBytes = 0; scanLooksStalled = false
        items = []; selection.selected = []; notes = []; groups = []; free = FreeBody(); scanFinishedAt = nil; stepScanTimes = [:]
        summary = nil; startupList = nil; startupRows = []; afterCleaning = false; notice = nil
        askOn = []; leftOff = []; planShownAt = nil; systemSummary = nil
        session = ""; currentCallID = nil; cancelRequested = false; queuedSkips = []
        lastEventAt = nil; engineScanEnded = false; lastWindowMark = nil; runOutcomes = []; startupOutcomes = []; executeSent = false
        pending = nil; removedItems = []; removedRows = []
        stopPartScan(requeue: false)
        partNotChecked = []
        threats?.reset()
        largeFiles?.reset()
    }

    // MARK: What the screen shows

    /// The cards of the summary, with what a clean has taken out left out.
    public var cards: [OverviewCard] {
        guard let s = adjustedSummary else { return [] }
        var cards = OverviewText.cards(s, groupTitle: groupTitle(_:))
        if let t = threats {
            let c = OverviewText.threatsCard(phase: t.phase, findings: t.findings)
            if let i = cards.firstIndex(where: { $0.kind == .ready }) { cards.insert(c, at: i + 1) } else { cards.insert(c, at: 0) }
        }
        if let fw = firewall, let c = OverviewNetwork.card(state: fw.current, requests: blockedRequests()) {
            // After the Threats card, else after the Ready card.
            let after = cards.firstIndex { $0.kind == .threats } ?? cards.firstIndex { $0.kind == .ready }
            if let i = after { cards.insert(c, at: i + 1) } else { cards.insert(c, at: 0) }
        }
        let systemIDs = Set(items.filter(\.isSystem).map(\.group))
        if let c = OverviewText.systemCard(system: systemSummary, groups: groups, systemGroupIDs: systemIDs, groupTitle: groupTitle(_:)) {
            cards.append(c)
        }
        return cards
    }

    /// The summary with the items and rows that a clean removed taken out:
    /// display arithmetic on the run's results, not a new scan.
    public var adjustedSummary: OverviewSummary? {
        guard let s = summary else { return nil }
        return removedItems.isEmpty && removedRows.isEmpty ? s : OverviewAdjust.apply(s, removed: removedItems, rows: removedRows)
    }

    public func groupTitle(_ id: String) -> String {
        if let g = groups.first(where: { $0.id == id }), let t = g.title, !t.isEmpty { return t }
        return groupTitles[id] ?? id
    }

    /// The items of the four storage modules.
    public var storageItems: [ItemBody] { items.filter { ModuleModel.overviewStorageModules.contains($0.module) } }

    // MARK: Selection

    /// True while ticks can change: on the summary, with no confirmation open.
    var selectionOpen: Bool {
        if case .summary = state { return true }
        return false
    }

    public func isSelected(_ item: ItemBody) -> Bool { selection.selected.contains(item.id) }

    /// Ticks or unticks one storage item. An item of another module, or one
    /// that cannot be ticked, is ignored.
    public func toggle(_ item: ItemBody) {
        guard selectionOpen, ModuleModel.overviewStorageModules.contains(item.module), ModuleModel.canSelect(item) else { return }
        selection.changedByPerson = true
        selection.changedGroups.insert(item.group)
        if selection.selected.contains(item.id) { selection.selected.remove(item.id) } else { selection.selected.insert(item.id) }
    }

    public var selectedItems: [ItemBody] { storageItems.filter { selection.selected.contains($0.id) } }
    public var selectedCount: Int { selectedItems.count }
    public var selectedSize: Int64 { selectedItems.reduce(0) { $0 + $1.sizeOnDisk } }

    /// The items of "Ready to clean" the person's tick covers: preselected and able to be ticked, rows of an open app included.
    public var readyItems: [ItemBody] { storageItems.filter { $0.preselected && ModuleModel.canSelect($0) } }

    /// An item Preen ticks itself: preselected and able to be ticked. An item whose open owner Preen would quit is
    /// never ticked by Preen. The person may tick it.
    static func tickedByDefault(_ item: ItemBody) -> Bool {
        ModuleModel.autoSelectable(item)
    }

    /// The tick of the "Ready to clean" card.
    public var readyTick: TickState {
        let ready = readyItems
        guard !ready.isEmpty else { return .off }
        let n = ready.filter { selection.selected.contains($0.id) }.count
        return n == 0 ? .off : (n == ready.count ? .on : .mixed)
    }

    /// Ticks every ready item, or unticks them when all are ticked.
    public func toggleReady() {
        guard selectionOpen else { return }
        selection.changedByPerson = true
        let ready = readyItems
        selection.changedGroups.formUnion(ready.map(\.group))
        if readyTick == .on { for i in ready { selection.selected.remove(i.id) } }
        else { for i in ready { selection.selected.insert(i.id) } }
    }

    /// The broken startup rows the plan would hold.
    public var tickedRows: [OverviewStartupRow] { startupRows.filter { $0.ticked && $0.removable } }

    /// The tick of the Startup card over the rows that can join the plan.
    public var startupTick: TickState {
        let can = startupRows.filter(\.removable)
        guard !can.isEmpty else { return .off }
        let n = can.filter(\.ticked).count
        return n == 0 ? .off : (n == can.count ? .on : .mixed)
    }

    /// Ticks or unticks one startup row. A row that cannot be removed here has no tick.
    public func toggleStartupRow(_ id: String) {
        guard selectionOpen, let i = startupRows.firstIndex(where: { $0.id == id }), startupRows[i].removable else { return }
        selection.changedByPerson = true
        selection.changedGroups.insert(OverviewSelection.startupKey)
        startupRows[i].ticked.toggle()
    }

    /// Ticks every removable startup row, or unticks them when all are ticked.
    public func toggleStartup() {
        guard selectionOpen else { return }
        selection.changedByPerson = true
        selection.changedGroups.insert(OverviewSelection.startupKey)
        let on = startupTick != .on
        for i in startupRows.indices where startupRows[i].removable { startupRows[i].ticked = on }
    }

    // MARK: The main button

    public var mainButtonLabel: String {
        OverviewText.mainButton(storageCount: selectedCount, storageBytes: selectedSize, startupRows: tickedRows.count,
                                threats: threatCount, dryRun: dryRun)
    }

    public var shortSelectionLine: String {
        OverviewText.shortSelectionLine(selectedCount + tickedRows.count + threatCount)
    }

    public var selectionLine: String {
        OverviewText.selectionLine(storageCount: selectedCount, startupRows: tickedRows.count, threats: threatCount)
    }

    /// The ticked threats: 0 unless the Protection scan found some.
    public var threatCount: Int { threats?.picks.count ?? 0 }

    /// True when the main button has something to do.
    public var canRun: Bool {
        guard case .summary = state, partScanning.isEmpty else { return false }
        return selectedCount > 0 || !tickedRows.isEmpty || threatCount > 0
    }

    public var isScanExpired: Bool {
        guard let t = scanFinishedAt else { return true }
        return now().timeIntervalSince(t) > enginePlanLimit
    }

    /// True while a scan or a run is going, or the confirmation is waiting.
    public var isBusy: Bool {
        switch state {
        case .scanning, .running, .confirm: return true
        default: return false
        }
    }

    /// How long a new question waits before Yes works, so a double click
    /// cannot answer the next question too.
    public static let armAfter = ModuleModel.armAfter

    /// The items that ask first in the open confirmation, each with a switch.
    public var asks: [Confirmation] {
        if case .confirm(let c) = state { return c.asks }
        return []
    }

    /// The first item that asks first in the open confirmation.
    public var currentAsk: Confirmation? { asks.first }

    public func isAskOn(_ itemID: String) -> Bool { askOn.contains(itemID) }

    /// Turns the switch of one item that asks first on or off. Each item has its
    /// own; nothing turns several on at once. The confirmation follows: its count,
    /// size and button are those of what the switches leave on.
    public func setAsk(_ itemID: String, on: Bool) {
        guard case .confirm(let c) = state, c.asks.contains(where: { $0.itemID == itemID }), let ready = pending else { return }
        if on { askOn.insert(itemID) } else { askOn.remove(itemID) }
        state = .confirm(Self.confirmation(of: ready, on: askOn))
    }

    /// True once the one confirmation has been on screen for `armAfter`, and
    /// something is left to clean: an accepted item, a startup row, or a switch that is on.
    public var canConfirmPlan: Bool {
        _ = armingTick
        guard case .confirm(let c) = state, let t = planShownAt else { return false }
        return now().timeIntervalSince(t) >= Self.armAfter && c.runCount > 0
    }

    /// The view calls this when the arming time is over.
    public func refreshArming() { armingTick += 1 }

    /// The main button. The plan is made with nothing confirmed, so the items
    /// that ask first come back refused as needing a yes of their own; they are
    /// listed in the one confirmation, each with a switch that starts off. A real
    /// run then waits for that one confirmation; a dry run with nothing that asks
    /// first goes on.
    public func clean() async {
        guard case .summary = state, canRun else { return }
        if isScanExpired { needNewScan(.scanTooOld); return }
        runDry = dryRun
        notice = nil
        leftOff = []
        askOn = []
        // From here the plan is asked for exactly these, whatever happens to the ticks.
        let picked = threats?.picks ?? []
        await makePlan(ids: selectedItems.map(\.id), rows: tickedRows.map(\.broken), threats: picked)
    }

    // MARK: Plan

    /// Asks the engine for a plan and checks the answer. Returns nil when the
    /// request failed or was overtaken: the state is already set. The plan may
    /// hold only what was asked for, never a permanent delete, and no item twice.
    private func askPlan(generation g: Int, ids: [String], confirmed: [String: Bool],
                         startup: OverviewStartupRequest?, quitOwners: [String] = []) async -> PlanReadyEvent? {
        let byID = Dictionary(items.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let askedRows = Set(startup?.rows ?? []), askedItems = Set(ids)
        let askedSnapshot = startup?.snapshot ?? ""
        do {
            let call = try await client.planOverview(session: session, items: ids, confirmed: confirmed, startup: startup,
                                                     quitOwners: quitOwners)
            guard g == generation else { return nil }
            var ready: PlanReadyEvent?
            for try await ev in call.events {
                guard g == generation else { return nil }
                switch ev {
                case .planReady(let p): ready = p
                case .error(let e):
                    await failPlan(e, generation: g)
                    return nil
                default: break
                }
            }
            guard g == generation else { return nil }
            guard let ready else {
                await fail(message: "Preen's helper ended the plan without an answer.", generation: g)
                return nil
            }
            // The plan may quit only the open apps that were asked about.
            guard Set(ready.ownerQuits.map { $0.bundleID.lowercased() }).isSubset(of: Set(quitOwners.map { $0.lowercased() })) else {
                await fail(message: "Preen's helper made a plan that quits apps that were not asked for. Nothing was removed.", generation: g)
                return nil
            }
            // The Overview always moves items to the Trash: a plan that deletes for good is never shown or run.
            if ready.removal == Removal.deletePermanently.rawValue || ready.accepted.contains(where: { $0.action == PlanReadyEvent.permanentAction }) {
                await fail(message: "Preen's helper made a plan that deletes permanently, which the Overview never does. Nothing was changed.", generation: g)
                return nil
            }
            let acceptedRows = ready.startup?.accepted ?? []
            if ready.accepted.contains(where: { !askedItems.contains($0.item) })
                || acceptedRows.contains(where: { !askedRows.contains($0.row) || $0.snapshot != askedSnapshot }) {
                await fail(message: "Preen's helper made a plan with something that was not asked for. Nothing was changed.", generation: g)
                return nil
            }
            // System items come with their own block: what the helper moves, and its dry run. A plan that
            // accepts system items without it is never shown or run.
            if ready.hasSystemItems, RootPreview(plan: ready, items: byID) == nil {
                await fail(message: "Preen's helper made a plan with system items it did not describe. Nothing was changed.", generation: g)
                return nil
            }
            // An item that asks first is never accepted without the yes of its own switch.
            if ready.accepted.contains(where: { a in (byID[a.item].map(Self.asksFirst) ?? false) && confirmed[a.item] != true }) {
                await fail(message: "Preen's helper accepted an item that asks first without your yes. Nothing was changed.", generation: g)
                return nil
            }
            if Set(ready.accepted.map(\.item)).count != ready.accepted.count || Set(acceptedRows.map(\.row)).count != acceptedRows.count {
                await fail(message: "Preen's helper made a plan that lists the same item twice. Nothing was changed.", generation: g)
                return nil
            }
            return ready
        } catch {
            await handle(error, generation: g)
            return nil
        }
    }

    /// True for an item that needs a yes of its own: it asks first, or the Finder moves it.
    static func asksFirst(_ it: ItemBody) -> Bool { it.risk == "never-auto" || it.viaFinder }

    /// Makes the plan of a plan answer: what it accepts, what asks first, what it
    /// refused. `previous` is the plan this one follows (a second plan), whose
    /// asks and refusals carry over.
    private func assemble(_ got: PlanReadyEvent, requested: Set<String>, confirmedSet: Set<String>, previous: PendingPlan?,
                          byID: [String: ItemBody], dry: Bool, freeBefore: FreeBody, changed: Bool) -> PendingPlan {
        func rejection(_ r: RejectedBody) -> Rejection {
            Rejection(itemID: r.item, path: byID[r.item]?.path ?? "", title: byID[r.item]?.title ?? "", reason: r.reason, detail: r.detail)
        }
        let acceptedIDs = got.accepted.map(\.item)
        let acceptedSet = Set(acceptedIDs)
        let refusedHere = Dictionary(got.rejected.map { ($0.item, $0) }, uniquingKeysWith: { a, _ in a })
        // Items that ask first: the earlier asks that are still possible, then the ones this plan refused for it.
        var asks: [Confirmation] = []
        var seen = Set<String>()
        func add(_ id: String) {
            guard !seen.contains(id), let it = byID[id] else { return }
            seen.insert(id)
            asks.append(Confirmation(itemID: it.id, title: it.title, path: it.path, size: it.sizeOnDisk, label: it.label,
                                     remove: it.remove, commandLine: it.commandLine, tool: it.tool, viaFinder: it.viaFinder))
        }
        for a in previous?.confirmation.asks ?? [] {
            if acceptedSet.contains(a.itemID) || (refusedHere[a.itemID]?.reason ?? "needs-confirmation") == "needs-confirmation" { add(a.itemID) }
        }
        for r in got.rejected where r.reason == "needs-confirmation" && requested.contains(r.item) && !confirmedSet.contains(r.item) { add(r.item) }
        // What was refused for another reason: the earlier refusals, then this plan's.
        var rejectedStorage = (previous?.confirmation.rejectedStorage ?? []).filter { refusedHere[$0.itemID] == nil && !acceptedSet.contains($0.itemID) }
        rejectedStorage.append(contentsOf: got.rejected.filter { !($0.reason == "needs-confirmation" && requested.contains($0.item) && !confirmedSet.contains($0.item)) }.map(rejection))
        let acceptedRows = got.startup?.accepted ?? []
        var nameOf: [String: String] = [:]
        for r in startupList?.rows ?? [] { nameOf[r.id] = StartupText.name(r) }
        for r in startupRows { nameOf[r.id] = r.name }
        let newRejectedRows = (got.startup?.rejected ?? []).map {
            OverviewStartupRejection(row: $0.row, name: nameOf[$0.row] ?? $0.row, reason: $0.reason, detail: $0.detail)
        }
        let rejectedRows = (previous?.confirmation.rejectedStartup ?? []).filter { p in !newRejectedRows.contains { $0.row == p.row } } + newRejectedRows
        // What is on stays on only when the engine still accepted it with a yes.
        let confirmedNow = confirmedSet.intersection(acceptedSet)
        let on = confirmedNow.intersection(Set(asks.map(\.itemID)))
        let base = acceptedIDs.filter { !on.contains($0) }
        var ready = PendingPlan(plan: got, confirmation: OverviewConfirmation(storage: nil, startup: acceptedRows, rejectedStorage: rejectedStorage,
                                                                               rejectedStartup: rejectedRows),
                                byID: byID, dry: dry, freeBefore: freeBefore, deadline: now(), rows: acceptedRows,
                                baseIDs: base, confirmedSet: on)
        ready.confirmation.asks = asks
        ready.confirmation.root = got.hasSystemItems ? RootPreview(plan: got, items: byID) : nil
        ready.confirmation.dry = dry
        ready.confirmation.changed = changed
        ready.confirmation.ownerNames = got.ownerQuits.map { $0.name.isEmpty ? $0.bundleID : $0.name }
        ready.confirmation = Self.confirmation(of: ready, on: on)
        return ready
    }

    /// The confirmation of a plan under the switches that are on: the accepted items
    /// that do not ask first, and the asks that are on, counted as the clean would do them.
    private static func confirmation(of ready: PendingPlan, on: Set<String>) -> OverviewConfirmation {
        var c = ready.confirmation
        let asks = c.asks
        let on = on.intersection(Set(asks.map(\.itemID)))
        let counted = (ready.baseIDs + asks.map(\.itemID).filter { on.contains($0) }).compactMap { ready.byID[$0] }
        c.on = on
        c.storage = counted.isEmpty && asks.isEmpty ? nil
            : CleanPrompt(items: counted, mode: ready.dry ? .dry : .real, ask: asks, on: on)
        return c
    }

    private func makePlan(ids: [String], rows: [OverviewBrokenRow], threats picked: [ProtectFinding] = []) async {
        generation += 1
        let g = generation
        let byID = Dictionary(items.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let dry = runDry
        let freeBefore = free
        let startupReq: OverviewStartupRequest? = rows.isEmpty ? nil
            : OverviewStartupRequest(snapshot: rows[0].snapshot, rows: rows.map(\.row), count: rows.count)
        // The open apps of the ticked rows that Preen can quit and open again.
        let ownerList = OwnerQuitText.quitList(for: ids.compactMap { byID[$0] })
        state = .running(done: 0, total: ids.count + rows.count + picked.count, current: "", dryRun: dry)
        cancelRequested = false
        executeSent = false
        runOutcomes = []
        startupOutcomes = []
        currentCallID = nil

        let got: PlanReadyEvent
        if ids.isEmpty && rows.isEmpty {
            // Threats only: the Overview's own plan is not asked for.
            got = PlanReadyEvent(requestID: "", plan: "")
        } else {
            // Nothing is confirmed in this request: the items that ask first come back as needing a yes.
            guard let p = await askPlan(generation: g, ids: ids, confirmed: [:], startup: startupReq, quitOwners: ownerList) else { return }
            got = p
        }
        var tp: OverviewThreatPlan?
        if !picked.isEmpty {
            tp = await threats?.plan()
            guard g == generation else { return }
        }
        var ready = assemble(got, requested: Set(ids), confirmedSet: [], previous: nil, byID: byID, dry: dry, freeBefore: freeBefore, changed: false)
        ready.threats = tp
        ready.confirmation.threats = tp
        ready.quitOwners = ownerList
        await present(&ready, generation: g)
    }

    /// Shows a plan as the one confirmation, runs a dry run that asks nothing,
    /// or ends with a report when the plan holds nothing the person can still choose.
    private func present(_ ready: inout PendingPlan, generation g: Int) async {
        let got = ready.plan
        let threatCount = ready.threats?.count ?? 0
        if ready.baseIDs.isEmpty && ready.rows.isEmpty && ready.confirmation.asks.isEmpty && threatCount == 0 || cancelRequested {
            var d = emptyReport(dry: ready.dry, freeBefore: ready.freeBefore, rejections: ready.confirmation.rejectedStorage)
            d.cancelledBeforeRun = cancelRequested
            var r = OverviewReport(storage: d)
            r.startupRejections = ready.confirmation.rejectedStartup
            r.nothingAccepted = !cancelRequested
            // Threats the plan left out, or a plan that could not be made, are said.
            if !cancelRequested, let tp = ready.threats, !tp.left.isEmpty || tp.failure != nil {
                r.threats = OverviewThreatReport(dryRun: ready.dry, left: tp.left, notRun: tp.failure)
            }
            pending = nil
            state = .done(r)
            return
        }
        let seconds = Self.planSeconds(got, threats: ready.threats)
        ready.deadline = now().addingTimeInterval(TimeInterval(seconds))
        pending = ready
        if seconds <= 0 { pending = nil; needNewScan(.planExpired); return }
        guard dryRunStillMatches(ready.dry) else { return }
        if ready.dry && ready.confirmation.asks.isEmpty && got.ownerQuits.isEmpty {
            await execute(ready, generation: g)
            return
        }
        askOn = ready.confirmedSet
        planShownAt = now()
        state = .confirm(Self.confirmation(of: ready, on: askOn))
    }

    /// The seconds a plan may still run: the earlier of the Overview plan's and the threat plan's. With no Overview
    /// plan, the threat plan's.
    private static func planSeconds(_ got: PlanReadyEvent, threats tp: OverviewThreatPlan?) -> Int {
        let threatSeconds = tp.flatMap { $0.plan.isEmpty ? nil : $0.expiresIn }
        if got.plan.isEmpty, let t = threatSeconds { return t }
        let own = got.expiresInSeconds ?? Int(enginePlanLimit)
        return threatSeconds.map { min(own, $0) } ?? own
    }

    private func emptyReport(dry: Bool, freeBefore: FreeBody, rejections: [Rejection]) -> DoneReport {
        DoneReport(deleted: 0, trashed: 0, skipped: 0, failed: 0, freedBytes: 0, trashedBytes: 0, dryRun: dry,
                   results: [], rejections: rejections, freeBefore: freeBefore, freeAfter: nil)
    }

    /// An error answer to the plan request: a scan or list that is too old
    /// leads to a new scan, a busy engine back to the summary, anything else to Failed.
    private func failPlan(_ e: ErrorEvent, generation g: Int) async {
        switch e.code {
        case "unknown-session", "scan-not-finished", "scan-expired", "not-overview-session":
            generation += 1
            needNewScan(.scanTooOld)
        case "unknown-snapshot":
            generation += 1
            needNewScan(.startupListOld)
        case "busy":
            generation += 1
            notice = OverviewText.errorText(code: e.code, message: e.message)
            state = .summary
            endOneRealRun()
        default:
            await fail(message: OverviewText.errorText(code: e.code, message: e.message), generation: g)
        }
    }

    /// Leaves the confirmation for the summary. Nothing runs and nothing more is sent.
    public func backFromConfirm() {
        guard case .confirm = state else { return }
        state = .summary
        pending = nil
        planShownAt = nil
        askOn = []
        leftOff = []
        endOneRealRun()
    }

    /// The person's yes to the one confirmation. Only its own button calls it.
    ///
    /// With every switch off, the plan the confirmation was made from is run as
    /// it is. With a switch on, a second plan is asked for: the accepted items
    /// that do not ask first plus the ones switched on (sent as confirmed), and
    /// the same startup rows. It is run only when it accepts exactly those items
    /// and exactly those rows. Otherwise the confirmation is shown again with what
    /// the engine now says, and nothing is run. At most one plan request and one
    /// execute follow a yes.
    public func confirmPlan() async {
        guard case .confirm(let shown) = state, let ready = pending, canConfirmPlan else { return }
        guard dryRunStillMatches(ready.dry) else { return }
        if now() >= ready.deadline {
            pending = nil; planShownAt = nil
            needNewScan(.planExpired)
            return
        }
        let on = shown.on
        let wantIDs = ready.baseIDs + shown.asks.map(\.itemID).filter { on.contains($0) }
        if Set(ready.plan.accepted.map(\.item)) == Set(wantIDs) && ready.confirmedSet == on {
            // The plan in hand is exactly what the person was shown and said yes to.
            leftOff = shown.askedOff
            generation += 1
            await execute(ready, generation: generation)
            return
        }
        await secondPlan(from: ready, shown: shown, on: on, wantIDs: wantIDs)
    }

    /// Asks for the plan of the base items plus the switched-on ones, and runs it
    /// only when it accepts exactly those and the same startup rows.
    private func secondPlan(from ready: PendingPlan, shown: OverviewConfirmation, on: Set<String>, wantIDs: [String]) async {
        generation += 1
        let g = generation
        let rows = ready.rows
        let startupReq: OverviewStartupRequest? = rows.isEmpty ? nil
            : OverviewStartupRequest(snapshot: rows[0].snapshot, rows: rows.map(\.row), count: rows.count)
        let dry = ready.dry
        state = .running(done: 0, total: wantIDs.count + rows.count, current: "", dryRun: dry)
        cancelRequested = false
        executeSent = false
        runOutcomes = []
        startupOutcomes = []
        currentCallID = nil
        // Only the items whose switch is on are sent as confirmed. An item left off is not asked for at all.
        var yes: [String: Bool] = [:]
        for id in wantIDs where on.contains(id) { yes[id] = true }
        let ownerList = OwnerQuitText.quitList(for: wantIDs.compactMap { ready.byID[$0] })
        guard let got = await askPlan(generation: g, ids: wantIDs, confirmed: yes, startup: startupReq, quitOwners: ownerList) else { return }
        let sameItems = Set(got.accepted.map(\.item)) == Set(wantIDs)
        let sameRows = Set((got.startup?.accepted ?? []).map(\.row)) == Set(rows.map(\.row))
        // The system part must be the one the confirmation showed: the same items and the same size.
        let before = ready.confirmation.root, after = got.hasSystemItems ? RootPreview(plan: got, items: ready.byID) : nil
        let sameRoot = (before == nil && after == nil)
            || (before != nil && after != nil && before?.rootCount == after?.rootCount && before?.rootBytes == after?.rootBytes
                && Set(before?.steps.map(\.id) ?? []) == Set(after?.steps.map(\.id) ?? []))
        // The owners shown are those of the first plan, less the ones whose rows the person left off.
        let shownOwners = Set(ownerList.map { $0.lowercased() })
        let sameOwners = Set(got.ownerQuits.map { $0.bundleID.lowercased() })
            == Set(ready.plan.ownerQuits.map { $0.bundleID.lowercased() }.filter { shownOwners.contains($0) })
        let matches = sameItems && sameRows && sameRoot && sameOwners && !cancelRequested
        var p = assemble(got, requested: Set(wantIDs), confirmedSet: Set(yes.keys), previous: ready, byID: ready.byID, dry: dry,
                         freeBefore: ready.freeBefore, changed: !matches && !cancelRequested)
        // The threat plan is carried over as it is.
        p.threats = ready.threats
        p.confirmation.threats = ready.threats
        p.quitOwners = ownerList
        guard matches else {
            // Not what was shown (or stopped): show it again as it is now. The person decides again.
            await present(&p, generation: g)
            return
        }
        leftOff = shown.askedOff
        let seconds = Self.planSeconds(got, threats: ready.threats)
        p.deadline = now().addingTimeInterval(TimeInterval(seconds))
        // The threat plan's time was counted from when it was made.
        if ready.threats != nil { p.deadline = min(p.deadline, ready.deadline) }
        pending = p
        if seconds <= 0 { pending = nil; needNewScan(.planExpired); return }
        guard dryRunStillMatches(dry) else { return }
        await execute(p, generation: g)
    }

    // MARK: Run

    /// Asked before a real run whose plan has items or startup rows the helper acts on.
    @ObservationIgnored public var ownerCheck: any OwnerCheck = NoOwnerCheck()

    /// How many of the plan's startup rows the helper acts on, read from the startup list the rows came from.
    func rootRowCount(_ rows: [PlanStartupRow]) -> Int {
        let byID = Dictionary((startupList?.rows ?? []).map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        return rows.filter { r in
            guard let body = byID[r.row] else { return false }
            if case .root = StartupText.control(body) { return true }
            return false
        }.count
    }

    private func execute(_ ready: PendingPlan, generation g: Int) async {
        if ready.plan.plan.isEmpty || (ready.plan.accepted.isEmpty && ready.rows.isEmpty) {
            // No Overview plan to run: only the threats.
            await executeThreatsOnly(ready, generation: g)
            return
        }
        let rootRows = ready.dry ? 0 : rootRowCount(ready.rows)
        if !ready.dry, ready.plan.hasSystemItems || rootRows > 0 {
            // The check is on screen: a second press of the Yes finds the screen busy.
            state = .running(done: 0, total: ready.plan.accepted.count + ready.rows.count, current: "", dryRun: false)
            let count = (ready.plan.administrator?.items ?? ready.plan.accepted.filter { $0.by == administratorBy }.count) + rootRows
            let line = await ownerCheck.confirm(reason: OwnerText.removalOf(count)).line
            guard g == generation else { return }
            // Stop pressed while the check was open: nothing is sent.
            if cancelRequested {
                var d = emptyReport(dry: false, freeBefore: ready.freeBefore, rejections: ready.confirmation.rejectedStorage)
                d.cancelledBeforeRun = true
                pending = nil; planShownAt = nil
                var report = OverviewReport(storage: d)
                report.startupRejections = ready.confirmation.rejectedStartup
                state = .done(report)
                endOneRealRun()
                return
            }
            if let line {
                // Nothing is sent: back to the summary the confirmation came from.
                pending = nil; planShownAt = nil; askOn = []; leftOff = []
                state = .summary
                notice = line
                endOneRealRun()
                return
            }
        }
        let plan = ready.plan, dry = ready.dry, byID = ready.byID
        let total = plan.accepted.count + ready.rows.count + (ready.threats?.count ?? 0)
        let namesByRow = Dictionary(ready.rows.map { ($0.row, $0) }, uniquingKeysWith: { a, _ in a })
        let quitting = ready.confirmation.ownerNames
        state = .running(done: 0, total: total, current: quitting.isEmpty || dry ? "" : OwnerQuitText.quittingLine(names: quitting), dryRun: dry)
        release()
        executeSent = true
        runOutcomes = []
        startupOutcomes = []
        runOwnerQuits = []; runOwnerReopens = []
        beforeThreats = nil
        var runID: String?
        func progress(_ current: String) {
            state = .running(done: runOutcomes.count + startupOutcomes.count, total: total, current: current, dryRun: dry)
        }
        do {
            // A real run of a plan that holds rows states how many the person was shown.
            let call = try await client.executeOverview(plan: plan.plan, dryRun: dry,
                                                        startupCount: (!dry && !ready.rows.isEmpty) ? ready.rows.count : nil,
                                                        quitOwners: ready.quitOwners)
            guard g == generation else { return }
            runID = call.id
            currentCallID = call.id
            if cancelRequested { try? await client.cancel(call.id) }
            for try await ev in call.events {
                guard g == generation else { return }
                switch ev {
                case .ownerQuit(let o) where o.plan == plan.plan: runOwnerQuits.append(o)
                case .ownerReopen(let o) where o.plan == plan.plan: runOwnerReopens.append(o)
                case .startupResult(let r):
                    // A dry run never reports a row as done, and a real run never as would.
                    if r.dryRun != dry || (dry && r.state == "done") || (!dry && r.state == "would") {
                        await interrupt(message: Self.dryRunMismatch(sent: dry), runID: call.id, dry: dry, generation: g, ready: ready)
                        return
                    }
                    let known = namesByRow[r.row]
                    startupOutcomes.append(OverviewStartupOutcome(
                        row: r.row, label: r.label, name: StartupText.visible(known.map { $0.name.isEmpty ? $0.label : $0.name } ?? r.label),
                        program: known?.program ?? "", state: r.state, reason: r.reason, detail: r.detail,
                        trashedTo: r.trashedTo, dryRun: r.dryRun, would: r.would))
                    progress(r.label)
                case .result(let r):
                    if r.dryRun != dry {
                        await interrupt(message: Self.dryRunMismatch(sent: dry), runID: call.id, dry: dry, generation: g, ready: ready)
                        return
                    }
                    let path = r.path.isEmpty ? (byID[r.item]?.path ?? "") : r.path
                    runOutcomes.append(ItemOutcome(itemID: r.item, path: path, state: r.state, reason: r.reason, bytes: r.bytes,
                                                   trashedTo: r.trashedTo, detail: r.detail, label: byID[r.item]?.label ?? "",
                                                   action: r.action, by: r.by, record: r.record, restore: r.restore))
                    progress(path)
                case .runDone(let d):
                    let s = d.summary
                    if s.dryRun != dry {
                        await interrupt(message: Self.dryRunMismatch(sent: dry), runID: call.id, dry: dry, generation: g, ready: ready)
                        return
                    }
                    let storage = DoneReport(deleted: s.deleted, trashed: s.trashed, skipped: s.skipped, failed: s.failed,
                                             freedBytes: s.freedBytes, trashedBytes: s.trashedBytes, dryRun: s.dryRun,
                                             results: runOutcomes, rejections: ready.confirmation.rejectedStorage,
                                             freeBefore: d.freeBefore ?? ready.freeBefore, freeAfter: d.freeAfter, error: d.error,
                                             leftByChoice: leftOff, administrator: d.administrator)
                    var report = OverviewReport(storage: storage)
                    report.startup = startupOutcomes
                    report.startupRejections = ready.confirmation.rejectedStartup
                    report.engineStartupTotals = d.startup
                    report.startupShown = ready.rows.count
                    report.ownerLines = ownerLines()
                    if let tp = ready.threats {
                        if cancelRequested || d.error != nil {
                            report.threats = OverviewThreatReport(dryRun: dry, left: tp.left, notRun: OverviewText.threatsStopped)
                        } else {
                            beforeThreats = report
                            report.threats = await runThreats(tp, dry: dry, done: runOutcomes.count + startupOutcomes.count, total: total)
                            guard g == generation else { return }
                        }
                    }
                    state = .done(report)
                    return
                case .error(let e):
                    // The engine answers execute with a bare error only when nothing ran.
                    if runOutcomes.isEmpty && startupOutcomes.isEmpty {
                        await failRun(e, generation: g)
                    } else {
                        await interrupt(message: OverviewText.errorText(code: e.code, message: e.message), runID: call.id,
                                        dry: dry, generation: g, ready: ready)
                    }
                    return
                default: break
                }
            }
            guard g == generation else { return }
            await interrupt(message: "Preen's helper ended the run without a summary.", runID: call.id, dry: dry, generation: g, ready: ready)
        } catch {
            guard g == generation else { return }
            switch error as? EngineError {
            case .engineExited(let e)?:
                engineStopped = true
                await interrupt(message: Self.exitMessage(e), runID: nil, dry: dry, generation: g, ready: ready)
            case .helloRequired?, .notStarted?:
                await fail(message: "Preen's helper could not be reached.", generation: g)
            default:
                await interrupt(message: "The connection to Preen's helper failed.", runID: runID, dry: dry, generation: g, ready: ready)
            }
        }
    }

    /// One report line for each open app of the run, from its quit and reopen events.
    private func ownerLines() -> [String] {
        var out: [String] = []
        for q in runOwnerQuits {
            let reopen = runOwnerReopens.last { $0.bundleID == q.bundleID }?.state
            out += OwnerQuitText.reportLines(name: q.name.isEmpty ? q.bundleID : q.name, quit: q.state, reopen: reopen)
        }
        return out
    }

    /// A clean of threats only: no Overview plan, no owner check, no execute of the Overview.
    private func executeThreatsOnly(_ ready: PendingPlan, generation g: Int) async {
        let dry = ready.dry
        let total = ready.threats?.count ?? 0
        state = .running(done: 0, total: total, current: "", dryRun: dry)
        release()
        executeSent = true
        runOutcomes = []
        startupOutcomes = []
        beforeThreats = nil
        var report = OverviewReport(storage: emptyReport(dry: dry, freeBefore: ready.freeBefore, rejections: ready.confirmation.rejectedStorage))
        report.startupRejections = ready.confirmation.rejectedStartup
        if let tp = ready.threats {
            if cancelRequested {
                report.threats = OverviewThreatReport(dryRun: dry, left: tp.left, notRun: OverviewText.threatsStopped)
            } else {
                beforeThreats = report
                report.threats = await runThreats(tp, dry: dry, done: 0, total: total)
                guard g == generation else { return }
            }
        }
        state = .done(report)
    }

    /// Runs the threat part after the Overview's own part, with the progress saying so.
    /// Stop pressed before it starts: the threats are not run. Stop pressed while it runs cancels its call.
    private func runThreats(_ tp: OverviewThreatPlan, dry: Bool, done: Int, total: Int) async -> OverviewThreatReport {
        if cancelRequested {
            return OverviewThreatReport(dryRun: dry, left: tp.left, notRun: OverviewText.threatsStopped)
        }
        state = .running(done: done, total: total, current: "Threats", dryRun: dry)
        guard let t = threats else {
            return OverviewThreatReport(dryRun: dry, left: tp.left, notRun: tp.failure ?? OverviewThreats.notHandled)
        }
        var report = await t.run(tp, dry: dry, started: { [weak self] id in
            guard let self else { return }
            self.currentCallID = id
            if self.cancelRequested { try? await self.client.cancel(id) }
        })
        if cancelRequested && report.notRun != nil {
            if report.results.isEmpty {
                report.notRun = OverviewText.threatsStopped
            } else if report.notRun == OverviewThreats.notHandled || report.endedEarly {
                // The person stopped a run that had handled some threats: say so, and name what was not reached.
                let reached = Set(report.results.map(\.findingID))
                report.notReached = tp.items.filter { !reached.contains($0.findingID) }
                let handled = report.results.filter { $0.state == "done" || $0.state == "dry-run" }.count
                report.notRun = OverviewText.threatsStoppedSummary(handled: handled, left: report.notReached.count)
            }
        }
        return report
    }

    /// An error answer to execute with nothing run: a plan that is too old or
    /// spent leads to a new scan; a busy engine gives the plan back.
    private func failRun(_ e: ErrorEvent, generation g: Int) async {
        switch e.code {
        case "plan-expired", "unknown-plan", "plan-used":
            generation += 1
            pending = nil
            needNewScan(.planExpired)
        case "busy":
            generation += 1
            pending = nil
            notice = OverviewText.errorText(code: e.code, message: e.message)
            state = .summary
            endOneRealRun()
        default:
            await fail(message: OverviewText.errorText(code: e.code, message: e.message), generation: g)
        }
    }

    /// A run ended without the engine's answer. The results so far are shown as
    /// a run that was not finished; nothing is resumed.
    private func interrupt(message: String, runID: String?, dry: Bool, generation g: Int, ready: PendingPlan) async {
        guard g == generation else { return }
        generation += 1
        // The engine ended in the threat part: the finished parts stay as they are, and so does what was handled.
        if var report = beforeThreats, let tp = ready.threats {
            beforeThreats = nil
            var part = threats?.underWay ?? OverviewThreatReport(dryRun: dry, left: tp.left)
            if !dry && !part.results.isEmpty { part = part.endedEarlyReport() } else { part.notRun = OverviewText.threatsNotAll }
            report.threats = part
            report.interrupted = message
            state = .done(report)
            if let runID { try? await client.cancel(runID) }
            return
        }
        var deleted = 0, trashed = 0, skipped = 0, failed = 0
        var freed: Int64 = 0, trashedBytes: Int64 = 0
        for o in runOutcomes {
            switch o.state {
            case "deleted": deleted += 1; freed += o.bytes
            case "trashed": trashed += 1; trashedBytes += o.bytes
            case "skipped": skipped += 1
            default: failed += 1
            }
        }
        let storage = DoneReport(deleted: deleted, trashed: trashed, skipped: skipped, failed: failed, freedBytes: freed,
                                 trashedBytes: trashedBytes, dryRun: dry, results: runOutcomes,
                                 rejections: ready.confirmation.rejectedStorage, freeBefore: ready.freeBefore, freeAfter: nil,
                                 leftByChoice: leftOff)
        var report = OverviewReport(storage: storage)
        report.startup = startupOutcomes
        report.startupRejections = ready.confirmation.rejectedStartup
        report.startupShown = ready.rows.count
        report.ownerLines = ownerLines()
        if let tp = ready.threats {
            // The Overview's part did not finish: the threat part never started.
            report.threats = OverviewThreatReport(dryRun: dry, left: tp.left, notRun: OverviewText.threatsStopped)
        }
        report.interrupted = dry
            ? "\(message) The dry run was interrupted and is not resumed. Nothing was changed."
            : "\(message) The clean was interrupted and is not resumed. Some items may already have been removed. Preen's log shows what happened."
        state = .done(report)
        if let runID { try? await client.cancel(runID) }
    }

    private static func dryRunMismatch(sent dry: Bool) -> String {
        dry ? "A dry run was asked for, but Preen's helper reported a real run."
            : "A real run was asked for, but Preen's helper reported a dry run."
    }

    private static func exitMessage(_ e: EngineExit) -> String {
        EngineText.exitMessage(e)
    }

    // MARK: After a run

    /// Back to the summary with what the run removed taken out of the figures.
    /// A dry run takes nothing out. This is display arithmetic on the results,
    /// not a new scan.
    public func backToSummary() {
        guard case .done(let report) = state else { return }
        var again = Set<String>()
        if !report.dryRun {
            let gone = Set(report.storage.results.filter { Self.isGone($0.state) }.map(\.itemID))
            let rows = Set(report.startup.filter { $0.state == "done" }.map(\.row))
            again = Set(items.filter { gone.contains($0.id) }.map(\.module))
            if !rows.isEmpty { again.insert("startup") }
            takeOut(itemIDs: gone, rowIDs: rows)
        }
        pending = nil
        notice = nil
        state = .summary
        endOneRealRun()
        // The parts this clean removed something from are scanned again; Memory never is.
        again.remove("memory")
        wantPartScan(again)
    }

    private static func isGone(_ state: String) -> Bool { state == "deleted" || state == "trashed" || state == "gone" }

    /// The results of a run of Applications, opened from the Overview. The
    /// items that went are taken out of the figures; a dry run changes nothing.
    /// A real run that removed something scans `module` (or the modules of the items that went) again at once.
    public func applyModuleResults(_ outcomes: [ItemOutcome], dryRun: Bool, module: String? = nil) {
        guard !dryRun else { flushPartQueue(); return }
        let gone = Set(outcomes.filter { Self.isGone($0.state) }.map(\.itemID))
        var again = Set(items.filter { gone.contains($0.id) }.map(\.module))
        if let module, !gone.isEmpty { again.insert(module) }
        takeOut(itemIDs: gone, rowIDs: [])
        again.remove("memory")
        if again.isEmpty { flushPartQueue() } else { wantPartScan(again) }
    }

    /// Rows the Startup screen's batch removed from the list the Overview took.
    /// Rows of another list are not touched.
    func startupRowsRemoved(snapshot: String, rows: Set<String>) {
        guard !rows.isEmpty, let list = startupList, list.snapshot == snapshot else { return }
        takeOut(itemIDs: [], rowIDs: rows)
    }

    private func takeOut(itemIDs: Set<String>, rowIDs: Set<String>) {
        var any = false
        let gone = items.filter { itemIDs.contains($0.id) }
        if !gone.isEmpty {
            removedItems.append(contentsOf: gone)
            items.removeAll { itemIDs.contains($0.id) }
            selection.selected.subtract(itemIDs)
            any = true
        }
        let rows = startupRows.filter { rowIDs.contains($0.id) }
        if !rows.isEmpty {
            removedRows.append(contentsOf: rows.map(\.broken))
            startupRows.removeAll { rowIDs.contains($0.id) }
            any = true
        }
        if any { afterCleaning = true }
    }

    // MARK: Handing the session to a module screen

    /// The Overview's scan as a module screen takes it. Nil before a scan has finished.
    public var moduleSession: OverviewSession? {
        guard let at = scanFinishedAt, !session.isEmpty else { return nil }
        return OverviewSession(id: session, items: items, notes: notes, groups: groups, free: free, scannedAt: at,
                               scanHadNoRootPart: scanHadNoRootPart)
    }

    // MARK: Failure

    /// The engine process ended. During a run that is an interruption; at any
    /// other time a failure.
    public func engineDidExit(_ exit: EngineExit) async {
        if exit.requested { return }
        engineStopped = true
        switch state {
        case .failed: return
        case .done: return
        case .running where executeSent:
            if let ready = pending {
                generation += 1
                await interrupt(message: Self.exitMessage(exit), runID: nil, dry: ready.dry, generation: generation, ready: ready)
                return
            }
            generation += 1
            await fail(message: Self.exitMessage(exit), generation: generation)
        default:
            generation += 1
            await fail(message: Self.exitMessage(exit), generation: generation)
        }
    }

    private func handle(_ error: Error, generation g: Int) async {
        guard g == generation else { return }
        switch error as? EngineError {
        case .engineExited(let e)?:
            engineStopped = true
            await fail(message: Self.exitMessage(e), generation: g)
        case .engine(let code, let m)?:
            await fail(message: OverviewText.errorText(code: code, message: m), generation: g)
        case .protocolMismatch?:
            await fail(message: "This app and its helper do not match.", generation: g)
        case .some:
            await fail(message: "Preen's helper could not be reached.", generation: g)
        case nil:
            await fail(message: EngineText.helperUnreachable, generation: g)
        }
    }

    private func fail(message: String, generation g: Int) async {
        guard g == generation else { return }
        let tail = Array((await client.recentLog()).suffix(20))
        guard g == generation else { return }
        generation += 1
        askOn = []
        pending = nil
        stopPartScan(requeue: false)
        state = .failed(message: message, logTail: tail)
        release()
    }

    // MARK: Scanning a part again

    /// True when the card shows a step that is being scanned again: it shows a small spinner in place of its detail.
    public func cardIsChecking(_ card: OverviewCard) -> Bool {
        !partScanning.isDisjoint(with: OverviewText.cardSteps(card.kind))
    }

    /// True when the card shows a step whose scan again did not end well: it says so, quietly.
    public func cardNotChecked(_ card: OverviewCard) -> Bool {
        !partNotChecked.isDisjoint(with: OverviewText.cardSteps(card.kind))
    }

    /// Scans `steps` again and keeps the rest of the result. Only with the engine's
    /// `overview-only`, on the summary, with a session held. A request while a scan of a part runs joins the one that
    /// follows it. The summary stays usable meanwhile; only the main button is off.
    public func scanPart(_ steps: Set<String>) async {
        guard let first = beginPart(steps) else { return }
        await partLoop(first)
    }

    /// The same as `scanPart`, started at once from a place that cannot wait.
    func wantPartScan(_ steps: Set<String>) {
        guard let first = beginPart(steps) else { return }
        Task { await self.partLoop(first) }
    }

    /// A run on the Overview's session is about to ask for its plan: a scan of a part stops, and its steps are asked
    /// for again once that run has ended.
    /// Returns when the engine has ended the stopped scan: its stream has reached `scan_done`, an error or its end.
    /// There is no limit on the wait. A full scan the person started is not touched.
    func overviewRunStarts() async {
        guard partStreamOpen || !partScanning.isEmpty || partCallID != nil else { return }
        let id = partCallID
        stopPartScan(requeue: true, cancelNow: false)
        if let id { try? await client.cancel(id) }
        // Without an id the request is still being sent: `runPartScan` cancels it when the id arrives.
        await waitForPartStream()
    }

    /// A run that told the Overview it starts has ended, whatever it did: the steps stopped for it are asked for
    /// again, once.
    func overviewRunEnded() { flushPartQueue() }

    private func waitForPartStream() async {
        guard partStreamOpen else { return }
        await withCheckedContinuation { partEndWaiters.append($0) }
    }

    /// Starts the queued requests, if nothing stands in their way.
    private func flushPartQueue() {
        if !partQueued.isEmpty { wantPartScan(partQueued) }
    }

    /// The steps to scan now, in the order of the scan, or nil when nothing starts now: not possible, or joined to the
    /// scan that runs.
    private func beginPart(_ steps: Set<String>) -> (only: [String], gen: Int)? {
        guard supportsPartScan, case .summary = state, !session.isEmpty, !steps.isEmpty else { return nil }
        if !partScanning.isEmpty || partStreamOpen || sessionInUse() {
            partQueued.formUnion(steps)
            return nil
        }
        let want = steps.union(partQueued)
        partQueued = []
        let only = startSteps.map(\.id).filter { want.contains($0) }
        guard !only.isEmpty else { return nil }
        partScanning = Set(only)
        // The generation is taken here, so a stop before the scan's task has begun is seen by it.
        partGeneration += 1
        return (only, partGeneration)
    }

    private func partLoop(_ first: (only: [String], gen: Int)) async {
        var next = first
        while true {
            await runPartScan(next.only, generation: next.gen)
            guard !partQueued.isEmpty, let more = beginPart(partQueued) else { return }
            next = more
        }
    }

    /// Stops a scan of a part. With `requeue` its steps are asked for again later.
    private func stopPartScan(requeue: Bool, cancelNow: Bool = true) {
        if requeue { partQueued.formUnion(partScanning) } else { partQueued = [] }
        guard !partScanning.isEmpty || partCallID != nil else { return }
        partGeneration += 1
        partScanning = []
        if let id = partCallID {
            partCallID = nil
            if cancelNow { Task { try? await self.client.cancel(id) } }
        }
    }

    /// The scan of a part ended without a new result: the old one stays, with its line.
    private func endPart(_ pg: Int) {
        guard pg == partGeneration else { return }
        partScanning = []
        partCallID = nil
    }

    private func runPartScan(_ only: [String], generation pg: Int) async {
        // Stopped before it began: no request was sent, so there is nothing to end.
        guard pg == partGeneration else { return }
        partStreamOpen = true
        defer {
            partStreamOpen = false
            let waiting = partEndWaiters
            partEndWaiters = []
            for w in waiting { w.resume() }
        }
        let helperAtStart = helperReady
        var gotItems: [ItemBody] = []
        var gotSteps: [StepBody] = []
        do {
            let call = try await client.scanOverview(skip: [], only: only, base: session)
            // A stop that came before the id: end the request now, then read the stream to its end.
            if pg == partGeneration { partCallID = call.id } else { try? await client.cancel(call.id) }
            for try await ev in call.events {
                // Events of a stopped scan are read and dropped.
                guard pg == partGeneration else { continue }
                switch ev {
                case .step(let e): gotSteps.append(e.body)
                case .item(let e): gotItems.append(e.item)
                case .scanDone(let d):
                    partCallID = nil
                    if d.state == "cancelled" || !swapIn(d, items: gotItems, steps: gotSteps, only: Set(only), helperAtStart: helperAtStart) {
                        endPart(pg)
                    }
                    return
                case .error:
                    // Every error, the session ones too, leaves the old result as it is.
                    endPart(pg)
                    return
                default: break
                }
            }
            endPart(pg)
        } catch {
            guard pg == partGeneration else { return }
            endPart(pg)
            if case .engineExited(let e)? = error as? EngineError {
                engineStopped = true
                await fail(message: Self.exitMessage(e), generation: generation)
            }
        }
    }

    /// An item the root helper found. Such items always come fresh with the scan, never from an earlier one.
    static func isRootItem(_ it: ItemBody) -> Bool { it.id.hasPrefix("r") || it.isSystem }

    /// Puts the new result in place of the old one, in one step. Returns false when it cannot be used.
    private func swapIn(_ d: ScanDoneEvent, items got: [ItemBody], steps gotSteps: [StepBody], only: Set<String>,
                        helperAtStart: Bool) -> Bool {
        guard case .summary = state, let ov = d.overview, !d.session.isEmpty else { return false }
        // The steps: the stream's records, as in a full scan.
        var rows = startSteps.enumerated().map { OverviewStepRow(id: $1.id, title: $1.name, index: $0 + 1) }
        for b in gotSteps { Self.apply(b, to: &rows) }
        for b in ov.steps { Self.apply(b, to: &rows) }
        for o in ov.summary.steps {
            guard let i = rows.firstIndex(where: { $0.id == o.id }) else { continue }
            if rows[i].figures == nil { rows[i].figures = o.figures }
            if rows[i].errorMessage.isEmpty { rows[i].errorMessage = o.error }
        }
        // A step scanned again that did not end done keeps the old part: its record and the person's items.
        let kept = Set(only.filter { id in rows.first(where: { $0.id == id })?.state != .done })
        for id in kept {
            if let old = steps.first(where: { $0.id == id }), let i = rows.firstIndex(where: { $0.id == id }) { rows[i] = old }
        }
        var newItems = got.filter { !kept.contains($0.module) || Self.isRootItem($0) }
        newItems += items.filter { kept.contains($0.module) && !Self.isRootItem($0) }
        // The running flag of an app is read again from the newest reading in this stream: the items of the steps
        // scanned now. A carried item of that app (a step not scanned now) takes it. With no newer reading the
        // carried flag stays (the engine's plan check refuses a running owner anyway).
        var readings: [String: (blocked: String, by: String)] = [:]
        for it in newItems where only.contains(it.module) && !kept.contains(it.module) && !it.app.isEmpty
            && (it.blocked.isEmpty || it.blocked == "owner-running") {
            if let r = readings[it.app], r.blocked == "owner-running" { continue }
            readings[it.app] = (it.blocked, it.blockedBy)
        }
        if !readings.isEmpty {
            for i in newItems.indices where !only.contains(newItems[i].module) || kept.contains(newItems[i].module) {
                let old = newItems[i]
                guard !old.app.isEmpty, let r = readings[old.app], old.blocked.isEmpty || old.blocked == "owner-running" else { continue }
                newItems[i].blocked = r.blocked
                newItems[i].blockedBy = r.by
            }
        }
        for i in rows.indices where !kept.contains(rows[i].id) {
            let mine = newItems.filter { $0.module == rows[i].id }
            if !mine.isEmpty || rows[i].state == .done {
                rows[i].items = mine.count
                rows[i].bytes = mine.reduce(0) { $0 + $1.countedSize }
            }
        }
        // What a clean took out and the new result still holds (a clean during this scan, or a carried list) stays
        // taken out, so the figures do not count it.
        let newIDs = Set(newItems.map(\.id))
        let stillRemoved = removedItems.filter { newIDs.contains($0.id) }
        let stillRemovedIDs = Set(stillRemoved.map(\.id))
        newItems.removeAll { stillRemovedIDs.contains($0.id) }
        let broken = ov.summary.startup.broken
        let brokenIDs = Set(broken.map(\.row))
        let stillRemovedRows = removedRows.filter { brokenIDs.contains($0.row) }
        let stillRemovedRowIDs = Set(stillRemovedRows.map(\.row))
        // The ticks: kept where the item is still there; a new item as after a full scan, unless the person changed
        // a tick in its group; an item of the helper always as after a full scan.
        let oldIDs = Set(items.map(\.id))
        var picked = Set<String>()
        for it in newItems where ModuleModel.overviewStorageModules.contains(it.module) && ModuleModel.canSelect(it) {
            if Self.isRootItem(it) {
                if Self.tickedByDefault(it) { picked.insert(it.id) }
            } else if oldIDs.contains(it.id) {
                if selection.selected.contains(it.id) { picked.insert(it.id) }
            } else if Self.tickedByDefault(it) && !selection.changedGroups.contains(it.group) {
                picked.insert(it.id)
            }
        }
        let oldRows = Dictionary(startupRows.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let rowsChanged = selection.changedGroups.contains(OverviewSelection.startupKey)
        let newRows = broken.filter { !stillRemovedRowIDs.contains($0.row) }.map { b -> OverviewStartupRow in
            let can = b.rowOutcome == .removable && !b.snapshot.isEmpty
            if let o = oldRows[b.row] { return OverviewStartupRow(broken: b, ticked: can && o.ticked) }
            return OverviewStartupRow(broken: b, ticked: can && b.ticked && !rowsChanged)
        }
        // A part that was not scanned keeps its time: the result is as old as its oldest part.
        let stamp = now()
        let oldTime = scanFinishedAt
        var times = stepScanTimes
        for s in startSteps {
            if only.contains(s.id) && !kept.contains(s.id) { times[s.id] = stamp } else if times[s.id] == nil { times[s.id] = oldTime ?? stamp }
        }
        stepScanTimes = times
        session = d.session
        notes = d.notes
        scanHadNoRootPart = !helperAtStart || d.notes.contains { $0.reason == AppRootText.noRootPartReason }
        groups = d.groups
        items = ModuleModel.markIncomplete(newItems, groups: d.groups, notes: d.notes)
        systemSummary = ov.system
        free = d.free
        scanFinishedAt = startSteps.compactMap { times[$0.id] }.min() ?? stamp
        summary = ov.summary
        startupList = ov.startup
        steps = rows
        startupRows = newRows
        selection.selected = picked
        removedItems = stillRemoved
        removedRows = stillRemovedRows
        afterCleaning = !stillRemoved.isEmpty || !stillRemovedRows.isEmpty
        partNotChecked = partNotChecked.subtracting(only).union(kept)
        partScanning = []
        partCallID = nil
        onSummary?()
        return true
    }
}

// MARK: Figures after a clean

/// The summary's figures with items and rows taken out. Pure: it counts and
/// subtracts; it decides nothing about removal.
enum OverviewAdjust {
    static func apply(_ s: OverviewSummary, removed: [ItemBody], rows: [OverviewBrokenRow]) -> OverviewSummary {
        var s = s
        for it in removed {
            let size = it.countedSize
            if ModuleModel.overviewStorageModules.contains(it.module) {
                guard ModuleModel.canSelect(it) else { continue }
                if it.preselected {
                    s.storage.ready.items = max(0, s.storage.ready.items - 1)
                    s.storage.ready.size = max(0, s.storage.ready.size - size)
                    if let i = s.storage.ready.modules.firstIndex(where: { $0.module == it.module }) {
                        s.storage.ready.modules[i].items = max(0, s.storage.ready.modules[i].items - 1)
                        s.storage.ready.modules[i].size = max(0, s.storage.ready.modules[i].size - size)
                    }
                } else {
                    s.storage.look.items = max(0, s.storage.look.items - 1)
                    s.storage.look.size = max(0, s.storage.look.size - size)
                    if let i = s.storage.look.groups.firstIndex(where: { $0.group == it.group }) {
                        s.storage.look.groups[i].items = max(0, s.storage.look.groups[i].items - 1)
                        s.storage.look.groups[i].size = max(0, s.storage.look.groups[i].size - size)
                    }
                }
            } else if it.module == "applications" {
                if AppList.isLeftover(it) {
                    s.apps.leftovers.items = max(0, s.apps.leftovers.items - 1)
                    s.apps.leftovers.size = max(0, s.apps.leftovers.size - size)
                } else if it.part == "bundle", let i = s.apps.unused.firstIndex(where: { $0.appKey == it.appKey }) {
                    s.apps.unusedCount = max(0, s.apps.unusedCount - 1)
                    s.apps.unusedSize = max(0, s.apps.unusedSize - s.apps.unused[i].size)
                    s.apps.unused.remove(at: i)
                }
            }
        }
        s.storage.ready.modules.removeAll { $0.items == 0 }
        s.storage.look.groups.removeAll { $0.items == 0 }
        for r in rows {
            guard s.startup.broken.contains(where: { $0.row == r.row }) else { continue }
            s.startup.broken.removeAll { $0.row == r.row }
            s.startup.brokenCount = max(0, s.startup.brokenCount - 1)
            if (r.change == "you" || r.change == "administrator") && r.whyNot.isEmpty {
                s.startup.brokenActionable = max(0, s.startup.brokenActionable - 1)
            }
            switch r.rowOutcome {
            case .removable: s.startup.removableCount = max(0, s.startup.removableCount - 1)
            case .needsAdmin: s.startup.needsAdminCount = max(0, s.startup.needsAdminCount - 1)
            case .cannotRemove: s.startup.cannotCount = max(0, s.startup.cannotCount - 1)
            }
        }
        return s
    }
}
