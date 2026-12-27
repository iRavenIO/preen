import Foundation

/// How far one step of the first-run setup has come.
public enum SetupMark: Equatable, Sendable {
    case todo, waiting, done
}

/// The steps, in the order of their pages.
public enum SetupStep: String, CaseIterable, Sendable {
    case access, helper, monitor, filter, notifications, account, data

    public var title: String {
        switch self {
        case .access: SetupText.accessTitle
        case .helper: SetupText.helperTitle
        case .monitor: MonitorRow.title
        case .filter: FilterText.title
        case .notifications: SetupText.notificationsTitle
        case .account: SetupText.accountTitle
        case .data: SetupText.dataTitle
        }
    }

    /// The steps whose state System Settings can change: the setup asks for them again and again.
    static let watched: Set<SetupStep> = [.access, .helper, .monitor, .filter, .notifications]
}

/// The pages of System Settings the setup opens, each with its own short guide.
public enum SetupGuide: Equatable, Sendable {
    case access, helper, extensions, monitorAccess, filter

    public var title: String {
        switch self {
        case .access: SetupText.accessTitle
        case .helper: SetupText.helperTitle
        case .extensions: MonitorRow.title
        case .monitorAccess: SetupText.monitorAccessTitle
        case .filter: FilterText.title
        }
    }

    public var lines: [String] {
        switch self {
        case .access: SetupText.accessGuide
        case .helper: SetupText.helperGuide
        case .extensions: SetupText.extensionsGuide
        case .monitorAccess: SetupText.monitorAccessGuide
        case .filter: SetupText.filterGuide
        }
    }
}

/// What the one button of a step does.
public enum SetupButton: Hashable, Sendable {
    case openSystemSettings
    case installHelper
    case reinstallHelper
    case openLoginItems
    case turnOnMonitor
    case openExtensions
    case openMonitorAccess
    case turnOnFilter
    /// Turn On for a filter that was switched off in System Settings: the page there is opened too.
    case turnOnFilterInSettings
    case openFilterSettings
    case allowNotifications

    public var title: String {
        switch self {
        case .openSystemSettings, .openExtensions, .openMonitorAccess, .openFilterSettings: FirstLaunchText.openSettingsButton
        case .installHelper: HelperText.installButton
        case .reinstallHelper: HelperText.reinstallButton
        case .openLoginItems: HelperText.openLoginItemsButton
        case .turnOnMonitor, .turnOnFilter, .turnOnFilterInSettings: MonitorButton.turnOn.title
        case .allowNotifications: SetupText.allowNotifications
        }
    }

    /// The step the button belongs to.
    public var step: SetupStep {
        switch self {
        case .openSystemSettings: .access
        case .installHelper, .reinstallHelper, .openLoginItems: .helper
        case .turnOnMonitor, .openExtensions, .openMonitorAccess: .monitor
        case .turnOnFilter, .turnOnFilterInSettings, .openFilterSettings: .filter
        case .allowNotifications: .notifications
        }
    }

    /// The guide of the page the button opens in System Settings; nil when it opens none.
    public var guide: SetupGuide? {
        switch self {
        case .openSystemSettings: .access
        case .openLoginItems: .helper
        case .openExtensions: .extensions
        case .openMonitorAccess: .monitorAccess
        case .openFilterSettings, .turnOnFilterInSettings: .filter
        case .installHelper, .reinstallHelper, .turnOnMonitor, .turnOnFilter, .allowNotifications: nil
        }
    }

    /// True when the button opens System Settings, where the person works: a floating guide goes with it.
    public var opensSystemSettings: Bool { guide != nil }
}

/// Where a row is in the person's way: done and folded, the one to do now, or still to come.
public enum SetupPhase: Equatable, Sendable {
    case collapsed, current, later
}

/// One row of the setup: a mark, a title, a text and at most one button.
public struct SetupStepRow: Equatable, Sendable {
    public var step: SetupStep
    public var title: String { step.title }
    public var text: String
    public var mark: SetupMark
    public var button: SetupButton?
    /// The step can be left out: "Continue Without It" is offered.
    public var canSkip = false
    /// The step was left out: it says so, and it can still be done.
    public var skipped = false
    /// The step was left out because another one is missing, not by the person.
    public var byItself = false
    /// Nothing is left to do now, though the step is not done: it finishes after a restart.
    public var passed = false
    /// The page shows the sign-in form.
    public var form = false
    public var phase: SetupPhase = .later
    /// True for the one primary button of the screen: the button of the current step, while it has no guide yet.
    public var primary = false
    /// The numbered lines that stand in place of the text once the button was pressed.
    public var guide: [String]?
    /// A quiet "Open It Again": the same action as the button, while the guide shows.
    public var again: SetupButton?
    /// What went wrong, in words, when the last press did not work.
    public var note: String?
    /// Something is under way: a spinner stands in place of the mark.
    public var spinning = false

