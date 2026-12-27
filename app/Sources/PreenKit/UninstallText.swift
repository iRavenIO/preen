import Foundation

/// How serious a line about an uninstall is.
public enum LineTier: Equatable, Sendable { case good, note, warn }

/// One line under an app in the confirmation or on the Done screen. `pane`
/// is the key of a page of System Settings that holds what the line is about;
/// the window maps it to its own fixed address.
public struct UninstallLine: Equatable, Sendable, Identifiable {
    public var id: String
    public var text: String
    public var tier: LineTier
    public var pane: String?
    public init(_ id: String, _ text: String, _ tier: LineTier = .note, pane: String? = nil) {
        self.id = id; self.text = text; self.tier = tier; self.pane = pane
    }
}

/// Words for the quit to uninstall, in the order a person meets them: the
/// confirmation, the run, the question about an app that stayed open, the
/// Done screen. The engine decides every state and reason; these only word
/// them. A code, a job argument or an environment is never shown.
public enum UninstallText {
    static func safe(_ s: String) -> String { DisplayText.safe(s) }

    // MARK: Confirmation

    public static let quitAndUninstall = "Quit and Uninstall"
    public static func quitTitle(_ name: String) -> String { "Quit and uninstall \(safe(name))?" }

    public static func openLine(_ name: String) -> String {
        "\(safe(name)) is open. Preen will ask it to quit, the way Quit in the Dock does. If it has unsaved work it may ask you to save it."
    }
    public static func jobLine(_ label: String) -> String { "Its login item \(safe(label)) will be stopped." }
    public static let settingsTick = "Permissions and Settings"
    public static let settingsTickDetail = "Reset the permissions the app holds and stop its login items."
    public static let settingsOffLine = "Its permissions and settings stay as they are."
    public static let noneToReset = "macOS holds no permission for this app that Preen can reset."
    /// For a plan whose permissions could not be read: it must not say that none are held.
    public static func unreadableLine(why: String) -> String {
        let reason = safe(why).trimmingCharacters(in: CharacterSet(charactersIn: ".")).lowercasedFirst
        return "Preen could not read which permissions this app holds, so it will reset none" + (reason.isEmpty ? "." : " (\(reason)).")
    }
    public static let resetCannotBeUndone = "Resetting permissions cannot be undone."
    /// The line of the sheet about the files, when permissions are reset too: it must not promise a way back for them.
    public static let filesGoToTrash = "Files go to the Trash, so you can put them back."
    public static func resetLine(_ plain: [String]) -> String { "Reset: " + plain.map(PermissionsText.shown).joined(separator: ", ") }
    public static func resetAllLine(_ text: String, why: String) -> String {
        var s = "Reset: " + safe(text)
        if !why.isEmpty { s += ". Preen cannot list them (\(safe(why).trimmingCharacters(in: CharacterSet(charactersIn: ".")).lowercasedFirst))" }
        return s + "."
    }
    public static func leftLine(_ plain: [String]) -> String { "Left for you in System Settings: " + plain.map(PermissionsText.shown).joined(separator: ", ") }
    public static let leftHelp = "Preen cannot remove these. Open the page and remove them there."

    /// The sentence for a refusal: the engine's own sentence when it has one.
    public static func refusal(reason: String, detail: String) -> String {
        if ResultText.isSentence(detail), ["quit-refused", "this-session", "owner-running"].contains(reason) {
            if reason == "owner-running", let n = ResultText.ownerName(detail) {
                return "\(safe(n)) is open and Preen cannot quit it for this clean. Quit it yourself, then try again."
            }
            return ResultText.sentence(fromDetail: safe(detail))
        }
        return ResultText.text(reason: reason, detail: "")
    }

    // MARK: Run

