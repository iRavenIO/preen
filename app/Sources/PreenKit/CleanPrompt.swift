import Foundation

/// What the person reads before a real clean of a module that lists paths:
/// how many items, how much, and where each kind goes. It is made from the
/// ticked items and says what the engine does for them: an item whose remove
/// method is delete is deleted, trash goes to the Trash, command is removed
/// by its own tool.
public struct CleanPrompt: Equatable, Sendable {
    public struct Part: Equatable, Sendable {
        public var count = 0
        public var bytes: Int64 = 0
    }

    public var deleted = Part()
    /// Items of the Trash group: they are deleted from the Trash itself.
    public var emptied = Part()
    public var trashed = Part()
    public var command = Part()
    /// Items with no remove method the engine knows. The engine refuses them.
    public var refused = Part()

    public init(items: [ItemBody]) {
        for it in items {
            switch it.remove {
            case "command": Self.add(&command, it)
            case "delete":
                if it.group == "trash" { Self.add(&emptied, it) } else { Self.add(&deleted, it) }
            case "trash": Self.add(&trashed, it)
            default: Self.add(&refused, it)
            }
        }
    }

    private static func add(_ part: inout Part, _ it: ItemBody) {
        part.count += 1
        part.bytes += it.sizeOnDisk
    }

    /// What the clean will act on; the refused items are not counted.
    public var count: Int { deleted.count + emptied.count + trashed.count + command.count }
    public var bytes: Int64 { deleted.bytes + emptied.bytes + trashed.bytes + command.bytes }

    /// "Clean 6.23 GB?"
    public var title: String { "Clean \(SizeText.format(bytes))?" }

    /// The label of the button that goes on: "Clean 6.23 GB".
    public var buttonLabel: String { "Clean \(SizeText.format(bytes))" }

    /// "11 items."
    public var summary: String { count == 1 ? "1 item." : "\(count) items." }

    /// One sentence for each kind that is present, then what is left alone.
    public var lines: [String] {
        var out = kindLines
        if refused.count > 0 {
            out.append("Not removed: \(refused.count == 1 ? "1 item" : "\(refused.count) items") the engine refuses.")
        }
        out.append("An item whose app is running, or that changed since the scan, is left alone.")
        return out
    }

    /// The sentences for the kinds that are deleted, emptied from the Trash, moved to
    /// the Trash or removed by a tool. Used by the permanent confirmation too.
    public var kindLines: [String] {
        var out: [String] = []
        if deleted.count > 0 {
            out.append("Deleted: \(Self.items(deleted)). Not moved to the Trash, so \(Self.they(deleted)) cannot be put back.")
        }
        if emptied.count > 0 {
            out.append("Emptied from the Trash: \(Self.items(emptied)). This cannot be undone.")
        }
        if trashed.count > 0 {
            out.append("Moved to the Trash: \(Self.items(trashed)). You can put \(Self.them(trashed)) back from there. The space is freed when the Trash is emptied.")
        }
        if command.count > 0 {
            out.append("Removed by \(command.count == 1 ? "its" : "their") own tool: \(Self.items(command)). Not moved to the Trash, so \(Self.they(command)) cannot be put back.")
        }
        return out
    }

    private static func they(_ p: Part) -> String { p.count == 1 ? "it" : "they" }
    private static func them(_ p: Part) -> String { p.count == 1 ? "it" : "them" }

    private static func items(_ p: Part) -> String {
        "\(p.count == 1 ? "1 item" : "\(p.count) items") (\(SizeText.format(p.bytes)))"
    }
}