    public init(step: SetupStep, text: String, mark: SetupMark, button: SetupButton? = nil) {
        self.step = step; self.text = text; self.mark = mark; self.button = button
    }
}

/// The whole screen as the rules arrange it.
public struct SetupLayout: Equatable, Sendable {
    public var rows: [SetupStepRow]
    /// The index of the step to do now, or nil when every step is done or left out.
    public var current: Int?
    /// The indexes of the rows that count as pages: "Step 1 of 4".
    public var counted: [Int]
    /// True when every step is done or left out: the primary button is then "Start Your First Scan".
    public var allPassed: Bool { current == nil }
    /// True when every step is done.
    public var allDone: Bool { rows.allSatisfy { $0.mark == .done } }
    /// True while something that System Settings can change is still open: the watch goes on.
    public var watchOpen: Bool { rows.contains { SetupStep.watched.contains($0.step) && $0.mark != .done && !$0.passed } }
    /// The names of the steps that were left out.
    public var leftOut: [String] { rows.filter { $0.skipped && $0.mark != .done }.map(\.title) }

    /// The place of the current page among the pages that count, from 1.
    public var number: Int { current.flatMap { counted.firstIndex(of: $0) }.map { $0 + 1 } ?? counted.count }

    /// "Step 1 of 4", or "All set" when there is no step left.
    public var progress: String {
        current == nil ? SetupText.allSet : "Step \(number) of \(counted.count)"
    }
}

/// Whether the person was asked about notifications, and what they said.
public enum NotificationPermission: Equatable, Sendable {
    case notAsked, allowed, denied
}

/// What the account step is made from.
public enum SetupAccount: Equatable, Sendable {
    case looking
    /// The server did not answer, or the address set for this Mac is wrong: the words say which.
    case unreachable(String)
    case signedOut
    case signedIn
}

/// What the data step is made from.
public enum SetupData: Equatable, Sendable {
    case starting
    /// The names of what is being loaded now; empty while the server is asked.
    case running([String])
    case ended(String)
    case failed(String)
    /// Looking by itself is switched off.
    case off
}

/// Everything the rows are made from. A part that is nil is not in this copy of Preen.
public struct SetupFacts: Equatable, Sendable {
    public var access: FullDiskAccess
    public var helper: HelperState?
    public var helperNote: String?
    public var monitor: MonitorState?
    public var monitorNote: String?
    public var filter: FilterState?
    public var filterNote: String?
    public var notifications: Bool
    /// Nil while macOS was not asked.
    public var permission: NotificationPermission?
    public var account: SetupAccount?
    public var data: SetupData?

    public init(access: FullDiskAccess, helper: HelperState? = nil, helperNote: String? = nil,
                monitor: MonitorState? = nil, monitorNote: String? = nil, filter: FilterState? = nil,
                filterNote: String? = nil, notifications: Bool = false, permission: NotificationPermission? = nil,
                account: SetupAccount? = nil, data: SetupData? = nil) {
        self.access = access; self.helper = helper; self.helperNote = helperNote
        self.monitor = monitor; self.monitorNote = monitorNote; self.filter = filter; self.filterNote = filterNote
        self.notifications = notifications; self.permission = permission; self.account = account; self.data = data
    }
}

