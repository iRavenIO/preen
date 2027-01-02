import Foundation
import Observation

/// Where a button of the menu bar panel leads.
public enum MenuTarget: Equatable, Sendable {
    case overview, memory, cleanup, settings
    /// The disk alert: the Files module when it is built, else Cleanup.
    case storage
    /// The Trash row. It opens Cleanup and asks it to show the Trash group.
    case trash
    /// The Network row. It opens the Network screen.
    case network
    /// The firewall alert line. It opens the Firewall screen.
    case firewall
    /// The lines of real-time protection. They open the Protection screen.
    case protection
    /// The line of a flagged agent file. It opens the page of the agent files under Protection.
    case agentCheck
    /// The row "Agents": Activity, or a session when there is just one.
    case agents
}

/// What the panel can say about Preen's helper, the program that does the work.
public enum MenuEngine: Equatable, Sendable {
    case starting
    case stopped(String)
    case ready
}

/// The picture of the item in the menu bar.
public enum MenuStatusIcon: Equatable, Sendable {
    /// Preen's mark, drawn by the app as a template image.
    case brand
    /// A system symbol, shown while the helper has stopped.
    case warning(symbol: String)
}

public enum MenuFree: Equatable, Sendable {
    /// The button is there and works.
    case available
    /// The button is dimmed, and the sentence says why.
    case waiting(String)
    case freeing
    /// Done. The line is shown for ten seconds.
    case done(String)
    /// Preen's helper is needed; the button leads to Settings.
    case needsHelper
    case failed(String)
}

public struct MenuMemoryLine: Equatable, Sendable {
    /// "normal", "warning" or "critical", or "" when unknown.
    public var pressure: String
    public var pressureWord: String
    public var usage: String
    public var swap: String?
    /// Used memory as a share of installed memory, 0 to 1.
    public var fraction: Double
}

public struct MenuDiskLine: Equatable, Sendable {
    public var headline: String
    public var detail: String?
    /// False when no scan has read the free space yet.
    public var known: Bool
    /// The bar under the text; nil while the disk size is unknown.
    public var bar: MenuDiskBar? = nil
}

/// The Disk row's bar as fractions of its width.
public struct MenuDiskBar: Equatable, Sendable {
    public var used: Double
    public var purgeable: Double
}

/// The row "Agents" of the panel.
public struct MenuAgentsRow: Equatable, Sendable {
    public var text: String
    /// The session a click opens; nil for Activity.
    public var target: AgentWarningTarget?
    /// The paused session "Continue" is offered for.
    public var resume: AgentControlKey?
}

/// One alert line of the panel and the screen a click on it opens, if any.
public struct MenuAlertLine: Equatable, Sendable {
    public var text: String
    public var target: MenuTarget?
    /// The words of a button after the line; nil when the line itself is what is clicked.
    public var button: String? = nil
}

public struct MenuCPULine: Equatable, Sendable {
    public var headline: String
    public var detail: String
}

public struct MenuBatteryLine: Equatable, Sendable {
    public var headline: String
    public var detail: String?
    /// The charge, 0 to 1.
    public var fraction: Double
}

public struct MenuTrashLine: Equatable, Sendable {
    public var headline: String
    /// True when there is something in the Trash to review.
    public var canReview: Bool
}

public struct MenuNetworkLine: Equatable, Sendable {
    public var headline: String
    /// "2 apps are connected"; nil when the count is not known.
    public var apps: String? = nil
    /// True when the Network screen is offered: the row is then a button.
    public var opensScreen: Bool = false

    /// The row's text as one sentence for the accessibility label.
    public var spoken: String { [headline, apps].compactMap { $0 }.joined(separator: ". ") }
}

public struct MenuScanLine: Equatable, Sendable {
    public var title: String
    public var detail: String?
    public var old: Bool
}

/// Whether the app shows in the Dock, by what is on screen. With Preen in the
/// menu bar and no window open, the Dock icon goes; any window brings it back.
public enum ActivationRule {
    public enum Policy: Equatable, Sendable { case regular, accessory }

    public static func policy(menuBarShown: Bool, windows: Int) -> Policy {
        menuBarShown && windows == 0 ? .accessory : .regular
    }

