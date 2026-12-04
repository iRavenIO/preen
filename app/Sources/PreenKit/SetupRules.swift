import Foundation

/// How far one step of the first-run setup has come.
public enum SetupMark: Equatable, Sendable {
    case todo, waiting, done
}

/// The two steps.
public enum SetupStep: Equatable, Sendable {
    case access, helper
}

/// What the one button of a step does.
public enum SetupButton: Equatable, Sendable {
    case openSystemSettings
    case installHelper
    case reinstallHelper
    case openLoginItems

    public var title: String {
        switch self {
        case .openSystemSettings: FirstLaunchText.openSettingsButton
        case .installHelper: HelperText.installButton
        case .reinstallHelper: HelperText.reinstallButton
        case .openLoginItems: HelperText.openLoginItemsButton
        }
    }

    /// The step the button belongs to.
    public var step: SetupStep { self == .openSystemSettings ? .access : .helper }

    /// True when the button opens System Settings, where the person works: a floating guide goes with it.
    public var opensSystemSettings: Bool { self != .installHelper && self != .reinstallHelper }
}

/// Where a row is in the person's way: done and folded, the one to do now, or still to come.
public enum SetupPhase: Equatable, Sendable {
    case collapsed, current, later
}

/// One row of the setup: a mark, a title, a text and at most one button.
public struct SetupStepRow: Equatable, Sendable {
    public var step: SetupStep = .access
    public var title: String
    public var text: String
    public var mark: SetupMark
    public var button: SetupButton?
    /// A quiet "Skip for now" is offered under the row.
    public var canSkip = false
    /// The person skipped the step: it says so, and it can still be done.
    public var skipped = false
    public var phase: SetupPhase = .later
    /// True for the one primary button of the screen: the button of the current step, while it has no guide yet.
    public var primary = false
    /// The numbered lines that stand in place of the text once the button was pressed.
    public var guide: [String]?
    /// A quiet "Open it again": the same action as the button, while the guide shows.
    public var again: SetupButton?
    /// What went wrong, in words, when the last press did not work.
    public var note: String?
    /// The helper is starting or being updated: a spinner stands in place of the mark.
    public var spinning = false
}

/// The whole screen as the rules arrange it.
public struct SetupLayout: Equatable, Sendable {
    public var rows: [SetupStepRow]
    /// The index of the step to do now, or nil when every step is done or skipped.
    public var current: Int?
    /// True when every step is done or skipped: the primary button is then "Start Your First Scan".
    public var allPassed: Bool { current == nil }
    /// True when every step is done (not skipped): the watch for changes stops.
    public var bothDone: Bool { rows.allSatisfy { $0.mark == .done } }

    /// "Step 1 of 2", or "All set" when there is no step left.
    public var progress: String {
        guard let current else { return SetupText.allSet }
        return "Step \(current + 1) of \(rows.count)"
    }
}

/// The words of the first-run setup. The texts of the two steps are those of the first-launch
/// screen and of the root helper design, section 11, as far as they fit.
public enum SetupText {
    public static let title = "Set up Preen"
    public static let welcome = "Two quick steps let Preen see and clean everything. You can skip both and come back to them in Settings."
    public static let accessTitle = "Full Disk Access"
    public static let helperTitle = "Administrator helper"
    public static let accessDone = "Full Disk Access is on."
    public static let helperDone = "The helper is on. It runs only while Preen needs it."
    public static let helperStarting = "Starting the helper."
    public static let skip = "Skip for now"
    public static let skippedHelper = "Skipped. You can set it up later in Settings, under Administrator helper."
    public static let start = "Start Using Preen"
    public static let startFirstScan = "Start Your First Scan"
    public static let notNow = "Not now"
    public static let showAgain = "Show Setup Again"
    public static let allSet = "All set"
    /// The line under the title once both steps are done: the two steps are behind the person.
    public static let welcomeDone = "Preen can see and clean everything it needs to. Start with a full scan of your Mac."
    public static let openAgain = "Open it again"

    /// Design section 11, `not-installed`, in two sentences.
    public static let helperIntro = "Preen can scan and clean the Mac's system files with a helper that runs as administrator. macOS asks you to allow it once, with an administrator password, and everything it moves goes to your Trash."

    /// The short guides that stand in place of the text once the step's button was pressed.
    public static let accessGuide = ["Find Preen in the list.", "Switch it on.", "If macOS asks, choose Quit & Reopen."]
    public static let helperGuide = ["Find Preen under Allow in the Background.", "Switch it on. macOS asks for an administrator password."]

