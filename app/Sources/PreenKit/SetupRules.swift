import Foundation

/// How far one step of the first-run setup has come.
public enum SetupMark: Equatable, Sendable {
    case todo, waiting, done
}

/// What the one button of a step does.
public enum SetupButton: Equatable, Sendable {
    case openSystemSettings
    case installHelper
    case openLoginItems

    public var title: String {
        switch self {
        case .openSystemSettings: FirstLaunchText.openSettingsButton
        case .installHelper: HelperText.installButton
        case .openLoginItems: HelperText.openLoginItemsButton
        }
    }
}

/// One row of the setup: a mark, a title, a text and at most one button.
public struct SetupStepRow: Equatable, Sendable {
    public var title: String
    public var text: String
    public var mark: SetupMark
    public var button: SetupButton?
    /// A quiet "Skip for now" is offered under the row.
    public var canSkip = false
    /// The person skipped the step: it says so, and it can still be done.
    public var skipped = false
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
    public static let showAgain = "Show Setup Again"

    /// Design section 11, `not-installed`, in two sentences.
    public static let helperIntro = "Preen can scan and clean the Mac's system files with a helper that runs as administrator. macOS asks you to allow it once, with an administrator password, and everything it moves goes to your Trash."
}

public enum SetupRules {
    /// Step 1: Full Disk Access. Done when the access is there; to do otherwise, also while it is not known yet.
    public static func accessRow(_ access: FullDiskAccess) -> SetupStepRow {
        if access == .granted {
            return SetupStepRow(title: SetupText.accessTitle, text: SetupText.accessDone, mark: .done, button: nil)
        }
        return SetupStepRow(title: SetupText.accessTitle, text: FirstLaunchText.readLine(unreadable: []), mark: .todo,
                            button: .openSystemSettings)
    }

    /// Step 2: the helper. Only a state in which a button can work gets one: Install Helper when nothing is registered,
    /// Open Login Items Settings while macOS waits for the person. Every other state says what is wrong and offers no button.
    public static func helperRow(_ state: HelperState, skipped: Bool) -> SetupStepRow {
        var row: SetupStepRow
        switch state {
        case .ready:
            return SetupStepRow(title: SetupText.helperTitle, text: SetupText.helperDone, mark: .done, button: nil)
        case .notInstalled:
            row = SetupStepRow(title: SetupText.helperTitle, text: SetupText.helperIntro, mark: .todo, button: .installHelper)
        case .needsApproval:
            row = SetupStepRow(title: SetupText.helperTitle, text: HelperText.needsApproval, mark: .waiting, button: .openLoginItems)
        case .starting:
            row = SetupStepRow(title: SetupText.helperTitle, text: SetupText.helperStarting, mark: .waiting, button: nil)
        case .updating:
            row = SetupStepRow(title: SetupText.helperTitle, text: HelperText.updating, mark: .waiting, button: nil)
        case .unsigned:
            row = SetupStepRow(title: SetupText.helperTitle, text: HelperText.unsigned, mark: .todo, button: nil)
        case .wrongPlace:
            row = SetupStepRow(title: SetupText.helperTitle, text: HelperText.wrongPlace, mark: .todo, button: nil)
        case .notAdmin:
            row = SetupStepRow(title: SetupText.helperTitle, text: HelperText.notAdmin, mark: .todo, button: nil)
        case .olderThanBefore:
            row = SetupStepRow(title: SetupText.helperTitle, text: HelperText.olderThanBefore, mark: .todo, button: nil)
        case .noAnswer:
            row = SetupStepRow(title: SetupText.helperTitle, text: HelperText.noAnswer, mark: .todo, button: nil)
        }
        // The step is optional. Once skipped it says so, and offers no second skip.
        row.canSkip = !skipped
        if skipped {
            row.skipped = true
            // A skipped step that nothing blocks says it can wait; it keeps its button. A blocked one keeps its reason.
            if state == .notInstalled { row.text = SetupText.skippedHelper }
        }
        return row
    }
}