    /// Whether a window puts off the scheduled checks, which must not change what the person looks at. The
    /// Settings window shows nothing they change.
    public static func putsOffChecks(windowIdentifier: String?) -> Bool {
        windowIdentifier != "com_apple_SwiftUI_Settings_window"
    }
}

/// What the menu bar panel shows and does. It reads the window's models and
/// asks the engine for memory readings only while the panel is open. It has
/// one action that changes anything, Free Up, and sends it by the Memory
/// screen's own path. Full Scan only reads. Nothing here plans, cleans,
/// uninstalls, quits an app or changes a startup item.
@MainActor
@Observable
public final class MenuBarModel {
    /// How often the panel reads memory while it is open.
    public static let refreshEvery: Duration = .seconds(2)
    /// How long the line after a Free Up stays.
    public static let freeShownFor: TimeInterval = 10
    /// The id of the Trash group in the catalogue and in scan results.
    public static let trashGroupID = "trash"

    /// How often the Trash is measured again while the panel is open.
    public static let trashEvery: TimeInterval = 60
    /// How often the model reads while the panel is closed and a figure sits beside the item.
    public static let closedEvery: Duration = .seconds(30)
    /// A reading older than this is not shown beside the item.
    public static let figureMaxAge: TimeInterval = 90

    public private(set) var reading: MemoryStats?
    public private(set) var readFailure: String?
    /// The last CPU, battery, Trash and network figures. A failed read leaves them in place.
    public private(set) var vitals: VitalsEvent?
    /// When the Trash was last asked for. Cleared when the panel closes, so opening it asks again.
    public private(set) var lastTrashAsk: Date?
    public private(set) var visible = false
    /// Touched by every reading and every change of the time-bound lines, so a view redraws.
    public private(set) var tick = 0
    /// The alert watcher, set by the app. The panel's readings are handed to it.
    public var alerts: AlertWatcher?
    @ObservationIgnored private var clientGone = false
    /// When the last good memory and vitals readings came in, by the model's clock.
    @ObservationIgnored private var readingAt: Date?
    @ObservationIgnored private var vitalsAt: Date?
    @ObservationIgnored private var vitalsFailed = false
    private var freeing = false
    private var freeResult: MenuFree?
    @ObservationIgnored private var freeAt: Date?

    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var loop: Task<Void, Never>?
    @ObservationIgnored private var expiry: Task<Void, Never>?
    @ObservationIgnored private var closedLoop: Task<Void, Never>?
    @ObservationIgnored private var readInFlight = false
    @ObservationIgnored private let system: any SystemStateSource

    public init(app: AppModel, client: any EngineService, ticker: any MemoryTicker = SystemTicker(),
                now: @escaping @Sendable () -> Date = { Date() }, system: any SystemStateSource = FixedSystemState()) {
        self.app = app; self.client = client; self.ticker = ticker; self.now = now; self.system = system
        system.onChange { [weak self] awake in
            guard awake else { return }
            Task { @MainActor in await self?.woke() }
        }
    }

    // MARK: The item

    /// Held files the person has not decided about.
    public var threatsHeld: Int { app.threatsHeld }

    /// What the item in the menu bar shows: Preen's own mark, or the warning
    /// symbol while the helper has stopped or a held file waits for a choice.
    public var statusIcon: MenuStatusIcon {
        if case .stopped = engine { return .warning(symbol: "exclamationmark.triangle") }
        if threatsHeld > 0 { return .warning(symbol: "exclamationmark.triangle") }
        return .brand
    }

    /// True while the item is on offer. The setting is the person's.
    public var shown: Bool { app.preferences.showInMenuBar }

    /// The text beside the drawing, from the last readings and the setting. Nil when none is due, when the
    /// helper is not ready, when the last read failed, or when the reading is older than 90 seconds.
    public var figureText: String? {
        _ = tick
        let kind = app.preferences.menuBarFigure
        guard kind != .none, engine == .ready else { return nil }
        let t = now()
        func fresh(_ at: Date?) -> Bool { at.map { t.timeIntervalSince($0) <= Self.figureMaxAge } ?? false }
        switch kind {
        case .none:
            return nil
        case .memory:
            guard readFailure == nil, fresh(readingAt), let s = reading else { return nil }
            let fraction = s.installed == 0 ? 0 : min(1, Double(s.used) / Double(s.installed))
            return MenuBarText.figure(kind, memoryUsedFraction: fraction, diskFree: nil)
        case .disk:
            guard !vitalsFailed, fresh(vitalsAt) else { return nil }
            return MenuBarText.figure(kind, memoryUsedFraction: nil, diskFree: vitals?.disk?.free)
        case .network:
            guard app.hasNetwork, !vitalsFailed, fresh(vitalsAt) else { return nil }
            return MenuBarText.figure(kind, memoryUsedFraction: nil, diskFree: nil, downloadBps: vitals?.network?.inBps)
        }
    }

