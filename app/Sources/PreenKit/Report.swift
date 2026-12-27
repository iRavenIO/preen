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
    /// "delete-permanently" for an item the engine deleted for good; empty otherwise.
    public var action: String = ""
    /// "administrator" for an item the helper moved.
    public var by: String = ""
    /// The id of the helper's log line, when it gave one: what a restore names.
    public var record: String = ""
    public var restore: RestoreFacts? = nil
    /// The engine's sentence about the jobs it stopped, on the result of a bundle that did not move.
    public var stoppedText: String = ""

    /// The item is a set of files of the Privacy module.
    public var isFileSet = false
    /// True for a system item.
    public var isSystem: Bool { by == administratorBy }

    /// True for an item deleted for good.
    public var isPermanent: Bool { action == PlanReadyEvent.permanentAction }

    /// The same in a short form for a list that sits under a card that already tells the cause: the sentence of the
    /// reason, with no engine remark after it.
    public var shortReasonText: String {
        if isFileSet { return reasonText }
        if isSystem, state == "failed", ["no-answer", "failed", "no-result"].contains(reason) { return SystemText.couldNotConfirm }
        return ResultText.short(reason: reason, detail: detail)
    }

    /// What the report says about the result: the sentence for the reason,
    /// then the engine's remark. A reason without a sentence is shown as its code.
    public var reasonText: String {
        if isFileSet { return PrivacyText.line(reason: reason, detail: detail) }
        // The helper may have moved the item before it stopped answering: it says so only as far as it knows.
        if isSystem, state == "failed", ["no-answer", "failed", "no-result"].contains(reason) { return SystemText.couldNotConfirm }
        return ResultText.text(reason: reason, detail: detail)
    }
}

/// An item the plan refused, with the engine's reason.
public struct Rejection: Equatable, Sendable {
    public var itemID: String
    public var path: String
    public var title: String
    public var reason: String
    public var detail: String
    /// The item is a set of files of the Privacy module, which has its own words.
    public var isFileSet = false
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
    /// The ids of the items that an app's card covers, so a list below the card gives them a short reason.
    public var appItemIDs: Set<String> { Set(apps.flatMap(\.itemIDs)) }

    /// True when something went wrong that changed the Mac or cost data: an item partly deleted, an app damaged or with
    /// no known end, an app that stayed although some of its files moved, or a run that stopped after it had begun.
    /// A refusal that changed nothing is not one. Only this gives the title its warning look.
    public var costsSomething: Bool {
        if !partlyDeleted.isEmpty || !partlyMoved.isEmpty { return true }
        if error != nil && didAnything { return true }
        if apps.contains(where: { !$0.dryRun && !$0.done && !$0.quiet }) { return true }
        return results.contains { $0.state == "failed" && $0.bytes > 0 }
    }

    /// True when the helper gave no answer for an app: Scan Again is the next step.
    public var hasUnknownApp: Bool { apps.contains { $0.isUnknown } }
    /// A part of `deleted` and `freedBytes`: what was deleted for good.
    public var deletedPermanently = 0
    public var deletedPermanentlyBytes: Int64 = 0
    /// The apps that were asked to quit, and the apps whose permissions and settings were handled.
    public var quits = 0
    public var settings = 0
    /// The engine's line about the run as a whole, shown as a quiet line.
    public var runNote = ""
    /// One quiet line for each open app Preen quit or tried to quit, from the engine's events.
    public var ownerLines: [String] = []
    /// Items that ask first and whose switch the person left off: not cleaned, by choice.
    public var leftByChoice: [Confirmation] = []
    /// The system part of the run on its own, when the plan held system items.
    public var administrator: RootRunPart? = nil
    /// True after a real run of apps: the engine asks for the list of apps to be read again.
    public var rescan = false

    /// What was deleted as a cache or a log, apart from what was deleted for good.
    public var deletedPlain: Int { max(0, deleted - deletedPermanently) }
    public var deletedPlainBytes: Int64 { max(0, freedBytes - deletedPermanentlyBytes) }

