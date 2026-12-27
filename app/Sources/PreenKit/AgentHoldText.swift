import Foundation

/// The words of holding the files of a session. Every name that comes from the engine is cleaned by the model.
public enum AgentHoldText {
    public static let title = "Hold files of this session"
    public static let open = "Hold Files\u{2026}"
    public static let menu = "More"
    public static let menuItem = "Hold the Files It Made\u{2026}"
    public static let search = "Search files"
    public static let tickAll = "Tick All Made"
    public static let made = "Made by this session"
    public static let perhaps = "Perhaps made by this session"
    public static let perhapsNote = "A command wrote it and it was new then."
    public static let notHeld = "Not to be held"
    public static let nothing = "This session made no file that can be held."
    public static let noMatch = "No file for this search."
    public static let loading = "Reading the files"
    public static let moving = "Moving the files to the quarantine"
    public static let cut = "Only a part of the files is listed."
    public static let tooMany = "At most 500 files are held at once."
    public static let running = "The agent is still at work and can make these files again."
    public static let pauseFirst = "Pause First"
    public static let loaded = "A startup item was held. What it started runs until you log out."
    public static let stale = "The list was too old, so Preen read it again. Nothing was moved."
    public static let staleClosed = "The list was too old. Nothing was moved."
    public static let lost = "The engine stopped, so Preen cannot say what was moved. Look in the quarantine."
    public static let tryAgain = "Read Again"
    public static let close = "Close"
    public static let cancel = "Cancel"
    public static let done = "Done"

    public static func files(_ n: Int) -> String { n == 1 ? "1 file" : "\(n) files" }

    public static func ticked(_ n: Int, of all: Int) -> String { "\(n) of \(all) ticked" }

    public static func hold(_ n: Int) -> String { "Hold \(n) \(n == 1 ? "File" : "Files")" }

    public static func holdSized(_ n: Int, size: Int64) -> String {
        n == 0 ? "Hold Files" : "\(hold(n)) \u{00B7} \(SizeText.format(size))"
    }

    public static func question(_ n: Int) -> String { "Hold \(files(n))?" }

    public static func questionBody(_ n: Int, size: Int64) -> String {
        let moves = n == 1
            ? "It moves to the quarantine of Preen and cannot start there. You can put it back."
            : "They move to the quarantine of Preen and cannot start there. You can put each back."
        return "\(files(n)), \(SizeText.format(size)). \(moves)"
    }

    public static func held(_ n: Int) -> String {
        switch n {
        case 0: "No file was held."
        case 1: "1 file is held. It cannot start there."
        default: "\(n) files are held. They cannot start there."
        }
    }

    public static func notMoved(_ n: Int) -> String { n == 1 ? "1 file was not held:" : "\(n) files were not held:" }

    public static func failedLine(_ name: String, _ why: String) -> String { "\(name): \(why)" }

    /// Files that can start say what they are; the others say nothing.
    public static func kind(_ kind: String) -> String {
        switch kind {
        case "program": "Program"
        case "script": "Script"
        case "startup": "Startup item"
        default: ""
        }
    }

    /// Why a file is not held. Every reason the engine's sources name has its own words.
    public static func reason(_ reason: String) -> String {
        switch reason {
        case "before": "Was there before"
        case "changed": "Changed after the session last wrote it"
        case "other_session": "Another session wrote it too"
        case "gone": "Gone"
        case "link": "A link"
        case "hard_link": "Has a second name"
        case "outside_home", "needs-helper": "Outside your home folder"
        case "system", "protected": "A protected place"
        case "other_volume", "other-volume": "On another disk"
        case "masked": "Its path is hidden in the log"
        case "no_folder": "Its folder is not known"
        case "other_owner": "Belongs to another user"
        case "folder": "A folder"
        case "not_a_file": "Not a plain file"
        case "bad_path": "Its path cannot be used safely"
        case "move-failed": "It could not be moved"
        case "stranded": "It is in the quarantine and could not be finished"
        default: "Cannot be held"
        }
    }
}
