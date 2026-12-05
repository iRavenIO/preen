import Foundation
import Observation

/// The one selection of the Overview's four storage modules. The Overview owns
/// it, and a storage module opened from the Overview reads and writes the same
/// object, so a tick on either screen is the same tick.
@MainActor
@Observable
public final class OverviewSelection {
    public internal(set) var selected: Set<String>
    /// True once the person ticked or unticked something since the Overview's scan began. Ticks the scan set are no
    /// change. The Overview and a module that shares this selection both set it.
    public internal(set) var changedByPerson = false
    /// The groups in which the person ticked or unticked something since the Overview's full scan began. After a scan
    /// of a part again, a new item of such a group stays unticked. `startupKey` stands for the broken startup rows.
    public internal(set) var changedGroups: Set<String> = []
    /// The key in `changedGroups` for the broken startup rows of the Overview.
    nonisolated public static let startupKey = "#startup"
    /// True while the ticks may change: the Overview is on its summary with no
    /// question pending. A module screen opened from the Overview checks it.
    public internal(set) var isOpen: Bool
    public init(_ selected: Set<String> = [], isOpen: Bool = true) { self.selected = selected; self.isOpen = isOpen }
}

/// What the Overview hands to a module screen it opens: the session, the
/// items, the notes, the groups and the time of its scan. Nothing is scanned
/// again.
public struct OverviewSession: Sendable {
    public var id: String
    public var items: [ItemBody]
    public var notes: [NoteBody]
    public var groups: [GroupBody]
    public var free: FreeBody
    public var scannedAt: Date
    /// True when the Overview's scan had no root part. The module that shows it says so, quietly.
    public var scanHadNoRootPart: Bool
    public init(id: String, items: [ItemBody], notes: [NoteBody] = [], groups: [GroupBody] = [],
                free: FreeBody = FreeBody(), scannedAt: Date, scanHadNoRootPart: Bool = false) {
        self.id = id; self.items = items; self.notes = notes; self.groups = groups
        self.free = free; self.scannedAt = scannedAt; self.scanHadNoRootPart = scanHadNoRootPart
    }
}

/// The mode of a module screen that shows the Overview's scan.
public struct OverviewAdoption {
    public var sessionID: String
    public var scannedAt: Date
    /// The Overview's selection, for a storage module. Nil for Applications,
    /// which keeps its own ticks and its own run.
    public var selection: OverviewSelection?
    /// Called with the results of a run of this module. A real run's done
    /// items go back to the Overview, which takes them out of its figures.
    public var onRunResults: (@MainActor ([ItemOutcome], Bool) -> Void)?

    public init(sessionID: String, scannedAt: Date, selection: OverviewSelection? = nil,
                onRunResults: (@MainActor ([ItemOutcome], Bool) -> Void)? = nil) {
        self.sessionID = sessionID; self.scannedAt = scannedAt; self.selection = selection
        self.onRunResults = onRunResults
    }
}

extension ModuleModel {
    /// The four modules the Overview's main button cleans.
    nonisolated public static let overviewStorageModules = ["cleanup", "developer", "virtual-machines", "ai-models"]

    /// True when the module's own clean button works. A storage module opened
    /// from the Overview has none: the Overview's main button cleans, so there
    /// is one selection and one run per session.
    public var hasCleanAction: Bool { adoption?.selection == nil }

    /// True while the screen shows the Overview's scan.
    public var isFromOverview: Bool { adoption != nil }

    /// "From the Overview scan at 10:42", or nil outside the mode.
    public var fromOverviewLine: String? { adoption.map { OverviewText.fromOverview(at: $0.scannedAt) } }

    /// Shows the Overview's scan of this module with no new scan. A module
    /// that is busy with a scan or a run of its own refuses and keeps what it
    /// has. `group` opens that group's review (for Applications: "unused",
    /// "leftovers" or the list). `selection` is the Overview's selection and is
    /// given for a storage module only.
    @discardableResult
    public func adopt(_ s: OverviewSession, selection: OverviewSelection?, group: String? = nil,
                      onRunResults: (@MainActor ([ItemOutcome], Bool) -> Void)? = nil) -> Bool {
        guard !isBusy else { return false }
        generation += 1
        adoption = nil
        reset()
        let mine = s.items.filter { $0.module == id }
        let known = Set(helloGroups.map(\.id))
        let ownGroups = s.groups.filter { g in
            known.isEmpty ? mine.contains { $0.group == g.id } : known.contains(g.id)
        }
        let ruleSet = Set(ownGroups.flatMap { $0.rules } + ownGroups.map(\.id))
        let allRules = Set(s.groups.flatMap { $0.rules } + s.groups.map(\.id))
        // A note belongs to the group whose rule it names. A note that names no group goes to every module.
        let myNotes = s.notes.filter { ruleSet.contains($0.rule) || !allRules.contains($0.rule) }
        session = s.id
        items = mine
        notes = myNotes
        scanGroups = ownGroups
        free = s.free
        scanFinishedAt = s.scannedAt
        let shared = Self.overviewStorageModules.contains(id) ? selection : nil
        scanHadNoRootPart = s.scanHadNoRootPart
        adoption = OverviewAdoption(sessionID: s.id, scannedAt: s.scannedAt, selection: shared, onRunResults: onRunResults)
        if shared == nil {
            ownSelected = Set(mine.filter { $0.preselected && canSelect($0) }.map(\.id))
        }
        state = .results
        if isApplications {
            switch group {
            case "unused": appFilter = .unused
            case "leftovers": appFilter = .leftovers
            default: appFilter = .all
            }
            state = .review(group: group == "leftovers" ? "leftovers" : "installed-apps")
        } else if let group, ownGroups.contains(where: { $0.id == group }) {
            state = .review(group: group)
        }
        return true
    }

    /// Leaves the mode and returns the module to its own Start screen. A module
    /// that is scanning or running stays as it is.
    public func leaveOverview() {
        guard adoption != nil, !isBusy else { return }
        startOver()
    }
}