    public static func asking(_ name: String) -> String { "Asking \(safe(name)) to quit\u{2026}" }
    public static func tryingAgain(_ name: String) -> String { "Asking \(safe(name)) to quit again\u{2026}" }
    public static func forcing(_ name: String) -> String { "Forcing \(safe(name)) to end\u{2026}" }
    public static func skipping(_ name: String) -> String { "Leaving \(safe(name)) as it is\u{2026}" }

    /// The progress line for a `quit_done`.
    public static func progress(_ q: UninstallQuitEvent) -> String { progressLine(q).text }

    /// The progress line for a `quit_done`, with how well that step went.
    public static func progressLine(_ q: UninstallQuitEvent) -> UninstallLine {
        let n = safe(q.name)
        let id = "step:quit:" + q.appKey
        switch q.state {
        case "would-quit": return UninstallLine(id, "Would ask \(n) to quit first.", .note)
        case "gone": return UninstallLine(id, q.dryRun ? "\(n) is not open." : "\(n) was not open.", .good)
        case "quit": return UninstallLine(id, "\(n) quit.", .good)
        case "quit-incomplete":
            return UninstallLine(id, "\(n) quit, but one of its login items could not be stopped.", .warn)
        case "force-quit-incomplete":
            return UninstallLine(id, "\(n) was force quit, and one of its login items could not be stopped.", .warn)
        case "force-quit": return UninstallLine(id, "\(n) was force quit.", .note)
        case "skipped":
            switch q.reason {
            case "cancelled": return UninstallLine(id, "The run was stopped, so Preen is leaving \(n) as it is.", .warn)
            case "owner-unknown": return UninstallLine(id, "Preen could not tell whether \(n) is still open, so it is leaving it whole.", .warn)
            default: return UninstallLine(id, "\(n) is still open, so Preen is leaving it whole.", .warn)
            }
        case "refused":
            return UninstallLine(id, q.asked.isEmpty ? "Preen did not ask \(n) to quit." : "\(n) was asked to quit and was left whole.", .warn)
        default: return UninstallLine(id, "\(n): Preen has no words for how the quit ended.", .warn)
        }
    }

    /// The progress line for `settings_done`, from what it reports: "handled"
    /// only when nothing failed.
    public static func progressLine(_ s: SettingsDoneEvent) -> UninstallLine {
        let n = safe(s.name)
        let id = "step:settings:" + s.appKey
        if s.dryRun { return UninstallLine(id, "Would reset the permissions of \(n).", .note) }
        let fine = Set(["gone", "unknown", "not-held"])
        let resetOK = s.resets.filter { fine.contains($0.state) }.count
        let stopOK = s.stops.filter { $0.state == "done" }.count
        let problems = s.resets.filter { !fine.contains($0.state) }.count + s.stops.filter { $0.state != "done" }.count
        if problems == 0 { return UninstallLine(id, "Permissions and settings of \(n) handled.", .good) }
        if resetOK + stopOK == 0 { return UninstallLine(id, "Permissions and settings of \(n) could not be handled.", .warn) }
        return UninstallLine(id, "Permissions and settings of \(n): some could not be reset or stopped.", .warn)
    }

    public static func progress(_ s: SettingsDoneEvent) -> String { progressLine(s).text }

    // MARK: The question about an app that stayed open

    public static func stillOpenTitle(_ name: String) -> String { "\(safe(name)) is still open" }
    public static func stillOpenBody(_ name: String) -> String {
        "\(safe(name)) did not quit. It may be asking you to save. Switch to it, answer, then press Try Again. Or Force Quit: unsaved changes in \(safe(name)) are lost."
    }
    public static func stillRunning(_ names: [String]) -> String {
        let n = names.map(safe)
        return n.isEmpty ? "" : "Still running: " + n.joined(separator: ", ")
    }
    public static let tryAgain = "Try Again"
    public static let forceQuit = "Force Quit\u{2026}"
    public static func skip(_ name: String) -> String { "Skip \(safe(name))" }
    public static func timeLeft(_ seconds: Int, name: String) -> String {
        let s = max(0, seconds)
        let t = String(format: "%d:%02d", s / 60, s % 60)
        return "If you do not answer in \(t), Preen skips \(safe(name)) and leaves it whole. Nothing of it is removed."
    }
    public static func timeUp(name: String) -> String { "Time is up. Preen skips \(safe(name)) and leaves it whole." }
    public static let forceUnavailable = "Force Quit is not offered for this app."

