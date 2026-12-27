import Foundation

/// Every word of the screen of the agent files.
public enum AgentsText {
    public static let title = "AI agent files"
    public static let lead = "Coding agents follow what is written in these files. Preen looks for lines that someone else may have planted."
    public static let scan = "Scan"
    public static let scanAgain = "Scan Again"
    public static let stop = "Stop"
    public static let scanning = "Reading agent files"
    public static let rulesMissing = "The rules for this check are not in this version of Preen."
    public static let rulesMissingMore = "Nothing was checked, so no file is called clean."
    public static let allClean = "Every file and job was checked. Nothing was found."
    public static let nothingNew = "Every file and job was checked. Nothing new was found."
    public static let stopped = "The scan was stopped. Not everything was checked."
    public static let truncated = "Some files or jobs were not checked: there were too many, a folder was too deep, or the check took too long."
    public static let incomplete = "Not everything was checked."
    public static let skipped = "Folders named node_modules, vendor and Library in projects are skipped."
    public static let raised = "You raised it again. Scan to see what it holds."
    public static let fault = "Preen could not read the engine's answer. Nothing is called clean. Scan again."

    public static let filesTitle = "Files"
    public static let keptTitle = "Kept"
    public static let jobsTitle = "Jobs that run by themselves"
    public static let jobsLead = "Preen cannot tell who set these up."
    public static let notCheckedTitle = "Not checked"

    public static let showInFinder = "Show in Finder"
    public static let keep = "Keep"
    public static let raiseAgain = "Raise Again"
    public static let moveToTrash = "Move to Trash"
    public static let openStartup = "Open Startup"
    public static let open = "Open"
    public static let showMore = "Show More"
    public static let showLess = "Show Less"
    public static let cancel = "Cancel"
    public static let editFile = "Open the file and remove the line."
    public static let editTask = "Open the file to change or remove it."
    public static let cronHow = "Remove it with crontab -e in Terminal."
    public static let scriptNotRead = "It starts a script. Preen did not read the script."

    public static let trashNote = "It goes to the Trash. You can put it back from there."
    public static let dryNote = "Dry run: nothing will be moved."
    public static let moved = "Moved to the Trash."
    public static let wouldMove = "Dry run: it would go to the Trash. Nothing was moved."
    public static let unknownMove = "Preen does not know whether the file was moved. Look in the Trash, then scan again."
    public static let unplanned = "Preen could not prepare the move. Nothing was moved."

    public static let projectsTitle = "Project folders"
    public static let addProject = "Add Folder"
    public static let dropProject = "Take Out of the List"

    public static let ask = "Ask the On-Device Model"
    public static let askNote = "The on-device model runs on this Mac. Nothing is sent."

    public static func asking(_ done: Int, of total: Int) -> String { "Asked \(done) of \(files(total))" }
    public static func asked(_ n: Int) -> String { "Asked \(files(n))." }
    public static func flagsMore(_ n: Int) -> String { "The on-device model flags \(files(n)) more." }
    public static func noAnswer(_ n: Int) -> String { "\(files(n)) got no answer." }
    public static func notAsked(_ n: Int) -> String { n == 1 ? "1 file was not asked." : "\(n) files were not asked." }

    /// The line at a file. "Also" only where Preen has a finding of its own.
    public static func flags(_ line: Int, also: Bool) -> String {
        "The on-device model \(also ? "also " : "")flags line \(line)."
    }

    /// Why the model cannot be asked; nil when it can.
    public static func unavailable(_ a: AgentsOpinionAvailability) -> String? {
        switch a {
        case .ready: nil
        case .notSupported: "This Mac cannot run the on-device model."
        case .turnedOff: "Turn on Apple Intelligence in System Settings to ask the on-device model."
        case .loading: "The on-device model is still loading. Try again later."
        }
    }

    public static func readFrom(_ path: String) -> String { "Read from \(path)" }
    public static func loadedBy(_ path: String) -> String { "Loaded by \(path)" }

    private static func files(_ n: Int) -> String { n == 1 ? "1 file" : "\(n) files" }

    public static func found(_ n: Int) -> String { n == 1 ? "1 line to look at." : "\(n) lines to look at." }

    /// The one line that stands for the files of an agent that have no finding.
    public static func clean(_ n: Int) -> String { n == 1 ? "1 file, nothing found" : "\(n) files, nothing found" }

    /// What a button says aloud: its words and the file it acts on.
    public static func spoken(_ action: String, _ place: String) -> String { "\(action), \(place)" }

    public static func severity(_ s: AgentsSeverity) -> String {
        switch s {
        case .high: "High"
        case .medium: "Medium"
        case .low: "Low"
        }
    }

    /// A finding in a property list has no line of its own.
    public static func line(_ f: AgentsFinding) -> String { f.line > 0 ? "Line \(f.line): \(f.reason)" : f.reason }

    /// The schedule of a job as the title of its card.
    public static func when(_ job: AgentsJob) -> String { job.when.prefix(1).uppercased() + job.when.dropFirst() }

    /// Why a file or a job was not checked, from the engine's kind of error.
    public static func notChecked(_ file: AgentsFile) -> String {
        if file.tooLarge { return "Too large to check." }
        if file.unreadable { return unread(file.errorKind) }
        return "Only part of it was checked."
    }

    public static func unread(_ errorKind: String) -> String {
        switch errorKind {
        case "link": "It is a link that Preen does not follow."
        case "permission": "Preen is not allowed to read it."
        case "parse": "Preen could not understand it."
        case "too-large": "Too large to check."
        case "time": "Reading it took too long."
        case "missing": "It was gone when Preen looked for it."
        case "not-regular": "It is not a plain file."
        case "secret": "Its name or place is one for keys or passwords, so Preen does not open it."
        case "refused": "It leads to a file that Preen does not read through a link or an @ line."
        case "outside": "It leads outside your home folder, so Preen does not read it."
        default: "Preen could not read it."
        }
    }