    /// A failed item that was partly deleted: some of it is gone for good and cannot be put back.
    /// Only a result with freed bytes counts: the engine says nothing was deleted otherwise.
    public var partlyMoved: [ItemOutcome] {
        results.filter { $0.isFileSet && $0.state == "failed" && PrivacyText.partlyMoved(detail: $0.detail) }
    }
    public var partlyDeleted: [ItemOutcome] { results.filter { $0.state == "failed" && $0.reason == "incomplete" && $0.bytes > 0 } }

    /// An item that failed as incomplete with nothing freed: it was not deleted.
    public var notDeleted: [ItemOutcome] { results.filter { $0.state == "failed" && $0.reason == "incomplete" && $0.bytes <= 0 } }

    /// A line to show as a warning above the results, if any.
    public var warning: String? {
        if cancelledBeforeRun { return "Cancelled before anything ran. Nothing was removed." }
        guard let e = error else { return nil }
        let m = e.message.isEmpty ? "Preen's helper reported an error." : DisplayText.safe(e.message)
        return "The clean stopped early: \(m) The results below are what happened before it stopped."
    }

    /// Per-item results grouped by state, in the order deleted, deleted permanently, trashed, failed.
    /// Items that were left alone are not here: `leftAlone` lists them with the plan's refusals.
    public var resultsByState: [OutcomeGroup] {
        // What was deleted for good is its own group, apart from what is deleted as always.
        ["deleted", "deleted-permanently", "trashed", "failed"].compactMap { s in
            let items: [ItemOutcome] = switch s {
            case "deleted": results.filter { $0.state == "deleted" && !$0.isPermanent }
            case "deleted-permanently": results.filter { $0.state == "deleted" && $0.isPermanent }
            default: results.filter { $0.state == s }
            }
            return items.isEmpty ? nil : OutcomeGroup(state: s, items: items)
        }
    }

    // MARK: What the Done screen says

    /// An item Preen left alone: skipped by the run, or refused by the plan.
    public struct LeftAlone: Equatable, Sendable, Identifiable {
        public var id: String
        public var name: String
        public var path: String
        /// The reason in words. Never a code.
        public var text: String
        public var bytes: Int64
    }

    /// Everything that was left alone, with the reason in words: the items the
    /// run skipped, then the items the plan refused. One list, one section.
    public var leftAlone: [LeftAlone] {
        var out: [LeftAlone] = []
        for c in leftByChoice {
            let name = DisplayText.safe(!c.label.isEmpty ? c.label : (c.title.isEmpty ? (c.path as NSString).lastPathComponent : c.title))
            out.append(LeftAlone(id: "choice:" + c.itemID, name: name, path: DisplayText.safe(c.path),
                                 text: "You left this one off, so it was not cleaned.", bytes: c.size))
        }
        for r in results where r.state == "skipped" {
            let name = DisplayText.safe(r.label.isEmpty ? (r.path as NSString).lastPathComponent : r.label)
            out.append(LeftAlone(id: "run:" + r.itemID, name: name.isEmpty ? DisplayText.safe(r.path) : name, path: DisplayText.safe(r.path),
                                 text: r.reasonText.isEmpty ? ResultText.unknownReason : r.reasonText, bytes: r.bytes))
        }
        for r in rejections {
            let name = DisplayText.safe(r.title.isEmpty ? (r.path as NSString).lastPathComponent : r.title)
            out.append(LeftAlone(id: "plan:" + r.itemID, name: name.isEmpty ? DisplayText.safe(r.path) : name, path: DisplayText.safe(r.path),
                                 text: r.isFileSet ? PrivacyText.line(reason: r.reason, detail: r.detail)
                                     : OverviewText.rejectionText(reason: r.reason, detail: r.detail), bytes: 0))
        }
        return out
    }

    /// How many items were not reached because the person stopped the run.
    public var stoppedCount: Int { results.filter { $0.state == "skipped" && $0.reason == "cancelled" }.count }

    /// The line about items the person's Stop left untouched. Not a problem.
    public var stoppedLine: String? {
        let n = stoppedCount
        guard n > 0 else { return nil }
        return n == 1 ? "You stopped the clean before this item was reached: 1 item was left as it was."
                      : "You stopped the clean before these were reached: \(n) items were left as they were."
    }