    public static func forceTitle(_ name: String) -> String { "Force Quit \(safe(name))?" }
    public static func forceDetail(_ name: String) -> String {
        "Unsaved changes in \(safe(name)) will be lost and Preen cannot bring them back. It is ended at once and gets no chance to save. Then Preen goes on with the uninstall."
    }
    public static let forceButton = "Force Quit"

    /// The text of the question when the person quits Preen during a clean. An
    /// open question about an app that stayed open is named first.
    public static func quitAlertText(waiting: String?) -> String {
        let base = "A clean is running. Preen finishes the item it is on, stops, and then quits. Items already removed stay removed."
        guard let waiting else { return base }
        return "\(safe(waiting)) is still open and Preen is waiting for your answer. If you quit now, Preen leaves it whole. " + base
    }

    /// The sentence for the engine's answer to a decision that was refused. It
    /// is shown once. Preen never sends the same answer again as something else.
    public static func decisionError(_ code: String) -> String {
        switch code {
        case "no-pending-quit": "That question was already answered or has run out of time, so the answer was not used."
        case "force-not-allowed": "Force Quit is not offered for this app, so it was not used."
        case "try-again-used": "Try Again was already used for this app."
        case "cancelled": "The run was stopped, so the answer was not used."
        default: "Preen's helper did not take the answer."
        }
    }

    // MARK: Done

    /// The lines of one app's quit, for the Done screen.
    public static func lines(_ q: UninstallQuitEvent) -> [UninstallLine] {
        let n = safe(q.name)
        var out: [UninstallLine] = []
        let base = "quit:" + q.appKey
        switch q.state {
        case "would-quit": out.append(UninstallLine(base, "Preen would ask \(n) to quit first.", .note))
        case "gone": out.append(UninstallLine(base, q.dryRun ? "\(n) is not open, so nothing would be asked." : "\(n) was not open, so nothing was asked.", .note))
        case "quit": out.append(UninstallLine(base, "\(n) quit when asked.", .good))
        case "force-quit": out.append(UninstallLine(base, "\(n) was force quit. Unsaved changes in it are lost.", .warn))
        case "quit-incomplete":
            out.append(UninstallLine(base, "\(n) quit, but one of its login items could not be stopped, so the app stays installed.", .warn))
        case "force-quit-incomplete":
            out.append(UninstallLine(base, "\(n) was force quit, and one of its login items could not be stopped. Unsaved changes in it are lost. The app stays installed.", .warn))
        case "skipped":
            out.append(UninstallLine(base, skippedWords(q, name: n) + " Nothing of it was removed.", .warn))
        case "refused":
            let lead = q.asked.isEmpty ? "Preen did not ask \(n) to quit, so it was left whole. " : "Preen asked \(n) to quit, but it was left whole. "
            out.append(UninstallLine(base, lead + refusal(reason: q.reason, detail: q.detail), .warn))
        default:
            out.append(UninstallLine(base, "\(n): the quit ended in a state Preen has no words for. Its log has the details.", .warn))
        }
        for j in q.jobs { out.append(jobLine(j, id: base + ":" + j.label)) }
        return out
    }

    /// Why an app was skipped, from the engine's reason and not from the word "skipped".
    private static func skippedWords(_ q: UninstallQuitEvent, name n: String) -> String {
        switch q.reason {
        case "owner-running", "": return "\(n) was still open, so Preen left it whole."
        case "cancelled": return "The run was stopped before \(n) quit, so Preen left it whole."
        case "owner-unknown": return "Preen could not tell whether \(n) is still open, so it left it whole."
        default: return "Preen left \(n) whole. " + ResultText.text(reason: q.reason, detail: "")
        }
    }

