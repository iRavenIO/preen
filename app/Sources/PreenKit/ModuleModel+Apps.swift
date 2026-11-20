import Foundation

/// Choosing apps in the applications module. Everything here only fills the
/// set of item ids that the plan request takes; the engine's plan decides what
/// is accepted. There is no choice for all installed apps at once.
extension ModuleModel {
    /// What the tick of an app says and whether it can be used.
    public struct UninstallTick: Equatable, Sendable {
        public var state: TickState
        public var enabled: Bool
        /// Why the tick is off, in words, when it is.
        public var reason: String?
        /// True when the app is open and the tick may be used because Preen
        /// will ask it to quit first.
        public var opensFirst = false
    }

    /// True when the app is open now: the engine blocks its bundle for that reason.
    public func isRunning(_ row: AppRow) -> Bool { row.bundle?.blocked == "owner-running" }

    /// True for a part of an app that is open when the app is ticked for an uninstall
    /// that will ask it to quit first: the part is then moved with the app.
    public func asksAppToQuitFirst(_ item: ItemBody) -> Bool {
        guard supportsQuitToUninstall, item.blocked == "owner-running", !item.appKey.isEmpty,
              let row = appRows.first(where: { $0.id == item.appKey }), let b = row.bundle else { return false }
        return selected.contains(b.id)
    }

    /// What the row of an app that is open says when it may be ticked.
    public static let opensFirstNote = "Open now. Preen will ask it to quit first."

    /// The installed apps of the scan, one row each.
    public var appRows: [AppRow] { derivedLists.apps(items).rows }

    /// Parts that belong to no listed app.
    public var unplacedParts: [ItemBody] { derivedLists.apps(items).unplaced }

    /// The lines of the list under the current filter and sort.
    public var appEntries: [AppEntry] {
        derivedLists.entries(items, filter: appFilter, sort: appSort, now: now())
    }

    /// What the apps screen shows under the filter, the sort and the search
    /// text: made once for those inputs, not on every redraw.
    public var appListing: AppListing {
        derivedLists.listing(items, filter: appFilter, sort: appSort, query: appQuery, now: now())
    }

    /// The default parts of an app: the ones the engine ticks with it. A part
    /// that several apps claim is never one.
    public func defaultParts(of row: AppRow) -> [ItemBody] {
        row.parts.filter { $0.appKey == row.id && ($0.appDefault || ($0.isSystem && row.administrator != nil)) }
    }

    /// The parts a reset takes: the person's own, never the helper's. A reset leaves the app, and the helper moves
    /// parts only together with the app.
    public func resetParts(of row: AppRow) -> [ItemBody] { defaultParts(of: row).filter { !$0.isSystem } }

    /// The tick that uninstalls an app. It is usable only when the engine marks
    /// the bundle as ticked with its app, and nothing of the app that would be
    /// ticked with it is blocked: an app is not moved while something of it
    /// runs.
    public func uninstallTick(_ row: AppRow) -> UninstallTick {
        let on = row.bundle.map { selected.contains($0.id) } ?? false
        let state: TickState = on ? .on : .off
        // An app that is open can be ticked when the engine can ask it to quit.
        // The plan still decides: it may refuse, and then says why.
        if supportsQuitToUninstall, isRunning(row), let b = row.bundle, !b.partial, b.risk != "never-auto" {
            if let held = defaultParts(of: row).first(where: { !canSelect($0) && $0.blocked != "owner-running" }) {
                let why = unselectableReason(held) ?? "Cannot be cleaned right now"
                return UninstallTick(state: state, enabled: false,
                                     reason: "\(AppText.part(held.part)): \(why). The app stays until it can be moved with its data")
            }
            return UninstallTick(state: state, enabled: true, reason: Self.opensFirstNote, opensFirst: true)
        }
        if let why = AppText.uninstallBlocked(bundle: row.bundle, helperReady: helperReady) {
            return UninstallTick(state: state, enabled: false, reason: why)
        }
        if let held = defaultParts(of: row).first(where: { !canSelect($0) }) {
            let why = unselectableReason(held) ?? "Cannot be cleaned right now"
            return UninstallTick(state: state, enabled: false,
                                 reason: "\(AppText.part(held.part)): \(why). The app stays until it can be moved with its data")
        }
        return UninstallTick(state: state, enabled: true,
                             reason: row.bundle?.viaFinder == true ? AppText.viaFinderNote : nil)
    }

    /// True when the app is chosen for a reset: some of its parts are ticked
    /// and its bundle is not.
    public func isReset(_ row: AppRow) -> Bool {
        guard let b = row.bundle, !selected.contains(b.id) else { return false }
        return row.parts.contains { $0.appKey == row.id && selected.contains($0.id) }
    }

    /// True when a reset has something to tick: a default part that can be ticked.
    public func canReset(_ row: AppRow) -> Bool {
        resetParts(of: row).contains { canSelect($0) }
    }

    /// How many items of the app are ticked, the app itself included.
    public func selectedCount(of row: AppRow) -> Int {
        row.items.filter { ($0.appKey == row.id) && selected.contains($0.id) }.count
    }

    /// How many apps are chosen for an uninstall, and how many for a reset.
    public var appChoices: (uninstall: Int, reset: Int) {
        let rows = appRows
        return (rows.filter { r in r.bundle.map { selected.contains($0.id) } ?? false }.count, rows.filter(isReset).count)
    }

    /// The text of the main button of the apps list: what it does, and not more.
    /// With Delete Permanently on it still says Clean: the question says what is deleted.
    public var appActionLabel: String {
        let size = selectedCount == 0 ? "" : " " + SizeText.format(selectedSize)
        if dryRun { return "Dry Run" + size }
        if choosesPermanent { return "Clean" + size }
        let c = appChoices
        func apps(_ n: Int) -> String { n == 1 ? "1 App" : "\(n) Apps" }
        switch (c.uninstall, c.reset) {
        case (let u, 0) where u > 0: return "Uninstall \(apps(u))"
        case (0, let r) where r > 0: return "Reset \(apps(r))"
        default: return "Clean" + size
        }
    }

    /// Ticks or unticks an app for uninstall: its bundle and its default
    /// parts, as `--app` does. Unticking clears everything ticked for the app.
    public func toggleUninstall(_ row: AppRow) {
        guard selectionOpen, let b = row.bundle else { return }
        notePersonChangedTick()
        if selected.contains(b.id) { clear(row); return }
        guard uninstallTick(row).enabled else { return }
        selected.insert(b.id)
        for p in defaultParts(of: row) { selected.insert(p.id) }
    }

    /// Chooses a reset of the app, or takes the choice back: the default parts
    /// without the bundle.
    public func toggleReset(_ row: AppRow) {
        guard selectionOpen else { return }
        notePersonChangedTick()
        if isReset(row) { clear(row); return }
        guard canReset(row) else { return }
        applyReset(row)
    }

    func applyReset(appKey: String) {
        guard let row = appRows.first(where: { $0.id == appKey }) else { return }
        applyReset(row)
    }

    private func applyReset(_ row: AppRow) {
        if let b = row.bundle { selected.remove(b.id); confirmed[b.id] = nil }
        for p in resetParts(of: row) where canSelect(p) { selected.insert(p.id) }
    }

    private func clear(_ row: AppRow) {
        for i in row.items { selected.remove(i.id); confirmed[i.id] = nil }
    }
}