/// The words of the first-run setup. The texts of the first two steps are those of the first-launch
/// screen and of the helper's settings, as far as they fit.
public enum SetupText {
    public static let title = "Set up Preen"
    public static let welcome = "A few steps let Preen see, clean and protect your Mac. You can leave any of them out and come back to them in Settings."
    public static let accessTitle = "Full Disk Access"
    public static let helperTitle = "Administrator helper"
    public static let notificationsTitle = "Notifications"
    public static let accountTitle = "Your account"
    public static let dataTitle = "Newest data"
    public static let monitorAccessTitle = "Full Disk Access for Preen Monitor"
    public static let accessDone = "Full Disk Access is on."
    public static let helperDone = "The helper is on. It runs only while Preen needs it."
    public static let helperStarting = "Starting the helper."
    /// The way on without a step.
    public static let skip = FirstLaunchText.continueButton
    public static let skippedAccess = "Skipped. You can do it later in Settings, with Show Setup Again."
    public static let skippedHelper = "Skipped. You can set it up later in Settings, under Administrator helper."
    public static let skippedMonitor = "Skipped. You can turn it on later under Protection."
    public static let skippedFilter = "Skipped. You can turn it on later under Firewall."
    public static let skippedNotifications = "Skipped. You can allow them later in Settings."
    public static let skippedAccount = "Skipped. You can sign in later in Settings."
    public static let needsHelper = "Needs the helper."
    public static let monitorAfterRestart = "Real-time protection finishes after a restart of your Mac."
    public static let filterAfterRestart = "The network filter finishes after a restart of your Mac."
    public static let filterAsks = "macOS asks you to allow it, and to let it filter."
    public static let allowNotifications = "Allow Notifications"
    public static let notificationsAsk = "Preen tells you when the disk is nearly full and when it finds something harmful. macOS asks you to allow this."
    public static let notificationsReading = "Asking macOS."
    public static let notificationsOn = "Notifications are on."
    public static let notificationsOff = "Notifications are off. You can turn them on in System Settings, under Notifications."
    public static let accountAsk = "With an account Preen gets all its data and looks for newer data every day. Preen also works without one."
    public static let accountLooking = "Asking the server."
    public static let accountDone = "You are signed in."
    public static let dataStarting = "Preen is looking for newer data."
    public static let dataOff = "Preen looks for newer data when you ask."
    public static let retries = "Preen tries again by itself."
    public static func loading(_ names: [String]) -> String {
        names.isEmpty ? dataStarting : "Preen is loading \(ListFormatter.localizedString(byJoining: names))."
    }
    /// A reason as a sentence, followed by the promise to try again.
    public static func dataFailed(_ reason: String) -> String {
        "\(reason)\(reason.hasSuffix(".") ? "" : ".") \(retries)"
    }
    public static func leftOut(_ names: [String]) -> String { "Left out: \(names.joined(separator: ", "))." }
    public static let start = "Start Using Preen"
    public static let startFirstScan = "Start Your First Scan"
    public static let notNow = "Not Now"
    public static let showAgain = "Show Setup Again"
    public static let allSet = "All set"
    /// Where Full Disk Access can be turned on later, on the page that asks for it alone.
    public static let accessLater = "You can turn it on later in System Settings, under Privacy & Security."
    /// The title and the line of the last page when a step was left out.
    public static let ready = "Ready to start"
    public static let readySkipped = "Preen works with what it can read. Start with a full scan of your Mac."
    /// The line under the title once every step is done.
    public static let welcomeDone = "Preen can see and clean everything it needs to. Start with a full scan of your Mac."
    public static let openAgain = "Open It Again"

    /// What the helper is for and what macOS will ask.
    public static let helperIntro = "Preen can scan and clean the Mac's system files with a helper that runs as administrator. macOS asks you to allow it once, with an administrator password, and everything it moves goes to your Trash."

    /// The short guides that stand in place of the text once the step's button was pressed.
    public static let accessGuide = ["Find Preen in the list.", "Switch it on.", "If macOS asks, choose Quit & Reopen."]
    public static let helperGuide = ["Find Preen under Allow in the Background.", "Switch it on. macOS asks for an administrator password."]
    public static let extensionsGuide = ["Open Endpoint Security Extensions.", "Switch on Preen Monitor."]
    public static let monitorAccessGuide = ["Find Preen Monitor in the list.", "Switch it on."]
    public static let filterGuide = ["Open Network Extensions.", "Switch on Preen Network Filter.", "If macOS asks, allow it to filter."]

    /// "1. Find Preen in the list."
    public static func numbered(_ lines: [String]) -> [String] {
        lines.enumerated().map { "\($0.offset + 1). \($0.element)" }
    }
}

public enum SetupRules {
    /// The version of the setup. A person who finished an older one sees it once more if a page is open.
    public static let version = 2

    /// Marks a row the person left out. A done step is never left out.
    private static func left(_ row: SetupStepRow, _ skipped: Bool, _ text: String? = nil) -> SetupStepRow {
        var row = row
        guard row.mark != .done, !row.byItself, !row.passed else { return row }
        row.canSkip = !skipped
        if skipped {
            row.skipped = true
            if let text { row.text = text }
        }
        return row
    }

    /// Full Disk Access. Done when the access is there; to do otherwise, also while it is not known yet.
    public static func accessRow(_ access: FullDiskAccess, skipped: Bool = false) -> SetupStepRow {
        if access == .granted { return SetupStepRow(step: .access, text: SetupText.accessDone, mark: .done) }
        let row = SetupStepRow(step: .access, text: FirstLaunchText.readLine(unreadable: []), mark: .todo,
                               button: .openSystemSettings)
        return left(row, skipped, SetupText.skippedAccess)
    }

