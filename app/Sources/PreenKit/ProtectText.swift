import Foundation

/// Every word of the Protection screen.
public enum ProtectText {
    public static let title = "Protection"
    public static let scan = "Scan"
    public static let scanAgain = "Scan Again"
    public static let stop = "Stop"
    public static let idle = "Preen looks for malware, adware and suspicious programs. Nothing is changed by a scan."
    public static let stale = "The list is out of date. Scan again."

    /// The one sentence of the start page.
    public static let startLine = "Preen looks for malware, adware and suspicious programs."
    /// The quiet line of the scanning page's bottom bar.
    public static let scanChangesNothing = "Nothing is changed by a scan."

    /// "Last scan on 24 December 2026 at 22:29: No threats found.", under the start page's button.
    public static func lastScan(_ verdict: String, at date: Date) -> String {
        "Last scan on \(NetworkText.date(date)) at \(clock(date)): \(verdict)"
    }

    /// "Scanned on 24 December 2026 at 22:29.", after the verdict on the result page.
    public static func scannedAt(_ date: Date) -> String { "Scanned on \(NetworkText.date(date)) at \(clock(date))." }

    /// What a scan with no finding looked at, and by which rules. Never "you are safe". Nil when the engine gave no counts.
    public static func lookedAt(_ r: ProtectScanDoneEvent) -> String? {
        func some(_ n: Int, _ one: String, _ many: String) -> String? { n > 0 ? "\(grouped(n)) \(n == 1 ? one : many)" : nil }
        let seen = [some(r.counts.files, "file", "files"), some(r.counts.processes, "running program", "running programs"),
                    some(r.counts.launchItems + r.counts.loginItems, "startup item", "startup items"),
                    some(r.counts.extensions, "browser extension", "browser extensions")].compactMap { $0 }
        let rules = [some(r.preenRules, "rule of Preen", "rules of Preen"),
                     some(r.xprotectRules, "rule of Apple XProtect", "rules of Apple XProtect")].compactMap { $0 }
        guard !seen.isEmpty else { return nil }
        return "Preen looked at \(seen.formatted(.list(type: .and).locale(english)))"
            + (rules.isEmpty ? "." : ", with \(rules.formatted(.list(type: .and).locale(english))).")
    }

    private static let english = Locale(identifier: "en_US")

