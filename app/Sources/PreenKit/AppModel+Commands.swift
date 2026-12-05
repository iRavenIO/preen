import Foundation

/// What the menu commands and the sidebar ask of the window's model: which
/// screens there are and in what order, why switching is blocked, and what
/// Scan Again, Stop, Find and Select do on the screen that is shown. The
/// commands only call what the screens already call; each is off when the
/// screen could not do it.
extension AppModel {
    /// The sidebar's rows from top to bottom, as ids.
    public var sidebarOrder: [String] {
        var ids = modules.map(\.id)
        if hasOverview { ids.append(Self.overviewID) }
        if hasMemory { ids.append(Self.memoryID) }
        if hasStartup { ids.append(Self.startupID) }
        if hasProtection { ids.append(Self.protectionID) }
        if hasNetwork { ids.append(Self.networkID) }
        if hasFirewall { ids.append(Self.firewallID) }
        if hasFiles { ids.append(Self.filesID) }
        return ModuleNames.layout(available: ids).flatMap(\.ids)
    }

    /// The name of a sidebar row.
    public func screenName(_ id: String) -> String {
        ModuleNames.name(for: id, fallback: modules.first { $0.id == id }?.title ?? id)
    }

    /// True while a clean (a change to the Mac) is running on any screen: a module, the Overview, Startup's batch or
    /// one change, Files, Protection, or a Restore of the helper.
    private var cleanRunning: Bool {
        if modules.contains(where: { if case .running = $0.state { true } else { false } }) { return true }
        if let o = overview, case .running = o.state { return true }
        if let su = startup {
            switch su.activity {
            case .changing, .removingBroken, .resetting: return true
            case .idle, .reading: break
            }
        }
        if let f = files, case .running = f.state { return true }
        switch protection?.phase {
        case .planning, .running: return true
        default: break
        }
        return restores.working != nil
    }

    /// True while a confirmation or a question waits for the person's answer on any screen.
    private var questionWaits: Bool {
        if modules.contains(where: { m in
            switch m.state {
            case .confirmPlan, .confirmPermanent, .confirmRoot: return true
            default: return m.cleanPrompt != nil || !m.pendingConfirmations.isEmpty
            }
        }) { return true }
        if let o = overview, case .confirm = o.state { return true }
        if let su = startup, su.pending != nil || su.batchPending != nil || su.resetPending { return true }
        if let f = files, case .confirm = f.state { return true }
        if protection?.phase == .confirming { return true }
        return restores.question != nil
    }

    /// True while the sidebar and its menu items are blocked: only a clean that is running and a question that waits
    /// block them. A scan never does (design overview, owner's decision of 2026-12-04, rule 1). The menu bar, the
    /// schedules and Free Up keep using `anyBusy`.
    public var switchBlocked: Bool { cleanRunning || questionWaits }

    /// Why the sidebar cannot switch screens now, in a sentence, or nil when it can.
    public var switchBlockedReason: String? {
        guard switchBlocked else { return nil }
        if cleanRunning { return "A clean is running. Stop it or wait until it ends to switch screens." }
        return "A question is waiting. Answer it to switch screens."
    }

    /// True when the sidebar may switch screens.
    public var canSwitchScreen: Bool { !switchBlocked }

    /// True while the screen of this sidebar row scans: its row shows a small spinner. A scan the schedule started
    /// in the background does not count.
    public func screenIsScanning(_ id: String) -> Bool {
        switch id {
        case Self.overviewID:
            if let o = overview, case .scanning = o.state { return true }
            if let o = overview, !o.partScanning.isEmpty { return true }
        case Self.filesID: if let f = files, case .scanning = f.state { return true }
        case Self.protectionID: return protection?.phase == .scanning && protection?.inBackground != true
        case Self.memoryID, Self.startupID, Self.networkID, Self.firewallID: return false
        default: if let m = modules.first(where: { $0.id == id }), case .scanning = m.state { return true }
        }
        return false
    }

    /// Shows a screen of the sidebar. Nothing happens while the sidebar is blocked. A module or Startup at its
    /// Start page takes the Overview's finished scan, as the Overview's card does.
    @discardableResult
    public func chooseScreen(_ id: String) -> Bool {
        guard canSwitchScreen, sidebarOrder.contains(id) else { return false }
        selectedModuleID = id
        adoptOverviewResult(into: id)
        return true
    }