    /// The spoken label of the item: the figure, the alerts, or only "stopped".
    public var itemLabel: String {
        var stopped = false
        if case .stopped = engine { stopped = true }
        return MenuBarText.itemLabel(alerts: alertItems.count + (app.agentWarnings.needLook > 0 ? 1 : 0), figure: app.preferences.menuBarFigure,
                                     figureText: figureText, stopped: stopped)
    }

    /// True while the panel has an alert line. The drawing then gets a dot.
    public var hasAlert: Bool { !alertItems.isEmpty || app.agentWarnings.needLook > 0 }

    /// Nil when no agent works, none is paused and nothing needs a look.
    public var agentsRow: MenuAgentsRow? {
        guard let log = app.agentLog else { return nil }
        let held = log.control.held
        let working = log.cards().filter(\.working)
        let look = app.agentWarnings.needLook
        let resume = held.count == 1 ? held[0].key : nil
        func ref(_ key: AgentControlKey) -> AgentWarningTarget {
            AgentWarningTarget(ref: AgentLogSessionRef(agent: key.agent, session: key.session), step: "", at: nil)
        }
        if look > 0 {
            // No Continue: the text speaks of other actions than the paused session.
            return MenuAgentsRow(text: AgentWarningText.needLook(look), target: app.agentWarnings.needLookTarget,
                                 resume: nil)
        }
        if !held.isEmpty {
            return MenuAgentsRow(text: AgentWarningText.paused(held.count), target: resume.map(ref), resume: resume)
        }
        guard !working.isEmpty else { return nil }
        let only = working.count == 1 ? working[0].session : nil
        return MenuAgentsRow(text: AgentWarningText.atWork(working.count),
                             target: only.map { AgentWarningTarget(ref: $0, step: "", at: nil) }, resume: nil)
    }

    public func openAgents() {
        app.showAgents(agentsRow?.target)
    }

    public func continueAgent() async {
        guard let key = agentsRow?.resume else { return }
        await app.agentLog?.control.resume(key)
    }

    // MARK: What state Preen is in

    public var engine: MenuEngine {
        switch app.state {
        case .launching: return .starting
        case .failed(let m): return .stopped(DisplayText.safe(m))
        case .ready: break
        }
        if clientGone || app.memory?.engineGone != nil || app.overview?.engineStopped == true {
            return .stopped(EngineText.stopped)
        }
        return .ready
    }

    /// Starts Preen's helper again. The window's models are made again with it.
    public func restart() async {
        clientGone = false
        reading = nil
        readFailure = nil
        vitals = nil
        readingAt = nil; vitalsAt = nil; vitalsFailed = false
        lastTrashAsk = nil
        await app.restartEngine()
        tick += 1
    }

    // MARK: Memory

    /// False when the engine does not offer memory: the row is then left out.
    public var hasMemory: Bool { app.hasMemory }

    public var memory: MenuMemoryLine? {
        _ = tick
        guard let s = reading else { return nil }
        let fraction = s.installed == 0 ? 0 : min(1, Double(s.used) / Double(s.installed))
        return MenuMemoryLine(pressure: s.pressure, pressureWord: MenuBarText.pressure(s.pressure),
                              usage: MenuBarText.usage(used: s.used, installed: s.installed),
                              swap: MenuBarText.swap(s.swapUsed), fraction: fraction)
    }

    // MARK: Disk

