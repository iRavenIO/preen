import Foundation
import Observation

/// How long the engine accepts a plan after a scan ended.
let enginePlanLimit: TimeInterval = 15 * 60
/// The engine takes a scan for pictures longer for a plan of similar photos: comparing and choosing take long.
let similarPlanLimit: TimeInterval = 2 * 60 * 60

/// Screen logic for one module. It sends requests and keeps what the engine
/// says; it never touches a file.
@MainActor
@Observable
public final class ModuleModel {
    public enum State: Equatable, Sendable {
        case start
        case scanning(items: Int, bytes: Int64)
        case results
        case review(group: String)
        /// A plan is being made or run. `dryRun` is the value sent with execute.
        case running(done: Int, total: Int, current: String, dryRun: Bool)
        case done(DoneReport)
        /// The scan is too old for the engine to accept a plan.
        case needsNewScan
        /// The plan for the applications module is made and nothing has run:
        /// the person reads what goes to the Trash and what stays behind.
        case confirmPlan(AppPlanPreview)
        /// A real permanent run of a module that lists paths: the plan is made
        /// and nothing has run; the person reads what is deleted for good.
        case confirmPermanent(PermanentPreview)
        /// A real clean of traces: the plan is made and nothing has run; the person reads what it says.
        case confirmPrivacy(PrivacyPreview)
        /// A real clean whose plan holds system items: the plan is made and nothing has
        /// run. The one confirmation covers the person's part and the system part.
        case confirmRoot(RootPreview)
        case failed(message: String, logTail: [String])
        /// A run ended without the engine's answer. Nothing is resumed.
        /// `outcomes` are the items the engine reported before that, so the
        /// person sees what was already removed or moved to the Trash.
        case interrupted(message: String, logTail: [String], outcomes: [ItemOutcome], dryRun: Bool)
    }

    /// Puts back what the helper moved, from the Done screen. Nil where there is none: no Restore is offered.
    @ObservationIgnored public var restores: RootRestoreModel?

    public let id: String
    public let title: String
    public let summary: String
    public let helloGroups: [HelloModuleGroup]
    /// True for the applications module, which lists apps and not paths.
    public var isApplications: Bool { id == "applications" }
    public var isPrivacy: Bool { id == privacyModuleID }
    /// Plug-ins: never ticked by Preen, to the Trash only, and confirmed with what the plan says about them.
    public var isExtensions: Bool { id == extensionsModuleID }
    /// The extensions of apps and browsers beside the plug-ins. Nil without the capability.
    public var extensionsList: ExtensionsModel?
    /// The helper's state, for the way to switch it on.
    @ObservationIgnored public var helperModel: @MainActor () -> HelperModel? = { nil }
    @ObservationIgnored var wantsPermissions = false
    /// Opens the permissions of apps in Applications. Nil where there is no such list.
    @ObservationIgnored public var onShowPermissions: (@MainActor () -> Void)?
    /// The remembered Wi-Fi networks, for the Privacy module of an engine that lists them. Nothing in it is an
    /// item of the module: a clean never holds a network.
    public var wifi: WifiModel?
    /// The notes of a browser that macOS did not let Preen read.
    public var accessNotes: [NoteBody] { notes.filter { $0.reason == "no-access" } }
    /// The rules whose notes belong to a group: its own.
    public func accessRules(group: String) -> Set<String> { Set(scanGroups.first { $0.id == group }?.rules ?? []) }

    public internal(set) var state: State = .start { didSet { stateChanged() } }
    /// True only in developer mode, where it starts on. With developer mode
    /// off it is false and cannot be changed: a clean is real. It changes only
    /// on the start, results and review screens; anywhere else a new value is
    /// ignored.
    public var dryRun: Bool {
        get { preferences.developerMode && dryRunSetting }
        set { setDryRun(newValue) }
    }
    /// True when the Dry run switch is shown: in developer mode only.
    public var showsDryRunSwitch: Bool { preferences.developerMode }
    /// The window's settings. Developer mode lives here.
    public let preferences: Preferences
    /// The one question before a clean: the count and size, and the items that
    /// ask first with a switch each. Nil when none is asked. Nothing is sent to
    /// the engine while it is open.
    public private(set) var cleanPrompt: CleanPrompt?
    /// True while the plan of the apps list is being made: the list stays on screen, hidden, so it keeps its place.
    public private(set) var isPlanningApps = false
    /// When the question came on screen. Clean works a moment later.
    public private(set) var cleanPromptShownAt: Date?
    /// Set when the engine stopped while the Done screen was shown.
    public private(set) var notice: String?
    /// True once Preen's helper has stopped: the screens then offer Restart, not Try Again.
    public internal(set) var engineStopped = false
    /// Set by the window's model: restarts Preen's helper and every screen with it.
    @ObservationIgnored public var onRestart: (@MainActor () async -> Void)?
    /// True when a restart is on offer: the model knows how to ask for one.
    public var canRestart: Bool { onRestart != nil }
    /// Restarts Preen's helper. Every model is made again at its start state.
    public func restart() async { await onRestart?() }


