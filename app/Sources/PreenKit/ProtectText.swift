import Foundation

/// Every word of the Protection screen.
public enum ProtectText {
    public static let title = "Protection"
    public static let scan = "Scan"
    public static let scanAgain = "Scan again"
    public static let stop = "Stop"
    public static let idle = "Preen looks for malware, adware and suspicious programs. Nothing is changed by a scan."
    public static let stale = "The list is out of date. Scan again."

    /// The one sentence of the start page.
    public static let startLine = "Preen looks for malware, adware and suspicious programs."
    /// The quiet line of the scanning page's bottom bar.
    public static let scanChangesNothing = "Nothing is changed by a scan."

    /// "Last scan at 22:29: No threats found.", under the start page's button.
    public static func lastScan(_ verdict: String, at date: Date) -> String {
        "Last scan at \(clock(date)): \(verdict)"
    }

    /// "Scanned at 22:29.", after the verdict on the result page.
    public static func scannedAt(_ date: Date) -> String { "Scanned at \(clock(date))." }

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

    // MARK: Verdict

    public static let clean = "No threats found."
    public static let incomplete = "The scan could not read everything."

    public static func found(_ n: Int) -> String { n == 1 ? "1 threat found." : "\(n) threats found." }

    public static func unread(_ n: Int) -> String {
        n == 1 ? "1 place could not be read." : "\(n) places could not be read."
    }

    /// The line under the title after a scan. An incomplete scan also says how many places it could not read.
    public static func verdict(_ r: ProtectScanDoneEvent) -> String {
        switch r.verdict {
        case "clean": return clean
        case "found": return found(r.findings.count)
        case "incomplete": return incomplete + " " + unread(r.notRead.count + r.incomplete.count)
        default: return r.findings.isEmpty ? clean : found(r.findings.count)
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

    /// The detail line of one finding: family, size, running, what starts it.
    public static func detail(_ f: ProtectFinding) -> String {
        var parts: [String] = []
        if let family = f.family, !family.isEmpty { parts.append(DisplayText.safe(family)) }
        if !f.noFile { parts.append(SizeText.format(f.size)) }
        if f.running { parts.append("running") }
        if let by = f.startedBy, !by.isEmpty { parts.append("started by \(DisplayText.safe(by))") }
        return parts.joined(separator: " · ")
    }

    public static func choice(_ c: ProtectChoice) -> String {
        switch c {
        case .quarantine: "Quarantine"
        case .deletePermanently: "Delete permanently"
        case .keep: "Keep"
        }
    }

    // MARK: Acting

    /// The action button: one choice names it; picks and keeps together say "Apply to".
    public static func action(picked: Int, kept: Int, deletePermanently: Bool) -> String {
        if picked > 0 && kept > 0 { return "Apply to \(picked + kept)" }
        if kept > 0 { return "Keep \(kept)" }
        return deletePermanently ? "Delete \(picked) permanently" : "Quarantine \(picked)"
    }

    public static let doNotKeep = "Do not keep"
    public static let cancel = "Cancel"
    public static let planning = "Getting the list ready"
    public static let running = "Acting on the picked items"
    public static let keptTitle = "Kept: Preen will not raise these again"
    public static let notDoneTitle = "Not done"

    public static func keepTitle(_ n: Int) -> String {
        n == 1 ? "Keep 1 item?" : "Keep \(n) items?"
    }

    public static func quarantineTitle(_ n: Int) -> String {
        n == 1 ? "Quarantine 1 item?" : "Quarantine \(n) items?"
    }

    public static let quarantineBody =
        "Preen stops the program, turns off what starts it and moves it to its quarantine. You can restore it later."

    public static func deleteTitle(_ n: Int) -> String {
        n == 1 ? "Delete 1 item permanently?" : "Delete \(n) items permanently?"
    }

    public static func deleteBody(_ n: Int, size: Int64) -> String {
        let items = n == 1 ? "1 item" : "\(n) items"
        return "\(items), \(SizeText.format(size)). This cannot be undone. The Trash keeps no copy."
    }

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

    // MARK: Removal with the helper

    public static let removeWithHelper = "Remove with the helper"
    public static let helperNeeded = "Preen's helper is needed to remove these."
    public static let remove = "Remove"
    public static let helperRunning = "Removing with the helper"
    public static let helperTrashBody = "They are moved to the Trash. You can put them back from Preen's list of moves."

    public static func helperItems(_ n: Int) -> String {
        n == 1 ? "1 item needs Preen's helper." : "\(n) items need Preen's helper."
    }

    public static func helperTitle(_ n: Int) -> String {
        n == 1 ? "Remove 1 item with the helper?" : "Remove \(n) items with the helper?"
    }

    /// The last part of a path, safe to show.
    static func lastPart(_ path: String) -> String { DisplayText.safe((path as NSString).lastPathComponent) }

    /// The names of the items, at most five, then "and N more".
    public static func helperNames(_ items: [ProtectRootPlanItem]) -> String {
        let names = items.map { lastPart($0.target.isEmpty ? $0.path : $0.target) }
        guard names.count > 5 else { return names.joined(separator: ", ") }
        return names.prefix(5).joined(separator: ", ") + " and \(names.count - 5) more"
    }

    public static func helperSize(_ items: [ProtectRootPlanItem]) -> String {
        "Total size: " + SizeText.format(items.reduce(Int64(0)) { $0 + max(0, $1.size) })
    }

    /// The programs the helper stops, de-duplicated in plan order. Nil when it stops none.
    public static func helperStops(_ items: [ProtectRootPlanItem]) -> String? {
        var seen = Set<String>(); var names: [String] = []
        for p in items.flatMap(\.stops) {
            let n = lastPart(p)
            if !n.isEmpty, seen.insert(n).inserted { names.append(n) }
        }
        return names.isEmpty ? nil : "These programs will be stopped: " + names.joined(separator: ", ")
    }

    /// How many background items the helper switches off. Nil when none.
    public static func helperTurnOff(_ items: [ProtectRootPlanItem]) -> String? {
        let n = items.filter { $0.turnOff != nil }.count
        if n == 0 { return nil }
        return n == 1 ? "1 background item will be switched off." : "\(n) background items will be switched off."
    }

    /// Every line of the helper's confirmation, in order: title, names, size, Trash, stops, switched off.
    /// Only the items that run are counted.
    public static func helperConfirmation(_ plan: ProtectRootPlanDoneEvent) -> [String] {
        let runs = plan.runs
        var lines = [helperTitle(runs.count), helperNames(runs), helperSize(runs), helperTrashBody]
        if let s = helperStops(runs) { lines.append(s) }
        if let t = helperTurnOff(runs) { lines.append(t) }
        return lines
    }

    /// The line of a root plan item or result: the engine's line, else the reason.
    public static func helperLine(line: String, code: String?) -> String {
        if !line.isEmpty { return DisplayText.safe(line) }
        return reason(code ?? "")
    }
}