    /// The free space from the current disk reading, the same one that gives the figure. Without it, the
    /// last Overview scan's figure, said to be from that scan. The scan's "macOS can free" line shows only
    /// while the scan is from the last 24 hours.
    public var disk: MenuDiskLine {
        _ = tick
        if let d = vitals?.disk, d.total > 0 {
            let f = MenuBarText.diskBar(total: d.total, free: d.free, purgeable: max(0, d.freePurgeable - d.free))
            return MenuDiskLine(headline: MenuBarText.diskFree(d.free, of: d.total),
                                detail: MenuBarText.purgeable(raw: d.free, withPurgeable: d.freePurgeable),
                                known: true, bar: MenuDiskBar(used: f.used, purgeable: f.purgeable))
        }
        guard let o = app.overview, let at = o.scanFinishedAt else {
            return MenuDiskLine(headline: MenuBarText.diskUnknown, detail: nil, known: false)
        }
        let recent = now().timeIntervalSince(at) <= MenuBarText.purgeableMaxAge
        let detail = [recent ? MenuBarText.purgeable(raw: o.free.raw, withPurgeable: o.free.withPurgeable) : nil, MenuBarText.diskAsOf]
            .compactMap { $0 }.joined(separator: "\n")
        return MenuDiskLine(headline: MenuBarText.diskFree(o.free.raw), detail: detail, known: true)
    }

    // MARK: CPU, battery, Trash and network

    public var cpu: MenuCPULine? {
        _ = tick
        guard let c = vitals?.cpu else { return nil }
        return MenuCPULine(headline: MenuBarText.cpu(c.percent), detail: MenuBarText.uptime(c.uptimeSeconds))
    }

    /// Nil on a Mac without a battery.
    public var battery: MenuBatteryLine? {
        _ = tick
        guard let b = vitals?.battery, b.present else { return nil }
        return MenuBatteryLine(headline: MenuBarText.battery(percent: b.percent, charging: b.charging, onBattery: b.onBattery),
                               detail: MenuBarText.batteryDetail(charging: b.charging, onBattery: b.onBattery,
                                                                 minutesLeft: b.minutesLeft),
                               fraction: min(1, max(0, Double(b.percent) / 100)))
    }

    public var trash: MenuTrashLine? {
        _ = tick
        guard let t = vitals?.trash else { return nil }
        switch t.state {
        case "no-access": return MenuTrashLine(headline: MenuBarText.trashNoAccess, canReview: false)
        case "partial": return MenuTrashLine(headline: MenuBarText.trash(t.bytes, partial: true), canReview: t.bytes > 0)
        default:
            if t.bytes <= 0 { return MenuTrashLine(headline: MenuBarText.trashEmpty, canReview: false) }
            return MenuTrashLine(headline: MenuBarText.trash(t.bytes, partial: false), canReview: true)
        }
    }

    public var network: MenuNetworkLine? {
        _ = tick
        guard let n = vitals?.network else { return nil }
        return MenuNetworkLine(headline: MenuBarText.network(inBps: n.inBps, outBps: n.outBps),
                               apps: MenuBarText.networkApps(connectedApps), opensScreen: app.hasNetwork)
    }

    /// How many distinct apps have a connection open, from the last `net_live` answer the Network model holds.
    /// Nil when there is none. The panel asks the engine for nothing more.
    public var connectedApps: Int? {
        guard let live = app.network?.live else { return nil }
        return Set(live.apps.filter { $0.open > 0 }.map(\.key)).count
    }

    // MARK: Alerts

    /// The quiet lines under the header while an alert's condition holds: real-time protection first, then threats,
    /// agent files, disk, memory, firewall and Trash. Every line but the threat line of a scan opens the window; that one only
    /// informs. The lines of real-time protection do not depend on the notification settings.
    public var alertItems: [MenuAlertLine] {
        var lines: [MenuAlertLine] = []
        let started = app.threatsStarted, stopped = threatsHeld - started
        if started > 0 {
            lines.append(MenuAlertLine(text: MonitorText.startedCount(started), target: .protection, button: MonitorText.review))
        }
        if stopped > 0 {
            lines.append(MenuAlertLine(text: MonitorText.stoppedCount(stopped), target: .protection, button: MonitorText.review))
        }
        if app.monitor?.state == .stopped {
            lines.append(MenuAlertLine(text: MonitorText.line(.stopped), target: .protection, button: MonitorText.review))
        }
        guard let on = alerts?.conditionsOn else { return lines }
        if on.contains(.threatFound) { lines.append(MenuAlertLine(text: MenuBarText.alertThreatFound, target: nil)) }
        if on.contains(.agentFlagged) { lines.append(MenuAlertLine(text: MenuBarText.alertAgentFlagged, target: .agentCheck)) }
        if on.contains(.lowDisk) { lines.append(MenuAlertLine(text: MenuBarText.alertLowDisk, target: .storage)) }
        if on.contains(.memoryPressure) { lines.append(MenuAlertLine(text: MenuBarText.alertMemoryPressure, target: .memory)) }
        // These two show while their condition holds, with or without notifications; a switch that is off hides them.
        if on.contains(.firewallStopped), alerts?.settings.firewallStopped == true {
            lines.append(MenuAlertLine(text: MenuBarText.alertFirewallStopped, target: .firewall))
        }
        if on.contains(.trashLarge), alerts?.settings.trashLarge == true {
            lines.append(MenuAlertLine(text: MenuBarText.alertTrashLarge, target: .trash))
        }
        return lines
    }