    public internal(set) var items: [ItemBody] = [] { didSet { derived.itemsChanged() } }
    /// The ticked item ids. In the mode of a module opened from the Overview, a
    /// storage module reads and writes the Overview's one selection.
    public internal(set) var selected: Set<String> {
        get { adoption?.selection?.selected ?? ownSelected }
        set {
            if let shared = adoption?.selection { shared.selected = newValue } else { ownSelected = newValue }
        }
    }
    var ownSelected: Set<String> = []
    /// Set while the module shows the Overview's scan (see `adopt`). Nil otherwise.
    public internal(set) var adoption: OverviewAdoption?
    public internal(set) var notes: [NoteBody] = []
    public internal(set) var free = FreeBody()
    public internal(set) var scanFinishedAt: Date?
    /// True when a scan has shown no event for a while, for example because
    /// macOS is asking the person about a folder. Driven by `refreshStall()`.
    public private(set) var scanLooksStalled = false
    /// The items of the open question that ask first. Each has its own switch,
    /// which starts off (see `askOn`). Empty when no question is open.
    public private(set) var pendingConfirmations: [Confirmation] = []
    /// The ids of the switches that are on in the open question.
    public private(set) var askOn: Set<String> = []
    /// The items the person left off in the last question: not cleaned, and said so.
    public private(set) var leftOff: [Confirmation] = []
    /// Touched by `refreshArming()` so a view reading `canConfirmClean` redraws.
    public private(set) var armingTick = 0
    /// The operations log the engine reported, for the Show Log button.
    public internal(set) var logPath: String?
    /// Item ids whose switch was on. Only these go into the plan's confirmed map.
    public internal(set) var confirmed: [String: Bool] = [:]
    /// The stage an applications scan has reached, as the engine named it.
    /// Empty until a stage is reported and for a module with none.
    public private(set) var scanStage = ""
    /// The filter and sort of the app list, and the apps whose parts are shown.
    public var appFilter = AppFilter.all
    public var appSort = AppSort.size
    /// The search text of the app list. It only narrows the list on screen:
    /// what is ticked stays ticked. Kept here so it survives a dialog over the list.
    public var appQuery = ""
    /// The search text the next scan keeps instead of clearing it: set when another screen sends the person here
    /// to find one app, and used up by that scan.
    var appQueryAfterReset: String?
    /// The search text and the sort of a group's review, kept here for the same reason.
    public var reviewQuery = ""
    public var reviewSort = ReviewSort.size
    public var expandedApps: Set<String> = []
    /// What the apps of an interrupted run did, from the results so far.
    public private(set) var interruptedApps: [AppOutcome] = []
    /// What became of the apps an interrupted real run quit.
    public private(set) var interruptedOwnerLines: [String] = []
    /// Set when a plan could no longer be used and the review came back with
    /// the ticks kept. Nil when there is nothing to say.
    public private(set) var planNotice: String?
    /// When the confirmation of the applications module came on screen.
    public private(set) var planShownAt: Date?
    /// The apps whose bundle the person answered No to in the questions of
    /// the last clean.
    @ObservationIgnored private var declinedApps: Set<String> = []
    /// The folders searched for project build folders. Empty for a module
    /// that has no such group, and until `loadSearchFolders()` has answered.
    public private(set) var searchFolders: [String] = []
    /// What the engine said about the last change to the folders, or why one
    /// could not be made. Nil when there is nothing to say.
    public private(set) var searchFolderMessage: String?
    /// True when the engine offers `quit-to-uninstall`: a running app can be
    /// ticked for an uninstall, and an uninstall carries its permissions and
    /// settings. Without it nothing here is sent.
    public internal(set) var supportsQuitToUninstall = false
    /// True when the engine offers the uninstall that the administrator helper finishes (`uninstall-root`): an app that
    /// goes to the helper is chosen like any other, and one plan and one confirmation cover both sides.
    public internal(set) var supportsRootUninstall = false
    /// True while Preen's helper is ready. Set by the window's model; it changes the line of an app that needs the helper.
    public internal(set) var helperReady = false
    /// True when the last scan had no root part: the helper was not ready when it began, or the engine said so in a note.
    /// Said once the scan is over; it ends with the next scan.
    public internal(set) var scanHadNoRootPart = false
    @ObservationIgnored private var helperReadyAtScan = false
    /// True when the helper became ready after a scan that had no root part: the window says so, quietly, and offers
    /// Scan Again. Only the applications module has a root part.
    public var rootPartMissing: Bool {
        (isApplications && supportsRootUninstall || isExtensions) && helperReady && scanHadNoRootPart && showsResults
    }
    /// Called by the window's model when the helper's readiness changes. The module never scans by itself: the quiet
    /// root-part line offers Scan Again.
    func helperReadinessChanged(ready: Bool) async {
        helperReady = ready
        wifi?.helperReady = ready
    }
    /// Set by the window's model: true while the Overview's full scan runs. The module's own Scan waits for it.
    @ObservationIgnored var fullScanRunning: @MainActor () -> Bool = { false }
    /// True while the Overview's full scan runs: the Start page's Scan button is off and says why.
    public var fullScanRuns: Bool { fullScanRunning() }
    /// Records a tick of the person's own, here and in the Overview's selection when this module shares it.
    func notePersonChangedTick(groups: [String] = []) {
        adoption?.selection?.changedByPerson = true
        adoption?.selection?.changedGroups.formUnion(groups)
    }
    /// Set by the window's model: called with this module's id when a real run of its own scan (not the Overview's)
    /// removed at least one thing, so the Overview can scan this part again.
    @ObservationIgnored var onCleaned: (@MainActor (String) -> Void)?
    /// Set by the window's model: called when a run on the Overview's scan is about to ask for its plan, so a scan of a
    /// part again that would replace that scan stops first.
    @ObservationIgnored var onOverviewRunStarts: (@MainActor () async -> Void)?
    /// Set by the window's model: called when a run that told the Overview it starts has ended, whatever it did.
    @ObservationIgnored var onOverviewRunEnded: (@MainActor () -> Void)?
    /// True from the notice that a run starts until the notice that it ended.
    @ObservationIgnored private var overviewRunAnnounced = false
    /// Tells the Overview that the run ended once the state leaves the run's pages. The notice goes out after the
    /// code that ends the run has finished, so a real clean asks for its part scan first and the notice finds it done.
    private func stateChanged() {
        if case .running = state {} else { isPlanningApps = false }
        guard overviewRunAnnounced else { return }
        switch state {
        case .running, .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: return
        default: break
        }
        overviewRunAnnounced = false
        Task { @MainActor [weak self] in self?.onOverviewRunEnded?() }
    }
    /// Set by the window's model: called with this module's id when the person left the Done page of a run on the
    /// Overview's scan, so the module takes the Overview's present scan again.
    @ObservationIgnored var onLeftOverviewDone: (@MainActor (String) -> Void)?
    /// Hands the results of a run on: to the Overview when the module shows its scan, else, for a real run that
    /// removed something, the module's id to `onCleaned`.
    func runEnded(_ outcomes: [ItemOutcome], dry: Bool) {
        if let a = adoption {
            a.onRunResults?(outcomes, dry)
            return
        }
        let gone = outcomes.contains { $0.state == "deleted" || $0.state == "trashed" || $0.state == "gone" }
        if !dry && gone { onCleaned?(id) }
    }
    /// True while the screen shows the results of a scan: the tiles or the review.
    private var showsResults: Bool {
        switch state {
        case .results, .review: true
        default: false
        }
    }
    /// The permissions of the apps, for the applications module when the
    /// engine offers `permissions`.
    public var permissions: PermissionsModel?
    /// The apps whose "Permissions and Settings" tick the person turned off.
    public private(set) var settingsOff: Set<String> = []
    /// What the run shows while it quits apps: progress, the question about an
    /// app that stayed open, and the Force Quit confirmation.
    public private(set) var uninstallRun = UninstallRun()
    @ObservationIgnored private var forceShownAt: Date?
    @ObservationIgnored private var runQuits: [UninstallQuitEvent] = []
    /// The owner quit and reopen events of this run's plan, in order.
    @ObservationIgnored private var runOwnerQuits: [OwnerStepEvent] = []
    @ObservationIgnored private var runOwnerReopens: [OwnerStepEvent] = []
    @ObservationIgnored private var runSettings: [SettingsDoneEvent] = []
    /// How each app of the run ended, as the engine said it after the results.
    @ObservationIgnored private var runAppDone: [AppDoneEvent] = []
    /// Touched when the Force Quit confirmation is armed, so the view redraws.
    public private(set) var forceArmingTick = 0

    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored let now: @Sendable () -> Date
    @ObservationIgnored var session = ""
    @ObservationIgnored private var lastEventAt: Date?
    @ObservationIgnored var scanGroups: [GroupBody] = []
    @ObservationIgnored var generation = 0
    @ObservationIgnored private var currentCallID: String?
    private var cancelRequested = false
    /// True once execute was sent for the current run.
    private var executeSent = false
    /// The results of the current run so far.
    @ObservationIgnored private var runOutcomes: [ItemOutcome] = []
    /// The plan of the applications module that waits for the person's word,
    /// or runs.
    @ObservationIgnored private var pending: PendingPlan?
    private var dryRunSetting = true
    /// Whether the engine offers the choice to delete permanently (the hello
    /// capability). Without it the choice is never shown and every run is a Trash run.
    public internal(set) var supportsPermanentDelete = false
    /// The person's choice for the next run. It starts at the Trash and goes
    /// back to it at a new scan, after every real run and when the module changes.
    /// It lives here only; nothing writes it anywhere.
    public private(set) var removal: Removal = .trash
    /// The removal of the clean that was started, fixed when the main button was pressed.
    @ObservationIgnored private var runRemoval: Removal = .trash
    /// Whether the clean that was started is a dry run. Set when the person
    /// presses the main button, so a change of setting later cannot turn a
    /// dry run into a real one.
    @ObservationIgnored private var runDry = true

    private struct PendingPlan {
        var plan: PlanReadyEvent
        var requested: [String]
        var rejections: [Rejection]
        var byID: [String: ItemBody]
        var dry: Bool
        var freeBefore: FreeBody
        /// Where the Back button of the confirmation leads.
        var returnTo: State
        /// True when the plan waited for the person's word in the confirmation.
        var viaSheet = false
        /// What the plan was asked for, and the engine's own count of the items
        /// it deletes for good.
        var removal: Removal = .trash
        var confirmedPermanent = 0
        /// True when the plan waits for the person's word in the permanent confirmation.
        var viaPermanentSheet = false
        /// True when the plan waits for the person's word in the confirmation with the system part.
        var viaRootSheet = false
        /// True when the plan waits for the person's word on the privacy or plug-in sheet.
        var viaPrivacySheet = false
        /// The keys of apps whose bundle the person answered No to.
        var declined: Set<String> = []
        /// The two lists the plan was made with. The run states them again.
        var quitApps: [String] = []
        var settingsApps: [String] = []
        /// The open apps the plan was made to quit. The run states them again.
        var quitOwners: [String] = []
        /// The names of those apps, as the rows showed them.
        var ownerNames: [String: String] = [:]
    }

    /// The monotonic time and the wait behind the publishing of a scan. Tests pass their own.
    @ObservationIgnored private let scanNow: @Sendable () -> ContinuousClock.Instant
    @ObservationIgnored private let scanTicker: any MemoryTicker

    public init(id: String, title: String, summary: String = "", groups: [HelloModuleGroup] = [],
                client: any EngineService, now: @escaping @Sendable () -> Date = { Date() },
                preferences: Preferences = Preferences(), supportsPermanentDelete: Bool = false,
                scanNow: @escaping @Sendable () -> ContinuousClock.Instant = { ContinuousClock.now },
                scanTicker: any MemoryTicker = SystemTicker()) {
        self.scanNow = scanNow; self.scanTicker = scanTicker
        self.id = id; self.title = title; self.summary = summary; self.helloGroups = groups
        self.client = client; self.now = now; self.preferences = preferences
        self.supportsPermanentDelete = supportsPermanentDelete
        // A change of developer mode closes what was asked under the old setting. Nothing is sent.
        preferences.addObserver { [weak self] in self?.developerModeChanged() }
    }

    // MARK: Dry run

    /// Developer mode changed: the question of a real clean, and a plan sheet
    /// that waits for its word, were asked under the old setting and are closed.
    private func developerModeChanged() { closeQuestions() }

    /// Closes the question of a real clean and any plan sheet that waits for
    /// its word. Nothing is sent.
    private func closeQuestions() {
        cancelCleanPrompt()
        switch state {
        case .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: backFromPlan()
        default: break
        }
    }

    // MARK: Removal

    /// True when the next clean deletes for good what the engine allows.
    public var choosesPermanent: Bool { !isExtensions && supportsPermanentDelete && removal == .deletePermanently }

    /// The choice can change on the results and review screens, with no question open.
    public var canChangeRemoval: Bool {
        guard supportsPermanentDelete else { return false }
        switch state {
        case .results, .review: return pendingConfirmations.isEmpty && cleanPrompt == nil
        default: return false
        }
    }

    /// Sets the choice. Returns false when it cannot change now. A change closes an open question.
    @discardableResult
    public func setRemoval(_ r: Removal) -> Bool {
        guard canChangeRemoval else { return false }
        if r != removal { removal = r; closeQuestions() }
        return true
    }

    /// A calm word for a row while Delete permanently is chosen: the engine says the
    /// item may go for good, or a ticked item still goes to the Trash. Nil when the
    /// choice is off, and for an item that is deleted as always or removed by its tool.
    public func permanentNote(for item: ItemBody) -> String? {
        guard choosesPermanent else { return nil }
        if item.canDeletePermanently { return RemovalText.rowForGood }
        if selected.contains(item.id), item.remove == "trash" { return "Goes to the Trash" }
        return nil
    }

    /// Back to the Trash. Used at a new scan, after a real run and when the module changes.
    public func resetRemoval() {
        guard removal != .trash else { return }
        removal = .trash
        closeQuestions()
    }

    public var canChangeDryRun: Bool {
        guard preferences.developerMode else { return false }
        switch state {
        case .start: return true
        case .results, .review: return pendingConfirmations.isEmpty && cleanPrompt == nil
        default: return false
        }
    }

