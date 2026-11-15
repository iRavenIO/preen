import Foundation

/// One accepted item of a plan, with what the plan does to it.
public struct PermanentRow: Equatable, Sendable, Identifiable {
    public enum Kind: String, Sendable { case forGood, trash, deleted, command }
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
    /// The items deleted for good and their size: the count the yes is for.
    public var count: Int
    public var bytes: Int64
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
            case "delete": .deleted
            case "command": .command
            default: .trash
            }
            out.append(PermanentRow(id: a.item, path: it?.path ?? "", name: it?.displayName ?? a.item,
                                    bytes: it?.sizeOnDisk ?? 0, kind: kind))
        }
        let others = plan.accepted.filter { $0.action == "delete" || $0.action == "command" }.compactMap { byID[$0.item] }
        kindLines = CleanPrompt(items: others).kindLines
        let order: [PermanentRow.Kind: Int] = [.forGood: 0, .trash: 1, .deleted: 2, .command: 3]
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

    /// "Delete 12 items (6.23 GB) permanently?"
    public var title: String {
        count == 0 ? "Nothing here is deleted permanently"
                   : "Delete \(Self.items(count)) (\(SizeText.format(bytes))) permanently?"
    }

    /// The warning that stands under the title; empty when nothing is deleted for good.
    public var warning: String { count == 0 ? "" : "This cannot be undone. The Trash keeps no copy." }

    /// The label of the button that goes on.
    public var buttonLabel: String {
        count == 0 ? "Clean" : "Delete \(SizeText.format(bytes)) Permanently"
    }

    /// The sentences under the warning, for each kind that is present.
    public var lines: [String] {
        var out: [String] = []
        if count == 0 { out.append("Nothing is deleted permanently. Everything goes to the Trash or is removed as it always is.") }
        if trashCount > 0 {
            out.append("These still go to the Trash: \(Self.items(trashCount)), \(SizeText.format(trashBytes)).")
        }
        out.append(contentsOf: kindLines)
        return out
    }
}