    /// The time of day, 24 hours, as the Overview writes it.
    static func clock(_ date: Date) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "HH:mm"
        return f.string(from: date)
    }

    // MARK: Progress

    public static let scanningTitle = "Checking your Mac"

    public static func checking(_ place: String) -> String { "Checking \(DisplayText.safe(place))" }

    /// The folder being checked, with the home folder written as `~`: "Checking ~/Library/Caches".
    public static func checkingPlace(_ place: String, home: String = NSHomeDirectory()) -> String {
        "Checking " + FilesText.homePath(place, home: home)
    }

    /// A count with its digits grouped, the same on every Mac: 92,500.
    public static func grouped(_ n: Int) -> String {
        n.formatted(.number.grouping(.automatic).locale(Locale(identifier: "en_US")))
    }

    public static func filesChecked(_ n: Int) -> String {
        n == 1 ? "1 file checked" : "\(grouped(n)) files checked"
    }

    /// The large figure of the scanning page, split as the size figures are: ("92,500", "files checked").
    public static func filesFigure(_ n: Int) -> (digits: String, unit: String) {
        (grouped(n), n == 1 ? "file checked" : "files checked")
    }

    // MARK: A check of one file, folder or app

    public static let checkFile = "Check a File\u{2026}"
    public static let checkPanel = "Choose one file, folder or app to check. Preen only reads it."
    public static let checkPrompt = "Check"
    public static let checkOne = "Drop one file, folder or app at a time."
    public static let checkNoFile = "Only a file, a folder or an app on this Mac can be checked."
    public static let checkReads = "A check only reads. Nothing is opened, run or changed."
    public static let checkBack = "Back"
    public static let notChecked = "Not checked"
    public static let checkNotes = "About this check"

    public static func checkingTitle(_ name: String) -> String { "Checking \u{201C}\(name)\u{201D}" }

    /// The head of a check's result. "No threats found" stands only for the engine's verdict "clean".
    public static func checkVerdict(_ r: ProtectScanDoneEvent, name: String, at: Date?) -> String {
        let it = "\u{201C}\(name)\u{201D}"
        let n = r.findings.count
        var s: String
        if n > 0 {
            s = "\(n == 1 ? "1 threat" : "\(n) threats") found in \(it)."
            if r.verdict == "incomplete" || unreadCount(r) > 0 { s += " Not everything in it was checked." }
        } else if r.verdict == "clean" {
            s = "No threats found in \(it)."
        } else {
            s = "Not everything in \(it) was checked, so Preen cannot say that nothing is in it."
        }
        if let at { s += " Checked on \(NetworkText.date(at)) at \(clock(at))." }
        return s
    }

    /// The head after the choice was carried out, and of a check that did not work.
    public static func checkActed(_ name: String) -> String { "What came of the check of \u{201C}\(name)\u{201D}." }
    public static func checkFailed(_ name: String) -> String { "\u{201C}\(name)\u{201D} was not checked." }

    /// What was not read, each with the engine's reason, once.
    public static func unreadLines(_ r: ProtectScanDoneEvent) -> [String] {
        var seen = Set<String>()
        return (r.notRead + r.incomplete).map { DisplayText.safe($0) }.filter { !$0.isEmpty && seen.insert($0).inserted }
    }

    public static func noteLines(_ r: ProtectScanDoneEvent) -> [String] {
        r.notes.map { DisplayText.safe($0) }.filter { !$0.isEmpty }
    }

    /// The rule's own description, which names its author: the licences of the rules ask for it. Nil when the row says it already.
    public static func rule(_ f: ProtectFinding) -> String? {
        guard let d = f.description, !d.isEmpty, !f.reasons.contains(d) else { return nil }
        return DisplayText.safe(d)
    }

    // MARK: Verdict

    public static let clean = "No threats found."
    public static let cleanTitle = "No threats found"
    public static let incomplete = "No threats in what was checked."

    public static func found(_ n: Int) -> String { n == 1 ? "1 threat found." : "\(n) threats found." }

    public static func unread(_ n: Int) -> String {
        n == 1 ? "1 place or file was not checked in full." : "\(n) places or files were not checked in full."
    }

    /// The quiet line under the summary when a scan that found things did not check everything in full.
    public static func couldNotRead(_ n: Int) -> String {
        n == 1 ? "Preen did not check 1 place or file in full." : "Preen did not check \(n) places or files in full."
    }

    /// How many places the scan could not read, from the engine's two lists.
    public static func unreadCount(_ r: ProtectScanDoneEvent) -> Int { r.notRead.count + r.incomplete.count }

    public static let unknownChoice = "This plan has a choice this version of Preen does not know. Scan again."
    public static let noAnswer = "The scan ended without an answer. Scan again."
    public static let stoppedEarly = "The run stopped early. What is listed here was done before it stopped."

    /// The line under the title after a scan. An incomplete scan also says how many places it could not read.
    public static func verdict(_ r: ProtectScanDoneEvent) -> String {
        switch r.verdict {
        case "clean": return clean
        case "found": return found(r.findings.count)
        case "incomplete": return incomplete + " " + unread(r.notRead.count + r.incomplete.count)
        // A word this app does not know says nothing about a clean result.
        default: return r.findings.isEmpty ? incomplete : found(r.findings.count)
        }
    }

    // MARK: Rows

    public static func groupTitle(_ g: ProtectGroup) -> String {
        switch g {
        case .malware: "Malware"
        case .adware: "Adware and unwanted apps"
        case .suspicious: "Suspicious"
        case .unknown: "Other"
        }
    }

    /// How sure Preen is, and why: the rule that matched, or the reasons.
    public static func why(_ f: ProtectFinding) -> String {
        let reasons = f.reasons.map { DisplayText.safe($0) }.filter { !$0.isEmpty }.joined(separator: ", ")
        var s: String
        switch f.group {
        case .malware: s = "Known malware"
        case .adware: s = "Known unwanted software"
        default: s = reasons.isEmpty ? "Not certain" : "Not certain: \(reasons)"
        }
        if let family = f.family, !family.isEmpty { s += " (\(DisplayText.safe(family)))" }
        if let source = f.source, !source.isEmpty { s += ", by a rule of \(DisplayText.safe(source))" }
        return s
    }

    /// The detail line of one finding: size and what starts it. That it runs is the label beside its name.
    public static func detail(_ f: ProtectFinding) -> String {
        var parts: [String] = []
        if !f.noFile { parts.append(SizeText.format(f.size)) }
        if let by = f.startedBy, !by.isEmpty { parts.append("started by \(DisplayText.safe(by))") }
        return parts.joined(separator: " · ")
    }

    public static func choice(_ c: ProtectChoice) -> String {
        switch c {
        case .quarantine: "Quarantine"
        case .deletePermanently: "Delete Permanently"
        case .keep: "Keep"
        case .unknown: "Unknown"
        }
    }

    // MARK: Acting

    /// The line beside the choice: what it does.
    public static func choiceLine(deletePermanently: Bool) -> String {
        deletePermanently ? "This cannot be undone. The Trash keeps no copy." : "Preen holds them. You can put them back."
    }

    /// The action button names everything it does: "Quarantine 3 Items and Keep 1".
    public static func action(picked: Int, kept: Int, deletePermanently: Bool) -> String {
        action(deleted: deletePermanently ? picked : 0, quarantined: deletePermanently ? 0 : picked, kept: kept)
    }

    public static func action(deleted: Int, quarantined: Int, kept: Int) -> String {
        var parts: [String] = []
        func items(_ n: Int) -> String { parts.isEmpty ? (n == 1 ? "1 Item" : "\(n) Items") : "\(n)" }
        if deleted > 0 { parts.append("Delete \(items(deleted)) Permanently") }
        if quarantined > 0 { parts.append("Quarantine \(items(quarantined))") }
        if kept > 0 { parts.append("Keep \(items(kept))") }
        if parts.isEmpty { return "Quarantine" }
        return parts.count == 1 ? parts[0] : parts.dropLast().joined(separator: ", ") + " and " + parts.last!
    }

    public static let isKept = "Kept"
    public static let doNotKeep = "Do Not Keep"
    public static let stopKeeping = "Stop Keeping"
    public static let stoppedKeeping = "The next scan shows it again."
    /// The second line of a kept finding that is not a file.
    public static let keptNoFile = "Not a file"
    public static let cancel = "Cancel"
    public static let planning = "Getting the list ready"
    public static let running = "Acting on the picked items"
    public static func keptTitle(_ n: Int) -> String {
        n == 1 ? "Kept: Preen will not raise this again" : "Kept: Preen will not raise these again"
    }
    public static let notDoneTitle = "Left alone"
    /// The title when Preen can act on none of the picked items by itself.
    public static func nothingTitle(_ n: Int) -> String {
        n == 1 ? "Preen leaves this item alone" : "Preen leaves these \(n) items alone"
    }

    /// The button of the list when the run would leave every picked item alone: it opens the reasons.
    public static func review(_ n: Int) -> String { n == 1 ? "Review 1 Item" : "Review \(n) Items" }

    public static func keepTitle(_ n: Int) -> String {
        n == 1 ? "Keep 1 item?" : "Keep \(n) items?"
    }

    public static func quarantineTitle(_ n: Int) -> String {
        n == 1 ? "Quarantine 1 item?" : "Quarantine \(n) items?"
    }

    public static func quarantineBody(_ n: Int) -> String {
        n == 1 ? "Preen stops the program, turns off what starts it and moves it to its quarantine. You can put it back."
            : "Preen stops the programs, turns off what starts them and moves them to its quarantine. You can put them back."
    }

    public static func deleteTitle(_ n: Int) -> String {
        n == 1 ? "Delete 1 item permanently?" : "Delete \(n) items permanently?"
    }

    public static func deleteBody(_ n: Int, size: Int64) -> String {
        let items = n == 1 ? "1 item" : "\(n) items"
        return "\(items), \(SizeText.format(size)). This cannot be undone. The Trash keeps no copy."
    }

    // MARK: One file real-time protection found
    /// A lost file the helper found again: a new name when it stayed in its folder, else another place, with the new
    /// name when that changed too.
    public static func moved(_ name: String, to newName: String, in folder: String, from old: String) -> String {
        folder == old ? "\(name) now has the name \(newName). Preen did nothing."
            : newName == name ? "\(name) was moved to \(folder). Preen did nothing."
            : "\(name) was moved to \(folder) and now has the name \(newName). Preen did nothing."
    }

    /// What became of a listed file. The engine gives one answer for all of these, so the words name each of them.
    public static func lost(_ how: LostFile, path: String) -> String {
        let name = DisplayText.safe((path as NSString).lastPathComponent)
        return switch how {
        case .gone: "\(name) is no longer there. It was moved, deleted or given a new name. Preen did nothing."
        case .replaced: "Another file named \(name) is there now. It is not the file Preen listed, so Preen did nothing."
        case .noMatch: "The file named \(name) that is there now matches no rule. It may be another file. Preen did nothing."
        case .changed: "\(name) changed, or it is no longer there. Preen did nothing."
        }
    }
    public static let checkThisFile = "Check This File"
    public static let sameFileUnknown = "Preen cannot tell whether this is still the file it listed. It compares the file again before it acts."

    /// Why an item of a plan stays. For a change, the engine's own line says what it saw.
    public static func refusal(_ code: String, line: String?) -> String {
        guard code == "changed", let line, !line.isEmpty else { return reason(code) }
        let said = DisplayText.safe(line), next = "Scan again."
        return said.hasSuffix(next) ? said : said + " " + next
    }

    public static let filePlanOtherPath = "The plan names another file. Nothing was changed."
    public static let fileNoDelete = "Preen cannot delete this file permanently. You can quarantine it."
    public static let fileUnsupported = "This version of Preen cannot act on this file here."
    public static let fileNeedsHelper = "Preen needs its helper to act on this file."
    public static let fileBusy = "Finish what Protection is doing first."

    /// Why the engine will not or could not act on a finding.
    public static func reason(_ code: String) -> String {
        switch code {
        case "needs-helper": "Needs the Preen helper"
        case "protected": "In a protected place"
        case "no-file": "Remove it in the app that holds it"
        case "apple": "Part of macOS"
        case "browser-open": "Quit the browser to remove it"
        case "changed": "Changed since the scan. Scan again"
        case "stop-failed": "The program could not be stopped"
        case "turn-off-failed": "Its startup item could not be turned off"
        case "move-failed": "Could not be moved"
        case "delete-failed": "Could not be deleted"
        case "root": "Needs an administrator"
        case "other-volume": "On another disk"
        default: "Could not be done"
        }
    }

    /// The line after a run. Parts that are zero are left out.
    public static func resultLine(done: Int, refused: Int, failed: Int) -> String {
        var parts: [String] = []
        if done > 0 { parts.append("\(done) done") }
        if refused > 0 { parts.append("\(refused) not done") }
        if failed > 0 { parts.append("\(failed) failed") }
        return parts.isEmpty ? "Nothing was changed." : parts.joined(separator: ", ") + "."
    }

    public static func resultLine(_ s: ProtectExecuteDoneEvent) -> String {
        resultLine(done: s.done, refused: s.refused, failed: s.failed)
    }

    public static let helperNotReached = "The helper's scan was not complete and did not find this file, so nothing was planned."
    public static let dryRunQuestion = "Dry run: nothing is changed."
    public static let helperOtherItems =
        "The helper's plan holds an item you did not pick, so nothing was done. Scan again."

    /// What a dry run would have done, in the words of each item's choice.
    public static func dryLine(_ results: [(choice: ProtectChoice, state: String)], done: Int) -> String {
        let would = results.filter { $0.state != "refused" && $0.state != "failed" }
        func n(_ c: ProtectChoice) -> Int { would.filter { $0.choice == c }.count }
        let held = n(.quarantine), deleted = n(.deletePermanently), kept = n(.keep)
        var parts: [String] = []
        func add(_ n: Int, _ verb: String, _ tail: String = "") {
            guard n > 0 else { return }
            parts.append("\(verb) \(n)" + (parts.isEmpty ? (n == 1 ? " item" : " items") : "") + tail)
        }
        add(held, "quarantine")
        add(deleted, "delete", " permanently")
        add(kept, "keep")
        if parts.isEmpty && done > 0 { parts = ["act on \(done) \(done == 1 ? "item" : "items")"] }
        let left = results.count - would.count
        let stays = left == 0 ? "" : " \(left) would be left where \(left == 1 ? "it is" : "they are")."
        let would1 = parts.isEmpty ? "" : "Would \(parts.joined(separator: " and "))."
        return [would1, String(stays.dropFirst()), "Nothing was changed."].filter { !$0.isEmpty }.joined(separator: " ")
    }

    /// The state after a run, in the words of what happened to the items. A count that does not agree with the results
    /// gives the plain numbers.
    public static func doneLine(_ results: [(choice: ProtectChoice, state: String)], done: Int, refused: Int, failed: Int) -> String {
        func n(_ c: ProtectChoice) -> Int { results.filter { $0.state == "done" && $0.choice == c }.count }
        let held = n(.quarantine), deleted = n(.deletePermanently), kept = n(.keep)
        guard held + deleted + kept == done else { return resultLine(done: done, refused: refused, failed: failed) }
        var parts: [String] = []
        func add(_ n: Int, _ one: String, _ many: String) {
            guard n > 0 else { return }
            parts.append("\(n)" + (parts.isEmpty ? (n == 1 ? " item" : " items") : "") + (n == 1 ? one : many))
        }
        add(held, " is in quarantine", " are in quarantine")
        add(deleted, " was deleted permanently", " were deleted permanently")
        add(kept, " is kept", " are kept")
        add(refused, " was left where it is", " were left where they are")
        add(failed, " failed", " failed")
        return parts.isEmpty ? resultLine(done: 0, refused: 0, failed: 0) : parts.joined(separator: ", ") + "."
    }

    // MARK: Quarantine with the helper

    public static let removeWithHelper = "Quarantine with the Helper"
    public static func helperNeeded(_ n: Int) -> String {
        "Preen's helper is needed to quarantine \(n == 1 ? "it" : "these")."
    }
    public static let setUpHelper = "Set Up Helper"
    public static let remove = "Quarantine"
    public static let helperRunning = "Moving to quarantine with the helper"
    public static func withHelper(_ line: String) -> String { "With the helper: \(line)" }

    public static func helperItems(_ n: Int) -> String {
        n == 1 ? "1 item needs Preen's helper." : "\(n) items need Preen's helper."
    }

    /// One item is named in the title, more are counted there and named below it.
    public static func helperTitle(_ items: [ProtectRootPlanItem]) -> String {
        items.count == 1 ? "Quarantine \(helperNames(items)) with the helper?" : "Quarantine \(items.count) items with the helper?"
    }

    /// The last part of a path, safe to show.
    static func lastPart(_ path: String) -> String { DisplayText.safe((path as NSString).lastPathComponent) }

    /// The name of one item of the helper's plan.
    public static func helperName(_ item: ProtectRootPlanItem) -> String {
        lastPart(item.target.isEmpty ? item.path : item.target)
    }

    /// The names of the items, at most five, then "and N more".
    public static func helperNames(_ items: [ProtectRootPlanItem]) -> String {
        let names = items.map { lastPart($0.target.isEmpty ? $0.path : $0.target) }
        guard names.count > 5 else { return names.joined(separator: ", ") }
        return names.prefix(5).joined(separator: ", ") + " and \(names.count - 5) more"
    }

    public static func helperBody(_ items: [ProtectRootPlanItem]) -> String {
        let size = SizeText.format(items.reduce(Int64(0)) { $0 + max(0, $1.size) })
        return items.count == 1
            ? "\(size). It is moved to Preen's quarantine, not deleted. You can put it back."
            : "\(size) in total. They are moved to Preen's quarantine, not deleted. You can put them back."
    }

    /// The programs the helper stops, de-duplicated in plan order. Nil when it stops none.
    public static func helperStops(_ items: [ProtectRootPlanItem]) -> String? {
        var seen = Set<String>(); var names: [String] = []
        for p in items.flatMap(\.stops) {
            let n = lastPart(p)
            if !n.isEmpty, seen.insert(n).inserted { names.append(n) }
        }
        return names.isEmpty ? nil : names.joined(separator: ", ")
    }

    /// What the helper stops and switches off, in one sentence. Nil when nothing.
    public static func helperEffects(_ items: [ProtectRootPlanItem]) -> String? {
        let n = items.filter { $0.turnOff != nil }.count
        let off = n == 0 ? nil : "switches off \(n) background \(n == 1 ? "item" : "items")"
        let parts = [helperStops(items).map { "stops \($0)" }, off].compactMap { $0 }
        return parts.isEmpty ? nil : "Preen " + parts.joined(separator: " and ") + "."
    }

    /// Every line of the helper's confirmation, in order: title, names of several items, size and where they go, and what
    /// it stops and switches off. Only the items that run are counted.
    public static func helperConfirmation(_ plan: ProtectRootPlanDoneEvent) -> [String] {
        let runs = plan.runs
        return [helperTitle(runs)] + (runs.count == 1 ? [] : [helperNames(runs)]) + [helperBody(runs)]
            + [helperEffects(runs)].compactMap { $0 }
    }

    /// The line of a root plan item or result: the engine's line, else the reason.
    public static func helperLine(line: String, code: String?) -> String {
        if !line.isEmpty { return DisplayText.safe(line) }
        return reason(code ?? "")
    }
}