    public var alertLines: [String] { alertItems.map(\.text) }

    // MARK: The last Overview

    /// What the last Overview found. Nil when the engine has no Overview.
    public var scan: MenuScanLine? {
        _ = tick
        guard let o = app.overview else { return nil }
        if case .scanning = o.state { return MenuScanLine(title: MenuBarText.scanRunning, detail: MenuBarText.scanRunningDetail, old: false) }
        guard let at = o.scanFinishedAt else {
            return MenuScanLine(title: MenuBarText.noScan, detail: MenuBarText.noScanDetail, old: false)
        }
        let when = MenuBarText.ago(now().timeIntervalSince(at))
        let title: String
        if let r = o.summary?.storage.ready {
            title = r.items == 0 ? MenuBarText.nothingFound : MenuBarText.found(r.size, about: r.about)
        } else {
            title = MenuBarText.scanTitle
        }
        if o.isScanExpired {
            return MenuScanLine(title: title, detail: "\(when). \(MenuBarText.oldScan)", old: true)
        }
        return MenuScanLine(title: title, detail: when, old: false)
    }

    // MARK: Free Up

    /// The state of the Free Up button and the line under it.
    public var free: MenuFree {
        _ = tick
        if freeing { return .freeing }
        if let r = freeResult {
            // The "done" line goes after ten seconds; the others stay until the panel opens again.
            let gone: Bool
            if case .done = r, let t = freeAt { gone = now().timeIntervalSince(t) >= Self.freeShownFor } else { gone = false }
            if !gone { return r }
        }
        if app.anyBusy { return .waiting(MenuBarText.waits) }
        return .available
    }

    /// True when pressing Free Up sends the request.
    public var canFreeUp: Bool {
        guard engine == .ready, let m = app.memory else { return false }
        return !freeing && m.activity == .idle && m.dialog == nil && m.engineGone == nil && !app.anyBusy
    }

    /// Sends the one request the panel can make that changes anything: the
    /// Memory screen's Free Up, by the same call. No question comes first, as
    /// on the Memory screen: it empties a cache that macOS fills again, and
    /// removes no file of the person's.
    public func freeUp() async {
        guard canFreeUp, let m = app.memory else { return }
        freeing = true
        freeResult = nil
        await m.freeUp()
        freeing = false
        freeAt = now()
        if let o = m.freeOutcome {
            switch o.kind {
            case .done: freeResult = .done(MenuBarText.freed(before: o.before, after: o.after))
            case .needsAdmin: freeResult = .needsHelper
            case .notEmptied: freeResult = .failed(MenuBarText.notFreed(o.text))
            }
        } else if let n = m.notice {
            freeResult = .failed(MenuBarText.notFreed(n))
        } else {
            freeResult = .failed(MenuBarText.notFreed(""))
        }
        tick += 1
        scheduleExpiry()
        await refresh()
    }

    private func scheduleExpiry() {
        expiry?.cancel()
        let ticker = self.ticker
        expiry = Task { [weak self] in
            do { try await ticker.sleep(.seconds(Self.freeShownFor)) } catch { return }
            self?.tick += 1
        }
    }

    // MARK: Opening the window

