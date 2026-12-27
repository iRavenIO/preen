import Foundation

/// How an item is named and described to the person. Pure text, no files.
extension ItemBody {
    /// The row's main name: the listed thing's name when the engine sent one,
    /// else the last part of the path.
    public var displayName: String {
        if !label.isEmpty { return label }
        let n = (path as NSString).lastPathComponent
        return n.isEmpty ? path : n
    }

    /// True for an item of the applications module.
    /// A system item is one only when it is a part of an app the person's list shows (it carries the app's key): then it
    /// is shown under that app and goes in its one confirmation. A system leftover, or any other helper item, is not one.
    public var isAppItem: Bool { (!isSystem || !appKey.isEmpty) && (!part.isEmpty || rule.hasPrefix("apps.")) }

    /// True when the item is removed by running its owner's command, whether
    /// or not the engine sent the argument list.
    public var isCommandItem: Bool { remove == "command" }

    /// True for a command item that came without its argument list: nothing
    /// is known to run, so it cannot be chosen.
    public var commandUnknown: Bool { isCommandItem && (command ?? []).isEmpty }

    /// The command that removes the item, as one line: the tool's id when the
    /// engine sent it, then the arguments. Nil without an argument list.
    public var commandLine: String? {
        guard isCommandItem, let args = command, !args.isEmpty else { return nil }
        return CommandText.line(tool: tool, args: args)
    }
}

/// Words for an owner command.
public enum CommandText {
    /// What stands before the command when the tool's id is not known.
    public static let unnamedTool = "the command of its tool"

    /// The tool and its arguments as one line. An argument with a space or a
    /// quote, or an empty one, is put in quotes.
    public static func line(tool: String, args: [String]) -> String {
        var parts: [String] = tool.isEmpty ? [] : [tool]
        for a in args {
            if a.isEmpty || a.contains(where: { " \t\"'".contains($0) }) {
                let escaped = a.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"")
                parts.append("\"" + escaped + "\"")
            } else {
                parts.append(a)
            }
        }
        return parts.joined(separator: " ")
    }

    /// "Removed by running: xcrun ..." or, without a tool id,
    /// "Removed by running the command of its tool: ...".
    public static func removedBy(tool: String, line: String) -> String {
        tool.isEmpty ? "Removed by running \(unnamedTool): \(line)" : "Removed by running: \(line)"
    }
}

/// Plain words for the scan notes.
public enum NoteText {
    /// Reasons that mean something could not be read.
    public static let unreadReasons: Set<String> = [
        "out-of-time", "unreadable", "no-access", "link", "protected", "other-device", "tool-failed", "tool-missing", "check-incomplete",
        "depth-limit", "walk-cap", "other-volume", "unexpected-path", "bad-value", "unsupported-list",
    ]

    /// The name of a tool from a note: the program the note names.
    private static func toolName(_ n: NoteBody) -> String {
        (n.path as NSString).lastPathComponent
    }

    /// The note of a build-folders group that has no folder to search.
    public static let noRootsLine = "No folders chosen yet."

    /// The words for a note that belongs on its group's tile, or nil.
    public static func tile(_ raw: NoteBody) -> String? {
        let n = shown(raw)
        switch n.reason {
        case "tool-missing":
            let name = toolName(n)
            return (name.isEmpty ? "The tool" : "The tool " + name) + " is not installed"
        case "tool-failed":
            let name = toolName(n)
            let tail = n.detail.isEmpty ? "" : ": " + n.detail
            return (name.isEmpty ? "the tool" : name) + " failed, so nothing of it is listed" + tail
        case "no-roots":
            return noRootsLine
        default:
            return nil
        }
    }

    /// The note with its path and remark safe to draw.
    private static func shown(_ n: NoteBody) -> NoteBody {
        var out = n
        out.path = DisplayText.safe(n.path)
        out.detail = DisplayText.safe(n.detail)
        return out
    }

    public static func isTileNote(_ n: NoteBody) -> Bool { tile(n) != nil }

    /// True for a note that says something could not be read.
    public static func isUnread(_ n: NoteBody) -> Bool { unreadReasons.contains(n.reason) }

    /// A plain sentence for a note that says something could not be read, or
    /// nil for any other reason.
    public static func unread(_ raw: NoteBody) -> String? {
        let n = shown(raw)
        func said(_ rest: String) -> String { n.path.isEmpty ? rest : n.path + ": " + rest }
        switch n.reason {
        case "link": return said("a link, so it was not followed")
        case "unreadable": return said("could not be read")
        case "protected": return said("protected, so it is left alone")
        case "other-device": return said("on another device, so it was not searched")
        case "no-access":
            if n.path.hasSuffix("/Library/Safari") { return "Safari needs Full Disk Access to be read" }
            return said("needs Full Disk Access to be read")
        case "other-volume": return "Trash on \(n.path) is not covered in this version"
        case "tool-missing", "tool-failed": return tile(n)
        case "out-of-time": return said(n.detail)
        case "check-incomplete": return said(n.detail.isEmpty ? "the check stopped before it had looked at everything" : n.detail)
        case "depth-limit": return said("the search stopped at its depth limit: " + n.detail)
        case "walk-cap": return said("the search stopped early: " + n.detail)
        case "unexpected-path": return said("not where this kind of item lives: " + n.detail)
        case "bad-value": return said("refused: " + n.detail)
        case "unsupported-list": return "the list " + n.detail + " is not supported, so nothing of it is listed"
        default: return nil
        }
    }

    /// The sentence for any note: unread, tile or information.
    public static func line(_ n: NoteBody, size: (Int64) -> String) -> String {
        AppText.note(n) ?? AppRootText.scanNote(reason: n.reason, detail: n.detail) ?? unread(n) ?? tile(n) ?? info(n, size: size)
    }

    /// A line for a note that is information, not a failure to read.
    public static func info(_ raw: NoteBody, size: (Int64) -> String) -> String {
        let n = shown(raw)
        if let t = AppText.note(n) { return t }
        func said(_ rest: String) -> String { n.path.isEmpty ? rest : n.path + ": " + rest }
        switch n.reason {
        case "shared-blobs": return n.detail + " (" + size(n.bytes) + " on disk, counted once)"
        case "stored-twice": return said("stored twice: " + n.detail)
        case "size-from-tool": return said("size as the tool reports it (" + size(n.bytes) + ")")
        case "tool-refuses": return said("the tool will not remove it: " + n.detail)
        case "duplicate": return said("already listed, so it is not offered a second time")
        case "not-found": return said("not found on disk, so it is not listed")
        default: return said(ResultText.isSentence(n.detail) ? n.detail : "Preen has a note about this that it cannot put into words yet")
        }
    }
}