    /// "1. Find Preen in the list."
    public static func numbered(_ lines: [String]) -> [String] {
        lines.enumerated().map { "\($0.offset + 1). \($0.element)" }
    }

    /// The title of the floating guide.
    public static func floatingTitle(_ step: SetupStep) -> String { step == .access ? accessTitle : helperTitle }
    public static func floatingLines(_ step: SetupStep) -> [String] { numbered(step == .access ? accessGuide : helperGuide) }
}

public enum SetupRules {
    /// Step 1: Full Disk Access. Done when the access is there; to do otherwise, also while it is not known yet.
    public static func accessRow(_ access: FullDiskAccess) -> SetupStepRow {
        if access == .granted {
            return SetupStepRow(step: .access, title: SetupText.accessTitle, text: SetupText.accessDone, mark: .done, button: nil)
        }
        return SetupStepRow(step: .access, title: SetupText.accessTitle, text: FirstLaunchText.readLine(unreadable: []), mark: .todo,
                            button: .openSystemSettings)
    }

    /// Step 2: the helper. Only a state in which a button can work gets one: Install Helper when nothing is registered,
    /// Open Login Items Settings while macOS waits for the person, Reinstall Helper when it does not answer. Every other state says what is wrong and offers no button.
    public static func helperRow(_ state: HelperState, skipped: Bool) -> SetupStepRow {
        var row: SetupStepRow
        func make(_ text: String, _ mark: SetupMark, _ button: SetupButton?) -> SetupStepRow {
            SetupStepRow(step: .helper, title: SetupText.helperTitle, text: text, mark: mark, button: button)
        }
        switch state {
        case .ready: return make(SetupText.helperDone, .done, nil)
        case .notInstalled: row = make(SetupText.helperIntro, .todo, .installHelper)
        case .needsApproval: row = make(HelperText.needsApproval, .waiting, .openLoginItems)
        case .starting: row = make(SetupText.helperStarting, .waiting, nil)
        case .updating: row = make(HelperText.updating, .waiting, nil)
        case .unsigned: row = make(HelperText.unsigned, .todo, nil)
        case .wrongPlace: row = make(HelperText.wrongPlace, .todo, nil)
        case .notAdmin: row = make(HelperText.notAdmin, .todo, nil)
        case .olderThanBefore: row = make(HelperText.olderThanBefore, .todo, nil)
        case .noAnswer: row = make(HelperText.noAnswer, .todo, .reinstallHelper)
        }
        // A press holds the state at `starting` until it ends, so the spinner shows for the whole press.
        row.spinning = state == .starting || state == .updating
        // The step is optional. Once skipped it says so, and offers no second skip.
        row.canSkip = !skipped
        if skipped {
            row.skipped = true
            // A skipped step that nothing blocks says it can wait; it keeps its button. A blocked one keeps its reason.
            if state == .notInstalled { row.text = SetupText.skippedHelper }
        }
        return row
    }

    /// Arranges the rows: which one is current, which are folded, which wait, which button is the primary one,
    /// and which guide shows. `pressed` holds the steps whose button the person pressed.
    public static func layout(access: FullDiskAccess, helper: HelperState?, helperSkipped: Bool, helperNote: String?,
                              pressed: Set<SetupStep>) -> SetupLayout {
        var rows = [accessRow(access)]
        if let helper {
            var r = helperRow(helper, skipped: helperSkipped)
            r.note = helperNote
            rows.append(r)
        }
        // A step that is done is folded. A skipped one counts as passed, so it is not the current step.
        let current = rows.firstIndex { $0.mark != .done && !$0.skipped }
        for i in rows.indices {
            if rows[i].mark == .done {
                rows[i].phase = .collapsed
            } else if i == current {
                rows[i].phase = .current
            } else if rows[i].skipped {
                rows[i].phase = .collapsed
            } else {
                rows[i].phase = .later
            }
        }
        if let c = current {
            // The guide stands in place of the long text once the button was pressed, for the step that is current.
            let step = rows[c].step
            let guideNow: Bool
            switch step {
            case .access: guideNow = pressed.contains(.access)
            case .helper: guideNow = pressed.contains(.helper) && helper == .needsApproval
            }
            if guideNow {
                rows[c].guide = step == .access ? SetupText.accessGuide : SetupText.helperGuide
                rows[c].again = rows[c].button
                rows[c].button = nil
                rows[c].primary = false
            } else {
                rows[c].primary = rows[c].button != nil
            }
        }
        return SetupLayout(rows: rows, current: current)
    }
}