    /// Sets the dry-run switch. Returns false when it cannot change now.
    @discardableResult
    public func setDryRun(_ on: Bool) -> Bool {
        guard canChangeDryRun else { return false }
        dryRunSetting = on
        return true
    }

    // MARK: Selection

    public func canSelect(_ item: ItemBody) -> Bool { Self.canSelect(item) }

    /// A row Preen ticks itself, after a scan and in the Overview's defaults: preselected and able to be ticked.
    /// A row whose open owner Preen would quit is never ticked by Preen. The person may tick it.
    nonisolated static func autoSelectable(_ item: ItemBody) -> Bool {
        item.preselected && canSelect(item) && !OwnerQuitText.isQuittable(item)
    }

    /// The rule of the tick, which the Overview uses too.
    nonisolated public static func canSelect(_ item: ItemBody) -> Bool {
        // A partial command item is allowed: partial there means its size may
        // be incomplete, and the tool removes the whole thing.
        (!item.partial || item.isCommandItem) && (item.blocked.isEmpty || OwnerQuitText.isQuittable(item)) && !item.toolRefuses && !item.commandUnknown && !item.incomplete
            && !item.needsHelper
    }

    /// Marks the system items of the groups whose scan stopped part way. They are listed but cannot be ticked.
    nonisolated static func markIncomplete(_ items: [ItemBody], groups: [GroupBody], notes: [NoteBody]) -> [ItemBody] {
        // A scan that ran out of time confirmed its list: what it measured to the end can be cleaned, and an item it
        // cut says so itself.
        if notes.contains(where: { $0.reason == "out-of-time" }) { return items }
        let bad = Set(groups.filter { $0.state == "incomplete" }.map(\.id))
        guard !bad.isEmpty else { return items }
        return items.map { i in
            guard i.isSystem, bad.contains(i.group) else { return i }
            var m = i; m.incomplete = true; return m
        }
    }

    /// Why an item cannot be ticked, in our own words. Nil when it can.
    public func unselectableReason(_ item: ItemBody) -> String? {
        if item.isPrivacy, !item.blocked.isEmpty, item.blocked != "owner-running", item.blocked != "owner-unknown" {
            return PrivacyText.blockedLine(item)
        }
        if item.incomplete { return SystemText.incompleteItem }
        // Why a plug-in is never removed, in the engine's words.
        if isExtensions, !item.needsHelper, !item.blocked.isEmpty, !item.blockedBy.isEmpty {
            return DisplayText.safe(item.blockedBy)
        }
        if item.needsHelper {
            return isExtensions ? ExtensionsText.needsHelperRow(ready: helperReady) : AppRootText.needsHelperLine(ready: helperReady)
        }
        switch item.blocked {
        case "unreadable" where !item.blockedBy.isEmpty:
            return DisplayText.safe(item.blockedBy)
        case ItemBody.oldLibrary:
            // The engine's own words, then what removing it would gain.
            return DisplayText.safe("\(item.blockedBy) \(item.note)".trimmingCharacters(in: .whitespaces))
        case "owner-running":
            return OwnerQuitText.rowLine(item)
        case "owner-unknown":
            return "Preen cannot tell whether its app is open"
        case "":
            if item.commandUnknown { return "The command to remove this is unknown" }
            if item.partial && !item.isCommandItem { return "Part of this could not be read" }
            return item.toolRefuses ? "The tool says it cannot remove this" : nil
        default:
            return "Cannot be cleaned right now"
        }
    }

    public func isSelected(_ item: ItemBody) -> Bool { selected.contains(item.id) }

    public func toggle(_ item: ItemBody) {
        guard selectionOpen, canSelect(item) else { return }
        notePersonChangedTick(groups: [item.group])
        if selected.contains(item.id) { selected.remove(item.id); confirmed[item.id] = nil } else { selected.insert(item.id) }
    }

    /// Ticks every selectable item of the group, or unticks them when all are ticked.
    public func toggleGroup(_ groupID: String) {
        guard selectionOpen else { return }
        notePersonChangedTick(groups: [groupID])
        let selectable = groupSelectable(groupID)
        if tick(forGroup: groupID) == .on {
            for i in selectable { selected.remove(i.id); confirmed[i.id] = nil }
        } else {
            for i in selectable { selected.insert(i.id) }
        }
    }

    public func tick(forGroup groupID: String) -> TickState {
        let selectable = groupSelectable(groupID)
        guard !selectable.isEmpty else { return .off }
        let n = selectable.filter { selected.contains($0.id) }.count
        return n == 0 ? .off : (n == selectable.count ? .on : .mixed)
    }

    /// The items a tick on the group takes. The applications module has no tick
    /// for its installed apps, which are chosen one app at a time, and its
    /// leftovers tick only the ones marked `review`.
    private func groupSelectable(_ groupID: String) -> [ItemBody] {
        if derived.hasAppItems(items) {
            if groupID == "installed-apps" { return [] }
            if groupID == "leftovers" { return items.filter { AppList.isLeftover($0) && $0.risk == "review" && canSelect($0) } }
        }
        // The person's tick takes every row the person could tick by hand, quittable and "asks first" rows included.
        return items(inGroup: groupID).filter { canSelect($0) }
    }

    public func items(inGroup groupID: String) -> [ItemBody] { derived.byGroup(items)[groupID] ?? [] }

    /// The items of a group, filtered by the search and sorted: made once for
    /// these inputs and these items, then kept until one of them changes.
    public func arrangedItems(inGroup groupID: String, query: String, sort: ReviewSort) -> [ItemBody] {
        let key = DerivedLists.ArrangeKey(group: groupID, query: query.trimmingCharacters(in: .whitespacesAndNewlines), sort: sort)
        if let hit = derived.arranged[key] { return hit }
        derived.arrangeRuns += 1
        let out = ReviewList.arrange(items(inGroup: groupID), query: key.query, sort: sort)
        if derived.arranged.count > 24 { derived.arranged.removeAll() }
        derived.arranged[key] = out
        return out
    }

    /// The group's items under the review's own search text and sort.
    public func arrangedItems(inGroup groupID: String) -> [ItemBody] {
        arrangedItems(inGroup: groupID, query: reviewQuery, sort: reviewSort)
    }

    /// How many times a list was really sorted, for tests. A redraw that
    /// changes no input does not add to it.
    public var arrangeRuns: Int { derived.arrangeRuns }

    /// How many times the scan changed what the screen shows, for tests.
    public var scanPublishes: Int { derived.scanPublishes }

    @ObservationIgnored private let derived = DerivedLists()
    var derivedLists: DerivedLists { derived }

    public var selectedItems: [ItemBody] { items.filter { selected.contains($0.id) } }
    public var selectedCount: Int { selectedItems.count }
    public var selectedSize: Int64 { selectedItems.reduce(0) { $0 + $1.sizeOnDisk } }

    var selectionOpen: Bool {
        switch state {
        case .results, .review: pendingConfirmations.isEmpty && cleanPrompt == nil && (adoption?.selection?.isOpen ?? true)
        default: false
        }
    }

    // MARK: Results data

    /// A request to show one group of the results at the top of the list: the id of the group, as the scan names
    /// it. The results screen uses it once and sets it back to nil. It changes no selection.
    public var focusGroup: String?

    /// What the results screen does with the request: scroll to the group, clear it as unknown, or wait.
    public enum FocusAnswer: Equatable, Sendable { case none, wait, scroll(String), clear }

    /// `tiled` holds the ids of the tiles on show. No groups yet means the list is not loaded: wait.
    public func focusAnswer(tiled: [String]) -> FocusAnswer {
        guard let g = focusGroup else { return .none }
        if groupRows.isEmpty { return .wait }
        return tiled.contains(g) ? .scroll(g) : .clear
    }

    public var groupRows: [GroupRow] {
        scanGroups.map { g in
            let inGroup = items(inGroup: g.id)
            let sel = inGroup.filter { selected.contains($0.id) }
            let state: GroupState = switch g.state {
            case "no-access": .noAccess
            case "needs-helper": .needsHelper
            case "empty": .empty
            default: g.items == 0 ? .empty : .ok
            }
            var row = GroupRow(id: g.id, title: groupTitle(g), size: g.size, itemCount: g.items,
                               selectedCount: sel.count, selectedSize: sel.reduce(0) { $0 + $1.sizeOnDisk },
                               state: state, tick: tick(forGroup: g.id), notes: tileNotes(for: g) + (g.state == "incomplete" ? [SystemText.incomplete] : []))
            row.tickable = !(g.id == "installed-apps" && derived.hasAppItems(items))
            if !isApplications { row.statusLine = RiskText.tileLine(items: inGroup, selected: selected) ?? "" }
            return row
        }
    }

    /// The scan notes of a group worth a line on its tile, in plain words and
    /// without repeats. A note belongs to a group by its rule: one of the
    /// group's rules, or the group's own id (the no-folders note).
    private func tileNotes(for g: GroupBody) -> [String] {
        var out: [String] = []
        for n in notes where n.rule == g.id || g.rules.contains(n.rule) {
            if let text = NoteText.tile(n), !out.contains(text) { out.append(text) }
        }
        return out
    }

    /// The notes the screen lists: the one about a missing root part is said by the quiet line, so it is not listed too.
    public var listedNotes: [NoteBody] { notes.filter { $0.reason != AppRootText.noRootPartReason } }

    /// The notes that say something could not be read.
    public var unreadNotes: [NoteBody] { notes.filter(NoteText.isUnread) }

