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
        if hasFiles { ids.append(Self.filesID) }
        return ModuleNames.layout(available: ids).flatMap(\.ids)
    }

    /// The name of a sidebar row.
    public func screenName(_ id: String) -> String {
        ModuleNames.name(for: id, fallback: modules.first { $0.id == id }?.title ?? id)
    }

    /// Why the sidebar cannot switch screens now, in a sentence, or nil when it can.
    public var switchBlockedReason: String? {
        guard anyBusy else { return nil }
        var running = false, scanning = false
        func note(_ module: ModuleModel) {
            switch module.state {
            case .running: running = true
            case .scanning: scanning = true
            default: break
            }
        }
        modules.forEach(note)
        if let o = overview {
            switch o.state {
            case .running: running = true
            case .scanning: scanning = true
            default: break
            }
        }
        if startup?.isRemovingBroken == true { running = true }
        switch protection?.phase {
        case .running: running = true
        case .scanning: scanning = true
        default: break
        }
        if let f = files {
            switch f.state {
            case .running: running = true
            case .scanning: scanning = true
            default: break
            }
        }
        if running { return "A clean is running. Stop it or wait until it ends to switch screens." }
        if scanning { return "A scan is running. Stop it or wait until it ends to switch screens." }
        return "A question is waiting. Answer it to switch screens."
    }

    /// True when the sidebar may switch screens.
    public var canSwitchScreen: Bool { !anyBusy }

    /// Shows a screen of the sidebar. Nothing happens while the sidebar is blocked.
    @discardableResult
    public func chooseScreen(_ id: String) -> Bool {
        guard canSwitchScreen, sidebarOrder.contains(id) else { return false }
        selectedModuleID = id
        return true
    }

    // MARK: Scan Again

    /// The module the sidebar shows, when it is a module of the engine.
    private var shownModule: ModuleModel? {
        (memorySelected || startupSelected || protectionSelected || networkSelected || overviewSelected) ? nil : selectedModule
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
        if let m = shownModule { return !m.isBusy }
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