    /// How many things went wrong or were left: failed items, and items left alone
    /// for a reason that is more than "it was already gone", "you ignore it" or
    /// "you stopped the run before it was reached".
    public var problemCount: Int {
        let fine: Set<String> = ["gone", "ignored", "cancelled"]
        let skipped = results.filter { $0.state == "skipped" && !fine.contains($0.reason) }.count
        let refused = rejections.filter { !fine.contains($0.reason) }.count
        return failed + skipped + refused
            + (error != nil ? 1 : 0)
    }

    /// True when something was removed or moved to the Trash.
    public var removedAnything: Bool { deleted + trashed > 0 }

    /// True when the run changed something on the Mac: an item deleted or moved
    /// to the Trash, or an item deleted in part (what went cannot be put back).
    public var didAnything: Bool { removedAnything || !partlyDeleted.isEmpty || !partlyMoved.isEmpty }

    /// "1 item failed", and "1 item was left alone". A problem is a failed item;
    /// what Preen left alone is named as that.
    static func failedWords(_ n: Int) -> String { n == 1 ? "1 item failed" : "\(n) items failed" }
    static func leftWords(_ n: Int, dry: Bool) -> String {
        "\(n == 1 ? "1 item" : "\(n) items") \(dry ? "would be" : n == 1 ? "was" : "were") left alone."
    }

    /// The title of the Done screen. It says what happened, and never "All done" over a failure.
    public var title: String {
        let left = problemCount > failed + (error != nil ? 1 : 0) ? leftAlone.count : 0
        if !dryRun {
            if cancelledBeforeRun || !didAnything { return "Nothing was cleaned" }
            if error == nil, failed > 0 { return "\(removedAnything ? "Clean finished" : "Partly cleaned"), \(Self.failedWords(failed))" }
        } else if error == nil, failed > 0 {
            return "Dry run finished, \(Self.failedWords(failed))"
        }
        if error != nil { return dryRun ? "The dry run stopped early" : "The clean stopped early" }
        let base = dryRun ? "Dry run finished" : removedAnything ? "Clean finished" : "Partly cleaned"
        if left > 0 { return "\(base). \(Self.leftWords(left, dry: dryRun))" }
        return dryRun ? base : removedAnything ? "Cleaned" : base
    }

    /// True when the title can carry the green tick: nothing went wrong.
    public var wentWell: Bool { problemCount == 0 && (dryRun || didAnything) }

    /// What the big figure shows: the size freed, else the size that went to the
    /// Trash. Nil when nothing moved, so no "0 bytes" is shown.
    public var heroBytes: Int64? {
        if freedBytes > 0 { return freedBytes }
        if trashedBytes > 0 { return trashedBytes }
        return nil
    }

    /// The words over the big figure.
    public var heroLabel: String {
        if freedBytes > 0 { return dryRun ? "Would free" : "Freed" }
        return dryRun ? "Would go to the Trash" : "In the Trash"
    }

    /// The line about the Trash, when something went there.
    public var trashLine: String? {
        guard trashedBytes > 0 else { return nil }
        let size = SizeText.format(trashedBytes)
        if dryRun { return "\(size) would go to the Trash. The space comes back when you empty the Trash." }
        return "\(size) is in the Trash. Empty the Trash to get this space back."
    }

    /// The line when nothing was removed at all. It keys on the counts, not on
    /// the bytes, and never shows over a partly deleted item.
    public var nothingLine: String? {
        guard !removedAnything, partlyDeleted.isEmpty, partlyMoved.isEmpty else { return nil }
        if dryRun { return "Nothing would be removed." }
        return cancelledBeforeRun ? "Nothing was removed." : "Nothing was removed. See below why."
    }

    /// The line when items were removed that took no space, so there is no figure.
    public var noSpaceLine: String? {
        guard removedAnything, heroBytes == nil else { return nil }
        return dryRun ? "What would be removed takes no space." : "What was removed took no space."
    }
}

public enum GroupState: Equatable, Sendable { case ok, empty, noAccess
    /// A group of system files, and the helper is not ready to scan them.
    case needsHelper
}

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
    /// How many are selected and why the others are not, in plain words.
    /// Empty for a group with no such line (the apps).
    public var statusLine = ""
    /// Text for the tile when the group is not simply ok.
    public var stateText: String? {
        switch state {
        case .ok: nil
        case .empty: "Nothing found"
        case .noAccess: "Needs Full Disk Access"
        case .needsHelper: SystemText.needsHelper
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