    /// The helper. Only a state in which a button can work gets one: Install Helper when nothing is registered,
    /// Open Login Items Settings while macOS waits for the person, Reinstall Helper when it does not answer. Every other state says what is wrong and offers no button.
    public static func helperRow(_ state: HelperState, skipped: Bool) -> SetupStepRow {
        var row: SetupStepRow
        func make(_ text: String, _ mark: SetupMark, _ button: SetupButton?) -> SetupStepRow {
            SetupStepRow(step: .helper, text: text, mark: mark, button: button)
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
        // A skipped step that nothing blocks says it can wait. A blocked one keeps its reason.
        return left(row, skipped, state == .notInstalled ? SetupText.skippedHelper : nil)
    }

    private static func needsHelper(_ step: SetupStep) -> SetupStepRow {
        var row = SetupStepRow(step: step, text: SetupText.needsHelper, mark: .todo)
        row.skipped = true
        row.byItself = true
        return row
    }

    private static func afterRestart(_ step: SetupStep, _ text: String) -> SetupStepRow {
        var row = SetupStepRow(step: step, text: text, mark: .waiting)
        row.passed = true
        return row
    }

    /// Real-time protection; nil when this copy has no part in it.
    public static func monitorRow(_ state: MonitorState, skipped: Bool = false) -> SetupStepRow? {
        var row: SetupStepRow
        func make(_ text: String, _ mark: SetupMark, _ button: SetupButton? = nil) -> SetupStepRow {
            SetupStepRow(step: .monitor, text: text, mark: mark, button: button)
        }
        switch state {
        case .notBundled, .notInApplications: return nil
        case .on, .missed: return make(MonitorText.line(.on), .done)
        case .needsHelper: return needsHelper(.monitor)
        case .afterRestart: return afterRestart(.monitor, SetupText.monitorAfterRestart)
        case .off: row = make(MonitorRow.cardText, .todo, .turnOnMonitor)
        case .stopped: row = make(MonitorText.line(state), .todo, .turnOnMonitor)
        case .waitingForApproval: row = make(MonitorText.line(state), .waiting, .openExtensions)
        case .needsAccess: row = make(MonitorText.line(state), .waiting, .openMonitorAccess)
        case .starting:
            row = make(MonitorText.line(state), .waiting)
            row.spinning = true
        }
        return left(row, skipped, SetupText.skippedMonitor)
    }

    /// The network filter; nil when this copy has no part in it.
    public static func filterRow(_ state: FilterState, skipped: Bool = false) -> SetupStepRow? {
        var row: SetupStepRow
        func make(_ text: String, _ mark: SetupMark, _ button: SetupButton? = nil) -> SetupStepRow {
            SetupStepRow(step: .filter, text: text, mark: mark, button: button)
        }
        let line = FilterText.line(state)
        switch state {
        case .notBundled, .notInApplications: return nil
        case .on, .takingRules: return make(FilterText.line(.on), .done)
        case .needsHelper: return needsHelper(.filter)
        case .afterRestart: return afterRestart(.filter, SetupText.filterAfterRestart)
        case .off: row = make("\(line) \(SetupText.filterAsks)", .todo, .turnOnFilter)
        case .notAllowed, .older: row = make(line, .todo, .turnOnFilter)
        case .turnedOff: row = make(line, .todo, .turnOnFilterInSettings)
        case .waitingForApproval: row = make(line, .waiting, .openFilterSettings)
        case .turningOn:
            row = make(line, .waiting)
            row.spinning = true
        case .notAdmin, .helperTooOld, .unknown, .notConnected, .fault, .noRules, .newer: row = make(line, .todo)
        }
        return left(row, skipped, SetupText.skippedFilter)
    }

    /// The question about notifications. A person who said no has left it out.
    public static func notificationRow(_ permission: NotificationPermission?, skipped: Bool = false) -> SetupStepRow {
        var row: SetupStepRow
        switch permission {
        case nil:
            row = SetupStepRow(step: .notifications, text: SetupText.notificationsReading, mark: .waiting)
        case .notAsked:
            row = SetupStepRow(step: .notifications, text: SetupText.notificationsAsk, mark: .todo, button: .allowNotifications)
        case .allowed:
            return SetupStepRow(step: .notifications, text: SetupText.notificationsOn, mark: .done)
        case .denied:
            row = SetupStepRow(step: .notifications, text: SetupText.notificationsOff, mark: .todo)
            row.skipped = true
            return row
        }
        return left(row, skipped, SetupText.skippedNotifications)
    }

    /// The account.
    public static func accountRow(_ account: SetupAccount, skipped: Bool = false) -> SetupStepRow {
        var row: SetupStepRow
        switch account {
        case .signedIn: return SetupStepRow(step: .account, text: SetupText.accountDone, mark: .done)
        case .looking:
            row = SetupStepRow(step: .account, text: SetupText.accountLooking, mark: .waiting)
            row.spinning = true
        case .unreachable(let why):
            row = SetupStepRow(step: .account, text: why, mark: .todo)
        case .signedOut:
            row = SetupStepRow(step: .account, text: SetupText.accountAsk, mark: .todo)
            row.form = true
        }
        return left(row, skipped, SetupText.skippedAccount)
    }

    /// The newest data. There is nothing to press.
    public static func dataRow(_ data: SetupData, skipped: Bool = false) -> SetupStepRow {
        var row: SetupStepRow
        func make(_ text: String, _ mark: SetupMark) -> SetupStepRow { SetupStepRow(step: .data, text: text, mark: mark) }
        switch data {
        case .ended(let words): return make(words, .done)
        case .off:
            row = make(SetupText.dataOff, .todo)
            row.passed = true
            return row
        case .starting:
            row = make(SetupText.dataStarting, .waiting)
            row.spinning = true
        case .running(let names):
            row = make(SetupText.loading(names), .waiting)
            row.spinning = true
        case .failed(let reason):
            row = make(SetupText.dataFailed(reason), .todo)
        }
        return left(row, skipped)
    }

    /// Arranges the rows of the facts. `skipped` holds the steps the person left out, `pressed` the buttons the person
    /// pressed, and `shown` the pages that were on screen, which go on counting once they are done.
    public static func layout(_ f: SetupFacts, skipped: Set<SetupStep> = [], pressed: Set<SetupButton> = [],
                              shown: Set<SetupStep> = []) -> SetupLayout {
        var rows = [accessRow(f.access, skipped: skipped.contains(.access))]
        if let helper = f.helper {
            var r = helperRow(helper, skipped: skipped.contains(.helper))
            r.note = f.helperNote
            rows.append(r)
        }
        if let state = f.monitor, var r = monitorRow(state, skipped: skipped.contains(.monitor)) {
            r.note = f.monitorNote
            rows.append(r)
        }
        if let state = f.filter, var r = filterRow(state, skipped: skipped.contains(.filter)) {
            r.note = f.filterNote
            rows.append(r)
        }
        if f.notifications { rows.append(notificationRow(f.permission, skipped: skipped.contains(.notifications))) }
        if let account = f.account { rows.append(accountRow(account, skipped: skipped.contains(.account))) }
        if f.account == .signedIn, let data = f.data { rows.append(dataRow(data, skipped: skipped.contains(.data))) }
        return arrange(rows, pressed: pressed, shown: shown)
    }

    /// Finds the step to do now, folds what is passed, and gives the current step its primary button or its guide.
    static func arrange(_ given: [SetupStepRow], pressed: Set<SetupButton>, shown: Set<SetupStep>) -> SetupLayout {
        var rows = given
        // A step that is done, left out or waiting for a restart is not the current one.
        let current = rows.firstIndex { $0.mark != .done && !$0.skipped && !$0.passed }
        for i in rows.indices {
            if rows[i].mark == .done {
                rows[i].phase = .collapsed
            } else if i == current {
                rows[i].phase = .current
            } else if rows[i].skipped || rows[i].passed {
                rows[i].phase = .collapsed
            } else {
                rows[i].phase = .later
            }
        }
        if let c = current, let button = rows[c].button {
            // The guide stands in place of the long text once the person pressed a button of that page of Settings.
            // The helper's guide also follows Install, which leads to Login Items.
            let guideNow = button.guide != nil && pressed.contains {
                $0.guide == button.guide || (button == .openLoginItems && $0.step == .helper)
            }
            if guideNow {
                rows[c].guide = button.guide?.lines
                rows[c].again = button
                rows[c].button = nil
            } else {
                rows[c].primary = true
            }
        }
        let helperLeft = rows.contains { $0.step == .helper && $0.skipped }
        // A step that was done before its page was shown has no page, and does not count.
        let counted = rows.indices.filter { i in
            let row = rows[i]
            if shown.contains(row.step) || i == current { return true }
            return row.mark != .done && !row.passed && !(row.byItself && helperLeft)
        }
        return SetupLayout(rows: rows, current: current, counted: Array(counted))
    }
}