    /// Chooses the screen the window will show. It changes nothing but the
    /// choice, and only while the sidebar may switch.
    public func choose(_ target: MenuTarget) {
        // An old request must not fire on a later scan.
        app.modules.first { $0.id == "cleanup" }?.focusGroup = nil
        switch target {
        case .overview: app.chooseScreen(AppModel.overviewID)
        case .memory: app.chooseScreen(AppModel.memoryID)
        case .storage:
            if !app.chooseScreen(AppModel.filesID), !app.chooseScreen("cleanup") { app.chooseScreen(AppModel.overviewID) }
        case .cleanup: if !app.chooseScreen("cleanup") { app.chooseScreen(AppModel.overviewID) }
        case .trash:
            if app.chooseScreen("cleanup") { app.modules.first { $0.id == "cleanup" }?.focusGroup = Self.trashGroupID }
            else { app.chooseScreen(AppModel.overviewID) }
        case .network: if !app.chooseScreen(AppModel.networkID) { app.chooseScreen(AppModel.overviewID) }
        case .firewall: if !app.chooseScreen(AppModel.firewallID) { app.chooseScreen(AppModel.overviewID) }
        case .protection: app.chooseScreen(AppModel.protectionID)
        case .agentCheck:
            if app.chooseScreen(AppModel.agentsID) { app.agents?.askPage() }
            else { app.chooseScreen(AppModel.overviewID) }
        case .agents: openAgents()
        case .settings: break
        }
    }

    /// Chooses the screen an alert names. The Trash alert opens Cleanup on the Trash group, the firewall alert the
    /// Firewall screen. Like `choose`, it changes nothing but the choice.
    public func chooseAlert(_ target: AlertTarget) {
        switch target {
        case .cleanup: choose(.cleanup)
        case .memory: choose(.memory)
        case .trash: choose(.trash)
        case .protection:
            app.modules.first { $0.id == "cleanup" }?.focusGroup = nil
            app.chooseScreen(AppModel.protectionID)
        case .firewall:
            app.modules.first { $0.id == "cleanup" }?.focusGroup = nil
            app.chooseScreen(AppModel.firewallID)
        case .agentCheck: choose(.agentCheck)
        case .agentAction: app.showAgents(nil)
        case .updates: app.chooseScreen(updatesPageID)
        }
    }

    /// The updates that run by themselves, for the line about apps that are open.
    public var autoUpdates: AutoUpdates? { app.autoUpdates }
    public var selfUpdate: SelfUpdate? { app.selfUpdate }

    /// True when Full Scan is offered: the helper runs and offers the Overview.
    public var canFullScan: Bool { engine == .ready && app.hasOverview }

    /// True while the scan of the whole Mac runs.
    public var fullScanRuns: Bool { if case .scanning? = app.overview?.state { true } else { false } }

    /// Full Scan: shows the Overview and starts its scan. A scan removes
    /// nothing. While a scan or a run is going it only shows the Overview.
    public func fullScan() async {
        choose(.overview)
        guard let o = app.overview, !app.anyBusy, engine == .ready else { return }
        await o.scan()
    }

    /// The scheduled Cleanup size check: the Overview's scan, without showing it. It measures only, makes
    /// no plan and opens no window; the panel's "Last scan" row shows the result. False (put off) while a
    /// main window is open, the engine is not ready, there is no Overview, something else is busy, or the
    /// Overview holds ticks of the person's own, which a new scan would throw away.
    public func scheduledSizeCheck(windowOpen: Bool) async -> Bool {
        guard !windowOpen, system.isAwake, engine == .ready, let o = app.overview, !app.anyBusy else { return false }
        if case .summary = o.state, o.selection.changedByPerson { return false }
        await o.scan()
        // Only a finished scan gives a result; a failed or stopped one is tried again.
        guard case .summary = o.state, let r = o.summary?.storage.ready else { return false }
        app.preferences.storeSizeCheck(bytes: r.size, at: now())
        tick += 1
        return true
    }

    /// "Preen can free 3.2 GB" under the Disk row, from the last size check. Nil when it has nothing to say.
    public var preenCanFreeLine: String? {
        _ = tick
        let c = app.preferences.sizeCheck
        return MenuBarText.preenCanFree(bytes: c?.bytes, checkedAt: c?.at, now: now())
    }

    /// The line opens the window on Cleanup.
    public func openPreenCanFree() { choose(.cleanup) }

    // MARK: Reading while the panel is open