    private static func jobLine(_ j: JobReportBody, id: String) -> UninstallLine {
        let l = safe(j.label)
        switch j.state {
        case "done":
            return j.ran ? UninstallLine(id, "Stopped its login item \(l).", .good)
                         : UninstallLine(id, "Its login item \(l) was not running, so nothing was stopped.", .note)
        case "would-stop": return UninstallLine(id, "Would stop its login item \(l).", .note)
        case "failed", "refused":
            return UninstallLine(id, "Could not stop its login item \(l), so the app stays installed.", .warn)
        default: return UninstallLine(id, "Its login item \(l): Preen has no words for what happened. Its log has the details.", .warn)
        }
    }

    /// The lines of what became of the permissions and settings of one app.
    public static func lines(_ s: SettingsDoneEvent) -> [UninstallLine] {
        var out: [UninstallLine] = []
        let base = "settings:" + s.appKey
        func names(_ r: [ResetReportBody]) -> String { r.map { PermissionsText.shown($0.plain) }.joined(separator: ", ") }
        let gone = s.resets.filter { $0.state == "gone" }
        let unknown = s.resets.filter { $0.state == "unknown" }
        let still = s.resets.filter { $0.state == "still-there" }
        let bad = s.resets.filter { $0.state == "failed" || $0.state == "refused" }
        let would = s.resets.filter { $0.state == "would-reset" }
        let notHeld = s.resets.filter { $0.state == "not-held" }
        let known = Set(["would-reset", "gone", "unknown", "still-there", "failed", "refused", "not-held"])
        let strange = s.resets.filter { !known.contains($0.state) }
        // The app stayed, so the settings step did not run: the engine says so in one sentence.
        if s.resets.isEmpty, ResultText.isSentence(s.detail) {
            out.append(UninstallLine(base + ":stayed", ResultText.sentence(fromDetail: safe(s.detail)), .note))
        }
        if !would.isEmpty { out.append(UninstallLine(base + ":would", "Would reset: " + names(would) + ".", .note)) }
        if !gone.isEmpty { out.append(UninstallLine(base + ":gone", "Permissions reset: " + names(gone) + ".", .good)) }
        if !unknown.isEmpty {
            out.append(UninstallLine(base + ":unknown", "\(names(unknown)): macOS took the reset; Preen could not check it.", .note))
        }
        for r in still {
            out.append(UninstallLine(base + ":still:" + r.key, "Still listed after the reset: \(PermissionsText.shown(r.plain)). Remove it in System Settings.", .warn,
                                     pane: r.pane.isEmpty ? "privacy" : r.pane))
        }
        for r in bad {
            let why = ResultText.isSentence(r.detail) ? " " + ResultText.sentence(fromDetail: safe(r.detail)) : ""
            out.append(UninstallLine(base + ":bad:" + r.key, "Not reset: \(PermissionsText.shown(r.plain)).\(why)", .warn, pane: r.pane.isEmpty ? nil : r.pane))
        }
        if !notHeld.isEmpty { out.append(UninstallLine(base + ":nothold", "The app did not hold: " + names(notHeld) + ".", .note)) }
        if !strange.isEmpty {
            out.append(UninstallLine(base + ":strange", "Preen has no words for what happened to: " + names(strange) + ". Its log has the details.", .warn))
        }
        for j in s.stops { out.append(jobLine(j, id: base + ":stop:" + j.label)) }
        for (i, l) in s.left.enumerated() {
            out.append(UninstallLine(base + ":left:\(i)", "Left for you in System Settings: \(PermissionsText.shown(l.plain)).", .note,
                                     pane: l.pane.isEmpty ? "privacy" : l.pane))
        }
        return out
    }
}

extension String {
    fileprivate var lowercasedFirst: String { prefix(1).lowercased() + dropFirst() }
}
