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

    /// What kind of run the question is for.
    public enum Mode: Equatable, Sendable {
        /// A real clean that moves to the Trash and deletes caches: the question counts and explains it.
        case real
        /// A dry run: nothing is removed.
        case dry
        /// A permanent run: the next step lists what is deleted and what goes to the Trash.
        case permanent
        /// An app run: the sheet after this one lists what each app goes through.
        case apps
        /// A clean of traces: the sheet after this one states what the plan says about each.
        case privacy
        /// A clean of plug-ins: the sheet after this one states what goes to the Trash.
        case plugIns
    }

    public var deleted = Part()
    /// Items of the Trash group: they are deleted from the Trash itself.
    public var emptied = Part()
    public var trashed = Part()
    public var command = Part()
    /// System items, moved to the Trash by the helper as administrator. They have a part of their own.
    public var system = Part()
    /// Items with no remove method the engine knows. The engine refuses them.
    public var refused = Part()

    public var mode: Mode = .real
    /// The items that ask first, each with its own switch. All start off.
    public var ask: [Confirmation] = []
    /// The ids of the switches that are on.
    public var on: Set<String> = []
    /// The names of the open apps Preen will quit, clean for, and open again. Empty when there are none.
    public var ownerNames: [String] = []

    /// `items` are the selected items that count: the ones that do not ask first,
    /// and the ones that ask first whose switch is on.
    public init(items: [ItemBody], mode: Mode = .real, ask: [Confirmation] = [], on: Set<String> = []) {
        self.mode = mode; self.ask = ask; self.on = on
        for it in items {
            if it.isSystem { Self.add(&system, it); continue }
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
    public var count: Int { deleted.count + emptied.count + trashed.count + command.count + system.count }
    public var bytes: Int64 { deleted.bytes + emptied.bytes + trashed.bytes + command.bytes + system.bytes }

    /// "Clean 6.23 GB?" ("Dry run 6.23 GB?" for a dry run). With nothing counted, the question is about the switches.
    public var title: String {
        if count == 0 && !ask.isEmpty {
            if ask.count == 1 {
                let c = ask[0]
                let name = !c.label.isEmpty ? c.label : (c.title.isEmpty ? (c.path as NSString).lastPathComponent : c.title)
                return mode == .dry ? "Include \(name) in the dry run?" : "Clean \(name)?"
            }
            return mode == .dry ? "Include these in the dry run?" : "Clean these?"
        }
        return mode == .dry ? "Dry run \(SizeText.format(bytes))?" : "Clean \(SizeText.format(bytes))?"
    }

    /// The label of the button that goes on: "Clean 6.23 GB". It counts what is on.
    public var buttonLabel: String {
        if count == 0 { return mode == .dry ? "Dry Run" : "Clean" }
        return (mode == .dry ? "Dry Run " : "Clean ") + SizeText.format(bytes)
    }

    /// The items that ask first and are switched on.
    public var askedOn: [Confirmation] { ask.filter { on.contains($0.itemID) } }
    /// The items that ask first and are left off: they are not cleaned.
    public var askedOff: [Confirmation] { ask.filter { !on.contains($0.itemID) } }

    /// "11 items."
    public var summary: String { count == 1 ? "1 item." : "\(count) items." }

    /// One sentence for each kind that is present, then what is left alone.
    public var lines: [String] {
        // A dry run quits nothing, so it does not say that apps are quit.
        let owners = mode == .dry ? [] : OwnerQuitText.confirmationLines(names: ownerNames)
        return baseLines + owners
    }

    private var baseLines: [String] {
        switch mode {
        case .dry: return ["Nothing is removed. A dry run only shows what a clean would do."]
        case .permanent: return ["The next step shows what is deleted permanently and what still goes to the Trash."]
        case .apps: return ["The next step shows what each app goes through."]
        case .privacy: return [PrivacyText.nextStep]
        case .plugIns: return [ExtensionsText.nextStep]
        case .real: break
        }
        var out = kindLines
        if system.count > 0 { out.append(SystemText.rootPart(items: system.count, bytes: system.bytes)) }
        if refused.count > 0 {
            out.append("\(refused.count == 1 ? "1 item cannot be removed and is" : "\(refused.count) items cannot be removed and are") left alone.")
        }
        out.append("Preen checks each item again and leaves it alone if its app is open or it changed.")
        return out
    }

    /// The sentences for the kinds that are deleted, emptied from the Trash, moved to
    /// the Trash or removed by a tool. Used by the permanent confirmation too.
    public var kindLines: [String] {
        var out: [String] = []
        if deleted.count > 0 {
            out.append("\(Self.items(deleted)) \(deleted.count == 1 ? "is" : "are") deleted. \(deleted.count == 1 ? "It does" : "They do") not go to the Trash and cannot be put back.")
        }
        if emptied.count > 0 {
            out.append("The Trash is emptied: \(Self.items(emptied)). This cannot be undone.")
        }
        if trashed.count > 0 {
            out.append("\(Self.items(trashed)) \(trashed.count == 1 ? "goes" : "go") to the Trash. You can put \(Self.them(trashed)) back. The space comes back when you empty the Trash.")
        }
        if command.count > 0 {
            out.append("\(Self.items(command)) \(command.count == 1 ? "is" : "are") removed by \(command.count == 1 ? "its" : "their") own tool. \(command.count == 1 ? "It does" : "They do") not go to the Trash and cannot be put back.")
        }
        return out
    }

    private static func them(_ p: Part) -> String { p.count == 1 ? "it" : "them" }

    private static func items(_ p: Part) -> String {
        "\(p.count == 1 ? "1 item" : "\(p.count) items") (\(SizeText.format(p.bytes)))"
    }
}