    /// Gives a screen the Overview's finished scan with no new scan (rules 11 and 12): only while the Overview shows
    /// its summary, the screen's step of that scan is done, and the screen is at its Start page (a module with no
    /// result of its own and nothing going; Startup with no list of its own read). Otherwise nothing changes and
    /// nothing is said. Memory, Large Files, Protection and Network never take it here.
    func adoptOverviewResult(into id: String) {
        guard let o = overview, case .summary = o.state, let session = o.moduleSession,
              o.startSteps.contains(where: { $0.id == id }),
              o.steps.first(where: { $0.id == id })?.state == .done else { return }
        switch id {
        case Self.memoryID, Self.overviewID: return
        case Self.startupID:
            guard let su = startup, let list = o.startupList, su.canTakeOverviewList(scannedAt: session.scannedAt) else { return }
            su.adopt(snapshot: list, at: session.scannedAt)
        default:
            guard let m = modules.first(where: { $0.id == id }), m.state == .start, !m.isBusy else { return }
            let shared: OverviewSelection? = ModuleModel.overviewStorageModules.contains(id) ? o.selection : nil
            m.adopt(session, selection: shared) { [weak o] outcomes, dry in
                o?.applyModuleResults(outcomes, dryRun: dry, module: id)
            }
        }
    }

    /// The Overview's scan ended in its summary: the screens that show its result take the new session, and the
    /// screen shown, when it is at its Start page, takes it at once.
    func overviewScanEnded() {
        readoptOverviewResult()
        guard let id = selectedModuleID, id != Self.overviewID else { return }
        adoptOverviewResult(into: id)
    }

    /// After a scan of a part again the Overview holds a new session: every module that shows the Overview's result,
    /// with no question open and nothing going, takes it, on the page it was on, with its ticks where the items are
    /// still there. Startup does when it shows the Overview's list. A module on its Done page is left alone; it takes
    /// the result when the person leaves that page.
    func readoptOverviewResult() {
        guard let o = overview, case .summary = o.state, let session = o.moduleSession else { return }
        for m in modules where m.isFromOverview && !m.isBusy && m.adoption?.sessionID != session.id {
            let group: String?
            switch m.state {
            case .results: group = nil
            case .review(let g):
                if m.isApplications {
                    group = m.appFilter == .unused ? "unused" : (m.appFilter == .leftovers ? "leftovers" : nil)
                } else {
                    group = g
                }
            default: continue
            }
            let id = m.id
            let shared: OverviewSelection? = ModuleModel.overviewStorageModules.contains(id) ? o.selection : nil
            let oldTicks = m.ownSelected, oldIDs = Set(m.items.map(\.id))
            m.adopt(session, selection: shared, group: group) { [weak o] outcomes, dry in
                o?.applyModuleResults(outcomes, dryRun: dry, module: id)
            }
            if shared == nil {
                let now = Set(m.items.map(\.id))
                m.ownSelected = m.ownSelected.subtracting(oldIDs).union(oldTicks.intersection(now))
            }
        }
        if let su = startup, su.showsOverviewList, let list = o.startupList {
            su.adopt(snapshot: list, at: session.scannedAt, openOnBroken: su.filter == .broken)
        }
    }

    // MARK: Scan Again

    /// The module the sidebar shows, when it is a module of the engine.
    private var shownModule: ModuleModel? {
        (memorySelected || startupSelected || protectionSelected || networkSelected || firewallSelected
         || overviewSelected) ? nil : selectedModule
    }

    /// True when Scan Again can act on the screen that is shown.
    public var canScanAgain: Bool {
        guard state == .ready, accessScreen == .none else { return false }
        if overviewSelected, let o = overview {
            switch o.state {
            case .start, .summary, .done, .needsNewScan, .failed: return true
            default: return false
            }
        }
        if filesSelected, let f = files {
            switch f.state {
            case .start: return f.canScan
            case .list, .done, .needsNewScan, .failed, .interrupted: return true
            default: return false
            }
        }
        if memorySelected { return memory?.refreshAllowed == true }
        if startupSelected, let su = startup {
            return !su.busy && su.pending == nil && su.batchPending == nil && su.engineGone == nil
        }
        if let m = shownModule { return !m.isBusy && !m.fullScanRuns }
        return false
    }