    /// The notes that are information: no failure, and no tile line.
    public var infoNotes: [NoteBody] { notes.filter { !NoteText.isUnread($0) && !NoteText.isTileNote($0) && $0.reason != AppRootText.noRootPartReason } }

    private func groupTitle(_ g: GroupBody) -> String {
        if let t = g.title, !t.isEmpty { return t }
        if let h = helloGroups.first(where: { $0.id == g.id }), !h.title.isEmpty { return h.title }
        return g.id
    }

    // MARK: Navigation

    public func openReview(group: String) {
        switch state {
        case .results, .review:
            guard pendingConfirmations.isEmpty, cleanPrompt == nil else { return }
            if isApplications { appFilter = group == "leftovers" ? .leftovers : .all }
            state = .review(group: group)
        default: break
        }
    }

    public func closeReview() {
        if case .review = state, pendingConfirmations.isEmpty, cleanPrompt == nil { state = .results }
    }

    /// Leaves the result with Done. After a real run of apps the list of apps is read again, so it shows what is left.
    public func leaveResult() {
        var again = false
        var fromOverviewDone = false
        if case .done(let r) = state {
            if r.rescan, !r.dryRun { again = true }
            fromOverviewDone = adoption != nil
        }
        startOver()
        if again, state == .start { Task { await scan() } }
        else if fromOverviewDone, state == .start { onLeftOverviewDone?(id) }
    }

    /// Back to the start screen, dropping everything from the last scan.
    public func startOver() {
        switch state {
        case .scanning, .running: return
        default: break
        }
        guard cleanPrompt == nil else { return }
        generation += 1
        adoption = nil
        reset()
        wantsPermissions = false
        state = .start
    }

    func reset() {
        items = []; ownSelected = []; notes = []; free = FreeBody(); scanFinishedAt = nil
        pendingConfirmations = []; askOn = []; leftOff = []; confirmed = [:]; session = ""; scanGroups = []
        cleanPrompt = nil; cleanPromptShownAt = nil; removal = .trash
        currentCallID = nil; cancelRequested = false; executeSent = false; notice = nil
        runOutcomes = []
        pending = nil; scanStage = ""; interruptedApps = []; interruptedOwnerLines = []; planNotice = nil; planShownAt = nil; declinedApps = []
        settingsOff = []; uninstallRun = UninstallRun(); forceShownAt = nil; runQuits = []; runSettings = []; runAppDone = []
        runOwnerQuits = []; runOwnerReopens = []
        appFilter = .all; appSort = .size; expandedApps = []; reviewQuery = ""; reviewSort = .size
        appQuery = appQueryAfterReset ?? ""; appQueryAfterReset = nil
        derived.scanPublishes = 0
        lastEventAt = nil; scanLooksStalled = false
    }

    // MARK: Scan

    /// Seconds without a scan event before the screen mentions a system prompt.
    public static let stallAfter: TimeInterval = 20

