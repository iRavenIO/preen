import Foundation

/// One item's end state from a run.
public struct ItemOutcome: Equatable, Sendable {
    public var itemID: String
    public var path: String
    /// "deleted", "trashed", "skipped" or "failed".
    public var state: String
    public var reason: String
    public var bytes: Int64
    public var trashedTo: String
    /// The engine's remark for a command item, such as "exit status 1; the item is still there".
    public var detail: String = ""
    /// The name of the listed thing the item stands for, when it has one.
    public var label: String = ""

    /// What the report says about the result: the sentence for the reason,
    /// then the engine's remark. A reason without a sentence is shown as its code.
    public var reasonText: String { ResultText.text(reason: reason, detail: detail) }
}

/// An item the plan refused, with the engine's reason.
public struct Rejection: Equatable, Sendable {
    public var itemID: String
    public var path: String
    public var title: String
    public var reason: String
    public var detail: String
}

public struct OutcomeGroup: Equatable, Sendable {
    public var state: String
    public var items: [ItemOutcome]
}

/// What the Done screen shows.
public struct DoneReport: Equatable, Sendable {
    public var deleted: Int
    public var trashed: Int
    public var skipped: Int
    public var failed: Int
    public var freedBytes: Int64
    public var trashedBytes: Int64
    public var dryRun: Bool
    public var results: [ItemOutcome]
    public var rejections: [Rejection]
    /// Before a real run: what the engine measured, else the scan's free space.
    public var freeBefore: FreeBody?
    /// Absent when the engine did not send it, as for a dry run.
    public var freeAfter: FreeBody?
    /// The engine's error when the run stopped after some items. The totals
    /// and results above are what happened up to then.
    public var error: ErrorBody? = nil
    /// Cancel was pressed while the plan was made, so nothing ran.
    public var cancelledBeforeRun = false
    /// What each app of the applications module went through. Empty for a
    /// run with no app in it.
    public var apps: [AppOutcome] = []

    /// A line to show as a warning above the results, if any.
    public var warning: String? {
        if cancelledBeforeRun { return "Cancelled before anything ran. Nothing was removed." }
        guard let e = error else { return nil }
        let m = e.message.isEmpty ? "The engine reported an error (\(e.code))." : e.message
        return "The clean stopped early: \(m) The results above are what happened before it stopped."
    }

    /// Per-item results grouped by state, in the order deleted, trashed, skipped, failed.
    public var resultsByState: [OutcomeGroup] {
        ["deleted", "trashed", "skipped", "failed"].compactMap { s in
            let items = results.filter { $0.state == s }
            return items.isEmpty ? nil : OutcomeGroup(state: s, items: items)
        }
    }
}

public enum GroupState: Equatable, Sendable { case ok, empty, noAccess }

public enum TickState: Equatable, Sendable { case on, off, mixed }

/// One tile of the results screen.
public struct GroupRow: Equatable, Sendable, Identifiable {
    public var id: String
    public var title: String
    public var size: Int64
    public var itemCount: Int
    public var selectedCount: Int
    public var selectedSize: Int64
    public var state: GroupState
    public var tick: TickState
    /// False for a group with no tick of its own (the installed apps).
    public var tickable = true
    /// What the scan said about the group, in plain words: a missing tool, a
    /// failed tool, no folders to search.
    public var notes: [String] = []
    /// Text for the tile when the group is not simply ok.
    public var stateText: String? {
        switch state {
        case .ok: nil
        case .empty: "Nothing to clean"
        case .noAccess: "Needs Full Disk Access"
        }
    }
}

/// A never-auto item waiting for a yes or no.
public struct Confirmation: Equatable, Sendable {
    public var itemID: String
    public var title: String
    public var path: String
    public var size: Int64
    /// The name of the listed thing the item stands for, when it has one.
    public var label: String = ""
    /// "delete", "trash" or "command".
    public var remove: String = ""
    /// The line that will run for a command item, with its tool's name.
    public var commandLine: String? = nil
    /// The tool's id, or "" when the engine did not say.
    public var tool: String = ""
    /// True for an app bundle that only the Finder can move, which asks for an
    /// administrator password.
    public var viaFinder: Bool = false
}
