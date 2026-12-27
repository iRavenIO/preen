import Foundation

/// The words and the small rules for an open app that Preen quits, cleans and opens again.
/// The window never quits or opens an app: the engine does it inside the run.
public enum OwnerQuitText {
    /// The wire name of the block.
    static let ownerRunning = "owner-running"

    /// True for an item whose open owner Preen can quit and open again. Such an item may be ticked by the person.
    public static func isQuittable(_ item: ItemBody) -> Bool {
        item.blocked == ownerRunning && item.ownerQuittable && item.ownerKind == "app"
    }

    /// One open app: its bundle id and the name the person reads.
    public struct Owner: Equatable, Sendable {
        public var id: String
        public var name: String
    }

    /// The open apps of the items that can be quit, each once, in order of first appearance.
    public static func owners(in items: [ItemBody]) -> [Owner] {
        var seen = Set<String>(), out: [Owner] = []
        for i in items where isQuittable(i) && !i.ownerID.isEmpty && seen.insert(i.ownerID).inserted {
            out.append(Owner(id: i.ownerID, name: i.blockedBy.isEmpty ? i.ownerID : i.blockedBy))
        }
        return out
    }

    /// The `quit_owners` list of a plan: the bundle ids of `owners(in:)`.
    public static func quitList(for items: [ItemBody]) -> [String] { owners(in: items).map(\.id) }

    // MARK: Row lines

    /// What a row says about its open owner. Nil when the item is not blocked by a running owner.
    public static func rowLine(_ item: ItemBody) -> String? {
        guard item.blocked == ownerRunning else { return nil }
        if isQuittable(item) { return "Open now. Preen will quit it, clean, and open it again." }
        let name = item.blockedBy.isEmpty ? "Its app" : DisplayText.safe(item.blockedBy)
        switch item.ownerKind {
        case "app": return "\(name) is open. Quit it to clean this."
        case "path": return "\(name) is running. Stop it to clean this."
        case "background": return "\(name) is running in the background. Quit it to clean this."
        case "self": return "Preen uses this while it runs."
        default: return "\(name) is open. Quit it to clean this."
        }
    }

    // MARK: Confirmation

    /// "A", "A and B", "A, B and C".
    public static func joined(_ names: [String]) -> String {
        let names = names.map { DisplayText.safe($0) }
        switch names.count {
        case 0: return ""
        case 1: return names[0]
        case 2: return "\(names[0]) and \(names[1])"
        default: return names.dropLast().joined(separator: ", ") + " and " + names[names.count - 1]
        }
    }

    public static let keepsItems = "An app that does not quit, for example because it asks you to save, keeps its items."

    /// The lines the confirmation adds after its other facts. Empty with no owner.
    public static func confirmationLines(names: [String]) -> [String] {
        guard !names.isEmpty else { return [] }
        let list = joined(names)
        let first = names.count == 1
            ? "\(list) is open. Preen will quit it, clean, and open it again."
            : "\(list) are open. Preen will quit them, clean, and open them again."
        return [first, keepsItems]
    }

    // MARK: Run

    /// The first progress line of a run that quits apps.
    public static func quittingLine(names: [String]) -> String { "Quitting \(joined(names))…" }

    /// The report line of one owner. Nil when it needs none. `quit` is the state of its `owner_quit` event, `reopen`
    /// the state of its `owner_reopen` event, when there was one.
    public static func reportLine(name: String, quit: String?, reopen: String?) -> String? {
        let name = DisplayText.safe(name)
        switch quit {
        case "quit":
            switch reopen {
            case "opened": return "Preen quit \(name) and opened it again."
            case "failed": return "Preen could not open \(name) again. Open it yourself."
            default: return "Preen could not open \(name) again. Open it yourself."
            }
        case "still-open" where reopen == "opened": return "Preen quit \(name) and opened it again."
        case "still-open" where reopen == "failed": return "Preen could not open \(name) again. Open it yourself."
        case "still-open", "not-sent": return "\(name) did not quit, so its items were left alone."
        case "would-quit": return "\(name) would be quit and opened again."
        default: return nil
        }
    }

    /// The line for items that were left because a part of the app was still running.
    public static func leftAloneLine(name: String) -> String {
        "Some items of \(DisplayText.safe(name)) were left alone because a part of it was still running."
    }

    /// The report lines of one owner: `reportLine`, and for an app that quit and was opened again while a part of it
    /// still ran, the line that says its items were left.
    public static func reportLines(name: String, quit: String?, reopen: String?) -> [String] {
        guard let first = reportLine(name: name, quit: quit, reopen: reopen) else { return [] }
        if quit == "still-open", reopen == "opened" || reopen == "failed" { return [first, leftAloneLine(name: name)] }
        return [first]
    }
}
