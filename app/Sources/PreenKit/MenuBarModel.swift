import Foundation
import Observation

/// Where a button of the menu bar panel leads.
public enum MenuTarget: Equatable, Sendable {
    case overview, memory, cleanup, settings
    /// The Trash row. It opens Cleanup; the Trash group is not singled out yet.
    case trash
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
    /// How often the Trash is measured again while the panel is open.
    public static let trashEvery: TimeInterval = 60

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
    private var freeing = false
    private var freeResult: MenuFree?
    @ObservationIgnored private var freeAt: Date?

    @ObservationIgnored private let app: AppModel
    @ObservationIgnored private let client: any EngineService
    @ObservationIgnored private let ticker: any MemoryTicker
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private var loop: Task<Void, Never>?
    @ObservationIgnored private var expiry: Task<Void, Never>?
    @ObservationIgnored private var readInFlight = false

    public init(app: AppModel, client: any EngineService, ticker: any MemoryTicker = SystemTicker(),
                now: @escaping @Sendable () -> Date = { Date() }) {
        self.app = app; self.client = client; self.ticker = ticker; self.now = now
    }

    // MARK: The item

    /// What the item in the menu bar shows: Preen's own mark, or the warning
    /// symbol while the helper has stopped.
    public var statusIcon: MenuStatusIcon {
        if case .stopped = engine { return .warning(symbol: "exclamationmark.triangle") }
        return .brand
    }

    /// True while the item is on offer. The setting is the person's.
    public var shown: Bool { app.preferences.showInMenuBar }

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

    /// The free space, as the last Overview scan read it. The engine has no
    /// request for free space alone yet, so before a scan there is no figure.
    public var disk: MenuDiskLine {
        guard let o = app.overview, o.scanFinishedAt != nil else {
            return MenuDiskLine(headline: MenuBarText.diskUnknown, detail: nil, known: false)
        }
        let detail = [MenuBarText.purgeable(raw: o.free.raw, withPurgeable: o.free.withPurgeable), MenuBarText.diskAsOf]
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
                                                                 minutesLeft: b.minutesLeft, condition: b.condition),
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
        return MenuNetworkLine(headline: MenuBarText.network(inBps: n.inBps, outBps: n.outBps))
    }

    // MARK: Alerts

    /// The quiet lines under the header while an alert's condition holds: threats first, then disk, then memory.
    public var alertLines: [String] {
        guard let on = alerts?.conditionsOn else { return [] }
        var lines: [String] = []
        if on.contains(.threatFound) { lines.append(MenuBarText.alertThreatFound) }
        if on.contains(.lowDisk) { lines.append(MenuBarText.alertLowDisk) }
        if on.contains(.memoryPressure) { lines.append(MenuBarText.alertMemoryPressure) }
        return lines
    }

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
        switch target {
        case .overview: app.chooseScreen(AppModel.overviewID)
        case .memory: app.chooseScreen(AppModel.memoryID)
        case .cleanup, .trash: if !app.chooseScreen("cleanup") { app.chooseScreen(AppModel.overviewID) }
        case .settings: break
        }
    }

    /// True when Full Scan is offered: the helper runs and offers the Overview.
    public var canFullScan: Bool { engine == .ready && app.hasOverview }

    /// Full Scan: shows the Overview and starts its scan. A scan removes
    /// nothing. While a scan or a run is going it only shows the Overview.
    public func fullScan() async {
        choose(.overview)
        guard let o = app.overview, !app.anyBusy, engine == .ready else { return }
        await o.scan()
    }

    /// The scheduled Cleanup size check: the Overview's scan, without showing it. It measures only, makes
    /// no plan and opens no window; the panel's "Last scan" row shows the result. False (put off) while a
    /// main window is open, the engine is not ready, there is no Overview, or something else is busy.
    public func scheduledSizeCheck(windowOpen: Bool) async -> Bool {
        guard !windowOpen, engine == .ready, let o = app.overview, !app.anyBusy else { return false }
        await o.scan()
        return true
    }

    // MARK: Reading while the panel is open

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
        guard visible, !readInFlight, !freeing, app.state == .ready, app.hasMemory, !clientGone else { return }
        readInFlight = true
        defer { readInFlight = false }
        await readMemory()
        if app.hasVitals, !clientGone, visible { await readVitals() }
    }

    private func readMemory() async {
        do {
            let call = try await client.memory()
            for try await ev in call.events {
                switch ev {
                case .memory(let m):
                    reading = m.stats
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
    private func readVitals() async {
        let t = now()
        let askTrash = lastTrashAsk.map { t.timeIntervalSince($0) >= Self.trashEvery } ?? true
        if askTrash { lastTrashAsk = t }
        do {
            let call = try await client.vitals(trash: askTrash)
            for try await ev in call.events {
                if case .vitals(var v) = ev {
                    if !askTrash, v.trash == nil { v.trash = vitals?.trash }
                    vitals = v
                    tick += 1
                    await alerts?.feed(v)
                }
            }
        } catch {
            if let e = error as? EngineError, case .engineExited = e { clientGone = true; tick += 1 }
        }
    }
}