    /// Scans the shown screen again: a module or the Overview starts over and
    /// scans, Startup and Memory read again.
    public func scanAgain() async {
        guard canScanAgain else { return }
        if overviewSelected, let o = overview {
            o.startOver()
            await o.scan()
        } else if filesSelected, let f = files {
            // A folder is kept: Scan Again looks in it once more.
            if f.state != .start { f.startOver() }
            await f.scan()
        } else if memorySelected, let mem = memory {
            await mem.refresh()
        } else if startupSelected, let su = startup {
            await su.load()
        } else if let m = shownModule {
            m.startOver()
            await m.scan()
        }
    }

    // MARK: Stop

    /// True when a scan or a run is going on the screen that is shown.
    public var canStop: Bool {
        if overviewSelected, let o = overview {
            switch o.state {
            case .scanning, .running: return !o.isStopping
            default: return false
            }
        }
        if startupSelected, let su = startup { return su.isRemovingBroken }
        if protectionSelected, let p = protection { return p.phase == .scanning }
        if filesSelected, let f = files {
            switch f.state {
            case .scanning, .running: return !f.isStopping
            default: return false
            }
        }
        if let m = shownModule {
            switch m.state {
            case .scanning, .running: return !m.isStopping
            default: return false
            }
        }
        return false
    }

    /// Stops the scan or the run of the shown screen; a run stops after its current item.
    public func stopCurrent() async {
        guard canStop else { return }
        if overviewSelected, let o = overview { await o.cancel() }
        else if startupSelected, let su = startup { su.stopBatch() }
        else if protectionSelected, let p = protection { await p.stop() }
        else if filesSelected, let f = files { await f.cancel() }
        else if let m = shownModule { await m.cancel() }
    }

    // MARK: Find

    /// True when the screen that is shown has a search field in view.
    public var canFind: Bool {
        guard state == .ready else { return false }
        if startupSelected, let su = startup {
            return su.snapshot != nil && su.pending == nil && su.batchPending == nil
        }
        if let m = shownModule, case .review = m.state { return m.cleanPrompt == nil && m.pendingConfirmations.isEmpty }
        return false
    }

    /// Asks the search field of the shown screen to take focus.
    public func requestFind() { if canFind { bumpFind() } }

    // MARK: Select All and Select None

    private func reviewGroup(of m: ModuleModel) -> String? {
        if case .review(let g) = m.state, !m.isApplications, m.selectionOpen { return g }
        return nil
    }

    /// True when Select All has something to tick on the shown list.
    public var canSelectAll: Bool {
        if overviewSelected, let o = overview, case .summary = o.state {
            return !o.readyItems.isEmpty && o.readyTick != .on
        }
        if let m = shownModule, let g = reviewGroup(of: m) { return m.tick(forGroup: g) != .on }
        return false
    }

    /// True when Select None has something to untick on the shown list.
    public var canSelectNone: Bool {
        if overviewSelected, let o = overview, case .summary = o.state {
            return !o.readyItems.isEmpty && o.readyTick != .off
        }
        if let m = shownModule, let g = reviewGroup(of: m) { return m.tick(forGroup: g) != .off }
        return false
    }

    public func selectAll() {
        guard canSelectAll else { return }
        if overviewSelected, let o = overview { o.toggleReady(); return }
        if let m = shownModule, let g = reviewGroup(of: m) { m.toggleGroup(g) }
    }

    public func selectNone() {
        guard canSelectNone else { return }
        if overviewSelected, let o = overview {
            // A group tick that is mixed takes everything first, then clears it.
            if o.readyTick == .mixed { o.toggleReady() }
            if o.readyTick == .on { o.toggleReady() }
            return
        }
        if let m = shownModule, let g = reviewGroup(of: m) {
            if m.tick(forGroup: g) == .mixed { m.toggleGroup(g) }
            if m.tick(forGroup: g) == .on { m.toggleGroup(g) }
        }
    }
}