    /// Starts the readings for the figure while the panel is closed. A second call does nothing. The loop asks
    /// for nothing while the panel shows (its own loop reads then), while the figure is off, or while the Mac
    /// is asleep or locked.
    public func start() {
        guard closedLoop == nil else { return }
        closedLoop = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                await self.readClosed()
                if self.app.preferences.menuBarFigure != .none { self.tick += 1 }
                do { try await self.ticker.sleep(Self.closedEvery) } catch { return }
            }
        }
    }

    public func stop() {
        closedLoop?.cancel()
        closedLoop = nil
    }

    /// The Mac woke: one reading at once, then the schedule goes on.
    private func woke() async {
        if visible { await refresh() } else { await readClosed() }
    }

    /// One reading for the figure with the panel closed. The Trash is never asked for.
    func readClosed() async {
        guard !visible, system.isAwake, shown, app.preferences.menuBarFigure != .none, !readInFlight, !freeing,
              app.state == .ready, app.hasVitals, !clientGone else { return }
        readInFlight = true
        defer { readInFlight = false }
        // The memory figure needs the memory reading; the disk and network figures need only the vitals,
        // which carry the rates.
        if app.preferences.menuBarFigure == .memory, app.hasMemory { await readMemory() }
        if !clientGone, !visible { await readVitals(trash: false) }
    }

    /// The panel opened: read now, then every two seconds.
    public func panelAppeared() {
        // Opening the panel again drops a line that was left over (a refusal, a failure).
        if !visible, !freeing, let r = freeResult {
            if case .done = r {} else { freeResult = nil }
        }
        visible = true
        guard loop == nil else { return }
        loop = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                await self.refresh()
                do { try await self.ticker.sleep(Self.refreshEvery) } catch { return }
            }
        }
    }

    /// The panel closed: no more requests.
    public func panelDisappeared() {
        visible = false
        lastTrashAsk = nil
        loop?.cancel()
        loop = nil
    }

    /// One reading. Never two at once, never while the panel is shut or a
    /// Free Up is on its way.
    public func refresh() async {
        guard visible, system.isAwake, !readInFlight, !freeing, app.state == .ready, app.hasMemory, !clientGone else { return }
        readInFlight = true
        defer { readInFlight = false }
        await readMemory()
        // A cancelled read belongs to a closed panel, even when the panel is open again: it must not use up
        // the Trash request of the new one.
        if app.hasVitals, !clientGone, visible, !Task.isCancelled { await readVitals(trash: true) }
        // A fresh count for the "apps are connected" line. The Network screen's own polling is enough when it runs.
        if visible, !clientGone, let n = app.network, !n.isPolling { await n.refreshLive() }
    }

    private func readMemory() async {
        do {
            let call = try await client.memory()
            for try await ev in call.events {
                switch ev {
                case .memory(let m):
                    reading = m.stats
                    readingAt = now()
                    readFailure = nil
                    tick += 1
                case .error(let e):
                    readFailure = DisplayText.safe(e.message)
                default: break
                }
            }
        } catch {
            if let e = error as? EngineError, case .engineExited = e { clientGone = true }
            else { readFailure = DisplayText.safe("\(error.localizedDescription)") }
            tick += 1
        }
    }

    /// One vitals read. The Trash is asked for on the first read after the panel
    /// opens and then once a minute; between those the last Trash figure stays.
    /// A failure leaves the last figures in place and shows no line.
    private func readVitals(trash: Bool) async {
        let t = now()
        let askTrash = trash && (lastTrashAsk.map { t.timeIntervalSince($0) >= Self.trashEvery } ?? true)
        if askTrash { lastTrashAsk = t }
        do {
            let call = try await client.vitals(trash: askTrash)
            for try await ev in call.events {
                if case .vitals(var v) = ev {
                    if !askTrash, v.trash == nil { v.trash = vitals?.trash }
                    vitals = v
                    vitalsAt = now()
                    vitalsFailed = false
                    tick += 1
                    await alerts?.feed(v)
                } else if case .error = ev {
                    vitalsFailed = true
                    tick += 1
                }
            }
        } catch {
            if let e = error as? EngineError, case .engineExited = e { clientGone = true } else { vitalsFailed = true }
            tick += 1
        }
    }
}