    /// Recomputes `scanLooksStalled` from the clock. The view calls it every second.
    public func refreshStall() {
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

    /// How often a scan changes what the screen shows, at most: the items that
    /// arrive between two of these are held and shown together.
    static let scanPublishEvery: Duration = .milliseconds(100)

    /// What a scan has found and not yet shown.
    private final class ScanBatch {
        var held: [ItemBody] = []
        var shownItems = 0
        var shownBytes: Int64 = 0
        var found = 0
        var bytes: Int64 = 0
        var dirty = false
        var lastPublish: ContinuousClock.Instant?
        var timer: Task<Void, Never>?
    }

    /// Shows what the batch holds: the items go into the list, the figures
    /// into the state. Nothing is dropped.
    private func publish(_ batch: ScanBatch, generation g: Int) {
        batch.timer?.cancel(); batch.timer = nil
        guard g == generation, batch.dirty || !batch.held.isEmpty else { return }
        if !batch.held.isEmpty { items.append(contentsOf: batch.held); batch.held.removeAll(keepingCapacity: true) }
        if case .scanning = state { state = .scanning(items: batch.shownItems, bytes: batch.shownBytes) }
        batch.dirty = false
        batch.lastPublish = scanNow()
        derived.scanPublishes += 1
    }

    /// Shows the batch now when it is time, and otherwise a moment later.
    private func scheduled(_ batch: ScanBatch, generation g: Int) {
        batch.dirty = true
        if let last = batch.lastPublish, scanNow() - last < Self.scanPublishEvery {
            guard batch.timer == nil else { return }
            let ticker = scanTicker
            batch.timer = Task { [weak self] in
                try? await ticker.sleep(Self.scanPublishEvery)
                guard !Task.isCancelled else { return }
                self?.publish(batch, generation: g)
            }
        } else {
            publish(batch, generation: g)
        }
    }

    public func scan() async {
        switch state {
        case .scanning, .running: return
        default: break
        }
        generation += 1
        let g = generation
        adoption = nil
        reset()
        helperReadyAtScan = helperReady
        scanHadNoRootPart = false
        state = .scanning(items: 0, bytes: 0)
        noteScanEvent()
        let batch = ScanBatch()
        defer { batch.timer?.cancel() }
        do {
            let call = try await client.scan(modules: [id])
            guard g == generation else { return }
            currentCallID = call.id
            if cancelRequested { try? await client.cancel(call.id) }
            var finished = false
            for try await ev in call.events {
                guard g == generation else { return }
                noteScanEvent()
                switch ev {
                case .progress(let p):
                    if p.stage != .none && p.stage != .unknown { scanStage = p.stage.rawValue }
                    batch.shownItems = p.items; batch.shownBytes = p.bytes
                    scheduled(batch, generation: g)
                case .item(let e):
                    batch.held.append(e.item)
                    batch.found += 1; batch.bytes += e.item.countedSize
                    batch.shownItems = batch.found; batch.shownBytes = batch.bytes
                    scheduled(batch, generation: g)
                case .scanDone(let d):
                    finished = true
                    publish(batch, generation: g)
                    finishScan(d)
                case .error(let e):
                    publish(batch, generation: g)
                    await fail(message: Self.text(e), generation: g)
                    return
                default: break
                }
            }
            guard g == generation else { return }
            publish(batch, generation: g)
            if !finished {
                await fail(message: "Preen's helper ended the scan without an answer.", generation: g)
            }
        } catch {
            publish(batch, generation: g)
            await handle(error, generation: g)
        }
    }

    private func finishScan(_ d: ScanDoneEvent) {
        if d.state == "cancelled" || cancelRequested {
            // A plan cannot be made from a cancelled scan.
            generation += 1
            reset()
            wantsPermissions = false
            state = .start
            return
        }
        session = d.session
        notes = d.notes
        scanHadNoRootPart = !helperReadyAtScan || d.notes.contains { $0.reason == AppRootText.noRootPartReason }
        free = d.free
        scanGroups = d.groups
        items = Self.markIncomplete(items, groups: d.groups, notes: d.notes)
        scanFinishedAt = now()
        // An item whose open owner Preen would quit is never ticked by Preen itself.
        selected = isExtensions ? [] : Set(items.filter { Self.autoSelectable($0) }.map(\.id))
        state = .results
        // The list of apps is what the person came for: open it at once. Back
        // leads to the tiles. Cleanup keeps its tiles.
        if isApplications {
            openReview(group: "installed-apps")
            if wantsPermissions { appFilter = .permissions }
        }
        wantsPermissions = false
    }

    /// Stops a scan at once, or a run after its current item. While the plan
    /// is being made nothing is sent: the run is simply not started.
    public func cancel() async {
        switch state {
        case .scanning, .running: break
        default: return
        }
        // A second press changes nothing: one cancel is enough.
        guard !cancelRequested else { return }
        cancelRequested = true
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

    // MARK: Clean

    /// How long a new question waits before Yes works, so a double click
    /// cannot answer the next question too.
    public static let armAfter: TimeInterval = 0.5

    /// True while a scan or a run is going, or a question is waiting.
    public var isBusy: Bool {
        if !pendingConfirmations.isEmpty || cleanPrompt != nil { return true }
        switch state {
        case .scanning, .running, .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: return true
        default: return false
        }
    }

    /// The view calls this when the arming time is over.
    public func refreshArming() { armingTick += 1 }

    public var isScanExpired: Bool {
        guard let t = scanFinishedAt else { return true }
        return now().timeIntervalSince(t) > enginePlanLimit
    }

    /// Starts the clean. A real clean of a module that lists paths first asks
    /// once, with the count, the size and where the items go; nothing is sent
    /// until `confirmClean()`. Items that ask first, and app bundles that only
    /// the Finder can move, are listed in that same question, each with a
    /// switch that starts off. The applications module has its own sheet after
    /// the plan. A dry run asks only when something asks first.
    public func clean() async {
        switch state {
        case .results, .review: break
        default: return
        }
        // In the mode of a storage module opened from the Overview, the main button of the Overview cleans.
        guard hasCleanAction else { return }
        guard pendingConfirmations.isEmpty, cleanPrompt == nil, !selected.isEmpty else { return }
        if isScanExpired { state = .needsNewScan; return }
        runDry = dryRun
        runRemoval = choosesPermanent ? .deletePermanently : .trash
        confirmed = [:]
        leftOff = []
        planReturnState = state
        planNotice = nil
        declinedApps = []
        let asks = selectedItems.filter { $0.risk == "never-auto" || $0.viaFinder }
        let hasApp = isApplications || selectedItems.contains(where: { $0.isAppItem })
        // System items are not cleaned in the same clean as apps or a permanent delete: say so before any plan.
        // With the root uninstall, the system items of a chosen app belong to that app's one plan.
        let loneSystem = selectedItems.filter { $0.isSystem && !($0.isAppItem && supportsRootUninstall && isApplications) }
        if !loneSystem.isEmpty, hasApp || runRemoval == .deletePermanently {
            planNotice = SystemText.noMix
            return
        }
        let plain = !runDry && runRemoval == .trash && !hasApp
        // A clean with system items is confirmed once, from its plan, which holds the dry run.
        // Only items that ask first are asked before the plan.
        let hasSystem = selectedItems.contains(where: \.isSystem)
        // A clean that quits open apps always asks first, and names them.
        let quitsApps = !OwnerQuitText.owners(in: ownerCandidates(selectedItems)).isEmpty
        guard quitsApps || (plain && !hasSystem) || !asks.isEmpty else { await runPlan(); return }
        promptMode = runDry ? .dry : (isPrivacy ? .privacy : isExtensions ? .plugIns : (runRemoval == .deletePermanently ? .permanent : (hasApp ? .apps : .real)))
        pendingConfirmations = asks.map {
            Confirmation(itemID: $0.id, title: $0.title, path: $0.path, size: $0.sizeOnDisk,
                         label: $0.shownLabel, remove: $0.remove, commandLine: $0.commandLine, tool: $0.tool,
                         viaFinder: $0.viaFinder)
        }
        askOn = []
        rebuildPrompt()
        cleanPromptShownAt = now()
    }

    @ObservationIgnored private var promptMode = CleanPrompt.Mode.real

    /// Builds the question again from the selection and the switches: only the
    /// items that do not ask first, and those whose switch is on, are counted.
    private func rebuildPrompt() {
        let counted = selectedItems.filter { i in
            !pendingConfirmations.contains { $0.itemID == i.id } || askOn.contains(i.id)
        }
        cleanPrompt = CleanPrompt(items: counted, mode: promptMode, ask: pendingConfirmations, on: askOn)
        cleanPrompt?.ownerNames = OwnerQuitText.owners(in: ownerCandidates(counted)).map(\.name)
    }

    /// Turns the switch of one item that asks first on or off. Each item has its
    /// own; nothing turns several on at once.
    public func setAsk(_ itemID: String, on: Bool) {
        guard cleanPrompt != nil, pendingConfirmations.contains(where: { $0.itemID == itemID }) else { return }
        if on { askOn.insert(itemID) } else { askOn.remove(itemID) }
        rebuildPrompt()
    }

    public func isAskOn(_ itemID: String) -> Bool { askOn.contains(itemID) }

    /// True once the question has been on screen for `armAfter`, so a double
    /// click on the main button cannot land on its button, and something is
    /// left to clean.
    public var canConfirmClean: Bool {
        _ = armingTick
        guard let p = cleanPrompt, p.count > 0, let t = cleanPromptShownAt else { return false }
        return now().timeIntervalSince(t) >= Self.armAfter
    }

    /// True once the question has been on screen for `armAfter`, whatever the switches say.
    public var promptIsArmed: Bool {
        _ = armingTick
        guard cleanPrompt != nil, let t = cleanPromptShownAt else { return false }
        return now().timeIntervalSince(t) >= Self.armAfter
    }

    /// The person's yes to the question of `clean()`. Only its own button calls
    /// it. The items whose switch is on are sent as confirmed; the others are
    /// taken off the selection and reported as left by choice.
    public func confirmClean() async {
        guard cleanPrompt != nil, promptIsArmed else { return }
        // The question was asked under a setting; if the setting says otherwise now, it is dropped.
        guard dryRun == runDry else { cancelCleanPrompt(); return }
        switch state {
        case .results, .review: break
        default: return
        }
        for c in pendingConfirmations {
            if askOn.contains(c.itemID) {
                confirmed[c.itemID] = true
            } else {
                selected.remove(c.itemID)
                leftOff.append(c)
                if let it = items.first(where: { $0.id == c.itemID }), it.part == "bundle", !it.appKey.isEmpty {
                    declinedApps.insert(it.appKey)
                }
            }
        }
        pendingConfirmations = []; askOn = []
        cleanPrompt = nil; cleanPromptShownAt = nil
        if selected.isEmpty {
            confirmed = [:]
            if !leftOff.isEmpty { planNotice = "Nothing was cleaned. You left these off: \(leftOff.map(Self.askName).joined(separator: ", "))." }
            return
        }
        if isScanExpired { state = .needsNewScan; confirmed = [:]; return }
        await runPlan()
    }

    /// The name an item that asks first goes by in a sentence.
    public static func askName(_ c: Confirmation) -> String {
        !c.label.isEmpty ? c.label : (c.title.isEmpty ? (c.path as NSString).lastPathComponent : c.title)
    }

    /// The person's no. Nothing was sent, nothing changes.
    public func cancelCleanPrompt() {
        cleanPrompt = nil; cleanPromptShownAt = nil
        pendingConfirmations = []; askOn = []; confirmed = [:]; leftOff = []
    }

    /// Drops the question and the switches; nothing is sent.
    public func cancelConfirmations() { cancelCleanPrompt() }

    private func runPlan() async {
        generation += 1
        let g = generation
        let ids = selectedItems.map(\.id)
        let byID = Dictionary(items.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let yes = confirmed.filter { ids.contains($0.key) }
        let dry = runDry
        let removalAsked = runRemoval
        let freeBefore = free
        let quitList = plannedQuitApps(), settingsList = plannedSettingsApps()
        let owners = OwnerQuitText.owners(in: ownerCandidates(selectedItems))
        let ownerList = owners.map(\.id)
        state = .running(done: 0, total: ids.count, current: "", dryRun: dry)
        isPlanningApps = isApplications
        cancelRequested = false
        executeSent = false
        runOutcomes = []
        // The plan request cannot be cancelled; a cancel now is acted on below.
        currentCallID = nil
        // A scan of a part of the Overview, running in the background, would make the engine refuse this run as
        // busy. It stops first, whatever result this module shows, and the run waits until it has ended.
        overviewRunAnnounced = true
        await onOverviewRunStarts?()
        guard g == generation else { return }

        let plan: PlanReadyEvent
        do {
            // Without the new lists the request is the one it always was.
            let planCall = (quitList.isEmpty && settingsList.isEmpty)
                ? try await client.plan(session: session, items: ids, confirmed: yes, removal: removalAsked, quitOwners: ownerList)
                : try await client.planApps(session: session, items: ids, confirmed: yes, removal: removalAsked,
                                            quitApps: quitList, settingsApps: settingsList, quitOwners: ownerList)
            guard g == generation else { return }
            var got: PlanReadyEvent?
            for try await ev in planCall.events {
                guard g == generation else { return }
                switch ev {
                case .planReady(let p): got = p
                case .error(let e):
                    // Too many system items: back to the list to select fewer, with the reason.
                    if e.code == "too-large" {
                        state = planReturnState
                        planNotice = SystemText.tooLarge
                        return
                    }
                    await fail(message: Self.text(e), generation: g)
                    return
                default: break
                }
            }
            guard g == generation else { return }
            guard let got else {
                await fail(message: "Preen's helper ended the plan without an answer.", generation: g)
                return
            }
            // The plan must be the one that was asked for. A plan of the other kind is never run or shown.
            let planned: Removal = got.removal == Removal.deletePermanently.rawValue ? .deletePermanently : .trash
            guard planned == removalAsked else {
                await fail(message: "Preen's helper did not make the kind of plan that was asked for. Nothing was removed.", generation: g)
                return
            }
            // A Trash plan never carries a delete for good.
            if planned == .trash, got.accepted.contains(where: { $0.action == PlanReadyEvent.permanentAction }) {
                await fail(message: "Preen's helper made a plan that deletes permanently although the Trash was asked for. Nothing was removed.", generation: g)
                return
            }
            // Traces only go to the Trash, by the person's own engine. Any other plan is not run.
            if isPrivacy, got.accepted.contains(where: { $0.action != "trash" || $0.by == administratorBy }) {
                await fail(message: "Preen's helper made a plan that does not only move these items to the Trash. Nothing was removed.", generation: g)
                return
            }
            // Plug-ins only go to the Trash, by either engine.
            if isExtensions, got.accepted.contains(where: { $0.action != "trash" }) {
                await fail(message: "Preen's helper made a plan that does not only move these items to the Trash. Nothing was removed.", generation: g)
                return
            }
            // System items are confirmed in their own confirmation. They are not part of an app
            // uninstall or a permanent delete, so a plan that mixes them is not shown or run.
            // With the root uninstall, the helper's items of the chosen apps are part of the one plan: nothing else is.
            let rootApps = supportsRootUninstall && isApplications
                && got.accepted.filter({ $0.by == administratorBy }).allSatisfy { byID[$0.item]?.isAppItem == true }
            if got.hasSystemItems, !rootApps, isApplications || ids.contains(where: { byID[$0]?.isAppItem == true })
                || (!dry && removalAsked == .deletePermanently && !rootApps) {
                await fail(message: "System items cannot be cleaned together with apps or a permanent delete. Nothing was removed.", generation: g)
                return
            }
            // The plan may name only the apps it was asked about.
            guard Set(got.quits.map(\.appKey)).isSubset(of: Set(quitList)),
                  Set(got.settings.map(\.appKey)).isSubset(of: Set(settingsList)) else {
                await fail(message: "Preen's helper made a plan for apps that were not asked for. Nothing was removed.", generation: g)
                return
            }
            // The plan may quit only the open apps that were asked about.
            guard Set(got.ownerQuits.map { $0.bundleID.lowercased() }).isSubset(of: Set(ownerList.map { $0.lowercased() })) else {
                await fail(message: "Preen's helper made a plan that quits apps that were not asked for. Nothing was removed.", generation: g)
                return
            }
            plan = got
        } catch {
            // Nothing was sent to run, so nothing can have been removed.
            await handle(error, generation: g)
            return
        }

        let rejections = plan.rejected.map { r in
            Rejection(itemID: r.item, path: byID[r.item]?.path ?? "",
                      title: byID[r.item].map { $0.isPrivacy ? $0.privacyName : ($0.module == extensionsModuleID ? $0.label : $0.title) } ?? "",
                      reason: r.reason, detail: r.detail, isFileSet: byID[r.item]?.isPrivacy == true)
        }
        if plan.accepted.isEmpty || cancelRequested {
            state = .done(DoneReport(deleted: 0, trashed: 0, skipped: 0, failed: 0, freedBytes: 0,
                                     trashedBytes: 0, dryRun: dry, results: [], rejections: rejections,
                                     freeBefore: freeBefore, freeAfter: nil,
                                     cancelledBeforeRun: cancelRequested, leftByChoice: leftOff))
            return
        }

        var ready = PendingPlan(plan: plan, requested: ids, rejections: rejections, byID: byID, dry: dry,
                                freeBefore: freeBefore, returnTo: planReturnState, declined: declinedApps)
        ready.removal = removalAsked
        ready.confirmedPermanent = plan.permanentItems
        ready.quitApps = quitList
        ready.settingsApps = settingsList
        // The plan was made under another Dry run setting than the one shown now: nothing is asked or run.
        guard dryRunStillMatches(ready) else { return }
        ready.quitOwners = ownerList
        ready.ownerNames = Dictionary(owners.map { ($0.id, $0.name) }, uniquingKeysWith: { a, _ in a })
        // An app is never moved on the strength of a tick alone: the person
        // first reads what goes to the Trash and what stays behind. The
        // applications module always asks; any other module asks only when
        // an item of it carries app fields.
        if isApplications || ids.contains(where: { byID[$0]?.isAppItem == true }) {
            ready.viaSheet = true
            pending = ready
            planShownAt = now()
            let preview = AppPlan.preview(items: items, requested: ids, accepted: plan.accepted.map(\.item),
                                          rejected: plan.rejected, dryRun: dry, declined: ready.declined, plan: plan,
                                          quitApps: quitList, settingsApps: settingsList,
                                          uninstallCapable: supportsQuitToUninstall)
            // A permanent plan with no row for an app that runs cannot be read: it is not shown and nothing runs.
            if preview.planUnreadable {
                pending = nil; planShownAt = nil
                await fail(message: "The plan could not be read, so nothing was run.", generation: g)
                return
            }
            state = .confirmPlan(preview)
            return
        }
        // A real clean of traces shows what the plan says about each, with the Trash also under a permanent choice.
        // Plug-ins that all are the person's own are confirmed here; with system items the confirmation below states
        // the same notes.
        if !dry && (isPrivacy || isExtensions && !plan.hasSystemItems) {
            ready.viaPrivacySheet = true
            pending = ready
            planShownAt = now()
            let quits = Set(plan.ownerQuits.map { $0.bundleID.lowercased() })
            state = .confirmPrivacy(PrivacyPreview(plan: plan, items: byID, permanent: removalAsked == .deletePermanently,
                                                   ownerNames: owners.filter { quits.contains($0.id.lowercased()) }.map(\.name),
                                                   plugIns: isExtensions))
            return
        }
        // A real permanent run always shows its own confirmation, built from the plan.
        if !dry && removalAsked == .deletePermanently {
            ready.viaPermanentSheet = true
            pending = ready
            planShownAt = now()
            state = .confirmPermanent(PermanentPreview(plan: plan, items: byID))
            return
        }
        // A real clean with system items shows its one confirmation, with the dry run in hand.
        if !dry && plan.hasSystemItems {
            ready.viaRootSheet = true
            pending = ready
            planShownAt = now()
            guard let preview = RootPreview(plan: plan, items: byID) else {
                pending = nil; planShownAt = nil
                await fail(message: "Preen's helper made a plan with system items it did not describe. Nothing was removed.", generation: g)
                return
            }
            state = .confirmRoot(preview)
            return
        }
        pending = ready
        await execute(ready, generation: g)
    }

    /// Where the Back button of the confirmation leads: the screen the clean
    /// was started from.
    @ObservationIgnored private var planReturnState: State = .results

    /// Runs the plan the confirmation showed. Only the confirmation's own
    /// button calls it.
    public func confirmPlan() async {
        let canRun: Bool
        switch state {
        case .confirmPlan(let preview): canRun = preview.canRun
        case .confirmPermanent, .confirmRoot, .confirmPrivacy: canRun = true
        default: return
        }
        guard canRun, let ready = pending, canConfirmPlan else { return }
        guard dryRunStillMatches(ready) else { return }
        if isScanExpired {
            returnToReview(ready, notice: EngineText.planTooOldNewScan)
            return
        }
        generation += 1
        await execute(ready, generation: generation)
    }

    /// True once the confirmation has been on screen for `armAfter`, so a double
    /// click on the Yes before it cannot land on the Run button.
    public var canConfirmPlan: Bool {
        _ = armingTick
        switch state {
        case .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: break
        default: return false
        }
        guard let t = planShownAt else { return false }
        return now().timeIntervalSince(t) >= Self.armAfter
    }

    /// A yes given on a screen that showed another setting never runs.
    private func dryRunStillMatches(_ ready: PendingPlan) -> Bool {
        // A dry run stays one whatever the setting says now; only a real run needs the setting that was shown.
        if ready.dry || !dryRun { return true }
        returnToReview(ready, notice: OverviewText.settingChanged)
        return false
    }

    private func returnToReview(_ ready: PendingPlan, notice: String) {
        pending = nil
        planShownAt = nil
        planNotice = notice
        state = ready.returnTo
    }

    /// Leaves the confirmation for the screen it came from. Nothing runs.
    public func backFromPlan() {
        switch state {
        case .confirmPlan, .confirmPermanent, .confirmRoot, .confirmPrivacy: break
        default: return
        }
        state = pending?.returnTo ?? .results
        pending = nil
        planShownAt = nil
    }

    /// For an app the plan would have left installed: asks for a reset of it
    /// instead, as the person's own choice, and makes the plan again.
    public func chooseResetAfterPlan(appKey: String) async {
        guard case .confirmPlan(let preview) = state, let ready = pending,
              preview.apps.first(where: { $0.id == appKey })?.resetPossible == true else { return }
        let back = ready.returnTo
        pending = nil
        planReturnState = back
        state = back
        applyReset(appKey: appKey)
        await clean()
    }

    /// Asks the Mac's owner before a real run whose plan has a part the helper moves.
    /// Nothing is sent on a refusal: the screen the clean started from comes back with a quiet line.
    @ObservationIgnored public var ownerCheck: any OwnerCheck = NoOwnerCheck()

    private func execute(_ ready: PendingPlan, generation g: Int) async {
        if !ready.dry, let root = ready.plan.administrator {
            // The check is on screen: a second press of the Yes finds the screen busy.
            state = .running(done: 0, total: ready.plan.accepted.count, current: "", dryRun: false)
            let line = await ownerCheck.confirm(reason: OwnerText.removalOf(root.items)).line
            guard g == generation else { return }
            // Stop pressed while the check was open: nothing is sent.
            if cancelRequested {
                pending = nil; planShownAt = nil
                state = .done(DoneReport(deleted: 0, trashed: 0, skipped: 0, failed: 0, freedBytes: 0, trashedBytes: 0,
                                         dryRun: ready.dry, results: [], rejections: ready.rejections,
                                         freeBefore: ready.freeBefore, freeAfter: nil, cancelledBeforeRun: true,
                                         leftByChoice: leftOff))
                return
            }
            guard dryRunStillMatches(ready) else { return }
            if let line {
                returnToReview(ready, notice: line)
                return
            }
        }
        let plan = ready.plan, dry = ready.dry, byID = ready.byID
        let rejections = ready.rejections, freeBefore = ready.freeBefore
        let total = plan.accepted.count
        state = .running(done: 0, total: total,
                         current: dry || ready.quitOwners.isEmpty ? "" : OwnerQuitText.quittingLine(names: ready.quitOwners.map { ready.ownerNames[$0] ?? $0 }),
                         dryRun: dry)
        executeSent = true
        runOutcomes = []
        runQuits = []; runSettings = []; runAppDone = []
        runOwnerQuits = []; runOwnerReopens = []
        uninstallRun = UninstallRun()
        forceShownAt = nil
        if !dry {
            uninstallRun.asking = plan.quits.filter { !$0.ask.isEmpty && $0.refused == nil && ready.quitApps.contains($0.appKey) }
                .map { .init(appKey: $0.appKey, text: UninstallText.asking($0.name)) }
        }
        var runID: String?
        do {
            // A real permanent run sends the engine's own count; a dry run needs none.
            let count = (!dry && ready.removal == .deletePermanently) ? ready.confirmedPermanent : nil
            // The run states the two lists of its plan again, exactly; with none it is the run it always was.
            let runCall = (ready.quitApps.isEmpty && ready.settingsApps.isEmpty)
                ? try await client.execute(plan: plan.plan, dryRun: dry, removal: ready.removal, confirmedPermanent: count,
                                           quitOwners: ready.quitOwners)
                : try await client.executeApps(plan: plan.plan, dryRun: dry, removal: ready.removal, confirmedPermanent: count,
                                               quitApps: ready.quitApps, settingsApps: ready.settingsApps,
                                               quitOwners: ready.quitOwners)
            guard g == generation else { return }
            runID = runCall.id
            currentCallID = runCall.id
            if cancelRequested { try? await client.cancel(runCall.id) }
            for try await ev in runCall.events {
                guard g == generation else { return }
                switch ev {
                case .result(let r):
                    if r.dryRun != dry {
                        await interrupt(message: Self.dryRunMismatch(sent: dry), runID: runCall.id, dryRun: dry, generation: g)
                        return
                    }
                    let path = r.path.isEmpty ? (byID[r.item]?.path ?? "") : r.path
                    runOutcomes.append(ItemOutcome(itemID: r.item, path: path, state: r.state, reason: r.reason,
                                                   bytes: r.bytes, trashedTo: r.trashedTo, detail: r.detail,
                                                   label: byID[r.item]?.shownLabel ?? "", action: r.action,
                                                   by: r.by, record: r.record, restore: r.restore, stoppedText: r.stoppedText))
                    runOutcomes[runOutcomes.count - 1].isFileSet = byID[r.item]?.isPrivacy == true
                    state = .running(done: runOutcomes.count, total: total, current: path, dryRun: dry)
                case .appDone(let a): runAppDone.append(a)
                case .appQuit(let q): noteQuit(q)
                case .quitPending(let p): notePending(p)
                case .ownerQuit(let o) where o.plan == plan.plan: runOwnerQuits.append(o)
                case .ownerReopen(let o) where o.plan == plan.plan: runOwnerReopens.append(o)
                case .settingsDone(let x):
                    runSettings.append(x)
                    uninstallRun.steps.append(UninstallText.progressLine(x))
                case .runDone(let d):
                    let s = d.summary
                    if s.dryRun != dry {
                        await interrupt(message: Self.dryRunMismatch(sent: dry), runID: runCall.id, dryRun: dry, generation: g)
                        return
                    }
                    var report = DoneReport(deleted: s.deleted, trashed: s.trashed, skipped: s.skipped,
                                            failed: s.failed, freedBytes: s.freedBytes,
                                            trashedBytes: s.trashedBytes, dryRun: s.dryRun,
                                            results: runOutcomes, rejections: rejections,
                                            freeBefore: d.freeBefore ?? freeBefore, freeAfter: d.freeAfter,
                                            error: d.error, apps: appOutcomes(ready, results: runOutcomes))
                    report.administrator = d.administrator
                    report.rescan = d.rescan && !dry
                    report.deletedPermanently = s.deletedPermanently
                    report.deletedPermanentlyBytes = s.deletedPermanentlyBytes
                    report.leftByChoice = leftOff
                    report.quits = s.quits
                    report.settings = s.settings
                    report.ownerLines = ownerLines()
                    report.runNote = DisplayText.safe(s.note)
                    uninstallRun = UninstallRun(); forceShownAt = nil
                    // A real run ends the choice: the next one starts at the Trash.
                    if !dry { removal = .trash }
                    state = .done(report)
                    runEnded(runOutcomes, dry: dry)
                    return
                case .error(let e):
                    // The engine answers execute with error only when nothing
                    // ran. If results came first, that did not hold.
                    if runOutcomes.isEmpty, ready.viaSheet || ready.viaPermanentSheet || ready.viaRootSheet || ready.viaPrivacySheet, ["plan-expired", "unknown-plan", "plan-used"].contains(e.code) {
                        generation += 1
                        returnToReview(ready, notice: EngineText.planTooOld)
                    } else if runOutcomes.isEmpty {
                        await fail(message: Self.text(e), generation: g)
                    } else {
                        await interrupt(message: Self.text(e), runID: runCall.id, dryRun: dry, generation: g)
                    }
                    return
                default: break
                }
            }
            guard g == generation else { return }
            await interrupt(message: "Preen's helper ended the run without a summary.", runID: runCall.id, dryRun: dry, generation: g)
        } catch {
            guard g == generation else { return }
            switch error as? EngineError {
            case .engineExited(let e)?:
                engineStopped = true
                await interrupt(message: Self.exitMessage(e), runID: nil, dryRun: dry, generation: g)
            case .helloRequired?, .notStarted?:
                // Refused before anything was written: the engine never saw the run.
                await fail(message: "Preen's helper could not be reached.", generation: g)
            case .some:
                await interrupt(message: "The connection to Preen's helper failed.", runID: runID, dryRun: dry, generation: g)
            case nil:
                await interrupt(message: "The connection to Preen's helper failed.",
                                runID: runID, dryRun: dry, generation: g)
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

    /// What each app of a run did, empty for a run with no app item.
    private func appOutcomes(_ ready: PendingPlan, results: [ItemOutcome]) -> [AppOutcome] {
        guard ready.viaSheet else { return [] }
        return AppPlan.outcomes(items: items, requested: ready.requested, accepted: ready.plan.accepted.map(\.item),
                                rejected: ready.plan.rejected, results: results, dryRun: ready.dry,
                                declined: ready.declined, plan: ready.plan, quits: runQuits, settings: runSettings,
                                appDone: runAppDone)
    }

    private static func dryRunMismatch(sent dry: Bool) -> String {
        dry ? "A dry run was asked for, but Preen's helper reported a real run."
            : "A real run was asked for, but Preen's helper reported a dry run."
    }

    private static func text(_ e: ErrorEvent) -> String {
        if e.code == "too-large" { return SystemText.tooLarge }
        if e.code == "root-plan-mismatch" { return SystemText.planMismatch(detail: e.message) }
        return e.message.isEmpty ? "Preen's helper reported an error." : DisplayText.safe(e.message)
    }

    // MARK: Quit to uninstall

    /// The items whose open owner Preen quits for a clean. An item of an app that an uninstall quits is left out:
    /// the uninstall quits that app and does not open it again.
    func ownerCandidates(_ items: [ItemBody]) -> [ItemBody] {
        let uninstalling = Set(plannedQuitApps())
        return items.filter { !asksAppToQuitFirst($0) && !($0.blocked == OwnerQuitText.ownerRunning && uninstalling.contains($0.appKey)) }
    }

    /// The apps that are open, ticked for an uninstall, and so will be asked to quit.
    func plannedQuitApps() -> [String] {
        guard supportsQuitToUninstall, isApplications else { return [] }
        return appRows.filter { isRunning($0) && (($0.bundle.map { selected.contains($0.id) }) ?? false) }.map(\.id)
    }

    /// The apps ticked for an uninstall whose permissions and settings go with them.
    func plannedSettingsApps() -> [String] {
        guard supportsQuitToUninstall, isApplications else { return [] }
        return appRows.filter { r in (r.bundle.map { selected.contains($0.id) } ?? false) && !settingsOff.contains(r.id) }.map(\.id)
    }

    /// Turns the "Permissions and Settings" tick of one app of the confirmation
    /// on or off. The plan names what will be reset, so it is made again with
    /// the new choice; nothing runs.
    public func setSettings(_ on: Bool, appKey: String) async {
        guard supportsQuitToUninstall, case .confirmPlan(let preview) = state, let ready = pending,
              preview.apps.first(where: { $0.id == appKey })?.settingsTickable == true else { return }
        if on { settingsOff.remove(appKey) } else { settingsOff.insert(appKey) }
        pending = nil; planShownAt = nil
        planReturnState = ready.returnTo
        state = ready.returnTo
        await runPlan()
    }

    private func noteQuit(_ q: UninstallQuitEvent) {
        runQuits.append(q)
        uninstallRun.asking.removeAll { $0.appKey == q.appKey }
        uninstallRun.steps.append(UninstallText.progressLine(q))
        if uninstallRun.card?.appKey == q.appKey { uninstallRun.card = nil }
        if uninstallRun.forceDialog?.appKey == q.appKey { uninstallRun.forceDialog = nil; forceShownAt = nil }
        uninstallRun.answering = nil
    }

    private func notePending(_ p: QuitPendingEvent) {
        let card = PendingQuitCard(p, now: now())
        uninstallRun.card = card
        uninstallRun.answering = nil
        uninstallRun.notice = nil
        uninstallRun.asking.removeAll { $0.appKey == p.appKey }
        // A Force Quit confirmation is about one question. A new one closes it.
        if let d = uninstallRun.forceDialog, d.pending != card.pending { uninstallRun.forceDialog = nil; forceShownAt = nil }
    }

    /// Try Again or Skip for the app that stayed open. Force Quit has its own
    /// confirmation and is never sent from here.
    public func answerQuit(_ a: QuitAnswer) async {
        guard a != .force, let card = uninstallRun.card, uninstallRun.answering == nil else { return }
        if a == .tryAgain && !card.tryAgainLeft { return }
        await sendDecision(card, a)
    }

    /// Opens the Force Quit confirmation for the question on the card.
    public func askToForceQuit() {
        guard let card = uninstallRun.card, card.forceOK, uninstallRun.answering == nil, uninstallRun.forceDialog == nil else { return }
        uninstallRun.forceDialog = ForceDialog(plan: card.plan, appKey: card.appKey, name: card.name, pending: card.pending)
        forceShownAt = now()
    }

    /// The person's no: nothing is sent and the question stays.
    public func cancelForceQuit() { uninstallRun.forceDialog = nil; forceShownAt = nil }

    /// The view calls this when the arming time is over.
    public func refreshForceArming() { forceArmingTick += 1 }

    /// True once the Force Quit confirmation has been on screen for the arming time.
    public var canConfirmForceQuit: Bool {
        _ = forceArmingTick
        guard uninstallRun.forceDialog != nil, let t = forceShownAt else { return false }
        return now().timeIntervalSince(t) >= Self.armAfter
    }

    /// The person's yes to Force Quit. Only its own button calls it. It is sent
    /// only while the question it was opened for is still the one on the card.
    public func confirmForceQuit() async {
        guard canConfirmForceQuit, let d = uninstallRun.forceDialog, let card = uninstallRun.card,
              card.pending == d.pending, card.appKey == d.appKey, card.forceOK, uninstallRun.answering == nil else { return }
        uninstallRun.forceDialog = nil; forceShownAt = nil
        await sendDecision(card, .force)
    }

    private func sendDecision(_ card: PendingQuitCard, _ a: QuitAnswer) async {
        uninstallRun.answering = a
        uninstallRun.notice = nil
        // What comes back belongs to the run it was sent in. A later run has its own card and notice.
        let g = generation
        var taken = false
        var failure: String?
        do {
            let call = try await client.quitDecision(plan: card.plan, appKey: card.appKey, pending: card.pending, decision: a)
            for try await ev in call.events {
                switch ev {
                case .quitDecided: taken = true
                case .error(let e): if g == generation { refusedAnswer(e.code, card: card) }
                default: break
                }
            }
        } catch {
            failure = "Preen's helper could not take the answer."
        }
        guard g == generation else { return }
        if let failure { uninstallRun.notice = failure }
        let same = uninstallRun.card?.pending == card.pending
        if taken, same {
            // The run goes on; its next event says what happened.
            uninstallRun.card = nil
            let text: String
            switch a {
            case .tryAgain: text = UninstallText.tryingAgain(card.name)
            case .force: text = UninstallText.forcing(card.name)
            case .skip: text = UninstallText.skipping(card.name)
            }
            // Only this app's line changes; the lines of other apps stay.
            uninstallRun.asking.removeAll { $0.appKey == card.appKey }
            uninstallRun.asking.append(.init(appKey: card.appKey, text: text))
        }
        if uninstallRun.answering == a { uninstallRun.answering = nil }
    }

    /// The engine did not take an answer. The card is corrected from what it
    /// said and the answer is never sent again as something else.
    private func refusedAnswer(_ code: String, card: PendingQuitCard) {
        uninstallRun.notice = UninstallText.decisionError(code)
        guard uninstallRun.card?.pending == card.pending else { return }
        switch code {
        case "no-pending-quit": uninstallRun.card = nil; uninstallRun.forceDialog = nil; forceShownAt = nil
        case "force-not-allowed": uninstallRun.card?.forceOK = false
        case "try-again-used": uninstallRun.card?.tryAgainLeft = false
        default: break
        }
    }

    // MARK: Search folders

    /// True for a module that looks for project build folders in folders the
    /// person names.
    public var hasSearchFolders: Bool { helloGroups.contains { $0.id == "project-build-folders" } }

    /// Asks the engine for the search folders. A refusal or a failure becomes
    /// a message; it never fails the module.
    public func loadSearchFolders() async {
        guard hasSearchFolders else { return }
        if let paths = await rootsRequest(.list, path: nil) { searchFolders = paths }
    }

    /// Adds a folder the person chose. The engine decides whether it is
    /// acceptable; its refusal is shown as a message. Nothing happens while a
    /// scan or a run is going.
    public func addSearchFolder(_ url: URL) async {
        await changeSearchFolders(.add, path: url.standardizedFileURL.path)
    }

    /// Takes a folder off the list. The folder itself is not touched.
    public func removeSearchFolder(_ path: String) async {
        await changeSearchFolders(.remove, path: path)
    }

    private func changeSearchFolders(_ op: RootsOp, path: String) async {
        guard hasSearchFolders else { return }
        switch state {
        case .scanning, .running:
            searchFolderMessage = "Wait until the scan or the clean is finished to change the folders."
            return
        default: break
        }
        guard let changed = await rootsRequest(op, path: path) else { return }
        searchFolders = changed
        // The list as the engine keeps it is what the screen shows.
        if let fresh = await rootsRequest(.list, path: nil) { searchFolders = fresh }
    }

    /// Sends one roots request and returns the folders it ends with, or nil
    /// after setting the message.
    private func rootsRequest(_ op: RootsOp, path: String?) async -> [String]? {
        do {
            let call = try await client.roots(op, module: id, path: path)
            defer { if Task.isCancelled { Task { try? await client.cancel(call.id) } } }
            var paths: [String]?
            for try await ev in call.events {
                switch ev {
                case .roots(let r): paths = r.paths
                case .error(let e):
                    searchFolderMessage = Self.text(e)
                    return nil
                default: break
                }
            }
            guard let paths else {
                // A cancelled read (the screen was left) says nothing.
                if !Task.isCancelled { searchFolderMessage = "Preen's helper ended the request without an answer." }
                return nil
            }
            searchFolderMessage = nil
            return paths
        } catch {
            switch error as? EngineError {
            case .engineExited(let e)?: searchFolderMessage = Self.exitMessage(e)
            case .engine(_, let m)?: searchFolderMessage = m.isEmpty ? "Preen's helper reported an error." : m
            default: searchFolderMessage = "Preen's helper could not be reached."
            }
            return nil
        }
    }

    // MARK: Ignore

    /// Asks the engine to ignore the item's path. On success the item leaves the results.
    public func addToIgnore(_ item: ItemBody) async {
        switch state {
        case .results, .review: break
        default: return
        }
        guard pendingConfirmations.isEmpty, cleanPrompt == nil else { return }
        let g = generation
        do {
            let call = try await client.ignore(.add, module: id, path: item.path)
            var ok = false
            for try await ev in call.events {
                guard g == generation else { return }
                switch ev {
                case .ignore: ok = true
                case .error(let e):
                    // The results and the ticks stay: only this one thing was not done.
                    notice = Self.notIgnored(Self.text(e))
                    return
                default: break
                }
            }
            guard g == generation else { return }
            if ok { remove(item) }
            else { notice = Self.notIgnored("Preen's helper ended the request without an answer.") }
        } catch {
            guard g == generation else { return }
            if case .engineExited? = error as? EngineError { await handle(error, generation: g); return }
            if case .engine(let code, let m)? = error as? EngineError {
                notice = Self.notIgnored(Self.text(ErrorEvent(code: code, message: m)))
            } else {
                notice = Self.notIgnored(EngineText.helperUnreachable)
            }
        }
    }

    private static func notIgnored(_ why: String) -> String { "The item was not added to the ignore list. \(why)" }

    private func remove(_ item: ItemBody) {
        guard let idx = items.firstIndex(where: { $0.id == item.id }) else { return }
        let gone = items.remove(at: idx)
        selected.remove(gone.id)
        confirmed[gone.id] = nil
        pendingConfirmations.removeAll { $0.itemID == gone.id }
        if let gi = scanGroups.firstIndex(where: { $0.id == gone.group }) {
            scanGroups[gi].items = max(0, scanGroups[gi].items - 1)
            scanGroups[gi].size = max(0, scanGroups[gi].size - gone.countedSize)
        }
    }

    // MARK: Failure

    /// The engine process ended. During a run that is an interruption; after
    /// a run the report stays on screen with a notice.
    public func engineDidExit(_ exit: EngineExit) async {
        if exit.requested { return }
        engineStopped = true
        switch state {
        case .failed, .interrupted:
            return
        case .done:
            notice = "This report is complete. Preen's helper stopped: restart it to scan again."
            return
        case .running(_, _, _, let dry) where executeSent:
            generation += 1
            await interrupt(message: Self.exitMessage(exit), runID: nil, dryRun: dry, generation: generation)
        default:
            generation += 1
            await fail(message: Self.exitMessage(exit), generation: generation)
        }
    }

    private static func exitMessage(_ e: EngineExit) -> String {
        EngineText.exitMessage(e)
    }

    private func handle(_ error: Error, generation g: Int) async {
        guard g == generation else { return }
        switch error as? EngineError {
        case .engineExited(let e)?:
            engineStopped = true
            await fail(message: Self.exitMessage(e), generation: g)
        case .engine(let code, let m)?:
            await fail(message: Self.text(ErrorEvent(code: code, message: m)), generation: g)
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
        pendingConfirmations = []
        cleanPrompt = nil; cleanPromptShownAt = nil
        uninstallRun = UninstallRun(); forceShownAt = nil
        if !runDry { removal = .trash }
        state = .failed(message: message, logTail: tail)
    }

    /// A run ended without the engine's answer. If the engine may still be
    /// working, it is asked to stop after its current item.
    private func interrupt(message: String, runID: String?, dryRun: Bool, generation g: Int) async {
        guard g == generation else { return }
        generation += 1
        let mine = generation
        pendingConfirmations = []
        cleanPrompt = nil; cleanPromptShownAt = nil
        uninstallRun = UninstallRun(); forceShownAt = nil
        if !dryRun { removal = .trash }
        let text = dryRun
            ? "\(message) The dry run was interrupted and is not resumed. Nothing was removed. Preen's log shows what happened."
            : "\(message) The clean was interrupted and is not resumed. Some items may already have been removed. Preen's log shows what happened."
        let done = runOutcomes
        // A dry run that never finished says nothing per app.
        interruptedApps = dryRun ? [] : (pending.map { appOutcomes($0, results: done) } ?? [])
        interruptedOwnerLines = dryRun ? [] : ownerLines()
        state = .interrupted(message: text, logTail: [], outcomes: done, dryRun: dryRun)
        runEnded(done, dry: dryRun)
        if let runID { try? await client.cancel(runID) }
        let tail = Array((await client.recentLog()).suffix(20))
        // The state is set before any wait, so a late event cannot slip in;
        // the log tail follows unless something else happened meanwhile.
        if mine == generation { state = .interrupted(message: text, logTail: tail, outcomes: done, dryRun: dryRun) }
    }
}
