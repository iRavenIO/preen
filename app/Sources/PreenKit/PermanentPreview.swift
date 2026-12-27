import Foundation

/// One accepted item of a plan, with what the plan does to it.
public struct PermanentRow: Equatable, Sendable, Identifiable {
    public enum Kind: String, Sendable { case forGood, trash, deleted, emptied, command }
    public var id: String
    public var path: String
    public var name: String
    public var bytes: Int64
    public var kind: Kind
}

/// What the person reads before a real permanent run of a module that lists
/// paths. It is built from `plan_ready`: the counts are the engine's, never
/// added up from the rows. The rows only list what the plan accepted.
public struct PermanentPreview: Equatable, Sendable {
    /// The items deleted because of the choice, and their size.
    public var count: Int
    public var bytes: Int64
    /// Everything the run takes away for good: those items, what is deleted in
    /// every clean (caches, the Trash that is emptied) and what a tool removes.
    /// The yes is for these numbers.
    public var lostCount: Int { count + plainCount + commandCount }
    public var lostBytes: Int64 { bytes + plainBytes + commandBytes }
    /// The items already in the Trash that this run empties.
    public var emptiedCount: Int
    /// What still goes to the Trash in the same run.
    public var trashCount: Int
    public var trashBytes: Int64
    /// What is deleted as always (caches, logs) and what a tool removes.
    public var plainCount: Int
    public var plainBytes: Int64
    public var commandCount: Int
    public var commandBytes: Int64
    public var rows: [PermanentRow]
    /// The words of the normal question for the kinds that are deleted as always:
    /// caches (deleted), the Trash group (emptied) and a tool's command.
    public var kindLines: [String]
    /// What the plan left out, with the reason in words.
    public var left: [StayPart]

    public init(plan: PlanReadyEvent, items byID: [String: ItemBody]) {
        count = plan.permanentItems; bytes = plan.permanentBytes
        trashCount = plan.trashCount; trashBytes = plan.trashBytes
        func total(_ a: String) -> PlanTotal? { plan.totals.first { $0.action == a } }
        plainCount = total("delete")?.items ?? 0; plainBytes = total("delete")?.bytes ?? 0
        commandCount = total("command")?.items ?? 0; commandBytes = total("command")?.bytes ?? 0
        var out: [PermanentRow] = []
        for a in plan.accepted {
            let it = byID[a.item]
            let kind: PermanentRow.Kind = switch a.action {
            case PlanReadyEvent.permanentAction: .forGood
            case "delete": it?.group == "trash" ? .emptied : .deleted
            case "command": .command
            default: .trash
            }
            out.append(PermanentRow(id: a.item, path: it?.path ?? "", name: it?.displayName ?? a.item,
                                    bytes: it?.sizeOnDisk ?? 0, kind: kind))
        }
        let others = plan.accepted.filter { $0.action == "delete" || $0.action == "command" }.compactMap { byID[$0.item] }
        emptiedCount = plan.accepted.filter { $0.action == "delete" && byID[$0.item]?.group == "trash" }.count
        kindLines = CleanPrompt(items: others).kindLines
        let order: [PermanentRow.Kind: Int] = [.forGood: 0, .trash: 1, .emptied: 2, .deleted: 2, .command: 3]
        rows = out.sorted { a, b in
            let x = order[a.kind] ?? 9, y = order[b.kind] ?? 9
            return x != y ? x < y : a.path < b.path
        }
        left = plan.rejected.map { r in
            let it = byID[r.item]
            return StayPart(id: r.item, part: it?.displayName ?? r.item, path: it?.path ?? "", reason: r.reason,
                            text: AppPlan.reasonText(r.reason, detail: r.detail, isBundle: it?.part == "bundle"))
        }.sorted { $0.path < $1.path }
    }

    static func items(_ n: Int) -> String { n == 1 ? "1 item" : "\(n) items" }

    /// "Delete 12 items (6.23 GB) permanently?" The number is everything that
    /// is lost; an emptied Trash is named beside the items.
    public var title: String {
        if lostCount == 0 { return "Nothing here is deleted permanently" }
        let size = SizeText.format(lostBytes)
        if emptiedCount == 0 { return "Delete \(Self.items(lostCount)) (\(size)) permanently?" }
        let others = lostCount - emptiedCount
        let what = others > 0 ? "\(Self.items(others)) and what is in the Trash" : "what is in the Trash"
        return "Delete \(what) (\(size)) permanently?"
    }

    /// The warning that stands under the title; empty when nothing is lost.
    public var warning: String { lostCount == 0 ? "" : "This cannot be undone. The Trash keeps no copy." }

    /// The label of the button that goes on.
    public var buttonLabel: String {
        lostCount == 0 ? "Clean" : "Delete \(SizeText.format(lostBytes)) Permanently"
    }

    /// What is lost, one sentence for each part.
    public var lostLines: [String] {
        var out: [String] = []
        if count > 0 && lostCount > count {
            out.append("\(Self.items(count)) (\(SizeText.format(bytes))) \(count == 1 ? "is" : "are") deleted because Delete Permanently is on.")
        }
        out.append(contentsOf: kindLines)
        return out
    }

    /// What the same run still moves to the Trash, or nil.
    public var trashLine: String? {
        trashCount > 0 ? "These still go to the Trash: \(Self.items(trashCount)), \(SizeText.format(trashBytes))." : nil
    }

    /// The sentences under the warning, in the order they are read.
    public var lines: [String] {
        var out: [String] = []
        if lostCount == 0 { out.append("Nothing is deleted permanently. Everything goes to the Trash or is removed as it always is.") }
        out.append(contentsOf: lostLines)
        if let trashLine { out.append(trashLine) }
        return out
    }
}