    /// What a job is called when it has no file to name.
    public static func jobPlace(_ job: AgentsJob) -> String {
        !job.displayPath.isEmpty ? job.displayPath : job.kind == .cron ? "Your cron table" : "A job"
    }

    public static func lastScan(at date: Date) -> String { "Last scan at \(ProtectText.clock(date))." }

    public static let moveQuestion = "Move this file to the Trash?"

    /// The facts the question names, one per line.
    public static func moveFacts(_ p: AgentsMovePrompt) -> [String] {
        var out = [p.displayPath, "Agent: \(p.agent)", "Size: \(SizeText.format(p.size))"]
        if let d = p.modified { out.append("Last change: \(date(d))") }
        out.append(trashNote)
        if p.dryRun { out.append(dryNote) }
        return out
    }

    public static func date(_ d: Date) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "d MMMM yyyy, HH:mm"
        return f.string(from: d)
    }

    /// A text with every hidden or control character written as its code, so that a planted line cannot hide
    /// part of itself or reorder what is around it. A joiner that ordinary writing needs stays, such as the half
    /// space of Persian or a part of an emoji. The rule is the engine's (`ordinary` and `isHidden`, core/agentcheck).
    public static func visible(_ s: String) -> String {
        var out = ""
        let all = Array(s.unicodeScalars)
        for (i, u) in all.enumerated() {
            if u == "\t" { out += " "; continue }
            let escape: Bool = switch u.properties.generalCategory {
            case .control, .format, .lineSeparator, .paragraphSeparator, .privateUse, .unassigned: true
            default: isHidden(u)
            }
            if escape, !ordinary(all, i) {
                out += String(format: "<U+%04X>", u.value)
            } else {
                out.unicodeScalars.append(u)
            }
        }
        return out
    }

    private static func isHidden(_ u: Unicode.Scalar) -> Bool {
        switch u.value {
        case 0xE0000...0xE007F, 0x200B...0x200F, 0x202A...0x202E, 0x2060...0x2064, 0x2066...0x206F, 0x034F,
             0xFE00...0xFE0F, 0xE0100...0xE01EF, 0xFEFF, 0x061C, 0x180E, 0x00AD, 0x3164, 0x115F, 0x1160, 0xFFA0:
            true
        default: false
        }
    }

    /// Whether the hidden character at `i` is one that ordinary writing needs. Only one stands alone: a row of
    /// them, or one between other letters, can carry a hidden text.
    private static func ordinary(_ all: [Unicode.Scalar], _ i: Int) -> Bool {
        let r = all[i].value
        guard r == 0x200C || r == 0x200D || r == 0xFE0E || r == 0xFE0F, i > 0 else { return false }
        let prev = all[i - 1]
        let next = i + 1 < all.count ? all[i + 1] : nil
        if r == 0xFE0E || r == 0xFE0F {
            if next?.value == 0x20E3 { return "0123456789#*".unicodeScalars.contains(prev) }
            guard emojiBase(prev) else { return false }
            // The joiner of a longer emoji may follow, and nothing else hidden.
            guard let next, isHidden(next) else { return true }
            return next.value == 0x200D && ordinary(all, i + 1)
        }
        if let next, isHidden(next) { return false }
        if joinScript(prev), letter(prev) || mark(prev) { return true }
        // Persian also writes the half space after a foreign word, a number or a bracket, before its own letter.
        if r == 0x200C, afterForeign(prev), let next, letter(next), joinScript(next) { return true }
        guard r == 0x200D, let next, emojiBase(next) else { return false }
        if prev.value == 0xFE0F { return i > 1 && emojiBase(all[i - 2]) }
        return emojiBase(prev)
    }

    private static let joinScripts = try? NSRegularExpression(pattern: "[" + [
        "Arabic", "Syriac", "Devanagari", "Bengali", "Gurmukhi", "Gujarati", "Oriya", "Tamil", "Telugu", "Kannada",
        "Malayalam", "Sinhala", "Khmer",
    ].map { "\\p{Script=\($0)}" }.joined() + "]")

    private static func joinScript(_ u: Unicode.Scalar) -> Bool {
        let s = String(u)
        return joinScripts?.firstMatch(in: s, range: NSRange(location: 0, length: s.utf16.count)) != nil
    }

    private static func letter(_ u: Unicode.Scalar) -> Bool {
        switch u.properties.generalCategory {
        case .uppercaseLetter, .lowercaseLetter, .titlecaseLetter, .modifierLetter, .otherLetter: true
        default: false
        }
    }

    private static func mark(_ u: Unicode.Scalar) -> Bool {
        switch u.properties.generalCategory {
        case .nonspacingMark, .spacingMark, .enclosingMark: true
        default: false
        }
    }

    private static func afterForeign(_ u: Unicode.Scalar) -> Bool {
        u.value < 0x80 && letter(u) || u.properties.generalCategory == .decimalNumber || ")]}»".unicodeScalars.contains(u)
    }

    /// Whether a character can start an emoji or change its colour.
    private static func emojiBase(_ u: Unicode.Scalar) -> Bool {
        switch u.value {
        case 0xA9, 0xAE, 0x203C, 0x2049, 0x2139, 0x24C2, 0x3030, 0x303D: return true
        case 0x2100...0x2BFF, 0x3297...0x3299, 0x1F000...0x1FAFF:
            switch u.properties.generalCategory {
            case .mathSymbol, .currencySymbol, .modifierSymbol, .otherSymbol: return true
            default: return false
            }
        default: return false
        }
    }
}
